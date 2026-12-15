package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/quic-go/quic-go"
)

const (
	portOffset       = 10000
	fragmentSize     = 1000
	headerSize       = 6
	videoPort        = 47998
	videoStartMaxAge = 29 * time.Millisecond
	videoMaxAge      = 45 * time.Millisecond
	recoveryMaxAge   = 220 * time.Millisecond
	// A frame can span four Reed-Solomon blocks of up to 255 shards each.
	videoQueuePackets = 4 * 255
)

var tcpPorts = [...]int{47989, 47984, 48010}
var udpPorts = [...]int{videoPort, 47999, 48000, 48002}

type clientEndpoint struct {
	review     func(context.Context, hapManifest) bool
	address    net.IP
	offset     int
	onChecking func()
	onConnect  func(*quic.Conn)
	commands   <-chan string
	filePeer   [32]byte
	files      filePermissions
}

func loopback(port int) *net.TCPAddr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
}

func serveHost(parent context.Context, connection *quic.Conn, path string, emit reporter, files filePermissions) error {
	if files.hap != nil {
		return files.hap.accept(parent, connection, emit)
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	udp, err := openMedia(ctx, connection, true, clientEndpoint{})
	if err != nil {
		return fmt.Errorf("hostUnavailable: %w", err)
	}
	defer udp.close()
	if files.clipboard != nil {
		files.clipboardGeneration = files.clipboard.begin()
		defer files.clipboard.end(files.clipboardGeneration)
	}
	emit("connected", path)
	if files.clipboard != nil {
		emit("clipboardSession", strconv.FormatUint(files.clipboardGeneration, 10))
	}
	for {
		stream, err := connection.AcceptStream(ctx)
		if err != nil {
			return err
		}
		go handleHostStream(ctx, stream, files, emit)
	}
}

func handleHostStream(ctx context.Context, stream *quic.Stream, files filePermissions, emit reporter) {
	defer stream.CancelRead(0)
	defer stream.Close()
	_ = stream.SetDeadline(time.Now().Add(8 * time.Second))
	var portIndex [1]byte
	if _, err := io.ReadFull(stream, portIndex[:]); err != nil {
		return
	}
	if portIndex[0] == fileRequest {
		files.shared.send(stream)
		return
	}
	if portIndex[0] == fileResume {
		files.shared.resume(stream)
		return
	}
	if portIndex[0] == folderResume {
		files.folder.resume(stream)
		return
	}
	if portIndex[0] == folderUploadResume {
		sink := files.folderUploads.authorized()
		sink.receiveResumable(stream, func(offset int64) {
			emit("folderUploadResumed", strconv.FormatInt(offset, 10))
		})
		return
	}
	if portIndex[0] == fileUpload {
		if files.uploads.receive(stream) {
			emit("fileReceived", "")
		}
		return
	}
	if portIndex[0] == fileUploadResume {
		if files.uploads.receiveResumable(stream, func(offset int64) {
			emit("fileUploadResumed", strconv.FormatInt(offset, 10))
		}) {
			emit("fileReceived", "")
		}
		return
	}
	if portIndex[0] == clipboardRequest {
		files.clipboard.send(stream, files.clipboardGeneration)
		return
	}
	if portIndex[0] == clipboardUpload {
		files.clipboard.receive(stream, files.clipboardGeneration, emit)
		return
	}
	if int(portIndex[0]) >= len(tcpPorts) {
		return
	}
	// Only proxy the built-in stream services. The web admin port is never exposed.
	target := loopback(tcpPorts[portIndex[0]])
	dialer := net.Dialer{Timeout: 4 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp4", target.String())
	if err != nil {
		_, _ = stream.Write([]byte{0})
		return
	}
	defer conn.Close()
	if _, err := stream.Write([]byte{1}); err != nil {
		return
	}
	_ = stream.SetDeadline(time.Time{})
	bridge(stream, conn.(*net.TCPConn))
}

func serveClient(parent context.Context, connection *quic.Conn, path string, emit reporter, endpoint clientEndpoint) error {
	if endpoint.review != nil {
		return requestHapConsent(parent, connection, endpoint.review)
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	udp, err := openMedia(ctx, connection, false, endpoint)
	if err != nil {
		return fmt.Errorf("portsBusy: %w", err)
	}
	defer udp.close()
	var listeners []*net.TCPListener
	defer func() {
		for _, listener := range listeners {
			_ = listener.Close()
		}
	}()
	for _, port := range tcpPorts {
		listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: endpoint.address, Port: port + endpoint.offset})
		if err != nil {
			return fmt.Errorf("portsBusy: %w", err)
		}
		listeners = append(listeners, listener)
	}
	for index, listener := range listeners {
		go acceptClients(ctx, connection, listener, byte(index))
	}
	if endpoint.onConnect != nil {
		endpoint.onConnect(connection)
	}
	emit("connected", path)
	if endpoint.commands != nil {
		fileDone := make(chan struct{})
		go func() {
			defer close(fileDone)
			serveFileCommands(ctx, connection, endpoint.commands, emit, endpoint.filePeer)
		}()
		defer func() {
			cancel()
			<-fileDone
		}()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-connection.Context().Done():
		return context.Cause(connection.Context())
	}
}

func acceptClients(ctx context.Context, connection *quic.Conn, listener *net.TCPListener, index byte) {
	slots := make(chan struct{}, 16)
	for {
		socket, err := listener.AcceptTCP()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
		default:
			_ = socket.Close()
			continue
		}
		go func() {
			defer func() { <-slots }()
			defer socket.Close()
			open, cancel := context.WithTimeout(ctx, 6*time.Second)
			defer cancel()
			stream, err := connection.OpenStreamSync(open)
			if err != nil {
				return
			}
			defer stream.CancelRead(0)
			defer stream.Close()
			_ = stream.SetDeadline(time.Now().Add(6 * time.Second))
			if _, err := stream.Write([]byte{index}); err != nil || ack(stream, 1) != nil {
				return
			}
			_ = stream.SetDeadline(time.Time{})
			bridge(stream, socket)
		}()
	}
}

type media struct {
	sockets [len(udpPorts)]*net.UDPConn
	peers   [len(udpPorts)]mediaPeer
}

type mediaPeer struct {
	mu   sync.RWMutex
	addr *net.UDPAddr
}

func openMedia(ctx context.Context, connection *quic.Conn, host bool, endpoint clientEndpoint) (*media, error) {
	m := new(media)
	for index, port := range udpPorts {
		local := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}
		var socket *net.UDPConn
		var err error
		if host {
			socket, err = net.DialUDP("udp4", local, &net.UDPAddr{IP: local.IP, Port: port})
		} else {
			local.IP = endpoint.address
			local.Port = port + endpoint.offset
			socket, err = net.ListenUDP("udp4", local)
		}
		if err != nil {
			m.close()
			return nil, err
		}
		_ = socket.SetReadBuffer(2 * 1024 * 1024)
		m.sockets[index] = socket
	}
	for index, socket := range m.sockets {
		go m.send(connection, socket, index, host)
	}
	go m.receive(ctx, connection, host)
	return m, nil
}

func (m *media) close() {
	for _, socket := range m.sockets {
		if socket != nil {
			_ = socket.Close()
		}
	}
}

type videoPacket struct {
	data    []byte
	arrived time.Time
	maxAge  time.Duration
}

type recoveryFrame struct {
	number uint32
	active bool
}

func encryptedVideo(packet []byte) bool {
	return len(packet) >= 32 && packet[8] == 0 && packet[9] == 0 && packet[10] == 0 && packet[11] == 'V'
}

// Under backpressure, leave send capacity for fresher frames. Once two
// shards from this frame have been submitted, allow time to finish it.
type sendingFrame struct {
	number uint32
	sent   int
	known  bool
}

func (s *sendingFrame) deadline(packet videoPacket) time.Duration {
	p := packet.data
	var number uint32
	switch {
	case encryptedVideo(p):
		number = binary.LittleEndian.Uint32(p[12:16])
	case len(p) >= 32 && p[0] == 0x90:
		number = binary.LittleEndian.Uint32(p[20:24])
	default:
		*s = sendingFrame{}
		return packet.maxAge
	}
	if !s.known || number != s.number {
		*s = sendingFrame{number: number, known: true}
	}
	if packet.maxAge == videoMaxAge && s.sent < 2 {
		return videoStartMaxAge
	}
	return packet.maxAge
}

func (f *recoveryFrame) packetAge(packet []byte) time.Duration {
	// Sunshine's clear RTP video header occupies 32 bytes, followed by the
	// eight-byte short frame header on the first data shard. Opaque video
	// retains the normal low-latency deadline.
	if len(packet) < 40 || packet[0] != 0x90 ||
		encryptedVideo(packet) {
		return videoMaxAge
	}
	frame := binary.LittleEndian.Uint32(packet[20:24])
	fec := binary.LittleEndian.Uint32(packet[28:32])
	const startOfPicture = 0x05 // FLAG_SOF | FLAG_CONTAINS_PIC_DATA
	first := packet[24]&startOfPicture == startOfPicture && (packet[27]>>4)&3 == 0 && (fec>>12)&1023 == 0
	if first {
		f.number = frame
		// IDR and post-invalidation pictures allow dependent frames to resume.
		f.active = packet[32] == 1 && (packet[35] == 2 || packet[35] == 5)
	}
	if f.active && frame == f.number {
		return recoveryMaxAge
	}
	return videoMaxAge
}

// GameStream pads small pictures and their FEC shards to the negotiated RTP
// packet size. Omit only a run of literal zero bytes inside the QUIC tunnel.
// The original bytes, including the FEC padding, are restored before delivery.
const zeroTailVideo = 3

func compactVideo(packet []byte, frame []byte) ([]byte, bool) {
	end := len(packet)
	if end < 16 || end > 2*fragmentSize || binary.LittleEndian.Uint64(packet[end-8:]) != 0 {
		return nil, false
	}
	for end >= 8 && binary.LittleEndian.Uint64(packet[end-8:end]) == 0 {
		end -= 8
	}
	for end > 0 && packet[end-1] == 0 {
		end--
	}
	if end+2 > fragmentSize || len(packet)-end < 16 {
		return nil, false
	}
	frame[5] = zeroTailVideo
	frame = binary.BigEndian.AppendUint16(frame, uint16(len(packet)))
	return append(frame, packet[:end]...), true
}

func expandVideo(encoded, buffer []byte) ([]byte, bool) {
	if len(encoded) < 2 || len(encoded) > fragmentSize {
		return nil, false
	}
	size := int(binary.BigEndian.Uint16(encoded[:2]))
	data := encoded[2:]
	if size > len(buffer) || size-len(data) < 16 {
		return nil, false
	}
	copy(buffer, data)
	clear(buffer[len(data):size])
	return buffer[:size], true
}

func readMediaPacket(ctx context.Context, socket *net.UDPConn, packet []byte, host bool) (int, *net.UDPAddr, error) {
	for {
		n, addr, err := socket.ReadFromUDP(packet)
		// A loopback UDP service may not be listening until a stream starts.
		if host && ctx.Err() == nil && (errors.Is(err, syscall.Errno(10054)) || errors.Is(err, syscall.ECONNREFUSED)) {
			time.Sleep(40 * time.Millisecond)
			continue
		}
		if err != nil || (n > 0 && n < len(packet)) {
			return n, addr, err
		}
	}
}

// Keep reading the encoder's socket while QUIC is waiting for send capacity.
// The queue discards old video in preference to replaying it after a stall.
func readLiveVideo(ctx context.Context, socket *net.UDPConn, queue chan videoPacket) {
	defer close(queue)
	var buffer [fragmentSize*2 + 1]byte
	var recovery recoveryFrame
	for {
		n, _, err := readMediaPacket(ctx, socket, buffer[:], true)
		if err != nil {
			return
		}
		packet := videoPacket{data: append([]byte(nil), buffer[:n]...), arrived: time.Now(), maxAge: recovery.packetAge(buffer[:n])}
		enqueueVideo(queue, packet)
	}
}

// The socket reader is the only producer. The sender may already have taken the oldest packet.
func enqueueVideo(queue chan videoPacket, packet videoPacket) {
	select {
	case queue <- packet:
		return
	default:
	}
	select {
	case <-queue:
	default:
	}
	queue <- packet
}

func (m *media) send(connection *quic.Conn, socket *net.UDPConn, index int, host bool) {
	var sequence uint32
	compact := host && udpPorts[index] == videoPort && connection.ConnectionState().TLS.NegotiatedProtocol == paddedVideoProtocol
	frame := make([]byte, headerSize, headerSize+fragmentSize)
	frame[0] = byte(index)
	sendPacket := func(packet []byte) bool {
		sequence++
		binary.BigEndian.PutUint32(frame[1:5], sequence)
		frame[5] = 0
		if compact {
			if short, ok := compactVideo(packet, frame); ok {
				return connection.SendDatagram(short) == nil
			}
		}
		if len(packet) <= fragmentSize {
			return connection.SendDatagram(append(frame, packet...)) == nil
		}
		frame[5] = 1
		if connection.SendDatagram(append(frame, packet[:fragmentSize]...)) == nil {
			frame[5] = 2
			return connection.SendDatagram(append(frame, packet[fragmentSize:]...)) == nil
		}
		return false
	}

	if host && udpPorts[index] == videoPort {
		queue := make(chan videoPacket, videoQueuePackets)
		go readLiveVideo(connection.Context(), socket, queue)
		var sending sendingFrame
		for packet := range queue {
			deadline := sending.deadline(packet)
			if time.Since(packet.arrived) <= deadline && sendPacket(packet.data) {
				sending.sent++
			}
		}
		return
	}

	var packet [fragmentSize*2 + 1]byte
	for {
		n, addr, err := readMediaPacket(connection.Context(), socket, packet[:], host)
		if err != nil {
			return
		}
		if !host {
			peer := &m.peers[index]
			peer.mu.Lock()
			peer.addr = addr
			peer.mu.Unlock()
		}
		sendPacket(packet[:n])
	}
}

type fragment struct {
	sequence uint32
	received time.Time
	data     [fragmentSize * 2]byte
	head     bool
	tail     int
}

func (m *media) receive(ctx context.Context, connection *quic.Conn, host bool) {
	// Recent fragments occupy fixed-size slots. A missing datagram is dropped,
	// without delaying subsequent video or control packets.
	var fragments [len(udpPorts)][64]fragment
	var expanded [2 * fragmentSize]byte
	compact := !host && connection.ConnectionState().TLS.NegotiatedProtocol == paddedVideoProtocol
	for {
		frame, err := connection.ReceiveDatagram(ctx)
		if err != nil {
			return
		}
		if len(frame) <= headerSize || len(frame) > headerSize+fragmentSize || int(frame[0]) >= len(udpPorts) || frame[5] > zeroTailVideo {
			continue
		}
		index, payload := frame[0], frame[headerSize:]
		if kind := frame[5]; kind == zeroTailVideo {
			if !compact || udpPorts[index] != videoPort {
				continue
			}
			var ok bool
			payload, ok = expandVideo(payload, expanded[:])
			if !ok {
				continue
			}
		} else if kind != 0 {
			sequence := binary.BigEndian.Uint32(frame[1:5])
			slot := &fragments[index][sequence%64]
			now := time.Now()
			if slot.sequence != sequence || now.Sub(slot.received) > 300*time.Millisecond {
				slot.sequence, slot.received, slot.head, slot.tail = sequence, now, false, 0
			}
			if kind == 1 {
				if len(payload) != fragmentSize {
					continue
				}
				copy(slot.data[:fragmentSize], payload)
				slot.head = true
			} else {
				copy(slot.data[fragmentSize:], payload)
				slot.tail = len(payload)
			}
			if !slot.head || slot.tail == 0 {
				continue
			}
			payload = slot.data[:fragmentSize+slot.tail]
			slot.head, slot.tail = false, 0
		}
		if host {
			_, _ = m.sockets[index].Write(payload)
		} else {
			peer := &m.peers[index]
			peer.mu.RLock()
			address := peer.addr
			peer.mu.RUnlock()
			if address != nil {
				_, _ = m.sockets[index].WriteToUDP(payload, address)
			}
		}
	}
}

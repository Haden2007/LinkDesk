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
	portOffset   = 10000
	fragmentSize = 1000
	// v3 can carry a 1024-byte GameStream packet with RTP and encryption
	// headers in one DATAGRAM. Reserve 74 bytes for QUIC overhead at MTU 1200.
	// Fragment offsets, compact payload limits and all non-video ports stay v1/v2.
	wholeVideoSize   = 1120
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
	talkOnly   bool
	dialTalk   func(*quic.Conn)
	irohPath   string
	video      *videoDelivery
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
	// Pin one local port group for all streams of this authenticated session.
	// The control protocol and the visitor's ports do not change.
	offset, err := hostRouteOffset()
	if err != nil {
		return fmt.Errorf("hostUnavailable: %w", err)
	}
	files.hostOffset = offset
	udp, err := openMedia(ctx, connection, true, clientEndpoint{offset: offset})
	if err != nil {
		return fmt.Errorf("hostUnavailable: %w", err)
	}
	defer udp.close()
	if files.clipboard != nil {
		files.clipboardGeneration = files.clipboard.begin()
		defer files.clipboard.end(files.clipboardGeneration)
	}
	if files.voice != nil {
		files.voiceSession = files.voice.attach(ctx, connection)
		defer files.voice.detach(files.voiceSession)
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
	if portIndex[0] == voiceRequest {
		acceptVoice(ctx, stream, files.voiceSession)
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
	target := loopback(tcpPorts[portIndex[0]] + files.hostOffset)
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
	// Some Windows installations reserve the default UDP range for virtual
	// networks. Keep TCP on its original ports and bind a complete alternate
	// loopback UDP group before notifying the desktop client.
	if err != nil && endpoint.offset == portOffset && endpoint.address.Equal(net.IPv4(127, 0, 0, 1)) {
		for _, base := range []int{37998, 35998, 33998} {
			alternate := endpoint
			alternate.offset = base - videoPort
			udp, err = openMedia(ctx, connection, false, alternate)
			if err == nil {
				path += " media=" + strconv.Itoa(base)
				break
			}
		}
	}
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
	if voice := endpoint.files.voice; voice != nil {
		session := voice.attach(ctx, connection)
		defer voice.detach(session)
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
	video   *videoDelivery
	sockets [len(udpPorts)]*net.UDPConn
	peers   [len(udpPorts)]mediaPeer
}

type mediaPeer struct {
	mu   sync.RWMutex
	addr *net.UDPAddr
}

func openMedia(ctx context.Context, connection *quic.Conn, host bool, endpoint clientEndpoint) (*media, error) {
	m := &media{video: endpoint.video}
	for index, port := range udpPorts {
		local := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}
		var socket *net.UDPConn
		var err error
		if host {
			socket, err = net.DialUDP("udp4", local, &net.UDPAddr{IP: local.IP, Port: port + endpoint.offset})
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
	start  time.Time
	batch  int
}

// One batch for short pictures, at most four scheduled gaps for a larger
// picture. Clear RTP exposes the FEC layout. Never parse encrypted payloads.
func videoBatch(p []byte) int {
	const minimum = 8
	if len(p) < 32 || encryptedVideo(p) || p[0] != 0x90 {
		return minimum
	}
	fec := binary.LittleEndian.Uint32(p[28:32])
	data, percent := int(fec>>22), int((fec>>4)&255)
	// A single small picture can fit its entire data portion in the first
	// 16 sends. Splitting it at eight delays decoding, and one brief outage
	// can then hit either of two bursts larger than its repair capacity.
	// Leave any parity beyond the first batch on the normal timer.
	if data > 0 && data <= 16 && p[27]>>6 == 0 {
		return 16
	}
	shards := (data + (data*percent+99)/100) * (1 + int(p[27]>>6))
	return max(minimum, (shards+4)/5)
}

// Anchor to encoder arrival, not the previous send. Normal upstream pacing,
// QUIC backpressure and a late socket reader all consume the same budget.
func (s *sendingFrame) delay(now time.Time) time.Duration {
	if !s.known || s.sent == 0 || s.sent%s.batch != 0 {
		return 0
	}
	gap := s.sent / s.batch
	if gap > 4 {
		return 0
	}
	return max(0, time.Duration(gap)*200*time.Microsecond-now.Sub(s.start))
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
		*s = sendingFrame{number: number, known: true, start: packet.arrived, batch: videoBatch(p)}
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

func mediaSender(alpn string, index int, host bool, send func([]byte) error) func([]byte) bool {
	var sequence uint32
	video := host && udpPorts[index] == videoPort
	compact := video && (alpn == paddedVideoProtocol || alpn == wholeVideoProtocol)
	whole := video && alpn == wholeVideoProtocol
	frame := make([]byte, headerSize, headerSize+wholeVideoSize)
	frame[0] = byte(index)
	return func(packet []byte) bool {
		sequence++
		binary.BigEndian.PutUint32(frame[1:5], sequence)
		frame[5] = 0
		if compact {
			if short, ok := compactVideo(packet, frame); ok {
				return send(short) == nil
			}
		}
		if len(packet) <= fragmentSize {
			return send(append(frame, packet...)) == nil
		}
		if whole && len(packet) <= wholeVideoSize {
			err := send(append(frame, packet...))
			if err == nil {
				return true
			}
			var tooLarge *quic.DatagramTooLargeError
			if !errors.As(err, &tooLarge) {
				return false
			}
			// The peer can advertise a smaller limit than our transport.
			whole = false
		}
		frame[5] = 1
		if send(append(frame, packet[:fragmentSize]...)) == nil {
			frame[5] = 2
			return send(append(frame, packet[fragmentSize:]...)) == nil
		}
		return false
	}
}

func (m *media) send(connection *quic.Conn, socket *net.UDPConn, index int, host bool) {
	sendPacket := mediaSender(connection.ConnectionState().TLS.NegotiatedProtocol, index, host, connection.SendDatagram)
	if host && udpPorts[index] == videoPort {
		queue := make(chan videoPacket, videoQueuePackets)
		go readLiveVideo(connection.Context(), socket, queue)
		sendLiveVideo(queue, sendPacket, connection.ConnectionState().TLS.NegotiatedProtocol == wholeVideoProtocol)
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

func sendLiveVideo(queue <-chan videoPacket, sendPacket func([]byte) bool, pace bool) {
	var sending sendingFrame
	var resumeAfter time.Time
	var lateWake bool
	for packet := range queue {
		deadline := sending.deadline(packet)
		now := time.Now()
		if pace && !now.Before(resumeAfter) {
			if delay := sending.delay(now); delay > 0 {
				time.Sleep(delay)
				woke := time.Now()
				// Coarse OS timers can cost more than an entire frame. Back
				// off instead of adding the same scheduling penalty every frame.
				overrun := woke.Sub(now) - delay
				if overrun > 2*time.Millisecond || (lateWake && overrun > time.Millisecond) {
					resumeAfter = woke.Add(10 * time.Second)
				}
				lateWake = overrun > time.Millisecond && !woke.Before(resumeAfter)
				now = woke
			}
		}
		if now.Sub(packet.arrived) <= deadline && sendPacket(packet.data) {
			sending.sent++
		}
	}
}

type fragment struct {
	sequence uint32
	received time.Time
	data     [fragmentSize * 2]byte
	head     bool
	tail     int
}

type mediaDecoder struct {
	fragments [len(udpPorts)][64]fragment
	expanded  [2 * fragmentSize]byte
	compact   bool
	whole     bool
}

func newMediaDecoder(alpn string, host bool) *mediaDecoder {
	return &mediaDecoder{
		compact: !host && (alpn == paddedVideoProtocol || alpn == wholeVideoProtocol),
		whole:   !host && alpn == wholeVideoProtocol,
	}
}

// The returned payload aliases the input or scratch space until the next call.
func (d *mediaDecoder) decode(frame []byte) (byte, []byte) {
	if len(frame) <= headerSize || int(frame[0]) >= len(udpPorts) {
		return 0, nil
	}
	index, kind, payload := frame[0], frame[5], frame[headerSize:]
	if kind == 0 {
		if len(payload) > fragmentSize && (!d.whole || udpPorts[index] != videoPort || len(payload) > wholeVideoSize) {
			return 0, nil
		}
		return index, payload
	}
	if len(payload) > fragmentSize || kind > zeroTailVideo {
		return 0, nil
	}
	if kind == zeroTailVideo {
		if !d.compact || udpPorts[index] != videoPort {
			return 0, nil
		}
		data, _ := expandVideo(payload, d.expanded[:])
		return index, data
	}
	if kind == 1 && len(payload) != fragmentSize {
		return 0, nil
	}
	sequence := binary.BigEndian.Uint32(frame[1:5])
	slot := &d.fragments[index][sequence%64]
	now := time.Now()
	// A late half must not evict a more recent packet in the same slot.
	// Signed subtraction also handles uint32 sequence wraparound.
	if now.Sub(slot.received) > 300*time.Millisecond || int32(sequence-slot.sequence) > 0 {
		slot.sequence, slot.received, slot.head, slot.tail = sequence, now, false, 0
	} else if slot.sequence != sequence || (!slot.head && slot.tail == 0) {
		return 0, nil // older sequence or an already completed pair
	}
	if kind == 1 {
		copy(slot.data[:fragmentSize], payload)
		slot.head = true
	} else {
		copy(slot.data[fragmentSize:], payload)
		slot.tail = len(payload)
	}
	if !slot.head || slot.tail == 0 {
		return 0, nil
	}
	packet := slot.data[:fragmentSize+slot.tail]
	slot.head, slot.tail = false, 0
	return index, packet
}

func (m *media) receive(ctx context.Context, connection *quic.Conn, host bool) {
	decoder := newMediaDecoder(connection.ConnectionState().TLS.NegotiatedProtocol, host)
	for {
		frame, err := connection.ReceiveDatagram(ctx)
		if err != nil {
			return
		}
		index, payload := decoder.decode(frame)
		if payload == nil {
			continue
		}
		if !host && m.video != nil && udpPorts[index] == videoPort {
			m.video.record(binary.BigEndian.Uint32(frame[1:5]))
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

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"syscall"
	"time"

	"github.com/quic-go/quic-go"
)

const (
	portOffset   = 10000
	fragmentSize = 1000
	headerSize   = 6
	videoPort    = 47998
	videoMaxAge  = 45 * time.Millisecond
)

var tcpPorts = [...]int{47989, 47984, 48010}
var udpPorts = [...]int{videoPort, 47999, 48000, 48002}

type clientEndpoint struct {
	address   net.IP
	offset    int
	onConnect func(*quic.Conn)
}

func loopback(port int) *net.TCPAddr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
}

func serveHost(parent context.Context, connection *quic.Conn, path string, emit reporter) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	udp, err := openMedia(ctx, connection, true, clientEndpoint{})
	if err != nil {
		return fmt.Errorf("hostUnavailable: %w", err)
	}
	defer udp.close()
	emit("connected", path)
	for {
		stream, err := connection.AcceptStream(ctx)
		if err != nil {
			return err
		}
		go handleHostStream(ctx, stream)
	}
}

func handleHostStream(ctx context.Context, stream *quic.Stream) {
	defer stream.CancelRead(0)
	defer stream.Close()
	_ = stream.SetDeadline(time.Now().Add(8 * time.Second))
	var portIndex [1]byte
	if _, err := io.ReadFull(stream, portIndex[:]); err != nil || int(portIndex[0]) >= len(tcpPorts) {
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
	for {
		n, _, err := readMediaPacket(ctx, socket, buffer[:], true)
		if err != nil {
			return
		}
		packet := videoPacket{data: append([]byte(nil), buffer[:n]...), arrived: time.Now()}
		select {
		case queue <- packet:
			continue
		default:
		}
		select {
		case <-queue:
		default:
		}
		queue <- packet
	}
}

func (m *media) send(connection *quic.Conn, socket *net.UDPConn, index int, host bool) {
	var sequence uint32
	frame := make([]byte, headerSize, headerSize+fragmentSize)
	frame[0] = byte(index)
	sendPacket := func(packet []byte) {
		sequence++
		binary.BigEndian.PutUint32(frame[1:5], sequence)
		frame[5] = 0
		if len(packet) <= fragmentSize {
			_ = connection.SendDatagram(append(frame, packet...))
			return
		}
		frame[5] = 1
		if connection.SendDatagram(append(frame, packet[:fragmentSize]...)) == nil {
			frame[5] = 2
			_ = connection.SendDatagram(append(frame, packet[fragmentSize:]...))
		}
	}

	if host && udpPorts[index] == videoPort {
		queue := make(chan videoPacket, 128)
		go readLiveVideo(connection.Context(), socket, queue)
		for packet := range queue {
			if time.Since(packet.arrived) <= videoMaxAge {
				sendPacket(packet.data)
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
	for {
		frame, err := connection.ReceiveDatagram(ctx)
		if err != nil {
			return
		}
		if len(frame) <= headerSize || len(frame) > headerSize+fragmentSize || int(frame[0]) >= len(udpPorts) || frame[5] > 2 {
			continue
		}
		index, payload := frame[0], frame[headerSize:]
		if kind := frame[5]; kind != 0 {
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

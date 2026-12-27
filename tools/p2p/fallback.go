package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
)

// A fresh identity for this single offer or answer. Only the public half is
// inside the authenticated fixed mailbox. Old clients ignore the optional field.
type fallbackIdentity struct {
	program string
	seed    []byte
}

func offerFallback(local *ticket, host bool, remote ticket, signal *signalClient, programs ...string) fallbackIdentity {
	if signal == nil || !signal.fixed || (!host && len(remote.IrohPacketV1) != ed25519.PublicKeySize) || os.Getenv("LINKDESK_DIRECT_ONLY") == "1" {
		return fallbackIdentity{}
	}
	var file string
	switch runtime.GOOS {
	case "windows":
		self, err := os.Executable()
		if err != nil {
			return fallbackIdentity{}
		}
		file = filepath.Join(filepath.Dir(self), "LinkDeskIroh.exe")
	case "android":
		// Only the APK's extracted executable. This local path comes from
		// ApplicationInfo.nativeLibraryDir, never from the invitation.
		if host || len(programs) != 1 || !filepath.IsAbs(programs[0]) ||
			filepath.Clean(programs[0]) != programs[0] || filepath.Base(programs[0]) != "liblinkdesk_iroh.so" {
			return fallbackIdentity{}
		}
		file = programs[0]
		if stat, err := os.Lstat(file); err != nil || !stat.Mode().IsRegular() || stat.Mode()&0111 == 0 {
			return fallbackIdentity{}
		}
	default:
		return fallbackIdentity{}
	}
	if stat, err := os.Stat(file); err != nil || !stat.Mode().IsRegular() {
		return fallbackIdentity{}
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fallbackIdentity{}
	}
	local.IrohPacketV1 = pub
	return fallbackIdentity{file, priv.Seed()}
}

type sessionDial func(context.Context) (*quic.Conn, string, error)

func withFallback(ctx context.Context, enabled bool, budget time.Duration, primary, backup sessionDial) (*quic.Conn, string, error) {
	if !enabled {
		return primary(ctx)
	}
	direct, cancel := context.WithTimeout(ctx, budget)
	conn, path, err := primary(direct)
	timedOut := errors.Is(direct.Err(), context.DeadlineExceeded)
	cancel()
	if err == nil || ctx.Err() != nil || (!strings.HasPrefix(err.Error(), "iceFailed:") && err.Error() != "iceFailed" && !(timedOut && errors.Is(err, context.DeadlineExceeded))) {
		return conn, path, err
	}
	retry, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	return backup(retry)
}

// Frame the original encrypted QUIC datagrams over the child process's private
// pipes. net.Pipe provides deadlines without opening any additional UDP port.
type packetPipe struct {
	net.Conn
	peer  net.Addr
	write sync.Mutex
}

func (p *packetPipe) LocalAddr() net.Addr { return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1} }
func (p *packetPipe) ReadFrom(b []byte) (int, net.Addr, error) {
	var h [2]byte
	if _, err := io.ReadFull(p.Conn, h[:]); err != nil {
		return 0, nil, err
	}
	n := int(binary.BigEndian.Uint16(h[:]))
	if n < 1 || n > 2048 || n > len(b) {
		p.Close()
		return 0, nil, io.ErrShortBuffer
	}
	_, err := io.ReadFull(p.Conn, b[:n])
	if err != nil {
		p.Close()
		return 0, nil, err
	}
	return n, p.peer, nil
}
func (p *packetPipe) WriteTo(b []byte, addr net.Addr) (int, error) {
	if addr == nil || addr.String() != p.peer.String() || len(b) == 0 || len(b) > 2048 {
		return 0, errors.New("invalid packet")
	}
	frame := make([]byte, len(b)+2)
	binary.BigEndian.PutUint16(frame, uint16(len(b)))
	copy(frame[2:], b)
	p.write.Lock()
	defer p.write.Unlock()
	if _, err := p.Conn.Write(frame); err != nil {
		return 0, err
	}
	return len(b), nil
}

func (id fallbackIdentity) dial(ctx context.Context, host bool, remote ticket, cert tls.Certificate, settings *quic.Config, relayOnly bool) (*quic.Conn, string, error) {
	if len(id.seed) != 32 || len(remote.IrohPacketV1) != 32 {
		return nil, "", errors.New("invalidCode")
	}
	role := "packet-client"
	if host {
		role = "packet-host"
	}
	// ctx is the handshake deadline, not the lifetime of the resulting tunnel.
	process, kill := context.WithCancel(context.Background())
	cmd := exec.CommandContext(process, id.program, role)
	hidePacketWindow(cmd)
	input, err := cmd.StdinPipe()
	if err != nil {
		kill()
		return nil, "", err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		input.Close()
		kill()
		return nil, "", err
	}
	if err = cmd.Start(); err != nil {
		input.Close()
		output.Close()
		kill()
		return nil, "", errors.New("fallbackUnavailable")
	}
	done := make(chan struct{})
	a, b := net.Pipe()
	p := &packetPipe{Conn: a, peer: &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 2}}
	go func() { defer close(done); _ = cmd.Wait(); _ = b.Close() }()
	cleanup := func() {
		p.Close()
		b.Close()
		// The writer closes stdin, allowing the helper to send a graceful
		// close before forced termination. Bound the wait for blocked pipes.
		select {
		case <-done:
		case <-time.After(1500 * time.Millisecond):
			kill()
			<-done
		}
		kill()
		input.Close()
		output.Close()
	}
	keep := false
	defer func() {
		if !keep {
			cleanup()
		}
	}()
	abort := context.AfterFunc(ctx, kill)
	defer abort()
	var handshake [65]byte
	if relayOnly {
		handshake[0] = 1
	}
	copy(handshake[1:33], id.seed)
	copy(handshake[33:], remote.IrohPacketV1)
	if _, err = input.Write(handshake[:]); err != nil {
		return nil, "", errors.New("fallbackUnavailable")
	}
	clear(handshake[:])
	var mode [1]byte
	if _, err = io.ReadFull(output, mode[:]); err != nil || (mode[0] != 1 && mode[0] != 2) {
		return nil, "", errors.New("fallbackUnavailable")
	}
	go func() { _, _ = io.Copy(input, b); input.Close() }()
	go func() { _, _ = io.Copy(b, output); b.Close() }()
	tlsConfig := directTLSConfig(cert, remote.Pin, host)
	var conn *quic.Conn
	var listener *quic.Listener
	if host {
		listener, err = quic.Listen(p, tlsConfig, settings)
		if err == nil {
			conn, err = listener.Accept(ctx)
		}
	} else {
		conn, err = quic.Dial(ctx, p, p.peer, tlsConfig, settings)
	}
	if err != nil {
		if listener != nil {
			listener.Close()
		}
		return nil, "", fmt.Errorf("authenticationFailed: %w", err)
	}
	if !abort() || ctx.Err() != nil {
		conn.CloseWithError(0, "cancelled")
		if listener != nil {
			listener.Close()
		}
		return nil, "", context.Canceled
	}
	keep = true
	go func() {
		select {
		case <-done:
			conn.CloseWithError(0, "route ended")
		case <-conn.Context().Done():
		}
		cleanup()
		if listener != nil {
			listener.Close()
		}
	}()
	path := "iroh-relay"
	if mode[0] == 1 {
		path = "iroh-direct"
	}
	return conn, path, nil
}

func (id fallbackIdentity) enabled(local, remote ticket) bool {
	return len(id.seed) == 32 && len(remote.IrohPacketV1) == 32 && !bytes.Equal(local.IrohPacketV1, remote.IrohPacketV1)
}

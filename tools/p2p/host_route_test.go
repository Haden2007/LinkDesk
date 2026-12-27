package main

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

func TestHostRouteMarker(t *testing.T) {
	p := filepath.Join(t.TempDir(), "linkdesk-stream.port")
	if off, err := readHostRoute(p); off != 0 || err != nil {
		t.Fatalf("legacy layout: %d, %v", off, err)
	}
	write := func(value string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for text, base := range map[string]int{"47989": 47989, "42989": 42989, "40989": 40989, "31989": 31989, "29989": 29989} {
		write(text)
		off, err := readHostRoute(p)
		if err != nil || tcpPorts[0]+off != base || tcpPorts[1]+off != base-5 || tcpPorts[2]+off != base+21 {
			t.Fatalf("invalid TCP mapping for %s: %d, %v", text, off, err)
		}
		for i, delta := range []int{9, 10, 11, 13} {
			if udpPorts[i]+off != base+delta {
				t.Fatalf("invalid UDP mapping %s [%d]", text, i)
			}
		}
	}
	for _, text := range []string{"", "0", "47990", "65535", "42989\n", " 42989", "42989\x00", "-5000", "12345", "127.0.0.1:42989"} {
		write(text)
		if _, err := readHostRoute(p); err == nil {
			t.Fatalf("accepted %q", text)
		}
	}
	if _, err := readHostRoute(t.TempDir()); err == nil {
		t.Fatal("directory treated as missing marker")
	}
}

// Use ephemeral loopback sockets, never an unrelated service on a real PC.
func TestHostRouteTunnel(t *testing.T) {
	for id, port := range tcpPorts {
		listener, err := net.ListenTCP("tcp4", loopback(0))
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		off := listener.Addr().(*net.TCPAddr).Port - port
		conn := resumeTestLink(t, ctx, func(stream *quic.Stream) {
			handleHostStream(ctx, stream, filePermissions{hostOffset: off}, func(string, string) {})
		})
		defer conn.CloseWithError(0, "")
		stream, err := conn.OpenStreamSync(ctx)
		if err != nil {
			t.Fatal(err)
		}
		deadline, _ := ctx.Deadline()
		_ = stream.SetDeadline(deadline)
		_ = listener.SetDeadline(deadline)
		if _, err := stream.Write([]byte{byte(id), 17}); err != nil {
			t.Fatal(err)
		}
		peer, err := listener.AcceptTCP()
		if err != nil {
			t.Fatal(err)
		}
		defer peer.Close()
		_ = peer.SetDeadline(deadline)
		var got [1]byte
		if _, err = io.ReadFull(peer, got[:]); err != nil || got[0] != 17 {
			t.Fatal("not routed", err)
		}
		if _, err = peer.Write([]byte{42}); err != nil {
			t.Fatal(err)
		}
		var reply [2]byte
		if _, err = io.ReadFull(stream, reply[:]); err != nil || reply != [2]byte{1, 42} {
			t.Fatal("bad ack/echo", reply, err)
		}
		_ = stream.Close()
		_ = peer.Close()
		_ = conn.CloseWithError(0, "")
		cancel()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	conn := resumeTestLink(t, ctx, func(*quic.Stream) {})
	defer conn.CloseWithError(0, "")
	m, err := openMedia(ctx, conn, true, clientEndpoint{offset: -5000})
	if err != nil {
		t.Fatal(err)
	}
	defer m.close()
	for i, socket := range m.sockets {
		remote := socket.RemoteAddr().(*net.UDPAddr)
		if !remote.IP.Equal(net.IPv4(127, 0, 0, 1)) || remote.Port != udpPorts[i]-5000 {
			t.Fatalf("UDP %d: unexpected destination %s", i, remote)
		}
	}
}

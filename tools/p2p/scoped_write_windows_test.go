package main

import (
	"net"
	"testing"
	"time"
)

func TestScopedWinsockWriterUsesTheBoundSocket(t *testing.T) {
	listen := func() *net.UDPConn {
		socket, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback})
		if err != nil {
			t.Skipf("IPv6 loopback unavailable: %v", err)
		}
		t.Cleanup(func() { _ = socket.Close() })
		return socket
	}
	sender, receiver := listen(), listen()
	peer := receiver.LocalAddr().(*net.UDPAddr)
	write := scopedPeerWriter(sender, peer)
	if write == nil {
		t.Fatal("could not exercise the Winsock send path")
	}
	if err := receiver.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	payload := []byte("scoped writer regression test")
	if n, err := write(payload); err != nil || n != len(payload) {
		t.Fatalf("Winsock send returned %d bytes, %v", n, err)
	}
	buffer := make([]byte, 128)
	n, from, err := receiver.ReadFromUDP(buffer)
	if err != nil || string(buffer[:n]) != string(payload) || from.String() != sender.LocalAddr().String() {
		t.Fatalf("unexpected packet (%d bytes from %v): %v", n, from, err)
	}
}

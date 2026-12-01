package main

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestLiveVideoQueueKeepsNewestPackets(t *testing.T) {
	socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	sender, err := net.DialUDP("udp4", nil, socket.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	for _, value := range []byte{1, 2, 3} {
		if _, err := sender.Write([]byte{value}); err != nil {
			t.Fatal(err)
		}
	}
	if err := socket.SetReadDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}

	queue := make(chan videoPacket, 2)
	readLiveVideo(context.Background(), socket, queue)

	var retained []byte
	for packet := range queue {
		retained = append(retained, packet.data[0])
	}
	if len(retained) != 2 || retained[0] != 2 || retained[1] != 3 {
		t.Fatalf("retained %v, want [2 3]", retained)
	}
}

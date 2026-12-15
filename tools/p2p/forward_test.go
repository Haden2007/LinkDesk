package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"testing"
	"time"
)

func TestCompactVideoRestoresOriginalPacket(t *testing.T) {
	for _, size := range []int{16, 944, fragmentSize, fragmentSize + 1, 2 * fragmentSize} {
		for _, tail := range []int{0, 8, 15, 16, 50, size} {
			if tail > size {
				continue
			}
			packet := bytes.Repeat([]byte{0x93}, size)
			clear(packet[size-tail:])
			frame := make([]byte, headerSize, headerSize+fragmentSize)
			frame[4] = 77
			encoded, ok := compactVideo(packet, frame)
			want := tail >= 16 && size-tail+2 <= fragmentSize
			if ok != want {
				t.Fatalf("size %d tail %d: compact=%t", size, tail, ok)
			}
			if !ok {
				continue
			}
			if encoded[4] != 77 || encoded[5] != zeroTailVideo || len(encoded) != headerSize+2+size-tail {
				t.Fatal("invalid compact video header or size")
			}
			scratch := bytes.Repeat([]byte{0xfe}, 2*fragmentSize)
			got, valid := expandVideo(encoded[headerSize:], scratch)
			if !valid || !bytes.Equal(packet, got) {
				t.Fatalf("round trip failed for %d bytes with %d zeros", size, tail)
			}
		}
	}
}

func TestExpandVideoRejectsInvalidLengths(t *testing.T) {
	for _, payload := range [][]byte{nil, {0}, {0, 0}, {0, 10, 3}, {0, 16, 3}, {0xff, 0xff}, make([]byte, fragmentSize+1)} {
		if _, ok := expandVideo(payload, make([]byte, 2*fragmentSize)); ok {
			t.Fatal("accepted invalid padding or size")
		}
	}
}

func TestRecoveryDeadlineAppliesOnlyToShardsOfRecoveryPicture(t *testing.T) {
	var recovery recoveryFrame
	p := make([]byte, 48)
	p[0], p[24], p[32] = 0x90, 0x05, 1
	for _, picture := range []byte{2, 5} {
		binary.LittleEndian.PutUint32(p[20:], 26)
		p[24], p[27], p[35] = 0x05, 0, picture
		binary.LittleEndian.PutUint32(p[28:], 6<<22)
		if recovery.packetAge(p) != recoveryMaxAge {
			t.Fatal("first recovery shard expired early")
		}
		p[24], p[27] = 0, 0x10
		binary.LittleEndian.PutUint32(p[28:], 6<<22|7<<12)
		if recovery.packetAge(p) != recoveryMaxAge {
			t.Fatal("recovery parity lost its deadline")
		}
		binary.LittleEndian.PutUint32(p[20:], 27)
		if recovery.packetAge(p) != videoMaxAge {
			t.Fatal("normal picture inherited recovery deadline")
		}
	}
	p[24], p[27], p[35] = 0x05, 0, 1
	binary.LittleEndian.PutUint32(p[28:], 4<<22)
	if recovery.packetAge(p) != videoMaxAge {
		t.Fatal("P-picture received recovery deadline")
	}
	p[35], p[11] = 2, 'V'
	if recovery.packetAge(p) != videoMaxAge || recovery.packetAge(p[:8]) != videoMaxAge {
		t.Fatal("classified opaque or truncated video")
	}
}

func TestStartDeadlineReservesTimeForPartiallySentFrames(t *testing.T) {
	for _, encrypted := range []bool{false, true} {
		var sending sendingFrame
		p := videoPacket{data: make([]byte, 40), maxAge: videoMaxAge}
		p.data[0] = 0x90
		frame := p.data[20:24]
		if encrypted {
			p.data[11] = 'V'
			frame = p.data[12:16]
		}
		binary.LittleEndian.PutUint32(frame, ^uint32(0))
		for n, want := range []time.Duration{videoStartMaxAge, videoStartMaxAge, videoMaxAge} {
			if got := sending.deadline(p); got != want {
				t.Fatalf("encrypted=%t submitted=%d: deadline %v, want %v", encrypted, n, got, want)
			}
			sending.sent++
		}
		binary.LittleEndian.PutUint32(frame, 0)
		if sending.deadline(p) != videoStartMaxAge || sending.sent != 0 {
			t.Fatal("new frame inherited budget across wraparound")
		}
		p.maxAge = recoveryMaxAge
		if sending.deadline(p) != recoveryMaxAge {
			t.Fatal("shortened recovery frame deadline")
		}
		p.maxAge = videoMaxAge
		if sending.deadline(videoPacket{data: []byte{0x90}, maxAge: videoMaxAge}) != videoMaxAge {
			t.Fatal("shortened unrecognized packet deadline")
		}
		sending.sent++ // The unknown packet was sent.
		if sending.deadline(p) != videoStartMaxAge || sending.sent != 0 {
			t.Fatal("an unknown packet was credited to frame zero")
		}
	}
}

func TestFreshFECBlockSurvivesSenderWakeup(t *testing.T) {
	queue := make(chan videoPacket, videoQueuePackets)
	// Retire an older frame as the encoder emits a picture spanning four full FEC blocks.
	for i := 0; i < 32; i++ {
		enqueueVideo(queue, videoPacket{arrived: time.Now().Add(-2 * videoMaxAge)})
	}
	fresh := time.Now()
	for i := 0; i < 4*255; i++ {
		enqueueVideo(queue, videoPacket{data: []byte{byte(i)}, arrived: fresh})
	}
	close(queue)
	count := 0
	for packet := range queue {
		if packet.arrived.Before(fresh) {
			continue
		}
		if packet.data[0] != byte(count) {
			t.Fatalf("missing shard %d, got %d", count, packet.data[0])
		}
		count++
	}
	if count != 4*255 {
		t.Fatalf("got %d shards from the fresh block", count)
	}
}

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

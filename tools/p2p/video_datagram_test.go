package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math/rand"
	"sort"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

func TestVideoDelivery(t *testing.T) {
	for _, start := range []uint32{1, 0xfffffff0} {
		var v videoDelivery
		for _, i := range []uint32{0, 2, 3, 2, 1, 5, 6, 63} {
			v.record(start + i)
		}
		if n, miss := v.snapshot(); n != 0 || miss != 0 {
			t.Fatal("counted loss inside reorder window")
		}
		v.record(start + 70)
		v.record(start + 4) // too late to affect settled loss
		if n, miss := v.snapshot(); n != 7 || miss != 1 {
			t.Fatalf("settled %d, missing %d", n, miss)
		}
		v.record(start + 200)
		if n, miss := v.snapshot(); n != 137 || miss != 129 {
			t.Fatalf("large jump: settled %d, missing %d", n, miss)
		}
	}
}

func TestVideoQueueModel(t *testing.T) {
	// Deterministic queue with room for 16 packets and one departure
	// every 25 us. Evaluate only the schedule, without an OS timer.
	for _, pace := range []bool{false, true} {
		var frame sendingFrame
		start := time.Now()
		now := start
		body := make([]byte, 992)
		body[0] = 0x90
		binary.LittleEndian.PutUint32(body[28:], 32<<22|25<<4)
		frame.deadline(videoPacket{data: body, arrived: start, maxAge: videoMaxAge})
		dropped, queued := 0, 0
		transmit := mediaSender(wholeVideoProtocol, 0, true, func(b []byte) error {
			if queued == 16 {
				dropped++
			} else {
				queued++
			}
			return nil
		})
		for range 40 {
			if pace {
				d := frame.delay(now)
				queued = max(0, queued-int(d/(25*time.Microsecond)))
				now = now.Add(d)
			}
			if !transmit(body) {
				t.Fatal("failed to enqueue")
			}
			frame.sent++
		}
		if (pace && dropped != 0) || (!pace && dropped != 24) {
			t.Fatalf("paced=%t drops=%d", pace, dropped)
		}
	}
}

func TestSmallPictureTiming(t *testing.T) {
	start := time.Now()
	for data := 1; data <= 16; data++ {
		body := make([]byte, 992)
		body[0] = 0x90
		binary.LittleEndian.PutUint32(body[28:], uint32(data)<<22|20<<4)
		var frame sendingFrame
		frame.deadline(videoPacket{data: body, arrived: start, maxAge: videoMaxAge})
		for i := range data {
			frame.sent = i
			if frame.delay(start) != 0 {
				t.Fatalf("paused before data shard %d of %d", i, data)
			}
		}
		frame.sent = 16
		if frame.delay(start) != 200*time.Microsecond {
			t.Fatal("excess parity no longer paced")
		}
		body[27] = 0x40
		if videoBatch(body) != 8 {
			t.Fatal("multi-block frame treated as a small frame")
		}
		body[27] = 0
		body[11] = 'V'
		if videoBatch(body) != 8 {
			t.Fatal("ciphertext treated as a small frame")
		}
	}
}

func TestVideoBatchTiming(t *testing.T) {
	start := time.Now()
	body := make([]byte, 992)
	body[0] = 0x90
	binary.LittleEndian.PutUint32(body[28:], 32<<22|25<<4) // 32 data and 8 parity
	var frame sendingFrame
	frame.deadline(videoPacket{data: body, arrived: start, maxAge: videoMaxAge})
	for i := 0; i < 40; i++ {
		frame.sent = i
		wait := frame.delay(start)
		if (i > 0 && i%8 == 0) != (wait > 0) || wait > 800*time.Microsecond {
			t.Fatalf("%d: unexpected wait %s", i, wait)
		}
		if frame.delay(start.Add(time.Millisecond)) != 0 {
			t.Fatal("double paced a late packet")
		}
	}
	body[27] = 0xc0
	if videoBatch(body) != 32 {
		t.Fatal("four-block frame did not spread over five batches")
	}
	body[11] = 'V'
	if videoBatch(body) != 8 {
		t.Fatal("read shard count from ciphertext")
	}
	frame.deadline(videoPacket{data: []byte{1}, arrived: start})
	if frame.delay(start) != 0 {
		t.Fatal("unrecognized packet was paced")
	}
}

func TestVideoBurstSchedule(t *testing.T) {
	// Measure enqueue times at the QUIC boundary, not on-air transmission.
	for _, pace := range []bool{false, true} {
		const frames = 80
		const count = 40
		var spans, peaks []int
		queue := make(chan videoPacket, count)
		ack := make(chan struct{}, 1)
		closed := make(chan struct{})
		go func() {
			defer close(closed)
			var times [count]time.Time
			i := 0
			sendLiveVideo(queue, func(data []byte) bool {
				times[i] = time.Now()
				i++
				if i == count {
					peak, left := 0, 0
					for right, at := range times {
						for at.Sub(times[left]) >= 200*time.Microsecond {
							left++
						}
						peak = max(peak, right-left+1)
					}
					peaks = append(peaks, peak)
					spans = append(spans, int(times[count-1].Sub(times[0]).Microseconds()))
					i = 0
					ack <- struct{}{}
				}
				return true
			}, pace)
		}()
		for id := 1; id <= frames; id++ {
			body := make([]byte, 992)
			body[0] = 0x90
			binary.LittleEndian.PutUint32(body[20:], uint32(id))
			binary.LittleEndian.PutUint32(body[28:], 32<<22|25<<4)
			p := videoPacket{data: body, arrived: time.Now(), maxAge: time.Second}
			for range count {
				queue <- p
			}
			select {
			case <-ack:
			case <-time.After(2 * time.Second):
				close(queue)
				t.Fatal("video send stalled")
			}
		}
		close(queue)
		<-closed
		sort.Ints(peaks)
		sort.Ints(spans)
		t.Logf("paced=%t median peak packets/200us=%d, frame spread median=%d us, P95=%d us", pace, peaks[frames/2], spans[frames/2], spans[frames*95/100-1])
	}
}

func TestVideoALPNRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name           string
		server, client []string
		want           string
	}{
		{"new", nil, nil, wholeVideoProtocol},
		{"olderHost", []string{paddedVideoProtocol, protocol}, nil, paddedVideoProtocol},
		{"olderViewer", nil, []string{paddedVideoProtocol, protocol}, paddedVideoProtocol},
		{"legacy", nil, []string{protocol}, protocol},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			hostCert, hostPin, err := certificate()
			if err != nil {
				t.Fatal(err)
			}
			clientCert, clientPin, err := certificate()
			if err != nil {
				t.Fatal(err)
			}
			serverTLS, clientTLS := directTLSConfig(hostCert, clientPin, true), directTLSConfig(clientCert, hostPin, false)
			if tc.server != nil {
				serverTLS.NextProtos = tc.server
			}
			if tc.client != nil {
				clientTLS.NextProtos = tc.client
			}
			listener, err := quic.ListenAddr("127.0.0.1:0", serverTLS, directQUICConfig(false))
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			viewer, err := quic.DialAddr(ctx, listener.Addr().String(), clientTLS, directQUICConfig(true))
			if err != nil {
				t.Fatal(err)
			}
			defer viewer.CloseWithError(0, "")
			host, err := listener.Accept(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer host.CloseWithError(0, "")
			if host.ConnectionState().TLS.NegotiatedProtocol != tc.want || viewer.ConnectionState().TLS.NegotiatedProtocol != tc.want {
				t.Fatal("protocol mismatch")
			}
			decoder := newMediaDecoder(tc.want, false)
			n := 0
			send := mediaSender(tc.want, 0, true, func(frame []byte) error {
				n++
				return host.SendDatagram(frame)
			})
			for _, size := range []int{944, 992, 1000, 1001, 1040, 1072, 1120, 1121, 1440, 2000} {
				body := bytes.Repeat([]byte{0x82}, size)
				n = 0
				if !send(body) {
					t.Fatalf("send %d failed", size)
				}
				want := 1
				if size > fragmentSize && (tc.want != wholeVideoProtocol || size > wholeVideoSize) {
					want = 2
				}
				if n != want {
					t.Fatalf("%d bytes: sent %d datagrams, want %d", size, n, want)
				}
				for j := 0; j < n; j++ {
					wire, err := viewer.ReceiveDatagram(ctx)
					if err != nil {
						t.Fatal(err)
					}
					port, data := decoder.decode(wire)
					if j < n-1 && data != nil {
						t.Fatal("partial packet delivered")
					}
					if j == n-1 && (port != 0 || !bytes.Equal(body, data)) {
						t.Fatalf("corrupt %d-byte packet", size)
					}
				}
			}
		})
	}
}

func TestWholeVideoNegotiationLimits(t *testing.T) {
	large := bytes.Repeat([]byte{7}, wholeVideoSize)
	probe := make([]byte, headerSize+len(large))
	for _, tc := range []struct {
		alpn  string
		host  bool
		index byte
	}{
		{protocol, false, 0}, {paddedVideoProtocol, false, 0}, {wholeVideoProtocol, true, 0}, {wholeVideoProtocol, false, 1},
	} {
		d := newMediaDecoder(tc.alpn, tc.host)
		probe[0] = tc.index
		if _, data := d.decode(probe); data != nil {
			t.Fatal("accepted oversized legacy or non-video packet")
		}
	}
	d := newMediaDecoder(wholeVideoProtocol, false)
	probe[0] = 0
	if _, data := d.decode(append(probe, 0)); data != nil {
		t.Fatal("accepted oversized v3 packet")
	}
	var attempts, received int
	send := mediaSender(wholeVideoProtocol, 0, true, func(p []byte) error {
		if len(p) > fragmentSize+headerSize {
			attempts++
			return &quic.DatagramTooLargeError{MaxDatagramPayloadSize: fragmentSize + headerSize}
		}
		if _, data := d.decode(p); data != nil {
			if !bytes.Equal(data, large) {
				t.Fatal("fallback changed data")
			}
			received++
		}
		return nil
	})
	if !send(large) || !send(large) || attempts != 1 || received != 2 {
		t.Fatal("failed to remember smaller peer limit")
	}
	calls := 0
	fail := mediaSender(wholeVideoProtocol, 0, true, func([]byte) error { calls++; return errors.New("closed") })
	if fail(large) || calls != 1 {
		t.Fatal("retried after transport failure")
	}
}

func TestLateFragmentCannotEvictNewerTail(t *testing.T) {
	d := newMediaDecoder(wholeVideoProtocol, false)
	pair := func(seq uint32, kind byte) []byte {
		frame := make([]byte, headerSize+fragmentSize)
		binary.BigEndian.PutUint32(frame[1:5], seq)
		frame[5], frame[6] = kind, byte(seq)
		return frame
	}
	for _, seq := range []uint32{65, 2} {
		d = newMediaDecoder(wholeVideoProtocol, false)
		for _, wire := range [][]byte{pair(seq, 2), pair(seq-64, 1), pair(seq-64, 2)} {
			if _, out := d.decode(wire); out != nil {
				t.Fatal("premature delivery")
			}
		}
		if _, out := d.decode(pair(seq, 1)); len(out) != 2000 || out[0] != byte(seq) || out[1000] != byte(seq) {
			t.Fatal("newer packet lost")
		}
		d.decode(pair(seq, 1))
		if _, out := d.decode(pair(seq, 2)); out != nil {
			t.Fatal("duplicate delivery")
		}
	}
}

// Inject loss below the media encoder but above QUIC. This counts intact RTP
// packets, not decoded frames or application-visible loss after Sunshine FEC.
func TestVideoDatagramLossModel(t *testing.T) {
	const count = 10000
	for _, size := range []int{992, 1072, 1440} {
		baseline := 0
		for _, alpn := range []string{paddedVideoProtocol, wholeVideoProtocol} {
			d := newMediaDecoder(alpn, false)
			rng := rand.New(rand.NewSource(1729))
			body := bytes.Repeat([]byte{0xa6}, size)
			sent, intact := 0, 0
			send := mediaSender(alpn, 0, true, func(wire []byte) error {
				sent++
				if rng.Intn(100) < 2 {
					return nil
				}
				if _, data := d.decode(wire); data != nil {
					if !bytes.Equal(body, data) {
						t.Fatalf("corrupt packet at %d", sent)
					}
					intact++
				}
				return nil
			})
			for i := range count {
				binary.BigEndian.PutUint32(body, uint32(i))
				if !send(body) {
					t.Fatal("send failed")
				}
			}
			t.Logf("%s RTP=%d bytes, datagrams=%d intact=%d/%d", alpn, size, sent, intact, count)
			if alpn == paddedVideoProtocol {
				baseline = intact
				continue
			}
			if size == 1072 {
				if sent != count || intact <= baseline {
					t.Fatal("expected fewer datagrams and improved delivery")
				}
			} else if intact != baseline {
				t.Fatal("unchanged sizes must have equal delivery")
			}
		}
	}
}

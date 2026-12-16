package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

var traceTime = time.Now

// Like the direct connection's generic packet transport, don't expose GSO or
// batch writes. Record only large UDP writes after the handshake. At MTU 1200
// a 992-byte video payload takes exactly one encrypted packet.
type videoWriteTrace struct {
	net.PacketConn
	mu     sync.Mutex
	armed  bool
	writes []time.Time
}

func (w *videoWriteTrace) WriteTo(p []byte, peer net.Addr) (int, error) {
	if len(p) >= 992+headerSize {
		w.mu.Lock()
		if w.armed {
			w.writes = append(w.writes, traceTime())
		}
		w.mu.Unlock()
	}
	return w.PacketConn.WriteTo(p, peer)
}

// Sweep a single periodic outage across every phase of a nominal 120 Hz
// interval, including the quiet part. Do not condition on losing a packet.
// For each trace emit the exact erasure pattern for nanors, not just a count.
const timingPeriod = time.Second / 120

func timedErasures(offsets []time.Duration, parity int, gap time.Duration, mask, expected *bytes.Buffer) []time.Duration {
	const period = timingPeriod
	// Only the two edges of a packet's loss interval can change the mask.
	// Integrate these spans exactly so a short gap cannot alias a sample grid.
	edges := []time.Duration{0, period}
	for _, tx := range offsets {
		edges = append(edges, (tx+1)%period, (tx+period-gap+1)%period)
	}
	slices.Sort(edges)
	edges = slices.Compact(edges)
	weights := make([]time.Duration, len(edges)-1)
	for i, start := range edges[:len(edges)-1] {
		weights[i] = edges[i+1] - start
		lost := 0
		for _, tx := range offsets {
			if (tx%period+period-start)%period < gap {
				mask.WriteByte('1')
				lost++
			} else {
				mask.WriteByte('0')
			}
		}
		mask.WriteByte('\n')
		if lost > parity {
			expected.WriteByte('0')
		} else {
			expected.WriteByte('1')
		}
	}
	return weights
}

func failedSpan(weights []time.Duration, results []byte) time.Duration {
	var failed time.Duration
	for i, result := range results {
		if result == '0' {
			failed += weights[i]
		}
	}
	return failed
}

func TestTimedErasures(t *testing.T) {
	const timingShards = 40
	for _, offset := range []time.Duration{0, timingPeriod - 1, 17 * time.Millisecond} {
		for _, tc := range []struct{ step, gap, want time.Duration }{
			{time.Millisecond, time.Millisecond, 0},                        // at most eight shards
			{time.Millisecond, 2 * time.Millisecond, 4 * time.Millisecond}, // adjacent pairs
			{0, 100 * time.Microsecond, 100 * time.Microsecond},            // all or none
		} {
			times := make([]time.Duration, timingShards)
			for i := range times {
				times[i] = offset + time.Duration(i/8)*tc.step
			}
			var mask, expected bytes.Buffer
			weights := timedErasures(times, 8, tc.gap, &mask, &expected)
			var total time.Duration
			for _, w := range weights {
				total += w
			}
			if total != timingPeriod || len(weights) != expected.Len() || mask.Len() != len(weights)*(timingShards+1) || failedSpan(weights, expected.Bytes()) != tc.want {
				t.Fatalf("bad sweep offset=%v test=%v", offset, tc)
			}
		}
	}
}

func TestVideoWireTiming(t *testing.T) {
	helper := os.Getenv("LINKDESK_TEST_NANORS")
	if helper == "" {
		t.Skip("run tools/video-lab/Test-Recovery.ps1")
	}
	for _, layout := range []struct{ data, percent int }{{10, 20}, {15, 20}, {32, 20}, {32, 25}} {
		for _, pace := range []bool{false, true} {
			name := "immediate"
			if pace {
				name = "paced"
			}
			t.Run(strconv.Itoa(layout.data)+"x"+strconv.Itoa(layout.percent)+"/"+name, func(t *testing.T) { measureVideoWrites(t, helper, pace, layout.data, layout.percent) })
		}
	}
}

func measureVideoWrites(t *testing.T, helper string, pace bool, data, percent int) {
	const frames = 120
	const warm = 12
	parity := (data*percent + 99) / 100
	timingShards := data + parity
	count := (frames + warm) * timingShards
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	hc, hp, err := certificate()
	if err != nil {
		t.Fatal(err)
	}
	vc, vp, err := certificate()
	if err != nil {
		t.Fatal(err)
	}
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	w := &videoWriteTrace{PacketConn: udp, writes: make([]time.Time, 0, count)}
	listener, err := quic.Listen(w, directTLSConfig(hc, vp, true), directQUICConfig(false))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	viewer, err := quic.DialAddr(ctx, listener.Addr().String(), directTLSConfig(vc, hp, false), directQUICConfig(true))
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.CloseWithError(0, "")
	host, err := listener.Accept(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer host.CloseWithError(0, "")
	alpn := host.ConnectionState().TLS.NegotiatedProtocol
	if alpn != wholeVideoProtocol {
		t.Fatal("v3 negotiation failed")
	}
	// Bidirectional warm-up keeps handshake writes out of the recorded set.
	if err := host.SendDatagram([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := viewer.ReceiveDatagram(ctx); err != nil {
		t.Fatal(err)
	}
	if err := viewer.SendDatagram([]byte{2}); err != nil {
		t.Fatal(err)
	}
	if _, err := host.ReceiveDatagram(ctx); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	w.armed = true
	w.mu.Unlock()
	queue := make(chan videoPacket, videoQueuePackets)
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		sendLiveVideo(queue, mediaSender(alpn, 0, true, host.SendDatagram), pace)
	}()
	starts := make([]time.Time, frames+warm)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(queue)
		origin := time.Now()
		for f := range starts {
			next := origin.Add(time.Duration(f) * time.Second / 120)
			time.Sleep(time.Until(next))
			start := time.Now()
			// Do not synthesize a pile-up of several frames following an OS
			// scheduling pause. This experiment isolates the packet schedule.
			if late := start.Sub(next); late >= timingPeriod {
				origin = origin.Add(late)
			}
			starts[f] = traceTime()
			for shard := range timingShards {
				body := make([]byte, 992)
				body[0] = 0x90
				binary.LittleEndian.PutUint32(body[20:], uint32(f))
				binary.LittleEndian.PutUint32(body[28:], uint32(data)<<22|uint32(shard)<<12|uint32(percent)<<4)
				body[991] = byte(shard + 1)
				select {
				// Keep late shards in the measurement. The production expiry
				// policy has separate tests and would shift all later sequence
				// numbers relative to the frame and shard IDs in this fixture.
				case queue <- videoPacket{data: body, arrived: start, maxAge: time.Second}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	decoder := newMediaDecoder(alpn, false)
	arrivals := make([]time.Time, len(starts))
	ready := make([]time.Time, len(starts))
	dataSeen := make([]int, len(starts))
	seen := make([]bool, count)
	for i := range count {
		wire, err := viewer.ReceiveDatagram(ctx)
		if err != nil {
			t.Fatalf("received %d/%d: %v", i, count, err)
		}
		port, p := decoder.decode(wire)
		if port != 0 || len(p) != 992 {
			t.Fatal("unexpected payload")
		}
		seq := int(binary.BigEndian.Uint32(wire[1:5])) - 1
		if seq < 0 || seq >= count || seen[seq] {
			t.Fatalf("invalid or duplicate sequence %d at received packet %d", seq, i)
		}
		if int(binary.LittleEndian.Uint32(p[20:])) != seq/timingShards || int(p[991]) != seq%timingShards+1 {
			t.Fatalf("sequence %d corresponds to frame %d shard %d, received frame %d shard %d", seq, seq/timingShards, seq%timingShards+1, binary.LittleEndian.Uint32(p[20:]), p[991])
		}
		seen[seq] = true
		f := seq / timingShards
		arrivals[f] = traceTime()
		if seq%timingShards < data {
			dataSeen[f]++
			if dataSeen[f] == data {
				ready[f] = arrivals[f]
			}
		}
	}
	<-done
	<-sent
	w.mu.Lock()
	w.armed = false
	writes := w.writes
	w.mu.Unlock()
	if len(writes) != count {
		t.Fatalf("ambiguous trace: %d writes for %d shards", len(writes), count)
	}
	var peak, spread, arrival, dataDelay []int
	traces := make([][]time.Duration, 0, frames)
	for f := warm; f < len(starts); f++ {
		tx := writes[f*timingShards : (f+1)*timingShards]
		left, largest := 0, 0
		offsets := make([]time.Duration, timingShards)
		for j, stamp := range tx {
			for stamp.Sub(tx[left]) >= 200*time.Microsecond {
				left++
			}
			largest = max(largest, j-left+1)
			offsets[j] = stamp.Sub(starts[f])
		}
		traces = append(traces, offsets)
		peak = append(peak, largest)
		spread = append(spread, int(tx[len(tx)-1].Sub(tx[0]).Microseconds()))
		arrival = append(arrival, int(arrivals[f].Sub(starts[f]).Microseconds()))
		dataDelay = append(dataDelay, int(ready[f].Sub(starts[f]).Microseconds()))
	}
	slices.Sort(peak)
	slices.Sort(spread)
	slices.Sort(arrival)
	slices.Sort(dataDelay)
	t.Logf("data complete median=%dus P95=%dus", dataDelay[frames/2], dataDelay[frames*95/100-1])
	t.Logf("UDP peak/200us median=%d spread median=%dus receiver complete median=%dus P95=%dus", peak[frames/2], spread[frames/2], arrival[frames/2], arrival[frames*95/100-1])
	for _, gap := range []time.Duration{100 * time.Microsecond, 250 * time.Microsecond, 500 * time.Microsecond, time.Millisecond} {
		var mask, expected bytes.Buffer
		var weights []time.Duration
		for _, offsets := range traces {
			weights = append(weights, timedErasures(offsets, parity, gap, &mask, &expected)...)
		}
		cmd := exec.CommandContext(ctx, helper, strconv.Itoa(data), strconv.Itoa(parity))
		cmd.Stdin = &mask
		result, err := cmd.Output()
		if err != nil || !bytes.Equal(result, expected.Bytes()) {
			t.Fatalf("nanors timing replay failed: %v", err)
		}
		t.Logf("gap=%s failed=%.3f%%", gap, 100*float64(failedSpan(weights, result))/float64(frames*timingPeriod))
	}
}

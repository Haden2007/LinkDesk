package main

import (
	"context"
	"encoding/binary"
	"io"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"
)

// Voice uses its own stream on the authenticated direct connection. No
// listener, signaling message or saved invitation carries microphone data.
// Version 1 is 16 kHz mono signed PCM16 LE, 20 ms per record.
const (
	voiceRequest   byte = 25
	voiceVersion   byte = 1
	voiceTalk           = 1
	voiceMic            = 2
	voiceSamples        = 320
	voiceBytes          = voiceSamples * 2
	voiceQueue          = 3
	voiceHandshake      = 6 * time.Second
	voiceIdle           = 3 * time.Second
	voiceHeartbeat      = 500 * time.Millisecond
	voiceMaxAge         = 100 * time.Millisecond
)

const (
	voiceStopped = iota
	voicePending
	voiceReady
	voiceDenied
	voiceFailed
	voiceBusy
	voiceNoDevice
)

type voiceFrame struct {
	at   time.Time
	data [voiceBytes]byte
}

type voiceCall struct {
	id          int
	mode        int
	host        bool
	ctx         context.Context
	cancel      context.CancelFunc
	state       atomic.Int32
	tx, rx      chan voiceFrame
	approved    chan bool
	challenge   chan []byte
	signature   chan []byte
	proving     atomic.Bool
	onChallenge func([]byte)
	paired      bool
	onReady     func()
	onReceive   func([]byte)
}

func newVoiceCall(parent context.Context, id, mode int, host bool) *voiceCall {
	ctx, cancel := context.WithCancel(parent)
	call := &voiceCall{
		id: id, mode: mode, host: host, ctx: ctx, cancel: cancel,
		tx: make(chan voiceFrame, voiceQueue), rx: make(chan voiceFrame, voiceQueue),
		approved:  make(chan bool, 1),
		challenge: make(chan []byte, 1), signature: make(chan []byte, 1),
	}
	call.state.Store(voicePending)
	return call
}

func (call *voiceCall) finish(state int) {
	call.state.Store(int32(state))
	call.cancel()
}

func (call *voiceCall) active() bool {
	return call.state.Load() == voiceReady && call.ctx.Err() == nil
}

// An overloaded renderer drops the oldest frames instead of replaying a
// backlog after the network or app stalls. Audio callbacks never block.
func putVoiceFrame(queue chan voiceFrame, frame voiceFrame) {
	select {
	case queue <- frame:
		return
	default:
	}
	select {
	case <-queue:
	default:
	}
	select {
	case queue <- frame:
	default:
	}
}

func takeVoiceFrame(queue chan voiceFrame, dst []byte) bool {
	for {
		select {
		case frame := <-queue:
			if time.Since(frame.at) <= voiceMaxAge {
				copy(dst, frame.data[:])
				return true
			}
		default:
			return false
		}
	}
}

func (call *voiceCall) write(data []byte) bool {
	if len(data) != voiceBytes || !call.active() || (call.host && call.mode == voiceMic) {
		return false
	}
	frame := voiceFrame{at: time.Now()}
	copy(frame.data[:], data)
	putVoiceFrame(call.tx, frame)
	return true
}

func (call *voiceCall) read(data []byte) bool {
	return len(data) == voiceBytes && call.active() && takeVoiceFrame(call.rx, data)
}

func (call *voiceCall) dial(conn *quic.Conn) int {
	ctx, cancel := context.WithTimeout(call.ctx, voiceHandshake+time.Second)
	defer cancel()
	stream, err := conn.OpenStreamSync(ctx)
	if err != nil {
		return voiceFailed
	}
	defer stream.CancelRead(0)
	defer stream.Close()
	stop := context.AfterFunc(call.ctx, func() { stream.CancelRead(0); stream.CancelWrite(0) })
	defer stop()
	deadline, _ := ctx.Deadline()
	_ = stream.SetDeadline(deadline)
	if _, err := stream.Write([]byte{voiceRequest, voiceVersion, byte(call.mode)}); err != nil {
		return voiceFailed
	}
	var reply [1]byte
	if _, err := io.ReadFull(stream, reply[:]); err != nil {
		return voiceFailed
	}
	if reply[0] == voiceDenied {
		// Old hosts close immediately after denial. Only an explicit marker
		// can trigger a signature, and the peer never supplies its contents.
		if !call.presentProof(ctx, conn, stream) {
			return voiceDenied
		}
		if _, err := io.ReadFull(stream, reply[:]); err != nil {
			return voiceDenied
		}
	}
	switch reply[0] {
	case voiceReady:
		return call.run(stream)
	case voiceDenied, voiceBusy, voiceNoDevice:
		return int(reply[0])
	default:
		return voiceFailed
	}
}

func acceptVoice(ctx context.Context, stream *quic.Stream, session *voiceSession) {
	acceptVoiceMode(ctx, stream, session, false)
}

func acceptVoiceMode(ctx context.Context, stream *quic.Stream, session *voiceSession, talkOnly bool) {
	_ = stream.SetDeadline(time.Now().Add(voiceHandshake))
	var request [2]byte
	if _, err := io.ReadFull(stream, request[:]); err != nil || request[0] != voiceVersion ||
		(request[1] != voiceTalk && request[1] != voiceMic) {
		return
	}
	if session == nil || (talkOnly && request[1] != voiceTalk) {
		_, _ = stream.Write([]byte{voiceDenied})
		return
	}
	call, reason := session.offer(int(request[1]))
	if call == nil && reason == voiceProofRequest {
		call, reason = session.verifyProof(stream, int(request[1]))
	}
	if call == nil {
		_, _ = stream.Write([]byte{byte(reason)})
		return
	}
	result := voiceFailed
	defer func() { session.desktop.end(call, result) }()
	timer := time.NewTimer(voiceHandshake - time.Second)
	defer timer.Stop()
	select {
	case accept := <-call.approved:
		if !accept {
			result = voiceNoDevice
			_, _ = stream.Write([]byte{voiceNoDevice})
			return
		}
	case <-timer.C:
		return
	case <-stream.Context().Done():
		return
	case <-ctx.Done():
		return
	case <-call.ctx.Done():
		result = voiceStopped
		return
	}
	if _, err := stream.Write([]byte{voiceReady}); err != nil {
		return
	}
	result = call.run(stream)
}

func (call *voiceCall) run(stream *quic.Stream) int {
	if call.ctx.Err() != nil {
		return voiceStopped
	}
	call.state.Store(voiceReady)
	if call.onReady != nil {
		call.onReady()
	}
	// One writer (including heartbeats) per stream. A stalled audio path
	// cancels this call only, never the desktop or a concurrent file transfer.
	done := make(chan struct{})
	go func() {
		defer close(done)
		call.sendLoop(stream)
		stream.CancelRead(0)
	}()
	result := call.receiveLoop(stream)
	call.cancel()
	<-done
	return result
}

func (call *voiceCall) sendLoop(stream *quic.Stream) {
	start := time.Now()
	last := start
	tick := time.NewTicker(voiceHeartbeat)
	defer tick.Stop()
	var record [5 + voiceBytes]byte
	for {
		var payload []byte
		select {
		case <-call.ctx.Done():
			return
		case <-tick.C:
			if time.Since(last) < voiceHeartbeat {
				continue
			}
			record[0] = 0
			payload = record[:1]
		case frame := <-call.tx:
			if time.Since(frame.at) > voiceMaxAge || call.ctx.Err() != nil {
				continue
			}
			record[0] = 1
			binary.BigEndian.PutUint32(record[1:5], uint32(max(0, frame.at.Sub(start).Milliseconds())))
			copy(record[5:], frame.data[:])
			payload = record[:]
		}
		_ = stream.SetWriteDeadline(time.Now().Add(voiceHeartbeat))
		if _, err := stream.Write(payload); err != nil {
			return
		}
		last = time.Now()
	}
}

func (call *voiceCall) receiveLoop(stream *quic.Stream) int {
	var kind [1]byte
	var record [4 + voiceBytes]byte
	var lastStamp uint32
	var earliest time.Time
	window := time.Now()
	count := 0
	for call.ctx.Err() == nil {
		_ = stream.SetReadDeadline(time.Now().Add(voiceIdle))
		if _, err := io.ReadFull(stream, kind[:]); err != nil {
			if err == io.EOF || call.ctx.Err() != nil {
				return voiceStopped
			}
			return voiceFailed
		}
		now := time.Now()
		if now.Sub(window) >= time.Second {
			window, count = now, 0
		}
		count++
		if count > 100 {
			return voiceFailed
		}
		if kind[0] == 0 {
			continue
		}
		// A remote microphone is strictly one-way, including on the wire.
		if kind[0] != 1 || (!call.host && call.mode == voiceMic) {
			return voiceFailed
		}
		if _, err := io.ReadFull(stream, record[:]); err != nil {
			return voiceFailed
		}
		// Estimate excess delay using the sender's monotonic sample clock.
		// Drop late QUIC retransmissions without assuming synchronized clocks.
		stamp := binary.BigEndian.Uint32(record[:4])
		now = time.Now()
		base := now.Add(-time.Duration(stamp) * time.Millisecond)
		if earliest.IsZero() || base.Before(earliest) || stamp < lastStamp {
			earliest = base
		}
		lastStamp = stamp
		if base.Sub(earliest) > voiceMaxAge {
			// Adapt to persistent path changes and capture clock drift.
			earliest = earliest.Add(10 * time.Millisecond)
			continue
		}
		if !call.active() {
			return voiceStopped
		}
		if call.onReceive != nil {
			call.onReceive(record[4:])
		} else {
			frame := voiceFrame{at: now}
			copy(frame.data[:], record[4:])
			putVoiceFrame(call.rx, frame)
		}
	}
	return voiceStopped
}

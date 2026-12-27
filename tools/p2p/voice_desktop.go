package main

import (
	"context"
	"encoding/base64"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
)

// The helper is private to a LinkDesk process (stdin/stdout). In particular,
// a connected peer cannot grant its own microphone request via remote input.
// One local grant expires in five minutes and is consumed by the very next
// authenticated connection. Never persist it with the invitation.
type desktopVoice struct {
	mu        sync.Mutex
	host      bool
	emit      reporter
	next      int
	grant     int
	expires   time.Time
	session   *voiceSession
	active    *voiceCall
	paired    bool
	pairStore string
}

type voiceSession struct {
	desktop       *desktopVoice
	ctx           context.Context
	conn          *quic.Conn
	grant         int
	expires       time.Time
	keys          pairedVoiceKeys
	checkingProof bool
	nextProof     time.Time
}

func (d *desktopVoice) attach(ctx context.Context, conn *quic.Conn) *voiceSession {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.active != nil {
		d.active.cancel()
		d.active = nil
	}
	s := &voiceSession{desktop: d, ctx: ctx, conn: conn, grant: d.grant, expires: d.expires}
	// Capture trust before the first desktop stream is accepted. Pairing
	// performed inside this connection is eligible only after reconnecting.
	if d.host && d.paired && d.grant == 0 && conn != nil {
		s.keys = readVoiceKeys(d.pairStore)
	}
	d.session, d.grant = s, 0
	return s
}

func (d *desktopVoice) detach(s *voiceSession) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.session == s {
		d.session = nil
		if call := d.active; call != nil {
			call.cancel()
			d.active = nil
			d.emit("voiceEnded", strconv.Itoa(call.id)+":0")
		}
	}
}

func (d *desktopVoice) beginLocked(mode int) *voiceCall {
	d.next++
	call := newVoiceCall(d.session.ctx, d.next, mode, d.host)
	d.active = call
	id := strconv.Itoa(call.id) + ":"
	header := id + strconv.Itoa(mode)
	if !d.host {
		call.onChallenge = func(challenge []byte) {
			d.emit("voiceChallenge", id+base64.StdEncoding.EncodeToString(challenge))
		}
	}
	call.onReady = func() {
		if call.active() {
			d.emit("voiceReady", header)
		}
	}
	call.onReceive = func(data []byte) {
		if call.active() {
			d.emit("voiceFrame", id+base64.StdEncoding.EncodeToString(data))
		}
	}
	return call
}

func (d *desktopVoice) end(call *voiceCall, result int) {
	call.finish(result)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.active == call {
		d.active = nil
		d.emit("voiceEnded", strconv.Itoa(call.id)+":"+strconv.Itoa(result))
	}
}

func (s *voiceSession) offer(mode int) (*voiceCall, int) {
	d := s.desktop
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.host || d.session != s || s.ctx.Err() != nil {
		return nil, voiceDenied
	}
	if d.active != nil || s.checkingProof {
		return nil, voiceBusy
	}
	if s.grant == 0 && d.paired && len(s.keys) != 0 && !time.Now().Before(s.nextProof) {
		s.checkingProof = true
		s.nextProof = time.Now().Add(time.Second)
		return nil, voiceProofRequest
	}
	if s.grant != mode || time.Now().After(s.expires) {
		return nil, voiceDenied
	}
	s.grant = 0
	call := d.beginLocked(mode)
	d.emit("voiceOffer", strconv.Itoa(call.id)+":"+strconv.Itoa(mode))
	return call, voicePending
}

func (d *desktopVoice) command(command string) {
	op, tail, ok := strings.Cut(command, ":")
	if !ok {
		return
	}
	token, encoded, _ := strings.Cut(tail, ":")
	id, err := strconv.Atoi(token)
	if err != nil || id < 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	switch op {
	case "paired":
		if d.host && (id == 0 || id == 1) {
			d.paired = id == 1
			if !d.paired && d.session != nil {
				d.session.keys = nil
				if d.active != nil && d.active.paired {
					d.active.cancel()
				}
			}
		}
	case "arm":
		if !d.host || d.session != nil || (id != voiceTalk && id != voiceMic) {
			d.emit("voiceArmed", "0")
			return
		}
		d.grant, d.expires = id, time.Now().Add(5*time.Minute)
		d.emit("voiceArmed", token)
	case "clear":
		d.grant = 0
		if d.session != nil {
			d.session.grant = 0
			if d.session.checkingProof {
				d.session.keys = nil
			}
		}
		if d.active != nil {
			d.active.cancel()
		}
	case "dial":
		if d.host || d.session == nil || d.active != nil || (id != voiceTalk && id != voiceMic) {
			d.emit("voiceEnded", "0:5")
			return
		}
		conn := d.session.conn
		call := d.beginLocked(id)
		d.emit("voiceOffer", strconv.Itoa(call.id)+":"+token)
		go func() { d.end(call, call.dial(conn)) }()
	default:
		call := d.active
		if call == nil || call.id != id {
			return
		}
		switch op {
		case "proof":
			if !d.host && len(encoded) <= base64.StdEncoding.EncodedLen(maxProofBytes) {
				if proof, err := base64.StdEncoding.Strict().DecodeString(encoded); err == nil {
					call.submitProof(proof)
				}
			}
		case "accept", "unavailable":
			if d.host && call.state.Load() == voicePending {
				select {
				case call.approved <- op == "accept":
				default:
				}
			}
		case "stop":
			call.cancel()
		case "data":
			if len(encoded) != base64.StdEncoding.EncodedLen(voiceBytes) {
				return
			}
			if data, err := base64.StdEncoding.DecodeString(encoded); err == nil {
				call.write(data)
			}
		}
	}
}

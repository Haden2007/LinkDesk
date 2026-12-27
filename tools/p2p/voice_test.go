package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

type voiceFixture struct {
	events  chan event
	desktop *desktopVoice
	session *voiceSession
	conn    *quic.Conn
	client  voiceClient
}

func newVoiceFixture(t *testing.T, grant int) *voiceFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	t.Cleanup(cancel)
	f := &voiceFixture{events: make(chan event, 128)}
	f.desktop = &desktopVoice{host: true, emit: func(state, value string) { f.events <- event{state, value} }}
	if grant != 0 {
		f.desktop.command("arm:" + strconv.Itoa(grant))
		f.waitEvent(t, "voiceArmed")
	}
	s := f.desktop.attach(ctx, nil)
	f.session = s
	f.conn = resumeTestLink(t, ctx, func(stream *quic.Stream) {
		handleHostStream(ctx, stream, filePermissions{voiceSession: s}, func(string, string) {})
	})
	t.Cleanup(func() {
		f.client.stop(0)
		f.desktop.detach(s)
		_ = f.conn.CloseWithError(0, "")
	})
	return f
}

func (f *voiceFixture) waitEvent(t *testing.T, name string) string {
	t.Helper()
	select {
	case e := <-f.events:
		if e.State != name {
			t.Fatalf("got event %s, want %s", e.State, name)
		}
		return e.Value
	case <-time.After(4 * time.Second):
		t.Fatalf("timeout waiting for %s", name)
		return ""
	}
}

func (f *voiceFixture) waitState(t *testing.T, id, want int) {
	t.Helper()
	until := time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		if f.client.state(id) == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("got state %d, want %d", f.client.state(id), want)
}

func (f *voiceFixture) connect(t *testing.T, mode int) (int, string) {
	t.Helper()
	id := f.client.start(f.conn, mode)
	if id <= 0 || f.client.start(f.conn, mode) != 0 {
		t.Fatal("expected exactly one call")
	}
	offer := f.waitEvent(t, "voiceOffer")
	token, _, _ := strings.Cut(offer, ":")
	if f.client.get(id).write(make([]byte, voiceBytes)) {
		t.Fatal("transmitted before acceptance")
	}
	f.desktop.command("accept:" + token)
	if f.waitEvent(t, "voiceReady") != offer {
		t.Fatal("wrong ready session")
	}
	f.waitState(t, id, voiceReady)
	return id, token
}

// In-memory PCM only. No platform device is enumerated or activated.
func TestVoiceDuplexOverDirectStream(t *testing.T) {
	f := newVoiceFixture(t, voiceTalk)
	id, token := f.connect(t, voiceTalk)
	call := f.client.get(id)
	data := make([]byte, voiceBytes)
	for i := range data {
		data[i] = byte(i * 3)
	}
	payload := base64.StdEncoding.EncodeToString(data)
	if call.write(data[:5]) || !call.write(data) {
		t.Fatal("frame validation failed")
	}
	clear(data)
	if f.waitEvent(t, "voiceFrame") != token+":"+payload {
		t.Fatal("desktop frame mismatch")
	}
	f.desktop.command("data:9931:" + payload)
	f.desktop.command("data:" + token + ":" + payload)
	ok := false
	for i := 0; i < 500; i++ {
		if call.read(data) {
			ok = true
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !ok || base64.StdEncoding.EncodeToString(data) != payload || call.read(data) {
		t.Fatal("client frame mismatch")
	}
	f.client.stop(id)
	f.waitEvent(t, "voiceEnded")
	if call.write(data) || f.conn.Context().Err() != nil {
		t.Fatal("hangup should close only this call")
	}
	id2 := f.client.start(f.conn, voiceTalk)
	f.waitState(t, id2, voiceDenied)
	if id == id2 {
		t.Fatal("call handle reused")
	}
}

func TestVoiceRemoteMicHasNoReturnAudio(t *testing.T) {
	f := newVoiceFixture(t, voiceMic)
	id, token := f.connect(t, voiceMic)
	f.desktop.mu.Lock()
	host := f.desktop.active
	f.desktop.mu.Unlock()
	if host.write(make([]byte, voiceBytes)) {
		t.Fatal("host sent audio to a one-way microphone")
	}
	call := f.client.get(id)
	if !call.write(make([]byte, voiceBytes)) {
		t.Fatal("missing one-way uplink")
	}
	f.waitEvent(t, "voiceFrame")
	f.desktop.command("stop:" + token)
	f.waitEvent(t, "voiceEnded")
	until := time.Now().Add(2 * time.Second)
	for f.client.state(id) == voiceReady && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if call.active() || call.write(make([]byte, voiceBytes)) {
		t.Fatal("desktop hangup did not close the microphone")
	}
}

func TestVoiceNoImplicitGrants(t *testing.T) {
	for _, kind := range []string{"disabled", "remote-click", "expired", "wrong-mode", "stale-generation", "no-device"} {
		t.Run(kind, func(t *testing.T) {
			grant := voiceTalk
			if kind == "disabled" || kind == "remote-click" {
				grant = 0
			}
			f := newVoiceFixture(t, grant)
			mode, want := voiceTalk, voiceDenied
			switch kind {
			case "remote-click":
				f.desktop.command("arm:1")
				if f.waitEvent(t, "voiceArmed") != "0" {
					t.Fatal("remote click granted access")
				}
			case "expired":
				f.desktop.mu.Lock()
				f.session.expires = time.Now().Add(-time.Minute)
				f.desktop.mu.Unlock()
			case "wrong-mode":
				mode = voiceMic
			case "stale-generation":
				f.desktop.detach(f.session)
				f.desktop.command("arm:1")
				f.waitEvent(t, "voiceArmed")
				f.desktop.attach(t.Context(), nil)
			case "no-device":
				want = voiceNoDevice
			}
			id := f.client.start(f.conn, mode)
			if kind == "no-device" {
				token, _, _ := strings.Cut(f.waitEvent(t, "voiceOffer"), ":")
				f.desktop.command("unavailable:" + token)
				f.waitEvent(t, "voiceEnded")
			}
			f.waitState(t, id, want)
			if f.client.get(id).write(make([]byte, voiceBytes)) || len(f.events) > 0 {
				t.Fatal("access without permission")
			}
		})
	}
}

func TestVoiceQueuesDiscardBacklogs(t *testing.T) {
	call := newVoiceCall(t.Context(), 1, voiceTalk, false)
	defer call.cancel()
	call.state.Store(voiceReady)
	for i := 0; i < 100; i++ {
		if !call.write(bytes.Repeat([]byte{byte(i)}, voiceBytes)) {
			t.Fatal("callback blocked")
		}
	}
	var dst [voiceBytes]byte
	for i := 100 - voiceQueue; i < 100; i++ {
		if !takeVoiceFrame(call.tx, dst[:]) || dst[0] != byte(i) {
			t.Fatal("didn't retain newest frames")
		}
	}
	putVoiceFrame(call.rx, voiceFrame{at: time.Now().Add(-time.Second)})
	if call.read(dst[:]) {
		t.Fatal("played stale data")
	}
}

// A momentary sender or network stall can delay several ordered records.
// Do not play the backlog, and do not require a new call to get fresh PCM.
func TestVoiceLateFramesRecoverOnSameStream(t *testing.T) {
	for _, mode := range []int{voiceMic, voiceTalk} {
		t.Run(strconv.Itoa(mode), func(t *testing.T) {
			f := newVoiceFixture(t, mode)
			stream, err := f.conn.OpenStreamSync(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer stream.CancelRead(0)
			defer stream.Close()
			_ = stream.SetDeadline(time.Now().Add(5 * time.Second))
			send := func(data []byte) {
				t.Helper()
				if n, err := stream.Write(data); err != nil || n != len(data) {
					t.Fatal("synthetic voice stream write failed", n, err)
				}
			}
			send([]byte{voiceRequest, voiceVersion, byte(mode)})
			offer := f.waitEvent(t, "voiceOffer")
			id, _, _ := strings.Cut(offer, ":")
			f.desktop.command("accept:" + id)
			if f.waitEvent(t, "voiceReady") != offer {
				t.Fatal("offer changed")
			}
			var ack [1]byte
			if _, err := io.ReadFull(stream, ack[:]); err != nil || ack[0] != voiceReady {
				t.Fatal("voice stream not ready")
			}
			frame := func(stamp uint32, marker byte) []byte {
				data := make([]byte, 5+voiceBytes)
				data[0], data[5] = 1, marker
				binary.BigEndian.PutUint32(data[1:5], stamp)
				return data
			}
			expect := func(marker byte) {
				t.Helper()
				want := id + ":" + base64.StdEncoding.EncodeToString(frame(0, marker)[5:])
				if f.waitEvent(t, "voiceFrame") != want {
					t.Fatal("stale or incorrect PCM delivered")
				}
			}
			start := time.Now()
			send(frame(0, 1))
			expect(1)
			time.Sleep(voiceMaxAge + 120*time.Millisecond)
			// Delayed 20 ms and 40 ms records arrive in the same write as
			// the live one, so a skipped record cannot hide an aborted call.
			late := append(frame(20, 2), frame(40, 3)...)
			send(append(late, frame(uint32(time.Since(start).Milliseconds()), 4)...))
			expect(4)
			send(frame(uint32(time.Since(start).Milliseconds()), 5))
			expect(5)
			f.desktop.command("stop:" + id)
			f.waitEvent(t, "voiceEnded")
			if f.conn.Context().Err() != nil {
				t.Fatal("short voice stall closed the desktop connection")
			}
		})
	}
}

func TestVoiceConnectionLossAndOldPeer(t *testing.T) {
	f := newVoiceFixture(t, voiceTalk)
	id, _ := f.connect(t, voiceTalk)
	old := f.client.get(id)
	if err := f.conn.CloseWithError(0, "bye"); err != nil {
		t.Fatal(err)
	}
	f.waitEvent(t, "voiceEnded")
	if old.write(make([]byte, voiceBytes)) || f.client.state(id) == voiceReady {
		t.Fatal("call survived disconnect")
	}
	conn := resumeTestLink(t, t.Context(), func(s *quic.Stream) {
		var port [1]byte
		_, _ = io.ReadFull(s, port[:])
		_ = s.Close()
		s.CancelRead(0)
	})
	defer conn.CloseWithError(0, "")
	newID := f.client.start(conn, voiceMic)
	f.client.stop(id)
	f.waitState(t, newID, voiceFailed)
	if conn.Context().Err() != nil {
		t.Fatal("legacy desktop connection closed")
	}
}

func TestVoiceDesktopClient(t *testing.T) {
	f := newVoiceFixture(t, voiceTalk)
	c := &voiceFixture{events: make(chan event, 128)}
	d := &desktopVoice{emit: func(state, value string) { c.events <- event{state, value} }}
	s := d.attach(t.Context(), f.conn)
	defer d.detach(s)
	d.command("dial:1")
	c.waitEvent(t, "voiceOffer")
	f.waitEvent(t, "voiceOffer")
	f.desktop.command("accept:1")
	c.waitEvent(t, "voiceReady")
	f.waitEvent(t, "voiceReady")
	d.command("data:1:" + base64.StdEncoding.EncodeToString(make([]byte, voiceBytes)))
	f.waitEvent(t, "voiceFrame")
	d.command("clear:0")
	c.waitEvent(t, "voiceEnded")
	f.waitEvent(t, "voiceEnded")
}

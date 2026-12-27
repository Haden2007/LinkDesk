//go:build android || linkdesk_signal_family_test

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// An ephemeral mailbox with test-process-only trust. Neither Android audio
// devices nor the user's real host, invitation or account are needed.
func talkMailbox(t *testing.T, handler http.Handler) (string, *signalClient) {
	t.Helper()
	last := consumedRound.Load()
	t.Cleanup(func() { consumedRound.Store(last) })
	service := httptest.NewTLSServer(handler)
	t.Cleanup(service.Close)
	ca := filepath.Join(t.TempDir(), "test.pem")
	err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: service.Certificate().Raw}), 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LINKDESK_SIGNAL_CA_FILE", ca)
	profile, err := newFixedProfile(service.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	host, err := parseSignalCode(profile.Code)
	if err != nil {
		t.Fatal(err)
	}
	host.owner = base64.RawURLEncoding.EncodeToString(profile.Owner)
	host.round = strings.Repeat("c", 32)
	return profile.Code, host
}

func TestMobileTalkOldPeerNeverAnswers(t *testing.T) {
	var answers atomic.Int32
	mailbox := &signalServer{}
	code, host := talkMailbox(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/answer") {
			answers.Add(1)
		}
		mailbox.ServeHTTP(w, r)
	}))
	offerWire, err := encodeCode(ticket{
		Ufrag: "test", Password: strings.Repeat("a", 24), Pin: [32]byte{1},
		Candidates: []string{"not-needed"},
	}, offer)
	if err != nil {
		t.Fatal(err)
	}
	if err := host.publish(t.Context(), "offer", offerWire); err != nil {
		t.Fatal(err)
	}
	var f voiceFixture
	id := f.client.startTalk(code, "")
	defer f.client.stop(id)
	if id <= 0 {
		t.Fatal("missing handle")
	}
	f.waitState(t, id, talkUnsupported)
	if answers.Load() != 0 {
		t.Fatal("voice-only attempt sent a desktop answer")
	}
}

func TestMobileTalkCancelDuringSetup(t *testing.T) {
	entered := make(chan struct{}, 1)
	closed := make(chan struct{}, 1)
	code, _ := talkMailbox(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		select {
		case <-r.Context().Done():
			closed <- struct{}{}
		case <-time.After(5 * time.Second):
		}
	}))
	var client voiceClient
	id := client.startTalk(code, "")
	defer client.stop(id)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("no offer read")
	}
	if id <= 0 || !client.busy() || client.state(id) != voicePending ||
		client.startTalk(code, "") != 0 || client.get(id).write(make([]byte, voiceBytes)) {
		t.Fatal("setup did not reserve a single silent call")
	}
	client.stop(id)
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("hangup left the offer read alive")
	}
	legacy, _, err := makeSignalCode("https://example.org")
	if err != nil || client.get(id) != nil || client.busy() || client.startTalk(legacy, "") != 0 {
		t.Fatal("stale handle or non-fixed code accepted")
	}
}

// Opt in because candidate gathering can contact STUN and needs a real NIC.
func TestMobileTalkToWindows(t *testing.T) {
	if os.Getenv("LINKDESK_TEST_MOBILE_TALK") != "1" {
		t.Skip("requires a network interface")
	}
	for _, grant := range []bool{true, false} {
		name := "denied"
		if grant {
			name = "duplex"
		}
		t.Run(name, func(t *testing.T) {
			code, host := talkMailbox(t, &signalServer{})
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			f := &voiceFixture{events: make(chan event, 20)}
			f.desktop = &desktopVoice{host: true, emit: func(state, value string) { f.events <- event{state, value} }}
			if grant {
				f.desktop.command("arm:1")
				f.waitEvent(t, "voiceArmed")
			}
			published := make(chan struct{})
			done := make(chan error, 1)
			go func() {
				done <- exchangeSession(ctx, true, false, nil, func(state, value string) {
					if state == "offer" {
						close(published)
					}
				}, clientEndpoint{files: filePermissions{voice: f.desktop}}, code, host)
			}()
			select {
			case <-published:
			case err := <-done:
				t.Fatal(err)
			case <-ctx.Done():
				t.Fatal("no host offer")
			}
			id := f.client.startTalk(code, "")
			defer f.client.stop(id)
			if id <= 0 {
				t.Fatal("missing handle")
			}
			if grant {
				offerID := f.waitEvent(t, "voiceOffer")
				token, _, _ := strings.Cut(offerID, ":")
				f.desktop.command("accept:" + token)
				f.waitEvent(t, "voiceReady")
				f.waitState(t, id, voiceReady)
				call := f.client.get(id)
				frame := bytes.Repeat([]byte{17, 29}, voiceSamples)
				payload := base64.StdEncoding.EncodeToString(frame)
				if !call.write(frame) || f.waitEvent(t, "voiceFrame") != token+":"+payload {
					t.Fatal("outbound synthetic frame mismatch")
				}
				f.desktop.command("data:" + token + ":" + payload)
				buf := make([]byte, voiceBytes)
				until := time.Now().Add(time.Second)
				for time.Now().Before(until) && !call.read(buf) {
					time.Sleep(time.Millisecond)
				}
				if !bytes.Equal(buf, frame) {
					t.Fatal("inbound synthetic frame mismatch")
				}
			} else {
				f.waitState(t, id, voiceDenied)
			}
			if !mobileRoundUsed(host) {
				t.Fatal("consumed round not recorded")
			}
			f.client.stop(id)
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal("talk-only connection not closed")
			}
		})
	}
}

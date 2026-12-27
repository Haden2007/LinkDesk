package main

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

func testVoiceKey(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(7), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return key, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func signVoice(t *testing.T, key *rsa.PrivateKey, challenge []byte) []byte {
	t.Helper()
	if len(challenge) != 32 {
		t.Fatal("missing voice challenge")
	}
	digest := sha256.Sum256(append([]byte("LinkDesk voice v1:"), challenge...))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return sig
}

func storeVoiceCert(t *testing.T, path string, cert string, enabled any) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"root": map[string]any{"named_devices": []map[string]any{
		{"enabled": enabled, "cert": cert},
	}}})
	if err != nil || os.WriteFile(path, data, 0600) != nil {
		t.Fatal("could not create synthetic state file")
	}
}

func pairedFixture(t *testing.T, cert string, mode int) *voiceFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	f := &voiceFixture{events: make(chan event, 64)}
	host := &desktopVoice{host: true, emit: func(s, v string) { f.events <- event{s, v} },
		pairStore: filepath.Join(t.TempDir(), "state.json")}
	f.desktop = host
	storeVoiceCert(t, host.pairStore, cert, "true")
	host.command("paired:1")
	if mode != 0 {
		host.command("arm:1")
		f.waitEvent(t, "voiceArmed")
		if mode == -1 {
			host.expires = time.Now().Add(-time.Second)
		}
	}
	f.conn = testStreamLink(t, ctx, func(conn *quic.Conn, stream *quic.Stream) {
		host.mu.Lock()
		s := host.session
		host.mu.Unlock()
		if s == nil {
			s = host.attach(ctx, conn)
		}
		handleHostStream(ctx, stream, filePermissions{voiceSession: s}, func(string, string) {})
	})
	t.Cleanup(func() {
		f.client.stop(0)
		cancel()
		f.conn.CloseWithError(0, "")
	})
	return f
}

func getChallenge(t *testing.T, call *voiceCall) []byte {
	t.Helper()
	until := time.Now().Add(2 * time.Second)
	for time.Now().Before(until) {
		if value := call.takeChallenge(); value != nil {
			if call.takeChallenge() != nil || call.write(make([]byte, voiceBytes)) {
				t.Fatal("challenge reused or microphone accepted too early")
			}
			return value
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("voice challenge timed out")
	return nil
}

func TestPairedVoiceProof(t *testing.T) {
	key, cert := testVoiceKey(t)
	_, replacement := testVoiceKey(t)
	var previous []byte
	for _, tc := range []string{"valid", "replay", "unsigned", "revoked", "new-cert", "disabled", "no-device"} {
		t.Run(tc, func(t *testing.T) {
			initial := cert
			if tc == "new-cert" {
				initial = replacement
			}
			f := pairedFixture(t, initial, 0)
			id := f.client.start(f.conn, voiceTalk)
			call := f.client.get(id)
			sig := signVoice(t, key, getChallenge(t, call))
			switch tc {
			case "valid":
				previous = sig
			case "replay":
				if len(previous) == 0 {
					previous = signVoice(t, key, make([]byte, 32))
				}
				sig = previous
			case "unsigned":
				sig = nil
			case "revoked":
				storeVoiceCert(t, f.desktop.pairStore, cert, false)
			case "new-cert":
				storeVoiceCert(t, f.desktop.pairStore, cert, true)
			case "disabled":
				f.desktop.command("paired:0")
			}
			call.submitProof(sig)
			call.submitProof(nil)
			if tc != "valid" && tc != "no-device" {
				f.waitState(t, id, voiceDenied)
				if len(f.events) != 0 {
					t.Fatal("unverified peer reached the desktop UI")
				}
				return
			}
			token, mode, _ := strings.Cut(f.waitEvent(t, "voicePairedOffer"), ":")
			if mode != "1" {
				t.Fatal("unexpected call mode")
			}
			if tc == "no-device" {
				f.desktop.command("unavailable:" + token)
				f.waitState(t, id, voiceNoDevice)
				return
			}
			f.desktop.command("accept:" + token)
			f.waitState(t, id, voiceReady)
			f.waitEvent(t, "voiceReady")
			if !call.write(make([]byte, voiceBytes)) {
				t.Fatal("synthetic audio rejected")
			}
			f.waitEvent(t, "voiceFrame")
			f.desktop.command("paired:0")
			f.waitEvent(t, "voiceEnded")
		})
	}
}

func TestDesktopVoiceProof(t *testing.T) {
	key, cert := testVoiceKey(t)
	f := pairedFixture(t, cert, 0)
	c := &voiceFixture{events: make(chan event, 32)}
	d := &desktopVoice{emit: func(s, v string) { c.events <- event{s, v} }}
	s := d.attach(t.Context(), f.conn)
	defer d.detach(s)
	d.command("dial:2")
	c.waitEvent(t, "voiceOffer")
	id, encoded, _ := strings.Cut(c.waitEvent(t, "voiceChallenge"), ":")
	challenge, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	d.command("proof:999:")
	d.command("proof:" + id + ":" + base64.StdEncoding.EncodeToString(signVoice(t, key, challenge)))
	token, mode, _ := strings.Cut(f.waitEvent(t, "voicePairedOffer"), ":")
	if mode != "2" {
		t.Fatal("unexpected mic mode")
	}
	f.desktop.command("accept:" + token)
	c.waitEvent(t, "voiceReady")
	d.command("stop:" + id)
	c.waitEvent(t, "voiceEnded")
}

func TestPairedVoiceManualGrantPriority(t *testing.T) {
	_, cert := testVoiceKey(t)
	f := pairedFixture(t, cert, voiceTalk)
	id := f.client.start(f.conn, voiceMic)
	f.waitState(t, id, voiceDenied)
	f.connect(t, voiceTalk)
	expired := pairedFixture(t, cert, -1)
	id = expired.client.start(expired.conn, voiceTalk)
	expired.waitState(t, id, voiceDenied)
}

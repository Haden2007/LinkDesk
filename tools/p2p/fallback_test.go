package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/pion/ice/v4"
	"github.com/quic-go/quic-go"
)

func TestBackupPolicy(t *testing.T) {
	for _, test := range []struct {
		err           error
		enabled, want bool
	}{
		{nil, true, false}, {errors.New("invalidCode"), true, false}, {errors.New("authenticationFailed"), true, false}, {errors.New("iceFailed: timeout"), false, false}, {errors.New("iceFailed: timeout"), true, true},
	} {
		ran := false
		_, _, _ = withFallback(context.Background(), test.enabled, time.Second, func(context.Context) (*quic.Conn, string, error) { return nil, "", test.err }, func(context.Context) (*quic.Conn, string, error) { ran = true; return nil, "", nil })
		if ran != test.want {
			t.Fatal("unexpected backup decision")
		}
	}
}

// Opt-in integration check: only ephemeral keys and synthetic packets, no
// desktop capture, real user credentials, microphones, or remote input.
func TestBackupTunnel(t *testing.T) {
	exe := os.Getenv("LINKDESK_PACKET_TEST")
	if exe == "" {
		t.Skip("set LINKDESK_PACKET_TEST to the helper under test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 46*time.Second)
	defer cancel()
	type result struct {
		c    *quic.Conn
		path string
		err  error
	}
	out := make(chan result, 2)
	var agents [2]*ice.Agent
	var tickets [2]ticket
	var ids [2]fallbackIdentity
	for i := range ids {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		agent, err := newAgent(ice.NetworkTypeUDP4, "")
		if err != nil {
			t.Fatal(err)
		}
		defer agent.Close()
		agents[i] = agent
		tickets[i], err = gather(ctx, agent, ice.NetworkTypeUDP4)
		if err != nil {
			t.Fatal(err)
		}
		candidate, err := ice.UnmarshalCandidate(tickets[i].Candidates[0])
		if err != nil {
			t.Fatal(err)
		}
		// Advertise a real socket on this computer that never answers ICE.
		sink, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(candidate.Address())})
		if err != nil {
			t.Fatal(err)
		}
		defer sink.Close()
		tickets[i].Candidates = []string{fmt.Sprintf("1 1 udp 2130706431 %s %d typ host", candidate.Address(), sink.LocalAddr().(*net.UDPAddr).Port)}
		ids[i] = fallbackIdentity{exe, priv.Seed()}
		tickets[i].IrohPacketV1 = pub
	}
	host, hostPin, _ := certificate()
	client, clientPin, _ := certificate()
	tickets[0].Pin = hostPin
	tickets[1].Pin = clientPin
	for i := range ids {
		go func() {
			cert := host
			if i == 1 {
				cert = client
			}
			c, path, err := withFallback(ctx, true, 10*time.Second, func(c context.Context) (*quic.Conn, string, error) {
				return connectSession(c, agents[i], i == 0, ice.NetworkTypeUDP4, tickets[i], tickets[1-i], cert, nil, directQUICConfig(false))
			}, func(c context.Context) (*quic.Conn, string, error) {
				return ids[i].dial(c, i == 0, tickets[1-i], cert, directQUICConfig(false), true)
			})
			out <- result{c, path, err}
		}()
	}
	a, b := <-out, <-out
	if a.err != nil || b.err != nil {
		t.Fatalf("tunnel: %v / %v", a.err, b.err)
	}
	defer a.c.CloseWithError(0, "")
	defer b.c.CloseWithError(0, "")
	if a.path != "iroh-relay" || b.path != "iroh-relay" {
		t.Fatal("unexpected IP path")
	}
	for _, pair := range [][2]*quic.Conn{{a.c, b.c}, {b.c, a.c}} {
		msg := bytes.Repeat([]byte{0x32}, 980)
		if err := pair[0].SendDatagram(msg); err != nil {
			t.Fatal(err)
		}
		data, err := pair[1].ReceiveDatagram(ctx)
		if err != nil || !bytes.Equal(data, msg) {
			t.Fatal("datagram", err)
		}
		tx, err := pair[0].OpenStreamSync(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Write(msg); err != nil {
			t.Fatal(err)
		}
		tx.Close()
		rx, err := pair[1].AcceptStream(ctx)
		if err != nil {
			t.Fatal(err)
		}
		data, err = io.ReadAll(rx)
		if err != nil || !bytes.Equal(data, msg) {
			t.Fatal("stream", err)
		}
	}

	// Exercise consent and the normal duplex voice handlers over this same tunnel.
	f := &voiceFixture{events: make(chan event, 128), conn: b.c}
	f.desktop = &desktopVoice{host: true, emit: func(s, v string) { f.events <- event{s, v} }}
	f.desktop.command("arm:" + strconv.Itoa(voiceTalk))
	f.waitEvent(t, "voiceArmed")
	f.session = f.desktop.attach(ctx, a.c)
	defer f.desktop.detach(f.session)
	defer f.client.stop(0)
	go func() {
		for {
			stream, err := a.c.AcceptStream(ctx)
			if err != nil {
				return
			}
			go handleHostStream(ctx, stream, filePermissions{voiceSession: f.session}, func(string, string) {})
		}
	}()
	id, token := f.connect(t, voiceTalk)
	call := f.client.get(id)
	pcm := bytes.Repeat([]byte{0x23}, voiceBytes)
	payload := base64.StdEncoding.EncodeToString(pcm)
	if !call.write(pcm) || f.waitEvent(t, "voiceFrame") != token+":"+payload {
		t.Fatal("microphone path")
	}
	f.desktop.command("data:" + token + ":" + payload)
	dst := make([]byte, voiceBytes)
	deadline := time.Now().Add(4 * time.Second)
	for !call.read(dst) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !bytes.Equal(dst, pcm) {
		t.Fatal("return voice path")
	}
	f.client.stop(id)
	f.waitEvent(t, "voiceEnded")
}

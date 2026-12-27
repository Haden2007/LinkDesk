package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// Run against the deployed binary and streaming service. The private CA and
// both profiles are scoped to this test. The PC's trust store is untouched.
func TestInstalledFixedReconnect(t *testing.T) {
	testInstalledPeers(t, true, false)
}

func TestInstalledManualIPv4Reconnect(t *testing.T) {
	testInstalledPeers(t, false, false)
}

func TestTalkOnlyProcess(t *testing.T) { testInstalledPeers(t, true, true) }

func testInstalledPeers(t *testing.T, fixed, talkOnly bool) {
	binary := os.Getenv("LINKDESK_TEST_INSTALLED_HELPER")
	if binary == "" {
		t.Skip("requires installed Windows streaming service and helper")
	}
	service := httptest.NewTLSServer(&signalServer{})
	defer service.Close()
	dir := t.TempDir()
	ca := filepath.Join(dir, "test-ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: service.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	// Optional sustained check; default tests still run two short sessions.
	var hold time.Duration
	if value := os.Getenv("LINKDESK_TEST_SESSION_HOLD"); value != "" {
		var err error
		hold, err = time.ParseDuration(value)
		if err != nil || hold < 0 || hold > 30*time.Minute {
			t.Fatal("invalid session duration")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 110*time.Second+2*hold)
	defer cancel()
	// Optional test clients have only one ICE address family each. The host,
	// coordinator, saved credential and serverinfo check are unchanged.
	clientBinary := binary
	split := fixed && os.Getenv("LINKDESK_TEST_ONLY_V4") != "" && os.Getenv("LINKDESK_TEST_ONLY_V6") != ""
	start := func(publish bool, args ...string) (io.WriteCloser, *json.Decoder, func()) {
		executable := binary
		if args[0] == "client" {
			executable = clientBinary
		}
		cmd := exec.CommandContext(ctx, executable, args...)
		cmd.Env = append(os.Environ(), "LINKDESK_SIGNAL_CA_FILE="+ca, "LINKDESK_SIGNAL_URL=")
		if publish {
			cmd.Env = append(cmd.Env, "LINKDESK_SIGNAL_URL="+service.URL)
		}
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err = cmd.Start(); err != nil {
			t.Fatal(err)
		}
		stopped := false
		stop := func() {
			if stopped {
				return
			}
			stopped = true
			stdin.Close()
			_ = cmd.Wait()
		}
		t.Cleanup(stop)
		return stdin, json.NewDecoder(bufio.NewReader(out)), stop
	}
	read := func(d *json.Decoder, expected string) string {
		t.Helper()
		var e event
		if err := d.Decode(&e); err != nil {
			t.Fatal(err)
		}
		if expected == "connected" && e.State == "fallback" && e.Value == "iroh" && os.Getenv("LINKDESK_EXPECT_RELAY_TEST") == "1" {
			if err := d.Decode(&e); err != nil {
				t.Fatal(err)
			}
		}
		if e.State != expected {
			t.Fatalf("expected %s, got %s", expected, e.State)
		}
		return e.Value
	}
	if talkOnly {
		// A real desktop tunnel would fail to bind. There must be no
		// serverinfo, video, input, host sound or file transfer dependency.
		for _, port := range tcpPorts {
			ln, err := net.ListenTCP("tcp4", loopback(port+portOffset))
			if err != nil {
				t.Fatal("test needs idle desktop ports", err)
			}
			defer ln.Close()
		}
		for _, port := range udpPorts {
			sock, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
			if err == nil {
				defer sock.Close()
			}
		}
	}
	profile := filepath.Join(dir, "host.dat")
	invitation := ""
	pcID := ""
	web := http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{Proxy: nil}}
	defer web.CloseIdleConnections()
	for pass := 0; pass < 2; pass++ {
		began := time.Now()
		var hostIn io.WriteCloser
		var host *json.Decoder
		var stopHost func()
		if fixed {
			hostIn, host, stopHost = start(pass == 0, "host4-local", "--local-profile", profile)
		} else {
			hostIn, host, stopHost = start(false, "host")
		}
		code := read(host, "offer")
		if fixed {
			if !strings.HasPrefix(code, fixedCode) || (pass != 0 && code != invitation) {
				t.Fatal("fixed invite changed after restart")
			}
			invitation = code
			pin, presence, stopProbe := start(false, "check-invitation")
			fmt.Fprintln(pin, code)
			if read(presence, "available") != "IPv4" {
				t.Fatal("wrong advertised address family")
			}
			stopProbe()
		} else if !strings.HasPrefix(code, offer) {
			t.Fatal("expected a manual IPv4 offer")
		}
		want := ""
		if split {
			clientBinary = os.Getenv([]string{"LINKDESK_TEST_ONLY_V4", "LINKDESK_TEST_ONLY_V6"}[pass])
			want = []string{"IPv4 ", "IPv6 "}[pass]
		}
		// Force the second round off the first two UDP groups. Windows may
		// already exclude these ports. Never change system reservations.
		var blockers []*net.UDPConn
		if fixed && pass == 1 && !split {
			for _, port := range []int{videoPort + portOffset, 37998} {
				socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
				if err == nil {
					blockers = append(blockers, socket)
					t.Cleanup(func() { socket.Close() })
				}
			}
		}
		if talkOnly {
			if pass == 0 {
				fmt.Fprintln(hostIn, "voice arm:1")
				if read(host, "voiceArmed") != "1" {
					t.Fatal("grant")
				}
			}
			in, client, stopClient := start(false, "talk-client")
			fmt.Fprintln(in, code)
			for _, side := range []*json.Decoder{host, client} {
				route := read(side, "connected")
				if !strings.HasPrefix(route, "talk-only ") {
					t.Fatal("desktop opened")
				}
				if os.Getenv("LINKDESK_EXPECT_RELAY_TEST") == "1" && !strings.HasPrefix(route, "talk-only iroh-relay") {
					t.Fatal("expected voice over relay")
				}
			}
			fmt.Fprintln(in, "voice dial:1")
			if read(client, "voiceOffer") != "1:1" {
				t.Fatal("client mode")
			}
			if pass == 0 {
				if read(host, "voiceOffer") != "1:1" {
					t.Fatal("host mode")
				}
				fmt.Fprintln(hostIn, "voice accept:1")
				if read(host, "voiceReady") != "1:1" || read(client, "voiceReady") != "1:1" {
					t.Fatal("not ready")
				}
				frame := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x3b}, voiceBytes))
				fmt.Fprintln(in, "voice data:1:"+frame)
				if read(host, "voiceFrame") != "1:"+frame {
					t.Fatal("input mismatch")
				}
				fmt.Fprintln(hostIn, "voice data:1:"+frame)
				if read(client, "voiceFrame") != "1:"+frame {
					t.Fatal("output mismatch")
				}
				fmt.Fprintln(in, "voice clear:0")
				read(client, "voiceEnded")
				read(host, "voiceEnded")
			} else if read(client, "voiceEnded") != "1:3" {
				t.Fatal("grant reused")
			}
			stopClient()
			if read(host, "offer") != code {
				t.Fatal("replaced invitation")
			}
			stopHost()
			t.Logf("call only, occupied desktop ports, granted=%v, elapsed=%s", pass == 0, time.Since(began))
			continue
		}
		in, client, stopClient := start(false, "client")
		fmt.Fprintln(in, code)
		if !fixed {
			fmt.Fprintln(hostIn, read(client, "answer"))
		}
		h, c := read(host, "connected"), read(client, "connected")
		for _, socket := range blockers {
			socket.Close()
		}
		if fixed && pass == 1 && !split && !strings.HasSuffix(c, " media=35998") && !strings.HasSuffix(c, " media=33998") {
			t.Fatal("second round did not select a free UDP group")
		}
		if split && (!strings.HasPrefix(h, want) || !strings.HasPrefix(c, want)) {
			t.Fatalf("expected %s on both peers", want)
		}
		// Fixed codes advertise a preferred family, but ICE may select
		// another. Manual IPv4 must still work without any IPv6 fallback.
		if fixed && os.Getenv("LINKDESK_EXPECT_RELAY_TEST") == "1" {
			if !strings.HasPrefix(h, "iroh-relay") || !strings.HasPrefix(c, "iroh-relay") {
				t.Fatal("expected relay on both PCs")
			}
		} else if !(strings.HasPrefix(h, "IPv4 ") && strings.HasPrefix(c, "IPv4 ")) &&
			!(fixed && strings.HasPrefix(h, "IPv6 ") && strings.HasPrefix(c, "IPv6 ")) {
			t.Fatalf("unexpected host/client paths: %s / %s", h, c)
		}
		end := time.Now().Add(hold)
		var timings []time.Duration
		for {
			sample := time.Now()
			res, err := web.Get("http://127.0.0.1:57989/serverinfo?uniqueid=0")
			if err != nil {
				t.Fatal(err)
			}
			var info struct {
				ID     string `xml:"uniqueid"`
				Status string `xml:"status_code,attr"`
			}
			err = xml.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&info)
			res.Body.Close()
			if err != nil || res.StatusCode != 200 || info.Status != "200" || info.ID == "" || (pcID != "" && info.ID != pcID) {
				t.Fatal("could not verify the same streaming PC through the tunnel")
			}
			pcID = info.ID
			timings = append(timings, time.Since(sample))
			if len(timings) == 1 {
				t.Logf("pass %d: %s and %s, same streaming endpoint reachable in %s", pass+1, h, c, time.Since(began))
			}
			if !time.Now().Before(end) {
				break
			}
			select {
			case <-time.After(min(time.Until(end), 5*time.Second)):
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		sort.Slice(timings, func(i, j int) bool { return timings[i] < timings[j] })
		t.Logf("serverinfo checks=%d p50=%s p95=%s max=%s", len(timings),
			timings[len(timings)/2], timings[len(timings)*95/100], timings[len(timings)-1])
		released := time.Now()
		stopClient()
		if fixed {
			for {
				var e event
				if err := host.Decode(&e); err != nil {
					t.Fatal(err)
				}
				if e.State == "clipboardSession" {
					continue
				}
				if e.State != "offer" || e.Value != code {
					t.Fatalf("expected same invitation after client exit, got %s", e.State)
				}
				t.Logf("next round available after %s", time.Since(released))
				break
			}
		}
		stopHost()
		if !fixed {
			continue
		}
		peer, err := parseSignalCode(code)
		if err != nil {
			t.Fatal(err)
		}
		peer.http = service.Client()
		if _, err = peer.fetch(ctx, "offer", false); err == nil {
			t.Fatal("stopped host still present")
		}
	}
}

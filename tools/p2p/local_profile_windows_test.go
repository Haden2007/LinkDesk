package main

import (
	"bytes"
	"context"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIPv6InvitationResumesAfterHostRestart(t *testing.T) {
	if os.Getenv("LINKDESK_TEST_IPV6") != "1" {
		t.Skip("requires a local global IPv6 address and unused TCP port 48108")
	}
	path := filepath.Join(t.TempDir(), "direct-invitation.dat")
	var code, offer string
	for attempt := range 3 {
		if attempt == 2 {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}
		func() {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			events := make(chan event, 1)
			done := make(chan error, 1)
			var occupied *net.TCPListener
			if attempt == 1 {
				client, err := parseSignalCode(code)
				if err != nil {
					t.Fatal(err)
				}
				endpoint, err := url.Parse(client.endpoint)
				if err != nil {
					t.Fatal(err)
				}
				address, err := net.ResolveTCPAddr("tcp6", endpoint.Host)
				if err != nil {
					t.Fatal(err)
				}
				occupied, err = net.ListenTCP("tcp6", address)
				if err != nil {
					t.Fatal(err)
				}
				defer occupied.Close()
			}
			go func() {
				done <- runLocalHost(ctx, func(state, value string) {
					events <- event{state, value}
				}, filePermissions{}, path, false)
			}()
			defer func() {
				cancel()
				<-done
			}()
			if occupied != nil {
				select {
				case evt := <-events:
					if evt.State != "waitingNetwork" {
						t.Fatalf("expected waitingNetwork with the invite port occupied, got %s", evt.State)
					}
				case <-ctx.Done():
					t.Fatal("host did not wait to recover the saved invitation")
				}
				if err := occupied.Close(); err != nil {
					t.Fatal(err)
				}
			}
			var current string
			select {
			case evt := <-events:
				if evt.State != "offer" {
					t.Fatalf("expected offer, got %s", evt.State)
				}
				current = evt.Value
			case <-ctx.Done():
				t.Fatal("host did not advertise the persisted invitation")
			}
			client, err := parseSignalCode(current)
			if err != nil {
				t.Fatal(err)
			}
			latest, err := client.fetch(ctx, "offer", false)
			if err != nil || latest == offer {
				t.Fatalf("expected a fresh ICE offer over pinned HTTPS: %v", err)
			}
			offer = latest
			if attempt == 1 && code != current {
				t.Fatal("restarting the host changed the saved invitation")
			}
			if attempt == 2 && code == current {
				t.Fatal("revocation reused the original invitation")
			}
			code = current
			data, err := os.ReadFile(path)
			if err != nil || len(data) == 0 || bytes.Contains(data, []byte(code)) {
				t.Fatalf("invitation was not saved as a DPAPI-protected profile: %v", err)
			}
		}()
	}
}

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSignalExchange(t *testing.T) {
	handler := &signalServer{}
	service := httptest.NewTLSServer(handler)
	defer service.Close()
	code, host, err := makeSignalCode(service.URL)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := parseSignalCode(code)
	if err != nil {
		t.Fatal(err)
	}
	host.http, peer.http = service.Client(), service.Client()
	ctx := context.Background()
	offer := "offer with private candidates"
	if err := host.publish(ctx, "offer", offer); err != nil {
		t.Fatal(err)
	}
	received, err := peer.fetch(ctx, "offer", false)
	if err != nil || received != offer {
		t.Fatalf("offer round trip: %q %v", received, err)
	}
	if bytes.Contains(handler.slots[host.id].offer, []byte(offer)) {
		t.Fatal("service can see plaintext offer")
	}
	answer := "answer with private candidates"
	if err := peer.publish(ctx, "answer", answer); err != nil {
		t.Fatal(err)
	}
	received, err = host.fetch(ctx, "answer", true)
	if err != nil || received != answer {
		t.Fatalf("answer round trip: %q %v", received, err)
	}
	if err := peer.publish(ctx, "answer", "replacement"); err == nil {
		t.Fatal("answer accepted twice")
	}

	// A service that swaps or corrupts ciphertext cannot replace the authenticated offer.
	handler.Lock()
	handler.slots[host.id].offer = handler.slots[host.id].answer
	handler.Unlock()
	if _, err := peer.fetch(ctx, "offer", false); err == nil || err.Error() != "signalingAuthentication" {
		t.Fatalf("accepted unauthenticated offer: %v", err)
	}
}

func TestSignalExpiration(t *testing.T) {
	service := &signalServer{}
	now := time.Now()
	_, status := service.exchange(http.MethodPut, "id", "offer", []byte("offer"), now)
	if status != http.StatusCreated {
		t.Fatalf("creating offer: HTTP %d", status)
	}
	_, status = service.exchange(http.MethodGet, "id", "offer", nil, now.Add(wait))
	if status != http.StatusNotFound {
		t.Fatalf("expired offer accessible: HTTP %d", status)
	}
	_, status = service.exchange(http.MethodPut, "id", "answer", []byte("answer"), now.Add(wait))
	if status != http.StatusNotFound {
		t.Fatalf("answer accepted for expired slot: HTTP %d", status)
	}
}

func TestPinnedLocalSignal(t *testing.T) {
	service := httptest.NewTLSServer(&signalServer{})
	defer service.Close()
	pin := sha256.Sum256(service.Certificate().Raw)
	ctx := context.Background()
	for _, valid := range []bool{true, false} {
		newPin := pin
		if !valid {
			newPin[0] ^= 1
		}
		_, client, err := encodeSignalCode("https://[2001:db8::1]:48108", newPin[:])
		if err != nil {
			t.Fatal(err)
		}
		client.http.Transport.(*http.Transport).DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", service.Listener.Addr().String())
		}
		err = client.publish(ctx, "offer", "test offer")
		if (err == nil) != valid {
			t.Fatalf("valid pin %v produced %v", valid, err)
		}
	}
	if _, _, err := encodeSignalCode("https://[::1]:48108", pin[:]); err == nil {
		t.Fatal("pinned local invitations must specify a global IPv6 address")
	}
}

package main

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSlowFixedOfferReachesPairedClient(t *testing.T) {
	mailbox := &signalServer{}
	service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(7 * time.Second):
			}
		}
		mailbox.ServeHTTP(w, r)
	}))
	defer service.Close()
	profile, err := newFixedProfile(service.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	host, err := parseSignalCode(profile.Code)
	if err != nil {
		t.Fatal(err)
	}
	host.http.Transport = service.Client().Transport
	host.owner = base64.RawURLEncoding.EncodeToString(profile.Owner)
	host.round = strings.Repeat("b", 32)
	if err := host.publish(context.Background(), "offer", "slow offer"); err != nil {
		t.Fatal(err)
	}
	peer, err := parseSignalCode(profile.Code)
	if err != nil {
		t.Fatal(err)
	}
	peer.http.Transport = service.Client().Transport
	code, err := peer.fetch(context.Background(), "offer", false)
	if err != nil || code != "slow offer" || peer.round != host.round {
		t.Fatalf("delayed fixed offer was lost: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := peer.fetch(ctx, "offer", false); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled probe returned %v", err)
	}
}

func TestFixedSignalReplacesOnlyTheCurrentRound(t *testing.T) {
	service := httptest.NewTLSServer(&signalServer{})
	defer service.Close()
	profile, err := newFixedProfile(service.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	open := func() *signalClient {
		client, err := parseSignalCode(profile.Code)
		if err != nil {
			t.Fatal(err)
		}
		client.http = service.Client()
		return client
	}
	host, stale, current := open(), open(), open()
	host.owner = base64.RawURLEncoding.EncodeToString(profile.Owner)
	ctx := context.Background()
	host.round = strings.Repeat("1", 32)
	if err = host.publish(ctx, "offer", "first"); err != nil {
		t.Fatal(err)
	}
	if v, err := stale.fetch(ctx, "offer", false); err != nil || v != "first" {
		t.Fatal("missing first offer", err)
	}
	if err = stale.publish(ctx, "offer", "unauthorized"); err == nil {
		t.Fatal("controller replaced host's offer")
	}
	host.round = strings.Repeat("2", 32)
	if err = host.publish(ctx, "offer", "second"); err != nil {
		t.Fatal(err)
	}
	if err = stale.publish(ctx, "answer", "old answer"); err == nil {
		t.Fatal("stale round accepted")
	}
	if _, status, _ := stale.call(ctx, http.MethodDelete, "offer", nil); status != http.StatusForbidden {
		t.Fatal("controller could revoke a host")
	}
	if v, err := current.fetch(ctx, "offer", false); err != nil || v != "second" {
		t.Fatal("missing second offer", err)
	}
	if err = current.publish(ctx, "answer", "fresh"); err != nil {
		t.Fatal(err)
	}
	if err = current.publish(ctx, "answer", "duplicate"); err == nil {
		t.Fatal("accepted duplicate answer")
	}
	if _, err = stale.fetch(ctx, "offer", false); err == nil {
		t.Fatal("busy host still advertised")
	}
	if v, err := host.fetch(ctx, "answer", false); err != nil || v != "fresh" {
		t.Fatal("missing current answer", err)
	}
	host.round = stale.round
	if _, status, _ := host.call(ctx, http.MethodDelete, "offer", nil); status != http.StatusConflict {
		t.Fatal("stale cleanup removed current round")
	}
	host.round = current.round
	if _, status, _ := host.call(ctx, http.MethodDelete, "offer", nil); status != http.StatusNoContent {
		t.Fatal("host could not revoke its offer")
	}
	if _, err = current.fetch(ctx, "offer", false); err == nil {
		t.Fatal("revoked invitation still available")
	}
}

func TestOnlyHostPollRefreshesPresence(t *testing.T) {
	s := &signalServer{}
	now := time.Now()
	s.exchangeFixed(http.MethodPut, "id", "offer", "round", []byte("test"), now)
	s.exchangeFixed(http.MethodGet, "id", "answer", "round", nil, now.Add(10*time.Second))
	s.exchangeFixed(http.MethodGet, "id", "offer", "", nil, now.Add(29*time.Second))
	if _, _, status := s.exchangeFixed(http.MethodGet, "id", "offer", "", nil, now.Add(30*time.Second)); status != http.StatusNotFound {
		t.Fatal("presence survived the host heartbeat deadline")
	}
}

func TestFixedHostRegistrationRetries(t *testing.T) {
	for _, tc := range []struct {
		status int
		reason string
	}{
		{403, "denied"}, {404, "denied"}, {429, "busy"}, {503, "busy"}, {500, "coordinator"},
	} {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "GET" && r.Header.Get("Prefer") != "wait=8" {
				t.Error("missing long-poll preference")
			}
			w.WriteHeader(tc.status)
		}))
		profile, err := newFixedProfile(srv.URL, true)
		if err != nil {
			t.Fatal(err)
		}
		host, err := parseSignalCode(profile.Code)
		if err != nil {
			t.Fatal(err)
		}
		host.http.Transport = srv.Client().Transport
		host.owner = base64.RawURLEncoding.EncodeToString(profile.Owner)
		host.round = strings.Repeat("c", 32)
		err = host.publish(context.Background(), "offer", "test")
		reason, delay := fixedRetry(err)
		if reason != tc.reason || (reason != "coordinator" && delay < 30*time.Second) {
			t.Errorf("status %d: %s, %s", tc.status, reason, delay)
		}
		_, _, _ = host.call(context.Background(), http.MethodGet, "answer", nil)
		srv.Close()
	}
}

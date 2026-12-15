//go:build android || openharmony || linkdesk_signal_family_test

package main

import (
	"context"
	"encoding/base64"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type stalledSignal struct{ stopped chan struct{} }

func (s stalledSignal) RoundTrip(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	close(s.stopped)
	return nil, r.Context().Err()
}

type emptyOfferSignal struct{}

func (emptyOfferSignal) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody, Request: r}, nil
}

func TestSecondFamilyRecoversStalledSignal(t *testing.T) {
	mailbox := &signalServer{}
	var puts atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/answer") {
			puts.Add(1)
		}
		mailbox.ServeHTTP(w, r)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	profile, err := newFixedProfile(server.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	host, _ := parseSignalCode(profile.Code)
	host.http.Transport = server.Client().Transport
	host.owner = base64.RawURLEncoding.EncodeToString(profile.Owner)
	host.round = strings.Repeat("c", 32)
	if err = host.publish(ctx, "offer", "original offer"); err != nil {
		t.Fatal(err)
	}
	peer, _ := parseSignalCode(profile.Code)
	slow := stalledSignal{make(chan struct{})}
	bound := server.Client().Transport.(*http.Transport).Clone()
	defer bound.CloseIdleConnections()
	bound.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &boundSignalConn{Conn: conn, networkID: 42}, nil
	}
	offer, err := raceFixedOffer(ctx, peer, slow, bound, 5*time.Millisecond)
	if err != nil || offer != "original offer" || peer.round != host.round || peer.networkID != 42 {
		t.Fatalf("lost authenticated offer, round or network: network %d, error %v", peer.networkID, err)
	}
	select {
	case <-slow.stopped:
	case <-ctx.Done():
		t.Fatal("stalled family was not canceled")
	}
	if err = peer.publish(ctx, "answer", "answer"); err != nil || puts.Load() != 1 {
		t.Fatalf("answer writes %d, error %v", puts.Load(), err)
	}
}

func TestMobileConnectionWaitsForNextFixedOffer(t *testing.T) {
	mailbox := &signalServer{}
	var reads atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/offer") && reads.Add(1) == 1 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		mailbox.ServeHTTP(w, r)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	profile, err := newFixedProfile(server.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	host, _ := parseSignalCode(profile.Code)
	host.http.Transport = server.Client().Transport
	host.owner = base64.RawURLEncoding.EncodeToString(profile.Owner)
	host.round = strings.Repeat("a", 32)
	if err := host.publish(ctx, "offer", "next offer"); err != nil {
		t.Fatal(err)
	}
	peer, _ := parseSignalCode(profile.Code)
	peer.http.Transport = server.Client().Transport
	offer, err := waitForMobileFixedOffer(ctx, peer)
	if err != nil || offer != "next offer" || peer.round != host.round || reads.Load() != 2 {
		t.Fatalf("offer %q, reads %d, error %v", offer, reads.Load(), err)
	}
}

func TestFixedOfferRaceChecksOtherFamilyAfterMissingOffer(t *testing.T) {
	mailbox := &signalServer{}
	origin := httptest.NewTLSServer(mailbox)
	defer origin.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	profile, err := newFixedProfile(origin.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	host, err := parseSignalCode(profile.Code)
	if err != nil {
		t.Fatal(err)
	}
	host.http.Transport = origin.Client().Transport
	host.owner = base64.RawURLEncoding.EncodeToString(profile.Owner)
	host.round = strings.Repeat("b", 32)
	if err := host.publish(ctx, "offer", "rotated offer"); err != nil {
		t.Fatal(err)
	}
	peer, err := parseSignalCode(profile.Code)
	if err != nil {
		t.Fatal(err)
	}
	offer, err := raceFixedOffer(ctx, peer, emptyOfferSignal{}, origin.Client().Transport, time.Second)
	if err != nil || offer != "rotated offer" || peer.round != host.round {
		t.Fatalf("latest offer %q, matching round %t, error %v", offer, peer.round == host.round, err)
	}
}

func TestConsumedOfferSkippedUntilNextRound(t *testing.T) {
	old := consumedRound.Load()
	defer consumedRound.Store(old)
	server := httptest.NewTLSServer(&signalServer{})
	defer server.Close()
	profile, err := newFixedProfile(server.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	host, _ := parseSignalCode(profile.Code)
	host.http.Transport = server.Client().Transport
	host.owner = base64.RawURLEncoding.EncodeToString(profile.Owner)
	host.round = strings.Repeat("c", 32)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err = host.publish(ctx, "offer", "old"); err != nil {
		t.Fatal(err)
	}
	rememberMobileRound(host)
	peer, _ := parseSignalCode(profile.Code)
	peer.http.Transport = server.Client().Transport
	if _, err = readMobileOffer(ctx, peer); err != errFixedOfferMissing || peer.round != "" {
		t.Fatalf("reused consumed round: %v", err)
	}
	if mobileRoundUsed(&signalClient{id: "other", round: host.round}) {
		t.Fatal("unrelated peer blocked")
	}
	if _, _, err = host.call(ctx, http.MethodDelete, "offer", nil); err != nil {
		t.Fatal(err)
	}
	host.round = strings.Repeat("d", 32)
	if err = host.publish(ctx, "offer", "fresh"); err != nil {
		t.Fatal(err)
	}
	if wire, err := waitForMobileFixedOffer(ctx, peer); err != nil || wire != "fresh" || peer.round != host.round {
		t.Fatalf("fresh round: %v", err)
	}
}

func TestMissingOfferDoesNotWaitForBlackholedFamily(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	profile, err := newFixedProfile("https://example.com", true)
	if err != nil {
		t.Fatal(err)
	}
	peer, _ := parseSignalCode(profile.Code)
	stopped := make(chan struct{})
	_, err = raceFixedOffer(ctx, peer, emptyOfferSignal{}, stalledSignal{stopped}, time.Second)
	if err != errFixedOfferMissing {
		t.Fatalf("expected a prompt miss, got %v", err)
	}
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("unreachable family still pending")
	}
}

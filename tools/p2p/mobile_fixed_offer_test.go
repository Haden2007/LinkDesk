//go:build android || openharmony || linkdesk_signal_family_test

package main

import (
	"context"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type stalledSignal struct{ stopped chan struct{} }

func TestFixedSetupDeadlineAndStop(t *testing.T) {
	parent, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := runFixedSetup(parent, 50*time.Millisecond, func(ctx context.Context, ready func()) error {
		<-ctx.Done()
		return ctx.Err()
	})
	if err == nil || err.Error() != "fixedSetupTimeout" || parent.Err() != nil {
		t.Fatal("setup did not have an independent budget", err)
	}
	err = runFixedSetup(parent, 50*time.Millisecond, func(ctx context.Context, ready func()) error {
		ready()
		time.Sleep(100 * time.Millisecond)
		if ctx.Err() != nil {
			t.Fatal("deadline interrupted a connected session")
		}
		cancel()
		<-ctx.Done()
		return ctx.Err()
	})
	if err != context.Canceled {
		t.Fatal("manual disconnect lost", err)
	}
}

func TestFixedSetupWrite(t *testing.T) {
	for _, timeout := range []time.Duration{time.Second, 15 * time.Second} {
		original := &http.Client{Transport: emptyOfferSignal{}, Timeout: timeout}
		signal := &signalClient{http: original}
		writes := 0
		prepareMobileAnswer(signal, func() { writes++ })
		req, _ := http.NewRequest(http.MethodPut, "https://example.org/answer", nil)
		resp, err := signal.http.Do(req)
		if err != nil || resp.StatusCode != http.StatusNotFound || writes != 1 {
			t.Fatal("lost selected path or repeated answer", err, writes)
		}
		resp.Body.Close()
		if signal.http.Transport.(mobileAnswerTransport).timeout != min(timeout, 6*time.Second) || original.Timeout != timeout {
			t.Fatal("answer timeout leaked")
		}
	}
}

type answerRejection struct{ written bool }

func (a answerRejection) RoundTrip(req *http.Request) (*http.Response, error) {
	trace := httptrace.ContextClientTrace(req.Context())
	if !a.written {
		trace.WroteRequest(httptrace.WroteRequestInfo{Err: context.Canceled})
		return nil, context.Canceled
	}
	trace.WroteRequest(httptrace.WroteRequestInfo{})
	return &http.Response{StatusCode: http.StatusConflict, Body: http.NoBody, Request: req}, nil
}

func TestFixedSetupNoFallbackOnRejectOrIncompleteWrite(t *testing.T) {
	for _, written := range []bool{true, false} {
		profile, err := newFixedProfile("https://example.org", true)
		if err != nil {
			t.Fatal(err)
		}
		client, _ := parseSignalCode(profile.Code)
		client.http.Transport = answerRejection{written}
		prepareMobileAnswer(client, func() {})
		err = client.publish(context.Background(), "answer", "test")
		if err == nil || errors.Is(err, errAnswerReceiptUnknown) {
			t.Fatal("incorrectly continued on definite failure", written)
		}
		if written && !strings.HasPrefix(err.Error(), "signalingRejected: HTTP 409") {
			t.Fatal("rejection lost", err)
		}
	}
}

func TestFixedSetupLostReceipt(t *testing.T) {
	// Drop only the receipt, after the real mailbox has stored the answer.
	var puts atomic.Int32
	mailbox := &signalServer{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/answer") {
			puts.Add(1)
			dst := httptest.NewRecorder()
			mailbox.ServeHTTP(dst, r)
			if dst.Code != http.StatusCreated {
				t.Errorf("storage failed: %d", dst.Code)
			}
			<-r.Context().Done()
			return
		}
		mailbox.ServeHTTP(w, r)
	}))
	defer server.Close()
	profile, err := newFixedProfile(server.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	host, _ := parseSignalCode(profile.Code)
	host.http = server.Client()
	host.owner = base64.RawURLEncoding.EncodeToString(profile.Owner)
	host.round = strings.Repeat("e", 32)
	client, _ := parseSignalCode(profile.Code)
	client.http = server.Client()
	ctx, cancel := context.WithTimeout(context.Background(), 16*time.Second)
	defer cancel()
	hostDone := make(chan error, 1)
	online := make(chan struct{})
	live := os.Getenv("LINKDESK_TEST_RECEIPT") == "1"
	if live {
		go func() {
			hostDone <- exchangeSession(ctx, true, false, nil, func(state, value string) {
				if state == "offer" {
					close(online)
				}
			}, clientEndpoint{}, profile.Code, host)
		}()
		select {
		case <-online:
		case err := <-hostDone:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatal("host setup timed out")
		}
	} else if err := host.publish(ctx, "offer", "test"); err != nil {
		t.Fatal(err)
	}
	wire, err := readMobileOffer(ctx, client)
	if err != nil {
		t.Fatal(err)
	}
	client.http = &http.Client{Transport: server.Client().Transport, Timeout: 350 * time.Millisecond}
	prepareMobileAnswer(client, func() {})
	if !live {
		err := client.publish(ctx, "answer", "proof")
		if !errors.Is(err, errAnswerReceiptUnknown) {
			t.Fatal("missing receipt not detected", err)
		}
		if got, err := host.fetch(ctx, "answer", false); err != nil || got != "proof" {
			t.Fatal("answer not received", err)
		}
	} else {
		input := make(chan string, 1)
		input <- wire
		confirmed, connected := false, false
		err = exchangeSession(ctx, false, false, input, func(state, value string) {
			if state == "starting" && value == "confirm" {
				confirmed = true
			}
			if state == "connected" {
				connected = true
				cancel()
			}
		}, clientEndpoint{address: net.IPv4(127, 0, 0, 2), offset: 1000}, "", client)
		if !confirmed || !connected {
			t.Fatal("lost live handshake", err)
		}
		<-hostDone
	}
	if puts.Load() != 1 {
		t.Fatal("answer duplicated")
	}
}

func TestFixedDiagnosticOrigin(t *testing.T) {
	t.Setenv("LINKDESK_SIGNAL_CA_FILE", "")
	const origin = "https://example.org:8443"
	profile, err := newFixedProfile(origin, true)
	if err != nil {
		t.Fatal(err)
	}
	if fixedDiagnosticOrigin(profile.Code) != origin {
		t.Fatal("diagnostic must expose only the origin")
	}
	one, _, err := makeSignalCode(origin)
	if err != nil || fixedDiagnosticOrigin(one) != "" || fixedDiagnosticOrigin("invalid") != "" {
		t.Fatal("expected a saved fixed invitation")
	}
}

func TestSignalTimeoutPhases(t *testing.T) {
	var p offerProgress
	trace := p.trace()
	if p.timeoutCode() != -2 {
		t.Fatal("unexpected initial phase")
	}
	trace.TLSHandshakeStart()
	if p.timeoutCode() != -5 {
		t.Fatal("missing TLS phase")
	}
	trace.GotConn(httptrace.GotConnInfo{})
	trace.TLSHandshakeStart()
	if p.timeoutCode() != -6 {
		t.Fatal("late handshake replaced active reader")
	}
	trace.GotFirstResponseByte()
	if p.timeoutCode() != -7 {
		t.Fatal("missing body phase")
	}
}

func TestNetworkSwitchDiscardsBoundInvitation(t *testing.T) {
	old := mobilePaths.Load()
	oldSignal := &signalClient{networkID: 42, round: "old network"}
	now := time.Now()
	mobileOffers.finishProbe(mobileOffers.beginProbe(), "paired", "old", oldSignal, now)
	pending := mobileOffers.beginProbe()
	resetMobileSignalNetwork()
	current := mobilePaths.Load()
	if old.v6 == current.v6 || old.v4 == current.v4 || old.v4.TLSClientConfig.ClientSessionCache == current.v4.TLSClientConfig.ClientSessionCache {
		t.Fatal("network switch retained transport state")
	}
	mobileOffers.finishProbe(pending, "paired", "late", oldSignal, now)
	if wire, signal := mobileOffers.take("paired", now); signal != nil || wire != "" {
		t.Fatal("stale round after network switch")
	}
	fresh := &signalClient{networkID: 43, round: "new network"}
	mobileOffers.finishProbe(mobileOffers.beginProbe(), "paired", "fresh", fresh, now)
	if wire, signal := mobileOffers.take("paired", now); signal != fresh || wire != "fresh" {
		t.Fatal("fresh round rejected")
	}
}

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
	testSignalBackup(t, false)
}

func TestDefaultNetworkRecoversTwoStalledReads(t *testing.T) {
	testSignalBackup(t, true)
}

type connectedOfferError struct{}

func (connectedOfferError) RoundTrip(r *http.Request) (*http.Response, error) {
	if trace := httptrace.ContextClientTrace(r.Context()); trace != nil && trace.GotConn != nil {
		trace.GotConn(httptrace.GotConnInfo{})
	}
	return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody, Request: r}, nil
}

func TestHandshakeRetrySkippedAfterHTTPResponse(t *testing.T) {
	profile, err := newFixedProfile("https://example.org", true)
	if err != nil {
		t.Fatal(err)
	}
	peer, _ := parseSignalCode(profile.Code)
	extra := new(countedMissing)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	reject := connectedOfferError{}
	_, err = raceFixedOffer(ctx, peer, reject, reject, time.Millisecond, reject, extra)
	if err == nil || !strings.HasPrefix(err.Error(), "signalingRejected") || extra.reads.Load() != 0 {
		t.Fatalf("got %v, %d extra reads", err, extra.reads.Load())
	}
}

func TestHandshakeRetryAfterThreeStalls(t *testing.T) {
	mailbox := &signalServer{}
	server := httptest.NewTLSServer(mailbox)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	profile, err := newFixedProfile(server.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	host, _ := parseSignalCode(profile.Code)
	host.http.Transport = server.Client().Transport
	host.owner = base64.RawURLEncoding.EncodeToString(profile.Owner)
	host.round = strings.Repeat("e", 32)
	if err = host.publish(ctx, "offer", "current"); err != nil {
		t.Fatal(err)
	}
	client, _ := parseSignalCode(profile.Code)
	stalled := []stalledSignal{{make(chan struct{})}, {make(chan struct{})}, {make(chan struct{})}}
	var progress offerProgress
	offer, err := raceFixedOffer(httptrace.WithClientTrace(ctx, progress.trace()), client, stalled[0], stalled[1], time.Millisecond, stalled[2], server.Client().Transport)
	if err != nil || offer != "current" || client.round != host.round || progress.timeoutCode() != -7 {
		t.Fatalf("handshake fallback failed: %v", err)
	}
	for _, lost := range stalled {
		select {
		case <-lost.stopped:
		case <-ctx.Done():
			t.Fatal("did not cancel stalled attempt")
		}
	}
}

func testSignalBackup(t *testing.T, twoStalled bool) {
	t.Helper()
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
	var offer string
	if twoStalled {
		second := stalledSignal{make(chan struct{})}
		offer, err = raceFixedOffer(ctx, peer, slow, second, 5*time.Millisecond, bound)
		select {
		case <-second.stopped:
		case <-ctx.Done():
			t.Fatal("second stalled request was not canceled")
		}
	} else {
		offer, err = raceFixedOffer(ctx, peer, slow, bound, 5*time.Millisecond)
	}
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

type countedMissing struct{ reads atomic.Int32 }

func (c *countedMissing) RoundTrip(r *http.Request) (*http.Response, error) {
	c.reads.Add(1)
	return emptyOfferSignal{}.RoundTrip(r)
}

func TestAbsentInvitationDoesNotStartThirdRequest(t *testing.T) {
	profile, err := newFixedProfile("https://example.org", true)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := parseSignalCode(profile.Code)
	if err != nil {
		t.Fatal(err)
	}
	missing := new(countedMissing)
	_, err = raceFixedOffer(context.Background(), peer, missing, missing, time.Second, missing)
	if err != errFixedOfferMissing || missing.reads.Load() != 2 {
		t.Fatalf("missing invitation: %v after %d reads", err, missing.reads.Load())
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

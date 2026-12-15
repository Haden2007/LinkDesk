//go:build android || openharmony || linkdesk_signal_family_test

package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"time"
)

var errFixedOfferMissing = errors.New("expired")
var mobileOffers fixedOfferCache

// Keep only the last successful round, never an invitation or its secret.
// A reconnect can arrive before the host has retired its old offer.
type mobileRound struct{ id, round string }

var consumedRound atomic.Pointer[mobileRound]

func rememberMobileRound(signal *signalClient) {
	if signal != nil && signal.fixed && signal.round != "" {
		consumedRound.Store(&mobileRound{signal.id, signal.round})
	}
}

func mobileRoundUsed(signal *signalClient) bool {
	prev := consumedRound.Load()
	return signal != nil && prev != nil && prev.id == signal.id && prev.round == signal.round
}

// Presence reads the authenticated offer without sending an answer or opening a tunnel.
func probeMobileFixedInvitation(invitation string) int {
	signal, err := parseSignalCode(invitation)
	if err != nil || !signal.fixed {
		return 0
	}
	epoch := mobileOffers.beginProbe()
	// Presence is a short, repeatable check. Keep the longer connection
	// budget for explicit opens and never treat a timeout as a revoked offer.
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	wire, err := fetchMobileFixedOffer(ctx, signal)
	if errors.Is(err, errFixedOfferMissing) {
		mobileOffers.finishProbe(epoch, "", "", nil, time.Now())
		return 0
	}
	if err != nil {
		return -1
	}
	prefix := offer
	if strings.HasPrefix(wire, offer6) {
		prefix = offer6
	}
	if _, err := decodeCode(wire, prefix); err != nil {
		mobileOffers.finishProbe(epoch, "", "", nil, time.Now())
		return 0
	}
	mobileOffers.finishProbe(epoch, invitation, wire, signal, time.Now())
	return 1
}

func fixedSignalFamily(family string) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = fixedSignalDial(family)
	return transport
}

var mobileSignalV6 = fixedSignalFamily("tcp6")
var mobileSignalV4 = fixedSignalFamily("tcp4")

func readMobileOffer(ctx context.Context, signal *signalClient) (string, error) {
	var networkID atomic.Int32
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		conn := info.Conn
		if secure, ok := conn.(interface{ NetConn() net.Conn }); ok {
			conn = secure.NetConn()
		}
		if bound, ok := conn.(*boundSignalConn); ok {
			networkID.Store(bound.networkID)
		}
	}})
	data, status, err := signal.call(ctx, http.MethodGet, "offer", nil)
	if err != nil {
		return "", err
	}
	switch status {
	case http.StatusOK:
		if mobileRoundUsed(signal) {
			signal.round = ""
			return "", errFixedOfferMissing
		}
		signal.networkID = networkID.Load()
		return string(data), nil
	case http.StatusNotFound, http.StatusNoContent:
		return "", errFixedOfferMissing
	default:
		return "", errors.New("signalingRejected: " + http.StatusText(status))
	}
}

func fetchMobileFixedOffer(ctx context.Context, signal *signalClient) (string, error) {
	req, err := http.NewRequest(http.MethodGet, signal.endpoint, nil)
	if err != nil {
		return "", err
	}
	proxy, err := http.ProxyFromEnvironment(req)
	if err != nil || proxy != nil || signal.http.Transport != nil {
		return readMobileOffer(ctx, signal)
	}
	return raceFixedOffer(ctx, signal, mobileSignalV6, mobileSignalV4, 100*time.Millisecond)
}

func waitForMobileFixedOffer(ctx context.Context, signal *signalClient) (string, error) {
	delays := [...]time.Duration{250, 500, 900, 1350}
	for attempt := 0; ; attempt++ {
		offer, err := fetchMobileFixedOffer(ctx, signal)
		if !errors.Is(err, errFixedOfferMissing) || attempt == len(delays) {
			return offer, err
		}
		// A paired host briefly has no offer while closing or rotating a round.
		timer := time.NewTimer(delays[attempt] * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
		}
	}
}

// Race only the read. A successful read authenticates the offer and its round.
// Publish the answer exactly once, over the transport that returned the offer.
func raceFixedOffer(parent context.Context, signal *signalClient, first, second http.RoundTripper, delay time.Duration) (string, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	type result struct {
		client signalClient
		offer  string
		err    error
	}
	done := make(chan result, 2)
	start := func(transport http.RoundTripper) {
		peer := *signal
		httpClient := *signal.http
		httpClient.Transport = transport
		peer.http = &httpClient
		go func() {
			offer, err := readMobileOffer(ctx, &peer)
			done <- result{peer, offer, err}
		}()
	}
	start(first)
	timer := time.NewTimer(delay)
	defer timer.Stop()
	fallback := timer.C
	var missing bool
	var grace <-chan time.Time
	for received := 0; ; {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-grace:
			return "", errFixedOfferMissing
		case <-fallback:
			start(second)
			fallback = nil
		case r := <-done:
			if r.err == nil {
				signal.http, signal.round, signal.networkID = r.client.http, r.client.round, r.client.networkID
				return r.offer, nil
			}
			missing = missing || errors.Is(r.err, errFixedOfferMissing)
			if received == 1 {
				if missing {
					return "", errFixedOfferMissing
				}
				return "", r.err
			}
			// A rotating offer can return 404 on a healthy link while the
			// other family has a blackholed route. Give the other read a
			// chance to win, but do not spend the entire resume budget on it.
			if missing {
				grace = time.After(350 * time.Millisecond)
			}
			received++
			if fallback != nil {
				start(second)
				fallback = nil
			}
		}
	}
}

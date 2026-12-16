//go:build android || openharmony || linkdesk_signal_family_test

package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

var errFixedOfferMissing = errors.New("expired")
var mobileOffers fixedOfferCache

// Only the short-lived setup phase has a budget. Once the server accepts
// the answer the same context must live for ICE, QUIC and the entire stream.
func runFixedSetup(parent context.Context, budget time.Duration,
	run func(context.Context, func()) error) error {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	timer := time.AfterFunc(budget, func() { cancel(context.DeadlineExceeded) })
	defer timer.Stop()
	err := run(ctx, func() { timer.Stop() })
	if context.Cause(ctx) == context.DeadlineExceeded && parent.Err() == nil {
		return errors.New("fixedSetupTimeout")
	}
	return err
}

type mobileAnswerTransport struct {
	http.RoundTripper
	sending func()
	timeout time.Duration
}

func (t mobileAnswerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.sending()
	// PUT only uses the status code. Bound the wait for headers here:
	// http.Client.Timeout may otherwise replace the lost-receipt error.
	ctx, cancel := context.WithTimeout(req.Context(), t.timeout)
	defer cancel()
	var sent atomic.Bool
	trace := &httptrace.ClientTrace{WroteRequest: func(info httptrace.WroteRequestInfo) {
		if info.Err == nil {
			sent.Store(true)
		}
	}}
	resp, err := t.RoundTripper.RoundTrip(req.WithContext(httptrace.WithClientTrace(ctx, trace)))
	if err != nil && resp == nil && sent.Load() && req.Method == http.MethodPut {
		return nil, errAnswerReceiptUnknown
	}
	return resp, err
}

// Wrap only the session's copy. The authenticated route, certificate
// configuration and redirect policy must survive the switch from GET to PUT.
func prepareMobileAnswer(signal *signalClient, sending func()) {
	client := *signal.http
	route := client.Transport
	if route == nil {
		route = http.DefaultTransport
	}
	if client.Timeout == 0 || client.Timeout > 6*time.Second {
		client.Timeout = 6 * time.Second
	}
	client.Transport = mobileAnswerTransport{route, sending, client.Timeout}
	client.Timeout = 0
	signal.http = &client
}

// The manual HTTP diagnostic must never send a pairing code, a custom CA
// configuration or the authenticated mailbox path to the native HTTP stack.
func fixedDiagnosticOrigin(invitation string) string {
	s, err := parseSignalCode(invitation)
	if err != nil || !s.fixed || s.http.Transport != nil {
		return ""
	}
	return s.endpoint
}

// Only report the furthest phase reached across the parallel reads. Never
// retain URLs, peer addresses, credentials, or underlying error text.
type offerProgress struct{ phases atomic.Uint32 }

func (p *offerProgress) trace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		TLSHandshakeStart:    func() { p.phases.Or(1) },
		GotConn:              func(httptrace.GotConnInfo) { p.phases.Or(2) },
		GotFirstResponseByte: func() { p.phases.Or(4) },
	}
}

func (p *offerProgress) timeoutCode() int {
	phases := p.phases.Load()
	switch {
	case phases&4 != 0:
		return -7
	case phases&2 != 0:
		return -6
	case phases&1 != 0:
		return -5
	default:
		return -2
	}
}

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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var progress offerProgress
	wire, err := fetchMobileFixedOffer(httptrace.WithClientTrace(ctx, progress.trace()), signal)
	if errors.Is(err, errFixedOfferMissing) {
		mobileOffers.finishProbe(epoch, "", "", nil, time.Now())
		return 0
	}
	if err != nil {
		// Only return coarse failure categories. A URL or a raw error can
		// contain the invitation's identifier.
		if errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err) {
			return progress.timeoutCode()
		}
		if strings.HasPrefix(err.Error(), "signalingRejected") {
			mobileOffers.finishProbe(epoch, "", "", nil, time.Now())
			return -3
		}
		if err.Error() == "signalingAuthentication" {
			mobileOffers.finishProbe(epoch, "", "", nil, time.Now())
			return -4
		}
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
	// Per-network, bounded, memory-only TLS resumption for repeated probes.
	if transport.TLSClientConfig == nil {
		transport.TLSClientConfig = &tls.Config{}
	}
	transport.TLSClientConfig.ClientSessionCache = tls.NewLRUClientSessionCache(4)
	transport.DialContext = fixedSignalDial(family)
	return transport
}

type signalPaths struct{ v6, v4, backup, retry *http.Transport }

func newSignalPaths() *signalPaths {
	return &signalPaths{fixedSignalFamily("tcp6"), fixedSignalFamily("tcp4"), newMobileSignalBackup(true), newMobileSignalBackup(false)}
}

var mobilePaths atomic.Pointer[signalPaths]

func init() { mobilePaths.Store(newSignalPaths()) }

func resetMobileSignalNetwork() {
	// An offer can hold a socket bound to the old VPN or Wi-Fi network.
	// Retire the whole pool so late dials cannot re-enter a new network.
	old := mobilePaths.Swap(newSignalPaths())
	mobileOffers.take("", time.Now()) // discard, also invalidates any pending probe
	go func() {
		old.v6.CloseIdleConnections()
		old.v4.CloseIdleConnections()
		if old.backup != nil {
			old.backup.CloseIdleConnections()
			old.retry.CloseIdleConnections()
		}
	}()
}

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
	paths := mobilePaths.Load()
	if paths.backup != nil {
		return raceFixedOffer(ctx, signal, paths.v6, paths.v4, 100*time.Millisecond, paths.backup, paths.retry)
	}
	return raceFixedOffer(ctx, signal, paths.v6, paths.v4, 100*time.Millisecond)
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
func raceFixedOffer(parent context.Context, signal *signalClient, first, second http.RoundTripper, delay time.Duration, backup ...http.RoundTripper) (string, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	type result struct {
		client signalClient
		offer  string
		err    error
	}
	routes := []http.RoundTripper{first, second}
	if len(backup) > 0 && backup[0] != nil {
		routes = append(routes, backup[0])
		if len(backup) > 1 && backup[1] != nil {
			routes = append(routes, backup[1])
		}
	}
	var connected atomic.Bool
	if len(routes) > 3 {
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }})
	}
	done := make(chan result, len(routes))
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
	start(routes[0])
	started := 1
	timer := time.NewTimer(delay)
	defer timer.Stop()
	fallback := timer.C
	launchNext := func() {
		// Only make a fourth read on HarmonyOS if no connection, including
		// a pooled one, finished TLS. Don't add load to a slow HTTP server.
		if started == 3 && connected.Load() {
			routes = routes[:started]
			fallback = nil
			return
		}
		start(routes[started])
		started++
		fallback = nil
		if started < len(routes) {
			// A TCP connection can succeed even when TLS or the HTTP
			// response stalls. Hedge only the idempotent invitation read.
			if started == 3 {
				timer.Reset(1250 * time.Millisecond)
			} else {
				timer.Reset(300 * time.Millisecond)
			}
			fallback = timer.C
		}
	}
	var missing bool
	var grace <-chan time.Time
	for received := 0; ; {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-grace:
			return "", errFixedOfferMissing
		case <-fallback:
			if missing && started >= 2 {
				fallback = nil
			} else {
				launchNext()
			}
		case r := <-done:
			if r.err == nil {
				signal.http, signal.round, signal.networkID = r.client.http, r.client.round, r.client.networkID
				return r.offer, nil
			}
			missing = missing || errors.Is(r.err, errFixedOfferMissing)
			received++
			if received == len(routes) || (missing && received == started && started >= 2) {
				if missing {
					return "", errFixedOfferMissing
				}
				return "", r.err
			}
			// A rotating offer can return 404 on a healthy link while the
			// other family has a blackholed route. Give the other read a
			// chance to win, but do not spend the entire resume budget on it.
			if missing && grace == nil {
				grace = time.After(350 * time.Millisecond)
			}
			if fallback != nil && (started == 1 || (!missing && received == started)) {
				launchNext()
				if received == len(routes) {
					return "", r.err
				}
			}
		}
	}
}

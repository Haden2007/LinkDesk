package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/pion/ice/v4"
)

type localInvitation struct {
	code    string
	client  *signalClient
	mailbox *signalServer
	boundIP net.IP
	close   func()
}

var errSavedInviteUnavailable = errors.New("signalingSavedAddress")

func usesLocalAddress(candidates []string, address net.IP) bool {
	for _, encoded := range candidates {
		candidate, err := ice.UnmarshalCandidate(encoded)
		if err == nil && address.Equal(net.ParseIP(candidate.Address())) {
			return true
		}
	}
	return false
}

func preferredLocalIPv6(candidates []string) []string {
	stableAddresses := stableGlobalIPv6Addresses()
	if len(stableAddresses) == 0 {
		return candidates
	}
	stable := make([]string, 0, len(candidates))
	for _, encoded := range candidates {
		candidate, err := ice.UnmarshalCandidate(encoded)
		if err == nil {
			if _, exists := stableAddresses[net.ParseIP(candidate.Address()).String()]; exists {
				stable = append(stable, encoded)
			}
		}
	}
	if len(stable) > 0 {
		return stable
	}
	return candidates
}

func openLocalInvitation(candidates []string, cert tls.Certificate, pin [sha256.Size]byte, savedCode string, network ice.NetworkType) (*localInvitation, error) {
	var listener net.Listener
	var savedIP net.IP
	var client *signalClient
	var err error
	if savedCode != "" {
		client, err = parseSignalCode(savedCode)
		if err != nil {
			return nil, err
		}
		endpoint, err := url.Parse(client.endpoint)
		if err != nil || endpoint.Port() != "48108" {
			return nil, errors.New("signalingProfile")
		}
		savedIP = net.ParseIP(endpoint.Hostname())
		if !usesLocalAddress(candidates, savedIP) {
			savedIP = nil
		}
	}
	if savedIP == nil && network == ice.NetworkTypeUDP6 {
		candidates = preferredLocalIPv6(candidates)
	}
	if savedIP == nil && network == ice.NetworkTypeUDP4 {
		// UDP connect selects the default route without sending a datagram.
		if route, e := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 9}); e == nil {
			ip := route.LocalAddr().(*net.UDPAddr).IP
			route.Close()
			for i, encoded := range candidates {
				c, e := ice.UnmarshalCandidate(encoded)
				if e == nil && c.Type() == ice.CandidateTypeHost && ip.Equal(net.ParseIP(c.Address())) {
					candidates = append([]string{candidates[i]}, candidates...)
					break
				}
			}
		}
	}
	for _, encoded := range candidates {
		candidate, err := ice.UnmarshalCandidate(encoded)
		if err != nil {
			continue
		}
		if ip := net.ParseIP(candidate.Address()); candidate.Type() == ice.CandidateTypeHost && hostIP(network, ip) &&
			(savedIP == nil || savedIP.Equal(ip)) {
			listener, err = net.ListenTCP("tcp", &net.TCPAddr{IP: ip, Port: 48108})
			if err == nil {
				break
			}
			listener = nil
		}
	}
	if listener == nil {
		if savedIP != nil {
			return nil, errSavedInviteUnavailable
		}
		return nil, errors.New("signalingListen")
	}
	invitation := savedCode
	if invitation == "" {
		invitation, client, err = encodeSignalCode("https://"+listener.Addr().String(), pin[:])
		if err != nil {
			_ = listener.Close()
			return nil, err
		}
		invitation = reconnectCode + invitation[len(signaledCode):]
	}
	mailbox := &signalServer{onlyID: client.id}
	server := &http.Server{
		Handler: mailbox, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: 5 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 4096,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}},
	}
	go func() { _ = server.ServeTLS(listener, "", "") }()
	boundIP := listener.Addr().(*net.TCPAddr).IP
	discovery, _ := openDiscovery(boundIP.To4() != nil, invitationName(client.id), boundIP)
	closeInvite := func() {
		if discovery != nil {
			discovery.Close()
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if server.Shutdown(ctx) != nil {
			_ = server.Close()
		}
		_ = listener.Close()
	}
	return &localInvitation{invitation, client, mailbox, boundIP, closeInvite}, nil
}

func (inv *localInvitation) advertise(offer string) error {
	sealed, err := inv.client.seal("offer", []byte(offer))
	if err != nil {
		return err
	}
	inv.mailbox.Lock()
	inv.mailbox.slots = map[string]*signalSlot{inv.client.id: {offer: sealed, until: time.Now().Add(wait)}}
	inv.mailbox.Unlock()
	return nil
}

func (inv *localInvitation) answer(ctx context.Context, prefix string) (ticket, error) {
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	networkTick := time.NewTicker(4 * time.Second)
	defer networkTick.Stop()
	for {
		body, status := inv.mailbox.exchange(http.MethodGet, inv.client.id, "answer", nil, time.Now())
		switch status {
		case http.StatusOK:
			result, err := inv.client.open("answer", body)
			if err != nil {
				return ticket{}, err
			}
			return decodeCode(string(result), prefix)
		case http.StatusNotFound:
			return ticket{}, errors.New("expired")
		}
		select {
		case <-ctx.Done():
			return ticket{}, ctx.Err()
		case <-networkTick.C:
			ifaces, err := net.Interfaces()
			if err == nil && !slices.ContainsFunc(ifaces, func(i net.Interface) bool {
				return i.Flags&net.FlagUp != 0 && ownsAddress(i, inv.boundIP)
			}) {
				return ticket{}, errSavedInviteUnavailable
			}
		case <-ticker.C:
		}
	}
}

func runLocalHost(ctx context.Context, emit reporter, files filePermissions, profilePath string, ipv4 bool) error {
	var saved localProfile
	var cert tls.Certificate
	var pin [sha256.Size]byte
	var err error
	if profilePath != "" {
		saved, err = loadLocalProfile(profilePath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.New("signalingProfile")
		}
	}
	if saved.Code == "" && os.Getenv("LINKDESK_SIGNAL_URL") != "" {
		saved, err = newFixedProfile(os.Getenv("LINKDESK_SIGNAL_URL"), ipv4)
		if err != nil {
			return err
		}
		if profilePath != "" {
			if err := saveLocalProfile(profilePath, saved); err != nil {
				return errors.New("signalingProfile")
			}
		}
	}
	if strings.HasPrefix(saved.Code, fixedCode) {
		return runFixedHost(ctx, emit, files, saved)
	}
	if saved.Code != "" {
		cert, pin, err = saved.credentials()
		if err == nil {
			client, parseErr := parseSignalCode(saved.Code)
			if parseErr != nil {
				return parseErr
			}
			uri, parseErr := url.Parse(client.endpoint)
			if parseErr != nil {
				return parseErr
			}
			ipv4 = net.ParseIP(uri.Hostname()).To4() != nil
		}
	} else {
		cert, pin, err = certificate()
	}
	if err != nil {
		return err
	}
	var inv *localInvitation
	network, offerPrefix, answerPrefix, stunURI := ice.NetworkTypeUDP6, offer6, answer6, ""
	if ipv4 {
		network, offerPrefix, answerPrefix, stunURI = ice.NetworkTypeUDP4, offer, answer, stunServer
	}
	retryDelay := 2 * time.Second
	for ctx.Err() == nil {
		if err := func() error {
			agent, err := newAgent(network, stunURI)
			if err != nil {
				return err
			}
			defer agent.Close()
			local, err := gather(ctx, agent, network)
			if err != nil {
				if saved.Code != "" && ctx.Err() == nil {
					return errSavedInviteUnavailable
				}
				return err
			}
			if inv != nil && !usesLocalAddress(local.Candidates, inv.boundIP) {
				return errSavedInviteUnavailable
			}
			if inv == nil {
				inv, err = openLocalInvitation(local.Candidates, cert, pin, saved.Code, network)
				if err != nil {
					return err
				}
				if profilePath != "" && saved.Code == "" {
					profile := localProfile{Code: inv.code, Certificate: cert.Certificate[0], PrivateKey: cert.PrivateKey.(ed25519.PrivateKey)}
					if err := saveLocalProfile(profilePath, profile); err != nil {
						return errors.New("signalingProfile")
					}
					saved = profile
				}
			}
			retryDelay = 2 * time.Second
			local.Pin = pin
			offer, err := encodeCode(local, offerPrefix)
			if err != nil {
				return err
			}
			if err := inv.advertise(offer); err != nil {
				return err
			}
			emit("offer", inv.code)
			peer, err := inv.answer(ctx, answerPrefix)
			inv.mailbox.Lock()
			delete(inv.mailbox.slots, inv.client.id)
			inv.mailbox.Unlock()
			if errors.Is(err, errSavedInviteUnavailable) {
				return err
			}
			if err != nil || peer.OfferHash != sha256.Sum256([]byte(offer)) {
				return nil // Rotate the offer after expiry or a stale answer.
			}
			connection, path, err := connect(ctx, agent, true, network, local, peer, cert, directQUICConfig(false), nil)
			if err != nil {
				return nil // A changed client network can invalidate this ICE attempt.
			}
			defer connection.CloseWithError(0, "")
			_ = serveHost(ctx, connection, path, emit, files)
			return nil
		}(); err != nil {
			if inv != nil {
				inv.close()
				inv = nil
			}
			if !errors.Is(err, errSavedInviteUnavailable) {
				return err
			}
			emit("waitingNetwork", "")
			timer := time.NewTimer(retryDelay)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
			}
			retryDelay = min(15*time.Second, 2*retryDelay)
		}
	}
	if inv != nil {
		inv.close()
	}
	return ctx.Err()
}

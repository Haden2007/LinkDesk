package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"
	"github.com/quic-go/quic-go"
)

const (
	stunServer          = "stun:stun.cloudflare.com:3478"
	protocol            = "linkdesk-direct-v1"
	paddedVideoProtocol = "linkdesk-direct-v2"
	wholeVideoProtocol  = "linkdesk-direct-v3"
	offer               = "LD4-O-"
	answer              = "LD4-A-"
	offer6              = "LD6P-O-"
	answer6             = "LD6P-A-"

	dualUDP = ice.NetworkType(0)
)

type ticket struct {
	TalkOnlyV1          bool   `json:",omitempty"`
	IrohPacketV1        []byte `json:",omitempty"`
	Ufrag               string
	Password            string
	Candidates          []string
	Pin                 [sha256.Size]byte
	OfferHash           [sha256.Size]byte
	AlternateCandidates []string          `json:",omitempty"`
	LinkLocal           []scopedCandidate `json:",omitempty"`
}

type event struct {
	State string
	Value string
}

type reporter func(state, value string)

func report(state, value string) {
	_ = json.NewEncoder(os.Stdout).Encode(event{state, value})
}

func main() {
	if err := run(); err != nil {
		report("error", err.Error())
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) == 2 && os.Args[1] == "hap-review" {
		return runHapReview(os.Stdin, report)
	}
	if len(os.Args) == 2 && os.Args[1] == "check-invitation" {
		line := bufio.NewScanner(os.Stdin)
		if !line.Scan() || !(strings.HasPrefix(line.Text(), reconnectCode) || strings.HasPrefix(line.Text(), fixedCode)) {
			return errors.New("invalidCode")
		}
		signal, err := parseSignalCode(line.Text())
		if err != nil {
			return err
		}
		probeTimeout := 4 * time.Second
		if signal.fixed {
			probeTimeout = signal.http.Timeout
		}
		ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
		defer cancel()
		wire, err := signal.fetch(ctx, "offer", false)
		if err != nil {
			return err
		}
		prefix, family := offer, "IPv4"
		if strings.HasPrefix(wire, offer6) {
			prefix, family = offer6, "IPv6"
		}
		if _, err := decodeCode(wire, prefix); err != nil {
			return err
		}
		report("available", family)
		return nil
	}
	if len(os.Args) == 2 && os.Args[1] == "signal" {
		server := &http.Server{
			Addr: "127.0.0.1:48108", Handler: &signalServer{},
			ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 8 * time.Second,
			WriteTimeout: 8 * time.Second, IdleTimeout: 30 * time.Second,
		}
		return server.ListenAndServe()
	}
	if len(os.Args) < 2 || (os.Args[1] != "host" && os.Args[1] != "host6" &&
		os.Args[1] != "host6-local" && os.Args[1] != "host4-local" && os.Args[1] != "client" && os.Args[1] != "talk-client") {
		return errors.New("invalidRole")
	}
	talkOnly := os.Args[1] == "talk-client"
	host := os.Args[1] != "client" && !talkOnly
	files := filePermissions{voice: &desktopVoice{host: host, emit: report}}
	if host {
		files.clipboard = &clipboardShare{}
		files.folder = &folderShare{}
		files.folderUploads = &folderReceiver{emit: report}
		defer files.folder.close()
	}
	var localProfile string
	if len(os.Args) > 2 {
		if !host {
			return errors.New("invalidRole")
		}
		options := flag.NewFlagSet("host", flag.ContinueOnError)
		share := options.String("share-file", "", "")
		receive := options.String("receive-file", "", "")
		profile := options.String("local-profile", "", "")
		if len(os.Args) == 3 && !strings.HasPrefix(os.Args[2], "-") {
			*share = os.Args[2]
		} else if err := options.Parse(os.Args[2:]); err != nil || options.NArg() != 0 {
			return errors.New("invalidRole")
		}
		if *profile != "" {
			if (os.Args[1] != "host6-local" && os.Args[1] != "host4-local") || !filepath.IsAbs(*profile) {
				return errors.New("invalidRole")
			}
			localProfile = *profile
		}
		if *share != "" {
			var err error
			files.shared, err = openSharedFile(*share)
			if err != nil {
				return errors.New("fileUnavailable")
			}
			defer files.shared.file.Close()
		}
		if *receive != "" {
			if !filepath.IsAbs(*receive) {
				return errors.New("fileInvalid")
			}
			files.uploads = &uploadSink{destination: *receive}
		}
	}
	// Closing the app's pipe also tears down the helper if the app exits unexpectedly.
	lines := make(chan string, 1)
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		defer cancel()
		input := bufio.NewScanner(os.Stdin)
		input.Buffer(make([]byte, 4096), max(maxCode+64, base64.StdEncoding.EncodedLen(maxClipboard)+64))
		for input.Scan() {
			if command, ok := strings.CutPrefix(input.Text(), "voice "); ok {
				files.voice.command(command)
				continue
			}
			if command, clipboard := strings.CutPrefix(input.Text(), clipboardCommand); clipboard && files.clipboard != nil {
				if generation, ok := files.clipboard.update(command); ok {
					report("clipboardUpdated", generation)
				} else {
					report("clipboardRejected", "")
				}
				continue
			}
			if command, clipboard := strings.CutPrefix(input.Text(), clipboardReceiveCommand); clipboard && files.clipboard != nil {
				files.clipboard.setReceiving(command, report)
				continue
			}
			if command, folder := strings.CutPrefix(input.Text(), "share-folder "); folder && files.folder != nil {
				var directory string
				if err := json.Unmarshal([]byte(command), &directory); err == nil {
					files.folder.update(parent, directory, report)
				} else {
					report("folderRejected", "")
				}
				continue
			}
			if command, folder := strings.CutPrefix(input.Text(), "receive-folder "); folder && files.folderUploads != nil {
				var directory string
				if err := json.Unmarshal([]byte(command), &directory); err != nil {
					report("folderReceiveRejected", "")
				} else {
					files.folderUploads.update(parent, directory)
				}
				continue
			}
			select {
			case lines <- input.Text():
			case <-parent.Done():
				return
			}
		}
	}()

	if os.Args[1] == "host6-local" || os.Args[1] == "host4-local" {
		return runLocalHost(parent, report, files, localProfile, os.Args[1] == "host4-local")
	}
	return runSession(parent, host, os.Args[1] == "host6", lines, report,
		clientEndpoint{talkOnly: talkOnly, address: net.IPv4(127, 0, 0, 1), offset: portOffset, commands: lines, files: files})
}

func runSession(parent context.Context, host, ipv6 bool, lines <-chan string, emit reporter, endpoint clientEndpoint) error {
	var err error
	var signaling *signalClient
	var invitation string
	if host {
		if configured := os.Getenv("LINKDESK_SIGNAL_URL"); configured != "" {
			invitation, signaling, err = makeSignalCode(configured)
			if err != nil {
				return err
			}
		}
	}
	return exchangeSession(parent, host, ipv6, lines, emit, endpoint, invitation, signaling)
}

var errAnswerReceiptUnknown = errors.New("answerReceiptUnknown")
var errTalkUnavailable = errors.New("talkUnavailable")

func exchangeSession(parent context.Context, host, ipv6 bool, lines <-chan string, emit reporter, endpoint clientEndpoint, invitation string, signaling *signalClient) error {
	receiptPending := false
	var remote ticket
	var firstCode string
	var err error
	if !host {
		firstCode, err = receiveCode(parent, lines)
		if err != nil {
			return err
		}
		if endpoint.commands != nil {
			endpoint.filePeer = sha256.Sum256([]byte(firstCode))
		}
		if isSignalCode(firstCode) {
			signaling, err = parseSignalCode(firstCode)
			if err != nil {
				return err
			}
			firstCode, err = signaling.fetch(parent, "offer", false)
			if err != nil {
				return err
			}
		}
		ipv6 = strings.HasPrefix(firstCode, offer6)
	}
	offerPrefix, answerPrefix, network, stunURI := offer, answer, ice.NetworkTypeUDP4, stunServer
	if ipv6 {
		offerPrefix, answerPrefix, network, stunURI = offer6, answer6, ice.NetworkTypeUDP6, ""
	}
	if !host {
		remote, err = decodeCode(firstCode, offerPrefix)
		if err != nil {
			return err
		}
	}
	supportsTalk := signaling != nil && signaling.fixed && (endpoint.files.voice != nil || (!host && endpoint.dialTalk != nil))
	if endpoint.talkOnly && (!supportsTalk || !remote.TalkOnlyV1) {
		return errTalkUnavailable
	}
	preferred := network
	// A fixed invitation survives network changes. Keep its preferred family
	// in the offer and advertise the other family when it is available.
	if signaling != nil && ((host && (ipv6 || signaling.fixed)) ||
		(!host && len(remote.AlternateCandidates) != 0)) {
		network, stunURI = dualUDP, stunServer
	}

	var media mediaRoute
	if !host && signaling != nil && signaling.fixed && signaling.networkID != 0 {
		media = platformMediaRoute(signaling.networkID)
	}
	agent, err := newAgent(network, stunURI, media.ice...)
	if err != nil {
		return fmt.Errorf("iceDiscovery: %w", err)
	}
	defer agent.Close()
	local, err := gather(parent, agent, network)
	if err != nil {
		return fmt.Errorf("iceDiscovery: %w", err)
	}
	cert, pin, err := certificate()
	if err != nil {
		return err
	}
	local.Pin = pin
	local.TalkOnlyV1 = (host && supportsTalk) || endpoint.talkOnly
	fallback := offerFallback(&local, host, remote, signaling, endpoint.irohPath)
	var scoped []scopedSocket
	if signaling != nil && signaling.fixed && (host || len(remote.LinkLocal) != 0) {
		scoped = openScopedSockets(media)
		defer closeScopedSockets(scoped)
		for _, socket := range scoped {
			local.LinkLocal = append(local.LinkLocal, socket.candidate)
		}
	}
	if network == dualUDP {
		local.prefer(preferred)
		if host && len(local.AlternateCandidates) == 0 {
			primary, err := ice.UnmarshalCandidate(local.Candidates[0])
			if err != nil {
				return err
			}
			if primary.NetworkType() == ice.NetworkTypeUDP6 {
				offerPrefix, answerPrefix = offer6, answer6
			} else {
				offerPrefix, answerPrefix = offer, answer
			}
		}
	}

	if host {
		firstCode, err = encodeCode(local, offerPrefix)
		if err != nil {
			return err
		}
		var response string
		if signaling == nil {
			emit("offer", firstCode)
			response, err = receiveCode(parent, lines)
		} else {
			exchange, cancel := context.WithTimeout(parent, wait)
			defer cancel()
			if err := signaling.publish(exchange, "offer", firstCode); err != nil {
				return err
			}
			emit("offer", invitation)
			response, err = signaling.fetch(exchange, "answer", true)
		}
		if err != nil {
			return err
		}
		remote, err = decodeCode(response, answerPrefix)
		if err != nil {
			return err
		}
		if remote.OfferHash != sha256.Sum256([]byte(firstCode)) {
			return errors.New("wrongOffer")
		}
	} else {
		local.OfferHash = sha256.Sum256([]byte(firstCode))
		response, err := encodeCode(local, answerPrefix)
		if err != nil {
			return err
		}
		if signaling == nil {
			emit("answer", response)
		} else if err := signaling.publish(parent, "answer", response); err != nil {
			if !signaling.fixed || !errors.Is(err, errAnswerReceiptUnknown) || parent.Err() != nil {
				return err
			}
			// Keep the original ICE credentials alive for the rest of the
			// mobile setup budget. Only the pinned peer can confirm delivery.
			receiptPending = true
			emit("starting", "confirm")
		}
		if !receiptPending && endpoint.onChecking != nil {
			endpoint.onChecking()
		}
	}

	talkOnly := endpoint.talkOnly || (host && remote.TalkOnlyV1)
	if talkOnly && !local.TalkOnlyV1 {
		return errTalkUnavailable
	}
	checkContext := parent
	if signaling != nil && !host {
		check, cancel := context.WithTimeout(parent, 45*time.Second)
		defer cancel()
		checkContext = check
	}
	fixedController := !host && signaling != nil && signaling.fixed
	settings := directQUICConfig(fixedController)
	connection, path, err := withFallback(checkContext, fallback.enabled(local, remote), 10*time.Second,
		func(direct context.Context) (*quic.Conn, string, error) {
			return connectSession(direct, agent, host, network, local, remote, cert, scoped, settings)
		}, func(retry context.Context) (*quic.Conn, string, error) {
			emit("fallback", "iroh")
			return fallback.dial(retry, host, remote, cert, settings.Clone(), false)
		})
	if err != nil {
		return err
	}
	defer connection.CloseWithError(0, "")
	if receiptPending && endpoint.onChecking != nil {
		endpoint.onChecking()
	}
	ctx, stop := context.WithCancel(parent)
	defer stop()
	if talkOnly {
		if !host && endpoint.dialTalk != nil {
			// The mobile caller owns exactly one voice stream. Never expose
			// this connection to the desktop, file or clipboard bridges.
			endpoint.dialTalk(connection)
			return nil
		}
		return serveTalkOnly(ctx, connection, path, endpoint.files.voice, emit)
	}
	if host {
		return serveHost(ctx, connection, path, emit, endpoint.files)
	}
	return serveClient(ctx, connection, path, emit, endpoint)
}

func receiveCode(ctx context.Context, lines <-chan string) (string, error) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case line := <-lines:
		return strings.TrimSpace(line), nil
	case <-timer.C:
		return "", errors.New("expired")
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func encodeCode(value ticket, prefix string) (string, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(payload), nil
}

func decodeCode(code, prefix string) (ticket, error) {
	var value ticket
	if len(code) > maxCode || !strings.HasPrefix(code, prefix) {
		return value, errors.New("invalidCode")
	}
	payload, err := base64.RawURLEncoding.Strict().DecodeString(code[len(prefix):])
	if err != nil || json.Unmarshal(payload, &value) != nil || len(value.Ufrag) < 4 ||
		len(value.Ufrag) > 256 || len(value.Password) < 22 || len(value.Password) > 256 ||
		len(value.Candidates) < 1 || len(value.Candidates)+len(value.AlternateCandidates) > 24 ||
		len(value.LinkLocal) > maxScopedCandidates ||
		value.Pin == [sha256.Size]byte{} {
		return ticket{}, errors.New("invalidCode")
	}
	return value, nil
}

func (t *ticket) prefer(network ice.NetworkType) {
	primary, alternate := make([]string, 0, len(t.Candidates)), make([]string, 0, len(t.Candidates))
	for _, encoded := range t.Candidates {
		candidate, err := ice.UnmarshalCandidate(encoded)
		if err != nil {
			continue
		}
		if candidate.NetworkType() == network {
			primary = append(primary, encoded)
		} else {
			alternate = append(alternate, encoded)
		}
	}
	if len(primary) == 0 {
		primary, alternate = alternate, nil
	}
	t.Candidates, t.AlternateCandidates = primary, alternate
}

func directInterface(name string) bool {
	name = strings.ToLower(name)
	return !strings.Contains(name, "tailscale") && !strings.Contains(name, "wireguard") &&
		!strings.HasPrefix(name, "vpn-tun")
}

func newAgent(network ice.NetworkType, uri string, extra ...ice.AgentOption) (*ice.Agent, error) {
	types := []ice.CandidateType{ice.CandidateTypeHost}
	networks := []ice.NetworkType{network}
	if network == dualUDP {
		networks = []ice.NetworkType{ice.NetworkTypeUDP6, ice.NetworkTypeUDP4}
	}
	options := []ice.AgentOption{
		ice.WithNetworkTypes(networks),
		ice.WithMulticastDNSMode(ice.MulticastDNSModeDisabled),
		ice.WithFailedTimeout(wait),
		ice.WithMaxBindingRequests(600),
		ice.WithCheckInterval(600 * time.Millisecond),
		ice.WithInterfaceFilter(directInterface),
		ice.WithIPFilter(func(ip net.IP) bool { return hostIP(network, ip) }),
	}
	if uri != "" {
		server, err := stun.ParseURI(uri)
		if err != nil || server.Scheme != stun.SchemeTypeSTUN {
			return nil, errors.New("invalid STUN URI")
		}
		types = append(types, ice.CandidateTypeServerReflexive)
		options = append(options, ice.WithUrls([]*stun.URI{server}))
	}
	options = append(options, ice.WithCandidateTypes(types))
	return ice.NewAgentWithOptions(append(options, extra...)...)
}

func hostIP(network ice.NetworkType, ip net.IP) bool {
	if network == dualUDP {
		return hostIP(ice.NetworkTypeUDP6, ip) || hostIP(ice.NetworkTypeUDP4, ip)
	}
	if network == ice.NetworkTypeUDP6 {
		addr := ip.To16()
		return len(addr) == net.IPv6len && addr[0]&0xe0 == 0x20
	}
	return ip.To4() != nil && ip.IsGlobalUnicast() && !ip.IsLinkLocalUnicast()
}

func gather(parent context.Context, agent *ice.Agent, network ice.NetworkType) (ticket, error) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	done := make(chan struct{})
	if err := agent.OnCandidate(func(candidate ice.Candidate) {
		if candidate == nil {
			close(done)
		}
	}); err != nil {
		return ticket{}, err
	}
	if err := agent.GatherCandidates(); err != nil {
		return ticket{}, err
	}
	select {
	case <-done:
	case <-ctx.Done():
		if parent.Err() != nil {
			return ticket{}, parent.Err()
		}
	}
	username, password, err := agent.GetLocalUserCredentials()
	if err != nil {
		return ticket{}, err
	}
	candidates, err := agent.GetLocalCandidates()
	if err != nil {
		return ticket{}, err
	}
	local := ticket{Ufrag: username, Password: password}
	// Share public mappings first so interfaces with many local addresses cannot crowd them out.
	networks, limit := []ice.NetworkType{network}, 24
	if network == dualUDP {
		networks, limit = []ice.NetworkType{ice.NetworkTypeUDP6, ice.NetworkTypeUDP4}, 12
	}
	for _, family := range networks {
		count := 0
		for _, kind := range []ice.CandidateType{ice.CandidateTypeServerReflexive, ice.CandidateTypeHost} {
			if family == ice.NetworkTypeUDP6 && kind == ice.CandidateTypeServerReflexive {
				continue
			}
			for _, candidate := range candidates {
				if candidate.Type() == kind && candidate.NetworkType() == family && count < limit &&
					hostIP(family, net.ParseIP(candidate.Address())) {
					local.Candidates = append(local.Candidates, candidate.Marshal())
					count++
				}
			}
		}
	}
	if len(local.Candidates) == 0 {
		if ctx.Err() != nil {
			return ticket{}, ctx.Err()
		}
		if network == dualUDP {
			return ticket{}, errors.New("no UDP candidates")
		}
		return ticket{}, fmt.Errorf("no %s candidates", network)
	}
	return local, nil
}

func certificate() (tls.Certificate, [sha256.Size]byte, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, [sha256.Size]byte{}, err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature,
	}
	data, err := x509.CreateCertificate(rand.Reader, template, template, pub, key)
	return tls.Certificate{Certificate: [][]byte{data}, PrivateKey: key}, sha256.Sum256(data), err
}

// ICE presents a datagram connection after nomination. QUIC owns these packets and
// supplies authenticated encryption, stream multiplexing, and unreliable datagrams.
type icePackets struct{ *ice.Conn }

func (c icePackets) ReadFrom(b []byte) (int, net.Addr, error) {
	n, err := c.Read(b)
	return n, c.RemoteAddr(), err
}

func (c icePackets) WriteTo(b []byte, address net.Addr) (int, error) {
	if remote := c.RemoteAddr(); remote == nil || address.String() != remote.String() {
		return 0, errors.New("ICE peer address changed")
	}
	return c.Write(b)
}

func connect(parent context.Context, agent *ice.Agent, host bool, network ice.NetworkType, local, remote ticket, cert tls.Certificate, settings *quic.Config, allowHandshake <-chan struct{}) (*quic.Conn, string, error) {
	if remote.Ufrag == local.Ufrag || remote.Pin == local.Pin {
		return nil, "", errors.New("invalidCode")
	}
	candidates := remote.Candidates
	if network == dualUDP {
		candidates = append(append([]string(nil), candidates...), remote.AlternateCandidates...)
	}
	for _, value := range candidates {
		candidate, err := ice.UnmarshalCandidate(value)
		if err != nil || (network != dualUDP && candidate.NetworkType() != network) ||
			(candidate.NetworkType() != ice.NetworkTypeUDP4 && candidate.NetworkType() != ice.NetworkTypeUDP6) ||
			(candidate.Type() != ice.CandidateTypeHost && candidate.Type() != ice.CandidateTypeServerReflexive) ||
			(network == ice.NetworkTypeUDP6 && candidate.Type() != ice.CandidateTypeHost) ||
			!hostIP(candidate.NetworkType(), net.ParseIP(candidate.Address())) || candidate.Port() < 1 || candidate.Port() > 65535 {
			return nil, "", errors.New("invalidCode")
		}
		if err := agent.AddRemoteCandidate(candidate); err != nil {
			return nil, "", errors.New("invalidCode")
		}
	}

	ctx, cancel := context.WithTimeout(parent, wait)
	defer cancel()
	var binding *ice.Conn
	var err error
	if host {
		// The response has already arrived, so constrain time spent on connectivity checks.
		check, stop := context.WithTimeout(ctx, 35*time.Second)
		defer stop()
		binding, err = agent.Accept(check, remote.Ufrag, remote.Password)
	} else {
		binding, err = agent.Dial(ctx, remote.Ufrag, remote.Password)
	}
	if err != nil {
		return nil, "", fmt.Errorf("iceFailed: %w", err)
	}
	pair, err := agent.GetSelectedCandidatePair()
	if err != nil || pair == nil {
		return nil, "", errors.New("iceFailed")
	}
	path := fmt.Sprintf("%s/%s", pair.Local.Type(), pair.Remote.Type())
	if pair.Local.NetworkType() == ice.NetworkTypeUDP6 {
		path = "IPv6 " + path
	} else {
		path = "IPv4 " + path
	}
	if allowHandshake != nil {
		select {
		case <-allowHandshake:
		case <-ctx.Done():
			return nil, "", ctx.Err()
		}
	}
	tlsConfig := directTLSConfig(cert, remote.Pin, host)
	packets := icePackets{binding}
	if host {
		listener, err := quic.Listen(packets, tlsConfig, settings)
		if err == nil {
			handshake, stop := context.WithTimeout(ctx, 15*time.Second)
			defer stop()
			var connection *quic.Conn
			connection, err = listener.Accept(handshake)
			if err == nil {
				// Keep the listener alive for the accepted connection.
				go func() { <-connection.Context().Done(); _ = listener.Close() }()
				return connection, path, nil
			}
			_ = listener.Close()
		}
		return nil, "", fmt.Errorf("authenticationFailed: %w", err)
	}
	handshake, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	connection, err := quic.Dial(handshake, packets, binding.RemoteAddr(), tlsConfig, settings)
	if err != nil {
		return nil, "", fmt.Errorf("authenticationFailed: %w", err)
	}
	return connection, path, nil
}

func directTLSConfig(cert tls.Certificate, peerPin [sha256.Size]byte, host bool) *tls.Config {
	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{cert}, NextProtos: []string{wholeVideoProtocol, paddedVideoProtocol, protocol}, MinVersion: tls.VersionTLS13,
		// Pin the peer's exact per-session certificate from the exchanged code.
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 1 {
				actual := sha256.Sum256(raw[0])
				if subtle.ConstantTimeCompare(actual[:], peerPin[:]) == 1 {
					return nil
				}
			}
			return errors.New("unexpected peer certificate")
		},
	}
	if host {
		tlsConfig.ClientAuth = tls.RequireAnyClientCert
	} else {
		tlsConfig.InsecureSkipVerify = true // VerifyPeerCertificate pins the negotiated certificate.
	}
	return tlsConfig
}

func directQUICConfig(fixedController bool) *quic.Config {
	settings := &quic.Config{
		EnableDatagrams: true, MaxIncomingStreams: 16, MaxIncomingUniStreams: -1,
		KeepAlivePeriod: 4 * time.Second, MaxIdleTimeout: 22 * time.Second,
		DisablePathMTUDiscovery: true, InitialPacketSize: 1200,
	}
	if fixedController {
		// A force-stopped controller can't close its connection. Reduce the
		// negotiated idle window so the host publishes a fresh fixed invitation sooner.
		settings.KeepAlivePeriod = 3 * time.Second
		settings.MaxIdleTimeout = 12 * time.Second
	}
	return settings
}

func bridge(stream *quic.Stream, socket *net.TCPConn) {
	defer socket.Close()
	defer stream.CancelRead(0)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := io.Copy(stream, socket); err != nil {
			stream.CancelWrite(1)
		} else {
			_ = stream.Close()
		}
	}()
	if _, err := io.Copy(socket, stream); err != nil {
		stream.CancelWrite(1)
		_ = socket.Close()
	} else {
		_ = socket.CloseWrite()
	}
	<-done
}

func ack(stream *quic.Stream, want byte) error {
	var response [1]byte
	_, err := io.ReadFull(stream, response[:])
	if err != nil {
		return err
	}
	if !bytes.Equal(response[:], []byte{want}) {
		return errors.New("hostUnavailable")
	}
	return nil
}

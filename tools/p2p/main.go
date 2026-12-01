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
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"strings"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"
	"github.com/quic-go/quic-go"
)

const (
	stunServer = "stun:stun.cloudflare.com:3478"
	protocol   = "linkdesk-direct-v1"
	offer      = "LD4-O-"
	answer     = "LD4-A-"
	offer6     = "LD6P-O-"
	answer6    = "LD6P-A-"
	wait       = 5 * time.Minute
	maxCode    = 12000
)

type ticket struct {
	Ufrag      string
	Password   string
	Candidates []string
	Pin        [sha256.Size]byte
	OfferHash  [sha256.Size]byte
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
	if len(os.Args) != 2 || (os.Args[1] != "host" && os.Args[1] != "host6" && os.Args[1] != "client") {
		return errors.New("invalidRole")
	}
	host := os.Args[1] != "client"
	// Closing the app's pipe also tears down the helper if the app exits unexpectedly.
	lines := make(chan string, 1)
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		defer cancel()
		input := bufio.NewScanner(os.Stdin)
		input.Buffer(make([]byte, 4096), maxCode+64)
		for input.Scan() {
			select {
			case lines <- input.Text():
			case <-parent.Done():
				return
			}
		}
	}()

	return runSession(parent, host, os.Args[1] == "host6", lines, report,
		clientEndpoint{address: net.IPv4(127, 0, 0, 1), offset: portOffset})
}

func runSession(parent context.Context, host, ipv6 bool, lines <-chan string, emit reporter, endpoint clientEndpoint) error {
	var remote ticket
	var firstCode string
	var err error
	if !host {
		firstCode, err = receiveCode(parent, lines)
		if err != nil {
			return err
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

	agent, err := newAgent(network, stunURI)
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

	if host {
		firstCode, err = encodeCode(local, offerPrefix)
		if err != nil {
			return err
		}
		emit("offer", firstCode)
		response, err := receiveCode(parent, lines)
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
		emit("answer", response)
	}

	connection, path, err := connect(parent, agent, host, network, local, remote, cert)
	if err != nil {
		return err
	}
	defer connection.CloseWithError(0, "")
	ctx, stop := context.WithCancel(parent)
	defer stop()
	if host {
		return serveHost(ctx, connection, path, emit)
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
		len(value.Candidates) < 1 || len(value.Candidates) > 24 || value.Pin == [sha256.Size]byte{} {
		return ticket{}, errors.New("invalidCode")
	}
	return value, nil
}

func newAgent(network ice.NetworkType, uri string) (*ice.Agent, error) {
	types := []ice.CandidateType{ice.CandidateTypeHost}
	options := []ice.AgentOption{
		ice.WithNetworkTypes([]ice.NetworkType{network}),
		ice.WithMulticastDNSMode(ice.MulticastDNSModeDisabled),
		ice.WithFailedTimeout(wait),
		ice.WithMaxBindingRequests(600),
		ice.WithCheckInterval(600 * time.Millisecond),
		ice.WithInterfaceFilter(func(name string) bool {
			name = strings.ToLower(name)
			return !strings.Contains(name, "tailscale") && !strings.Contains(name, "wireguard") &&
				!strings.HasPrefix(name, "vpn-tun")
		}),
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
	return ice.NewAgentWithOptions(append(options, ice.WithCandidateTypes(types))...)
}

func hostIP(network ice.NetworkType, ip net.IP) bool {
	if network == ice.NetworkTypeUDP6 {
		addr := ip.To16()
		return len(addr) == net.IPv6len && addr[0]&0xe0 == 0x20
	}
	return ip.To4() != nil && ip.IsGlobalUnicast() && !ip.IsLinkLocalUnicast()
}

func gather(ctx context.Context, agent *ice.Agent, network ice.NetworkType) (ticket, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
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
		return ticket{}, ctx.Err()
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
	for _, kind := range []ice.CandidateType{ice.CandidateTypeServerReflexive, ice.CandidateTypeHost} {
		for _, candidate := range candidates {
			if candidate.Type() == kind && hostIP(network, net.ParseIP(candidate.Address())) && len(local.Candidates) < 24 {
				local.Candidates = append(local.Candidates, candidate.Marshal())
			}
		}
	}
	if len(local.Candidates) == 0 {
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

func connect(parent context.Context, agent *ice.Agent, host bool, network ice.NetworkType, local, remote ticket, cert tls.Certificate) (*quic.Conn, string, error) {
	if remote.Ufrag == local.Ufrag || remote.Pin == local.Pin {
		return nil, "", errors.New("invalidCode")
	}
	for _, value := range remote.Candidates {
		candidate, err := ice.UnmarshalCandidate(value)
		if err != nil || candidate.NetworkType() != network ||
			(candidate.Type() != ice.CandidateTypeHost && candidate.Type() != ice.CandidateTypeServerReflexive) ||
			(network == ice.NetworkTypeUDP6 && candidate.Type() != ice.CandidateTypeHost) ||
			!hostIP(network, net.ParseIP(candidate.Address())) || candidate.Port() < 1 || candidate.Port() > 65535 {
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
	if network == ice.NetworkTypeUDP6 {
		path = "IPv6 " + path
	}
	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{cert}, NextProtos: []string{protocol}, MinVersion: tls.VersionTLS13,
		// Pin the peer's exact per-session certificate from the exchanged code.
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 1 {
				actual := sha256.Sum256(raw[0])
				if subtle.ConstantTimeCompare(actual[:], remote.Pin[:]) == 1 {
					return nil
				}
			}
			return errors.New("unexpected peer certificate")
		},
	}
	settings := &quic.Config{
		EnableDatagrams: true, MaxIncomingStreams: 16, MaxIncomingUniStreams: -1,
		KeepAlivePeriod: 4 * time.Second, MaxIdleTimeout: 22 * time.Second,
		DisablePathMTUDiscovery: true, InitialPacketSize: 1200,
	}
	packets := icePackets{binding}
	if host {
		tlsConfig.ClientAuth = tls.RequireAnyClientCert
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
	tlsConfig.InsecureSkipVerify = true // VerifyPeerCertificate pins the negotiated certificate.
	handshake, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	connection, err := quic.Dial(handshake, packets, binding.RemoteAddr(), tlsConfig, settings)
	if err != nil {
		return nil, "", fmt.Errorf("authenticationFailed: %w", err)
	}
	return connection, path, nil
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

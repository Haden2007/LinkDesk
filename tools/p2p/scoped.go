package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/netip"
	"strconv"
	"time"

	"github.com/pion/ice/v4"
	"github.com/quic-go/quic-go"
	"github.com/wlynxg/anet"
)

const (
	maxScopedCandidates = 4
	scopedProbeWait     = 3 * time.Second
	scopedConnectWait   = 9 * time.Second
	scopedCommit        = 0x01
	scopedPathName      = "IPv6 link-local"
)

// Interface indices have local meaning and are never sent to the other device.
// The shared /64 limits link-local probes to plausible same-link interfaces.
type scopedCandidate struct {
	Address string
	Prefix  string
	Port    int
}

type scopedSocket struct {
	candidate scopedCandidate
	conn      *net.UDPConn
	zone      string
}

func globalIPv6Prefix(address netip.Addr) (netip.Prefix, bool) {
	if !address.Is6() || address.As16()[0]&0xe0 != 0x20 {
		return netip.Prefix{}, false
	}
	return netip.PrefixFrom(address, 64).Masked(), true
}

func openScopedSockets(route mediaRoute) []scopedSocket {
	interfaces, err := anet.Interfaces()
	if err != nil {
		return nil
	}
	var sockets []scopedSocket
	for _, iface := range interfaces {
		if iface.Index <= 0 || iface.Flags&net.FlagUp == 0 || iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 ||
			!directInterface(iface.Name) || (route.interfaceName != "" && route.interfaceName != iface.Name) {
			continue
		}
		addresses, err := anet.InterfaceAddrsByInterface(&iface)
		if err != nil {
			continue
		}
		var local netip.Addr
		var prefixes []netip.Prefix
		seen := make(map[netip.Prefix]bool)
		for _, value := range addresses {
			address, ok := value.(*net.IPNet)
			if !ok {
				continue
			}
			ip, _ := netip.AddrFromSlice(address.IP)
			if ip.IsLinkLocalUnicast() && ip.Is6() {
				local = ip
			}
			bits, _ := address.Mask.Size()
			if prefix, valid := globalIPv6Prefix(ip); valid && bits == 64 && !seen[prefix] {
				seen[prefix] = true
				prefixes = append(prefixes, prefix)
			}
		}
		if !local.IsValid() || len(prefixes) == 0 {
			continue
		}
		zone := strconv.Itoa(iface.Index)
		conn, err := route.listenUDP("udp6", &net.UDPAddr{IP: local.AsSlice(), Zone: zone})
		if err != nil {
			continue
		}
		for _, prefix := range prefixes {
			candidate := scopedCandidate{Address: local.String(), Prefix: prefix.String(), Port: conn.LocalAddr().(*net.UDPAddr).Port}
			sockets = append(sockets, scopedSocket{candidate: candidate, conn: conn, zone: zone})
			if len(sockets) == maxScopedCandidates {
				return sockets
			}
		}
	}
	return sockets
}

func closeScopedSockets(sockets []scopedSocket) {
	for _, socket := range sockets {
		_ = socket.conn.Close()
	}
}

func scopedRemote(candidate scopedCandidate, zone string) *net.UDPAddr {
	address, err := netip.ParseAddr(candidate.Address)
	if err != nil || !address.Is6() || !address.IsLinkLocalUnicast() || address.Zone() != "" || candidate.Port < 1 || candidate.Port > 65535 {
		return nil
	}
	return &net.UDPAddr{IP: address.AsSlice(), Port: candidate.Port, Zone: zone}
}

func scopedRoute(host bool, sockets []scopedSocket, candidates []scopedCandidate) (*net.UDPConn, *net.UDPAddr) {
	// Both devices choose in host-offer order, then in client-answer order.
	left, right := len(sockets), len(candidates)
	if !host {
		left, right = right, left
	}
	for first := 0; first < left; first++ {
		for second := 0; second < right; second++ {
			local, remote := first, second
			if !host {
				local, remote = second, first
			}
			socket, peer := sockets[local], candidates[remote]
			if socket.candidate.Prefix == peer.Prefix {
				if address := scopedRemote(peer, socket.zone); address != nil {
					return socket.conn, address
				}
			}
		}
	}
	return nil, nil
}

type scopedPackets struct {
	net.PacketConn
	peer      *net.UDPAddr
	marker    [16]byte
	writePeer func([]byte) (int, error)
	activity  chan<- struct{}
}

func (packets scopedPackets) ReadFrom(buffer []byte) (int, net.Addr, error) {
	for {
		n, address, err := packets.PacketConn.ReadFrom(buffer)
		if err != nil {
			return 0, nil, err
		}
		udp, ok := address.(*net.UDPAddr)
		if !ok || udp.Port != packets.peer.Port || !udp.IP.Equal(packets.peer.IP) {
			continue
		}
		if !bytes.Equal(buffer[:n], packets.marker[:]) {
			return n, packets.peer, nil
		}
		select {
		case packets.activity <- struct{}{}:
		default:
		}
	}
}

func (packets scopedPackets) WriteTo(buffer []byte, address net.Addr) (int, error) {
	if address.String() != packets.peer.String() {
		return 0, errors.New("link-local peer address changed")
	}
	if packets.writePeer != nil {
		return packets.writePeer(buffer)
	}
	return packets.PacketConn.WriteTo(buffer, packets.peer)
}

func (packets scopedPackets) punch(ctx context.Context) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		_, _ = packets.PacketConn.WriteTo(packets.marker[:], packets.peer)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func hasIPv4Candidate(value ticket) bool {
	for _, family := range [][]string{value.Candidates, value.AlternateCandidates} {
		for _, encoded := range family {
			candidate, err := ice.UnmarshalCandidate(encoded)
			if err == nil && candidate.NetworkType() == ice.NetworkTypeUDP4 {
				return true
			}
		}
	}
	return false
}

func cancelSilentScopedProbe(ctx context.Context, cancel context.CancelFunc, activity, alternateReady <-chan struct{}, delay time.Duration) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-activity:
		return
	case <-alternateReady:
		// ICE has selected a working pair. Leave one short window for the
		// preferred link-local handshake without delaying a mobile resume.
		grace := time.NewTimer(250 * time.Millisecond)
		defer grace.Stop()
		select {
		case <-ctx.Done():
			return
		case <-activity:
			return
		case <-grace.C:
		case <-timer.C:
		}
	case <-timer.C:
	}
	select {
	case <-activity:
	default:
		cancel()
	}
}

func connectSession(ctx context.Context, agent *ice.Agent, host bool, network ice.NetworkType, local, remote ticket, cert tls.Certificate, sockets []scopedSocket, settings *quic.Config) (*quic.Conn, string, error) {
	if local.Pin == remote.Pin || local.Ufrag == remote.Ufrag {
		return nil, "", errors.New("invalidCode")
	}
	conn, peer := scopedRoute(host, sockets, remote.LinkLocal)
	if conn == nil {
		return connect(ctx, agent, host, network, local, remote, cert, settings, nil)
	}
	offer, answer := local, remote
	if !host {
		offer, answer = remote, local
	}
	marker := sha256.Sum256([]byte("linkdesk-link-local-v1\x00" + offer.Password + "\x00" + answer.Password))
	packets := scopedPackets{PacketConn: conn, peer: peer, marker: [16]byte(marker[:16]), writePeer: scopedPeerWriter(conn, peer)}
	tlsConfig := directTLSConfig(cert, remote.Pin, host)
	if !host {
		scopedCtx, cancel := context.WithTimeout(ctx, scopedConnectWait)
		defer cancel()
		// Retain the full handshake window when the peer responds or when
		// an IPv4 alternate is unavailable to either endpoint.
		if network == dualUDP && hasIPv4Candidate(local) && hasIPv4Candidate(remote) {
			activity := make(chan struct{}, 1)
			packets.activity = activity
			var ready chan struct{}
			if mobileRouteFallback {
				ready = make(chan struct{}, 1)
				// A failed registration simply retains the full fallback timer.
				_ = agent.OnSelectedCandidatePairChange(func(_, _ ice.Candidate) {
					select {
					case ready <- struct{}{}:
					default:
					}
				})
			}
			go cancelSilentScopedProbe(scopedCtx, cancel, activity, ready, scopedProbeWait)
			return connectWhileCheckingScoped(ctx,
				func() (*quic.Conn, error) {
					return connectScoped(scopedCtx, false, packets, tlsConfig, settings.Clone())
				},
				func(ctx context.Context, allowHandshake <-chan struct{}) (*quic.Conn, string, error) {
					return connect(ctx, agent, false, network, local, remote, cert, settings.Clone(), allowHandshake)
				})
		}
		selected, err := connectScoped(scopedCtx, false, packets, tlsConfig, settings.Clone())
		if err == nil {
			return selected, scopedPathName, nil
		}
		return connect(ctx, agent, false, network, local, remote, cert, settings, nil)
	}
	return acceptEitherRoute(ctx, agent, network, local, remote, cert, packets, tlsConfig, settings)
}

// Start ICE checks while the preferred link-local route is probing. The host
// keeps both routes available until a QUIC handshake succeeds.
func connectWhileCheckingScoped(
	ctx context.Context,
	connectPreferred func() (*quic.Conn, error),
	checkAlternate func(context.Context, <-chan struct{}) (*quic.Conn, string, error),
) (*quic.Conn, string, error) {
	type result struct {
		conn *quic.Conn
		path string
		err  error
	}
	checks, cancel := context.WithCancel(ctx)
	defer cancel()
	startAlternate := make(chan struct{})
	alternate := make(chan result, 1)
	go func() {
		conn, path, err := checkAlternate(checks, startAlternate)
		alternate <- result{conn, path, err}
	}()
	if conn, err := connectPreferred(); err == nil {
		return conn, scopedPathName, nil
	}
	close(startAlternate)
	attempt := <-alternate
	return attempt.conn, attempt.path, attempt.err
}

func acceptEitherRoute(ctx context.Context, agent *ice.Agent, network ice.NetworkType, local, remote ticket, cert tls.Certificate, packets scopedPackets, tlsConfig *tls.Config, settings *quic.Config) (*quic.Conn, string, error) {
	type result struct {
		conn *quic.Conn
		path string
		err  error
	}
	checks, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan result, 2)
	go func() {
		conn, path, err := connect(checks, agent, true, network, local, remote, cert, settings.Clone(), nil)
		results <- result{conn, path, err}
	}()
	go func() {
		scopedCtx, stop := context.WithTimeout(checks, scopedConnectWait+3*time.Second)
		defer stop()
		conn, err := connectScoped(scopedCtx, true, packets, tlsConfig, settings.Clone())
		results <- result{conn, scopedPathName, err}
	}()
	var winner result
	var iceErr error
	for range 2 {
		attempt := <-results
		if attempt.err != nil {
			if attempt.path != scopedPathName {
				iceErr = attempt.err
			}
			continue
		}
		if winner.conn == nil {
			winner = attempt
			cancel()
		} else {
			_ = attempt.conn.CloseWithError(0, "another direct path selected")
		}
	}
	if winner.conn == nil {
		return nil, "", iceErr
	}
	return winner.conn, winner.path, nil
}

func connectScoped(ctx context.Context, host bool, packets scopedPackets, tlsConfig *tls.Config, settings *quic.Config) (*quic.Conn, error) {
	punchCtx, stop := context.WithCancel(ctx)
	defer stop()
	go packets.punch(punchCtx)
	if host {
		listener, err := quic.Listen(packets, tlsConfig, settings)
		if err != nil {
			return nil, err
		}
		conn, err := listener.Accept(ctx)
		if err == nil {
			err = commitScoped(ctx, conn, host)
			if err == nil {
				go func() { <-conn.Context().Done(); _ = listener.Close() }()
				return conn, nil
			}
			_ = conn.CloseWithError(0, "link-local selection incomplete")
		}
		_ = listener.Close()
		return nil, err
	}
	conn, err := quic.Dial(ctx, packets, packets.peer, tlsConfig, settings)
	if err != nil {
		return nil, err
	}
	if err = commitScoped(ctx, conn, host); err != nil {
		_ = conn.CloseWithError(0, "link-local selection incomplete")
		return nil, err
	}
	return conn, nil
}

// Only the controller selects this route. A late handshake by itself cannot
// stop the host from waiting for the controller's fallback ICE connection.
func commitScoped(ctx context.Context, connection *quic.Conn, host bool) error {
	deadline, _ := ctx.Deadline()
	if host {
		stream, err := connection.AcceptStream(ctx)
		if err != nil {
			return err
		}
		_ = stream.SetReadDeadline(deadline)
		defer stream.Close()
		defer stream.CancelRead(0)
		var selection [1]byte
		if _, err := io.ReadFull(stream, selection[:]); err != nil {
			return err
		}
		if selection[0] != scopedCommit {
			return errors.New("invalid link-local route selection")
		}
		return nil
	}
	stream, err := connection.OpenStreamSync(ctx)
	if err != nil {
		return err
	}
	_ = stream.SetWriteDeadline(deadline)
	defer stream.CancelRead(0)
	if _, err := stream.Write([]byte{scopedCommit}); err != nil {
		stream.CancelWrite(0)
		return err
	}
	return stream.Close()
}

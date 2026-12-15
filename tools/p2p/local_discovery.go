package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/logging"
	"github.com/pion/mdns/v2"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// The public lookup name contains neither the invitation secret nor the mailbox ID.
func invitationName(id string) string {
	hash := sha256.Sum256([]byte("linkdesk/lan-discovery/v1:" + id))
	return "linkdesk-" + hex.EncodeToString(hash[:16]) + ".local"
}

func ownsAddress(iface net.Interface, ip net.IP) bool {
	addrs, _ := iface.Addrs()
	for _, addr := range addrs {
		if local, ok := addr.(*net.IPNet); ok && local.IP.Equal(ip) {
			return true
		}
	}
	return false
}

// A responder only publishes on the interface where its invitation listener lives.
// A query is limited to the same eligible interfaces as our direct ICE candidates.
func openDiscovery(v4 bool, name string, publish net.IP) (*mdns.Conn, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	eligible := make([]net.Interface, 0, len(interfaces))
	for _, iface := range interfaces {
		if iface.Flags&(net.FlagUp|net.FlagMulticast) == net.FlagUp|net.FlagMulticast &&
			iface.Flags&net.FlagLoopback == 0 && directInterface(iface.Name) &&
			(publish == nil || ownsAddress(iface, publish)) {
			eligible = append(eligible, iface)
		}
	}
	if len(eligible) == 0 {
		return nil, errors.New("no local discovery interface")
	}
	logger := logging.NewDefaultLoggerFactory()
	logger.Writer = io.Discard // stdout is reserved for the desktop app's event protocol.
	options := []mdns.ServerOption{mdns.WithInterfaces(eligible...), mdns.WithLoggerFactory(logger),
		mdns.WithQueryInterval(250 * time.Millisecond)}
	if publish != nil {
		options = append(options, mdns.WithLocalNames(name), mdns.WithLocalAddress(publish), mdns.WithResponseTTL(5))
	}
	network, address := "udp6", mdns.DefaultAddressIPv6
	if v4 {
		network, address = "udp4", mdns.DefaultAddressIPv4
	}
	group, err := net.ResolveUDPAddr(network, address)
	if err != nil {
		return nil, err
	}
	socket, err := net.ListenUDP(network, group)
	if err != nil {
		return nil, err
	}
	var conn *mdns.Conn
	if v4 {
		conn, err = mdns.NewServer(ipv4.NewPacketConn(socket), nil, options...)
	} else {
		conn, err = mdns.NewServer(nil, ipv6.NewPacketConn(socket), options...)
	}
	if err != nil {
		socket.Close()
	}
	return conn, err
}

func dialInvitation(ctx context.Context, dialer *tls.Dialer, address, name string) (net.Conn, error) {
	first, stop := context.WithTimeout(ctx, 1300*time.Millisecond)
	conn, originalErr := dialer.DialContext(first, "tcp", address)
	stop()
	if originalErr == nil || ctx.Err() != nil {
		return conn, originalErr
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil || port != "48108" {
		return nil, originalErr
	}
	v4 := net.ParseIP(host).To4() != nil
	discovery, err := openDiscovery(v4, name, nil)
	if err == nil {
		lookup, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		_, addr, lookupErr := discovery.QueryAddr(lookup, name)
		cancel()
		discovery.Close()
		family := ice.NetworkTypeUDP6
		if v4 {
			family = ice.NetworkTypeUDP4
		}
		if lookupErr == nil && hostIP(family, net.IP(addr.AsSlice())) && addr.String() != host {
			// The same certificate pin is checked before sending anything to the new address.
			return dialer.DialContext(ctx, "tcp", net.JoinHostPort(addr.String(), port))
		}
	}
	if errors.Is(originalErr, context.DeadlineExceeded) && ctx.Err() == nil {
		return dialer.DialContext(ctx, "tcp", address)
	}
	return nil, originalErr
}

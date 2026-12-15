package main

import (
	"context"
	"encoding/base64"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pion/ice/v4"
)

// Configure two addresses owned by this test PC. Only the new address is
// offered to the host, just as it would be after moving to another network.
func TestSavedInvitationDiscoversChangedAddress(t *testing.T) {
	oldIP, newIP := net.ParseIP(os.Getenv("LINKDESK_TEST_OLD_IP")), net.ParseIP(os.Getenv("LINKDESK_TEST_NEW_IP"))
	if oldIP == nil || newIP == nil {
		t.Skip("requires two local addresses and a multicast-capable test interface")
	}
	if oldIP.Equal(newIP) || (oldIP.To4() == nil) != (newIP.To4() == nil) {
		t.Fatal("test requires distinct addresses of the same family")
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	owned := func(ip net.IP) bool {
		for _, iface := range ifaces {
			if ownsAddress(iface, ip) {
				return true
			}
		}
		return false
	}
	if !owned(oldIP) || !owned(newIP) {
		t.Fatal("both test addresses must belong to this machine")
	}
	network := ice.NetworkTypeUDP6
	if newIP.To4() != nil {
		network = ice.NetworkTypeUDP4
	}
	cert, pin, err := certificate()
	if err != nil {
		t.Fatal(err)
	}
	code, _, err := encodeSignalCode("https://"+net.JoinHostPort(oldIP.String(), "48108"), pin[:])
	if err != nil {
		t.Fatal(err)
	}
	code = reconnectCode + strings.TrimPrefix(code, signaledCode)
	invite, err := openLocalInvitation([]string{"1 1 UDP 2130706431 " + newIP.String() + " 50000 typ host"}, cert, pin, code, network)
	if err != nil {
		t.Fatal(err)
	}
	defer invite.close()
	if invite.code != code || !invite.boundIP.Equal(newIP) {
		t.Fatal("restored invitation was not rebound")
	}
	if err := invite.advertise("fresh-offer"); err != nil {
		t.Fatal(err)
	}
	read := func(code string) (string, error) {
		client, err := parseSignalCode(code)
		if err != nil {
			return "", err
		}
		defer client.http.CloseIdleConnections()
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		return client.fetch(ctx, "offer", false)
	}
	got, err := read(code)
	if err != nil || got != "fresh-offer" {
		t.Fatalf("could not fetch from new address using saved code: %v", err)
	}
	parts := strings.Split(code, ".")
	pin[0] ^= 1
	parts[len(parts)-1] = base64.RawURLEncoding.EncodeToString(pin[:])
	if _, err := read(strings.Join(parts, ".")); err == nil {
		t.Fatal("accepted a different certificate on the discovered endpoint")
	}
}

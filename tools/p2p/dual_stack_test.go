package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pion/ice/v4"
)

func TestDualStackOfferReachesIPv4OnlyClient(t *testing.T) {
	testAlternateFamily(t, ice.NetworkTypeUDP6, ice.NetworkTypeUDP4, offer6, "IPv4 ")
}

func TestDualStackOfferReachesIPv6OnlyClient(t *testing.T) {
	testAlternateFamily(t, ice.NetworkTypeUDP4, ice.NetworkTypeUDP6, offer, "IPv6 ")
}

func testAlternateFamily(t *testing.T, preferred, only ice.NetworkType, prefix, want string) {
	t.Helper()
	if os.Getenv("LINKDESK_TEST_IPV6") != "1" {
		t.Skip("requires a machine with both IPv4 and global IPv6 addresses")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	host, err := newAgent(dualUDP, "")
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	client, err := newAgent(only, "")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	hostOffer, err := gather(ctx, host, dualUDP)
	if err != nil {
		t.Fatal(err)
	}
	hostOffer.prefer(preferred)
	if len(hostOffer.AlternateCandidates) == 0 {
		t.Fatalf("dual-stack offer did not include a %v alternative", only)
	}
	clientAnswer, err := gather(ctx, client, only)
	if err != nil {
		t.Fatal(err)
	}
	hostCert, hostPin, err := certificate()
	if err != nil {
		t.Fatal(err)
	}
	clientCert, clientPin, err := certificate()
	if err != nil {
		t.Fatal(err)
	}
	hostOffer.Pin, clientAnswer.Pin = hostPin, clientPin
	wire, err := encodeCode(hostOffer, prefix)
	if err != nil {
		t.Fatal(err)
	}
	alternate, err := decodeCode(wire, prefix)
	if err != nil {
		t.Fatal(err)
	}
	alternate.Candidates = alternate.AlternateCandidates
	alternate.AlternateCandidates = nil

	result := make(chan error, 1)
	go func() {
		conn, path, err := connect(ctx, host, true, dualUDP, hostOffer, clientAnswer, hostCert, directQUICConfig(false), nil)
		if err == nil {
			defer conn.CloseWithError(0, "")
			if !strings.HasPrefix(path, want) {
				t.Errorf("host expected %v connection, got %q", only, path)
			}
		}
		result <- err
	}()
	conn, path, err := connect(ctx, client, false, only, clientAnswer, alternate, clientCert, directQUICConfig(true), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseWithError(0, "")
	if !strings.HasPrefix(path, want) {
		t.Errorf("client expected %v connection, got %q", only, path)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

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
	client, err := newAgent(ice.NetworkTypeUDP4, "")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	hostOffer, err := gather(ctx, host, dualUDP)
	if err != nil {
		t.Fatal(err)
	}
	hostOffer.prefer(ice.NetworkTypeUDP6)
	if len(hostOffer.AlternateCandidates) == 0 {
		t.Fatal("dual-stack offer did not include an IPv4 alternative")
	}
	clientAnswer, err := gather(ctx, client, ice.NetworkTypeUDP4)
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
	wire, err := encodeCode(hostOffer, offer6)
	if err != nil {
		t.Fatal(err)
	}
	primaryV4, err := decodeCode(wire, offer6)
	if err != nil {
		t.Fatal(err)
	}
	primaryV4.Candidates = primaryV4.AlternateCandidates
	primaryV4.AlternateCandidates = nil

	result := make(chan error, 1)
	go func() {
		conn, path, err := connect(ctx, host, true, dualUDP, hostOffer, clientAnswer, hostCert, directQUICConfig(false), nil)
		if err == nil {
			defer conn.CloseWithError(0, "")
			if !strings.HasPrefix(path, "IPv4 ") {
				t.Errorf("expected IPv4 connection, got %q", path)
			}
		}
		result <- err
	}()
	conn, _, err := connect(ctx, client, false, ice.NetworkTypeUDP4, clientAnswer, primaryV4, clientCert, directQUICConfig(true), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseWithError(0, "")
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

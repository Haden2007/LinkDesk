package main

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

func TestScopedCandidateRequiresUnzonedLinkLocalIPv6(t *testing.T) {
	for _, host := range []string{"fe80::40%9", "2001:db8::40", "192.0.2.40", "::1"} {
		if scopedRemote(scopedCandidate{Address: host, Port: 38109}, "7") != nil {
			t.Errorf("accepted %q", host)
		}
	}
	peer := scopedRemote(scopedCandidate{Address: "fe80::40", Port: 38109}, "7")
	if peer == nil || peer.Zone != "7" || peer.Port != 38109 {
		t.Fatalf("incorrect local scope on valid peer: %v", peer)
	}
}

func TestScopedControllerCommitsAuthenticatedMediaPath(t *testing.T) {
	open := func() *net.UDPConn {
		conn, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback})
		if err != nil {
			t.Skipf("IPv6 loopback unavailable: %v", err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	host, controller := open(), open()
	hostCert, hostPin, err := certificate()
	if err != nil {
		t.Fatal(err)
	}
	controllerCert, controllerPin, err := certificate()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	marker := [16]byte{1, 3, 5, 7}
	hostResult := make(chan error, 1)
	go func() {
		peer := controller.LocalAddr().(*net.UDPAddr)
		hostPackets := scopedPackets{PacketConn: host, peer: peer, marker: marker, writePeer: scopedPeerWriter(host, peer)}
		conn, err := connectScoped(ctx, true, hostPackets, directTLSConfig(hostCert, controllerPin, true), directQUICConfig(false))
		if err != nil {
			hostResult <- err
			return
		}
		defer conn.CloseWithError(0, "")
		data, err := conn.ReceiveDatagram(ctx)
		if err == nil && string(data) != "link-local media" {
			stale := &net.AddrError{Err: "unexpected datagram", Addr: string(data)}
			err = stale
		}
		hostResult <- err
	}()
	peer := host.LocalAddr().(*net.UDPAddr)
	controllerPackets := scopedPackets{PacketConn: controller, peer: peer, marker: marker, writePeer: scopedPeerWriter(controller, peer)}
	conn, err := connectScoped(ctx, false, controllerPackets, directTLSConfig(controllerCert, hostPin, false), directQUICConfig(true))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseWithError(0, "")
	if err := conn.SendDatagram([]byte("link-local media")); err != nil {
		t.Fatal(err)
	}
	if err := <-hostResult; err != nil {
		t.Fatal(err)
	}
}

func TestScopedProbeOnlyCancelsWhenPeerIsSilent(t *testing.T) {
	for _, test := range []struct {
		name  string
		reply bool
	}{
		{name: "silent peer"},
		{name: "received marker", reply: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			activity := make(chan struct{}, 1)
			if test.reply {
				activity <- struct{}{}
			}
			cancelSilentScopedProbe(ctx, cancel, activity, nil, 5*time.Millisecond)
			if cancelled := ctx.Err() != nil; cancelled == test.reply {
				t.Fatalf("cancelled=%t after reply=%t", cancelled, test.reply)
			}
		})
	}
}

func TestICEChecksOverlapWithoutOpeningAlternateSession(t *testing.T) {
	for _, preferredOK := range []bool{true, false} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		started := make(chan struct{})
		alternateOpened := make(chan bool, 1)
		_, selected, err := connectWhileCheckingScoped(ctx,
			func() (*quic.Conn, error) {
				select {
				case <-started:
				case <-ctx.Done():
					t.Fatal("alternate checks did not start during the preferred probe")
				}
				select {
				case <-alternateOpened:
					t.Fatal("alternate opened a session before the preferred probe completed")
				default:
				}
				if preferredOK {
					return nil, nil
				}
				return nil, context.DeadlineExceeded
			},
			func(ctx context.Context, allowHandshake <-chan struct{}) (*quic.Conn, string, error) {
				close(started)
				select {
				case <-allowHandshake:
					alternateOpened <- true
					return nil, "IPv4 host/host", nil
				case <-ctx.Done():
					alternateOpened <- false
					return nil, "", ctx.Err()
				}
			})
		want := "IPv4 host/host"
		if preferredOK {
			want = scopedPathName
		}
		if err != nil || selected != want {
			t.Errorf("preferredOK=%t: selected %q, err=%v; want %q", preferredOK, selected, err, want)
		}
		select {
		case opened := <-alternateOpened:
			if opened == preferredOK {
				t.Errorf("preferredOK=%t: alternate opened=%t", preferredOK, opened)
			}
		case <-ctx.Done():
			t.Error("alternate checks did not finish")
		}
		cancel()
	}
}

func TestSelectedPairShortensOnlySilentMobileProbe(t *testing.T) {
	for _, reply := range []bool{true, false} {
		ctx, cancel := context.WithCancel(context.Background())
		activity := make(chan struct{}, 1)
		ready := make(chan struct{})
		close(ready)
		if reply {
			time.AfterFunc(25*time.Millisecond, func() { activity <- struct{}{} })
		}
		started := time.Now()
		cancelSilentScopedProbe(ctx, cancel, activity, ready, 3*time.Second)
		stopped := ctx.Err() != nil
		cancel()
		if stopped == reply || time.Since(started) > 2*time.Second {
			t.Fatalf("reply %t cancelled %t", reply, stopped)
		}
	}
}

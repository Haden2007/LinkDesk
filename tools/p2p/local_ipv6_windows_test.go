package main

import (
	"net"
	"testing"

	"github.com/pion/ice/v4"
)

func TestPersistentInvitationPrefersStableIPv6(t *testing.T) {
	var stable, temporary net.IP
	stableAddresses := stableGlobalIPv6Addresses()
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, network := range interfaces {
		addresses, err := network.Addrs()
		if err != nil {
			continue
		}
		for _, value := range addresses {
			prefix, ok := value.(*net.IPNet)
			if !ok || !hostIP(ice.NetworkTypeUDP6, prefix.IP) {
				continue
			}
			if _, exists := stableAddresses[prefix.IP.String()]; exists && stable == nil {
				stable = prefix.IP
			} else if temporary == nil {
				temporary = prefix.IP
			}
		}
	}
	if stable == nil {
		t.Skip("no stable global IPv6 address is available")
	}
	candidates := []string{
		hostCandidate(t, stable.String(), 48001),
	}
	if temporary == nil {
		selected := preferredLocalIPv6(candidates)
		if len(selected) != 1 || selected[0] != candidates[0] {
			t.Fatal("stable IPv6 candidate was discarded")
		}
		return
	}
	candidates = append([]string{hostCandidate(t, temporary.String(), 48000)}, candidates...)
	selected := preferredLocalIPv6(candidates)
	if len(selected) != 1 {
		t.Fatalf("selected %d IPv6 candidates, want the single stable address", len(selected))
	}
	candidate, err := ice.UnmarshalCandidate(selected[0])
	if err != nil || !stable.Equal(net.ParseIP(candidate.Address())) {
		t.Fatal("persistent invitation did not prefer the stable IPv6 address")
	}
}

func hostCandidate(t *testing.T, address string, port int) string {
	t.Helper()
	candidate, err := ice.NewCandidateHost(&ice.CandidateHostConfig{
		Network: "udp", Address: address, Port: port, Component: 1, Priority: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	return candidate.Marshal()
}

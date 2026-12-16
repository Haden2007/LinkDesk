//go:build openharmony && cgo

package main

/*
#cgo LDFLAGS: -lnet_connection
#include <arpa/inet.h>
#include <netdb.h>
#include <stdlib.h>
#include <network/netmanager/net_connection.h>

static const char *signal_address(const struct addrinfo *entry, char *address, socklen_t size) {
	if (entry->ai_family == AF_INET) {
		const struct sockaddr_in *peer = (const struct sockaddr_in *)entry->ai_addr;
		return inet_ntop(AF_INET, &peer->sin_addr, address, size);
	}
	if (entry->ai_family == AF_INET6) {
		const struct sockaddr_in6 *peer = (const struct sockaddr_in6 *)entry->ai_addr;
		return inet_ntop(AF_INET6, &peer->sin6_addr, address, size);
	}
	return NULL;
}
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"time"
	"unsafe"
)

// Keep a separate HTTP pool. The primary may have reached TCP but stalled
// before getting a usable response. Re-resolve on the app's default network
// in the selected order, preserving TLS verification by hostname.
func newMobileSignalBackup(reverse bool) *http.Transport {
	t := fixedSignalFamily("tcp4")
	t.DialContext = func(ctx context.Context, _, address string) (net.Conn, error) {
		bounded, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		return dialHarmonySignal(bounded, "tcp4", address, reverse)
	}
	return t
}

func fixedSignalDial(family string) func(context.Context, string, string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	return func(ctx context.Context, _ string, address string) (net.Conn, error) {
		// Keep the normal system route when it is usable. A VPN can provide
		// DNS results that only work inside its app or route TCP into a tunnel
		// that cannot reach this coordinator.
		normal, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
		conn, err := dialer.DialContext(normal, family, address)
		cancel()
		if err == nil || ctx.Err() != nil {
			return conn, err
		}
		physical, cancel := context.WithTimeout(ctx, 4*time.Second)
		conn, err = dialHarmonySignal(physical, family, address, false)
		cancel()
		if err == nil || ctx.Err() != nil {
			return conn, err
		}
		return dialer.DialContext(ctx, family, address)
	}
}

func dialHarmonySignal(ctx context.Context, family, address string, reverse bool) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	var network C.NetConn_NetHandle
	if status := C.OH_NetConn_GetDefaultNet(&network); status != 0 || network.netId == 0 {
		return nil, fmt.Errorf("HarmonyOS default network unavailable (%d)", status)
	}
	addresses := make(chan []string, 1)
	go func() { addresses <- harmonySignalAddresses(host, family, network.netId) }()
	var candidates []string
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case candidates = <-addresses:
	}
	if len(candidates) == 0 {
		return nil, errors.New("HarmonyOS default network returned no signaling address")
	}
	if reverse {
		slices.Reverse(candidates)
	}
	dialer := net.Dialer{
		KeepAlive: 30 * time.Second,
		Timeout:   1500 * time.Millisecond,
		Control:   harmonySocketControl(int32(network.netId)),
	}
	for _, candidate := range candidates {
		conn, dialErr := dialer.DialContext(ctx, family, net.JoinHostPort(candidate, port))
		if dialErr == nil {
			return &boundSignalConn{Conn: conn, networkID: int32(network.netId)}, nil
		}
		err = dialErr
		if ctx.Err() != nil {
			break
		}
	}
	return nil, err
}

func harmonySignalAddresses(host, family string, netID C.int32_t) []string {
	name := C.CString(host)
	defer C.free(unsafe.Pointer(name))
	hints := C.struct_addrinfo{ai_family: C.AF_INET, ai_socktype: C.SOCK_STREAM}
	if family == "tcp6" {
		hints.ai_family = C.AF_INET6
	}
	var result *C.struct_addrinfo
	if C.OH_NetConn_GetAddrInfo(name, nil, &hints, &result, netID) != 0 || result == nil {
		return nil
	}
	defer C.OH_NetConn_FreeDnsResult(result)
	var addresses []string
	for entry := result; entry != nil; entry = entry.ai_next {
		var address [C.INET6_ADDRSTRLEN]C.char
		if C.signal_address(entry, &address[0], C.socklen_t(len(address))) != nil {
			addresses = append(addresses, C.GoString(&address[0]))
		}
	}
	return addresses
}

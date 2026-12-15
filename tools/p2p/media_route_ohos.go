//go:build openharmony && cgo

package main

/*
#include <network/netmanager/net_connection.h>
*/
import "C"

import (
	"fmt"
	"net"
	"syscall"

	"github.com/pion/ice/v4"
	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"
)

func harmonySocketControl(networkID int32) func(string, string, syscall.RawConn) error {
	return func(_, _ string, raw syscall.RawConn) error {
		handle := C.NetConn_NetHandle{netId: C.int32_t(networkID)}
		var status C.int32_t
		if err := raw.Control(func(fd uintptr) {
			status = C.OH_NetConn_BindSocket(C.int32_t(fd), &handle)
		}); err != nil {
			return err
		}
		if status != 0 {
			return fmt.Errorf("HarmonyOS socket binding failed (%d)", status)
		}
		return nil
	}
}

type harmonyICENet struct {
	*stdnet.Net
	route     mediaRoute
	networkID int32
}

func (network *harmonyICENet) ListenUDP(family string, address *net.UDPAddr) (transport.UDPConn, error) {
	return network.route.listenUDP(family, address)
}

func (network *harmonyICENet) ResolveUDPAddr(family, address string) (*net.UDPAddr, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || net.ParseIP(host) != nil {
		return network.Net.ResolveUDPAddr(family, address)
	}
	resolverFamily := "tcp4"
	if family == "udp6" {
		resolverFamily = "tcp6"
	}
	addresses := harmonySignalAddresses(host, resolverFamily, C.int32_t(network.networkID))
	if len(addresses) == 0 {
		return nil, &net.DNSError{Err: "no address on the selected network", Name: host}
	}
	return network.Net.ResolveUDPAddr(family, net.JoinHostPort(addresses[0], port))
}

func platformMediaRoute(networkID int32) mediaRoute {
	network, err := stdnet.NewNet()
	if err != nil {
		return mediaRoute{}
	}
	handle := C.NetConn_NetHandle{netId: C.int32_t(networkID)}
	var props C.NetConn_ConnectionProperties
	route := mediaRoute{listener: net.ListenConfig{Control: harmonySocketControl(networkID)}}
	if C.OH_NetConn_GetConnectionProperties(&handle, &props) == 0 {
		route.interfaceName = C.GoString(&props.ifaceName[0])
	}
	bound := &harmonyICENet{Net: network, route: route, networkID: networkID}
	route.ice = []ice.AgentOption{ice.WithNet(bound)}
	if route.interfaceName != "" {
		name := route.interfaceName
		route.ice = append(route.ice, ice.WithInterfaceFilter(func(candidate string) bool {
			return candidate == name && directInterface(candidate)
		}))
	}
	return route
}

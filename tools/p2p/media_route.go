package main

import (
	"context"
	"net"

	"github.com/pion/ice/v4"
)

type boundSignalConn struct {
	net.Conn
	networkID int32
}

type mediaRoute struct {
	interfaceName string
	ice           []ice.AgentOption
	listener      net.ListenConfig
}

func (route mediaRoute) listenUDP(network string, address *net.UDPAddr) (*net.UDPConn, error) {
	if route.listener.Control == nil {
		return net.ListenUDP(network, address)
	}
	var local string
	if address != nil {
		local = address.String()
	}
	packet, err := route.listener.ListenPacket(context.Background(), network, local)
	if err != nil {
		return nil, err
	}
	return packet.(*net.UDPConn), nil
}

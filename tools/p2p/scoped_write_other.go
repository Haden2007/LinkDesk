//go:build !windows

package main

import "net"

func scopedPeerWriter(_ *net.UDPConn, _ *net.UDPAddr) func([]byte) (int, error) {
	return nil
}

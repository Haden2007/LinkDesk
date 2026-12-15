package main

import (
	"encoding/binary"
	"net"
	"runtime"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
)

var winsockSendTo = windows.NewLazySystemDLL("ws2_32.dll").NewProc("sendto")

// On Windows, the overlapped UDP send can wait several milliseconds for each
// completion on Wi-Fi. This scoped, fixed-peer socket can submit a datagram
// synchronously to Winsock's send buffer, with a short socket send timeout.
func scopedPeerWriter(conn *net.UDPConn, peer *net.UDPAddr) func([]byte) (int, error) {
	const (
		soSendTimeout = 0x1005 // Winsock SO_SNDTIMEO, in milliseconds.
		sendTimeoutMs = 25
	)
	ip := peer.IP.To16()
	if ip == nil || peer.IP.To4() != nil || winsockSendTo.Find() != nil {
		return nil
	}
	var zone uint64
	if peer.Zone != "" {
		var err error
		zone, err = strconv.ParseUint(peer.Zone, 10, 32)
		if err != nil {
			return nil
		}
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return nil
	}
	var optionErr error
	if err = raw.Control(func(handle uintptr) {
		optionErr = windows.SetsockoptInt(windows.Handle(handle), windows.SOL_SOCKET, soSendTimeout, sendTimeoutMs)
	}); err != nil || optionErr != nil {
		return nil
	}
	address := windows.RawSockaddrInet6{Family: windows.AF_INET6, Addr: [16]byte(ip), Scope_id: uint32(zone)}
	binary.BigEndian.PutUint16((*[2]byte)(unsafe.Pointer(&address.Port))[:], uint16(peer.Port))
	return func(packet []byte) (int, error) {
		var written int
		var sendErr error
		err := raw.Write(func(handle uintptr) bool {
			count, _, status := winsockSendTo.Call(handle, uintptr(unsafe.Pointer(unsafe.SliceData(packet))), uintptr(len(packet)),
				0, uintptr(unsafe.Pointer(&address)), unsafe.Sizeof(address))
			runtime.KeepAlive(packet)
			if int32(count) == -1 {
				sendErr = status
			} else {
				written = int(count)
			}
			return true
		})
		if err != nil {
			return 0, err
		}
		if sendErr == windows.WSAEWOULDBLOCK || sendErr == windows.WSAETIMEDOUT {
			return conn.WriteToUDP(packet, peer)
		}
		return written, sendErr
	}
}

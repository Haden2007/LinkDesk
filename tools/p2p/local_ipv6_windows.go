package main

import (
	"syscall"
	"unsafe"

	"github.com/pion/ice/v4"
	"golang.org/x/sys/windows"
)

func stableGlobalIPv6Addresses() map[string]struct{} {
	stable := make(map[string]struct{})
	var size uint32
	err := windows.GetAdaptersAddresses(syscall.AF_INET6, 0, 0, nil, &size)
	if err != nil && err != windows.ERROR_BUFFER_OVERFLOW {
		return stable
	}
	if size == 0 {
		return stable
	}
	buffer := make([]byte, size)
	adapters := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buffer[0]))
	if err := windows.GetAdaptersAddresses(syscall.AF_INET6, 0, 0, adapters, &size); err != nil {
		return stable
	}
	for adapter := adapters; adapter != nil; adapter = adapter.Next {
		for address := adapter.FirstUnicastAddress; address != nil; address = address.Next {
			if address.SuffixOrigin == windows.IpSuffixOriginRandom ||
				address.DadState != windows.IpDadStatePreferred ||
				!hostIP(ice.NetworkTypeUDP6, address.Address.IP()) {
				continue
			}
			stableIP := address.Address.IP()
			if hostIP(ice.NetworkTypeUDP6, stableIP) {
				stable[stableIP.String()] = struct{}{}
			}
		}
	}
	return stable
}

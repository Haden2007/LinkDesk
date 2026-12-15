//go:build !windows

package main

func stableGlobalIPv6Addresses() map[string]struct{} {
	return map[string]struct{}{}
}

//go:build !openharmony && (android || linkdesk_signal_family_test)

package main

import (
	"context"
	"net"
	"time"
)

func fixedSignalDial(family string) func(context.Context, string, string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	return func(ctx context.Context, _ string, address string) (net.Conn, error) {
		return dialer.DialContext(ctx, family, address)
	}
}

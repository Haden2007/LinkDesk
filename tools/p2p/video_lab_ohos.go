//go:build linkdesk_video_lab && openharmony && cgo

package main

import "C"
import (
	"context"
	"github.com/quic-go/quic-go"
	"net"
	"sync"
	"time"
)

var labState struct {
	sync.Mutex
	cancel  context.CancelFunc
	message string
}

//export LDVideoLab
func LDVideoLab(command, network C.int) *C.char {
	labState.Lock()
	defer labState.Unlock()
	if command == 1 && network > 0 && labState.cancel == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
		labState.cancel = cancel
		labState.message = "usb"
		go func() {
			set := func(status string) { labState.Lock(); labState.message = status; labState.Unlock() }
			d := net.Dialer{Timeout: 4 * time.Second}
			usb, err := d.DialContext(ctx, "tcp4", labSocket)
			result := "USB unavailable"
			if err == nil {
				set("negotiating")
				err = labConnect(ctx, usb, false, platformMediaRoute(int32(network)), func(conn *quic.Conn, path string) error {
					done := context.AfterFunc(ctx, func() { conn.CloseWithError(0, "") })
					defer done()
					return labRead(ctx, conn, set)
				})
				if err == nil {
					result = "complete"
				} else {
					result = err.Error()
				}
			}
			labState.Lock()
			if ctx.Err() != nil {
				result = "stopped"
			}
			cancel()
			labState.cancel = nil
			labState.message = result
			labState.Unlock()
		}()
	} else if command == 2 && labState.cancel != nil {
		labState.cancel()
	}
	return C.CString(labState.message)
}

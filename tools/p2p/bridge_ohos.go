//go:build openharmony && cgo

package main

import "C"

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"sync"

	"github.com/quic-go/quic-go"
)

type mobileState struct {
	event
	Answer string
}

var mobile struct {
	sync.Mutex
	cancel context.CancelFunc
	state  mobileState
	conn   *quic.Conn
}

//export LDDirectStart
func LDDirectStart(code *C.char) C.int {
	invitation := strings.TrimSpace(C.GoString(code))
	prefix := offer
	if strings.HasPrefix(invitation, offer6) {
		prefix = offer6
	}
	if _, err := decodeCode(invitation, prefix); err != nil {
		return 1
	}
	mobile.Lock()
	defer mobile.Unlock()
	if mobile.cancel != nil {
		return 2
	}
	ctx, cancel := context.WithCancel(context.Background())
	mobile.cancel = cancel
	mobile.state = mobileState{event: event{State: "starting"}}
	input := make(chan string, 1)
	input <- invitation
	go func() {
		emit := func(state, value string) {
			mobile.Lock()
			defer mobile.Unlock()
			if state == "answer" {
				mobile.state.Answer = value
				mobile.state.event = event{State: "waiting"}
			} else {
				mobile.state.event = event{State: state, Value: value}
			}
		}
		// The existing mobile streaming engine uses its standard local ports.
		endpoint := clientEndpoint{
			address: net.IPv4(127, 0, 0, 2),
			onConnect: func(conn *quic.Conn) {
				mobile.Lock()
				defer mobile.Unlock()
				mobile.conn = conn
			},
		}
		err := runSession(ctx, false, false, input, emit, endpoint)
		mobile.Lock()
		defer mobile.Unlock()
		mobile.conn = nil
		mobile.state = mobileState{event: event{State: "closed"}}
		if ctx.Err() == nil && err != nil {
			mobile.state.event = event{State: "error", Value: err.Error()}
		}
		cancel()
		mobile.cancel = nil
	}()
	return 0
}

//export LDDirectPoll
func LDDirectPoll() *C.char {
	mobile.Lock()
	defer mobile.Unlock()
	data, _ := json.Marshal(mobile.state)
	return C.CString(string(data))
}

//export LDDirectStop
func LDDirectStop() {
	mobile.Lock()
	defer mobile.Unlock()
	if mobile.cancel != nil {
		mobile.cancel()
	}
}

//export LDDirectRttMs
func LDDirectRttMs() C.int {
	mobile.Lock()
	conn := mobile.conn
	mobile.Unlock()
	if conn == nil {
		return -1
	}
	return C.int(conn.ConnectionStats().SmoothedRTT.Milliseconds())
}

package main

import (
	"context"
	"sync"

	"github.com/quic-go/quic-go"
)

// Session handles prevent callbacks from a released capturer sending into a
// different connection. All public audio operations are non-blocking.
type voiceClient struct {
	mu   sync.Mutex
	next int
	call *voiceCall
}

func (c *voiceClient) start(conn *quic.Conn, mode int) int {
	if conn == nil || conn.Context().Err() != nil || (mode != voiceTalk && mode != voiceMic) {
		return 0
	}
	call := c.reserve(conn.Context(), mode)
	if call == nil {
		return 0
	}
	go func() { call.finish(call.dial(conn)) }()
	return call.id
}

func (c *voiceClient) reserve(parent context.Context, mode int) *voiceCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.call != nil && c.call.ctx.Err() == nil {
		return nil
	}
	c.next = c.next%2147483647 + 1
	c.call = newVoiceCall(parent, c.next, mode, false)
	return c.call
}

func (c *voiceClient) busy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.call != nil && c.call.ctx.Err() == nil
}

func (c *voiceClient) get(id int) *voiceCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.call != nil && c.call.id == id {
		return c.call
	}
	return nil
}

func (c *voiceClient) stop(id int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.call != nil && (id == 0 || c.call.id == id) {
		c.call.cancel()
		c.call = nil
	}
}

func (c *voiceClient) state(id int) int {
	if call := c.get(id); call != nil {
		state := int(call.state.Load())
		if (state == voicePending || state == voiceReady) && call.ctx.Err() != nil {
			return voiceStopped
		}
		return state
	}
	return voiceStopped
}

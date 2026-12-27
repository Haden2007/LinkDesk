//go:build android || openharmony || linkdesk_signal_family_test

package main

import (
	"context"
	"errors"
	"time"

	"github.com/quic-go/quic-go"
)

// Additional local-only mobile states. Never send them in a voice reply.
const (
	talkUnsupported = 7
	talkFallback    = 8
)

// Reserve the audio handle before starting network work. A permission change,
// hangup or activity pause can cancel even a pending offer read or ICE check.
func (c *voiceClient) startTalk(invitation, program string) int {
	signal, err := parseSignalCode(invitation)
	if err != nil || !signal.fixed {
		return 0
	}
	call := c.reserve(context.Background(), voiceTalk)
	if call == nil {
		return 0
	}
	go func() { call.finish(call.connectTalk(signal, program)) }()
	return call.id
}

func (call *voiceCall) connectTalk(signal *signalClient, program string) int {
	// A directory probe may still point at the desktop session just closed.
	// Fetch the current authenticated round and publish a single answer.
	mobileOffers.take("", time.Now())
	result := voiceFailed
	err := runFixedSetup(call.ctx, 18*time.Second, func(setup context.Context, ready func()) error {
		wire, err := waitForMobileFixedOffer(setup, signal)
		if errors.Is(err, errFixedOfferMissing) {
			// Give the Windows host one more rotation window after hangup.
			wire, err = waitForMobileFixedOffer(setup, signal)
		}
		if err != nil {
			return err
		}
		prepareMobileAnswer(signal, func() {})
		input := make(chan string, 1)
		input <- wire
		emit := func(state, value string) {
			if state == "fallback" {
				call.state.CompareAndSwap(voicePending, talkFallback)
			}
		}
		endpoint := clientEndpoint{
			talkOnly: true, irohPath: program,
			onChecking: ready,
			dialTalk: func(conn *quic.Conn) {
				rememberMobileRound(signal)
				result = call.dial(conn)
			},
		}
		return exchangeSession(setup, false, false, input, emit, endpoint, "", signal)
	})
	if errors.Is(err, errTalkUnavailable) {
		return talkUnsupported
	}
	return result
}

package main

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/quic-go/quic-go"
)

// A negotiated voice-only session never enters serveHost/serveClient. In
// particular there are no local streaming sockets and no generic dispatcher.
// One bidirectional stream, one grant, one call. Old peers fail closed.
func serveTalkOnly(parent context.Context, conn *quic.Conn, path string, voice *desktopVoice, emit reporter) error {
	if voice == nil {
		return errors.New("talkUnavailable")
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	session := voice.attach(ctx, conn)
	defer voice.detach(session)
	emit("connected", "talk-only "+path)
	if voice.host {
		offer, stop := context.WithTimeout(ctx, 15*time.Second)
		stream, err := conn.AcceptStream(offer)
		stop()
		if err != nil {
			return err
		}
		acceptTalkOnly(ctx, stream, session)
		// Give the client time to read a denial or the final call state before
		// rotating the invitation. A stalled peer cannot hold it indefinitely.
		select {
		case <-ctx.Done():
		case <-conn.Context().Done():
		case <-time.After(3 * time.Second):
		}
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-conn.Context().Done():
		return context.Cause(conn.Context())
	}
}

func acceptTalkOnly(ctx context.Context, stream *quic.Stream, session *voiceSession) {
	defer stream.CancelRead(0)
	defer stream.Close()
	_ = stream.SetDeadline(time.Now().Add(voiceHandshake))
	var tag [1]byte
	if _, err := io.ReadFull(stream, tag[:]); err != nil || tag[0] != voiceRequest {
		return
	}
	acceptVoiceMode(ctx, stream, session, true)
}

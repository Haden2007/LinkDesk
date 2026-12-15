//go:build android || openharmony

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
)

// The Harmony toolchain identifies runtime.GOOS as linux. Use this file's
// mobile build constraints to enable the shorter fallback on both clients.
const mobileRouteFallback = true

type mobileState struct {
	event
	Answer string
}

var mobileFile struct {
	sync.Mutex
	active *fileTransfer
	state  event
}

func startMobileFile(upload bool, path, resumePath string, folder bool) int {
	if !filepath.IsAbs(path) || (resumePath != "" && !filepath.IsAbs(resumePath)) ||
		(folder && resumePath == "") {
		return 1
	}
	mobile.Lock()
	conn := mobile.conn
	mobile.Unlock()
	if conn == nil || conn.Context().Err() != nil {
		return 1
	}
	mobileFile.Lock()
	defer mobileFile.Unlock()
	if mobileFile.active != nil {
		return 2
	}
	ctx, cancel := context.WithCancel(conn.Context())
	transfer := &fileTransfer{ctx: ctx, cancel: cancel, emit: func(state, value string) {
		mobileFile.Lock()
		mobileFile.state = event{state, value}
		mobileFile.Unlock()
	}}
	mobileFile.active = transfer
	mobileFile.state = event{State: "starting"}
	go func() {
		var err error
		if upload && folder {
			err = uploadFolder(ctx, conn, path, resumePath, transfer)
		} else if upload {
			err = uploadFile(ctx, conn, path, resumePath, transfer)
		} else if folder {
			err = resumeSharedPart(ctx, conn, path, resumePath, transfer, folderResume)
		} else if resumePath != "" {
			err = resumeDownloadPart(ctx, conn, path, resumePath, transfer)
		} else {
			err = downloadFile(ctx, conn, path, transfer)
		}
		mobileFile.Lock()
		defer mobileFile.Unlock()
		mobileFile.active = nil
		if err == nil {
			mobileFile.state = event{State: "complete"}
		} else if transfer.discardPartial() {
			mobileFile.state = event{State: "cancelled"}
		} else {
			mobileFile.state = event{State: "failed"}
		}
		cancel()
	}()
	return 0
}

func pollMobileFile() string {
	mobileFile.Lock()
	defer mobileFile.Unlock()
	data, _ := json.Marshal(mobileFile.state)
	return string(data)
}

func cancelMobileFile(discardPartial bool) {
	mobileFile.Lock()
	active := mobileFile.active
	mobileFile.Unlock()
	if active != nil {
		if discardPartial {
			active.requestCancel()
		} else {
			active.cancel()
		}
	}
}

var mobile struct {
	sync.Mutex
	cancel context.CancelFunc
	state  mobileState
	conn   *quic.Conn
}

func startMobileDirect(code string) int {
	invitation := strings.TrimSpace(code)
	prefix := offer
	if strings.HasPrefix(invitation, offer6) {
		prefix = offer6
	}
	if isSignalCode(invitation) {
		if _, err := parseSignalCode(invitation); err != nil {
			return 1
		}
	} else {
		if _, err := decodeCode(invitation, prefix); err != nil {
			return 1
		}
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
	cachedOffer, signal := mobileOffers.take(invitation, time.Now())
	if mobileRoundUsed(signal) {
		signal = nil
	}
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
		connected := false
		endpoint := clientEndpoint{
			address:    net.IPv4(127, 0, 0, 2),
			onChecking: func() { emit("checking", "") },
			onConnect: func(conn *quic.Conn) {
				connected = true
				rememberMobileRound(signal)
				mobile.Lock()
				defer mobile.Unlock()
				mobile.conn = conn
			},
		}
		var err error
		if signal != nil {
			input <- cachedOffer
			err = exchangeSession(ctx, false, false, input, emit, endpoint, "", signal)
		}
		// The owner may replace the round after the list turns green. Read
		// a fresh offer once if the cached attempt never reached the peer.
		if signal == nil || (err != nil && !connected && ctx.Err() == nil) {
			if strings.HasPrefix(invitation, fixedCode) {
				// Re-read even when a previously cached round has expired.
				signal, err = parseSignalCode(invitation)
				if err == nil {
					var fresh string
					fresh, err = waitForMobileFixedOffer(ctx, signal)
					if err == nil {
						input <- fresh
						err = exchangeSession(ctx, false, false, input, emit, endpoint, "", signal)
					}
				}
			} else {
				input <- invitation
				err = runSession(ctx, false, false, input, emit, endpoint)
			}
		}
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

func pollMobileDirect() string {
	mobile.Lock()
	defer mobile.Unlock()
	data, _ := json.Marshal(mobile.state)
	return string(data)
}

func stopMobileDirect() {
	mobile.Lock()
	defer mobile.Unlock()
	if mobile.cancel != nil {
		mobile.cancel()
	}
}

func mobileDirectRttMs() int {
	mobile.Lock()
	conn := mobile.conn
	mobile.Unlock()
	if conn == nil {
		return -1
	}
	return int(conn.ConnectionStats().SmoothedRTT.Milliseconds())
}

func mobileClipboardText() string {
	mobile.Lock()
	conn := mobile.conn
	mobile.Unlock()
	result := event{State: "clipboardFailed"}
	if conn != nil {
		text, err := readClipboard(conn)
		mobile.Lock()
		current := mobile.conn == conn && conn.Context().Err() == nil
		mobile.Unlock()
		if current {
			switch {
			case err == nil:
				result = event{State: "clipboardText", Value: base64.StdEncoding.EncodeToString(text)}
			case errors.Is(err, errClipboardUnavailable):
				result.State = "clipboardUnavailable"
			}
		}
	}
	encoded, _ := json.Marshal(result)
	return string(encoded)
}

func mobileSubmitClipboard(text []byte) int {
	mobile.Lock()
	conn := mobile.conn
	mobile.Unlock()
	if conn == nil {
		return 2
	}
	err := submitClipboard(conn, text)
	mobile.Lock()
	current := mobile.conn == conn && conn.Context().Err() == nil
	mobile.Unlock()
	if current {
		switch {
		case err == nil:
			return 0
		case errors.Is(err, errClipboardUnavailable):
			return 1
		}
	}
	return 2
}

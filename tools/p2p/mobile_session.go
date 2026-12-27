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
	Answer       string
	VideoPackets uint64 `json:",omitempty"`
	VideoMissing uint64 `json:",omitempty"`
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
	video  *videoDelivery
	conn   *quic.Conn
}

func startMobileDirect(code string) int {
	return startMobileDirectWithRelay(code, "")
}

func startMobileDirectWithRelay(code, irohPath string) int {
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
	if mobile.cancel != nil || mobileVoice.busy() {
		return 2
	}
	ctx, cancel := context.WithCancel(context.Background())
	mobile.cancel = cancel
	mobile.state = mobileState{event: event{State: "starting"}}
	video := new(videoDelivery)
	mobile.video = video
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
		endpoint := clientEndpoint{
			irohPath:   irohPath,
			video:      video,
			address:    net.IPv4(127, 0, 0, 2),
			onChecking: func() { emit("checking", "") },
			onConnect: func(conn *quic.Conn) {
				rememberMobileRound(signal)
				mobile.Lock()
				defer mobile.Unlock()
				mobile.conn = conn
			},
		}
		var err error
		if strings.HasPrefix(invitation, fixedCode) {
			err = runFixedSetup(ctx, 14*time.Second, func(setup context.Context, ready func()) error {
				accepted := false
				endpoint.onChecking = func() {
					ready()
					accepted = true
					emit("checking", "")
				}
				exchange := func(wire string) error {
					emit("starting", "gather")
					prepareMobileAnswer(signal, func() { emit("starting", "publish") })
					input := make(chan string, 1)
					input <- wire
					return exchangeSession(setup, false, false, input, emit, endpoint, "", signal)
				}
				if signal != nil {
					attempt := exchange(cachedOffer)
					if attempt == nil || accepted || setup.Err() != nil {
						return attempt
					}
				}
				// A rotating host may replace the cached round. Only retry
				// with an authenticated read, never replay the old answer.
				emit("starting", "fetch")
				freshSignal, parseErr := parseSignalCode(invitation)
				if parseErr != nil {
					return parseErr
				}
				signal = freshSignal
				fresh, readErr := waitForMobileFixedOffer(setup, signal)
				if readErr != nil {
					return readErr
				}
				return exchange(fresh)
			})
		} else {
			input := make(chan string, 1)
			input <- invitation
			err = runSession(ctx, false, false, input, emit, endpoint)
		}
		mobile.Lock()
		defer mobile.Unlock()
		mobileVoice.stop(0)
		mobile.conn = nil
		mobile.video = nil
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
	state := mobile.state
	if mobile.video != nil && mobile.conn != nil {
		state.VideoPackets, state.VideoMissing = mobile.video.snapshot()
	}
	data, _ := json.Marshal(state)
	return string(data)
}

func stopMobileDirect() {
	mobile.Lock()
	defer mobile.Unlock()
	if mobile.cancel != nil {
		mobileVoice.stop(0)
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

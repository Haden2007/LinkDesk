package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

func newFixedProfile(endpoint string, ipv4 bool) (localProfile, error) {
	base, _, err := makeSignalCode(endpoint)
	if err != nil {
		return localProfile{}, err
	}
	owner := make([]byte, sha256.Size)
	if _, err = rand.Read(owner); err != nil {
		return localProfile{}, err
	}
	id := sha256.Sum256(owner)
	code := fixedCode + strings.TrimPrefix(base, signaledCode) + "." + base64.RawURLEncoding.EncodeToString(id[:])
	if _, err = parseSignalCode(code); err != nil {
		return localProfile{}, err
	}
	return localProfile{Code: code, Owner: owner, IPv4: ipv4}, nil
}

func runFixedHost(ctx context.Context, emit reporter, files filePermissions, profile localProfile) error {
	signal, err := parseSignalCode(profile.Code)
	id := sha256.Sum256(profile.Owner)
	if err != nil || !signal.fixed || len(profile.Owner) != sha256.Size || signal.id != hex.EncodeToString(id[:]) {
		return errors.New("signalingProfile")
	}
	signal.owner = base64.RawURLEncoding.EncodeToString(profile.Owner)
	for ctx.Err() == nil {
		var generation [16]byte
		if _, err := rand.Read(generation[:]); err != nil {
			return err
		}
		signal.round = hex.EncodeToString(generation[:])
		// AcceptStream also returns an error on a normal peer disconnect.
		// A completed session should rotate its offer immediately. Reserve
		// coordinator backoff for setup failures, including failed rotations.
		var connected atomic.Bool
		notify := func(state, value string) {
			if state == "connected" {
				connected.Store(true)
			}
			emit(state, value)
		}
		err := exchangeSession(ctx, true, !profile.IPv4, nil, notify, clientEndpoint{files: files}, profile.Code, signal)
		cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
		_, _, _ = signal.call(cleanup, http.MethodDelete, "offer", nil)
		stop()
		if ctx.Err() != nil {
			break
		}
		if err != nil && !connected.Load() {
			reason, delay := fixedRetry(err)
			emit("waitingNetwork", reason)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
	}
	return ctx.Err()
}

func fixedRetry(err error) (string, time.Duration) {
	var status signalRejection
	if errors.As(err, &status) {
		switch int(status) {
		case http.StatusTooManyRequests, http.StatusServiceUnavailable:
			return "busy", 30 * time.Second
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
			return "denied", 30 * time.Second
		}
	}
	return "coordinator", 2 * time.Second
}

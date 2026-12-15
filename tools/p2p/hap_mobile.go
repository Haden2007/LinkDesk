package main

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
)

type hapReviewState struct {
	State    string
	Answer   string
	Manifest *hapManifest
}

type hapReviewer struct {
	sync.Mutex
	cancel  context.CancelFunc
	ok      chan struct{}
	display hapReviewState
}

var localReview hapReviewer

func mobileHapReview(op int, value string) string {
	r := &localReview
	r.Lock()
	defer r.Unlock()
	switch op {
	case 1:
		if r.cancel == nil {
			if len(value) > maxCode || !strings.HasPrefix(value, offer) {
				r.display = hapReviewState{State: "invalid"}
				break
			}
			if _, err := decodeCode(value, offer); err != nil {
				r.display = hapReviewState{State: "invalid"}
				break
			}
			ctx, cancel := context.WithTimeout(context.Background(), hapLifetime)
			r.cancel = cancel
			r.display = hapReviewState{State: "connecting"}
			go r.review(ctx, value)
		}
	case 2:
		if r.ok != nil && r.display.Manifest != nil && value == r.display.Manifest.Challenge {
			r.display.State = "installing"
			close(r.ok)
			r.ok = nil
		}
	case 3:
		if r.cancel != nil {
			r.cancel()
		}
		r.ok = nil
		r.display = hapReviewState{State: "cancelled"}
	}
	data, _ := json.Marshal(r.display)
	return string(data)
}

func (r *hapReviewer) review(ctx context.Context, code string) {
	input := make(chan string, 1)
	input <- code
	emit := func(state, value string) {
		if state == "answer" {
			r.Lock()
			if ctx.Err() == nil {
				r.display = hapReviewState{State: "answer", Answer: value}
			}
			r.Unlock()
		}
	}
	err := runSession(ctx, false, false, input, emit, clientEndpoint{review: func(op context.Context, m hapManifest) bool {
		r.Lock()
		if op.Err() != nil || ctx.Err() != nil {
			r.Unlock()
			return false
		}
		ok := make(chan struct{})
		r.ok = ok
		r.display = hapReviewState{State: "review", Manifest: &m}
		r.Unlock()
		select {
		case <-ok:
			return true
		case <-op.Done():
			return false
		}
	}})
	r.Lock()
	defer r.Unlock()
	if r.display.State != "cancelled" {
		r.display = hapReviewState{State: "failed"}
		if err == nil {
			r.display.State = "complete"
		}
	}
	r.cancel()
	r.cancel = nil
	r.ok = nil
}

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

// Opt-in because this exercises real interface selection and ICE gathering.
func TestHapReviewDirect(t *testing.T) {
	if os.Getenv("LINKDESK_TEST_REVIEW_ICE") != "1" {
		t.Skip("requires a network interface")
	}
	reader, writer := io.Pipe()
	defer writer.Close()
	defer reader.Close()
	events := make(chan event, 16)
	done := make(chan error, 1)
	go func() { done <- runHapReview(reader, func(k, v string) { events <- event{k, v} }) }()
	defer mobileHapReview(3, "")
	hash := strings.Repeat("f", 64)
	if err := json.NewEncoder(writer).Encode(hapManifest{Bundle: "com.linkdesk.icediag", Version: 1000002, Digest: hash}); err != nil {
		t.Fatal(err)
	}
	timer := time.NewTimer(40 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	sent, approved, confirmed := false, false, false
	for {
		select {
		case <-timer.C:
			t.Fatal("review timed out")
		case err := <-done:
			for i := 0; i < 20 && !confirmed; i++ {
				var final hapReviewState
				_ = json.Unmarshal([]byte(mobileHapReview(0, "")), &final)
				confirmed = final.State == "complete"
				if !confirmed {
					time.Sleep(10 * time.Millisecond)
				}
			}
			if err != nil || !confirmed {
				t.Fatalf("request not confirmed, sent=%v approved=%v complete=%v transportError=%v", sent, approved, confirmed, err != nil)
			}
			return
		case e := <-events:
			switch e.State {
			case "offer":
				mobileHapReview(1, e.Value)
			case "hapApproved":
				if !approved || e.Value != hash {
					t.Fatal("approval not bound to expected request")
				}
				_, _ = io.WriteString(writer, "confirmed\n")
			case "hapRevoked":
				t.Fatal("approval revoked")
			}
		case <-ticker.C:
			var state hapReviewState
			if json.Unmarshal([]byte(mobileHapReview(0, "")), &state) != nil {
				t.Fatal("invalid review state")
			}
			switch state.State {
			case "answer":
				if !sent {
					_, _ = io.WriteString(writer, state.Answer+"\n")
					sent = true
				}
			case "review":
				if state.Manifest == nil || !strings.EqualFold(state.Manifest.Digest, hash) {
					t.Fatal("package mismatch")
				}
				if strings.Contains(mobileHapReview(2, "wrong"), "installing") {
					t.Fatal("accepted stale user action")
				}
				mobileHapReview(2, state.Manifest.Challenge)
				approved = true
			case "complete":
				confirmed = true
			case "failed", "invalid":
				t.Fatal("review failed")
			}
		}
	}
}

func TestHapConsent(t *testing.T) {
	for _, mode := range []string{"ok", "cancel", "drop", "wrong", "expired", "reject", "noOffer", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			var calls atomic.Int32
			digest := sha256.Sum256([]byte("fixture"))
			started := make(chan struct{})
			cleaned := make(chan struct{})
			h, err := newHapOffer("com.linkdesk.icediag", 1000002, digest, func(c context.Context) bool {
				calls.Add(1)
				close(started)
				defer close(cleaned)
				if mode == "drop" || mode == "timeout" {
					<-c.Done()
					return false
				}
				return mode != "reject"
			})
			if err != nil {
				t.Fatal(err)
			}
			if mode == "expired" {
				h.until = time.Now().Add(-time.Second)
			}
			if mode == "timeout" {
				h.until = time.Now().Add(600 * time.Millisecond)
			}
			if mode == "noOffer" {
				h = nil
			}
			conn := resumeTestLink(t, ctx, func(s *quic.Stream) {
				defer s.CancelRead(0)
				defer s.Close()
				var tag [1]byte
				if _, err := io.ReadFull(s, tag[:]); err == nil && tag[0] == hapRequest {
					h.serve(ctx, s)
				}
			})
			defer conn.CloseWithError(0, "")
			approve := func(_ context.Context, m hapManifest) bool {
				return mode != "cancel" && m.Bundle == "com.linkdesk.icediag" && m.Version == 1000002 && m.Digest == hex.EncodeToString(digest[:])
			}
			if mode == "wrong" {
				s, err := conn.OpenStreamSync(ctx)
				if err != nil {
					t.Fatal(err)
				}
				_, _ = s.Write(append([]byte{hapRequest}, make([]byte, 32)...))
				_ = s.Close()
				_, _ = io.ReadAll(s)
			} else {
				if mode == "drop" {
					go func() {
						select {
						case <-started:
							_ = conn.CloseWithError(0, "")
						case <-ctx.Done():
						}
					}()
				}
				err = requestHapConsent(ctx, conn, approve)
				if (err == nil) != (mode == "ok") {
					t.Fatalf("outcome: %v", err)
				}
			}
			var want int32
			switch mode {
			case "ok", "drop", "timeout", "reject":
				want = 1
				select {
				case <-cleaned:
				case <-time.After(time.Second):
					t.Fatal("SDK operation did not stop")
				}
			}
			if mode != "drop" && requestHapConsent(ctx, conn, approve) == nil {
				t.Fatal("offer reused")
			}
			if ctx.Err() != nil || calls.Load() != want {
				t.Fatalf("calls %d want %d, %v", calls.Load(), want, ctx.Err())
			}
		})
	}
}

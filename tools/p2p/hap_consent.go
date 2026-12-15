package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
)

// Separate opt-in role for a local SDK caller. It never opens media, file or
// clipboard handlers, reuses a saved invitation or accepts an executable path.
func runHapReview(input io.Reader, emit reporter) error {
	scan := bufio.NewScanner(input)
	scan.Buffer(make([]byte, 1024), maxCode+64)
	var local hapManifest
	if !scan.Scan() || len(scan.Bytes()) > 1024 || json.Unmarshal(scan.Bytes(), &local) != nil || local.Challenge != "" {
		return errors.New("invalidReview")
	}
	hash, err := hex.DecodeString(local.Digest)
	if err != nil || len(hash) != 32 {
		return errors.New("invalidDigest")
	}
	ctx, cancel := context.WithTimeout(context.Background(), hapLifetime)
	defer cancel()
	finished := make(chan bool)
	job, err := newHapOffer(local.Bundle, local.Version, [32]byte(hash), func(op context.Context) bool {
		emit("hapApproved", local.Digest)
		select {
		case <-op.Done():
			emit("hapRevoked", "")
			return false
		case ok := <-finished:
			return ok
		}
	})
	if err != nil {
		return err
	}
	answers := make(chan string, 1)
	go func() {
		if !scan.Scan() || !strings.HasPrefix(scan.Text(), answer) {
			cancel()
			return
		}
		answers <- scan.Text()
		if !scan.Scan() {
			cancel()
			return
		}
		select {
		case finished <- scan.Text() == "confirmed":
		default:
			cancel()
		}
	}()
	// Manual ICE exchange keeps the user's existing fixed mailbox untouched.
	err = exchangeSession(ctx, true, false, answers, emit, clientEndpoint{files: filePermissions{hap: job}}, "", nil)
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func (h *hapOffer) accept(parent context.Context, conn *quic.Conn, emit reporter) error {
	defer emit("hapEnded", "")
	ctx, cancel := context.WithDeadline(parent, h.until)
	defer cancel()
	stop := context.AfterFunc(conn.Context(), cancel)
	defer stop()
	s, err := conn.AcceptStream(ctx)
	if err != nil {
		return err
	}
	defer s.CancelRead(0)
	_ = s.SetDeadline(time.Now().Add(5 * time.Second))
	var tag [1]byte
	if _, err := io.ReadFull(s, tag[:]); err != nil || tag[0] != hapRequest {
		s.CancelWrite(1)
		return errors.New("unexpectedReviewRequest")
	}
	h.serve(ctx, s)
	_ = s.Close()
	// Allow delivery of the result before closing the dedicated QUIC session.
	select {
	case <-ctx.Done():
	case <-time.After(500 * time.Millisecond):
	}
	return nil
}

// This stream carries consent for one immutable package. No shell commands,
// debugging protocol, file paths, network addresses or device IDs go on it.
const hapRequest byte = 24
const hapLifetime = 90 * time.Second

type hapManifest struct {
	Bundle    string
	Version   int32
	Digest    string
	Challenge string
}

var hapBundle = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z][a-zA-Z0-9_]*)+$`)

func (m hapManifest) valid() bool {
	if len(m.Bundle) > 128 || !hapBundle.MatchString(m.Bundle) || m.Version <= 0 || len(m.Digest) != 64 || len(m.Challenge) != 32 {
		return false
	}
	_, err1 := hex.DecodeString(m.Digest)
	_, err2 := hex.DecodeString(m.Challenge)
	return err1 == nil && err2 == nil
}

type hapOffer struct {
	mu      sync.Mutex
	payload []byte
	until   time.Time
	taken   bool
	run     func(context.Context) bool
}

// The local SDK adapter must pre-verify the package and bind the target
// before opening an offer. A new authenticated connection needs a new offer.
func newHapOffer(bundle string, code int32, digest [32]byte, run func(context.Context) bool) (*hapOffer, error) {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return nil, err
	}
	m := hapManifest{bundle, code, hex.EncodeToString(digest[:]), hex.EncodeToString(token[:])}
	if run == nil || !m.valid() {
		return nil, errors.New("invalid HAP offer")
	}
	data, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return &hapOffer{payload: append(data, '\n'), until: time.Now().Add(hapLifetime), run: run}, nil
}

func (h *hapOffer) serve(parent context.Context, s *quic.Stream) {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.taken || !time.Now().Before(h.until) || parent.Err() != nil {
		h.mu.Unlock()
		return
	}
	h.taken = true
	h.mu.Unlock()
	ctx, cancel := context.WithDeadline(parent, h.until)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { s.CancelRead(1); s.CancelWrite(1) })
	defer stop()
	_ = s.SetDeadline(h.until)
	if _, err := s.Write(h.payload); err != nil {
		return
	}
	expected := sha256.Sum256(h.payload)
	var reply [sha256.Size]byte
	if _, err := io.ReadFull(s, reply[:]); err != nil || reply != expected || ctx.Err() != nil {
		return
	}
	// Keep the read direction open until the SDK returns. Cancellation,
	// disconnect or any extra bytes revoke the local operation.
	go func() {
		var extra [1]byte
		_, _ = s.Read(extra[:])
		cancel()
	}()
	ok := h.run(ctx)
	if ctx.Err() == nil {
		if ok {
			_, _ = s.Write([]byte{1})
		} else {
			_, _ = s.Write([]byte{0})
		}
	}
}

func requestHapConsent(parent context.Context, conn *quic.Conn, approve func(context.Context, hapManifest) bool) error {
	ctx, cancel := context.WithTimeout(parent, hapLifetime)
	defer cancel()
	stream, err := conn.OpenStreamSync(ctx)
	if err != nil {
		return err
	}
	done := context.AfterFunc(conn.Context(), cancel)
	defer done()
	defer stream.Close()
	defer stream.CancelRead(0)
	stop := context.AfterFunc(ctx, func() { stream.CancelRead(1); stream.CancelWrite(1) })
	defer stop()
	deadline, _ := ctx.Deadline()
	_ = stream.SetDeadline(deadline)
	if _, err = stream.Write([]byte{hapRequest}); err != nil {
		return err
	}
	var data []byte
	var b [1]byte
	for len(data) < 512 {
		if _, err = io.ReadFull(stream, b[:]); err != nil {
			return err
		}
		data = append(data, b[0])
		if b[0] == '\n' {
			break
		}
	}
	var m hapManifest
	if b[0] != '\n' || json.Unmarshal(data, &m) != nil || !m.valid() {
		return errors.New("invalid HAP manifest")
	}
	canonical, _ := json.Marshal(m)
	if string(canonical)+"\n" != string(data) || !approve(ctx, m) || ctx.Err() != nil {
		return errors.New("HAP not approved")
	}
	reply := sha256.Sum256(data)
	if _, err = stream.Write(reply[:]); err != nil {
		return err
	}
	if _, err = io.ReadFull(stream, b[:]); err != nil || b[0] != 1 {
		return errors.New("HAP update not confirmed")
	}
	return nil
}

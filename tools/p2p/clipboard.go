package main

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/quic-go/quic-go"
)

const (
	clipboardRequest        byte = 20
	clipboardUpload         byte = 21
	maxClipboard                 = 16 * 1024
	clipboardTimeout             = 5 * time.Second
	clipboardCommand             = "clipboard "
	clipboardReceiveCommand      = "clipboard-receive "
)

// Only the current, explicitly selected snapshot is exposed to a connection.
type clipboardShare struct {
	mu              sync.Mutex
	generation      uint64
	active          bool
	text            string
	receiveAllowed  bool
	receiveRevision uint64
}

func (share *clipboardShare) begin() uint64 {
	share.mu.Lock()
	defer share.mu.Unlock()
	share.generation++
	share.active = true
	share.text = ""
	share.receiveAllowed = false
	return share.generation
}

func (share *clipboardShare) end(generation uint64) {
	share.mu.Lock()
	defer share.mu.Unlock()
	if share.generation == generation {
		share.active = false
		share.text = ""
		share.receiveAllowed = false
	}
}

func (share *clipboardShare) update(command string) (string, bool) {
	token, encoded, ok := strings.Cut(command, ":")
	generation, err := strconv.ParseUint(token, 10, 64)
	if !ok || err != nil || len(encoded) > base64.StdEncoding.EncodedLen(maxClipboard) {
		return "", false
	}
	text, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || !validClipboardText(text) {
		return "", false
	}
	share.mu.Lock()
	defer share.mu.Unlock()
	if !share.active || share.generation != generation {
		return "", false
	}
	share.text = string(text)
	if len(text) == 0 {
		return token + ":cleared", true
	}
	return token + ":shared", true
}

func validClipboardText(text []byte) bool {
	return len(text) <= maxClipboard && utf8.Valid(text) && strings.IndexByte(string(text), 0) < 0
}

func (share *clipboardShare) setReceiving(command string, emit reporter) {
	token, setting, ok := strings.Cut(command, ":")
	generation, err := strconv.ParseUint(token, 10, 64)
	if !ok || err != nil || (setting != "allow" && setting != "deny") {
		emit("clipboardReceiveRejected", token)
		return
	}
	share.mu.Lock()
	defer share.mu.Unlock()
	if !share.active || share.generation != generation {
		emit("clipboardReceiveRejected", token)
		return
	}
	share.receiveRevision++
	share.receiveAllowed = setting == "allow"
	emit("clipboardReceiveChanged", token+":"+setting)
}

func (share *clipboardShare) receive(stream *quic.Stream, generation uint64, emit reporter) {
	if share == nil {
		_, _ = stream.Write([]byte{0})
		return
	}
	_ = stream.SetDeadline(time.Now().Add(clipboardTimeout))
	share.mu.Lock()
	allowed := share.active && share.generation == generation && share.receiveAllowed
	revision := share.receiveRevision
	share.mu.Unlock()
	if !allowed {
		_, _ = stream.Write([]byte{0})
		return
	}
	if _, err := stream.Write([]byte{1}); err != nil {
		return
	}
	text, err := readClipboardFrame(stream)
	if err != nil {
		_, _ = stream.Write([]byte{2})
		return
	}
	share.mu.Lock()
	accepted := share.active && share.generation == generation && share.receiveAllowed && share.receiveRevision == revision
	if accepted {
		share.receiveAllowed = false
		emit("clipboardReceived", strconv.FormatUint(generation, 10)+":"+base64.StdEncoding.EncodeToString(text))
	}
	share.mu.Unlock()
	if accepted {
		_, _ = stream.Write([]byte{1})
	} else {
		_, _ = stream.Write([]byte{0})
	}
}

func (share *clipboardShare) send(stream *quic.Stream, generation uint64) {
	var text string
	if share != nil {
		share.mu.Lock()
		if share.active && share.generation == generation {
			text = share.text
		}
		share.mu.Unlock()
	}
	_ = stream.SetWriteDeadline(time.Now().Add(clipboardTimeout))
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(text)))
	if _, err := stream.Write(length[:]); err == nil && text != "" {
		_, _ = io.WriteString(stream, text)
	}
}

var errClipboardUnavailable = errors.New("clipboard unavailable")

func readClipboard(conn *quic.Conn) ([]byte, error) {
	return readClipboardContext(conn.Context(), conn)
}

// The tablet may leave an operation panel or switch to view-only while a
// clipboard request is waiting. Cancel this stream without closing the tunnel.
func readClipboardContext(parent context.Context, conn *quic.Conn) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, clipboardTimeout)
	defer cancel()
	stream, err := conn.OpenStreamSync(ctx)
	if err != nil {
		return nil, err
	}
	defer cancelFileStream(parent, stream)()
	deadline, _ := ctx.Deadline()
	_ = stream.SetDeadline(deadline)
	if _, err := stream.Write([]byte{clipboardRequest}); err != nil {
		return nil, err
	}
	text, err := readClipboardFrame(stream)
	if parent.Err() != nil {
		return nil, parent.Err()
	}
	return text, err
}

func readClipboardFrame(stream *quic.Stream) ([]byte, error) {
	var length [4]byte
	if _, err := io.ReadFull(stream, length[:]); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errClipboardUnavailable
		}
		return nil, err
	}
	size := binary.BigEndian.Uint32(length[:])
	if size == 0 {
		return nil, errClipboardUnavailable
	}
	if size > maxClipboard {
		return nil, errors.New("clipboard size")
	}
	text := make([]byte, size)
	if _, err := io.ReadFull(stream, text); err != nil {
		return nil, err
	}
	if !validClipboardText(text) {
		return nil, errors.New("clipboard encoding")
	}
	return text, nil
}

func submitClipboard(conn *quic.Conn, text []byte) error {
	return submitClipboardContext(conn.Context(), conn, text)
}

func submitClipboardContext(parent context.Context, conn *quic.Conn, text []byte) error {
	if len(text) == 0 || !validClipboardText(text) {
		return errors.New("clipboard text")
	}
	ctx, cancel := context.WithTimeout(parent, clipboardTimeout)
	defer cancel()
	stream, err := conn.OpenStreamSync(ctx)
	if err != nil {
		return err
	}
	defer cancelFileStream(parent, stream)()
	deadline, _ := ctx.Deadline()
	_ = stream.SetDeadline(deadline)
	if _, err := stream.Write([]byte{clipboardUpload}); err != nil {
		return err
	}
	var status [1]byte
	if _, err := io.ReadFull(stream, status[:]); err != nil {
		if errors.Is(err, io.EOF) {
			return errClipboardUnavailable
		}
		return err
	}
	if status[0] != 1 {
		return errClipboardUnavailable
	}
	// A late permission response must not cause a cancelled send.
	if err := ctx.Err(); err != nil {
		return err
	}
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(text)))
	if _, err := stream.Write(length[:]); err != nil {
		return err
	}
	if _, err := stream.Write(text); err != nil {
		return err
	}
	if _, err := io.ReadFull(stream, status[:]); err != nil {
		return err
	}
	switch status[0] {
	case 1:
		return nil
	case 0:
		return errClipboardUnavailable
	default:
		return errors.New("clipboard rejected")
	}
}

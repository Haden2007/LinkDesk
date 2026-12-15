package main

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

func TestClipboardUploadRequiresOneFreshGrant(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	share := &clipboardShare{}
	generation := share.begin()
	events := make(chan event, 8)
	report := func(state, value string) { events <- event{State: state, Value: value} }
	control := func(command string) {
		share.setReceiving(fmt.Sprintf("%d:%s", generation, command), report)
		if received := <-events; received.State != "clipboardReceiveChanged" {
			t.Fatal("clipboard grant command was rejected")
		}
	}
	connection := resumeTestLink(t, ctx, func(stream *quic.Stream) {
		handleHostStream(ctx, stream, filePermissions{clipboard: share, clipboardGeneration: generation}, report)
	})
	defer connection.CloseWithError(0, "")
	text := []byte("中文\r\n日本語\t\U0001f9ea")
	if err := submitClipboard(connection, text); !errors.Is(err, errClipboardUnavailable) {
		t.Fatalf("upload without authorization: %v", err)
	}
	control("allow")
	if err := submitClipboard(connection, text); err != nil {
		t.Fatal(err)
	}
	select {
	case received := <-events:
		if received.State != "clipboardReceived" ||
			received.Value != fmt.Sprintf("%d:%s", generation, base64.StdEncoding.EncodeToString(text)) {
			t.Fatal("incorrect clipboard notification")
		}
	case <-ctx.Done():
		t.Fatal("the authorised upload did not reach the local app")
	}
	if err := submitClipboard(connection, text); !errors.Is(err, errClipboardUnavailable) {
		t.Fatalf("grant was not consumed: %v", err)
	}

	control("allow")
	stream, err := connection.OpenStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	_ = stream.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := stream.Write([]byte{clipboardUpload}); err != nil {
		t.Fatal(err)
	}
	var status [1]byte
	if _, err := io.ReadFull(stream, status[:]); err != nil || status[0] != 1 {
		t.Fatalf("could not start the delayed upload: %v", err)
	}
	control("deny")
	control("allow")
	var frame [4]byte
	binary.BigEndian.PutUint32(frame[:], uint32(len(text)))
	if _, err := stream.Write(append(frame[:], text...)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(stream, status[:]); err != nil || status[0] != 0 {
		t.Fatalf("an upload accepted under a revoked grant was delivered: %v", err)
	}
	if len(events) != 0 {
		t.Fatal("an unauthorized payload reached the local app")
	}
	if err := submitClipboard(connection, text); err != nil {
		t.Fatalf("the fresh grant was not available: %v", err)
	}
}

func TestClipboardSnapshotIsOnlyAvailableToItsCurrentConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	share := &clipboardShare{}
	offer := func(generation uint64, text string) bool {
		_, ok := share.update(fmt.Sprintf("%d:%s", generation, base64.StdEncoding.EncodeToString([]byte(text))))
		return ok
	}
	connect := func(generation uint64) *quic.Conn {
		return resumeTestLink(t, ctx, func(stream *quic.Stream) {
			handleHostStream(ctx, stream, filePermissions{clipboard: share, clipboardGeneration: generation}, func(string, string) {})
		})
	}
	assertUnavailable := func(connection *quic.Conn) {
		t.Helper()
		text, err := readClipboard(connection)
		if len(text) > 0 || !errors.Is(err, errClipboardUnavailable) {
			t.Fatalf("unshared clipboard exposure or incorrect response: %v", err)
		}
	}
	if offer(0, "not connected") {
		t.Fatal("the receiver accepted a snapshot outside a session")
	}
	generation := share.begin()
	connection := connect(generation)
	defer connection.CloseWithError(0, "")
	assertUnavailable(connection)
	for _, invalid := range []string{strings.Repeat("x", maxClipboard+1), "embedded\x00null", string([]byte{0xff})} {
		if offer(generation, invalid) {
			t.Fatal("the receiver accepted invalid clipboard text")
		}
	}
	content := "空格和中文\r\nemoji: \U0001f9ea\t끝"
	if !offer(generation, content) {
		t.Fatal("the receiver rejected a valid snapshot")
	}
	if text, err := readClipboard(connection); err != nil || string(text) != content {
		t.Fatalf("clipboard text did not round-trip: %v", err)
	}
	if !offer(generation, "") {
		t.Fatal("the receiver rejected revocation")
	}
	assertUnavailable(connection)

	if !offer(generation, content) {
		t.Fatal("the receiver rejected a repeated share")
	}
	share.end(generation)
	nextGeneration := share.begin()
	next := connect(nextGeneration)
	defer next.CloseWithError(0, "")
	assertUnavailable(next)
	if offer(generation, content) {
		t.Fatal("a stale UI command succeeded in the next session")
	}
	if !offer(nextGeneration, content) {
		t.Fatal("new session could not share")
	}
	assertUnavailable(connection)
}

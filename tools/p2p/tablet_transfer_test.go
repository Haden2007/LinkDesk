package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

const testTabletID = "ab31017db12c4748b47d976feb6cfc77"

func testTabletStage(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "cache", tabletStagePrefix+testTabletID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func tabletCall(t *testing.T, m *tabletTransfers, conn *quic.Conn, req tabletRequest) tabletReply {
	t.Helper()
	if req.ID == "" {
		req.ID = testTabletID
	}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var reply tabletReply
	if err := json.Unmarshal([]byte(m.command(conn, string(raw))), &reply); err != nil {
		t.Fatal(err)
	}
	return reply
}

func waitTablet(t *testing.T, m *tabletTransfers, conn *quic.Conn, req tabletRequest) tabletReply {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	reply := tabletCall(t, m, conn, req)
	for reply.State == "running" || reply.State == "verifying" || reply.State == "finishing" {
		if time.Now().After(deadline) {
			t.Fatal("tablet operation did not finish")
		}
		time.Sleep(time.Millisecond)
		reply = tabletCall(t, m, conn, tabletRequest{Op: "poll", ID: req.ID})
	}
	return reply
}

func tabletHost(t *testing.T, permissions filePermissions, report reporter) *quic.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	if report == nil {
		report = func(string, string) {}
	}
	conn := resumeTestLink(t, ctx, func(stream *quic.Stream) {
		handleHostStream(ctx, stream, permissions, report)
	})
	t.Cleanup(func() { _ = conn.CloseWithError(0, "") })
	return conn
}

func allowTabletFolder(t *testing.T, receiver *folderReceiver, destination string) {
	t.Helper()
	receiver.update(context.Background(), destination)
	sink := receiver.authorized()
	if sink == nil {
		t.Fatal("Windows folder grant missing")
	}
	cache := t.TempDir()
	sink.mu.Lock()
	sink.resumeCache = cache
	sink.mu.Unlock()
	t.Cleanup(func() { receiver.update(context.Background(), "") })
}

func TestTabletTransferValidation(t *testing.T) {
	m := new(tabletTransfers)
	for _, req := range []tabletRequest{
		{Op: "unknown"},
		{Op: "download", Dir: t.TempDir()},
		{Op: "download", Dir: testTabletStage(t) + string(os.PathSeparator) + ".."},
		{Op: "upload", Dir: "relative"},
		{Op: "readText", ID: "client"},
	} {
		if reply := tabletCall(t, m, nil, req); reply.Reason != "invalid" {
			t.Fatalf("unexpected validation: %v", reply.Reason)
		}
	}
	for _, value := range []string{"", "zero\x00byte", strings.Repeat("文", maxClipboard/3+1)} {
		reply := tabletCall(t, m, nil, tabletRequest{Op: "sendText", Text: value})
		if reply.Reason != "invalidText" {
			t.Fatalf("bad text was not rejected: %s", reply.Reason)
		}
	}
	if reply := tabletCall(t, m, nil, tabletRequest{Op: "readText"}); reply.Reason != "disconnected" {
		t.Fatalf("request without native connection: %v", reply.Reason)
	}
	for _, name := range []string{"", ".", "..", "a/b", "a\\b", "archive:part", ".. "} {
		req := tabletRequest{Op: "uploadFolder", Dir: testTabletStage(t), Folder: name}
		if reply := tabletCall(t, m, nil, req); reply.Reason != "folderUnavailable" {
			t.Fatalf("invalid folder name accepted: %q", name)
		}
	}
}

func TestTabletTransferClipboardScopedToGrantAndConnection(t *testing.T) {
	m := new(tabletTransfers)
	share := &clipboardShare{}
	gen := share.begin()
	messages := make(chan string, 2)
	report := func(kind, value string) {
		if kind == "clipboardReceived" {
			messages <- value
		}
	}
	conn := tabletHost(t, filePermissions{clipboard: share, clipboardGeneration: gen}, report)
	text := "  先确认，再传送 🎯\r\nline two\t "
	encoded := fmt.Sprintf("%d:%s", gen, base64.StdEncoding.EncodeToString([]byte(text)))
	send := tabletRequest{Op: "sendText", Text: text}
	read := tabletRequest{Op: "readText"}
	for _, req := range []tabletRequest{send, read} {
		if reply := waitTablet(t, m, conn, req); reply.Reason != "clipboardUnavailable" || reply.Text != "" {
			t.Fatalf("clipboard opened without host permission: %s", reply.Reason)
		}
	}
	share.setReceiving(fmt.Sprintf("%d:allow", gen), report)
	if reply := waitTablet(t, m, conn, send); reply.State != "complete" || reply.Text != "" {
		t.Fatalf("authorized message not accepted: %s", reply.Reason)
	}
	select {
	case value := <-messages:
		if value != encoded {
			t.Fatal("clipboard content changed")
		}
	default:
		t.Fatal("host never received message")
	}
	if reply := waitTablet(t, m, conn, send); reply.Reason != "clipboardUnavailable" {
		t.Fatal("single-use clipboard grant was reused")
	}
	if _, ok := share.update(encoded); !ok {
		t.Fatal("host failed to share snapshot")
	}
	if reply := waitTablet(t, m, conn, read); reply.Text != text || reply.State != "complete" {
		t.Fatal("Unicode, whitespace or line breaks changed")
	}
	if reply := tabletCall(t, m, conn, tabletRequest{Op: "poll"}); reply.Text != "" || reply.Reason != "expired" {
		t.Fatal("clipboard result remained available after consumption")
	}
	other := tabletHost(t, filePermissions{}, nil)
	tabletCall(t, m, conn, read)
	reply := waitTablet(t, m, other, tabletRequest{Op: "poll"})
	if reply.Text != "" || reply.Reason != "disconnected" {
		t.Fatal("clipboard leaked across a changed connection")
	}
}

func TestTabletTransferClipboardCancellationDoesNotWaitForHost(t *testing.T) {
	for _, op := range []string{"sendText", "readText"} {
		t.Run(op, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			m := new(tabletTransfers)
			accepted := make(chan byte, 1)
			stopped := make(chan bool, 1)
			first := true
			conn := resumeTestLink(t, ctx, func(stream *quic.Stream) {
				defer stream.Close()
				var selector [1]byte
				if _, err := io.ReadFull(stream, selector[:]); err != nil {
					return
				}
				if !first {
					if selector[0] == clipboardRequest {
						_, _ = stream.Write([]byte{0, 0, 0, 2, 'o', 'k'})
					}
					return
				}
				first = false
				accepted <- selector[0]
				// No permission response yet. Closing the panel must interrupt
				// both directions of just this stream, without sending any text.
				var payload [1]byte
				n, err := stream.Read(payload[:])
				stopped <- n == 0 && err != nil
			})
			defer conn.CloseWithError(0, "")
			if reply := tabletCall(t, m, conn, tabletRequest{Op: op, Text: "do not send"}); reply.State != "running" {
				t.Fatal("clipboard request did not start")
			}
			select {
			case selector := <-accepted:
				if (op == "sendText" && selector != clipboardUpload) || (op == "readText" && selector != clipboardRequest) {
					t.Fatal("unexpected clipboard operation")
				}
			case <-ctx.Done():
				t.Fatal("missing clipboard selector")
			}
			start := time.Now()
			reply := waitTablet(t, m, conn, tabletRequest{Op: "cancel"})
			if reply.State != "cancelled" || reply.Text != "" || time.Since(start) >= clipboardTimeout/2 {
				t.Fatalf("expected prompt cancellation, got %s after %v", reply.State, time.Since(start))
			}
			select {
			case clean := <-stopped:
				if !clean {
					t.Fatal("clipboard data escaped after cancellation")
				}
			case <-ctx.Done():
				t.Fatal("peer never observed cancellation")
			}
			if reply := waitTablet(t, m, conn, tabletRequest{Op: "readText"}); reply.State != "complete" || reply.Text != "ok" {
				t.Fatal("cancelling a clipboard transfer broke the connection")
			}
		})
	}
}

func TestTabletTransferFilesUseWindowsPermissionsAndDigest(t *testing.T) {
	m := new(tabletTransfers)
	unshared := tabletHost(t, filePermissions{}, nil)
	dir := testTabletStage(t)
	if reply := waitTablet(t, m, unshared, tabletRequest{Op: "download", Dir: dir}); reply.Reason != "fileUnavailable" {
		t.Fatalf("denied download reported %s", reply.Reason)
	}
	content := bytes.Repeat([]byte("0123456789 多次传输\n"), 17000)
	source := filepath.Join(t.TempDir(), "source.dat")
	if err := os.WriteFile(source, content, 0600); err != nil {
		t.Fatal(err)
	}
	share, err := openSharedFile(source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = share.file.Close() })
	destination := filepath.Join(t.TempDir(), "received.dat")
	sink := &uploadSink{destination: destination, resumeCache: t.TempDir()}
	conn := tabletHost(t, filePermissions{shared: share, uploads: sink}, nil)
	if err := os.WriteFile(filepath.Join(dir, "pending"), content[:12345], 0600); err != nil {
		t.Fatal(err)
	}
	if reply := waitTablet(t, m, conn, tabletRequest{Op: "download", Dir: dir}); reply.State != "complete" {
		t.Fatalf("download failed: %s", reply.Reason)
	}
	if _, err := os.Stat(filepath.Join(dir, "pending")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("download left a pending file behind")
	}
	if reply := waitTablet(t, m, unshared, tabletRequest{Op: "upload", Dir: dir}); reply.Reason != "uploadUnavailable" {
		t.Fatalf("denied upload reported %s", reply.Reason)
	}
	if reply := waitTablet(t, m, conn, tabletRequest{Op: "upload", Dir: dir}); reply.State != "complete" {
		t.Fatalf("upload failed: %s", reply.Reason)
	}
	if copied, err := os.ReadFile(destination); err != nil || !bytes.Equal(content, copied) {
		t.Fatalf("host did not receive verified bytes: %v", err)
	}
}

func TestTabletTransferEmptyFileAndExistingDestination(t *testing.T) {
	m := new(tabletTransfers)
	dir := testTabletStage(t)
	source := filepath.Join(t.TempDir(), "empty.bin")
	if err := os.WriteFile(source, nil, 0600); err != nil {
		t.Fatal(err)
	}
	share, err := openSharedFile(source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = share.file.Close() })
	destination := filepath.Join(t.TempDir(), "empty.bin")
	sink := &uploadSink{destination: destination, resumeCache: t.TempDir()}
	conn := tabletHost(t, filePermissions{shared: share, uploads: sink}, nil)
	for _, op := range []string{"download", "upload"} {
		reply := waitTablet(t, m, conn, tabletRequest{Op: op, Dir: dir})
		if reply.State != "complete" || reply.Percent != 100 {
			t.Fatalf("empty %s returned %s (%s)", op, reply.State, reply.Reason)
		}
	}
	if data, err := os.ReadFile(destination); err != nil || len(data) != 0 {
		t.Fatalf("empty file not published: %v", err)
	}
	existing := filepath.Join(t.TempDir(), "existing.dat")
	if err := os.WriteFile(existing, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	other := &uploadSink{destination: existing, resumeCache: t.TempDir()}
	conflict := tabletHost(t, filePermissions{uploads: other}, nil)
	reply := waitTablet(t, m, conflict, tabletRequest{Op: "upload", Dir: dir})
	if reply.Reason != "exists" {
		t.Fatalf("existing destination rejected with %q", reply.Reason)
	}
	if data, err := os.ReadFile(existing); err != nil || string(data) != "keep" {
		t.Fatalf("host destination was overwritten: %v", err)
	}
}

func TestTabletTransferUploadContinuesFromVerifiedPrefix(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dir := testTabletStage(t)
	payload := filepath.Join(dir, "payload")
	content := bytes.Repeat([]byte("selected snapshot 123\n"), 8192)
	if err := os.WriteFile(payload, content, 0600); err != nil {
		t.Fatal(err)
	}
	selected, err := os.Open(payload)
	if err != nil {
		t.Fatal(err)
	}
	id, err := uploadResumeID(payload, selected, dir)
	_ = selected.Close()
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "received")
	sink := &uploadSink{destination: destination, resumeCache: t.TempDir()}
	resumed := make(chan string, 2)
	conn := tabletHost(t, filePermissions{uploads: sink}, func(state, value string) {
		if state == "fileUploadResumed" {
			resumed <- value
		}
	})
	stream := beginUploadOnWire(t, ctx, conn, int64(len(content)), id)
	if _, err := stream.Write(content[:65536]); err != nil {
		t.Fatal(err)
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	if err := readUploadStatus(stream, false); err == nil {
		t.Fatal("incomplete file was accepted")
	}
	reply := waitTablet(t, new(tabletTransfers), conn, tabletRequest{Op: "upload", Dir: dir})
	if reply.State != "complete" {
		t.Fatalf("upload did not resume: %s", reply.Reason)
	}
	select {
	case offset := <-resumed:
		if offset != "65536" {
			t.Fatalf("wrong verified prefix length: %s", offset)
		}
	default:
		t.Fatal("sender resent the whole payload instead of confirming the cached prefix")
	}
	if got, err := os.ReadFile(destination); err != nil || !bytes.Equal(got, content) {
		t.Fatalf("incorrect resumed upload: %v", err)
	}
}

func TestTabletTransferPauseCancelAndDisconnect(t *testing.T) {
	for _, action := range []string{"pause", "cancel", "disconnect"} {
		t.Run(action, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			m := new(tabletTransfers)
			dir := testTabletStage(t)
			pending := filepath.Join(dir, "pending")
			if err := os.WriteFile(pending, []byte("test"), 0600); err != nil {
				t.Fatal(err)
			}
			accepted := make(chan struct{})
			conn := resumeTestLink(t, ctx, func(stream *quic.Stream) {
				defer stream.Close()
				var req [1 + 8 + sha256.Size]byte
				if _, err := io.ReadFull(stream, req[:]); err != nil || req[0] != fileResume || binary.BigEndian.Uint64(req[1:]) != 4 {
					t.Error("expected authenticated resume request")
					return
				}
				close(accepted)
				<-stream.Context().Done()
			})
			defer conn.CloseWithError(0, "")
			if reply := tabletCall(t, m, conn, tabletRequest{Op: "download", Dir: dir}); reply.State != "running" {
				t.Fatal("download did not start")
			}
			select {
			case <-accepted:
			case <-ctx.Done():
				t.Fatal("missing resume request")
			}
			if reply := tabletCall(t, m, conn, tabletRequest{Op: "readText"}); reply.Reason != "busy" {
				t.Fatal("second operation displaced a live transfer")
			}
			if reply := tabletCall(t, m, conn, tabletRequest{Op: "cancel", ID: strings.Repeat("9", 32)}); reply.Reason != "expired" {
				t.Fatal("stale cancellation accepted")
			}
			request := action
			if action == "disconnect" {
				_ = conn.CloseWithError(0, "")
				request = "poll"
			}
			reply := waitTablet(t, m, conn, tabletRequest{Op: request})
			_, err := os.Stat(pending)
			switch action {
			case "pause":
				if reply.State != "paused" || err != nil {
					t.Fatalf("pause did not preserve pending bytes: %s %v", reply.State, err)
				}
			case "cancel":
				if reply.State != "cancelled" || !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("cancel did not discard pending bytes: %s %v", reply.State, err)
				}
			default:
				if reply.Reason != "disconnected" {
					t.Fatalf("disconnect status was %s", reply.Reason)
				}
			}
			if _, err := os.Stat(filepath.Join(dir, "payload")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("partial file was published")
			}
		})
	}
}

func TestTabletTransferSelectedFolderRequiresGrantAndPreservesRoot(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows folder recipient")
	}
	for _, nested := range []bool{true, false} {
		t.Run(fmt.Sprintf("provider-includes-root=%v", nested), func(t *testing.T) {
			const root = "我的文件夹"
			dir := testTabletStage(t)
			files := filepath.Join(dir, "files")
			if nested {
				files = filepath.Join(files, root)
			}
			if err := os.MkdirAll(filepath.Join(files, "子目录"), 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(files, "子目录", "first.txt")
			if err := os.WriteFile(path, []byte("Hello"), 0600); err != nil {
				t.Fatal(err)
			}
			m := new(tabletTransfers)
			req := tabletRequest{Op: "uploadFolder", Dir: dir, Folder: root}
			receiver := &folderReceiver{emit: func(string, string) {}}
			conn := tabletHost(t, filePermissions{folderUploads: receiver}, nil)
			if reply := waitTablet(t, m, conn, req); reply.Reason != "uploadUnavailable" {
				t.Fatalf("folder accepted without authorization: %s", reply.Reason)
			}
			// A retry must re-use its immutable snapshot, not re-read the picked tree.
			if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
			destination := t.TempDir()
			allowTabletFolder(t, receiver, destination)
			if reply := waitTablet(t, m, conn, req); reply.State != "complete" {
				t.Fatalf("folder upload failed: %s", reply.Reason)
			}
			got, err := os.ReadFile(filepath.Join(destination, root, "子目录", "first.txt"))
			if err != nil || string(got) != "Hello" {
				t.Fatalf("archive layout or snapshot changed: %v", err)
			}
		})
	}
}

func TestTabletTransferNeverPublishesCorruptOrOverwritesVerifiedFile(t *testing.T) {
	for _, existing := range []bool{false, true} {
		dir := testTabletStage(t)
		payload := filepath.Join(dir, "payload")
		file, err := os.Create(filepath.Join(dir, "pending"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		_, _ = file.WriteString("sample")
		digest := sha256.Sum256([]byte("sample"))
		if existing {
			if err := os.WriteFile(payload, []byte("previous"), 0600); err != nil {
				t.Fatal(err)
			}
		} else {
			digest[0] ^= 1
		}
		if err := finishTabletDownload(context.Background(), file, 6, digest[:], payload); err == nil {
			t.Fatal("unexpected verified file")
		}
		content, err := os.ReadFile(payload)
		if existing && string(content) != "previous" || !existing && !errors.Is(err, os.ErrNotExist) {
			t.Fatal("invalid file was published")
		}
	}
}

func TestTabletTransferWindowsFolderRoundTrip(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows folder recipient")
	}
	m := new(tabletTransfers)
	dir := testTabletStage(t)
	files := filepath.Join(dir, "files")
	if err := os.Mkdir(files, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first.txt", "第二个.txt"} {
		if err := os.WriteFile(filepath.Join(files, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	hostFolder := t.TempDir()
	receiver := &folderReceiver{emit: func(string, string) {}}
	allowTabletFolder(t, receiver, hostFolder)
	conn := tabletHost(t, filePermissions{folderUploads: receiver}, nil)
	if reply := waitTablet(t, m, conn, tabletRequest{Op: "uploadBatch", Dir: dir}); reply.State != "complete" {
		t.Fatalf("batch upload failed: %s", reply.Reason)
	}
	destination := filepath.Join(hostFolder, "LinkDesk-"+testTabletID[:8])
	if got, err := os.ReadFile(filepath.Join(destination, "第二个.txt")); err != nil || string(got) != "第二个.txt" {
		t.Fatalf("Windows folder did not receive the selected files: %v", err)
	}
	archive, err := openSharedFolder(context.Background(), destination)
	if err != nil {
		t.Fatal(err)
	}
	share := &folderShare{snapshot: archive}
	defer share.close()
	conn = tabletHost(t, filePermissions{folder: share}, nil)
	get := testTabletStage(t)
	if reply := waitTablet(t, m, conn, tabletRequest{Op: "downloadFolder", Dir: get}); reply.State != "complete" {
		t.Fatalf("folder download failed: %s", reply.Reason)
	}
	reader, err := zip.OpenReader(filepath.Join(get, "payload"))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if len(reader.File) != 3 {
		t.Fatal("folder archive did not preserve two files and root")
	}
}

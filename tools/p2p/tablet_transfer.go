package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/quic-go/quic-go"
)

// Only the local ArkUI picker and editor call this bridge. Requests use the
// existing authenticated connection and the Windows host's ordinary per-stream
// permissions. In particular there is no clipboard monitor or filesystem RPC.
type tabletRequest struct {
	Op     string
	ID     string
	Dir    string
	Folder string
	Text   string
}

type tabletReply struct {
	State   string
	Percent int
	Reason  string
	Text    string
}

type tabletJob struct {
	id       string
	conn     *quic.Conn
	transfer *fileTransfer
	reply    tabletReply
	done     bool
	expiry   *time.Timer
}

type tabletTransfers struct {
	mu     sync.Mutex
	active *tabletJob
}

const tabletStagePrefix = "ld-transfer-"

func (m *tabletTransfers) command(conn *quic.Conn, raw string) string {
	var req tabletRequest
	reply := tabletReply{State: "error", Reason: "invalid"}
	if len(raw) <= 128*1024 && utf8.ValidString(raw) && json.Unmarshal([]byte(raw), &req) == nil &&
		tabletID(req.ID) {
		reply = m.dispatch(conn, req)
	}
	data, _ := json.Marshal(reply)
	return string(data)
}

func tabletID(s string) bool {
	if len(s) != 32 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func validTabletStage(dir string) bool {
	base := filepath.Base(dir)
	return filepath.IsAbs(dir) && filepath.Clean(dir) == dir &&
		filepath.Base(filepath.Dir(dir)) == "cache" &&
		strings.HasPrefix(base, tabletStagePrefix) && tabletID(strings.TrimPrefix(base, tabletStagePrefix))
}

func (m *tabletTransfers) dispatch(conn *quic.Conn, req tabletRequest) tabletReply {
	switch req.Op {
	case "poll", "pause", "cancel":
		return m.control(conn, req)
	case "sendText":
		if req.Text == "" || !validClipboardText([]byte(req.Text)) {
			return tabletReply{State: "error", Reason: "invalidText"}
		}
	case "readText":
	case "upload", "download", "uploadBatch", "uploadFolder", "downloadFolder":
		if !validTabletStage(req.Dir) {
			return tabletReply{State: "error", Reason: "invalid"}
		}
		if req.Op == "uploadFolder" && (strings.Contains(req.Folder, "/") || !validReceivedFolderPath(req.Folder)) {
			return tabletReply{State: "error", Reason: "folderUnavailable"}
		}
	default:
		return tabletReply{State: "error", Reason: "invalid"}
	}
	if conn == nil || conn.Context().Err() != nil {
		return tabletReply{State: "error", Reason: "disconnected"}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active != nil {
		if !m.active.done {
			return tabletReply{State: "error", Reason: "busy"}
		}
		m.clear()
	}
	ctx, cancel := context.WithCancel(conn.Context())
	job := &tabletJob{id: req.ID, conn: conn, reply: tabletReply{State: "running"}}
	job.transfer = &fileTransfer{ctx: ctx, cancel: cancel, emit: func(state, value string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		switch state {
		case "fileProgress":
			job.reply.Percent, _ = strconv.Atoi(value)
		case "fileVerifying":
			job.reply.State = "verifying"
		}
	}}
	m.active = job
	go m.run(job, req)
	return job.reply
}

// Called with m.mu held. A completed job must not retain a connection or text
// after the UI consumes it or the abandoned-result timeout expires.
func (m *tabletTransfers) clear() {
	if m.active.expiry != nil {
		m.active.expiry.Stop()
	}
	m.active.reply.Text = ""
	m.active = nil
}

func (m *tabletTransfers) control(conn *quic.Conn, req tabletRequest) tabletReply {
	m.mu.Lock()
	job := m.active
	if job == nil || req.ID != job.id {
		m.mu.Unlock()
		return tabletReply{State: "error", Reason: "expired"}
	}
	stale := job.conn != conn || job.conn.Context().Err() != nil
	if job.done {
		// A terminal reply (and any received text) is consumed exactly once.
		// A delayed cancel must not consume the result intended for poll.
		if req.Op != "poll" {
			m.mu.Unlock()
			return tabletReply{State: "finishing"}
		}
		reply := job.reply
		m.clear()
		m.mu.Unlock()
		if stale {
			return tabletReply{State: "error", Reason: "disconnected"}
		}
		return reply
	}
	reply := job.reply
	m.mu.Unlock()
	// verify() calls emit while holding transfer.mu. Never acquire it under m.mu.
	if stale || req.Op == "cancel" {
		job.transfer.requestCancel()
		reply.State = "finishing"
	} else if req.Op == "pause" {
		job.transfer.mu.Lock()
		if !job.transfer.committing {
			job.transfer.cancel()
			reply.State = "finishing"
		}
		job.transfer.mu.Unlock()
	}
	return reply
}

func (m *tabletTransfers) run(job *tabletJob, req tabletRequest) {
	transfer := job.transfer
	defer transfer.cancel()
	var text []byte
	err := transfer.ctx.Err()
	if err == nil {
		switch req.Op {
		case "readText":
			text, err = readClipboardContext(transfer.ctx, job.conn)
		case "sendText":
			err = submitClipboardContext(transfer.ctx, job.conn, []byte(req.Text))
		default:
			err = runTabletFile(job.conn, transfer, req)
		}
	}
	reply := tabletReply{State: "complete", Percent: 100, Text: string(text)}
	switch {
	case job.conn.Context().Err() != nil:
		reply = tabletReply{State: "error", Reason: "disconnected"}
	case err != nil && transfer.discardPartial():
		reply = tabletReply{State: "cancelled"}
	case err != nil && transfer.ctx.Err() != nil:
		reply = tabletReply{State: "paused"}
	case err != nil:
		reply = tabletReply{State: "error", Reason: tabletFailure(err)}
	}
	m.mu.Lock()
	if reply.State == "paused" {
		reply.Percent = job.reply.Percent
	}
	job.reply, job.done = reply, true
	job.expiry = time.AfterFunc(30*time.Second, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.active == job {
			m.clear()
		}
	})
	m.mu.Unlock()
}

func tabletFailure(err error) string {
	var network net.Error
	switch {
	case errors.Is(err, errClipboardUnavailable):
		return "clipboardUnavailable"
	case errors.Is(err, errUploadResumeUnsupported):
		return "folderUnsupported"
	case errors.Is(err, os.ErrExist):
		return "exists"
	case errors.Is(err, os.ErrPermission), errors.Is(err, os.ErrNotExist):
		return "storage"
	case errors.As(err, &network) && network.Timeout():
		return "timeout"
	}
	// Never return an OS error, path, network endpoint or clipboard data.
	switch err.Error() {
	case "fileUnavailable", "uploadUnavailable", "fileIntegrity", "fileInvalid", "fileSource",
		"folderUnavailable", "folderTooLarge":
		return err.Error()
	}
	return "failed"
}

func runTabletFile(conn *quic.Conn, transfer *fileTransfer, req tabletRequest) error {
	info, err := os.Lstat(req.Dir)
	if err != nil || !info.IsDir() {
		return errors.New("fileSource")
	}
	ctx := transfer.ctx
	path := filepath.Join(req.Dir, "payload")
	switch req.Op {
	case "upload", "uploadBatch", "uploadFolder":
		if req.Op != "upload" {
			if err := stageTabletArchive(ctx, req, path); err != nil {
				return err
			}
		}
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() > maxSharedFile {
			return errors.New("fileSource")
		}
		if req.Op != "upload" {
			return uploadFolder(ctx, conn, path, req.Dir, transfer)
		}
		return uploadFile(ctx, conn, path, req.Dir, transfer)
	case "download", "downloadFolder":
		selector := byte(fileResume)
		fallback := func() error { return downloadFile(ctx, conn, path, transfer) }
		if req.Op == "downloadFolder" {
			selector = folderResume
			fallback = nil
		}
		partPath := filepath.Join(req.Dir, "pending")
		return receiveSharedPart(ctx, conn, partPath, transfer, selector, fallback,
			func(file *os.File, size int64, digest []byte) error {
				return finishTabletDownload(ctx, file, size, digest, path)
			})
	}
	return errors.New("fileInvalid")
}

// The picker copies only the verified payload. Re-read its digest before
// committing, without consuming a second file's worth of sandbox storage.
func finishTabletDownload(ctx context.Context, file *os.File, size int64, digest []byte, path string) error {
	if err := file.Sync(); err != nil {
		return err
	}
	actual := sha256.New()
	if err := hashFilePrefix(ctx, file, actual, size); err != nil {
		return err
	}
	if !bytes.Equal(actual.Sum(nil), digest) {
		return errors.New("fileIntegrity")
	}
	if err := file.Close(); err != nil {
		return err
	}
	// Only rename into a reservation inside this request's private cache.
	// Some mobile filesystems do not allow hard links even within the sandbox.
	reservation, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = reservation.Close(); err == nil {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

// A picked folder and a batch both use the host's explicit folder permission.
// The snapshot is immutable so an explicit resume can reuse its transfer ID.
func stageTabletArchive(ctx context.Context, req tabletRequest, payload string) error {
	if _, err := os.Lstat(payload); err == nil {
		return nil
	}
	files := filepath.Join(req.Dir, "files")
	info, err := os.Lstat(files)
	if err != nil || !info.IsDir() {
		return errors.New("folderUnavailable")
	}
	entries, err := os.ReadDir(files)
	if err != nil || len(entries) > maxFolderEntries {
		return errors.New("folderUnavailable")
	}
	name := req.Folder
	if req.Op == "uploadFolder" {
		// Document providers may copy the chosen folder as a child or
		// provide its contents directly. Do not duplicate the root name.
		if len(entries) == 1 && entries[0].IsDir() && entries[0].Name() == name {
			files = filepath.Join(files, name)
		}
	} else {
		if len(entries) < 2 || len(entries) > 100 {
			return errors.New("folderUnavailable")
		}
		seen := map[string]bool{}
		for _, entry := range entries {
			key := strings.ToUpper(entry.Name())
			if !entry.Type().IsRegular() || !validReceivedFolderPath(entry.Name()) || seen[key] {
				return errors.New("folderUnavailable")
			}
			seen[key] = true
		}
		id := strings.TrimPrefix(filepath.Base(req.Dir), tabletStagePrefix)
		if !tabletID(id) {
			return errors.New("folderUnavailable")
		}
		name = "LinkDesk-" + id[:8]
	}
	temp, err := os.CreateTemp(req.Dir, "archive-")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	archive := zip.NewWriter(&folderArchiveWriter{output: temp, remaining: maxSharedFile})
	count := 0
	if err := appendFolderSnapshot(ctx, archive, files, name, &count); err != nil {
		return err
	}
	if err := archive.Close(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), payload)
}

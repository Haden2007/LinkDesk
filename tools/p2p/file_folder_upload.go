package main

import (
	"archive/zip"
	"context"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/quic-go/quic-go"
)

const folderUploadResume byte = 23

var errInvalidFolder = errors.New("invalidFolder")

func uploadFolder(ctx context.Context, conn *quic.Conn, source, resumeDirectory string, transfer *fileTransfer) error {
	file, err := openSharedFile(source)
	if err != nil {
		return errors.New("fileSource")
	}
	defer file.file.Close()
	id, err := uploadResumeID(source, file.file, resumeDirectory)
	if err != nil {
		return err
	}
	return uploadResumable(ctx, conn, file, id, transfer, folderUploadResume)
}

type folderReceipt struct {
	meta   [uploadMetaSize]byte
	digest hash.Hash
}

func (receipt *folderReceipt) confirm(stream *quic.Stream, meta [uploadMetaSize]byte, size int64) error {
	if receipt.meta != meta {
		return os.ErrExist
	}
	accept, err := proposeUploadPrefix(stream, receipt.digest, size)
	if err != nil {
		return err
	}
	if !accept {
		return os.ErrExist
	}
	if _, err := (deadlineWriter{stream}).Write([]byte{1}); err != nil {
		return err
	}
	return verifyUploadDigest(deadlineReader{stream}, receipt.digest)
}

type folderReceiver struct {
	mu     sync.Mutex
	sink   *uploadSink
	cancel context.CancelFunc
	emit   reporter
}

func (receiver *folderReceiver) authorized() *uploadSink {
	if receiver == nil {
		return nil
	}
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	return receiver.sink
}

func (receiver *folderReceiver) update(parent context.Context, directory string) {
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	if receiver.cancel != nil {
		receiver.cancel()
		receiver.cancel = nil
	}
	receiver.sink = nil
	if directory == "" {
		receiver.emit("folderReceiveCleared", "")
		return
	}
	if !filepath.IsAbs(directory) || runtime.GOOS != "windows" {
		receiver.emit("folderReceiveRejected", "")
		return
	}
	info, err := os.Stat(directory)
	if err != nil || !info.IsDir() {
		receiver.emit("folderReceiveRejected", "")
		return
	}
	permission, cancel := context.WithCancel(parent)
	receiver.cancel = cancel
	receiver.sink = &uploadSink{destination: directory, folder: receiver, permission: permission}
	receiver.emit("folderReceiveReady", directory)
}

func (receiver *folderReceiver) save(sink *uploadSink, contents io.ReaderAt, size int64) error {
	stage, name, err := stageReceivedFolder(sink.permission, contents, size, sink.destination)
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	receiver.mu.Lock()
	defer receiver.mu.Unlock()
	if receiver.sink != sink || sink.permission.Err() != nil {
		return errors.New("uploadUnavailable")
	}
	if err := publishReceivedFolder(stage, filepath.Join(sink.destination, name)); err != nil {
		return err
	}
	receiver.emit("folderReceived", name)
	return nil
}

func stageReceivedFolder(ctx context.Context, contents io.ReaderAt, size int64, parent string) (string, string, error) {
	stage, err := os.MkdirTemp(parent, ".linkdesk-incoming-*")
	if err != nil {
		return "", "", err
	}
	name, err := unpackReceivedFolder(ctx, contents, size, stage)
	if err != nil {
		_ = os.RemoveAll(stage)
		return "", "", err
	}
	return stage, name, nil
}

func publishReceivedFolder(stage, destination string) error {
	if _, err := os.Lstat(destination); err == nil {
		return os.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// The Windows move fails if the destination appears after the check.
	if err := publishFile(stage, destination); err != nil {
		if _, statErr := os.Lstat(destination); statErr == nil {
			return os.ErrExist
		}
		return err
	}
	return nil
}

func unpackReceivedFolder(ctx context.Context, contents io.ReaderAt, size int64, stage string) (string, error) {
	archive, err := zip.NewReader(contents, size)
	if err != nil || len(archive.File) == 0 || len(archive.File) > maxFolderEntries {
		return "", errInvalidFolder
	}
	root, err := os.OpenRoot(stage)
	if err != nil {
		return "", err
	}
	defer root.Close()
	remaining := int64(maxSharedFile)
	var name string
	for index, entry := range archive.File {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		raw := strings.TrimSuffix(entry.Name, "/")
		if !validReceivedFolderPath(raw) {
			return "", errInvalidFolder
		}
		mode := entry.Mode()
		if index == 0 {
			if strings.Contains(raw, "/") || !mode.IsDir() || entry.UncompressedSize64 != 0 {
				return "", errInvalidFolder
			}
			name = raw
			continue
		}
		relative, underRoot := strings.CutPrefix(raw, name+"/")
		if !underRoot {
			return "", errInvalidFolder
		}
		local, err := filepath.Localize(relative)
		if err != nil {
			return "", err
		}
		switch {
		case mode.IsDir() && entry.UncompressedSize64 == 0:
			if err := root.Mkdir(local, 0700); err != nil {
				return "", err
			}
		case mode.IsRegular() && entry.UncompressedSize64 <= uint64(remaining):
			if err := extractFolderFile(ctx, root, entry, local); err != nil {
				return "", err
			}
			remaining -= int64(entry.UncompressedSize64)
		default:
			return "", errInvalidFolder
		}
	}
	return name, nil
}

func validReceivedFolderPath(path string) bool {
	if strings.Count(path, "/") >= maxFolderDepth || strings.ContainsAny(path, "\\:\x00<>\"|?*") {
		return false
	}
	for part := range strings.SplitSeq(path, "/") {
		if part == "" || strings.HasSuffix(part, " ") || strings.HasSuffix(part, ".") || !filepath.IsLocal(part) {
			return false
		}
	}
	return true
}

func extractFolderFile(ctx context.Context, root *os.Root, entry *zip.File, local string) error {
	input, err := entry.Open()
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := root.OpenFile(local, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(output, io.LimitReader(contextReader{ctx, input}, int64(entry.UncompressedSize64)+1))
	if closeErr := output.Close(); err == nil {
		err = closeErr
	}
	if err == nil && uint64(n) != entry.UncompressedSize64 {
		err = errInvalidFolder
	}
	return err
}

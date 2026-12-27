package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
)

const (
	fileRequest   byte = 16
	fileUpload    byte = 17
	maxSharedFile      = 32 << 30
	fileIdle           = 30 * time.Second
)

type sharedFile struct {
	file *os.File
	size int64
	busy chan struct{}
}

type filePermissions struct {
	hostOffset          int
	hap                 *hapOffer
	shared              *sharedFile
	folder              *folderShare
	uploads             *uploadSink
	folderUploads       *folderReceiver
	clipboard           *clipboardShare
	clipboardGeneration uint64
	voice               *desktopVoice
	voiceSession        *voiceSession
}

type uploadSink struct {
	destination string
	resumeCache string
	mu          sync.Mutex
	completed   bool
	folder      *folderReceiver
	permission  context.Context
	receipt     *folderReceipt
}

func (sink *uploadSink) receive(stream *quic.Stream) bool {
	writer := deadlineWriter{stream}
	if sink == nil || !sink.mu.TryLock() {
		_, _ = writer.Write([]byte{0})
		return false
	}
	defer sink.mu.Unlock()
	if sink.completed {
		_, _ = writer.Write([]byte{2})
		return false
	}
	if _, err := os.Lstat(sink.destination); !errors.Is(err, os.ErrNotExist) {
		status := byte(4)
		if err == nil {
			status = 2
		}
		_, _ = writer.Write([]byte{status})
		return false
	}
	if _, err := writer.Write([]byte{1}); err != nil {
		return false
	}
	reader := deadlineReader{stream}
	var size [8]byte
	if _, err := io.ReadFull(reader, size[:]); err != nil {
		return false
	}
	err := receiveFile(reader, sink.destination, int64(binary.BigEndian.Uint64(size[:])), nil)
	sink.completed = err == nil
	status := byte(4)
	switch {
	case err == nil:
		status = 1
	case errors.Is(err, os.ErrExist):
		status = 2
	case err.Error() == "fileIntegrity":
		status = 3
	}
	_, _ = writer.Write([]byte{status})
	return sink.completed
}

func openSharedFile(path string) (*sharedFile, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSharedFile {
		_ = file.Close()
		return nil, errors.New("fileUnavailable")
	}
	return &sharedFile{file, info.Size(), make(chan struct{}, 1)}, nil
}

func (file *sharedFile) send(stream *quic.Stream) {
	if file == nil {
		_, _ = stream.Write([]byte{0})
		return
	}
	select {
	case file.busy <- struct{}{}:
		defer func() { <-file.busy }()
	default:
		_, _ = stream.Write([]byte{0})
		return
	}
	var header [9]byte
	header[0] = 1
	binary.BigEndian.PutUint64(header[1:], uint64(file.size))
	writer := deadlineWriter{stream}
	if _, err := writer.Write(header[:]); err != nil {
		return
	}
	if err := sendFile(writer, io.NewSectionReader(file.file, 0, file.size), file.size, nil); err != nil {
		stream.CancelWrite(1)
	}
}

func sendFile(writer io.Writer, file io.Reader, size int64, transfer *fileTransfer) error {
	digest := sha256.New()
	if _, err := io.CopyN(transfer.track(io.MultiWriter(writer, digest), size), file, size); err != nil {
		return err
	}
	if err := transfer.verify(); err != nil {
		return err
	}
	_, err := writer.Write(digest.Sum(nil))
	return err
}

func receiveFile(reader io.Reader, destination string, size int64, transfer *fileTransfer) error {
	if size < 0 || size > maxSharedFile || !filepath.IsAbs(destination) {
		return errors.New("fileInvalid")
	}
	temp, err := os.CreateTemp(filepath.Dir(destination), ".linkdesk-download-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	digest := sha256.New()
	if _, err := io.CopyN(transfer.track(io.MultiWriter(temp, digest), size), reader, size); err != nil {
		return err
	}
	var received [sha256.Size]byte
	if _, err := io.ReadFull(reader, received[:]); err != nil {
		return err
	}
	if string(received[:]) != string(digest.Sum(nil)) {
		return errors.New("fileIntegrity")
	}
	if err := transfer.verify(); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return publishFile(temp.Name(), destination)
}

func downloadFile(ctx context.Context, conn *quic.Conn, destination string, transfer *fileTransfer) error {
	open, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	stream, err := conn.OpenStreamSync(open)
	if err != nil {
		return err
	}
	defer cancelFileStream(ctx, stream)()
	_ = stream.SetWriteDeadline(time.Now().Add(fileIdle))
	if _, err := stream.Write([]byte{fileRequest}); err != nil {
		return err
	}
	_ = stream.Close()
	reader := deadlineReader{stream}
	var accepted [1]byte
	if _, err := io.ReadFull(reader, accepted[:]); err != nil || accepted[0] != 1 {
		return errors.New("fileUnavailable")
	}
	var length [8]byte
	if _, err := io.ReadFull(reader, length[:]); err != nil {
		return err
	}
	return receiveFile(reader, destination, int64(binary.BigEndian.Uint64(length[:])), transfer)
}

func uploadFile(ctx context.Context, conn *quic.Conn, source, resumeDirectory string, transfer *fileTransfer) error {
	file, err := openSharedFile(source)
	if err != nil {
		return errors.New("fileSource")
	}
	defer file.file.Close()
	if id, err := uploadResumeID(source, file.file, resumeDirectory); err == nil {
		err = uploadWithResume(ctx, conn, file, id, transfer)
		if !errors.Is(err, errUploadResumeUnsupported) {
			return err
		}
	}
	open, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	stream, err := conn.OpenStreamSync(open)
	if err != nil {
		return err
	}
	defer cancelFileStream(ctx, stream)()
	writer, reader := deadlineWriter{stream}, deadlineReader{stream}
	if _, err := writer.Write([]byte{fileUpload}); err != nil {
		return err
	}
	if err := readUploadStatus(reader, true); err != nil {
		return err
	}
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(file.size))
	if _, err := writer.Write(length[:]); err != nil {
		return err
	}
	if err := sendFile(writer, file.file, file.size, transfer); err != nil {
		stream.CancelWrite(1)
		return err
	}
	_ = stream.Close()
	return readUploadStatus(reader, false)
}

func cancelFileStream(ctx context.Context, stream *quic.Stream) func() {
	stop := context.AfterFunc(ctx, func() {
		stream.CancelRead(1)
		stream.CancelWrite(1)
	})
	return func() {
		stop()
		stream.CancelRead(0)
		_ = stream.Close()
	}
}

func readUploadStatus(reader io.Reader, authorization bool) error {
	var code [1]byte
	_, err := io.ReadFull(reader, code[:])
	if err != nil {
		if authorization {
			return errors.New("uploadUnavailable")
		}
		return err
	}
	return uploadStatusError(code[0])
}

func uploadStatusError(code byte) error {
	switch code {
	case 1:
		return nil
	case 0:
		return errors.New("uploadUnavailable")
	case 2:
		return os.ErrExist
	case 3:
		return errors.New("fileIntegrity")
	default:
		return errors.New("fileFailed")
	}
}

type deadlineWriter struct{ stream *quic.Stream }

func (w deadlineWriter) Write(data []byte) (int, error) {
	_ = w.stream.SetWriteDeadline(time.Now().Add(fileIdle))
	return w.stream.Write(data)
}

type deadlineReader struct{ stream *quic.Stream }

func (r deadlineReader) Read(data []byte) (int, error) {
	_ = r.stream.SetReadDeadline(time.Now().Add(fileIdle))
	return r.stream.Read(data)
}

func serveFileCommands(ctx context.Context, conn *quic.Conn, commands <-chan string, emit reporter, peer [sha256.Size]byte) {
	type outcome struct {
		uploaded bool
		folder   bool
		name     string
		err      error
	}
	complete := make(chan outcome, 1)
	var active *fileTransfer
	defer func() {
		if active != nil {
			active.cancel()
			<-complete
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case line, ok := <-commands:
			if !ok {
				return
			}
			var command struct {
				Upload         string
				Download       string
				UploadFolder   string
				DownloadFolder string
				UploadFiles    *fileBatch
				Cancel         bool
			}
			_ = json.Unmarshal([]byte(line), &command)
			if command.Cancel {
				if active != nil {
					active.requestCancel()
				}
				continue
			}
			if active != nil {
				continue
			}
			fileCtx, cancel := context.WithCancel(ctx)
			active = &fileTransfer{ctx: fileCtx, cancel: cancel, emit: emit}
			go func(transfer *fileTransfer) {
				var result outcome
				var err error
				switch {
				case command.UploadFiles != nil:
					result.uploaded, result.folder = true, true
					err = uploadSelectedFiles(transfer.ctx, conn, *command.UploadFiles, transfer)
				case filepath.IsAbs(command.UploadFolder):
					result.uploaded, result.folder = true, true
					err = uploadSelectedFolder(transfer.ctx, conn, command.UploadFolder, transfer)
				case filepath.IsAbs(command.DownloadFolder):
					result.folder = true
					result.name, err = downloadSelectedFolder(transfer.ctx, conn, command.DownloadFolder, peer, transfer)
				case filepath.IsAbs(command.Upload):
					result.uploaded = true
					err = uploadFile(transfer.ctx, conn, command.Upload, "", transfer)
				case filepath.IsAbs(command.Download):
					err = resumeDownload(transfer.ctx, conn, command.Download, transfer)
				default:
					err = downloadFile(transfer.ctx, conn, line, transfer)
				}
				if err != nil && transfer.ctx.Err() != nil {
					err = transfer.ctx.Err()
				}
				result.err = err
				complete <- result
			}(active)
		case result := <-complete:
			active.cancel()
			active = nil
			uploaded, err := result.uploaded, result.err
			switch {
			case err == nil && result.folder && uploaded:
				emit("folderUploaded", "")
			case err == nil && result.folder:
				emit("folderComplete", result.name)
			case err == nil && uploaded:
				emit("fileUploaded", "")
			case err == nil:
				emit("fileComplete", "")
			case errors.Is(err, context.Canceled):
				emit("fileCancelled", "")
			case uploaded && errors.Is(err, os.ErrExist):
				emit("fileError", "uploadDestinationUsed")
			case errors.Is(err, os.ErrExist):
				emit("fileError", "fileExists")
			case errors.Is(err, errUploadResumeUnsupported):
				emit("fileError", "folderUnsupported")
			default:
				switch err.Error() {
				case "fileUnavailable", "fileIntegrity", "uploadUnavailable", "fileSource", "folderSource", "folderDestination":
					emit("fileError", err.Error())
				default:
					emit("fileError", "fileFailed")
				}
			}
		}
	}
}

type fileTransfer struct {
	ctx             context.Context
	cancel          context.CancelFunc
	emit            reporter
	mu              sync.Mutex
	committing      bool
	cancelledByUser bool
}

func (transfer *fileTransfer) requestCancel() {
	transfer.mu.Lock()
	defer transfer.mu.Unlock()
	if !transfer.committing {
		transfer.cancelledByUser = true
		transfer.cancel()
	}
}

func (transfer *fileTransfer) discardPartial() bool {
	if transfer == nil {
		return false
	}
	transfer.mu.Lock()
	defer transfer.mu.Unlock()
	return transfer.cancelledByUser
}

func (transfer *fileTransfer) verify() error {
	if transfer == nil {
		return nil
	}
	transfer.mu.Lock()
	defer transfer.mu.Unlock()
	if err := transfer.ctx.Err(); err != nil {
		return err
	}
	transfer.committing = true
	transfer.emit("fileVerifying", "")
	return nil
}

func (transfer *fileTransfer) track(writer io.Writer, total int64) io.Writer {
	return transfer.trackFrom(writer, 0, total)
}

func (transfer *fileTransfer) trackFrom(writer io.Writer, offset, total int64) io.Writer {
	if transfer == nil || total <= 0 {
		return writer
	}
	percent := offset * 100 / total
	transfer.emit("fileProgress", strconv.FormatInt(percent, 10))
	return &fileProgressWriter{writer: writer, transfer: transfer, total: total, written: offset,
		lastPercent: percent, lastAt: time.Now()}
}

type fileProgressWriter struct {
	writer      io.Writer
	transfer    *fileTransfer
	total       int64
	written     int64
	lastPercent int64
	lastAt      time.Time
}

func (w *fileProgressWriter) Write(data []byte) (int, error) {
	if err := w.transfer.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := w.writer.Write(data)
	w.written += int64(n)
	pct := w.written * 100 / w.total
	if pct > w.lastPercent && (pct == 100 || time.Since(w.lastAt) >= 250*time.Millisecond) {
		w.transfer.emit("fileProgress", strconv.FormatInt(pct, 10))
		w.lastAt = time.Now()
		w.lastPercent = pct
	}
	return n, err
}

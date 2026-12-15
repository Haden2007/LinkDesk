package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/quic-go/quic-go"
)

const fileResume byte = 18

func (file *sharedFile) resume(stream *quic.Stream) {
	writer := deadlineWriter{stream}
	if file == nil {
		_, _ = writer.Write([]byte{0})
		return
	}
	select {
	case file.busy <- struct{}{}:
		defer func() { <-file.busy }()
	default:
		_, _ = writer.Write([]byte{0})
		return
	}
	var request [8 + sha256.Size]byte
	if _, err := io.ReadFull(deadlineReader{stream}, request[:]); err != nil {
		return
	}
	offset := int64(binary.BigEndian.Uint64(request[:8]))
	digest := sha256.New()
	if offset > 0 && offset <= file.size {
		match := hashFilePrefix(stream.Context(), file.file, digest, offset) == nil &&
			bytes.Equal(digest.Sum(nil), request[8:])
		if !match {
			offset = 0
		}
	} else {
		offset = 0
	}
	if offset == 0 {
		digest.Reset()
	}
	var header [17]byte
	header[0] = 1
	binary.BigEndian.PutUint64(header[1:9], uint64(file.size))
	binary.BigEndian.PutUint64(header[9:], uint64(offset))
	if _, err := writer.Write(header[:]); err != nil {
		return
	}
	remainder := file.size - offset
	if _, err := io.CopyN(io.MultiWriter(writer, digest), io.NewSectionReader(file.file, offset, remainder), remainder); err != nil {
		stream.CancelWrite(1)
		return
	}
	_, _ = writer.Write(digest.Sum(nil))
}

func resumeDownload(ctx context.Context, conn *quic.Conn, destination string, transfer *fileTransfer) error {
	cache, err := os.UserCacheDir()
	if err != nil {
		return downloadFile(ctx, conn, destination, transfer)
	}
	return resumeDownloadAt(ctx, conn, destination, filepath.Join(cache, "LinkDesk", "downloads"), transfer)
}

func resumeDownloadAt(ctx context.Context, conn *quic.Conn, destination, cache string, transfer *fileTransfer) error {
	key := filepath.Clean(destination)
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	sum := sha256.Sum256([]byte(key))
	return resumeDownloadPart(ctx, conn, destination, filepath.Join(cache, hex.EncodeToString(sum[:])+".part"), transfer)
}

func resumeDownloadPart(ctx context.Context, conn *quic.Conn, destination, partPath string, transfer *fileTransfer) error {
	return resumeSharedPart(ctx, conn, destination, partPath, transfer, fileResume)
}

func resumeSharedPart(ctx context.Context, conn *quic.Conn, destination, partPath string, transfer *fileTransfer, selector byte) error {
	if !filepath.IsAbs(destination) || !filepath.IsAbs(partPath) || filepath.Clean(destination) == filepath.Clean(partPath) {
		return errors.New("fileInvalid")
	}
	if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return os.ErrExist
		}
		return err
	}
	var fallback func() error
	if selector == fileResume {
		fallback = func() error { return downloadFile(ctx, conn, destination, transfer) }
	}
	return receiveSharedPart(ctx, conn, partPath, transfer, selector, fallback,
		func(part *os.File, size int64, digest []byte) error {
			return publishCachedFile(part, destination, size, digest)
		})
}

func receiveSharedPart(ctx context.Context, conn *quic.Conn, partPath string, transfer *fileTransfer, selector byte,
	fallback func() error, finalize func(*os.File, int64, []byte) error) error {
	if err := os.MkdirAll(filepath.Dir(partPath), 0700); err != nil {
		return err
	}
	if info, err := os.Lstat(partPath); err == nil && !info.Mode().IsRegular() {
		return errors.New("fileInvalid")
	}
	part, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	discard := false
	defer func() {
		_ = part.Close()
		if discard || transfer.discardPartial() {
			_ = os.Remove(partPath)
		}
	}()
	info, err := part.Stat()
	if err != nil {
		return err
	}
	offset := info.Size()
	if !info.Mode().IsRegular() || offset > maxSharedFile {
		return errors.New("fileInvalid")
	}
	digest := sha256.New()
	if err := hashFilePrefix(ctx, part, digest, offset); err != nil {
		return err
	}
	open, stop := context.WithTimeout(ctx, 6*time.Second)
	stream, err := conn.OpenStreamSync(open)
	stop()
	if err != nil {
		return err
	}
	defer cancelFileStream(ctx, stream)()
	var request [1 + 8 + sha256.Size]byte
	request[0] = selector
	binary.BigEndian.PutUint64(request[1:], uint64(offset))
	copy(request[9:], digest.Sum(nil))
	writer := deadlineWriter{stream}
	if _, err := writer.Write(request[:]); err != nil {
		return err
	}
	_ = stream.Close()
	var accepted [1]byte
	_ = stream.SetReadDeadline(time.Now().Add(3 * time.Minute))
	if _, err := io.ReadFull(stream, accepted[:]); err != nil {
		if errors.Is(err, io.EOF) {
			if fallback == nil {
				return errors.New("fileUnavailable")
			}
			err = fallback()
			discard = err == nil
		}
		return err
	}
	if accepted[0] != 1 {
		return errors.New("fileUnavailable")
	}
	var header [16]byte
	reader := deadlineReader{stream}
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return err
	}
	size := int64(binary.BigEndian.Uint64(header[:8]))
	agreed := int64(binary.BigEndian.Uint64(header[8:]))
	if size < 0 || size > maxSharedFile || agreed > size || (agreed != 0 && agreed != offset) {
		return errors.New("fileInvalid")
	}
	if agreed == 0 {
		if err := part.Truncate(0); err != nil {
			return err
		}
		digest.Reset()
	}
	if _, err := part.Seek(agreed, io.SeekStart); err != nil {
		return err
	}
	if _, err := io.CopyN(transfer.trackFrom(io.MultiWriter(part, digest), agreed, size), reader, size-agreed); err != nil {
		return err
	}
	var received [sha256.Size]byte
	if _, err := io.ReadFull(reader, received[:]); err != nil {
		return err
	}
	if !bytes.Equal(received[:], digest.Sum(nil)) {
		discard = true
		return errors.New("fileIntegrity")
	}
	if err := transfer.verify(); err != nil {
		return err
	}
	if err := finalize(part, size, received[:]); err != nil {
		discard = err.Error() == "fileIntegrity" || errors.Is(err, errInvalidFolder)
		return err
	}
	discard = true
	return nil
}

func hashFilePrefix(ctx context.Context, file io.ReaderAt, digest hash.Hash, length int64) error {
	_, err := io.CopyN(digest, contextReader{ctx, io.NewSectionReader(file, 0, length)}, length)
	return err
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(data)
}

func publishCachedFile(part io.ReaderAt, destination string, size int64, expected []byte) error {
	output, err := os.CreateTemp(filepath.Dir(destination), ".linkdesk-download-*")
	if err != nil {
		return err
	}
	defer os.Remove(output.Name())
	defer output.Close()
	digest := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(output, digest), io.NewSectionReader(part, 0, size), size); err != nil {
		return err
	}
	if !bytes.Equal(expected, digest.Sum(nil)) {
		return errors.New("fileIntegrity")
	}
	if err := output.Sync(); err != nil {
		return err
	}
	if err := output.Close(); err != nil {
		return err
	}
	return publishFile(output.Name(), destination)
}

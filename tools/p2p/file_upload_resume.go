package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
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

const (
	fileUploadResume byte = 19
	uploadMetaSize        = 8 + sha256.Size
	uploadCancelCode      = quic.StreamErrorCode(19)
	uploadHashWait        = 3 * time.Minute
)

var errUploadResumeUnsupported = errors.New("upload resume not supported")

func uploadPathKey(path string) string {
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return path
}

// The receiver can recognize a retry without learning the sender's local path
// or being able to guess the identity of a file whose transfer it didn't see.
func uploadResumeID(path string, file *os.File, directory string) ([sha256.Size]byte, error) {
	var id [sha256.Size]byte
	info, err := file.Stat()
	if err != nil {
		return id, err
	}
	if directory == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return id, err
		}
		directory = filepath.Join(cache, "LinkDesk")
	}
	key, err := uploadKey(directory)
	if err != nil {
		return id, err
	}
	digest := hmac.New(sha256.New, key)
	var version [16]byte
	binary.BigEndian.PutUint64(version[:8], uint64(info.Size()))
	binary.BigEndian.PutUint64(version[8:], uint64(info.ModTime().UnixNano()))
	_, _ = digest.Write(version[:])
	_, _ = io.WriteString(digest, uploadPathKey(path))
	copy(id[:], digest.Sum(nil))
	return id, nil
}

func uploadKey(directory string) ([]byte, error) {
	path := filepath.Join(directory, "upload-resume.key")
	readKey := func() ([]byte, error) {
		file, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		key, err := io.ReadAll(io.LimitReader(file, sha256.Size+1))
		if err == nil && len(key) != sha256.Size {
			err = errors.New("invalid upload key")
		}
		return key, err
	}
	key, err := readKey()
	if !errors.Is(err, os.ErrNotExist) {
		return key, err
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	temp, err := os.CreateTemp(directory, ".upload-key-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	key = make([]byte, sha256.Size)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if _, err := temp.Write(key); err != nil {
		return nil, err
	}
	if err := temp.Sync(); err != nil {
		return nil, err
	}
	if err := temp.Close(); err != nil {
		return nil, err
	}
	if err := publishFile(temp.Name(), path); err != nil {
		return readKey()
	}
	return key, nil
}

func uploadWithResume(ctx context.Context, conn *quic.Conn, file *sharedFile, id [sha256.Size]byte, transfer *fileTransfer) (result error) {
	return uploadResumable(ctx, conn, file, id, transfer, fileUploadResume)
}

func uploadResumable(ctx context.Context, conn *quic.Conn, file *sharedFile, id [sha256.Size]byte,
	transfer *fileTransfer, selector byte) (result error) {
	open, stop := context.WithTimeout(ctx, 6*time.Second)
	stream, err := conn.OpenStreamSync(open)
	stop()
	if err != nil {
		return err
	}
	reset := func() {
		code := quic.StreamErrorCode(1)
		if transfer.discardPartial() {
			code = uploadCancelCode
		}
		stream.CancelWrite(code)
		stream.CancelRead(code)
	}
	stopReset := context.AfterFunc(ctx, reset)
	defer func() {
		stopReset()
		if result != nil {
			reset()
		} else {
			stream.CancelRead(0)
		}
		_ = stream.Close()
	}()
	writer, reader := deadlineWriter{stream}, deadlineReader{stream}
	if _, err := writer.Write([]byte{selector}); err != nil {
		return err
	}
	var status [1]byte
	if _, err := io.ReadFull(reader, status[:]); err != nil {
		if errors.Is(err, io.EOF) && ctx.Err() == nil {
			return errUploadResumeUnsupported
		}
		return err
	}
	if err := uploadStatusError(status[0]); err != nil {
		return err
	}
	var meta [uploadMetaSize]byte
	binary.BigEndian.PutUint64(meta[:8], uint64(file.size))
	copy(meta[8:], id[:])
	if _, err := writer.Write(meta[:]); err != nil {
		return err
	}
	_ = stream.SetReadDeadline(time.Now().Add(uploadHashWait))
	if err := readUploadStatus(stream, false); err != nil {
		return err
	}
	var proposal [uploadMetaSize]byte
	if _, err := io.ReadFull(reader, proposal[:]); err != nil {
		return err
	}
	offset := int64(binary.BigEndian.Uint64(proposal[:8]))
	if offset < 0 || offset > file.size {
		return errors.New("fileInvalid")
	}
	digest := sha256.New()
	accept := byte(1)
	if err := hashFilePrefix(ctx, file.file, digest, offset); err != nil {
		return err
	}
	if !bytes.Equal(digest.Sum(nil), proposal[8:]) {
		offset, accept = 0, 0
		digest.Reset()
	}
	if _, err := writer.Write([]byte{accept}); err != nil {
		return err
	}
	if err := readUploadStatus(reader, false); err != nil {
		return err
	}
	remaining := file.size - offset
	if _, err := io.CopyN(transfer.trackFrom(io.MultiWriter(writer, digest), offset, file.size),
		io.NewSectionReader(file.file, offset, remaining), remaining); err != nil {
		return err
	}
	if err := transfer.verify(); err != nil {
		return err
	}
	if _, err := writer.Write(digest.Sum(nil)); err != nil {
		return err
	}
	if err := stream.Close(); err != nil {
		return err
	}
	_ = stream.SetReadDeadline(time.Now().Add(uploadHashWait))
	return readUploadStatus(stream, false)
}

func (sink *uploadSink) receiveResumable(stream *quic.Stream, resumed func(int64)) bool {
	writer := deadlineWriter{stream}
	if sink == nil || !sink.mu.TryLock() {
		_, _ = writer.Write([]byte{0})
		return false
	}
	defer sink.mu.Unlock()
	if sink.permission != nil {
		stop := context.AfterFunc(sink.permission, func() {
			stream.CancelRead(uploadCancelCode)
			stream.CancelWrite(uploadCancelCode)
		})
		defer stop()
	}
	if _, err := writer.Write([]byte{1}); err != nil {
		return false
	}
	var meta [uploadMetaSize]byte
	if _, err := io.ReadFull(deadlineReader{stream}, meta[:]); err != nil {
		return false
	}
	size := int64(binary.BigEndian.Uint64(meta[:8]))
	if size < 0 || size > maxSharedFile || !filepath.IsAbs(sink.destination) {
		_, _ = writer.Write([]byte{4})
		return false
	}
	err := sink.receiveUploadBody(stream, meta, size, resumed)
	status := byte(4)
	switch {
	case err == nil:
		sink.completed = true
		status = 1
	case errors.Is(err, os.ErrExist):
		status = 2
	case err.Error() == "fileIntegrity":
		status = 3
	}
	_, _ = writer.Write([]byte{status})
	return err == nil
}

func (sink *uploadSink) receiveUploadBody(stream *quic.Stream, meta [uploadMetaSize]byte, size int64, resumed func(int64)) error {
	if sink.receipt != nil {
		return sink.receipt.confirm(stream, meta, size)
	}
	cache := sink.resumeCache
	if cache == "" {
		userCache, err := os.UserCacheDir()
		if err != nil {
			return err
		}
		cache = filepath.Join(userCache, "LinkDesk", "uploads")
	}
	if err := os.MkdirAll(cache, 0700); err != nil {
		return err
	}
	root, err := os.OpenRoot(cache)
	if err != nil {
		return err
	}
	defer root.Close()
	cacheKey := uploadPathKey(sink.destination)
	if sink.folder != nil {
		cacheKey = "folder\n" + cacheKey
	}
	key := sha256.Sum256([]byte(cacheKey))
	name := hex.EncodeToString(key[:])
	lock, err := root.OpenFile(name+".lock", os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	unlock, err := lockUploadCache(lock)
	if err != nil {
		return err
	}
	defer unlock()

	partName := name + ".part"
	part, err := root.OpenFile(partName, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	discard := false
	defer func() {
		_ = part.Close()
		if discard || (sink.permission != nil && sink.permission.Err() != nil) {
			_ = root.Remove(partName)
		}
	}()
	var saved [uploadMetaSize]byte
	_, metaErr := part.ReadAt(saved[:], 0)
	matching := metaErr == nil && saved == meta
	if sink.folder == nil {
		if info, err := os.Lstat(sink.destination); err == nil {
			if !matching || !info.Mode().IsRegular() || info.Size() != size {
				return os.ErrExist
			}
			return verifyPublishedUpload(stream, sink.destination, size)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	info, err := part.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("fileInvalid")
	}
	offset := info.Size() - uploadMetaSize
	if !matching || offset < 0 || offset > size {
		offset = 0
		if err := part.Truncate(0); err != nil {
			return err
		}
		if _, err := part.WriteAt(meta[:], 0); err != nil {
			return err
		}
	}
	contents := io.NewSectionReader(part, uploadMetaSize, size)
	digest := sha256.New()
	if err := hashFilePrefix(stream.Context(), contents, digest, offset); err != nil {
		discard = cancelledUpload(context.Cause(stream.Context()))
		return err
	}
	reader := deadlineReader{stream}
	accept, err := proposeUploadPrefix(stream, digest, offset)
	if err != nil {
		discard = cancelledUpload(err)
		return err
	}
	if !accept {
		offset = 0
		digest.Reset()
		if err := part.Truncate(uploadMetaSize); err != nil {
			return err
		}
	}
	if _, err := part.Seek(uploadMetaSize+offset, io.SeekStart); err != nil {
		return err
	}
	if _, err := (deadlineWriter{stream}).Write([]byte{1}); err != nil {
		discard = cancelledUpload(err)
		return err
	}
	if offset > 0 {
		resumed(offset)
	}
	if _, err := io.CopyN(io.MultiWriter(part, digest), reader, size-offset); err != nil {
		discard = cancelledUpload(err)
		return err
	}
	if err := verifyUploadDigest(reader, digest); err != nil {
		discard = cancelledUpload(err) || err.Error() == "fileIntegrity"
		return err
	}
	if sink.folder == nil {
		if err := publishCachedFile(contents, sink.destination, size, digest.Sum(nil)); err != nil {
			return err
		}
	} else {
		if err := sink.folder.save(sink, contents, size); err != nil {
			discard = true
			return err
		}
		sink.receipt = &folderReceipt{meta: meta, digest: digest}
		discard = true
		return nil
	}
	// Keep the small transfer receipt in case the connection drops before the
	// peer receives the final acknowledgement. Never keep a second full copy.
	_ = part.Truncate(uploadMetaSize)
	return nil
}

func proposeUploadPrefix(stream *quic.Stream, digest hash.Hash, offset int64) (bool, error) {
	var reply [1 + uploadMetaSize]byte
	reply[0] = 1
	binary.BigEndian.PutUint64(reply[1:9], uint64(offset))
	copy(reply[9:], digest.Sum(nil))
	if _, err := (deadlineWriter{stream}).Write(reply[:]); err != nil {
		return false, err
	}
	var choice [1]byte
	_ = stream.SetReadDeadline(time.Now().Add(uploadHashWait))
	if _, err := io.ReadFull(stream, choice[:]); err != nil {
		return false, err
	}
	if choice[0] > 1 {
		return false, errors.New("fileInvalid")
	}
	return choice[0] == 1, nil
}

func verifyPublishedUpload(stream *quic.Stream, destination string, size int64) error {
	file, err := os.Open(destination)
	if err != nil {
		return err
	}
	defer file.Close()
	digest := sha256.New()
	if err := hashFilePrefix(stream.Context(), file, digest, size); err != nil {
		return err
	}
	accept, err := proposeUploadPrefix(stream, digest, size)
	if err != nil {
		return err
	}
	if !accept {
		return os.ErrExist
	}
	if _, err := (deadlineWriter{stream}).Write([]byte{1}); err != nil {
		return err
	}
	return verifyUploadDigest(deadlineReader{stream}, digest)
}

func verifyUploadDigest(reader io.Reader, digest hash.Hash) error {
	var received [sha256.Size]byte
	if _, err := io.ReadFull(reader, received[:]); err != nil {
		return err
	}
	if !bytes.Equal(received[:], digest.Sum(nil)) {
		return errors.New("fileIntegrity")
	}
	var extra [1]byte
	if _, err := io.ReadFull(reader, extra[:]); !errors.Is(err, io.EOF) {
		if err != nil {
			return err
		}
		return errors.New("fileInvalid")
	}
	return nil
}

func cancelledUpload(err error) bool {
	var reset *quic.StreamError
	return errors.As(err, &reset) && reset.Remote && reset.ErrorCode == uploadCancelCode
}

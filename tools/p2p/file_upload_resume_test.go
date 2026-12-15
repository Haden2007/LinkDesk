package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

func TestResumableUploadChecksPrefixAndAcknowledgesRetry(t *testing.T) {
	content := bytes.Repeat([]byte("upload a verified prefix\n"), 16000)
	for _, corrupt := range []bool{false, true} {
		name := "continue"
		if corrupt {
			name = "restart after changed prefix"
		}
		t.Run(name, func(t *testing.T) {
			ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
			defer stop()
			root, cache, senderCache := t.TempDir(), t.TempDir(), t.TempDir()
			source, destination := filepath.Join(root, "source.dat"), filepath.Join(root, "received.dat")
			if err := os.WriteFile(source, content, 0600); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(source)
			if err != nil {
				t.Fatal(err)
			}
			id, err := uploadResumeID(source, file, senderCache)
			_ = file.Close()
			if err != nil {
				t.Fatal(err)
			}
			connect := func() *quic.Conn {
				sink := &uploadSink{destination: destination, resumeCache: cache}
				return resumeTestLink(t, ctx, func(stream *quic.Stream) {
					handleHostStream(ctx, stream, filePermissions{uploads: sink}, func(string, string) {})
				})
			}

			conn := connect()
			stream := beginUploadOnWire(t, ctx, conn, int64(len(content)), id)
			prefix := content[:len(content)*40/100]
			if _, err := stream.Write(prefix); err != nil {
				t.Fatal(err)
			}
			if err := stream.Close(); err != nil {
				t.Fatal(err)
			}
			if err := readUploadStatus(stream, false); err == nil {
				t.Fatal("interrupted upload unexpectedly succeeded")
			}
			_ = conn.CloseWithError(0, "interrupted")
			if _, err := os.Stat(destination); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("partial upload was published: %v", err)
			}
			parts, err := filepath.Glob(filepath.Join(cache, "*.part"))
			if err != nil || len(parts) != 1 {
				t.Fatalf("missing partial upload: %v", err)
			}
			staged, err := os.ReadFile(parts[0])
			if err != nil || len(staged) != uploadMetaSize+len(prefix) || !bytes.Equal(staged[uploadMetaSize:], prefix) {
				t.Fatalf("incorrect cached upload prefix: %v", err)
			}
			if corrupt {
				staged[uploadMetaSize] ^= 1
				if err := os.WriteFile(parts[0], staged, 0600); err != nil {
					t.Fatal(err)
				}
			}

			var progress string
			transfer := &fileTransfer{ctx: ctx, emit: func(state, value string) {
				if progress == "" && state == "fileProgress" {
					progress = value
				}
			}}
			fresh := connect()
			if err := uploadFile(ctx, fresh, source, senderCache, transfer); err != nil {
				t.Fatal(err)
			}
			_ = fresh.CloseWithError(0, "")
			want := "40"
			if corrupt {
				want = "0"
			}
			if progress != want {
				t.Fatalf("first upload progress was %q, want %q", progress, want)
			}
			output, err := os.ReadFile(destination)
			if err != nil || !bytes.Equal(output, content) {
				t.Fatalf("incorrect final upload: %v", err)
			}
			if info, err := os.Stat(parts[0]); err != nil || info.Size() != uploadMetaSize {
				t.Fatalf("the host did not leave only a small completion receipt: %v", err)
			}

			last := connect()
			defer last.CloseWithError(0, "")
			if err := uploadFile(ctx, last, source, senderCache, nil); err != nil {
				t.Fatalf("could not acknowledge an already delivered file: %v", err)
			}
			if err := os.WriteFile(source, content[:7], 0600); err != nil {
				t.Fatal(err)
			}
			if err := uploadFile(ctx, last, source, senderCache, nil); !errors.Is(err, os.ErrExist) {
				t.Fatalf("a different source could use an occupied destination: %v", err)
			}
		})
	}
}

func TestUploadResumeCancelDiscardsPartial(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	cache := t.TempDir()
	destination := filepath.Join(t.TempDir(), "cancelled.dat")
	sink := &uploadSink{destination: destination, resumeCache: cache}
	conn := resumeTestLink(t, ctx, func(stream *quic.Stream) {
		handleHostStream(ctx, stream, filePermissions{uploads: sink}, func(string, string) {})
	})
	defer conn.CloseWithError(0, "")
	stream := beginUploadOnWire(t, ctx, conn, 1024, [sha256.Size]byte{5})
	if _, err := stream.Write(make([]byte, 250)); err != nil {
		t.Fatal(err)
	}
	stream.CancelWrite(uploadCancelCode)
	if err := readUploadStatus(stream, false); err == nil {
		t.Fatal("cancelled upload unexpectedly succeeded")
	}
	parts, err := filepath.Glob(filepath.Join(cache, "*.part"))
	if err != nil || len(parts) != 0 {
		t.Fatalf("explicit cancellation left partial upload data: %v", err)
	}
}

func TestUploadResumeFallsBackToOlderReceiver(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	root := t.TempDir()
	source, destination := filepath.Join(root, "source"), filepath.Join(root, "old-receiver")
	content := []byte("working old upload protocol")
	if err := os.WriteFile(source, content, 0600); err != nil {
		t.Fatal(err)
	}
	sink := &uploadSink{destination: destination}
	conn := resumeTestLink(t, ctx, func(stream *quic.Stream) {
		defer stream.CancelRead(0)
		defer stream.Close()
		var command [1]byte
		if _, err := io.ReadFull(stream, command[:]); err == nil && command[0] == fileUpload {
			sink.receive(stream)
		}
	})
	defer conn.CloseWithError(0, "")
	if err := uploadFile(ctx, conn, source, t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(destination)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("legacy receiver did not obtain the transfer: %v", err)
	}
}

func beginUploadOnWire(t *testing.T, ctx context.Context, conn *quic.Conn, size int64, id [sha256.Size]byte) *quic.Stream {
	t.Helper()
	stream, err := conn.OpenStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Write([]byte{fileUploadResume}); err != nil {
		t.Fatal(err)
	}
	if err := readUploadStatus(stream, false); err != nil {
		t.Fatal(err)
	}
	var meta [uploadMetaSize]byte
	binary.BigEndian.PutUint64(meta[:8], uint64(size))
	copy(meta[8:], id[:])
	if _, err := stream.Write(meta[:]); err != nil {
		t.Fatal(err)
	}
	if err := readUploadStatus(stream, false); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(stream, meta[:]); err != nil || binary.BigEndian.Uint64(meta[:8]) != 0 {
		t.Fatalf("unexpected upload resume point: %v", err)
	}
	if _, err := stream.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := readUploadStatus(stream, false); err != nil {
		t.Fatal(err)
	}
	return stream
}

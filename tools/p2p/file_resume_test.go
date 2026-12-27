package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

func TestResumeDownloadAcrossConnections(t *testing.T) {
	content := bytes.Repeat([]byte("LinkDesk resumable transfer\n"), 10000)
	for _, test := range []struct {
		name         string
		corrupt      bool
		newStagePath bool
	}{
		{name: "same destination"},
		{name: "cached prefix changed", corrupt: true},
		{name: "new mobile staging file", newStagePath: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
			defer stop()
			dir, cache := t.TempDir(), t.TempDir()
			dest := filepath.Join(dir, "received.txt")
			download := func(conn *quic.Conn, name string, transfer *fileTransfer) error {
				if test.newStagePath {
					return resumeDownloadPart(ctx, conn, name, filepath.Join(cache, "paired-host.part"), transfer)
				}
				return resumeDownloadAt(ctx, conn, name, cache, transfer)
			}
			source := filepath.Join(dir, "source.txt")
			if err := os.WriteFile(source, content, 0600); err != nil {
				t.Fatal(err)
			}
			share, err := openSharedFile(source)
			if err != nil {
				t.Fatal(err)
			}
			defer share.file.Close()

			prefix := len(content) * 40 / 100
			conn := resumeTestLink(t, ctx, func(stream *quic.Stream) {
				defer stream.Close()
				var request [1 + 8 + sha256.Size]byte
				if _, err := io.ReadFull(stream, request[:]); err != nil {
					t.Error(err)
					return
				}
				var header [17]byte
				header[0] = 1
				binary.BigEndian.PutUint64(header[1:], uint64(len(content)))
				_, _ = stream.Write(header[:])
				_, _ = stream.Write(content[:prefix])
			})
			if err := download(conn, dest, nil); err == nil {
				t.Fatal("interrupted download unexpectedly succeeded")
			}
			_ = conn.CloseWithError(0, "")
			if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("partial file published: %v", err)
			}
			parts, err := os.ReadDir(cache)
			if err != nil || len(parts) != 1 {
				t.Fatalf("expected one saved partial file: %v", err)
			}
			part := filepath.Join(cache, parts[0].Name())
			actual, err := os.ReadFile(part)
			if err != nil || !bytes.Equal(actual, content[:prefix]) {
				t.Fatalf("partial download did not persist: %v", err)
			}
			if test.corrupt {
				actual[0] ^= 1
				if err := os.WriteFile(part, actual, 0600); err != nil {
					t.Fatal(err)
				}
			}
			fresh := resumeTestLink(t, ctx, func(stream *quic.Stream) {
				handleHostStream(ctx, stream, filePermissions{shared: share}, func(string, string) {})
			})
			defer fresh.CloseWithError(0, "")
			transfer := &fileTransfer{ctx: ctx, emit: func(state, value string) {}}
			var initial string
			transfer.emit = func(state, value string) {
				if initial == "" && state == "fileProgress" {
					initial = value
				}
			}
			if test.newStagePath {
				dest = filepath.Join(dir, "received-after-restart.txt")
			}
			if err := download(fresh, dest, transfer); err != nil {
				t.Fatal(err)
			}
			expect := "40"
			if test.corrupt {
				expect = "0"
			}
			if initial != expect {
				t.Fatalf("first progress %q; want %q", initial, expect)
			}
			got, err := os.ReadFile(dest)
			if err != nil || !bytes.Equal(got, content) {
				t.Fatalf("final download is different: %v", err)
			}
			if files, err := os.ReadDir(cache); err != nil || len(files) != 0 {
				t.Fatalf("completed download left cached data: %v", err)
			}
		})
	}
}

func TestResumeFallsBackToOlderHost(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	dir, cache := t.TempDir(), t.TempDir()
	content := []byte("previous LinkDesk host")
	source := filepath.Join(dir, "source.txt")
	if err := os.WriteFile(source, content, 0600); err != nil {
		t.Fatal(err)
	}
	share, err := openSharedFile(source)
	if err != nil {
		t.Fatal(err)
	}
	defer share.file.Close()
	conn := resumeTestLink(t, ctx, func(stream *quic.Stream) {
		defer stream.CancelRead(0)
		defer stream.Close()
		var request [1]byte
		if _, err := io.ReadFull(stream, request[:]); err == nil && request[0] == fileRequest {
			share.send(stream)
		}
	})
	defer conn.CloseWithError(0, "")
	dest := filepath.Join(dir, "destination.txt")
	if err := resumeDownloadAt(ctx, conn, dest, cache, nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("fallback did not download the existing file: %v", err)
	}
}

func resumeTestLink(t *testing.T, ctx context.Context, handler func(*quic.Stream)) *quic.Conn {
	return testStreamLink(t, ctx, func(_ *quic.Conn, s *quic.Stream) { handler(s) })
}

func testStreamLink(t *testing.T, ctx context.Context, handler func(*quic.Conn, *quic.Stream)) *quic.Conn {
	t.Helper()
	cert, pin, err := certificate()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert}, NextProtos: []string{protocol},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		server, err := listener.Accept(ctx)
		if err != nil {
			return
		}
		defer server.CloseWithError(0, "")
		for {
			stream, err := server.AcceptStream(ctx)
			if err != nil {
				return
			}
			handler(server, stream)
		}
	}()
	conn, err := quic.DialAddr(ctx, listener.Addr().String(), &tls.Config{
		NextProtos: []string{protocol}, InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if sha256.Sum256(state.PeerCertificates[0].Raw) != pin {
				return errors.New("unexpected test peer certificate")
			}
			return nil
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

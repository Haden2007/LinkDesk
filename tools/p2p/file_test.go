package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

func TestReceiveFileRejectsIntegrityMismatchAndOverwrite(t *testing.T) {
	dir := t.TempDir()
	destination := filepath.Join(dir, "received.txt")
	payload := []byte("test content")
	var wire bytes.Buffer
	if err := sendFile(&wire, bytes.NewReader(payload), int64(len(payload)), nil); err != nil {
		t.Fatal(err)
	}
	corrupted := bytes.Clone(wire.Bytes())
	corrupted[0] ^= 1
	if err := receiveFile(bytes.NewReader(corrupted), destination, int64(len(payload)), nil); err == nil ||
		err.Error() != "fileIntegrity" {
		t.Fatalf("corrupted file accepted: %v", err)
	}
	if _, err := os.Stat(destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("corrupt file published: %v", err)
	}
	if err := receiveFile(bytes.NewReader(wire.Bytes()[:len(payload)-1]), destination, int64(len(payload)), nil); err == nil {
		t.Fatal("truncated file accepted")
	}
	if err := os.WriteFile(destination, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := receiveFile(&wire, destination, int64(len(payload)), nil); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected no overwrite: %v", err)
	}
	got, err := os.ReadFile(destination)
	if err != nil || string(got) != "existing" {
		t.Fatalf("existing file changed: %v", err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("partial files left behind: %v", err)
	}
}

func TestCancelFileLeavesConnectionOpen(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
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
	defer listener.Close()
	hostDone := make(chan error, 1)
	echoReceived := make(chan struct{})
	go func() {
		hostDone <- func() error {
			conn, err := listener.Accept(ctx)
			if err != nil {
				return err
			}
			defer conn.CloseWithError(0, "")
			file, err := conn.AcceptStream(ctx)
			if err != nil {
				return err
			}
			var selector [1]byte
			if _, err := io.ReadFull(file, selector[:]); err != nil || selector[0] != fileRequest {
				return errors.New("missing file request")
			}
			// Advertise a 1024-byte file, then hold it until the controller cancels.
			if _, err := file.Write([]byte{1, 0, 0, 0, 0, 0, 0, 4, 0}); err != nil {
				return err
			}
			select {
			case <-file.Context().Done():
			case <-ctx.Done():
				return ctx.Err()
			}
			ordinary, err := conn.AcceptStream(ctx)
			if err != nil {
				return err
			}
			defer ordinary.Close()
			if _, err := io.ReadFull(ordinary, selector[:]); err != nil {
				return err
			}
			if _, err := ordinary.Write(selector[:]); err != nil {
				return err
			}
			_ = ordinary.Close()
			select {
			case <-echoReceived:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}()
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
	defer conn.CloseWithError(0, "")
	dir := t.TempDir()
	commands, reports := make(chan string, 2), make(chan event, 5)
	go serveFileCommands(ctx, conn, commands, func(state, value string) { reports <- event{state, value} }, [sha256.Size]byte{})
	commands <- filepath.Join(dir, "cancelled.txt")
	select {
	case evt := <-reports:
		if evt.State != "fileProgress" || evt.Value != "0" {
			t.Fatalf("unexpected transfer event: %+v", evt)
		}
	case <-ctx.Done():
		t.Fatal("transfer did not start")
	}
	commands <- `{"Cancel":true}`
	if evt := waitFileResult(t, ctx, reports); evt.State != "fileCancelled" {
		t.Fatalf("transfer was not cancelled: %+v", evt)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("cancelled file left data behind: %v", err)
	}
	ordinary, err := conn.OpenStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_ = ordinary.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := ordinary.Write([]byte{0x41}); err != nil {
		t.Fatal(err)
	}
	var outgoing [1]byte
	if _, err := io.ReadFull(ordinary, outgoing[:]); err != nil || outgoing[0] != 0x41 {
		t.Fatalf("other streams stopped working: %v", err)
	}
	close(echoReceived)
	if err := <-hostDone; err != nil {
		t.Fatal(err)
	}
}

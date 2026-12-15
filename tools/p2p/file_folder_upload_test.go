package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

func TestFolderUploadOnePermissionAndReceipt(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows folder receiver")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	destination := t.TempDir()
	receiver := &folderReceiver{emit: func(string, string) {}}
	source := filepath.Join(t.TempDir(), "素材")
	if err := os.MkdirAll(filepath.Join(source, "内容", "空"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "内容", "文字.txt"), []byte("LinkDesk"), 0600); err != nil {
		t.Fatal(err)
	}
	archive, err := openSharedFolder(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	defer removeFolderSnapshot(archive)
	conn := resumeTestLink(t, ctx, func(stream *quic.Stream) {
		handleHostStream(ctx, stream, filePermissions{folderUploads: receiver}, func(string, string) {})
	})
	defer conn.CloseWithError(0, "")
	senderCache := t.TempDir()
	send := func(archive *sharedFile) error {
		return uploadFolder(ctx, conn, archive.file.Name(), senderCache, nil)
	}
	if err := send(archive); err == nil || err.Error() != "uploadUnavailable" {
		t.Fatalf("expected no permission before opt-in, got %v", err)
	}
	receiver.update(ctx, destination)
	sink := receiver.authorized()
	if sink == nil {
		t.Fatal("missing folder permission")
	}
	sink.resumeCache = t.TempDir()
	if err := send(archive); err != nil {
		t.Fatal(err)
	}
	received := filepath.Join(destination, "素材", "内容")
	if bytes, err := os.ReadFile(filepath.Join(received, "文字.txt")); err != nil || string(bytes) != "LinkDesk" {
		t.Fatalf("unexpected received bytes: %s %v", bytes, err)
	}
	if empty, err := os.ReadDir(filepath.Join(received, "空")); err != nil || len(empty) != 0 {
		t.Fatalf("empty directory was not preserved: %v", err)
	}
	if err := send(archive); err != nil {
		t.Fatalf("retry could not recover the verified receipt: %v", err)
	}
	second, err := openSharedFolder(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer removeFolderSnapshot(second)
	if err := send(second); err == nil {
		t.Fatal("the one-time permission received a second folder")
	}
	receiver.update(ctx, destination)
	receiver.authorized().resumeCache = t.TempDir()
	if err := send(archive); err == nil {
		t.Fatal("a new permission replaced an existing folder")
	}
	if dirs, err := os.ReadDir(destination); err != nil || len(dirs) != 1 {
		t.Fatalf("retry left extra output directories: %v %v", dirs, err)
	}
	receiver.update(ctx, "")
	if err := send(second); err == nil || err.Error() != "uploadUnavailable" {
		t.Fatalf("expected revoked permission, got %v", err)
	}
}

func TestReceivedFolderPathValidation(t *testing.T) {
	for _, path := range []string{"", ".", "source/..", "source//child", "source/", "source/n:meta", "source/a."} {
		if validReceivedFolderPath(path) {
			t.Errorf("accepted invalid folder path %q", path)
		}
	}
	if !validReceivedFolderPath("资料/说明.txt") {
		t.Fatal("a normal Unicode path was rejected")
	}
}

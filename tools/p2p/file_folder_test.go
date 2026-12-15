package main

import (
	"archive/zip"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

func TestSharedFolderResume(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	source := filepath.Join(t.TempDir(), "音频素材")
	if err := os.MkdirAll(filepath.Join(source, "子目录", "空目录"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "子目录", "说明.txt"), []byte("LinkDesk 文件夹"), 0600); err != nil {
		t.Fatal(err)
	}
	share := &folderShare{}
	defer share.close()
	ready := make(chan string, 4)
	share.update(ctx, source, func(state, _ string) { ready <- state })
	select {
	case state := <-ready:
		if state != "folderPreparing" {
			t.Fatalf("unexpected initial state: %s", state)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case state := <-ready:
		if state != "folderReady" {
			t.Fatalf("folder preparation failed: %s", state)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	destination := filepath.Join(t.TempDir(), "folder.zip")
	part := destination + ".part"
	const prefixSize = 96
	prefix := make([]byte, prefixSize)
	if _, err := share.snapshot.file.ReadAt(prefix, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(part, prefix, 0600); err != nil {
		t.Fatal(err)
	}
	conn := resumeTestLink(t, ctx, func(stream *quic.Stream) {
		handleHostStream(ctx, stream, filePermissions{folder: share}, func(string, string) {})
	})
	defer conn.CloseWithError(0, "")
	download := func(destination string, selector byte, progress func(string, string)) error {
		return resumeSharedPart(ctx, conn, destination, part, &fileTransfer{ctx: ctx, emit: progress}, selector)
	}
	var firstProgress string
	if err := download(destination, folderResume, func(state, value string) {
		if firstProgress == "" && state == "fileProgress" {
			firstProgress = value
		}
	}); err != nil || firstProgress == "0" || firstProgress == "" {
		t.Fatalf("folder resume failed, first progress %q: %v", firstProgress, err)
	}
	archive, err := zip.OpenReader(destination)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	if len(archive.File) != 4 || archive.File[2].Name != "音频素材/子目录/空目录/" {
		t.Fatalf("folder hierarchy lost: %v", archive.File)
	}
	file, err := archive.Open("音频素材/子目录/说明.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	content, err := io.ReadAll(file)
	if err != nil || string(content) != "LinkDesk 文件夹" {
		t.Fatalf("incorrect content: %v", err)
	}
	if err := download(destination+".file", fileResume, func(string, string) {}); err == nil {
		t.Fatal("folder was exposed through the ordinary file download")
	}
	share.update(ctx, "", func(string, string) {})
	if err := download(destination+".revoked", folderResume, func(string, string) {}); err == nil {
		t.Fatal("cleared folder remained available")
	}
}

func TestSharedFolderRejectsSymbolicLinks(t *testing.T) {
	external := filepath.Join(t.TempDir(), "unshared.txt")
	if err := os.WriteFile(external, []byte("unshared"), 0600); err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	if err := os.Symlink(external, filepath.Join(source, "linked.txt")); err != nil {
		t.Skipf("symbolic links are unavailable: %v", err)
	}
	if share, err := openSharedFolder(context.Background(), source); err == nil {
		removeFolderSnapshot(share)
		t.Fatal("shared folder followed a symbolic link")
	}
}

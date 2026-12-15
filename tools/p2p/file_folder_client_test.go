package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

func TestWindowsFolderClientResumesBothDirections(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows folder publication")
	}
	cache := t.TempDir()
	t.Setenv("LocalAppData", cache)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	source := filepath.Join(t.TempDir(), "测试目录")
	if err := os.MkdirAll(filepath.Join(source, "空目录"), 0700); err != nil {
		t.Fatal(err)
	}
	example := []byte("LinkDesk 文件夹\n")
	if err := os.WriteFile(filepath.Join(source, "说明.txt"), example, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "payload.bin"), make([]byte, 512*1024), 0600); err != nil {
		t.Fatal(err)
	}
	peer := sha256.Sum256([]byte("fixed QA invitation"))
	runCommand := func(t *testing.T, conn *quic.Conn, invitation [sha256.Size]byte, command map[string]any) (event, string) {
		t.Helper()
		session, stop := context.WithCancel(ctx)
		defer stop()
		line, err := json.Marshal(command)
		if err != nil {
			t.Fatal(err)
		}
		commands := make(chan string, 1)
		reports := make(chan event, 32)
		go serveFileCommands(session, conn, commands, func(state, value string) { reports <- event{state, value} }, invitation)
		commands <- string(line)
		var progress string
		for {
			select {
			case <-ctx.Done():
				t.Fatal("folder transfer did not finish")
			case notice := <-reports:
				switch notice.State {
				case "fileProgress":
					if progress == "" {
						progress = notice.Value
					}
				case "fileError", "folderComplete", "folderUploaded":
					return notice, progress
				}
			}
		}
	}
	verify := func(t *testing.T, parent string) {
		t.Helper()
		folder := filepath.Join(parent, filepath.Base(source))
		data, err := os.ReadFile(filepath.Join(folder, "说明.txt"))
		if err != nil || string(data) != string(example) {
			t.Fatalf("folder file did not round-trip: %v", err)
		}
		if entries, err := os.ReadDir(filepath.Join(folder, "空目录")); err != nil || len(entries) != 0 {
			t.Fatalf("empty folder did not round-trip: %v", err)
		}
	}
	const offset = 128 * 1024

	t.Run("download", func(t *testing.T) {
		snapshot, err := openSharedFolder(ctx, source)
		if err != nil {
			t.Fatal(err)
		}
		defer removeFolderSnapshot(snapshot)
		parent := t.TempDir()
		command := map[string]any{"DownloadFolder": parent}
		first := resumeTestLink(t, ctx, func(stream *quic.Stream) {
			defer stream.Close()
			var request [1 + 8 + sha256.Size]byte
			if _, err := io.ReadFull(stream, request[:]); err != nil || request[0] != folderResume {
				t.Errorf("unexpected first download request: %v", err)
				return
			}
			var header [17]byte
			header[0] = 1
			binary.BigEndian.PutUint64(header[1:], uint64(snapshot.size))
			_, _ = stream.Write(header[:])
			_, _ = io.CopyN(stream, io.NewSectionReader(snapshot.file, 0, offset), offset)
		})
		if result, _ := runCommand(t, first, peer, command); result.State != "fileError" {
			t.Fatalf("interrupted transfer published a folder: %+v", result)
		}
		_ = first.CloseWithError(0, "")
		if contents, err := os.ReadDir(parent); err != nil || len(contents) != 0 {
			t.Fatalf("a partial download reached the destination: %v", err)
		}
		unrelated := resumeTestLink(t, ctx, func(stream *quic.Stream) {
			defer stream.Close()
			var request [1 + 8 + sha256.Size]byte
			if _, err := io.ReadFull(stream, request[:]); err != nil {
				t.Error(err)
				return
			}
			if binary.BigEndian.Uint64(request[1:9]) != 0 {
				t.Error("a different peer received a resume offset for the same location")
			}
			_, _ = stream.Write([]byte{0})
		})
		otherPeer := sha256.Sum256([]byte("another fixed QA invitation"))
		if result, _ := runCommand(t, unrelated, otherPeer, command); result != (event{"fileError", "fileUnavailable"}) {
			t.Fatalf("unexpected result for the peer without a share: %+v", result)
		}
		_ = unrelated.CloseWithError(0, "")
		fresh := resumeTestLink(t, ctx, func(stream *quic.Stream) {
			handleHostStream(ctx, stream, filePermissions{folder: &folderShare{snapshot: snapshot}}, func(string, string) {})
		})
		defer fresh.CloseWithError(0, "")
		result, progress := runCommand(t, fresh, peer, command)
		if result.State != "folderComplete" || progress == "0" || progress == "" {
			t.Fatalf("download did not resume: %+v, progress %s", result, progress)
		}
		verify(t, parent)
		if result, _ := runCommand(t, fresh, peer, command); result != (event{"fileError", "fileExists"}) {
			t.Fatalf("a second download tried to replace the folder: %+v", result)
		}
	})

	checkUpload := func(t *testing.T, command map[string]any, verify func(*testing.T, string)) {
		t.Helper()
		parent := t.TempDir()
		spool := t.TempDir()
		cacheKey := sha256.Sum256([]byte("folder\n" + uploadPathKey(parent)))
		part := filepath.Join(spool, hex.EncodeToString(cacheKey[:])+".part")
		first := resumeTestLink(t, ctx, func(stream *quic.Stream) {
			defer stream.Close()
			var request [1]byte
			if _, err := io.ReadFull(stream, request[:]); err != nil || request[0] != folderUploadResume {
				t.Errorf("unexpected first upload request: %v", err)
				return
			}
			_, _ = stream.Write([]byte{1})
			var meta [uploadMetaSize]byte
			if _, err := io.ReadFull(stream, meta[:]); err != nil {
				t.Error(err)
				return
			}
			if _, err := proposeUploadPrefix(stream, sha256.New(), 0); err != nil {
				t.Error(err)
				return
			}
			_, _ = stream.Write([]byte{1})
			prefix := make([]byte, offset)
			if _, err := io.ReadFull(stream, prefix); err != nil {
				t.Error(err)
				return
			}
			if err := os.WriteFile(part, append(meta[:], prefix...), 0600); err != nil {
				t.Error(err)
			}
			stream.CancelRead(1)
		})
		if result, _ := runCommand(t, first, peer, command); result.State != "fileError" {
			t.Fatalf("interrupted upload unexpectedly finished: %+v", result)
		}
		_ = first.CloseWithError(0, "")
		receiver := &folderReceiver{emit: func(string, string) {}}
		receiver.update(ctx, parent)
		receiver.authorized().resumeCache = spool
		resumed := make(chan string, 1)
		fresh := resumeTestLink(t, ctx, func(stream *quic.Stream) {
			handleHostStream(ctx, stream, filePermissions{folderUploads: receiver}, func(state, value string) {
				if state == "folderUploadResumed" {
					resumed <- value
				}
			})
		})
		defer fresh.CloseWithError(0, "")
		if result, _ := runCommand(t, fresh, peer, command); result.State != "folderUploaded" {
			t.Fatalf("upload did not complete: %+v", result)
		}
		select {
		case actual := <-resumed:
			if actual != "131072" {
				t.Fatalf("upload restarted from unexpected position: %s", actual)
			}
		case <-ctx.Done():
			t.Fatal("upload restarted instead of resuming the rebuilt snapshot")
		}
		verify(t, parent)
	}
	t.Run("upload", func(t *testing.T) {
		checkUpload(t, map[string]any{"UploadFolder": source}, verify)
	})
	t.Run("batch upload", func(t *testing.T) {
		extra := filepath.Join(t.TempDir(), "附加资料")
		if err := os.MkdirAll(filepath.Join(extra, "空目录"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(extra, "目录内.txt"), example, 0600); err != nil {
			t.Fatal(err)
		}
		batch := fileBatch{
			Name:  "测试批次",
			Files: []string{filepath.Join(source, "payload.bin"), filepath.Join(source, "说明.txt"), extra},
		}
		checkUpload(t, map[string]any{"UploadFiles": batch}, func(t *testing.T, parent string) {
			target := filepath.Join(parent, batch.Name)
			files := map[string]string{
				batch.Files[0]:                  filepath.Join(target, "payload.bin"),
				batch.Files[1]:                  filepath.Join(target, "说明.txt"),
				filepath.Join(extra, "目录内.txt"): filepath.Join(target, "附加资料", "目录内.txt"),
			}
			for original, destination := range files {
				want, err := os.ReadFile(original)
				if err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(destination)
				if err != nil || sha256.Sum256(got) != sha256.Sum256(want) {
					t.Fatalf("batch file did not round-trip: %s: %v", destination, err)
				}
			}
			if entries, err := os.ReadDir(target); err != nil || len(entries) != len(batch.Files) {
				t.Fatalf("batch contains unexpected items: %v %v", entries, err)
			}
			if empty, err := os.ReadDir(filepath.Join(target, "附加资料", "空目录")); err != nil || len(empty) != 0 {
				t.Fatalf("empty directory did not round-trip: %v %v", empty, err)
			}
		})
	})
}

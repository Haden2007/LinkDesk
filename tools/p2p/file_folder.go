package main

import (
	"archive/zip"
	"context"
	"errors"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/quic-go/quic-go"
)

const (
	folderResume     byte = 22
	maxFolderEntries      = 20000
	maxFolderDepth        = 64
)

type folderShare struct {
	mu       sync.Mutex
	workers  sync.WaitGroup
	snapshot *sharedFile
	cancel   context.CancelFunc
}

func (share *folderShare) resume(stream *quic.Stream) {
	if share == nil {
		(*sharedFile)(nil).resume(stream)
		return
	}
	share.mu.Lock()
	snapshot := share.snapshot
	share.mu.Unlock()
	snapshot.resume(stream)
}

func (share *folderShare) update(parent context.Context, directory string, emit reporter) {
	share.mu.Lock()
	if parent.Err() != nil {
		share.mu.Unlock()
		return
	}
	share.clear()
	if directory == "" {
		emit("folderCleared", "")
		share.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(parent)
	share.cancel = cancel
	share.workers.Add(1)
	emit("folderPreparing", "")
	share.mu.Unlock()
	go func() {
		defer share.workers.Done()
		defer cancel()
		snapshot, err := openSharedFolder(ctx, directory)
		share.mu.Lock()
		defer share.mu.Unlock()
		if ctx.Err() != nil {
			removeFolderSnapshot(snapshot)
			return
		}
		share.cancel = nil
		share.snapshot = snapshot
		if err != nil {
			emit("folderRejected", "")
		} else {
			emit("folderReady", "")
		}
	}()
}

func (share *folderShare) close() {
	share.mu.Lock()
	share.clear()
	share.mu.Unlock()
	share.workers.Wait()
}

func (share *folderShare) clear() {
	if share.cancel != nil {
		share.cancel()
		share.cancel = nil
	}
	removeFolderSnapshot(share.snapshot)
	share.snapshot = nil
}

func removeFolderSnapshot(snapshot *sharedFile) {
	if snapshot != nil {
		_ = snapshot.file.Close()
		_ = os.Remove(snapshot.file.Name())
	}
}

// The helper owns this snapshot until its sharing session ends.
func openSharedFolder(ctx context.Context, directory string) (*sharedFile, error) {
	return createFolderSnapshot(ctx, directory, nil)
}

func createFolderSnapshot(ctx context.Context, directory string, digest hash.Hash) (*sharedFile, error) {
	if !filepath.IsAbs(directory) {
		return nil, errors.New("folderUnavailable")
	}
	name := filepath.Base(filepath.Clean(directory))
	if name == string(filepath.Separator) {
		name = "LinkDesk-folder"
	}
	return createArchiveSnapshot(digest, func(archive *zip.Writer) error {
		entries := 0
		return appendFolderSnapshot(ctx, archive, directory, name, &entries)
	})
}

func appendFolderSnapshot(ctx context.Context, archive *zip.Writer, directory, name string, entries *int) error {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	return fs.WalkDir(root.FS(), ".", func(relative string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		(*entries)++
		entryName := path.Join(name, relative)
		if *entries > maxFolderEntries || !validReceivedFolderPath(entryName) {
			return errors.New("folderUnavailable")
		}
		if entry.IsDir() {
			_, err := archive.CreateHeader(&zip.FileHeader{Name: entryName + "/", Method: zip.Store})
			return err
		}
		if !entry.Type().IsRegular() {
			return errors.New("folderUnavailable")
		}
		file, err := root.Open(relative)
		if err != nil {
			return err
		}
		defer file.Close()
		return addFileToSnapshot(ctx, archive, entryName, file)
	})
}

func createFileBatchSnapshot(ctx context.Context, name string, sources []string, digest hash.Hash) (*sharedFile, error) {
	if strings.Contains(name, "/") || !validReceivedFolderPath(name) ||
		len(sources) < 2 || len(sources) >= maxFolderEntries {
		return nil, errors.New("folderUnavailable")
	}
	return createArchiveSnapshot(digest, func(archive *zip.Writer) error {
		if _, err := archive.CreateHeader(&zip.FileHeader{Name: name + "/", Method: zip.Store}); err != nil {
			return err
		}
		entries := 1
		seen := make(map[string]bool, len(sources))
		for _, source := range sources {
			if err := ctx.Err(); err != nil {
				return err
			}
			base := filepath.Base(source)
			key := strings.ToUpper(base)
			if !filepath.IsAbs(source) || !validReceivedFolderPath(base) || seen[key] {
				return errors.New("folderUnavailable")
			}
			seen[key] = true
			info, err := os.Stat(source)
			if err != nil {
				return err
			}
			entryName := name + "/" + base
			if info.IsDir() {
				if err := appendFolderSnapshot(ctx, archive, source, entryName, &entries); err != nil {
					return err
				}
				continue
			}
			entries++
			if entries > maxFolderEntries || !info.Mode().IsRegular() {
				return errors.New("folderUnavailable")
			}
			if err := appendSelectedFile(ctx, archive, source, entryName); err != nil {
				return err
			}
		}
		return nil
	})
}

func appendSelectedFile(ctx context.Context, archive *zip.Writer, source, entryName string) error {
	file, err := os.Open(source)
	if err != nil {
		return err
	}
	defer file.Close()
	return addFileToSnapshot(ctx, archive, entryName, file)
}

func addFileToSnapshot(ctx context.Context, archive *zip.Writer, name string, file *os.File) error {
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("folderUnavailable")
	}
	writer, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
	if err != nil {
		return err
	}
	_, err = io.CopyN(writer, contextReader{ctx, file}, info.Size())
	return err
}

func createArchiveSnapshot(digest hash.Hash, fill func(*zip.Writer) error) (*sharedFile, error) {
	temp, err := os.CreateTemp("", "LinkDesk-folder-*.zip")
	if err != nil {
		return nil, err
	}
	var output io.Writer = temp
	if digest != nil {
		output = io.MultiWriter(temp, digest)
	}
	archive := zip.NewWriter(&folderArchiveWriter{output: output, remaining: maxSharedFile})
	if err = fill(archive); err == nil {
		err = archive.Close()
	}
	var size int64
	if err == nil {
		size, err = temp.Seek(0, io.SeekCurrent)
	}
	if err != nil {
		_ = temp.Close()
		_ = os.Remove(temp.Name())
		return nil, err
	}
	return &sharedFile{file: temp, size: size, busy: make(chan struct{}, 1)}, nil
}

type folderArchiveWriter struct {
	output    io.Writer
	remaining int64
}

func (writer *folderArchiveWriter) Write(data []byte) (int, error) {
	if int64(len(data)) > writer.remaining {
		return 0, errors.New("folderTooLarge")
	}
	n, err := writer.output.Write(data)
	writer.remaining -= int64(n)
	return n, err
}

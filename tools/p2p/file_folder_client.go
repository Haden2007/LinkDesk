package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"

	"github.com/quic-go/quic-go"
)

func uploadSelectedFolder(ctx context.Context, conn *quic.Conn, source string, transfer *fileTransfer) error {
	return uploadFolderSnapshot(ctx, conn, func(digest hash.Hash) (*sharedFile, error) {
		return createFolderSnapshot(ctx, source, digest)
	}, transfer)
}

type fileBatch struct {
	Name  string
	Files []string
}

func uploadSelectedFiles(ctx context.Context, conn *quic.Conn, batch fileBatch, transfer *fileTransfer) error {
	return uploadFolderSnapshot(ctx, conn, func(digest hash.Hash) (*sharedFile, error) {
		return createFileBatchSnapshot(ctx, batch.Name, batch.Files, digest)
	}, transfer)
}

func uploadFolderSnapshot(ctx context.Context, conn *quic.Conn, create func(hash.Hash) (*sharedFile, error),
	transfer *fileTransfer) error {
	transfer.emit("folderTransferPreparing", "")
	digest := sha256.New()
	snapshot, err := create(digest)
	if err != nil {
		return errors.New("folderSource")
	}
	defer removeFolderSnapshot(snapshot)

	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	key, err := uploadKey(filepath.Join(cache, "LinkDesk"))
	if err != nil {
		return err
	}
	// Rebuilding the same directory must reproduce its resume identity without
	// sending the source path or retaining a second copy on this computer.
	mac := hmac.New(sha256.New, key)
	_, _ = io.WriteString(mac, "LinkDesk Windows folder upload\x00")
	_, _ = mac.Write(digest.Sum(nil))
	var id [sha256.Size]byte
	copy(id[:], mac.Sum(nil))
	return uploadResumable(ctx, conn, snapshot, id, transfer, folderUploadResume)
}

func downloadSelectedFolder(ctx context.Context, conn *quic.Conn, destination string, peer [sha256.Size]byte,
	transfer *fileTransfer) (string, error) {
	if info, err := os.Stat(destination); err != nil || !info.IsDir() {
		return "", errors.New("folderDestination")
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	cache = filepath.Join(cache, "LinkDesk", "downloads", "folders")
	if err := os.MkdirAll(cache, 0700); err != nil {
		return "", err
	}
	digest := sha256.New()
	_, _ = digest.Write(peer[:])
	_, _ = io.WriteString(digest, uploadPathKey(destination))
	stem := filepath.Join(cache, hex.EncodeToString(digest.Sum(nil)))
	lock, err := os.OpenFile(stem+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	unlock, err := lockUploadCache(lock)
	if err != nil {
		return "", err
	}
	defer unlock()

	var name string
	err = receiveSharedPart(ctx, conn, stem+".part", transfer, folderResume, nil,
		func(part *os.File, size int64, _ []byte) error {
			stage, folder, err := stageReceivedFolder(ctx, part, size, destination)
			if err != nil {
				return err
			}
			defer os.RemoveAll(stage)
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := publishReceivedFolder(stage, filepath.Join(destination, folder)); err != nil {
				return err
			}
			name = folder
			return nil
		})
	return name, err
}

package main

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func publishFile(source, destination string) error {
	// Android's application sandbox rejects hard links even in its own cache.
	err := unix.Renameat2(unix.AT_FDCWD, source, unix.AT_FDCWD, destination, unix.RENAME_NOREPLACE)
	if err == nil {
		return nil
	}
	if !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.EOPNOTSUPP) {
		return &os.LinkError{Op: "rename", Old: source, New: destination, Err: err}
	}

	// Older Android kernels can reserve the destination in the app's private
	// staging directory before atomically moving the verified file into place.
	reservation, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if err = reservation.Close(); err == nil {
		err = os.Rename(source, destination)
	}
	if err != nil {
		_ = os.Remove(destination)
	}
	return err
}

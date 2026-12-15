package main

import (
	"os"

	"golang.org/x/sys/windows"
)

func lockUploadCache(file *os.File) (func(), error) {
	var offset windows.Overlapped
	handle := windows.Handle(file.Fd())
	err := windows.LockFileEx(handle, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &offset)
	return func() { _ = windows.UnlockFileEx(handle, 0, 1, 0, &offset) }, err
}

func publishFile(source, destination string) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	// The temporary file and the destination are on the same volume.
	// MoveFile fails if the destination already exists.
	if err := windows.MoveFile(from, to); err != nil {
		return &os.LinkError{Op: "move", Old: source, New: destination, Err: err}
	}
	return nil
}

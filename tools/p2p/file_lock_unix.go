//go:build unix

package main

import (
	"os"

	"golang.org/x/sys/unix"
)

func lockUploadCache(file *os.File) (func(), error) {
	fd := int(file.Fd())
	err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
	return func() { _ = unix.Flock(fd, unix.LOCK_UN) }, err
}

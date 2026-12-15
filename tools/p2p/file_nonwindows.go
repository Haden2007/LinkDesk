//go:build !windows && !android

package main

import "os"

func publishFile(source, destination string) error {
	return os.Link(source, destination)
}

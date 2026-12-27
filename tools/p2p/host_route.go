package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

// The Windows engine writes its selection next to sunshine.exe in the
// installer-protected host folder. It is never supplied by a peer or the CLI.
// An absent marker is the legacy/default layout, including portable builds.
func hostRouteOffset() (int, error) {
	if runtime.GOOS != "windows" {
		return 0, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	return readHostRoute(filepath.Join(filepath.Dir(exe), "..", "host", "linkdesk-stream.port"))
}

func readHostRoute(path string) (int, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 6))
	if err != nil {
		return 0, err
	}
	switch string(b) {
	case "47989":
		return 0, nil
	case "42989":
		return -5000, nil
	case "40989":
		return -7000, nil
	case "31989":
		return -16000, nil
	case "29989":
		return -18000, nil
	default:
		return 0, errors.New("invalid private stream route")
	}
}

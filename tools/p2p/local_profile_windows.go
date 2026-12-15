package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func loadLocalProfile(path string) (localProfile, error) {
	var profile localProfile
	file, err := os.Open(path)
	if err != nil {
		return profile, err
	}
	defer file.Close()
	const limit = 8192
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return profile, err
	}
	if len(data) == 0 || len(data) > limit {
		return profile, errors.New("invalid protected profile")
	}
	input := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var output windows.DataBlob
	if err := windows.CryptUnprotectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output); err != nil {
		return profile, err
	}
	defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(output.Data))))
	if err := json.Unmarshal(unsafe.Slice(output.Data, int(output.Size)), &profile); err != nil {
		return profile, err
	}
	if profile.Code == "" {
		return profile, errors.New("missing invitation")
	}
	return profile, nil
}

func saveLocalProfile(path string, profile localProfile) error {
	data, err := json.Marshal(profile)
	if err != nil {
		return err
	}
	input := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var output windows.DataBlob
	if err := windows.CryptProtectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output); err != nil {
		return err
	}
	defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(output.Data))))
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, "invitation-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, write := temp.Write(unsafe.Slice(output.Data, int(output.Size)))
	if close := temp.Close(); write != nil || close != nil {
		return errors.Join(write, close)
	}
	return os.Rename(temp.Name(), path)
}

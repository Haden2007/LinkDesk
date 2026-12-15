//go:build !windows

package main

import "errors"

func loadLocalProfile(string) (localProfile, error) {
	return localProfile{}, errors.New("protected host profile unavailable")
}

func saveLocalProfile(string, localProfile) error {
	return errors.New("protected host profile unavailable")
}

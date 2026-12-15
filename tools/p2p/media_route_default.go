//go:build !openharmony || !cgo

package main

func platformMediaRoute(int32) mediaRoute { return mediaRoute{} }

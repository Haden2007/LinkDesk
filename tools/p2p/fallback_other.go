//go:build !windows

package main

import "os/exec"

func hidePacketWindow(cmd *exec.Cmd) {}

//go:build windows

package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var quickURL = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com\b`)

func startQuickTunnel(ctx context.Context, binary, origin, protocol string) (string, error) {
	path, err := exec.LookPath(binary)
	if err != nil {
		return "", fmt.Errorf("find cloudflared: %w", err)
	}
	config, err := os.CreateTemp("", "linkdesk-tunnel-*.yml")
	if err != nil {
		return "", err
	}
	name := config.Name()
	if err := config.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	command := exec.CommandContext(ctx, path, "tunnel", "--config", name, "--no-autoupdate", "--protocol", protocol, "--url", origin)
	pipe, err := command.StderrPipe()
	if err != nil {
		_ = os.Remove(name)
		return "", err
	}
	release, err := startWorker(command)
	if err != nil {
		_ = os.Remove(name)
		return "", fmt.Errorf("start cloudflared: %w", err)
	}
	address := make(chan string, 1)
	status := make(chan string, 1)
	exited := make(chan error, 1)
	go func() {
		defer os.Remove(name)
		defer release()
		scanner := bufio.NewScanner(pipe)
		var announced, detail string
		registered := false
		for scanner.Scan() {
			line := scanner.Text()
			if !registered && strings.Contains(line, " ERR ") {
				detail = quickURL.ReplaceAllString(line, "[temporary address]")
				select {
				case <-status:
				default:
				}
				status <- detail
			}
			if announced == "" && strings.Contains(line, "|") {
				announced = quickURL.FindString(line)
			}
			if !registered && announced != "" && strings.Contains(line, "Registered tunnel connection") {
				registered = true
				address <- announced
			}
		}
		err := command.Wait()
		if detail != "" {
			err = fmt.Errorf("%v: %s", err, detail)
		}
		exited <- err
	}()
	timer := time.NewTimer(35 * time.Second)
	defer timer.Stop()
	select {
	case url := <-address:
		return url, nil
	case err := <-exited:
		return "", fmt.Errorf("cloudflared stopped before registering a tunnel (%v)", err)
	case <-timer.C:
		select {
		case err := <-status:
			return "", fmt.Errorf("cloudflared timed out registering the HTTPS tunnel: %s", err)
		default:
			return "", fmt.Errorf("cloudflared timed out registering the HTTPS tunnel")
		}
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

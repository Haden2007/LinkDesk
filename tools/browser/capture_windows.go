//go:build windows

package main

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"time"

	"github.com/pion/webrtc/v4"
)

func (h *browserHost) prepareScreen() {
	setDPI := user32.NewProc("SetProcessDpiAwarenessContext")
	if setDPI.Find() == nil {
		// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4 as a pointer-sized value.
		if aware, _, _ := setDPI.Call(^uintptr(3)); aware != 0 {
			return
		}
	}
	_, _, _ = user32.NewProc("SetProcessDPIAware").Call()
}

func (h *browserHost) captureInput(rate, width, maxHeight int) ([]string, int, error) {
	var source []string
	if h.integrationTest {
		source = []string{"-re", "-f", "lavfi", "-i", fmt.Sprintf("testsrc2=size=1280x720:rate=%d", rate)}
	} else {
		w, _, _ := getSystemMetrics.Call(0)
		ht, _, _ := getSystemMetrics.Call(1)
		if w < 2 || ht < 2 {
			return nil, 0, fmt.Errorf("primary display is unavailable")
		}
		width = min(width, int(w))
		if int(ht)*width/int(w) > maxHeight {
			width = maxHeight * int(w) / int(ht)
		}
		source = []string{"-f", "gdigrab", "-framerate", strconv.Itoa(rate),
			"-video_size", fmt.Sprintf("%dx%d", w, ht), "-draw_mouse", "1", "-i", "desktop"}
	}
	width -= width % 2
	if width < 2 {
		return nil, 0, fmt.Errorf("invalid primary display proportion")
	}
	return source, width, nil
}

func (h *browserHost) capture(ctx context.Context, track *webrtc.TrackLocalStaticRTP) error {
	source, width, err := h.captureInput(h.rate, h.width, 1080)
	if err != nil {
		return err
	}
	packets, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	defer packets.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	args := append([]string{"-nostdin", "-hide_banner", "-loglevel", "error"}, source...)
	args = append(args, "-an", "-vf", fmt.Sprintf("scale=%d:-2:flags=fast_bilinear", width),
		"-c:v", "h264_mf", "-profile:v", "66", "-bf", "0", "-g", strconv.Itoa(h.rate),
		"-pix_fmt", "yuv420p", "-scenario", "display_remoting", "-rate_control", "cbr", "-b:v", fmt.Sprintf("%dk", h.bitrate),
		"-f", "rtp", "-payload_type", "96", "rtp://"+packets.LocalAddr().String()+"?pkt_size=1180")
	command := exec.CommandContext(ctx, h.ffmpeg, args...)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	release, err := startWorker(command)
	if err != nil {
		return err
	}
	defer release()
	finished := make(chan error, 1)
	go func() {
		finished <- command.Wait()
		_ = packets.Close()
	}()
	var data [1500]byte
	for {
		_ = packets.SetReadDeadline(time.Now().Add(4 * time.Second))
		n, source, err := packets.ReadFromUDP(data[:])
		if err != nil {
			cancel()
			procErr := <-finished
			if procErr != nil && stderr.Len() != 0 {
				return fmt.Errorf("FFmpeg: %s", stderr.String())
			}
			return err
		}
		if !source.IP.IsLoopback() {
			continue
		}
		if _, err := track.Write(data[:n]); err != nil {
			cancel()
			<-finished
			return err
		}
	}
}

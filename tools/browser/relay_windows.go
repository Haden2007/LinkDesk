//go:build windows

package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"github.com/coder/websocket"
)

const relayFrameLimit = 2 << 20

type relayCipher struct {
	key cipher.AEAD
	seq uint64
}

func newRelayCipher(secret, salt []byte, label string) relayCipher {
	key, err := hkdf.Key(sha256.New, secret, salt, "linkdesk-browser-v1/"+label, 32)
	if err != nil {
		panic(err) // The fixed HKDF length is valid for SHA-256.
	}
	block, _ := aes.NewCipher(key)
	mode, _ := cipher.NewGCM(block)
	return relayCipher{key: mode}
}

func (c *relayCipher) nonce() [12]byte {
	var nonce [12]byte
	binary.BigEndian.PutUint64(nonce[4:], c.seq)
	c.seq++
	return nonce
}

func (c *relayCipher) seal(clear []byte) []byte {
	nonce := c.nonce()
	return c.key.Seal(nil, nonce[:], clear, nil)
}

func (c *relayCipher) open(data []byte) ([]byte, error) {
	nonce := c.nonce()
	return c.key.Open(nil, nonce[:], data, nil)
}

func (h *browserHost) serveRelay(w http.ResponseWriter, r *http.Request) {
	var token string
	for _, protocol := range strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(protocol), "invite."); ok {
			token = value
			break
		}
	}
	if r.Header.Get("Origin") == "" || !h.validInvitation(token) {
		http.Error(w, "邀请链接无效或已过期", http.StatusUnauthorized)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"linkdesk-v1"}})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(640)
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	salt := make([]byte, 32)
	if _, err := rand.Read(salt); err != nil {
		return
	}
	encode := newRelayCipher(h.relayKey, salt, "video")
	decode := newRelayCipher(h.relayKey, salt, "input")
	handshake, stop := context.WithTimeout(ctx, 6*time.Second)
	defer stop()
	if err := conn.Write(handshake, websocket.MessageBinary, salt); err != nil {
		return
	}
	if message, err := readRelay(handshake, conn, &decode); err != nil || !bytes.Equal(message, []byte("start")) {
		_ = conn.Close(websocket.StatusPolicyViolation, "invalid invite key")
		return
	}
	stop()

	session := &browserSession{cancel: cancel}
	h.mu.Lock()
	if h.active != nil {
		h.mu.Unlock()
		_ = conn.Close(websocket.StatusPolicyViolation, "busy")
		return
	}
	h.active = session
	h.mu.Unlock()
	defer h.finish(session)

	frames := make(chan []byte, 1)
	acks := make(chan struct{}, 1)
	go func() {
		defer cancel()
		for ctx.Err() == nil {
			record, err := readRelay(ctx, conn, &decode)
			if err != nil {
				return
			}
			if len(record) == 1 && record[0] == 0 {
				select {
				case acks <- struct{}{}:
				default:
				}
			} else if !h.integrationTest {
				session.input.handle(record, false)
			}
		}
	}()
	go func() {
		if err := h.captureJPEG(ctx, frames); err != nil && ctx.Err() == nil {
			log.Printf("Browser relay capture: %v", err)
		}
		cancel()
	}()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case frame := <-frames:
			window, stop := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Write(window, websocket.MessageBinary, encode.seal(frame))
			if err == nil {
				select {
				case <-acks:
				case <-window.Done():
					err = window.Err()
				}
			}
			stop()
			if err != nil {
				return
			}
		}
	}
}

func readRelay(ctx context.Context, conn *websocket.Conn, cipher *relayCipher) ([]byte, error) {
	kind, data, err := conn.Read(ctx)
	if err != nil {
		return nil, err
	}
	if kind != websocket.MessageBinary {
		return nil, fmt.Errorf("expected encrypted binary input")
	}
	return cipher.open(data)
}

func (h *browserHost) captureJPEG(ctx context.Context, frames chan []byte) error {
	source, width, err := h.captureInput(min(h.rate, 12), min(h.width, 960), 720)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	const boundary = "linkdesk"
	args := append([]string{"-nostdin", "-hide_banner", "-loglevel", "error"}, source...)
	args = append(args, "-an", "-vf", fmt.Sprintf("scale=%d:-2:flags=fast_bilinear", width),
		"-c:v", "mjpeg", "-threads", "1", "-q:v", "6", "-f", "mpjpeg", "-boundary_tag", boundary, "pipe:1")
	command := exec.CommandContext(ctx, h.ffmpeg, args...)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	pipe, err := command.StdoutPipe()
	if err != nil {
		return err
	}
	release, err := startWorker(command)
	if err != nil {
		return err
	}
	defer release()
	reader := multipart.NewReader(pipe, boundary)
	for {
		part, err := reader.NextPart()
		if err != nil {
			cancel()
			_ = command.Wait()
			if stderr.Len() > 0 {
				return fmt.Errorf("FFmpeg: %s", stderr.String())
			}
			return err
		}
		frame, err := io.ReadAll(io.LimitReader(part, relayFrameLimit+1))
		if err != nil || len(frame) > relayFrameLimit {
			cancel()
			_ = command.Wait()
			return fmt.Errorf("invalid JPEG output: %d bytes (%v)", len(frame), err)
		}
		// Keep only the newest frame while a slow browser paints its pending frame.
		select {
		case <-frames:
		default:
		}
		frames <- frame
	}
}

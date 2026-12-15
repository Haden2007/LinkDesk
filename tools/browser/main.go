//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/pion/webrtc/v4"
)

//go:embed web/*
var assets embed.FS

type browserHost struct {
	ctx             context.Context
	ffmpeg          string
	port            int
	rate            int
	width           int
	bitrate         int
	integrationTest bool
	invitation      string
	relayKey        []byte
	expires         time.Time
	ice             []webrtc.ICEServer
	mu              sync.Mutex
	active          *browserSession
}

type browserSession struct {
	id     string
	peer   *webrtc.PeerConnection
	cancel context.CancelFunc
	input  inputState
}

func secret() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func (h *browserHost) authorized(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method != method {
		w.Header().Set("Allow", method)
		http.Error(w, "请求方法不受支持", http.StatusMethodNotAllowed)
		return false
	}
	value, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !h.validInvitation(value) {
		http.Error(w, "邀请链接无效或已过期", http.StatusUnauthorized)
		return false
	}
	return true
}

func (h *browserHost) validInvitation(value string) bool {
	return time.Now().Before(h.expires) && subtle.ConstantTimeCompare([]byte(value), []byte(h.invitation)) == 1
}

func (h *browserHost) sendConfig(w http.ResponseWriter, r *http.Request) {
	if !h.authorized(w, r, http.MethodGet) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Ice []webrtc.ICEServer `json:"iceServers"`
	}{h.ice})
}

func (h *browserHost) handleOffer(w http.ResponseWriter, r *http.Request) {
	if !h.authorized(w, r, http.MethodPost) {
		return
	}
	var offer webrtc.SessionDescription
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	if err := dec.Decode(&offer); err != nil || offer.Type != webrtc.SDPTypeOffer || offer.SDP == "" {
		http.Error(w, "连接参数不完整", http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	if h.active != nil {
		h.mu.Unlock()
		http.Error(w, "电脑正在使用另一个浏览器会话", http.StatusConflict)
		return
	}
	peer, err := webrtc.NewPeerConnection(webrtc.Configuration{ICEServers: h.ice})
	if err != nil {
		h.mu.Unlock()
		http.Error(w, "无法创建连接", http.StatusInternalServerError)
		return
	}
	id, err := secret()
	if err != nil {
		h.mu.Unlock()
		_ = peer.Close()
		http.Error(w, "无法创建会话", http.StatusInternalServerError)
		return
	}
	ctx, cancel := context.WithCancel(h.ctx)
	session := &browserSession{id: id, peer: peer, cancel: cancel}
	h.active = session
	h.mu.Unlock()

	if err := h.answer(ctx, r.Context(), w, offer, session); err != nil {
		h.finish(session)
		log.Printf("Browser negotiation failed: %v", err)
		http.Error(w, "无法完成浏览器连接", http.StatusBadRequest)
	}
}

func (h *browserHost) answer(ctx, request context.Context, w http.ResponseWriter, offer webrtc.SessionDescription, session *browserSession) error {
	peer := session.peer
	track, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{
		MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
		SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e02a",
	}, "screen", "LinkDesk")
	if err != nil {
		return err
	}
	sender, err := peer.AddTrack(track)
	if err != nil {
		return err
	}
	go func() {
		var bytes [1500]byte
		for {
			if _, _, err := sender.Read(bytes[:]); err != nil {
				return
			}
		}
	}()
	peer.OnDataChannel(func(channel *webrtc.DataChannel) {
		if channel.Label() != "input" && channel.Label() != "pointer" {
			_ = channel.Close()
			return
		}
		channel.OnMessage(func(msg webrtc.DataChannelMessage) {
			if !h.integrationTest && ctx.Err() == nil {
				session.input.handle(msg.Data, channel.Label() == "pointer")
			}
		})
		if channel.Label() == "input" {
			channel.OnClose(session.input.release)
		}
	})
	var startCapture sync.Once
	peer.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		switch state {
		case webrtc.PeerConnectionStateConnected:
			startCapture.Do(func() {
				go func() {
					if err := h.capture(ctx, track); err != nil && ctx.Err() == nil {
						log.Printf("Screen capture ended: %v", err)
					}
					h.finish(session)
				}()
			})
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			h.finish(session)
		case webrtc.PeerConnectionStateDisconnected:
			session.input.release()
			time.AfterFunc(8*time.Second, func() {
				if peer.ConnectionState() == webrtc.PeerConnectionStateDisconnected {
					h.finish(session)
				}
			})
		}
	})
	if err := peer.SetRemoteDescription(offer); err != nil {
		return err
	}
	answer, err := peer.CreateAnswer(nil)
	if err != nil {
		return err
	}
	gathered := webrtc.GatheringCompletePromise(peer)
	if err := peer.SetLocalDescription(answer); err != nil {
		return err
	}
	select {
	case <-gathered:
	case <-request.Done():
		return request.Err()
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(12 * time.Second):
		return errors.New("ICE candidate gathering timed out")
	}
	time.AfterFunc(22*time.Second, func() {
		if peer.ConnectionState() != webrtc.PeerConnectionStateConnected {
			h.finish(session)
		}
	})
	w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(w).Encode(struct {
		Answer *webrtc.SessionDescription `json:"answer"`
		ID     string                     `json:"session"`
	}{peer.LocalDescription(), session.id})
}

func (h *browserHost) finish(session *browserSession) {
	h.mu.Lock()
	if h.active != session {
		h.mu.Unlock()
		return
	}
	h.active = nil
	session.cancel()
	session.input.close()
	h.mu.Unlock()
	if session.peer != nil {
		_ = session.peer.Close()
	}
}

func (h *browserHost) disconnect(w http.ResponseWriter, r *http.Request) {
	if !h.authorized(w, r, http.MethodPost) {
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128))
	if err != nil {
		http.Error(w, "会话无效", http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	session := h.active
	h.mu.Unlock()
	if session != nil && session.id != "" && subtle.ConstantTimeCompare([]byte(session.id), data) == 1 {
		h.finish(session)
	}
	w.WriteHeader(http.StatusNoContent)
}

func run() error {
	var h browserHost
	var publicURL string
	var quickTunnel string
	var tunnelProtocol string
	flag.StringVar(&h.ffmpeg, "ffmpeg", "", "path to FFmpeg with gdigrab and h264_mf")
	flag.IntVar(&h.port, "port", 8765, "local HTTP port")
	flag.IntVar(&h.width, "width", 1280, "maximum stream width")
	flag.IntVar(&h.rate, "fps", 30, "capture frames per second")
	flag.IntVar(&h.bitrate, "bitrate", 2500, "encoder bitrate in kbps")
	flag.StringVar(&publicURL, "public-url", "", "HTTPS origin of an optional reverse tunnel")
	flag.StringVar(&quickTunnel, "quick-tunnel", "", "path to cloudflared for an optional temporary HTTPS origin")
	flag.StringVar(&tunnelProtocol, "tunnel-protocol", "auto", "Cloudflare transport: auto, http2, or quic")
	flag.BoolVar(&h.integrationTest, "test-pattern", false, "use a synthetic video source with keyboard and mouse disabled")
	flag.Parse()
	if h.port < 1024 || h.port > 65535 || h.width < 320 || h.width > 1920 || h.rate < 5 || h.rate > 60 ||
		h.bitrate < 200 || h.bitrate > 12000 {
		return errors.New("port, width, frame rate or bitrate is out of range")
	}
	var err error
	h.ffmpeg, err = findFFmpeg(h.ffmpeg)
	if err != nil {
		return fmt.Errorf("FFmpeg is required: %w", err)
	}
	h.invitation, err = secret()
	if err != nil {
		return err
	}
	h.relayKey = make([]byte, 32)
	if _, err := rand.Read(h.relayKey); err != nil {
		return err
	}
	h.ice = []webrtc.ICEServer{{URLs: []string{"stun:stun.cloudflare.com:3478"}}}
	if turn := os.Getenv("LINKDESK_BROWSER_TURN_URL"); turn != "" {
		server := webrtc.ICEServer{URLs: []string{turn}, Username: os.Getenv("LINKDESK_BROWSER_TURN_USERNAME"),
			Credential: os.Getenv("LINKDESK_BROWSER_TURN_CREDENTIAL")}
		if !(strings.HasPrefix(turn, "turn:") || strings.HasPrefix(turn, "turns:")) || server.Username == "" || server.Credential == "" {
			return errors.New("TURN requires a turn: or turns: URL, username, and credential")
		}
		h.ice = append(h.ice, server)
	}
	address := fmt.Sprintf("127.0.0.1:%d", h.port)
	localURL := "http://" + address
	listener, err := net.Listen("tcp4", address)
	if err != nil {
		return err
	}
	defer listener.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if quickTunnel != "" {
		if publicURL != "" {
			return errors.New("choose either -quick-tunnel or -public-url")
		}
		if tunnelProtocol != "auto" && tunnelProtocol != "http2" && tunnelProtocol != "quic" {
			return errors.New("tunnel protocol must be auto, http2, or quic")
		}
		fmt.Println("正在申请 Cloudflare 临时 HTTPS 地址…")
		publicURL, err = startQuickTunnel(ctx, quickTunnel, localURL, tunnelProtocol)
		if err != nil {
			return err
		}
	}
	if publicURL != "" {
		parsed, err := url.Parse(publicURL)
		if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil ||
			parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
			return errors.New("public URL must be an HTTPS origin")
		}
		publicURL = "https://" + parsed.Host
	}
	files, err := fs.Sub(assets, "web")
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/config", h.sendConfig)
	mux.HandleFunc("/api/offer", h.handleOffer)
	mux.HandleFunc("/api/disconnect", h.disconnect)
	mux.HandleFunc("/api/relay", h.serveRelay)
	mux.Handle("/", http.FileServer(http.FS(files)))
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		connectSources := "'self' ws://" + address
		if publicURL != "" {
			connectSources += " wss://" + strings.TrimPrefix(publicURL, "https://")
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; img-src 'self' blob:; connect-src "+connectSources)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			origin := r.Header.Get("Origin")
			if origin != "" && origin != localURL && origin != publicURL {
				http.Error(w, "连接来源无效", http.StatusForbidden)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
	h.ctx = ctx
	h.expires = time.Now().Add(30 * time.Minute)
	h.prepareScreen()
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 7 * time.Second,
		WriteTimeout: 18 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	go func() {
		<-ctx.Done()
		h.mu.Lock()
		session := h.active
		h.mu.Unlock()
		if session != nil {
			h.finish(session)
		}
		_ = server.Close()
	}()
	fragment := "#invite=" + h.invitation + "&media=" + base64.RawURLEncoding.EncodeToString(h.relayKey)
	fmt.Printf("LinkDesk 浏览器接收已开启。邀请在 30 分钟内可发起连接。按 Ctrl+C 停止接收。\n%s/%s\n", localURL, fragment)
	if publicURL != "" {
		fmt.Printf("公网邀请：%s/%s\n", publicURL, fragment)
	}
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func findFFmpeg(explicit string) (string, error) {
	if explicit != "" {
		return exec.LookPath(explicit)
	}
	if configured := os.Getenv("LINKDESK_BROWSER_FFMPEG"); configured != "" {
		return exec.LookPath(configured)
	}
	if executable, err := os.Executable(); err == nil {
		path := filepath.Join(filepath.Dir(executable), "ffmpeg.exe")
		if _, err := os.Stat(path); err == nil {
			return exec.LookPath(path)
		}
	}
	return exec.LookPath("ffmpeg.exe")
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

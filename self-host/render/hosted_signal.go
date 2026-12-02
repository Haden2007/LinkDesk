//go:build linkdesk_hosted_signal

// Build the public signaling service with: go build -o signal signal_server.go hosted_signal.go
package main

import (
	"encoding/hex"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

func main() {
	allowed := make(map[string]bool)
	for _, id := range strings.Fields(os.Getenv("LINKDESK_SIGNAL_HOST_IDS")) {
		digest, err := hex.DecodeString(id)
		if err != nil || len(digest) != 32 {
			log.Fatal("invalid fixed host ID")
		}
		allowed[strings.ToLower(id)] = true
	}
	mailbox := &signalServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc(signalPath+"fixed/", func(w http.ResponseWriter, r *http.Request) {
		id, _, found := strings.Cut(strings.TrimPrefix(r.URL.Path, signalPath+"fixed/"), "/")
		if !found || !allowed[id] {
			http.NotFound(w, r)
			return
		}
		mailbox.ServeHTTP(w, r)
	})
	port := os.Getenv("PORT")
	if port == "" {
		port = "10000"
	}
	server := &http.Server{Addr: net.JoinHostPort("", port), Handler: mux,
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 8 * time.Second,
		WriteTimeout: 8 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	log.Fatal(server.ListenAndServe())
}

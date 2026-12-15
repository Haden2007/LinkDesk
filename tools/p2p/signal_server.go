package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	signalPath  = "/linkdesk/direct/v1/"
	maxCode     = 12000
	signalLimit = maxCode + 64
	wait        = 5 * time.Minute
)

type signalSlot struct {
	offer, answer []byte
	until         time.Time
}

type signalServer struct {
	sync.Mutex
	slots      map[string]*signalSlot
	onlyID     string
	fixedSlots map[string]*fixedSlot
}

func (server *signalServer) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")
	if server.onlyID == "" && strings.HasPrefix(request.URL.Path, signalPath+"fixed/") {
		server.serveFixed(response, request)
		return
	}
	id, part, ok := strings.Cut(strings.TrimPrefix(request.URL.Path, signalPath), "/")
	if !strings.HasPrefix(request.URL.Path, signalPath) || !ok || len(id) != 64 ||
		(server.onlyID != "" && id != server.onlyID) ||
		strings.IndexFunc(id, func(c rune) bool { return !strings.ContainsRune("0123456789abcdef", c) }) >= 0 ||
		(part != "offer" && part != "answer") {
		http.NotFound(response, request)
		return
	}
	if server.onlyID != "" && !((request.Method == http.MethodGet && part == "offer") ||
		(request.Method == http.MethodPut && part == "answer")) {
		http.NotFound(response, request)
		return
	}
	var payload []byte
	switch request.Method {
	case http.MethodPut:
		var err error
		payload, err = io.ReadAll(http.MaxBytesReader(response, request.Body, signalLimit))
		if err != nil || len(payload) < 29 {
			response.WriteHeader(http.StatusBadRequest)
			return
		}
	case http.MethodGet:
	default:
		response.Header().Set("Allow", "GET, PUT")
		response.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	data, status := server.exchange(request.Method, id, part, payload, time.Now())
	if status == http.StatusOK {
		response.Header().Set("Content-Type", "application/octet-stream")
	}
	response.WriteHeader(status)
	if len(data) != 0 {
		_, _ = response.Write(data)
	}
}

func (server *signalServer) exchange(method, id, part string, payload []byte, now time.Time) ([]byte, int) {
	server.Lock()
	defer server.Unlock()
	slot := server.slots[id]
	if slot != nil && !now.Before(slot.until) {
		delete(server.slots, id)
		slot = nil
	}
	if method == http.MethodPut && part == "offer" {
		if slot != nil {
			return nil, http.StatusConflict
		}
		if server.slots == nil {
			server.slots = make(map[string]*signalSlot)
		}
		if len(server.slots) >= 1024 {
			for key, value := range server.slots {
				if !now.Before(value.until) {
					delete(server.slots, key)
				}
			}
			if len(server.slots) >= 1024 {
				return nil, http.StatusServiceUnavailable
			}
		}
		server.slots[id] = &signalSlot{offer: payload, until: now.Add(wait)}
		return nil, http.StatusCreated
	}
	if slot == nil {
		return nil, http.StatusNotFound
	}
	if method == http.MethodPut {
		if slot.answer != nil {
			return nil, http.StatusConflict
		}
		slot.answer = payload
		return nil, http.StatusCreated
	}
	if part == "offer" {
		return slot.offer, http.StatusOK
	}
	if slot.answer == nil {
		return nil, http.StatusNoContent
	}
	return slot.answer, http.StatusOK
}

const fixedHeartbeatTimeout = 20 * time.Second

// The invitation lets a controller read and answer one offer at a time. Only
// the host has the independent write token whose digest names this slot.
type fixedSlot struct {
	signalSlot
	round string
}

func validRound(round string) bool {
	raw, err := hex.DecodeString(round)
	return err == nil && len(raw) == 16
}

func (server *signalServer) serveFixed(w http.ResponseWriter, req *http.Request) {
	id, part, ok := strings.Cut(strings.TrimPrefix(req.URL.Path, signalPath+"fixed/"), "/")
	digest, err := hex.DecodeString(id)
	if !ok || err != nil || len(digest) != sha256.Size || (part != "offer" && part != "answer") {
		http.NotFound(w, req)
		return
	}
	needsOwner := (part == "offer" && req.Method != http.MethodGet) || (part == "answer" && req.Method == http.MethodGet)
	if needsOwner {
		bearer, present := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
		token, err := base64.RawURLEncoding.Strict().DecodeString(bearer)
		hash := sha256.Sum256(token)
		if !present || err != nil || len(token) != sha256.Size || hex.EncodeToString(hash[:]) != id {
			w.WriteHeader(http.StatusForbidden)
			return
		}
	}
	round := req.Header.Get("X-LinkDesk-Round")
	if (req.Method != http.MethodGet || part != "offer") && !validRound(round) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var payload []byte
	if req.Method == http.MethodPut {
		payload, err = io.ReadAll(http.MaxBytesReader(w, req.Body, signalLimit))
		if err != nil || len(payload) < 29 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}
	data, currentRound, status := server.exchangeFixed(req.Method, id, part, round, payload, time.Now())
	if currentRound != "" {
		w.Header().Set("X-LinkDesk-Round", currentRound)
	}
	if len(data) > 0 {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.WriteHeader(status)
	if len(data) > 0 {
		_, _ = w.Write(data)
	}
}

func (server *signalServer) exchangeFixed(method, id, part, round string, payload []byte, now time.Time) ([]byte, string, int) {
	server.Lock()
	defer server.Unlock()
	slot := server.fixedSlots[id]
	if slot != nil && !now.Before(slot.until) {
		delete(server.fixedSlots, id)
		slot = nil
	}
	switch {
	case method == http.MethodPut && part == "offer":
		if server.fixedSlots == nil {
			server.fixedSlots = make(map[string]*fixedSlot)
		}
		if slot == nil && len(server.fixedSlots) >= 1024 {
			for key, old := range server.fixedSlots {
				if !now.Before(old.until) {
					delete(server.fixedSlots, key)
				}
			}
			if len(server.fixedSlots) >= 1024 {
				return nil, "", http.StatusServiceUnavailable
			}
		}
		server.fixedSlots[id] = &fixedSlot{signalSlot{offer: payload, until: now.Add(fixedHeartbeatTimeout)}, round}
		return nil, "", http.StatusCreated
	case slot == nil:
		return nil, "", http.StatusNotFound
	case method == http.MethodGet && part == "offer":
		if slot.answer != nil {
			return nil, "", http.StatusNotFound
		}
		return slot.offer, slot.round, http.StatusOK
	case round != slot.round:
		return nil, "", http.StatusConflict
	case method == http.MethodPut && part == "answer":
		if slot.answer != nil {
			return nil, "", http.StatusConflict
		}
		slot.answer = payload
		return nil, "", http.StatusCreated
	case method == http.MethodGet && part == "answer":
		// An authenticated host poll renews presence. A controller probe cannot.
		slot.until = now.Add(fixedHeartbeatTimeout)
		if slot.answer == nil {
			return nil, "", http.StatusNoContent
		}
		return slot.answer, "", http.StatusOK
	case method == http.MethodDelete && part == "offer":
		delete(server.fixedSlots, id)
		return nil, "", http.StatusNoContent
	default:
		return nil, "", http.StatusMethodNotAllowed
	}
}

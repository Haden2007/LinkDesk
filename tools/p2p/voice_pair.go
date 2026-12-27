package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/quic-go/quic-go"
)

const (
	voiceProofRequest = 0xA1 // extension marker after the v1 denied reply
	maxProofBytes     = 512  // up to RSA-4096
	proofTimeout      = 3 * time.Second
)

// Compare the original DER as well as the key. Replacing an enrollment with
// a different certificate using the same public key still needs a new session.
type pairedVoiceKeys map[[sha256.Size]byte]*rsa.PublicKey

func readVoiceKeys(path string) pairedVoiceKeys {
	if path == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil
		}
		path = filepath.Join(filepath.Dir(exe), "..", "host", "config", "sunshine_state.json")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(data) > limit {
		return nil
	}
	var store struct {
		Root struct {
			Devices []struct {
				Enabled json.RawMessage
				Cert    string
			} `json:"named_devices"`
		}
	}
	if json.Unmarshal(data, &store) != nil || len(store.Root.Devices) > 256 {
		return nil
	}
	keys := make(pairedVoiceKeys)
	now := time.Now()
	for _, device := range store.Root.Devices {
		if string(device.Enabled) != "true" && string(device.Enabled) != `"true"` {
			continue
		}
		encoded := bytes.TrimSpace([]byte(device.Cert))
		if len(encoded) > 16384 || !bytes.HasPrefix(encoded, []byte("-----BEGIN CERTIFICATE-----")) {
			continue
		}
		block, rest := pem.Decode(encoded)
		if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil || now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
			continue
		}
		pub, ok := cert.PublicKey.(*rsa.PublicKey)
		if !ok || pub.N.BitLen() < 2048 || pub.N.BitLen() > maxProofBytes*8 {
			continue
		}
		keys[sha256.Sum256(block.Bytes)] = pub
	}
	return keys
}

// The only bytes received over QUIC for a proof are a two-byte length and
// signature. Both endpoints independently derive the challenge; never give
// peer-controlled bytes to a platform signer.
func voiceChallenge(conn *quic.Conn, stream *quic.Stream, mode int) []byte {
	var info [9]byte
	binary.BigEndian.PutUint64(info[:8], uint64(stream.StreamID()))
	info[8] = byte(mode)
	state := conn.ConnectionState().TLS
	challenge, err := state.ExportKeyingMaterial("EXPORTER-LinkDesk-voice-v1", info[:], sha256.Size)
	if err != nil {
		return nil
	}
	return challenge
}

func (call *voiceCall) takeChallenge() []byte {
	if call.host || call.ctx.Err() != nil || call.state.Load() != voicePending {
		return nil
	}
	select {
	case challenge := <-call.challenge:
		call.proving.Store(true)
		return challenge
	default:
		return nil
	}
}

func (call *voiceCall) submitProof(signature []byte) {
	if len(signature) <= maxProofBytes && call.ctx.Err() == nil && call.proving.CompareAndSwap(true, false) {
		call.signature <- signature
	}
}

func (call *voiceCall) presentProof(ctx context.Context, conn *quic.Conn, stream *quic.Stream) bool {
	var marker [1]byte
	if _, err := io.ReadFull(stream, marker[:]); err != nil || marker[0] != voiceProofRequest {
		return false
	}
	challenge := voiceChallenge(conn, stream, call.mode)
	if len(challenge) != sha256.Size {
		return false
	}
	// A relay connection may still report its setup state to the mobile UI.
	call.state.Store(voicePending)
	call.challenge <- challenge
	if call.onChallenge != nil {
		if value := call.takeChallenge(); value != nil {
			call.onChallenge(value)
		}
	}
	timer := time.NewTimer(proofTimeout)
	defer timer.Stop()
	select {
	case proof := <-call.signature:
		if len(proof) < 256 || len(proof) > maxProofBytes {
			return false
		}
		wire := binary.BigEndian.AppendUint16(nil, uint16(len(proof)))
		if _, err := stream.Write(append(wire, proof...)); err != nil {
			return false
		}
		_ = stream.SetDeadline(time.Now().Add(voiceHandshake + time.Second))
		return true
	case <-ctx.Done():
	case <-stream.Context().Done():
	case <-timer.C:
	}
	return false
}

func (s *voiceSession) verifyProof(stream *quic.Stream, mode int) (*voiceCall, int) {
	d := s.desktop
	defer func() {
		d.mu.Lock()
		s.checkingProof = false
		d.mu.Unlock()
	}()
	challenge := voiceChallenge(s.conn, stream, mode)
	if len(challenge) != sha256.Size {
		return nil, voiceDenied
	}
	_ = stream.SetDeadline(time.Now().Add(proofTimeout + time.Second))
	if _, err := stream.Write([]byte{voiceDenied, voiceProofRequest}); err != nil {
		return nil, voiceDenied
	}
	var length [2]byte
	if _, err := io.ReadFull(stream, length[:]); err != nil {
		return nil, voiceDenied
	}
	size := int(binary.BigEndian.Uint16(length[:]))
	if size < 256 || size > maxProofBytes {
		return nil, voiceDenied
	}
	signature := make([]byte, size)
	if _, err := io.ReadFull(stream, signature); err != nil {
		return nil, voiceDenied
	}
	digest := sha256.Sum256(append([]byte("LinkDesk voice v1:"), challenge...))
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.paired || d.session != s || s.ctx.Err() != nil || s.grant != 0 || d.active != nil || len(s.keys) == 0 {
		return nil, voiceDenied
	}
	current := readVoiceKeys(d.pairStore)
	for id, pub := range s.keys {
		if pub.Size() == size && current[id] != nil && rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], signature) == nil {
			// Rate-limit failed attempts, not a successful caller switching modes.
			s.nextProof = time.Time{}
			_ = stream.SetDeadline(time.Now().Add(voiceHandshake))
			call := d.beginLocked(mode)
			call.paired = true
			d.emit("voicePairedOffer", strconv.Itoa(call.id)+":"+strconv.Itoa(mode))
			return call, voicePending
		}
	}
	return nil, voiceDenied
}

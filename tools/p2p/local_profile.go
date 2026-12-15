package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"strings"
)

type localProfile struct {
	Code        string
	Certificate []byte
	PrivateKey  []byte
	Owner       []byte `json:",omitempty"`
	IPv4        bool   `json:",omitempty"`
}

func (profile localProfile) credentials() (tls.Certificate, [sha256.Size]byte, error) {
	var invalid [sha256.Size]byte
	cert, err := x509.ParseCertificate(profile.Certificate)
	if err != nil || len(profile.PrivateKey) != ed25519.PrivateKeySize || !strings.HasPrefix(profile.Code, reconnectCode) {
		return tls.Certificate{}, invalid, errors.New("signalingProfile")
	}
	key := ed25519.PrivateKey(profile.PrivateKey)
	public, ok := cert.PublicKey.(ed25519.PublicKey)
	pin := sha256.Sum256(cert.Raw)
	if !ok || !public.Equal(key.Public()) ||
		!strings.HasSuffix(profile.Code, "."+base64.RawURLEncoding.EncodeToString(pin[:])) {
		return tls.Certificate{}, invalid, errors.New("signalingProfile")
	}
	return tls.Certificate{Certificate: [][]byte{cert.Raw}, PrivateKey: key}, pin, nil
}

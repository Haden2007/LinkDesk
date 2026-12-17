package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	signaledCode  = "LD-D-"
	reconnectCode = "LD-R-"
	fixedCode     = "LD-F-"
)

type signalClient struct {
	endpoint  string
	id        string
	cipher    cipher.AEAD
	http      *http.Client
	fixed     bool
	owner     string
	round     string
	networkID int32
}

func makeSignalCode(endpoint string) (string, *signalClient, error) {
	return encodeSignalCode(endpoint, nil)
}

func encodeSignalCode(endpoint string, pin []byte) (string, *signalClient, error) {
	var secret [18]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", nil, err
	}
	code := signaledCode + base64.RawURLEncoding.EncodeToString(secret[:]) + "." +
		base64.RawURLEncoding.EncodeToString([]byte(endpoint))
	if len(pin) != 0 {
		code += "." + base64.RawURLEncoding.EncodeToString(pin)
	}
	client, err := parseSignalCode(code)
	return code, client, err
}

func parseSignalCode(code string) (*signalClient, error) {
	if !isSignalCode(code) || len(code) > 512 {
		return nil, errors.New("invalidCode")
	}
	key, encodedEndpoint, ok := strings.Cut(code[len(signaledCode):], ".")
	encodedEndpoint, encodedPin, pinned := strings.Cut(encodedEndpoint, ".")
	fixed := strings.HasPrefix(code, fixedCode)
	if strings.HasPrefix(code, reconnectCode) && !pinned {
		return nil, errors.New("invalidCode")
	}
	secret, e1 := base64.RawURLEncoding.Strict().DecodeString(key)
	address, e2 := base64.RawURLEncoding.Strict().DecodeString(encodedEndpoint)
	endpoint, e3 := url.Parse(string(address))
	if !ok || e1 != nil || len(secret) != 18 || e2 != nil || e3 != nil ||
		endpoint.Scheme != "https" || endpoint.Hostname() == "" ||
		endpoint.User != nil || endpoint.Path != "" || endpoint.RawPath != "" ||
		endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" ||
		string(address) != "https://"+endpoint.Host {
		return nil, errors.New("invalidCode")
	}
	id := sha256.Sum256(append([]byte("linkdesk/signaling/id/v1:"), secret...))
	keyBytes := sha256.Sum256(append([]byte("linkdesk/signaling/key/v1:"), secret...))
	block, err := aes.NewCipher(keyBytes[:])
	if err != nil {
		return nil, err
	}
	box, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	client := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if fixed {
		// The fixed coordinator may be reached over a slow public HTTPS path.
		// This deadline is for exchanging ICE parameters, before media starts.
		client.Timeout = 15 * time.Second
		slot, err := base64.RawURLEncoding.Strict().DecodeString(encodedPin)
		if !pinned || err != nil || len(slot) != sha256.Size {
			return nil, errors.New("invalidCode")
		}
		copy(id[:], slot)
	} else if pinned {
		pin, err := base64.RawURLEncoding.Strict().DecodeString(encodedPin)
		port, portErr := strconv.ParseUint(endpoint.Port(), 10, 16)
		if err != nil || len(pin) != sha256.Size || portErr != nil || port == 0 ||
			!hostIP(dualUDP, net.ParseIP(endpoint.Hostname())) {
			return nil, errors.New("invalidCode")
		}
		transport := &http.Transport{
			DialContext: (&net.Dialer{Timeout: 4 * time.Second}).DialContext,
			TLSClientConfig: &tls.Config{
				MinVersion: tls.VersionTLS13,
				// The invitation authenticates the self-issued certificate on the host.
				InsecureSkipVerify: true,
				VerifyConnection: func(state tls.ConnectionState) error {
					if len(state.PeerCertificates) == 1 {
						actual := sha256.Sum256(state.PeerCertificates[0].Raw)
						if subtle.ConstantTimeCompare(pin, actual[:]) == 1 {
							return nil
						}
					}
					return errors.New("unexpected signaling certificate")
				},
			},
		}
		if strings.HasPrefix(code, reconnectCode) && endpoint.Port() == "48108" {
			dialer := &tls.Dialer{Config: transport.TLSClientConfig}
			name := invitationName(hex.EncodeToString(id[:]))
			transport.DialTLSContext = func(ctx context.Context, _, address string) (net.Conn, error) {
				return dialInvitation(ctx, dialer, address, name)
			}
		}
		client.Transport = transport
	}
	// A private coordinator may use an operator-supplied CA. Host-local
	// invitations keep their certificate pin and never use this trust store.
	if privateCA := os.Getenv("LINKDESK_SIGNAL_CA_FILE"); privateCA != "" && (fixed || !pinned) {
		pem, err := os.ReadFile(privateCA)
		roots := x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("signalingCA")
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
		client.Transport = transport
	}
	return &signalClient{endpoint: string(address), id: hex.EncodeToString(id[:]), cipher: box, http: client, fixed: fixed}, nil
}

func isSignalCode(code string) bool {
	return strings.HasPrefix(code, signaledCode) || strings.HasPrefix(code, reconnectCode) || strings.HasPrefix(code, fixedCode)
}

func (client *signalClient) seal(part string, payload []byte) ([]byte, error) {
	nonce := make([]byte, client.cipher.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return client.cipher.Seal(nonce, nonce, payload, []byte(part)), nil
}

func (client *signalClient) open(part string, sealed []byte) ([]byte, error) {
	nonce := client.cipher.NonceSize()
	if len(sealed) < nonce+client.cipher.Overhead() || len(sealed) > signalLimit {
		return nil, errors.New("signalingAuthentication")
	}
	plain, err := client.cipher.Open(nil, sealed[:nonce], sealed[nonce:], []byte(part))
	if err != nil {
		return nil, errors.New("signalingAuthentication")
	}
	return plain, nil
}

func (client *signalClient) call(ctx context.Context, method, part string, payload []byte) ([]byte, int, error) {
	var body io.Reader
	if method == http.MethodPut {
		sealed, err := client.seal(part, payload)
		if err != nil {
			return nil, 0, err
		}
		body = bytes.NewReader(sealed)
	}
	path := signalPath
	if client.fixed {
		path += "fixed/"
	}
	req, err := http.NewRequestWithContext(ctx, method, client.endpoint+path+client.id+"/"+part, body)
	if err != nil {
		return nil, 0, err
	}
	if client.fixed {
		if client.owner != "" {
			req.Header.Set("Authorization", "Bearer "+client.owner)
			if method == http.MethodGet && part == "answer" {
				req.Header.Set("Prefer", "wait=8")
			}
		}
		if client.round != "" {
			req.Header.Set("X-LinkDesk-Round", client.round)
		}
	}
	response, err := client.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("signalingUnavailable: %w", err)
	}
	defer response.Body.Close()
	if method != http.MethodGet || response.StatusCode != http.StatusOK {
		return nil, response.StatusCode, nil
	}
	sealed, err := io.ReadAll(io.LimitReader(response.Body, signalLimit+1))
	if err != nil {
		return nil, 0, err
	}
	plain, err := client.open(part, sealed)
	if err == nil && client.fixed && part == "offer" {
		round := response.Header.Get("X-LinkDesk-Round")
		if !validRound(round) {
			return nil, 0, errors.New("signalingAuthentication")
		}
		client.round = round
	}
	return plain, response.StatusCode, err
}

type signalRejection int

func (status signalRejection) Error() string {
	return fmt.Sprintf("signalingRejected: HTTP %d", status)
}

func (client *signalClient) publish(ctx context.Context, part, code string) error {
	_, status, err := client.call(ctx, http.MethodPut, part, []byte(code))
	if err != nil {
		return err
	}
	if status != http.StatusCreated {
		return signalRejection(status)
	}
	return nil
}

func (client *signalClient) fetch(ctx context.Context, part string, pending bool) (string, error) {
	for polls := 0; ; polls++ {
		data, status, err := client.call(ctx, http.MethodGet, part, nil)
		if err != nil {
			return "", err
		}
		if status == http.StatusOK {
			return string(data), nil
		}
		if status == http.StatusNotFound || (status == http.StatusNoContent && !pending) {
			return "", errors.New("expired")
		}
		if status != http.StatusNoContent {
			return "", signalRejection(status)
		}
		// Check promptly after publishing a new round. Long-lived idle
		// invitations keep their original one-second polling cadence.
		delay := time.Second
		if client.fixed && part == "answer" && polls < 3 {
			delay = 250 * time.Millisecond
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
		}
	}
}

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"
)

type exchange struct {
	Ufrag      string
	Password   string
	Candidates []string
}

func main() {
	role := flag.String("role", "", "offer or answer")
	out := flag.String("out", "", "new local exchange file")
	in := flag.String("in", "", "exchange file received from the other device")
	stunServer := flag.String("stun", "stun:stun.cloudflare.com:3478", "STUN URI, or empty for a local-only check")
	wait := flag.Duration("wait", 5*time.Minute, "time allowed to exchange files")
	flag.Parse()
	if err := probe(*role, *out, *in, *stunServer, *wait); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func probe(role, out, in, stunServer string, wait time.Duration) error {
	if role != "offer" && role != "answer" || out == "" || in == "" || wait <= 0 {
		return errors.New("use -role offer|answer -out LOCAL.json -in PEER.json")
	}
	options := []ice.AgentOption{
		ice.WithNetworkTypes([]ice.NetworkType{ice.NetworkTypeUDP4, ice.NetworkTypeUDP6}),
		ice.WithMulticastDNSMode(ice.MulticastDNSModeDisabled),
	}
	candidateTypes := []ice.CandidateType{ice.CandidateTypeHost}
	if stunServer != "" {
		server, err := stun.ParseURI(stunServer)
		if err != nil || server.Scheme != stun.SchemeTypeSTUN {
			return errors.New("provide a stun: URI for UDP address discovery")
		}
		candidateTypes = append(candidateTypes, ice.CandidateTypeServerReflexive)
		options = append(options, ice.WithUrls([]*stun.URI{server}))
	}
	options = append(options, ice.WithCandidateTypes(candidateTypes))
	agent, err := ice.NewAgentWithOptions(options...)
	if err != nil {
		return err
	}
	defer agent.Close()

	local, err := gather(agent)
	if err != nil {
		return err
	}
	if err := writeExchange(out, local); err != nil {
		return err
	}
	fmt.Println("Exchange file ready. Transfer it directly to the other device and keep this process running.")

	exchangeContext, stopWaiting := context.WithTimeout(context.Background(), wait)
	defer stopWaiting()
	remote, err := readExchange(exchangeContext, in)
	if err != nil {
		return err
	}
	if remote.Ufrag == local.Ufrag {
		return errors.New("the peer file supplied is this instance’s own file")
	}
	for _, value := range remote.Candidates {
		candidate, err := ice.UnmarshalCandidate(value)
		if err != nil {
			return errors.New("the peer file contains an invalid candidate")
		}
		if err = agent.AddRemoteCandidate(candidate); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var connection *ice.Conn
	if role == "offer" {
		connection, err = agent.Dial(ctx, remote.Ufrag, remote.Password)
	} else {
		connection, err = agent.Accept(ctx, remote.Ufrag, remote.Password)
	}
	if err != nil {
		return fmt.Errorf("a direct UDP candidate pair could not be established: %w", err)
	}
	defer connection.Close()
	if err := exchangeChallenge(connection, role); err != nil {
		return err
	}
	pair, err := agent.GetSelectedCandidatePair()
	if err != nil {
		return err
	}
	if pair == nil {
		return errors.New("the confirmed UDP connection has no selected candidate pair")
	}
	fmt.Printf("Direct UDP round trip verified. Local %s, peer %s, protocol %s.\n",
		pair.Local.Type(), pair.Remote.Type(), pair.Local.NetworkType())
	return nil
}

func gather(agent *ice.Agent) (exchange, error) {
	complete := make(chan struct{})
	if err := agent.OnCandidate(func(candidate ice.Candidate) {
		if candidate == nil {
			close(complete)
		}
	}); err != nil {
		return exchange{}, err
	}
	if err := agent.GatherCandidates(); err != nil {
		return exchange{}, err
	}
	select {
	case <-complete:
	case <-time.After(15 * time.Second):
		return exchange{}, errors.New("STUN candidate discovery did not finish")
	}
	ufrag, password, err := agent.GetLocalUserCredentials()
	if err != nil {
		return exchange{}, err
	}
	candidates, err := agent.GetLocalCandidates()
	if err != nil {
		return exchange{}, err
	}
	local := exchange{Ufrag: ufrag, Password: password}
	counts := map[ice.CandidateType]int{}
	for _, candidate := range candidates {
		local.Candidates = append(local.Candidates, candidate.Marshal())
		counts[candidate.Type()]++
	}
	fmt.Printf("UDP candidates: local %d, public mappings %d.\n",
		counts[ice.CandidateTypeHost], counts[ice.CandidateTypeServerReflexive])
	if len(local.Candidates) == 0 {
		return exchange{}, errors.New("this device has no UDP candidates")
	}
	return local, nil
}

func writeExchange(path string, local exchange) error {
	data, err := json.MarshalIndent(local, "", "  ")
	if err != nil {
		return err
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return errors.New("the local exchange file must be a new path")
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".linkdesk-ice-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func readExchange(ctx context.Context, path string) (exchange, error) {
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	for {
		file, err := os.Open(path)
		if err == nil {
			var remote exchange
			err := json.NewDecoder(io.LimitReader(file, 65536)).Decode(&remote)
			file.Close()
			if err != nil || len(remote.Ufrag) < 4 || len(remote.Password) < 22 ||
				len(remote.Candidates) < 1 || len(remote.Candidates) > 64 {
				return exchange{}, errors.New("the peer exchange file is incomplete or invalid")
			}
			return remote, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return exchange{}, err
		}
		select {
		case <-ctx.Done():
			return exchange{}, errors.New("the peer file did not arrive in time")
		case <-ticker.C:
		}
	}
}

func exchangeChallenge(connection net.Conn, role string) error {
	if err := connection.SetDeadline(time.Now().Add(8 * time.Second)); err != nil {
		return err
	}
	challenge := make([]byte, 24)
	if role == "answer" {
		if _, err := io.ReadFull(connection, challenge); err != nil {
			return fmt.Errorf("peer probe did not arrive: %w", err)
		}
		if _, err := connection.Write(challenge); err != nil {
			return err
		}
		// Wait for the peer to confirm the echo before either side closes.
		var ack [1]byte
		if _, err := io.ReadFull(connection, ack[:]); err != nil || ack[0] != 1 {
			return errors.New("peer did not confirm the UDP round trip")
		}
		return nil
	}
	if _, err := rand.Read(challenge); err != nil {
		return err
	}
	if _, err := connection.Write(challenge); err != nil {
		return err
	}
	echo := make([]byte, len(challenge))
	if _, err := io.ReadFull(connection, echo); err != nil {
		return fmt.Errorf("peer echo did not arrive: %w", err)
	}
	if !bytes.Equal(challenge, echo) {
		return errors.New("peer echo does not match the probe")
	}
	_, err := connection.Write([]byte{1})
	return err
}

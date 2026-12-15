package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalIPv6SingleCode(t *testing.T) {
	if os.Getenv("LINKDESK_TEST_IPV6") != "1" {
		t.Skip("requires a local global IPv6 address and unused TCP port 48108")
	}
	testLocalSingleCode(t, "IPv6")
}

func TestLocalIPv4SingleCode(t *testing.T) {
	if os.Getenv("LINKDESK_TEST_IPV4") != "1" {
		t.Skip("requires IPv4 and unused invitation and client ports")
	}
	testLocalSingleCode(t, "IPv4")
}

func testLocalSingleCode(t *testing.T, family string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	fixture := filepath.Join(t.TempDir(), "source.txt")
	content := bytes.Repeat([]byte("LinkDesk transfer\n"), 10000)
	if err := os.WriteFile(fixture, content, 0600); err != nil {
		t.Fatal(err)
	}
	shared, err := openSharedFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	defer shared.file.Close()
	uploadPath := filepath.Join(t.TempDir(), "received.txt")
	permissions := filePermissions{shared: shared, uploads: &uploadSink{destination: uploadPath, resumeCache: t.TempDir()}}
	hostEvents, hostDone := make(chan event, 4), make(chan error, 1)
	go func() {
		hostDone <- runLocalHost(ctx, func(state, value string) {
			hostEvents <- event{state, value}
		}, permissions, "", family == "IPv4")
	}()
	var invitation, previousOffer string
	for attempt := 0; attempt < 2; attempt++ {
		select {
		case evt := <-hostEvents:
			if evt.State != "offer" || !strings.HasPrefix(evt.Value, reconnectCode) {
				t.Fatalf("missing invitation: %s", evt.State)
			}
			if attempt == 0 {
				invitation = evt.Value
			} else if invitation != evt.Value {
				t.Fatal("reconnect requires a new code")
			}
		case err := <-hostDone:
			t.Fatalf("host stopped before invitation: %v", err)
		case <-ctx.Done():
			t.Fatal("timed out waiting for invitation")
		}
		client, err := parseSignalCode(invitation)
		if err != nil {
			t.Fatal(err)
		}
		freshOffer, err := client.fetch(ctx, "offer", false)
		if err != nil || freshOffer == previousOffer {
			t.Fatalf("did not get new ICE offer: %v", err)
		}
		previousOffer = freshOffer
		checkLocalClient(t, ctx, invitation, hostEvents, hostDone, content, fixture, uploadPath, attempt == 0, family)
	}
	cancel()
	<-hostDone
	client, err := parseSignalCode(invitation)
	if err != nil {
		t.Fatal(err)
	}
	afterStop, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	if _, err := client.fetch(afterStop, "offer", false); err == nil {
		t.Fatal("invitation still reachable after the host closed it")
	}
}

func checkLocalClient(t *testing.T, ctx context.Context, invitation string, hostEvents <-chan event,
	hostDone <-chan error, content []byte, fixture, uploadPath string, firstUpload bool, family string,
) {
	t.Helper()
	clientCtx, disconnect := context.WithCancel(ctx)
	defer disconnect()
	input := make(chan string, 1)
	input <- invitation
	clientReports := make(chan event, 2)
	clientDone := make(chan error, 1)
	// Keep fixture ports below the OS's dynamic port range and separate from the live host.
	go func() {
		clientDone <- runSession(clientCtx, false, false, input, func(state, value string) {
			clientReports <- event{state, value}
		}, clientEndpoint{address: net.IPv4(127, 0, 0, 1), offset: -portOffset,
			commands: input})
	}()
	var clientEvents <-chan event = clientReports
	remainingHostEvents := hostEvents
	for remainingHostEvents != nil || clientEvents != nil {
		select {
		case evt := <-remainingHostEvents:
			if evt.State != "connected" || !strings.HasPrefix(evt.Value, family+" ") {
				t.Fatalf("host did not establish %s: %s", family, evt.State)
			}
			remainingHostEvents = nil
		case evt := <-clientEvents:
			if evt.State != "connected" || !strings.HasPrefix(evt.Value, family+" ") {
				t.Fatalf("controller did not connect directly from the invitation: %s", evt.State)
			}
			clientEvents = nil
		case err := <-hostDone:
			t.Fatalf("host stopped before direct connection: %v", err)
		case err := <-clientDone:
			t.Fatalf("controller stopped before direct connection: %v", err)
		case <-ctx.Done():
			t.Fatal("timed out waiting for IPv6 peers")
		}
	}
	destination := filepath.Join(t.TempDir(), "downloaded.txt")
	input <- destination
	if evt := waitFileResult(t, ctx, clientReports); evt.State != "fileComplete" {
		t.Fatalf("file transfer returned %s: %s", evt.State, evt.Value)
	}
	got, err := os.ReadFile(destination)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("unexpected file contents: %v", err)
	}
	upload := fixture
	if !firstUpload {
		// A different file must not overwrite the previous upload after reconnecting.
		upload = filepath.Join(t.TempDir(), "replacement.txt")
		if err := os.WriteFile(upload, []byte("replacement contents"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	command, err := json.Marshal(struct{ Upload string }{upload})
	if err != nil {
		t.Fatal(err)
	}
	input <- string(command)
	evt := waitFileResult(t, ctx, clientReports)
	if firstUpload && evt.State != "fileUploaded" ||
		!firstUpload && (evt.State != "fileError" || evt.Value != "uploadDestinationUsed") {
		t.Fatalf("unexpected upload response %s: %s", evt.State, evt.Value)
	}
	if firstUpload {
		select {
		case evt := <-hostEvents:
			if evt.State != "fileReceived" {
				t.Fatalf("unexpected host event %s", evt.State)
			}
		case <-ctx.Done():
			t.Fatal("missing upload receipt on host")
		}
	}
	got, err = os.ReadFile(uploadPath)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("uploaded contents did not match: %v", err)
	}
	disconnect()
	<-clientDone
}

func waitFileResult(t *testing.T, ctx context.Context, reports <-chan event) event {
	t.Helper()
	for {
		select {
		case evt := <-reports:
			if evt.State != "fileProgress" && evt.State != "fileVerifying" {
				return evt
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for file transfer")
		}
	}
}

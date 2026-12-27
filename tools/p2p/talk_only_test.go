package main

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

func TestTalkOnlyRefusesOtherProtocols(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	host := &desktopVoice{host: true, emit: func(state, value string) {
		if state != "voiceArmed" {
			t.Errorf("unexpected voice event %s", state)
		}
	}}
	// Even a grant for the different microphone mode must not make it usable.
	host.command("arm:2")
	session := host.attach(ctx, nil)
	defer host.detach(session)
	conn := resumeTestLink(t, ctx, func(stream *quic.Stream) { acceptTalkOnly(ctx, stream, session) })
	defer conn.CloseWithError(0, "")
	for _, tag := range []byte{0, 1, 2, fileRequest, fileUpload, clipboardRequest, clipboardUpload, voiceRequest} {
		stream, err := conn.OpenStreamSync(ctx)
		if err != nil {
			t.Fatal(err)
		}
		stream.SetDeadline(time.Now().Add(time.Second))
		if _, err = stream.Write([]byte{tag, voiceVersion, voiceMic}); err != nil {
			t.Fatal(err)
		}
		stream.Close()
		reply, err := io.ReadAll(io.LimitReader(stream, 2))
		if err != nil {
			t.Fatal(err)
		}
		if tag == voiceRequest {
			if len(reply) != 1 || reply[0] != voiceDenied {
				t.Fatal("mic request should be denied")
			}
		} else if len(reply) != 0 {
			t.Fatal("non-call request accepted")
		}
	}
}

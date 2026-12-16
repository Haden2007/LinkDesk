package main

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"os"
	"os/exec"
	"testing"
)

func TestVideoRecovery(t *testing.T) {
	helper := os.Getenv("LINKDESK_TEST_NANORS")
	if helper == "" {
		t.Skip("run tools/video-lab/Test-Recovery.ps1 to build the nanors fixture")
	}
	const blocks, shards = 1000, 40
	for _, size := range []int{992, 1072} {
		for _, mode := range []string{"random2", "random10", "burst10of500", "source5of250", "source10of500"} {
			for _, alpn := range []string{paddedVideoProtocol, wholeVideoProtocol} {
				rng := rand.New(rand.NewSource(51))
				d := newMediaDecoder(alpn, false)
				var meter videoDelivery
				body := bytes.Repeat([]byte{0xab}, size)
				var trace, expected bytes.Buffer
				sent, incomplete, missing := 0, 0, 0
				delivered := false
				send := mediaSender(alpn, 0, true, func(wire []byte) error {
					sent++
					// Fixed-length datagram bursts and equal source-byte bursts
					// differ when one media packet spans two datagrams.
					seq := binary.BigEndian.Uint32(wire[1:5])
					if (mode == "burst10of500" && (sent+16)%500 < 10) ||
						(mode == "source5of250" && (seq+8)%250 < 5) ||
						(mode == "source10of500" && (seq+16)%500 < 10) ||
						(mode == "random2" && rng.Intn(100) < 2) || (mode == "random10" && rng.Intn(100) < 10) {
						return nil
					}
					if _, packet := d.decode(wire); packet != nil {
						if delivered || !bytes.Equal(body, packet) {
							t.Fatal("invalid reassembly")
						}
						meter.record(seq)
						delivered = true
					}
					return nil
				})
				for block := range blocks {
					lost := 0
					for shard := range shards {
						delivered = false
						binary.BigEndian.PutUint32(body, uint32(block*shards+shard))
						if !send(body) {
							t.Fatal("send failed")
						}
						if delivered {
							trace.WriteByte('0')
						} else {
							trace.WriteByte('1')
							lost++
						}
					}
					trace.WriteByte('\n')
					missing += lost
					if lost > 0 {
						incomplete++
					}
					if lost > 8 {
						expected.WriteByte('0')
					} else {
						expected.WriteByte('1')
					}
				}
				n, gaps := meter.snapshot()
				if n < blocks*shards-128 || n > blocks*shards || int(gaps) > missing || missing-int(gaps) > blocks*shards-int(n) {
					t.Fatal("loss meter disagrees with trace")
				}
				cmd := exec.Command(helper)
				cmd.Stdin = &trace
				result, err := cmd.Output()
				if err != nil || !bytes.Equal(result, expected.Bytes()) {
					t.Fatalf("nanors recovery mismatch: %v", err)
				}
				failed := bytes.Count(result, []byte{'0'})
				t.Logf("%d %s %s missing=%d/%d incomplete=%d restored=%d unrecoverable=%d/%d", size, mode, alpn, missing, blocks*shards, incomplete, incomplete-failed, failed, blocks)
			}
		}
	}
}

//go:build linkdesk_video_lab

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

type labPhase struct {
	data  int
	paced bool
}

const labFrames = 480

func TestTabletVideo(t *testing.T) {
	if os.Getenv("LINKDESK_TABLET_LAB") != "1" {
		t.Skip("dedicated diagnostic app required")
	}
	helper := os.Getenv("LINKDESK_TEST_NANORS")
	if _, err := os.Stat(helper); err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 38467})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	listener.SetDeadline(time.Now().Add(45 * time.Second))
	t.Log("waiting for USB bootstrap")
	usb, err := listener.AcceptTCP()
	if err != nil {
		t.Fatal(err)
	}
	listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 145*time.Second)
	defer cancel()
	err = labConnect(ctx, usb, true, mediaRoute{}, func(conn *quic.Conn, path string) error {
		t.Log("QUIC path", path)
		var phases []labPhase
		layouts := []int{10, 15, 32}
		if os.Getenv("LINKDESK_LAB_RATE") == "1" {
			layouts = []int{5, 7, 9, 10}
		}
		if os.Getenv("LINKDESK_LAB_RATE") == "2" {
			layouts = []int{10, 15}
		}
		for _, data := range layouts {
			for _, paced := range []bool{false, true, true, false} {
				phases = append(phases, labPhase{data, paced})
			}
		}
		if os.Getenv("LINKDESK_LAB_SMOKE") == "1" {
			phases = phases[:1]
		}
		return runVideoLab(t, ctx, conn, phases, helper)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func runVideoLab(t *testing.T, ctx context.Context, conn *quic.Conn, phases []labPhase, helper string) error {
	n := len(phases) * labFrames
	if n > labLimit {
		return errors.New("too many frames")
	}
	s, err := conn.OpenStreamSync(ctx)
	if err != nil {
		return err
	}
	deadline, _ := ctx.Deadline()
	s.SetDeadline(deadline)
	if err = binary.Write(s, binary.BigEndian, uint32(n)); err != nil {
		return err
	}
	var flag [1]byte
	if _, err = io.ReadFull(s, flag[:]); err != nil {
		return err
	}
	starts := make([]time.Time, n)
	submitted := make([]uint64, n)
	submitUS := make([]int64, n)
	echoes := make([]time.Time, n)
	ready := make(chan struct{})
	feedback, end := context.WithCancel(ctx)
	defer end()
	go func() {
		defer close(ready)
		for {
			buf, err := conn.ReceiveDatagram(feedback)
			if err != nil {
				return
			}
			if len(buf) == 4 {
				id := int(binary.BigEndian.Uint32(buf))
				if id >= 0 && id < n && echoes[id].IsZero() {
					echoes[id] = traceTime()
				}
			}
		}
	}()
	submit := mediaSender(wholeVideoProtocol, 0, true, conn.SendDatagram)
	send := func(body []byte) bool {
		if !submit(body) {
			return false
		}
		id := binary.LittleEndian.Uint32(body[20:])
		shard := binary.LittleEndian.Uint32(body[28:]) >> 12 & 1023
		submitted[id] |= 1 << shard
		submitUS[id] = traceTime().Sub(starts[id]).Microseconds()
		return true
	}
	for round, p := range phases {
		if conn.Context().Err() != nil {
			return errors.New("disconnected")
		}
		q := make(chan videoPacket, videoQueuePackets)
		drained := make(chan struct{})
		go func() { defer close(drained); sendLiveVideo(q, send, p.paced) }()
		epoch := time.Now()
		for f := 0; f < labFrames; f++ {
			due := epoch.Add(time.Duration(f) * time.Second / 120)
			time.Sleep(time.Until(due))
			now := time.Now()
			if lag := now.Sub(due); lag >= time.Second/120 {
				epoch = epoch.Add(lag)
			}
			id := round*labFrames + f
			starts[id] = traceTime()
			for shard := 0; shard < p.data+(p.data+4)/5; shard++ {
				body := make([]byte, 992)
				body[0] = 0x90
				binary.LittleEndian.PutUint32(body[20:], uint32(id))
				binary.LittleEndian.PutUint32(body[28:], uint32(p.data)<<22|uint32(shard)<<12|20<<4)
				body[len(body)-1] = byte(shard + 1)
				enqueueVideo(q, videoPacket{body, now, videoMaxAge})
			}
		}
		close(q)
		<-drained
		t.Logf("phase=%d data=%d paced=%t RTT=%v", round, p.data, p.paced, conn.ConnectionStats().SmoothedRTT)
	}
	time.Sleep(450 * time.Millisecond)
	end()
	<-ready
	if _, err = s.Write([]byte{2}); err != nil {
		return err
	}
	samples := make([]labSample, n)
	if err = binary.Read(s, binary.BigEndian, samples); err != nil {
		return err
	}
	if _, err = s.Write([]byte{3}); err != nil {
		return err
	}
	if file := os.Getenv("LINKDESK_LAB_CSV"); file != "" {
		if err := writeLabCSV(file, phases, starts, echoes, submitted, submitUS, samples); err != nil {
			return err
		}
	}
	var summaryErr error
	for i, p := range phases {
		lo, hi := i*labFrames, (i+1)*labFrames
		local, transit, abandoned := 0, 0, 0
		var delays []int64
		for j := lo; j < hi; j++ {
			if samples[j].Mask&^submitted[j] != 0 {
				return errors.New("unsent packet reported")
			}
			local += p.data + (p.data+4)/5 - bits.OnesCount64(submitted[j])
			transit += bits.OnesCount64(submitted[j] &^ samples[j].Mask)
			if submitted[j] != 0 {
				delays = append(delays, submitUS[j])
			}
			if bits.OnesCount64(submitted[j]) < p.data {
				abandoned++
			}
		}
		t.Logf("local=%d afterSubmit=%d incompleteAtSource=%d submitMS=%s", local, transit, abandoned, labStats(delays))
		if err = labSummary(t, helper, p, samples[lo:hi], starts[lo:hi], echoes[lo:hi]); err != nil {
			summaryErr = errors.Join(summaryErr, fmt.Errorf("phase %d: %w", i, err))
		}
	}
	return summaryErr
}

// Numeric, relative observations only. Exclude address, peer and ticket data.
func writeLabCSV(path string, phases []labPhase, starts, echoes []time.Time, submitted []uint64, submitUS []int64, samples []labSample) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	out := csv.NewWriter(f)
	if err := out.Write([]string{"phase", "data", "parity", "paced", "frame", "produced_us", "submit_us", "submitted_mask", "received_mask", "first_rx_us", "ready_rx_us", "echo_us"}); err != nil {
		return err
	}
	for i, s := range samples {
		p := phases[i/labFrames]
		echo := ""
		if !echoes[i].IsZero() {
			echo = strconv.FormatInt(echoes[i].Sub(starts[i]).Microseconds(), 10)
		}
		if err := out.Write([]string{
			strconv.Itoa(i / labFrames), strconv.Itoa(p.data), strconv.Itoa((p.data + 4) / 5), strconv.FormatBool(p.paced), strconv.Itoa(i),
			strconv.FormatInt(starts[i].Sub(starts[0]).Microseconds(), 10), strconv.FormatInt(submitUS[i], 10),
			strconv.FormatUint(submitted[i], 10), strconv.FormatUint(s.Mask, 10),
			strconv.FormatInt(s.First, 10), strconv.FormatInt(s.Ready, 10), echo,
		}); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}

func labStats(v []int64) string {
	if len(v) == 0 {
		return "n/a"
	}
	slices.Sort(v)
	return fmt.Sprintf("%.2f/%.2f/%.2f", float64(v[len(v)/2])/1000, float64(v[len(v)*95/100])/1000, float64(v[len(v)-1])/1000)
}

func labSummary(t *testing.T, helper string, p labPhase, samples []labSample, starts, echoes []time.Time) error {
	parity := (p.data + 4) / 5
	shards := p.data + parity
	var masks bytes.Buffer
	var span, echo, arrivals, gaps []int64
	missing, repaired, failed := 0, 0, 0
	for i, s := range samples {
		if s.Mask>>shards != 0 {
			return errors.New("invalid mask")
		}
		for b := 0; b < shards; b++ {
			if s.Mask&(1<<b) == 0 {
				missing++
				masks.WriteByte('1')
			} else {
				masks.WriteByte('0')
			}
		}
		masks.WriteByte('\n')
		if (s.Ready != 0) != (bits.OnesCount64(s.Mask) >= p.data) {
			return errors.New("invalid arrival")
		}
		if s.Ready != 0 {
			arrivals = append(arrivals, s.Ready)
			span = append(span, s.Ready-s.First)
			if !echoes[i].IsZero() {
				echo = append(echo, echoes[i].Sub(starts[i]).Microseconds())
			}
		}
	}
	slices.Sort(arrivals)
	for i := 1; i < len(arrivals); i++ {
		gaps = append(gaps, arrivals[i]-arrivals[i-1])
	}
	cmd := exec.Command(helper, strconv.Itoa(p.data), strconv.Itoa(parity))
	cmd.Stdin = &masks
	result, err := cmd.Output()
	if err != nil {
		return err
	}
	if len(result) != len(samples) {
		return errors.New("unexpected nanors output")
	}
	for i, r := range result {
		if (r == '1') != (samples[i].Ready != 0) {
			return errors.New("recovery mismatch")
		}
		if r == '0' {
			failed++
		} else if samples[i].Mask&((1<<p.data)-1) != (1<<p.data)-1 {
			repaired++
		}
	}
	t.Logf("layout=%d+%d paced=%t lost=%d/%d repaired=%d failed=%d/%d echo=%d echoMS=%s spanMS=%s gapsMS=%s", p.data, parity, p.paced, missing, shards*len(samples), repaired, failed, len(samples), len(echo), labStats(echo), labStats(span), labStats(gaps))
	if len(echo) == 0 {
		return errors.New("no data echoes")
	}
	return nil
}

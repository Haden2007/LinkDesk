//go:build linkdesk_video_lab

package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math/bits"
	"net"
	"time"

	"github.com/pion/ice/v4"
	"github.com/quic-go/quic-go"
)

// Dedicated synthetic benchmark. No desktop, audio, file service or input.
// USB loopback carries only the one-use ticket. All measurements use QUIC.
const labSocket = "127.0.0.1:38467"
const labLimit = 14400

type labSample struct {
	Mask  uint64
	Ready int64 // microseconds since receiver started, zero if not recoverable
	First int64
}

func labConnect(ctx context.Context, usb net.Conn, host bool, route mediaRoute, run func(*quic.Conn, string) error) error {
	defer usb.Close()
	usb.SetDeadline(time.Now().Add(24 * time.Second))
	finish := context.AfterFunc(ctx, func() { usb.Close() })
	defer finish()
	agent, err := newAgent(dualUDP, stunServer, route.ice...)
	if err != nil {
		return errors.New("agent")
	}
	defer agent.Close()
	local, err := gather(ctx, agent, dualUDP)
	if err != nil {
		return errors.New("gather")
	}
	cert, pin, err := certificate()
	if err != nil {
		return errors.New("certificate")
	}
	local.Pin = pin
	local.prefer(ice.NetworkTypeUDP4)
	if json.NewEncoder(usb).Encode(local) != nil {
		return errors.New("ticket send")
	}
	var peer ticket
	if json.NewDecoder(io.LimitReader(usb, 32768)).Decode(&peer) != nil || len(peer.Candidates)+len(peer.AlternateCandidates) > 48 {
		return errors.New("ticket receive")
	}
	usb.Close()
	check, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	conn, path, err := connect(check, agent, host, dualUDP, local, peer, cert, directQUICConfig(!host), nil)
	if err != nil {
		return errors.New("ICE/QUIC")
	}
	defer conn.CloseWithError(0, "")
	if conn.ConnectionState().TLS.NegotiatedProtocol != wholeVideoProtocol {
		return errors.New("protocol")
	}
	return run(conn, path)
}

func labRead(ctx context.Context, conn *quic.Conn, tell func(string)) error {
	s, err := conn.AcceptStream(ctx)
	if err != nil {
		return errors.New("setup")
	}
	deadline, _ := ctx.Deadline()
	s.SetDeadline(deadline)
	var buf [4]byte
	if _, err = io.ReadFull(s, buf[:]); err != nil {
		return errors.New("count")
	}
	count := int(binary.BigEndian.Uint32(buf[:]))
	if count < 1 || count > labLimit {
		return errors.New("limit")
	}
	samples := make([]labSample, count)
	done := make(chan struct{})
	recv, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		defer close(done)
		dec := newMediaDecoder(wholeVideoProtocol, false)
		origin := time.Now()
		for {
			wire, err := conn.ReceiveDatagram(recv)
			if err != nil {
				return
			}
			now := time.Since(origin).Microseconds() + 1
			index, p := dec.decode(wire)
			if index != 0 || len(p) < 32 || p[0] != 0x90 {
				continue
			}
			frame := int(binary.LittleEndian.Uint32(p[20:24]))
			fec := binary.LittleEndian.Uint32(p[28:32])
			data, shard := int(fec>>22), int(fec>>12&1023)
			if frame >= count || shard >= 64 || data == 0 || data > 64 {
				continue
			}
			sample := &samples[frame]
			if sample.First == 0 {
				sample.First = now
			}
			if sample.Mask&(uint64(1)<<shard) != 0 {
				continue
			}
			sample.Mask |= uint64(1) << shard
			if sample.Ready == 0 && bits.OnesCount64(sample.Mask) >= data {
				sample.Ready = now
				ack := binary.BigEndian.AppendUint32(nil, uint32(frame))
				conn.SendDatagram(ack)
			}
		}
	}()
	if _, err = s.Write([]byte{1}); err != nil {
		return errors.New("ready")
	}
	tell("receiving")
	if _, err = io.ReadFull(s, buf[:1]); err != nil {
		return errors.New("interrupted")
	}
	stop()
	<-done
	if binary.Write(s, binary.BigEndian, samples) != nil {
		return errors.New("report")
	}
	if _, err = io.ReadFull(s, buf[:1]); err != nil {
		return errors.New("finish")
	}
	return nil
}

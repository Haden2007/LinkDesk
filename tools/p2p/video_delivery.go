package main

import (
	"math/bits"
	"sync"
)

// Count original media packets after tunnel reassembly and before decoder FEC.
// Keep the latest 64 positions undecided so reordered packets and duplicates
// don't cause transient loss spikes. A session gets its own sequence space.
type videoDelivery struct {
	mu             sync.Mutex
	newest         uint32
	width          int
	seen           uint64
	total, missing uint64
}

func (v *videoDelivery) record(seq uint32) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.width == 0 {
		v.newest, v.width, v.seen = seq, 1, 1
		return
	}
	delta := int64(int32(seq - v.newest))
	if delta <= 0 {
		if -delta < int64(v.width) {
			v.seen |= 1 << (-delta)
		}
		return
	}
	if settled := delta + int64(v.width) - 64; settled > 0 {
		received := bits.OnesCount64(v.seen >> max(0, 64-delta))
		v.total += uint64(settled)
		v.missing += uint64(settled) - uint64(received)
		v.width = 64
	} else {
		v.width += int(delta)
	}
	v.seen = v.seen<<delta | 1
	v.newest = seq
}

func (v *videoDelivery) snapshot() (uint64, uint64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.total, v.missing
}

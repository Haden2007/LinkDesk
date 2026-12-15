package main

import (
	"sync"
	"time"
)

// A device-list probe already authenticated the offer and its signaling round.
// Reuse that exact pair once if the user immediately opens the saved device.
type fixedOfferCache struct {
	sync.Mutex
	code   string
	wire   string
	signal *signalClient
	until  time.Time
	epoch  uint64
}

func (c *fixedOfferCache) beginProbe() uint64 {
	c.Lock()
	defer c.Unlock()
	c.epoch++
	return c.epoch
}

func (c *fixedOfferCache) finishProbe(epoch uint64, code, wire string, signal *signalClient, now time.Time) {
	c.Lock()
	defer c.Unlock()
	if epoch != c.epoch {
		return
	}
	c.code, c.wire, c.signal = code, wire, signal
	c.until = now.Add(12 * time.Second)
}

func (c *fixedOfferCache) take(code string, now time.Time) (string, *signalClient) {
	c.Lock()
	defer c.Unlock()
	c.epoch++ // A concurrent read must not put a consumed offer back.
	wire, signal := c.wire, c.signal
	match := code == c.code && now.Before(c.until)
	c.code, c.wire, c.signal = "", "", nil
	if !match {
		return "", nil
	}
	return wire, signal
}

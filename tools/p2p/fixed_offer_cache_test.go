package main

import (
	"testing"
	"time"
)

func TestFixedOfferCanBeTakenOnceForItsOwnInvitation(t *testing.T) {
	now := time.Now()
	signal := &signalClient{round: "current"}
	var cache fixedOfferCache
	store := func() { cache.finishProbe(cache.beginProbe(), "paired", "offer", signal, now) }
	store()
	inFlight := cache.beginProbe()
	if wire, client := cache.take("paired", now.Add(time.Second)); wire != "offer" || client != signal {
		t.Fatal("fresh authenticated round lost")
	}
	cache.finishProbe(inFlight, "paired", "taken", signal, now)
	if _, client := cache.take("paired", now); client != nil {
		t.Fatal("in-flight probe restored a consumed offer")
	}
	store()
	if _, client := cache.take("other device", now); client != nil {
		t.Fatal("reused another device's offer")
	}
	store()
	if _, client := cache.take("paired", now.Add(12*time.Second)); client != nil {
		t.Fatal("expired offer reused")
	}
	store()
	cache.finishProbe(cache.beginProbe(), "", "", nil, now)
	if _, client := cache.take("paired", now); client != nil {
		t.Fatal("offer reused after the coordinator withdrew it")
	}
}

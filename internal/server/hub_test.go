package server

import (
	"testing"
	"time"
)

// A client that never reads must not delay publishing: this froze the
// previous version for everyone. It must also learn that it missed events.
func TestStalledClientDelaysNobody(t *testing.T) {
	h := newHub()
	stalled, live := h.subscribe(), h.subscribe()
	stalled.lost.Store(false)
	<-live.ch
	begin := time.Now()
	for i := 0; i < 10000; i++ {
		h.publish("x", i)
		<-live.ch
	}
	if d := time.Since(begin); d > 2*time.Second {
		t.Fatalf("took %v", d)
	}
	if !stalled.lost.Load() {
		t.Error("the stalled client was not told to start again")
	}
}

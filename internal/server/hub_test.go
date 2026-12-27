package server

import (
	"testing"
	"time"
)

// A client that never reads must not delay publishing: this froze the
// previous version for everyone.
func TestStalledClientDelaysNobody(t *testing.T) {
	h := newHub()
	h.subscribe() // never read
	live := h.subscribe()
	got := 0
	begin := time.Now()
	for i := 0; i < 10000; i++ {
		h.publish("x", i)
		<-live
		got++
	}
	if d := time.Since(begin); got != 10000 || d > 2*time.Second {
		t.Fatalf("delivered %d in %v", got, d)
	}
}

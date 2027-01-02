package radio

import (
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yegors/co-atc/internal/sdr"
)

// Every channel gets every transform once, however many there are.
func TestCrowd(t *testing.T) {
	r := newRadio(sdr.Info{ID: "x"}, Config{}, slog.Default())
	r.center, r.rate = 125000000, 2400000
	const n = 101
	var got [n]atomic.Int64
	for i := range n {
		r.bands[&bandTap{freq: 124e6 + float64(i)*20e3, rate: 16000, pass: 8000, fn: func(z []complex64, _ time.Time) { got[i].Add(int64(len(z))) }}] = struct{}{}
	}
	r.taps.Lock()
	x := make([]complex64, 4800)
	for seq := range 50 {
		r.serve([]moment{{x: x, seq: 2 * seq}, {x: x, seq: 2*seq + 1}})
	}
	r.taps.Unlock()
	for i := range got {
		if v := got[i].Load(); v != got[0].Load() || v == 0 {
			t.Fatalf("channel %d got %d samples, the first %d", i, v, got[0].Load())
		}
	}
}

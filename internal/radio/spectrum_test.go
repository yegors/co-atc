package radio

import (
	"math"
	"testing"
	"time"
)

func TestZoomedSpectrum(t *testing.T) {
	s := newSpectrum()
	all, part := s.subscribe(), s.subscribe()
	part.Zoom(100.5e6, 100.7e6)
	x := make([]complex64, 20000) // 10 MS/s, 500 Hz per bin
	x[1200] = 20000               // full scale at +600 kHz
	s.last = time.Now().Add(-time.Second)
	s.add(x, 100e6, 10e6, 1)
	loudest := func(f Spectrum) float64 {
		best := 0
		for i, b := range f.Bins {
			if b > f.Bins[best] {
				best = i
			}
		}
		return f.Lo + (float64(best)+.5)*(f.Hi-f.Lo)/float64(len(f.Bins))
	}
	f := <-all.C
	if len(f.Bins) != 2048 || len(f.Overview) != 512 || math.Abs(loudest(f)-100.6e6) > 5000 {
		t.Error(len(f.Bins), loudest(f))
	}
	f = <-part.C
	if len(f.Bins) != 400 || f.Lo != 100.5e6 || math.Abs(loudest(f)-100.6e6) > 800 {
		t.Error(len(f.Bins), f.Lo, f.Hi, loudest(f))
	}
	part.Close()
	if len(s.subs) != 1 {
		t.Error("still subscribed")
	}
}

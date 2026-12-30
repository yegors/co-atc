package radio

import (
	"math"
	"sync"
	"time"
)

// Spectrum is one display frame: power per bin in dB relative to full scale,
// lowest frequency first, 0 = -140 dB, half a dB per step.
type Spectrum struct {
	Lo, Hi   float64 // hertz covered by Bins
	Center   uint64  // of the whole window
	Rate     uint32
	Bins     []uint8
	Overview []uint8 // the whole window, coarse
}

const (
	spectrumBins   = 2048
	overviewBins   = 512
	spectrumPeriod = 50 * time.Millisecond
)

// View is one viewer, who may look at a part of the window in more detail.
type View struct {
	C      <-chan Spectrum
	ch     chan Spectrum
	s      *spectrum
	lo, hi float64 // 0 = everything
}

// Zoom selects a range in hertz; lo >= hi shows everything.
func (v *View) Zoom(lo, hi float64) {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	v.lo, v.hi = lo, hi
}

func (v *View) Close() {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	delete(v.s.subs, v)
}

type spectrum struct {
	acc   []float32
	count int
	last  time.Time

	mu   sync.Mutex
	subs map[*View]struct{}
}

func newSpectrum() *spectrum { return &spectrum{subs: map[*View]struct{}{}} }

func (s *spectrum) subscribe() *View {
	ch := make(chan Spectrum, 2)
	v := &View{C: ch, ch: ch, s: s}
	s.mu.Lock()
	s.subs[v] = struct{}{}
	s.mu.Unlock()
	return v
}

// reduce turns the bins from a to b of the accumulator into at most w levels.
func (s *spectrum) reduce(a, b, w int, scale float64) []uint8 {
	n := len(s.acc)
	w = max(1, min(w, b-a))
	out := make([]uint8, w)
	for i := range out {
		// The strongest bin in each column keeps narrow signals visible.
		var peak float32
		for k := a + i*(b-a)/w; k < a+(i+1)*(b-a)/w; k++ {
			peak = max(peak, s.acc[(k+n/2)%n])
		}
		db := 10 * math.Log10(float64(peak)*scale+1e-20)
		out[i] = uint8(max(0, min(255, (db+140)*2)))
	}
	return out
}

// add accumulates one FFT frame and emits a display frame when due. It costs
// nothing while nobody is watching.
func (s *spectrum) add(x []complex64, center uint64, rate uint32, skew float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.subs) == 0 {
		return
	}
	n := len(x)
	if len(s.acc) != n {
		s.acc, s.count = make([]float32, n), 0
	}
	if s.count == 0 {
		clear(s.acc)
	}
	// A Hann window is a three-tap filter across the bins, so the window can
	// be applied after the transform the channelizer has already done.
	prev, cur := x[n-1], x[0]
	for i := 0; i < n; i++ {
		next := x[0]
		if i+1 < n {
			next = x[i+1]
		}
		re := 0.5*real(cur) - 0.25*(real(prev)+real(next))
		im := 0.5*imag(cur) - 0.25*(imag(prev)+imag(next))
		s.acc[i] += re*re + im*im
		prev, cur = cur, next
	}
	s.count++
	now := time.Now()
	if now.Sub(s.last) < spectrumPeriod {
		return
	}
	s.last = now
	// Hann windowing halves the amplitude of a tone.
	scale := 4 / (float64(s.count) * float64(n) * float64(n))
	span := float64(rate) / skew // the clock is not exact
	bin, bottom := span/float64(n), float64(center)-span/2
	overview := s.reduce(0, n, overviewBins, scale)
	for v := range s.subs {
		a, b := 0, n
		if v.hi > v.lo {
			a, b = max(0, int((v.lo-bottom)/bin)), min(n, int(math.Ceil((v.hi-bottom)/bin)))
			if b-a < 16 { // the radio has been tuned elsewhere
				a, b = 0, n
			}
		}
		out := Spectrum{Lo: bottom + float64(a)*bin, Hi: bottom + float64(b)*bin, Center: center, Rate: rate, Bins: s.reduce(a, b, spectrumBins, scale), Overview: overview}
		select {
		case v.ch <- out:
		default: // a slow viewer skips frames
		}
	}
	s.count = 0
}

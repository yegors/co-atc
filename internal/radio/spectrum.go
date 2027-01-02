package radio

import (
	"math"
	"sync"
	"time"

	"github.com/yegors/co-atc/internal/dsp"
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
	coarse bool    // only the overview is wanted
}

// Zoom selects a range in hertz; lo >= hi shows everything.
func (v *View) Zoom(lo, hi float64) {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	v.lo, v.hi = lo, hi
}

// Coarse leaves out the fine bins: only the overview of the window is sent.
func (v *View) Coarse() {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	v.coarse = true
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
	half := n / 2
	w = max(1, min(w, b-a))
	out := make([]uint8, w)
	for i := range out {
		// The strongest bin in each column keeps narrow signals visible. The
		// transform begins with the middle of the window.
		lo, hi := a+i*(b-a)/w, a+(i+1)*(b-a)/w
		var peak float32
		if lo < n-half {
			peak = dsp.Max(s.acc[lo+half : min(hi+half, n)])
		}
		if hi > n-half {
			peak = max(peak, dsp.Max(s.acc[max(lo+half-n, 0):hi+half-n]))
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
	dsp.AddHann(s.acc, x)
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
		out := Spectrum{Lo: bottom + float64(a)*bin, Hi: bottom + float64(b)*bin, Center: center, Rate: rate, Overview: overview}
		if !v.coarse {
			out.Bins = s.reduce(a, b, spectrumBins, scale)
		}
		select {
		case v.ch <- out:
		default: // a slow viewer skips frames
		}
	}
	s.count = 0
}

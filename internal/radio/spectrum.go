package radio

import (
	"math"
	"sync"
	"time"
)

// Spectrum is one display frame: power per bin in dB relative to full scale,
// lowest frequency first.
type Spectrum struct {
	Center uint64
	Rate   uint32
	Bins   []uint8 // 0 = -140 dB, half a dB per step
}

const (
	spectrumBins   = 2048
	spectrumPeriod = 66 * time.Millisecond
)

type spectrum struct {
	acc   []float32
	count int
	last  time.Time

	mu   sync.Mutex
	subs map[chan Spectrum]struct{}
}

func newSpectrum() *spectrum { return &spectrum{subs: map[chan Spectrum]struct{}{}} }

func (s *spectrum) subscribe() (<-chan Spectrum, func()) {
	ch := make(chan Spectrum, 2)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() { s.mu.Lock(); delete(s.subs, ch); s.mu.Unlock() }
}

// add accumulates one FFT frame and emits a display frame when due. It costs
// nothing while nobody is watching.
func (s *spectrum) add(x []complex64, center uint64, rate uint32) {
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
	w := min(spectrumBins, n)
	out := Spectrum{Center: center, Rate: rate, Bins: make([]uint8, w)}
	// Hann windowing halves the amplitude of a tone.
	scale := 4 / (float64(s.count) * float64(n) * float64(n))
	for i := range out.Bins {
		// The strongest bin in each column keeps narrow signals visible.
		var peak float32
		for k := i * n / w; k < (i+1)*n/w; k++ {
			peak = max(peak, s.acc[(k+n/2)%n])
		}
		db := 10 * math.Log10(float64(peak)*scale+1e-20)
		out.Bins[i] = uint8(max(0, min(255, (db+140)*2)))
	}
	s.count = 0
	for ch := range s.subs {
		select {
		case ch <- out:
		default: // a slow viewer skips frames
		}
	}
}

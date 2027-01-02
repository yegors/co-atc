package dsp

import (
	"fmt"
	"math"
	"slices"
	"sync"
)

// BinHz is the frequency resolution of a Bank. One transform covers 2 ms and
// a new one starts every millisecond.
const BinHz = 500

// Bank splits a wideband stream into any number of narrow ones.
//
// It is an overlap-save filter bank: one FFT per millisecond is shared by
// every consumer, and each Slice only pays for a small inverse FFT of its own
// bins. Because bins are a whole number of hertz, output rates are exact.
// Ideas on fast-convolution channelizers: M. Borgerding, "Turning Overlap-Save
// into a Multiband Mixing, Downsampling Filter Bank", IEEE SPM, March 2006.
type Bank struct {
	Rate int
	n    int
	in   []complex64 // what the next transform begins with
	seq  int
	fft  *FFT
	// Transforms do not depend on each other, so those of one block can run at
	// the same time. Without vector instructions a radio of 20 MS/s is too much
	// for a single processor core; with them, sharing costs more than it brings.
	lanes int
	own   Frames
}

func NewBank(rate int) (*Bank, error) {
	if rate%1000 != 0 {
		return nil, fmt.Errorf("sample rate %d is not a whole number of kHz", rate)
	}
	n := rate / BinHz
	f, err := NewFFT(n)
	if err != nil {
		return nil, err
	}
	b := &Bank{Rate: rate, n: n, in: make([]complex64, n/2, n), fft: f, lanes: 1}
	if !fast {
		b.lanes = 4
	}
	return b, nil
}

// Pending returns how many samples wait for the next transform.
func (b *Bank) Pending() int { return len(b.in) - b.n/2 }

// Frames are the transforms completed by one block of samples.
type Frames struct {
	IQ  []complex64   // a copy of the samples themselves
	Seq int           // number of the first
	X   [][]complex64 // valid until the Frames are used again
	all [][]complex64
	buf []complex64
}

// Transform feeds samples and puts the completed transforms into out. Frames
// of earlier calls stay untouched, so they may be in use meanwhile.
func (b *Bank) Transform(iq []complex64, out *Frames) {
	// Everything lies in one piece, so that each transform reads its samples
	// where they are.
	out.buf = append(append(out.buf[:0], b.in...), iq...)
	out.IQ = out.buf[len(b.in):]
	out.Seq, out.X = b.seq, out.X[:0]
	count := max(0, 2*len(out.buf)/b.n-1)
	for len(out.all) < count {
		out.all = append(out.all, make([]complex64, b.n))
	}
	out.X = append(out.X, out.all[:count]...)
	lane := func(from int) {
		for k := from; k < count; k += b.lanes {
			b.fft.From(out.X[k], out.buf[k*(b.n/2):])
		}
	}
	var others sync.WaitGroup
	for i := 1; i < min(count, b.lanes); i++ {
		others.Add(1)
		go func() { defer others.Done(); lane(i) }()
	}
	lane(0)
	others.Wait()
	b.seq += count
	b.in = append(b.in[:0], out.buf[count*(b.n/2):]...)
}

// Process feeds samples and calls frame for each completed transform.
func (b *Bank) Process(iq []complex64, frame func(x []complex64, seq int)) {
	b.Transform(iq, &b.own)
	for i, x := range b.own.X {
		frame(x, b.own.Seq+i)
	}
}

// Slice extracts one band from a Bank's frames at a lower rate.
type Slice struct {
	Rate   int
	inRate int
	n, m   int
	h      []complex64
	minus  []complex64 // -h
	fft    *FFT
	buf    []complex64
	out    []complex64
	hz     float64
	shift  int
	osc    complex128
	step   complex128
}

// NewSlice prepares extraction of `rate` samples per second with a flat
// passband of about `pass` hertz.
func NewSlice(inRate, rate int, pass float64) (*Slice, error) {
	if rate%1000 != 0 || rate > inRate || rate < 1000 {
		return nil, fmt.Errorf("output rate %d must be a multiple of 1000 and at most %d", rate, inRate)
	}
	m := rate / BinHz
	f, err := NewFFT(m)
	if err != nil {
		return nil, err
	}
	s := &Slice{Rate: rate, inRate: inRate, n: inRate / BinHz, m: m, fft: f, buf: make([]complex64, m), out: make([]complex64, m), osc: 1, step: 1}
	key := shape{inRate, rate, pass}
	if h, ok := shapes.Load(key); ok {
		s.h, s.minus = h.([2][]complex64)[0], h.([2][]complex64)[1]
		return s, nil
	}
	s.h = make([]complex64, m)
	taps := Lowpass(m/2|1, math.Min(pass/2+float64(rate)/float64(m)*4, float64(rate)*0.47)/float64(rate))
	for i, t := range taps {
		s.h[i] = complex(t, 0)
	}
	f.Forward(s.h)
	for i := range s.h {
		s.h[i] *= complex(1/float32(s.n), 0)
		s.minus = append(s.minus, -s.h[i])
	}
	if m <= 128 { // all channels of a radio have the same
		shapes.Store(key, [2][]complex64{s.h, s.minus})
	}
	return s, nil
}

type shape struct {
	in, out int
	pass    float64
}

var shapes sync.Map // shape: filter, and the same negative

// Delay is how much earlier than its place in the stream a signal comes out,
// in seconds: the filter needs samples from both sides.
func (s *Slice) Delay() float64 { return float64((s.m/2|1)-1) / 2 / float64(s.Rate) }

// SetOffset selects the slice centre relative to the bank's centre.
func (s *Slice) SetOffset(hz float64) {
	if hz == s.hz { // mostly nothing has changed
		return
	}
	s.hz = hz
	s.shift = int(math.Round(hz / BinHz))
	rest := hz - float64(s.shift)*BinHz
	sn, c := math.Sincos(-2 * math.Pi * rest / float64(s.Rate))
	s.step = complex(c, sn)
}

// Take returns the next Rate/1000 samples. The result is reused.
func (s *Slice) Take(x []complex64, seq int) []complex64 {
	// Shifting by an odd number of bins turns the phase by half a cycle per hop.
	h := s.h
	if s.shift&1 != 0 && seq&1 != 0 {
		h = s.minus
	}
	// A transform with real and imaginary part exchanged before and after is
	// the inverse one.
	half := s.m / 2
	s.part(s.buf[:half], h[:half], x, s.shift)
	s.part(s.buf[half:], h[half:], x, s.shift+half-s.m)
	s.fft.From(s.out, s.buf)
	out := s.out[half:]
	for i, v := range out {
		out[i] = complex(imag(v), real(v))
	}
	if s.step != 1 {
		for i := range out {
			out[i] = mul(out[i], complex64(s.osc))
			s.osc *= s.step
		}
		// Keep rounding errors from changing the oscillator's amplitude.
		a := math.Hypot(real(s.osc), imag(s.osc))
		s.osc = complex(real(s.osc)/a, imag(s.osc)/a)
	}
	return out
}

// part multiplies the bins from number f on, which counts from the centre, with
// some of the filter. Outside the window there is nothing.
func (s *Slice) part(buf, h, x []complex64, f int) {
	lo, hi := -s.n/2, (s.n+1)/2
	if f < lo {
		k := min(len(buf), lo-f)
		clear(buf[:k])
		buf, h, f = buf[k:], h[k:], f+k
	}
	if k := max(0, hi-f); k < len(buf) {
		clear(buf[k:])
		buf, h = buf[:k], h[:k]
	}
	if f < 0 {
		k := min(len(buf), -f)
		mulSwap(buf[:k], x[f+s.n:], h)
		buf, h, f = buf[k:], h[k:], f+k
	}
	if len(buf) > 0 {
		mulSwap(buf, x[f:], h)
	}
}

// Lowpass designs a windowed-sinc filter with unity gain at zero frequency.
// cutoff is the -6 dB point as a fraction of the sample rate.
func Lowpass(n int, cutoff float64) []float32 {
	h := make([]float64, n)
	sum := 0.0
	for i := range h {
		x := float64(i) - float64(n-1)/2
		v := 2 * cutoff
		if x != 0 {
			v = math.Sin(2*math.Pi*cutoff*x) / (math.Pi * x)
		}
		u := 2 * math.Pi * (float64(i) + 0.5) / float64(n)
		h[i] = v * (0.42 - 0.5*math.Cos(u) + 0.08*math.Cos(2*u))
		sum += h[i]
	}
	out := make([]float32, n)
	for i := range h {
		out[i] = float32(h[i] / sum)
	}
	return out
}

// FIR filters a complex stream with real taps.
type FIR struct {
	taps []float32
	hist []complex64
	out  []complex64
}

func NewFIR(taps []float32) *FIR { return &FIR{taps: taps, hist: make([]complex64, len(taps)-1)} }

// NoiseBandwidth returns the equivalent noise bandwidth as a fraction of the
// sample rate.
func (f *FIR) NoiseBandwidth() float64 {
	s := 0.0
	for _, t := range f.taps {
		s += float64(t) * float64(t)
	}
	return s
}

func (f *FIR) Process(x []complex64) []complex64 {
	k := len(f.taps) - 1
	f.hist = append(f.hist[:k], x...)
	f.out = slices.Grow(f.out[:0], len(x))[:len(x)]
	Convolve(f.out, f.hist, f.taps)
	copy(f.hist, f.hist[len(x):])
	return f.out
}

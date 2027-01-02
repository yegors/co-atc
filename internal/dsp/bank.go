package dsp

import (
	"fmt"
	"math"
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
	in   []complex64 // previous hop followed by the one being filled
	fill int
	seq  int
	fft  [lanes]*FFT
	own  Frames
}

// Transforms do not depend on each other, so those of one block run at the
// same time: a radio of 20 MS/s is too much for a single processor core.
const lanes = 4

func NewBank(rate int) (*Bank, error) {
	if rate%1000 != 0 {
		return nil, fmt.Errorf("sample rate %d is not a whole number of kHz", rate)
	}
	n := rate / BinHz
	f, err := NewFFT(n)
	if err != nil {
		return nil, err
	}
	b := &Bank{Rate: rate, n: n, in: make([]complex64, n), fill: n / 2}
	for i := range b.fft {
		b.fft[i] = f.twin()
	}
	return b, nil
}

// Pending returns how many samples wait for the next transform.
func (b *Bank) Pending() int { return b.fill - b.n/2 }

// Frames are the transforms completed by one block of samples.
type Frames struct {
	Seq int           // number of the first
	X   [][]complex64 // valid until the Frames are used again
	all [][]complex64
}

// Transform feeds samples and puts the completed transforms into out. Frames
// of earlier calls stay untouched, so they may be in use meanwhile.
func (b *Bank) Transform(iq []complex64, out *Frames) {
	out.Seq, out.X = b.seq, out.X[:0]
	var others sync.WaitGroup
	for len(iq) > 0 {
		c := copy(b.in[b.fill:], iq)
		iq = iq[c:]
		b.fill += c
		if b.fill < b.n {
			break
		}
		k := len(out.X)
		if k == len(out.all) {
			out.all = append(out.all, make([]complex64, b.n))
		}
		x := out.all[k]
		out.X = append(out.X, x)
		copy(x, b.in)
		copy(b.in, b.in[b.n/2:])
		b.fill = b.n / 2
		b.seq++
		f := b.fft[k%lanes]
		if len(iq) < b.n-b.fill || k%lanes == lanes-1 { // the last one, or no lane is left
			f.Forward(x)
			others.Wait()
			continue
		}
		others.Add(1)
		go func() {
			defer others.Done()
			f.Forward(x)
		}()
	}
	others.Wait()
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
	fft    *FFT
	buf    []complex64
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
	s := &Slice{Rate: rate, inRate: inRate, n: inRate / BinHz, m: m, fft: f, buf: make([]complex64, m), osc: 1, step: 1}
	s.h = make([]complex64, m)
	taps := Lowpass(m/2|1, math.Min(pass/2+float64(rate)/float64(m)*4, float64(rate)*0.47)/float64(rate))
	for i, t := range taps {
		s.h[i] = complex(t, 0)
	}
	f.Forward(s.h)
	for i := range s.h {
		s.h[i] *= complex(1/float32(s.n), 0)
	}
	return s, nil
}

// Delay is how much earlier than its place in the stream a signal comes out,
// in seconds: the filter needs samples from both sides.
func (s *Slice) Delay() float64 { return float64((s.m/2|1)-1) / 2 / float64(s.Rate) }

// SetOffset selects the slice centre relative to the bank's centre.
func (s *Slice) SetOffset(hz float64) {
	s.shift = int(math.Round(hz / BinHz))
	rest := hz - float64(s.shift)*BinHz
	sn, c := math.Sincos(-2 * math.Pi * rest / float64(s.Rate))
	s.step = complex(c, sn)
}

// Take returns the next Rate/1000 samples. The result is reused.
func (s *Slice) Take(x []complex64, seq int) []complex64 {
	// Shifting by an odd number of bins turns the phase by half a cycle per hop.
	neg := s.shift&1 != 0 && seq&1 != 0
	for k := range s.buf {
		f := k
		if f >= s.m/2 {
			f -= s.m
		}
		f += s.shift
		if f < -s.n/2 || f >= s.n/2 {
			s.buf[k] = 0
			continue
		}
		if f < 0 {
			f += s.n
		}
		v := mul(x[f], s.h[k])
		if neg {
			v = -v
		}
		s.buf[k] = v
	}
	s.fft.Inverse(s.buf)
	out := s.buf[s.m/2:]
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
	f.out = f.out[:0]
	for i := range x {
		var re, im float32
		w := f.hist[i : i+k+1]
		for j, t := range f.taps {
			re += t * real(w[j])
			im += t * imag(w[j])
		}
		f.out = append(f.out, complex(re, im))
	}
	copy(f.hist, f.hist[len(x):])
	return f.out
}

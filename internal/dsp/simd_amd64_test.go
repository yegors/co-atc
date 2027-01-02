package dsp

import (
	"math"
	"math/cmplx"
	"math/rand"
	"testing"
)

// slow runs fn without vector instructions.
func slow(fn func()) {
	was := fast
	fast = false
	defer func() { fast = was }()
	fn()
}

func noise(n int) []complex64 {
	x := make([]complex64, n)
	for i := range x {
		x[i] = complex(rand.Float32()-.5, rand.Float32()-.5)
	}
	return x
}

func near(t *testing.T, what string, got, want []complex64, tol float64) {
	t.Helper()
	for i := range want {
		if d := cmplx.Abs(complex128(got[i] - want[i])); !(d <= tol) {
			t.Fatalf("%s: number %d of %d is %v, want %v", what, i, len(want), got[i], want[i])
		}
	}
}

// The vector instructions must give what the Go code gives.
func TestVectors(t *testing.T) {
	if !fast {
		t.Skip("this processor has none")
	}
	// Every size that radios and channels use, and some with odd factors.
	for _, n := range []int{6, 12, 16, 20, 32, 36, 48, 80, 96, 120, 240, 480, 512, 750, 2000, 4096, 4800, 5000, 6000, 8192, 12000, 16000, 20000, 32768, 36000, 40000} {
		x := noise(n)
		var a, b *FFT
		a, _ = NewFFT(n)
		want := append([]complex64(nil), x...)
		slow(func() { b, _ = NewFFT(n); b.Forward(want) })
		got := append([]complex64(nil), x...)
		a.Forward(got)
		tol := 2e-6 * math.Sqrt(float64(n))
		near(t, "FFT in place", got, want, tol)
		keep := append([]complex64(nil), x...)
		clear(got)
		a.From(got, x)
		near(t, "FFT", got, want, tol)
		near(t, "input of the FFT", x, keep, 0)
	}
	for _, n := range []int{1, 7, 8, 15, 16, 17, 33, 63, 160, 255} {
		taps := make([]float32, n)
		for i := range taps {
			taps[i] = rand.Float32() - .5
		}
		for _, size := range []int{1, 15, 16, 17, 48, 100} {
			x := noise(size + n - 1)
			got, want := make([]complex64, size), make([]complex64, size)
			Convolve(got, x, taps)
			slow(func() { Convolve(want, x, taps) })
			near(t, "filter", got, want, 1e-5)
		}
	}
	for _, n := range []int{0, 1, 2, 3, 9, 10, 11, 64, 77, 4801} {
		x, y := noise(n), noise(n)
		for name, fn := range map[string]func(out []complex64){
			"power": func(out []complex64) { acc := make([]float32, n); AddPower(acc, x); AddPower(acc, y); real32(out, acc) },
			"Hann":  func(out []complex64) { acc := make([]float32, n); AddHann(acc, x); AddHann(acc, y); real32(out, acc) },
			"max": func(out []complex64) {
				acc := make([]float32, n)
				AddPower(acc, x)
				if n > 0 {
					out[0] = complex(Max(acc), 0)
				}
			},
			"product": func(out []complex64) { mulSwap(out, x, y) },
			"window":  func(out []complex64) { window(out, x, y) },
		} {
			got, want := make([]complex64, n), make([]complex64, n)
			fn(got)
			slow(func() { fn(want) })
			near(t, name, got, want, 1e-6)
		}
	}
}

func real32(out []complex64, v []float32) {
	for i := range v {
		out[i] = complex(v[i], 0)
	}
}

// Whatever part of the window a slice takes, at its edges and across its
// middle, the signal comes out the same as from the plain code.
func TestSliceVectors(t *testing.T) {
	const rate = 240000
	x := noise(rate / BinHz)
	for _, hz := range []float64{0, 500, -500, 3200, -7777, 50000, -50000, 112000, -112000, 119900, -119900, 130000, -130000} {
		a, _ := NewSlice(rate, AudioRate, 12000)
		var b *Slice
		a.SetOffset(hz)
		var want []complex64
		slow(func() { b, _ = NewSlice(rate, AudioRate, 12000) })
		b.SetOffset(hz)
		for seq := range 3 {
			slow(func() { want = b.Take(x, seq) })
			near(t, "slice", a.Take(x, seq), want, 1e-6)
		}
	}
}

func BenchmarkFFT(b *testing.B) {
	for name, n := range map[string]int{"Channel32": 32, "Detector512": 512, "RTLSDR4800": 4800, "Airspy20000": 20000, "HackRF40000": 40000} {
		b.Run(name, func(b *testing.B) {
			f, _ := NewFFT(n)
			x, y := noise(n), make([]complex64, n)
			for range b.N {
				f.From(y, x)
			}
		})
	}
}

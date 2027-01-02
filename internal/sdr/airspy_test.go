package sdr

import (
	"math"
	"math/cmplx"
	"math/rand"
	"testing"
)

// The converter must do what its definition says, whatever the block size.
func TestRealToIQ(t *testing.T) {
	x := make([]float32, 9600)
	for i := range x {
		x[i] = rand.Float32()*2 - 1
	}
	whole := newRealToIQ()
	want := make([]complex128, len(x)/2)
	at := func(i int) float64 {
		if i < 0 {
			return 0
		}
		v := float64(x[i])
		if i/2%2 == 1 {
			v = -v
		}
		return v
	}
	for i := range want {
		c := i - 16
		q := 0.0
		for k, h := range whole.taps {
			q += float64(h) * (at(2*(c-1-k)+1) + at(2*(c+k)+1))
		}
		want[i] = complex(at(2*c), q)
	}
	for _, size := range []int{9600, 2400, 64, 8} {
		r, n := newRealToIQ(), 0
		dst := make([]complex64, size/2)
		for b := 0; b < len(x); b += size {
			for _, v := range r.process(dst, x[b:b+size]) {
				if cmplx.Abs(complex128(v)-want[n]) > 1e-5 {
					t.Fatalf("blocks of %d: sample %d is %v, want %v", size, n, v, want[n])
				}
				n++
			}
		}
	}
}

// The tuner delivers the band mirrored, so a tone above the middle comes out
// below it, and nothing is left on the other side.
func TestRealToIQImage(t *testing.T) {
	const n = 8000
	x := make([]float32, 2*n)
	for i := range x {
		x[i] = float32(math.Cos(2 * math.Pi * (.25 + .1) * float64(i)))
	}
	iq := newRealToIQ().process(make([]complex64, n), x)[1000:5000]
	var tone, image complex128
	for i, v := range iq {
		w := cmplx.Rect(1, -2*math.Pi*.2*float64(i))
		tone += complex128(v) * cmplx.Conj(w)
		image += complex128(v) * w
	}
	if d := 20 * math.Log10(cmplx.Abs(tone)/cmplx.Abs(image)); d < 80 {
		t.Errorf("the image is only %.0f dB down", d)
	}
}

func BenchmarkRealToIQ(b *testing.B) {
	r, x, dst := newRealToIQ(), make([]float32, 98304), make([]complex64, 49152)
	for range b.N {
		r.process(dst, x)
	}
}

// The offset of the converter goes, the signal stays.
func TestLevel(t *testing.T) {
	var l level
	for range 5 {
		x := make([]float32, 98304)
		for i := range x {
			x[i] = .01 + .1*float32(math.Cos(2*math.Pi*.25*float64(i)))
		}
		l.remove(x)
		sum, power := 0.0, 0.0
		for _, v := range x {
			sum, power = sum+float64(v), power+float64(v)*float64(v)
		}
		if m := sum / float64(len(x)); math.Abs(m) > 1e-5 || math.Abs(power/float64(len(x))-.005) > 1e-5 {
			t.Fatalf("mean %g, power %g", m, power/float64(len(x)))
		}
	}
}

func BenchmarkLevel(b *testing.B) {
	var l level
	x := make([]float32, 98304)
	for range b.N {
		l.remove(x)
	}
}

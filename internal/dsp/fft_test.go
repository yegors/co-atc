package dsp

import (
	"math"
	"math/cmplx"
	"math/rand"
	"testing"
)

func TestFFTMatchesDefinition(t *testing.T) {
	for _, n := range []int{1, 2, 3, 4, 5, 8, 15, 30, 64, 100, 360, 480} {
		f, err := NewFFT(n)
		if err != nil {
			t.Fatal(err)
		}
		x := make([]complex64, n)
		for i := range x {
			x[i] = complex(rand.Float32()-.5, rand.Float32()-.5)
		}
		got := append([]complex64(nil), x...)
		f.Forward(got)
		for k := range got {
			var want complex128
			for i, v := range x {
				want += complex128(v) * cmplx.Rect(1, -2*math.Pi*float64(i*k%n)/float64(n))
			}
			if cmplx.Abs(complex128(got[k])-want) > 1e-4*float64(n) {
				t.Fatalf("n=%d bin %d: got %v want %v", n, k, got[k], want)
			}
		}
		f.Inverse(got)
		for i := range got {
			if cmplx.Abs(complex128(got[i])/complex(float64(n), 0)-complex128(x[i])) > 1e-5 {
				t.Fatalf("n=%d: inverse does not restore sample %d", n, i)
			}
		}
	}
	if _, err := NewFFT(7); err == nil {
		t.Fatal("size 7 should be rejected")
	}
}

func BenchmarkFFT36000(b *testing.B) {
	f, _ := NewFFT(36000)
	x := make([]complex64, 36000)
	for i := range x {
		x[i] = complex(rand.Float32()-.5, 0)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f.Forward(x)
		x[0] = 1
		for j := range x {
			x[j] *= 0.005
		}
	}
}

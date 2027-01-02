package sdr

import (
	"math/cmplx"
	"math/rand"
	"slices"
	"testing"
)

func slow(fn func()) {
	was := fast
	fast = false
	defer func() { fast = was }()
	fn()
}

// The vector instructions must give what the Go code gives.
func TestVectors(t *testing.T) {
	if !fast {
		t.Skip("this processor has none")
	}
	for _, groups := range []int{1, 2, 3, 50, 511} {
		raw := make([]byte, 12*groups)
		rand.Read(raw)
		got, want := make([]float32, 8*groups), make([]float32, 8*groups)
		n := unpack12(got, raw)
		slow(func() { unpack12(want, raw) })
		if n != len(got) || !slices.Equal(got, want) {
			t.Fatalf("%d groups of 12-bit samples differ", groups)
		}
	}
	for _, n := range []int{1, 7, 8, 9, 800} {
		raw := make([]byte, 2*n)
		rand.Read(raw)
		got, want := make([]complex64, n), make([]complex64, n)
		fromBytes(got, raw)
		slow(func() { fromBytes(want, raw) })
		if !slices.Equal(got, want) {
			t.Fatalf("%d 8-bit samples differ", n)
		}
	}
	a, b := newRealToIQ(), newRealToIQ()
	for _, n := range []int{64, 48, 2, 64, 30, 800, 2, 4800, 16} { // also where the sign changes between blocks
		x := make([]float32, 2*n)
		for i := range x {
			x[i] = rand.Float32()*2 - 1
		}
		got, want := a.process(make([]complex64, n), x), []complex64(nil)
		slow(func() { want = b.process(make([]complex64, n), x) })
		for i := range want {
			if cmplx.Abs(complex128(got[i]-want[i])) > 1e-6 {
				t.Fatalf("blocks of %d: sample %d is %v, want %v", n, i, got[i], want[i])
			}
		}
	}
}

func BenchmarkUnpack(b *testing.B) {
	raw := make([]byte, 12*4096)
	dst := make([]float32, 8*4096)
	for range b.N {
		unpack12(dst, raw)
	}
}

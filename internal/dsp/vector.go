package dsp

// The loops over long rows of numbers that everything else is built from.
// Where the processor can work on eight numbers at once, they do.

// Dot returns the sum of taps[i]*x[i].
func Dot(x []complex64, taps []float32) complex64 {
	x = x[:len(taps)]
	var re, im float32
	done := 0
	if k := len(taps) / 16; fast && k > 0 {
		re, im = dotBlocks(&x[0], &taps[0], k)
		done = 16 * k
	}
	for i := done; i < len(taps); i++ {
		re += taps[i] * real(x[i])
		im += taps[i] * imag(x[i])
	}
	return complex(re, im)
}

// Convolve sets out[i] to the sum of taps[j]*x[i+j]. x is len(taps)-1 longer.
func Convolve(out, x []complex64, taps []float32) {
	_ = x[:len(out)+len(taps)-1]
	done := 0
	if k := len(out) / 16; fast && k > 0 {
		firBlocks(&out[0], &x[0], k, &taps[0], len(taps))
		done = 16 * k
	}
	for i := done; i < len(out); i++ {
		out[i] = Dot(x[i:], taps)
	}
}

// AddPower adds the power of every x to acc.
func AddPower(acc []float32, x []complex64) {
	acc = acc[:len(x)]
	done := 0
	if k := len(x) / 8; fast && k > 0 {
		powerBlocks(&acc[0], &x[0], k)
		done = 8 * k
	}
	for i := done; i < len(x); i++ {
		v := x[i]
		acc[i] += real(v)*real(v) + imag(v)*imag(v)
	}
}

// AddHann adds the power of every bin of a transform to acc, as if the signal
// had been through a Hann window. In the spectrum that window is a filter over
// three neighbouring bins, so it can still be applied after the transform.
func AddHann(acc []float32, x []complex64) {
	n := len(x)
	acc = acc[:n]
	at := func(i int) {
		a, b, c := x[(i+n-1)%n], x[i], x[(i+1)%n]
		re := 0.5*real(b) - 0.25*(real(a)+real(c))
		im := 0.5*imag(b) - 0.25*(imag(a)+imag(c))
		acc[i] += re*re + im*im
	}
	if n == 0 {
		return
	}
	at(0)
	done := 1
	if k := (n - 2) / 8; fast && k > 0 {
		hannBlocks(&acc[1], &x[1], k)
		done += 8 * k
	}
	for i := done; i < n; i++ {
		at(i)
	}
}

// Max returns the largest of x, or 0 if none is above it.
func Max(x []float32) (m float32) {
	done := 0
	if k := len(x) / 8; fast && k > 0 {
		m = maxBlocks(&x[0], k)
		done = 8 * k
	}
	for _, v := range x[done:] {
		m = max(m, v)
	}
	return m
}

// mulSwap sets dst[i] to a[i]*b[i] with real and imaginary part exchanged.
func mulSwap(dst, a, b []complex64) {
	n := len(dst)
	a, b = a[:n], b[:n]
	done := 0
	if k := n / 4; fast && k > 0 {
		mulBlocks(&dst[0], &a[0], &b[0], k)
		done = 4 * k
	}
	for i := done; i < n; i++ {
		v := mul(a[i], b[i])
		dst[i] = complex(imag(v), real(v))
	}
}

// window sets dst[i] to x[i]*w[i], where both parts of w are the factor.
func window(dst, x, w []complex64) {
	n := len(dst)
	x, w = x[:n], w[:n]
	done := 0
	if k := n / 4; fast && k > 0 {
		scaleBlocks(&dst[0], &x[0], &w[0], k)
		done = 4 * k
	}
	for i := done; i < n; i++ {
		dst[i] = complex(real(x[i])*real(w[i]), imag(x[i])*imag(w[i]))
	}
}

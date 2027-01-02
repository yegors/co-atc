package satcom

import (
	"math"
	"math/cmplx"
	"slices"

	"github.com/yegors/co-atc/internal/dsp"
)

// shape of a carrier.
type shape struct {
	rate  int     // samples per second it wants
	baud  float64 // bits on the air per second
	pulse float64 // symbols per second of the pulse
	roll  float64 // roll-off of the pulse
	plain bool    // BPSK without the quarter turn from bit to bit
	hold  float64 // bits over which phase and clock are averaged
}

// symbols turns the samples of one carrier into soft bits.
//
// Squared, a signal that turns a quarter from bit to bit shows two lines, half
// the bit rate to each side of twice the carrier. Their mean phase gives the
// carrier, their difference the clock. The same holds for offset QPSK, whose
// bits come alternately on the two axes. Plain BPSK has one line at twice the
// carrier; there the clock is in the strength.
type symbols struct {
	shape
	taps    []float32
	hist    []complex64
	line    []complex64 // hist and the samples of one call, on the carrier
	smooth  []complex64 // the same, filtered
	seek    []complex64
	power   []float64
	fft     *dsp.FFT
	carrier float64 // hertz
	locked  bool
	osc     complex128
	a, b    complex128 // the two lines, averaged
	half    complex128 // turns at half the bit rate
	hstep   complex128
	z       [3]complex128 // last filtered samples
	clock   float64       // last phase of the clock, turns
	phase   float64       // of the carrier, unwrapped
	drift   float64       // phase when the frequency was last corrected
	since   int
	k       int
	re, im  float64
	level   float64
	eye     float64 // spread of the bits around their two places, averaged
	points  []complex64
}

const window = 8192 // samples searched for a carrier

var hann = func() (w [window]float64) {
	for i := range w {
		w[i] = 1 - math.Cos(2*math.Pi*float64(i)/window)
	}
	return
}()

func newSymbols(s shape) *symbols {
	x := &symbols{shape: s, osc: 1, half: 1, hstep: cmplx.Exp(complex(0, math.Pi*s.baud/float64(s.rate)))}
	x.fft, _ = dsp.NewFFT(window)
	sps, n := float64(s.rate)/s.pulse, 0
	n = int(6 * sps)
	sum := 0.0
	for i := -n; i <= n; i++ {
		v := rootCosine(float64(i)/sps, s.roll)
		x.taps = append(x.taps, float32(v))
		sum += v
	}
	for i := range x.taps {
		x.taps[i] /= float32(sum)
	}
	x.hist = make([]complex64, len(x.taps)-1)
	return x
}

func rootCosine(t, a float64) float64 {
	switch {
	case t == 0:
		return 1 - a + 4*a/math.Pi
	case math.Abs(math.Abs(4*a*t)-1) < 1e-6:
		return a / math.Sqrt2 * ((1+2/math.Pi)*math.Sin(math.Pi/4/a) + (1-2/math.Pi)*math.Cos(math.Pi/4/a))
	}
	return (math.Sin(math.Pi*t*(1-a)) + 4*a*t*math.Cos(math.Pi*t*(1+a))) / (math.Pi * t * (1 - 16*a*a*t*t))
}

// find looks for the carrier within lim hertz of the centre.
func (x *symbols) find(iq []complex64, lim float64) (hz float64, ok bool) {
	buf := make([]complex64, window)
	mean := 0.0
	for _, v := range iq[:window] {
		mean += float64(real(v)*real(v) + imag(v)*imag(v))
	}
	mean /= window
	for i, v := range iq[:window] {
		w := float32(hann[i] / mean)
		s := v * v
		buf[i] = complex(real(s)*w, imag(s)*w)
	}
	x.fft.Forward(buf)
	bin := float64(x.rate) / window
	if x.power == nil {
		x.power = make([]float64, window)
	}
	for i, v := range buf { // weak ones take several looks
		x.power[i] = .85*x.power[i] + float64(real(v)*real(v)+imag(v)*imag(v))
	}
	p := func(hz float64) float64 { return x.power[int(math.Round(hz/bin))&(window-1)] }
	best, total, n := 0.0, 0.0, 0
	for f := -lim; f <= lim; f += bin / 2 {
		v := p(2 * f)
		if !x.plain {
			v = math.Sqrt(p(2*f-x.baud/2) * p(2*f+x.baud/2))
		}
		total, n = total+v, n+1
		if v > best {
			best, hz = v, f
		}
	}
	return hz, best > 9*total/float64(n)
}

// reset forgets the carrier.
func (x *symbols) reset() { x.locked, x.seek, x.power = false, nil, nil }

// process hands each bit to emit: its soft value and where it lies.
func (x *symbols) process(iq []complex64, emit func(v float32)) {
	if !x.locked {
		x.seek = append(x.seek, iq...)
		if len(x.seek) < window {
			return
		}
		hz, ok := x.find(x.seek, 800)
		if !ok {
			x.seek = append(x.seek[:0], x.seek[window/2:]...)
			return
		}
		iq, x.seek = x.seek, nil
		x.locked, x.carrier, x.a, x.b, x.since, x.drift, x.phase, x.level, x.eye = true, hz, 0, 0, 0, 0, 0, 0, 1
	}
	step := cmplx.Exp(complex(0, -2*math.Pi*x.carrier/float64(x.rate)))
	x.osc /= complex(cmplx.Abs(x.osc), 0)
	x.half /= complex(cmplx.Abs(x.half), 0)
	n := len(x.taps) - 1
	buf := append(x.line[:0], x.hist...)
	for _, v := range iq {
		buf = append(buf, complex64(complex128(v)*x.osc))
		x.osc *= step
	}
	copy(x.hist, buf[len(buf)-n:])
	x.line = buf
	keep := complex(1/(x.hold*float64(x.rate)/x.baud), 0)
	x.smooth = slices.Grow(x.smooth[:0], len(iq))
	out := x.smooth[:len(iq)]
	dsp.Convolve(out, buf, x.taps)
	for _, v := range out {
		z := complex128(v)
		x.z = [3]complex128{x.z[1], x.z[2], z}
		s := z * z
		x.half *= x.hstep
		var clock float64
		if x.plain {
			x.a += keep * (s - x.a)
			p := real(z)*real(z) + imag(z)*imag(z)
			x.b += keep * (complex(p, 0)*cmplx.Conj(x.half*x.half) - x.b)
			clock = cmplx.Phase(x.half*x.half*x.b) / 2 / math.Pi
			x.phase += angle(cmplx.Phase(x.a)-2*x.phase) / 2
		} else {
			x.a += keep * (s*cmplx.Conj(x.half) - x.a)
			x.b += keep * (s*x.half - x.b)
			clock = cmplx.Phase(x.half*x.half*x.a*cmplx.Conj(x.b)) / 2 / math.Pi
			x.phase += angle(cmplx.Phase(x.a*x.b)-4*x.phase) / 4
		}
		x.since++
		// A bit lies where the clock passes zero upwards.
		if x.clock < 0 && clock >= 0 && clock-x.clock < .6 {
			x.k++
			x.bit(x.between(1-clock/(clock-x.clock)), emit)
		}
		x.clock = clock
	}
	if x.since > x.rate/8 { // follow the radio's clock and the satellite's motion
		f := (x.phase - x.drift) / 2 / math.Pi * float64(x.rate) / float64(x.since)
		x.carrier += .5 * f
		x.drift, x.since = x.phase, 0
	}
}

func angle(p float64) float64 { return math.Remainder(p, 2*math.Pi) }

// between puts a parabola through the last three samples and reads it at t
// between the last two.
func (x *symbols) between(t float64) complex128 {
	b, c, d := x.z[0], x.z[1], x.z[2]
	u := complex(t, 0)
	return c + (d-b)/2*u + (d-2*c+b)/2*u*u
}

func (x *symbols) bit(s complex128, emit func(v float32)) {
	turn := x.phase
	if !x.plain {
		turn += float64(x.k&3) * math.Pi / 2
	}
	s *= cmplx.Exp(complex(0, -turn))
	r, i := math.Abs(real(s)), math.Abs(imag(s))
	x.re += .02 * (r - x.re)
	x.im += .02 * (i - x.im)
	if !x.plain && x.im > 1.3*x.re { // on the wrong axis
		x.phase += math.Pi / 2
		x.drift += math.Pi / 2
		x.re, x.im = x.im, x.re
	}
	x.level += .02 * (r - x.level)
	if x.level < 1e-12 {
		return
	}
	v := real(s) / x.level
	x.eye += .01 * ((math.Abs(v)-1)*(math.Abs(v)-1) - x.eye)
	p := complex64(s * complex(1/x.level, 0))
	if !x.plain { // as sent, with its quarter turns
		p = complex64(complex128(p) * cmplx.Exp(complex(0, float64(x.k&3)*math.Pi/2)))
	}
	if len(x.points) >= 300 {
		x.points = append(x.points[:0], x.points[1:]...)
	}
	x.points = append(x.points, p)
	emit(float32(max(-1.6, min(1.6, v))))
}

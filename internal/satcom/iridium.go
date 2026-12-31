package satcom

import (
	"math"
	"math/cmplx"

	"github.com/yegors/co-atc/internal/dsp"
)

// Iridium listens to the channel on which every Iridium satellite tells
// telephones, all the time, who it is and where: 1626.270833 MHz, give or take
// 36 kHz for the speed of the satellites.
type Iridium struct {
	fft   *dsp.FFT
	taps  []float32
	in    []complex64
	first int64
	noise float64
	skip  int64 // sample up to which a burst was read
	win   []float32
	Heard int // bursts with a tone at the start
}

// Ring is one ring alert.
type Ring struct {
	Satellite int     // its number in the network
	Beam      int     // 1 to 48
	Lat, Lon  float64 // of the satellite, or of the middle of the beam on the ground
	Altitude  float64 // kilometres
	Shift     float64 // hertz from the nominal frequency
	SNR       float64 // dB in 25 kHz
	Sample    int64
	Points    []complex64
}

const (
	RingFreq  = 1626270833
	RingRate  = 250000
	RingWidth = 110000
	ringTone  = 500          // samples of a look: 2 ms
	ringBurst = 24*250 + 600 // samples from the start of the tone to the end of what is read
	ringBaud  = 25000
)

func NewIridium() *Iridium {
	d := &Iridium{}
	d.fft, _ = dsp.NewFFT(ringTone)
	sum := float32(0)
	for i := -60; i <= 60; i++ {
		v := float32(rootCosine(float64(i)/10, .4))
		d.taps = append(d.taps, v)
		sum += v
	}
	for i := range d.taps {
		d.taps[i] /= sum
	}
	for i := range ringTone {
		d.win = append(d.win, float32(1-math.Cos(2*math.Pi*float64(i)/ringTone)))
	}
	return d
}

func (d *Iridium) Process(iq []complex64, emit func(Ring)) {
	d.in = append(d.in, iq...)
	const hop = 125
	at := 0
	for ; at+ringBurst+ringTone <= len(d.in); at += hop {
		if d.first+int64(at) < d.skip {
			continue
		}
		hz, power := d.tone(d.in[at : at+ringTone])
		if d.noise == 0 {
			d.noise = power
		}
		if power < 5*d.noise {
			d.noise += .002 * (power - d.noise)
			continue
		}
		d.noise *= 1.0003 // in case the noise itself rose
		// The next look may see the whole tone.
		if h, p := d.tone(d.in[at+hop : at+hop+ringTone]); p > power {
			at, hz, power = at+hop, h, p
		}
		d.Heard++
		if r, ok := d.read(at, hz); ok {
			r.Sample = d.first + int64(at)
			r.SNR = 10 * math.Log10(max(.1, power/d.noise*8/50)) // a tone in one bin against the strongest of the noise bins
			emit(r)
			d.skip = d.first + int64(at) + ringBurst - 500
		} else {
			d.skip = d.first + int64(at) + 4*hop
		}
	}
	d.in = append(d.in[:0], d.in[at:]...)
	d.first += int64(at)
}

// tone finds the strongest line within 45 kHz.
func (d *Iridium) tone(x []complex64) (hz, power float64) {
	var buf [ringTone]complex64
	for i, v := range x {
		buf[i] = v * complex(d.win[i], 0)
	}
	d.fft.Forward(buf[:])
	p := func(k int) float64 {
		v := complex128(buf[(k+ringTone)%ringTone])
		return real(v)*real(v) + imag(v)*imag(v)
	}
	best := 0
	for k := -90; k <= 90; k++ {
		if p(k) > p(best) {
			best = k
		}
	}
	a, b, c := math.Sqrt(p(best-1)), math.Sqrt(p(best)), math.Sqrt(p(best+1))
	return (float64(best) + 2*(c-a)/(a+2*b+c)) * RingRate / ringTone, p(best)
}

// The word that ends the tone, in quarter turns.
var ringWord = [12]int{0, 2, 2, 2, 2, 0, 0, 0, 2, 0, 0, 2}

func (d *Iridium) read(at int, hz float64) (r Ring, ok bool) {
	x := d.in[at : at+ringBurst+100]
	step, osc := cmplx.Exp(complex(0, -2*math.Pi*hz/RingRate)), complex(1, 0)
	z := make([]complex64, len(x))
	for i, v := range x {
		z[i] = complex64(complex128(v) * osc)
		osc *= step
	}
	n := len(d.taps)
	y := make([]complex128, len(z)-n)
	for i := range y {
		var re, im float32
		for j, t := range d.taps {
			re += real(z[i+j]) * t
			im += imag(z[i+j]) * t
		}
		y[i] = complex(float64(re), float64(im))
	}
	best, start, turn := 0.0, 0, complex(1, 0)
	for o := 0; o+120 < min(len(y), 1500); o++ {
		var c complex128
		e := 1e-12
		for i, w := range ringWord {
			v := y[o+i*10]
			e += real(v)*real(v) + imag(v)*imag(v)
			if w == 2 {
				v = -v
			}
			c += v
		}
		if q := cmplx.Abs(c) / math.Sqrt(12*e); q > best {
			best, start, turn = q, o, c
		}
	}
	if best < .85 {
		return r, false
	}
	// 12 symbols of the word and 48 with the first three code words.
	level := cmplx.Abs(turn) / 12
	phase, drift, last := cmplx.Phase(turn), 0.0, 0
	var b []int
	for i := range 60 {
		p := start + i*10
		if p >= len(y) {
			return r, false
		}
		v := y[p] * cmplx.Exp(complex(0, -phase))
		k := int(math.Round(cmplx.Phase(v)/(math.Pi/2))) & 3
		e := angle(cmplx.Phase(v) - float64(k)*math.Pi/2)
		drift += .01 * e
		phase += .15*e + drift
		r.Points = append(r.Points, complex64(v/complex(level, 0)))
		g := [4]int{0, 1, 3, 2}[(k-last)&3]
		b, last = append(b, g>>1, g&1), k
	}
	b = b[24:]
	var w [3]uint32 // interleaved by pairs, the last ones first
	for i := 47; i >= 0; i-- {
		k := (47 - i) % 3
		w[k] = w[k]<<2 | uint32(b[2*i+1]<<1|b[2*i])
	}
	var v uint64
	for _, x := range w {
		if remainder(x>>1) != 0 {
			return r, false
		}
		v = v<<21 | uint64(x>>11)
	}
	get := func(from, n int) int { return int(v >> (63 - from - n) & (1<<n - 1)) }
	place := func(from int) float64 { return 4 * float64(get(from+1, 11)-get(from, 1)<<11) }
	r.Satellite, r.Beam, r.Shift = get(0, 7), get(7, 6), hz
	X, Y, Z := place(13), place(25), place(37)
	R := math.Sqrt(X*X + Y*Y + Z*Z)
	if R < 6000 || R > 7500 {
		return r, false
	}
	r.Lat, r.Lon, r.Altitude = math.Asin(Z/R)*180/math.Pi, math.Atan2(Y, X)*180/math.Pi, R-6371
	return r, true
}

// remainder checks a word of 31 bits: BCH code with generator 10010110111.
func remainder(x uint32) uint32 {
	for i := 30; i >= 10; i-- {
		if x>>i&1 == 1 {
			x ^= 1207 << (i - 10)
		}
	}
	return x
}

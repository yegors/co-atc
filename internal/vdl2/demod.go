// Package vdl2 receives VHF Data Link mode 2: the text messages that aircraft
// and the ground exchange around 136.9 MHz.
//
// Written from ICAO Annex 10 volume III and ETSI EN 301 841. dumpvdl2
// (https://github.com/szpajder/dumpvdl2, GPL-3.0) and vdlm2dec
// (https://github.com/TLeconte/vdlm2dec, GPL-2.0) showed which parts of the
// standard matter in practice; no code was taken from them.
package vdl2

import (
	"math"
	"math/cmplx"
)

const (
	// Rate is the sample rate the demodulator wants.
	Rate   = 48000
	Baud   = 10500
	perSym = float64(Rate) / Baud
	span   = 3 // symbols of the pulse filter to each side
)

// unique is the synchronisation word as phase steps of 45 degrees.
var unique = func() []int {
	var out []int
	for _, t := range []int{0b000, 0b010, 0b011, 0b110, 0b000, 0b001, 0b101, 0b110, 0b001, 0b100, 0b011, 0b111, 0b101, 0b111, 0b100, 0b010} {
		out = append(out, gray[t])
	}
	return out
}()

// gray maps three bits to a phase step, tribit the other way.
var gray = [8]int{0b000: 0, 0b001: 1, 0b011: 2, 0b010: 3, 0b110: 4, 0b111: 5, 0b101: 6, 0b100: 7}
var tribit = func() (t [8]int) {
	for b, p := range gray {
		t[p] = b
	}
	return
}()

// Burst is one transmission as received.
type Burst struct {
	Sample int64        // where the synchronisation word began
	Points []complex128 // symbols, turned so that the ideal ones are multiples of 45 degrees
	Offset float64      // hertz off the channel
	Signal float64      // dBFS
	Noise  float64      // dBFS
	Error  float64      // RMS distance of the symbols from the ideal ones, relative
	Bits   []byte       // one per byte, unscrambled
}

// Demod finds and demodulates bursts in the samples of one channel.
type Demod struct {
	taps  []float64
	in    []complex64
	y     []complex128 // filtered
	base  int64        // sample number of y[0]
	noise float64
	next  int // first place in y still to be searched
}

func NewDemod() *Demod {
	d := &Demod{}
	half := int(math.Floor(span * perSym))
	sum := 0.0
	for i := -half; i <= half; i++ {
		v := pulse(float64(i) / perSym)
		d.taps = append(d.taps, v)
		sum += v
	}
	for i := range d.taps {
		d.taps[i] /= sum
	}
	d.in = make([]complex64, len(d.taps)-1)
	return d
}

// pulse is the receive filter at t symbols: flat over the signal, because the
// transmitter already shapes its pulses fully.
func pulse(t float64) float64 {
	const cutoff = .75
	w := .5 + .5*math.Cos(math.Pi*t/(span+.2))
	if t == 0 {
		return 2 * cutoff
	}
	return w * math.Sin(2*math.Pi*cutoff*t) / (math.Pi * t)
}

// at interpolates the filtered signal.
func (d *Demod) at(p float64) complex128 {
	i := int(p)
	t := p - float64(i)
	if i < 1 || i+2 >= len(d.y) {
		return 0
	}
	a, b, c, e := d.y[i-1], d.y[i], d.y[i+1], d.y[i+2]
	return a*complex(-t*(t-1)*(t-2)/6, 0) + b*complex((t+1)*(t-1)*(t-2)/2, 0) + c*complex(-(t+1)*t*(t-2)/2, 0) + e*complex((t+1)*t*(t-1)/6, 0)
}

// match compares the signal from p on with the synchronisation word. The
// result is 1 for a perfect copy; its phase is the turn per symbol caused by
// a frequency error.
func (d *Demod) match(p float64) (m complex128, power float64) {
	prev := d.at(p)
	sum := 0.0
	for k, u := range unique {
		v := d.at(p + float64(k+1)*perSym)
		s := v * cmplx.Conj(prev)
		m += s * step(-u)
		sum += cmplx.Abs(s)
		prev = v
	}
	if sum == 0 {
		return 0, 0
	}
	return m / complex(sum, 0), sum / float64(len(unique))
}

var steps = func() (s [8]complex128) {
	for i := range s {
		s[i] = cmplx.Rect(1, float64(i)*math.Pi/4)
	}
	return
}()

func step(n int) complex128 { return steps[n&7] }

const longest = 16 * 255 * 8 / 3 // symbols; no station sends more

// Process takes samples and hands out complete bursts.
func (d *Demod) Process(iq []complex64, emit func(Burst)) {
	k := len(d.taps) - 1
	d.in = append(d.in, iq...)
	for i := 0; i+k < len(d.in); i++ {
		var re, im float64
		for j, t := range d.taps {
			re += t * float64(real(d.in[i+j]))
			im += t * float64(imag(d.in[i+j]))
		}
		d.y = append(d.y, complex(re, im))
	}
	d.in = append(d.in[:0], d.in[len(d.in)-k:]...)

	const block = 48
	word := int(float64(len(unique)+2) * perSym)
	for d.next < 2 {
		d.next = 2
	}
	for d.next+block+word+4 < len(d.y) {
		p := 0.0
		for _, v := range d.y[d.next : d.next+block] {
			p += real(v)*real(v) + imag(v)*imag(v)
		}
		p /= block
		if d.noise == 0 {
			d.noise = p
		}
		if p < 5*d.noise {
			d.noise += (p - d.noise) * .01
			d.next += block
			continue
		}
		d.noise *= 1.0002 // so that a lasting rise of the noise is accepted
		best, at := 0.0, 0.0
		for i := 0; i < block*2; i++ {
			q := float64(d.next) + float64(i)/2
			if m, _ := d.match(q); cmplx.Abs(m) > best {
				best, at = cmplx.Abs(m), q
			}
		}
		if best < .8 {
			d.next += block
			continue
		}
		b, end, ok := d.read(at)
		if !ok {
			break // the rest has not arrived
		}
		emit(b)
		d.next = max(d.next+block, end)
	}
	if cut := d.next - 64; cut > Rate/10 {
		d.y = append(d.y[:0], d.y[cut:]...)
		d.base += int64(cut)
		d.next -= cut
	}
}

// read demodulates the burst whose synchronisation word begins near p. It
// reports false if it is not complete yet.
func (d *Demod) read(p float64) (b Burst, end int, ok bool) {
	// Exact timing: the best of a finer grid.
	best, at := 0.0, p
	for q := p - 1; q <= p+1; q += .1 {
		if m, _ := d.match(q); cmplx.Abs(m) > best {
			best, at = cmplx.Abs(m), q
		}
	}
	m, power := d.match(at)
	turn := cmplx.Phase(m)
	b = Burst{Sample: d.base + int64(at), Offset: turn / 2 / math.Pi * Baud, Signal: 10 * math.Log10(power+1e-20), Noise: 10 * math.Log10(d.noise+1e-20)}

	// Phase of the reference: the average over the known word.
	var ref complex128
	sum := 0
	for k := 0; k <= len(unique); k++ {
		if k > 0 {
			sum += unique[k-1]
		}
		ref += d.at(at+float64(k)*perSym) * step(-sum) * cmplx.Rect(1, -turn*float64(k))
	}
	phase, rate, amp := cmplx.Phase(ref), turn, cmplx.Abs(ref)/float64(len(unique)+1)
	last := sum & 7
	first := last
	var raw []complex128 // symbols before the phase is taken out
	var meant []float64  // phase the oscillators had, as far as each symbol tells
	lfsr := uint16(0x6959)
	need := 25
	errs, n := 0.0, 0
	for k := len(unique) + 1; len(b.Bits) < need; k++ {
		pos := at + float64(k)*perSym
		if int(pos)+3 >= len(d.y) {
			return b, 0, false
		}
		v := d.at(pos) * cmplx.Rect(1/amp, -phase-rate*float64(k))
		near := int(math.Round(cmplx.Phase(v)/(math.Pi/4))) & 7
		b.Points = append(b.Points, v)
		e := cmplx.Phase(v * step(-near))
		turned := phase + rate*float64(k)
		raw = append(raw, v*cmplx.Rect(1, turned))
		meant = append(meant, turned+e)
		// Follow what is left of the frequency error and the drift of the phase.
		phase += e * .3
		rate += e * .002
		phase -= e * .002 * float64(k)
		amp *= 1 + .05*(cmplx.Abs(v)-1)
		errs += e * e
		n++
		t := tribit[(near-last)&7]
		last = near
		for i := 2; i >= 0; i-- {
			bit := byte((lfsr ^ lfsr>>14) & 1)
			lfsr = lfsr>>1 | uint16(bit)<<14
			b.Bits = append(b.Bits, byte(t>>i&1)^bit)
		}
		if need == 25 && len(b.Bits) >= 25 {
			l := length(b.Bits)
			if l < 8*11 || l > longest*3 {
				break
			}
			need = 25 + 8*coded((l+7)/8)
		}
	}
	if need > 25 {
		b.Bits, errs = again(b.Points, raw, meant, first)
	}
	b.Error = math.Sqrt(errs / float64(max(n, 1)))
	return b, int(at + float64(len(unique)+1+n)*perSym), true
}

// again decides every symbol a second time, now that the phase is known
// before and after it. The phase of a radio that loses a few samples jumps, which
// no loop follows in time.
func again(points, raw []complex128, meant []float64, first int) (bits []byte, errs float64) {
	const reach = 7
	smooth := make([]float64, len(raw))
	for pass := 0; pass < 2; pass++ {
		for i := range raw {
			// A straight line through the neighbours, read off at i.
			var w0, w1, w2, y0, y1 float64
			for k := max(0, i-reach); k <= min(len(raw)-1, i+reach); k++ {
				if k == i {
					continue // a symbol must not vouch for itself
				}
				x := float64(k - i)
				w := 1 - math.Abs(x)/(reach+1)
				w0, w1, w2 = w0+w, w1+w*x, w2+w*x*x
				y0, y1 = y0+w*meant[k], y1+w*x*meant[k]
			}
			smooth[i] = (w2*y0 - w1*y1) / (w0*w2 - w1*w1)
		}
		errs = 0
		for i, v := range raw {
			points[i] = v * cmplx.Rect(1, -smooth[i])
			near := int(math.Round(cmplx.Phase(points[i]) / (math.Pi / 4)))
			e := cmplx.Phase(points[i] * step(-near))
			meant[i] = smooth[i] + e
			errs += e * e
		}
	}
	lfsr := uint16(0x6959)
	last := first
	for _, v := range points {
		near := int(math.Round(cmplx.Phase(v)/(math.Pi/4))) & 7
		t := tribit[(near-last)&7]
		last = near
		for i := 2; i >= 0; i-- {
			bit := byte((lfsr ^ lfsr>>14) & 1)
			lfsr = lfsr>>1 | uint16(bit)<<14
			bits = append(bits, byte(t>>i&1)^bit)
		}
	}
	return bits, errs
}

// length is the number of data bits announced in the header: 17 bits, lowest
// first, after three reserved ones.
func length(bits []byte) int {
	l := 0
	for i := 0; i < 17; i++ {
		l |= int(bits[3+i]) << i
	}
	return l
}

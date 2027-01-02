// Package modes receives 1090 MHz Mode S and ADS-B.
//
// The demodulator is our own design. Two existing decoders shaped it, and
// were studied for technique only:
//   - readsb (https://github.com/wiedehopf/readsb, GPL-3.0) and its dump1090
//     ancestors: 2.4 MS/s gives 12 samples per 5 bits, so pulse positions
//     repeat in five phases; replies with overlaid addresses are only
//     credible for aircraft already heard in clean messages.
//   - stream1090 (https://github.com/mgrone/stream1090, GPL-3.0): the parity
//     check is a better judge of a message than the shape of its preamble.
//
// The message formats are from J. Sun, "The 1090 Megahertz Riddle" (2nd ed.)
// and ICAO Annex 10.
package modes

import (
	"math"
	"slices"
	"time"
)

// Rate is the only sample rate the demodulator accepts.
const Rate = 2400000

// Time inside the demodulator is counted in units of a fifth of a sample,
// which is exactly a twelfth of a microsecond.
const (
	unitsPerSample = 5
	unitsPerBit    = 12
	preambleUnits  = 8 * unitsPerBit
	longUnits      = preambleUnits + 112*unitsPerBit
	longSamples    = longUnits/unitsPerSample + 4
)

// Frame is one received message, not yet interpreted.
type Frame struct {
	Data   []byte // 7 or 14 bytes, after any repair
	Sample uint64 // position of the first pulse, in samples since start
	Time   time.Time
	Signal float64 // dBFS
	Fixed  int     // number of repaired bits
	Addr   uint32  // sender
}

// Stats counts what the demodulator did.
type Stats struct {
	Samples    uint64  `json:"samples"`
	Candidates uint64  `json:"candidates"`
	Accepted   uint64  `json:"accepted"`
	Repaired   uint64  `json:"repaired"`
	Strong     uint64  `json:"strong"` // above -3 dBFS: gain may be too high
	NoisePower float64 `json:"-"`
	NoiseCount uint64  `json:"-"`
}

type Demod struct {
	mag   []float32
	sum   []float64 // running integral of mag; sum[i] covers mag[:i]
	base  uint64    // sample number of mag[0]
	clock time.Time
	stats Stats
	known map[uint32]uint64 // address -> sample number when last confirmed
	bits  [112]float32
	msg   [14]byte
	order []int
}

func NewDemod() *Demod {
	return &Demod{known: map[uint32]uint64{}, order: make([]int, 0, 112)}
}

func (d *Demod) Stats() Stats { return d.stats }

// Process demodulates the next samples. now is when the last one arrived.
func (d *Demod) Process(iq []complex64, now time.Time, emit func(Frame)) {
	for _, v := range iq {
		d.mag = append(d.mag, float32(math.Sqrt(float64(real(v)*real(v)+imag(v)*imag(v)))))
	}
	d.stats.Samples += uint64(len(iq))
	d.clock = now
	if len(d.mag) < 2*longSamples {
		return
	}
	d.sum = slices.Grow(d.sum[:0], len(d.mag)+1)[:len(d.mag)+1]
	acc := 0.0
	d.sum[0] = 0
	for i, m := range d.mag {
		acc += float64(m)
		d.sum[i+1] = acc
	}
	end := len(d.mag) - longSamples
	next := d.scan(end, emit)
	n := copy(d.mag, d.mag[next:])
	d.mag = d.mag[:n]
	d.base += uint64(next)
}

// Wave returns the strength of the signal over the length of a message, 2.4
// million values a second from 2 µs before the first pulse, and the sample it
// starts at. It works only inside emit, for the message just given.
func (d *Demod) Wave(f Frame) []float32 {
	from := int(f.Sample-d.base) - 5
	to := from + 5 + (preambleUnits+len(f.Data)*8*unitsPerBit)/unitsPerSample + 5
	if from < 0 || to > len(d.mag) {
		return nil
	}
	return slices.Clone(d.mag[from:to])
}

// area integrates the signal from the start of the buffer to unit u.
func (d *Demod) area(u int) float64 {
	i := u / unitsPerSample
	return d.sum[i] + float64(d.mag[i])*float64(u-i*unitsPerSample)*(1.0/unitsPerSample)
}

// preamble compares the four pulses at 0, 1, 3.5 and 4.5 µs with the gaps
// around them. It returns the mean pulse level and mean gap level.
func (d *Demod) preamble(i, phase int) (pulse, gap float64) {
	sum, mag := d.sum[i:i+19], d.mag[i:i+19]
	var a [len(edges)]float64
	for k, e := range &edgesAt[phase] {
		a[k] = sum[e.sample] + float64(mag[e.sample])*e.part
	}
	p := (a[1] - a[0]) + (a[3] - a[2]) + (a[5] - a[4]) + (a[7] - a[6])
	// The gap after the last pulse is cut short: a message that starts late
	// inside another one is still worth trying.
	g := (a[2] - a[1]) + (a[4] - a[3]) + (a[6] - a[5]) + (a[8] - a[7])
	return p / 24, g / 60
}

// edges are the units at which the pulses of a preamble begin and end, and
// where the gap after them does.
var edges = [...]int{0, 6, 12, 18, 42, 48, 54, 60, 84}

// edgesAt is the same in samples, for each of the five places within one at
// which a message can begin.
var edgesAt = func() (t [unitsPerSample][len(edges)]struct {
	sample int
	part   float64
}) {
	for p := range t {
		for k, e := range edges {
			t[p][k].sample = (p + e) / unitsPerSample
			t[p][k].part = float64((p+e)%unitsPerSample) / unitsPerSample
		}
	}
	return
}()

const preambleRatio = 1.55

func (d *Demod) scan(end int, emit func(Frame)) int {
	i := 0
	var noise float64
	var noiseN uint64
	for ; i < end; i++ {
		// Cheap test first: the first pulse must rise above what follows it.
		m := d.mag
		if i%64 == 0 {
			noise += float64(m[i]) * float64(m[i])
			noiseN++
		}
		if m[i]+m[i+1] <= m[i+4]+m[i+5] || m[i+8]+m[i+9]+m[i+10] <= 1.1*(m[i+5]+m[i+6]+m[i+7]) {
			continue
		}
		best, bestU := 0.0, -1
		var level float64
		for p := 0; p < unitsPerSample; p++ {
			pulse, gap := d.preamble(i, p)
			if r := pulse / (gap + 1e-9); r > best {
				best, bestU, level = r, i*unitsPerSample+p, pulse
			}
		}
		if best < preambleRatio {
			continue
		}
		d.stats.Candidates++
		f, ok := d.try(bestU)
		if !ok {
			continue
		}
		f.Sample = d.base + uint64(bestU/unitsPerSample)
		f.Time = d.clock.Add(-time.Duration(len(d.mag)-i) * time.Second / Rate)
		f.Signal = 20 * math.Log10(level+1e-9)
		d.stats.Accepted++
		if f.Fixed > 0 {
			d.stats.Repaired++
		}
		if f.Signal > -3 {
			d.stats.Strong++
		}
		emit(f)
		i += (preambleUnits+len(f.Data)*8*unitsPerBit)/unitsPerSample - 2
	}
	d.stats.NoisePower += noise
	d.stats.NoiseCount += noiseN
	return i
}

// try demodulates around the best preamble position and keeps the most
// convincing result. The preamble only fixes the timing roughly, so its
// neighbours are tried too.
func (d *Demod) try(u int) (Frame, bool) {
	for _, off := range [...]int{0, 1, -1, 2, -2, 3, -3} {
		if u+off < 0 {
			continue
		}
		if f, ok := d.decode(u + off); ok {
			return f, true
		}
	}
	return Frame{}, false
}

func (d *Demod) slice(from int, bits []float32) {
	// Half a bit is one sample and one unit more, so there is nothing to
	// divide. area(from) written out:
	i := from / unitsPerSample
	k := from - i*unitsPerSample
	sum, mag := d.sum, d.mag
	next := func() float64 {
		i++
		if k++; k == unitsPerSample {
			i, k = i+1, 0
		}
		return sum[i] + float64(mag[i])*float64(k)*(1.0/unitsPerSample)
	}
	a := d.area(from)
	for n := range bits {
		// A one is a pulse in the first half of the bit, a zero in the second.
		mid := next()
		end := next()
		bits[n] = float32(2*mid - a - end)
		a = end
	}
}

// pack writes the bits into m. Noise makes ones and zeros at random, which no
// processor can foresee, so there is no branch here.
func pack(m []byte, bits []float32) []byte {
	m = m[:len(bits)/8]
	for i := range m {
		v := uint32(0)
		for _, b := range (*[8]float32)(bits[8*i:]) {
			u := math.Float32bits(b)
			v = v<<1 | (^u&-u)>>31 // above zero
		}
		m[i] = byte(v)
	}
	return m
}

func (d *Demod) decode(u int) (Frame, bool) {
	start := u + preambleUnits
	d.slice(start, d.bits[:8])
	df := 0
	for _, b := range d.bits[:5] {
		df <<= 1
		if b > 0 {
			df |= 1
		}
	}
	switch df {
	case 0, 4, 5, 11:
		d.slice(start+8*unitsPerBit, d.bits[8:56])
		return d.accept(d.bits[:56], df)
	case 16, 17, 18, 20, 21:
		d.slice(start+8*unitsPerBit, d.bits[8:112])
		return d.accept(d.bits[:112], df)
	case 24, 25, 26, 27, 28, 29, 30, 31:
		return Frame{}, false
	}
	// One wrong bit in the format field would hide an extended squitter.
	if one := df ^ 17; one&(one-1) == 0 {
		d.slice(start+8*unitsPerBit, d.bits[8:112])
		return d.accept(d.bits[:112], df)
	}
	return Frame{}, false
}

const (
	trustFor  = 60 * Rate // how long an address stays credible after a clean message
	weakestIn = 10        // repairs may only touch the least certain bits
)

func (d *Demod) trusted(addr uint32) bool {
	at, ok := d.known[addr]
	return ok && d.base-min(at, d.base) < trustFor
}

func (d *Demod) accept(bits []float32, df int) (Frame, bool) {
	f, ok := d.check(bits, df)
	if ok {
		f.Data = slices.Clone(f.Data)
	}
	return f, ok
}

// check is accept, but the data of its frame are only lent.
func (d *Demod) check(bits []float32, df int) (Frame, bool) {
	m := pack(d.msg[:], bits)
	r := residual(m)
	addr := uint32(m[1])<<16 | uint32(m[2])<<8 | uint32(m[3])
	switch df {
	case 17, 18:
		if r == 0 {
			d.trust(addr)
			return Frame{Data: m, Addr: addr}, true
		}
	case 11:
		if r == 0 {
			d.trust(addr)
			return Frame{Data: m, Addr: addr}, true
		}
		if r < 80 && d.trusted(addr) { // overlaid with an interrogator code
			return Frame{Data: m, Addr: addr}, true
		}
		return Frame{}, false
	default:
		if df != 17 && df != 18 && isReply(df) {
			if d.trusted(r) {
				return Frame{Data: m, Addr: r}, true
			}
			return Frame{}, false
		}
	}
	// Extended squitter with damage: repair one bit, or two for an aircraft
	// already known, if the wrong bits are ones we were unsure about.
	one, single := longSyndrome[r]
	if !single && !d.trusted(addr) {
		return Frame{}, false // the common case for noise: stop here
	}
	weak := d.weakest(bits)
	flip := func(is ...int) (Frame, bool) {
		for _, i := range is {
			m[i/8] ^= 0x80 >> (i % 8)
		}
		if f := m[0] >> 3; f != 17 && f != 18 {
			return Frame{}, false
		}
		addr := uint32(m[1])<<16 | uint32(m[2])<<8 | uint32(m[3])
		if !d.trusted(addr) {
			return Frame{}, false
		}
		return Frame{Data: m, Addr: addr, Fixed: len(is)}, true
	}
	if single {
		if abs32(bits[one]) <= 2.5*abs32(bits[weak[len(weak)-1]]) {
			return flip(one)
		}
		return Frame{}, false
	}
	for _, i := range weak {
		if j, ok := longSyndrome[r^longBit[i]]; ok && slices.Contains(weak, j) {
			return flip(i, j)
		}
	}
	return Frame{}, false
}

// weakest returns the positions of the bits with the smallest margins, the
// smallest first.
func (d *Demod) weakest(bits []float32) []int {
	w := d.order[:0]
	for i, b := range bits {
		v := abs32(b)
		if len(w) == weakestIn {
			if v >= abs32(bits[w[len(w)-1]]) {
				continue
			}
			w = w[:len(w)-1]
		}
		at := len(w)
		for at > 0 && abs32(bits[w[at-1]]) > v {
			at--
		}
		w = slices.Insert(w, at, i)
	}
	d.order = w
	return w
}

var longBit = func() (t [112]uint32) {
	for s, i := range longSyndrome {
		t[i] = s
	}
	return
}()

func isReply(df int) bool { return df == 0 || df == 4 || df == 5 || df == 16 || df == 20 || df == 21 }

func (d *Demod) trust(addr uint32) {
	d.known[addr] = d.base
	if len(d.known) > 4096 {
		for a, at := range d.known {
			if d.base-at > trustFor {
				delete(d.known, a)
			}
		}
	}
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

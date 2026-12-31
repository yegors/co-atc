// Package beacon reads radio navigation beacons between 108 and 118 MHz: the
// bearing a VOR tells, the deviation of an ILS localizer, and the name both
// send in Morse. The signal formats are from ICAO Annex 10 volume I.
package beacon

import (
	"math"
	"math/cmplx"
	"sort"
	"strings"

	"github.com/yegors/co-atc/internal/dsp"
)

// Rate is the sample rate a Reader wants.
const Rate = 48000

// Reading is what the beacon said in the last moments. Unknown is nil.
type Reading struct {
	Kind    string     `json:"kind"`             // vor, ils, or empty while there is no signal
	Radial  *float64   `json:"radial,omitempty"` // VOR: degrees from the beacon to this antenna, by the beacon's own north
	Quality float64    `json:"quality"`          // 0 to 1, how steady the reading is
	DDM     *float64   `json:"ddm,omitempty"`    // ILS: difference of modulation; positive = the 90 Hz side, left of the centre line on approach
	Ident   string     `json:"ident,omitempty"`  // Morse name
	Age     float64    `json:"ident_age"`        // seconds since the name was last heard in full
	Tone    bool       `json:"tone"`             // the Morse tone is on now
	Morse   string     `json:"morse,omitempty"`  // the same as dots and dashes
	Signal  float64    `json:"signal"`           // carrier over noise, dB
	Var     float64    `json:"var"`              // VOR: depth of the turning signal, normally 0.3
	Ref     float64    `json:"ref"`              // VOR: depth of the reference, normally 0.3; 0 until it is known
	M90     float64    `json:"m90"`              // ILS depths, normally 0.2
	M150    float64    `json:"m150"`
	Phases  [2]float64 `json:"phases"` // of the two 30 Hz signals, degrees, for drawing
}

// Reader looks at one second at a time, four times a second. It locks onto the
// carrier, and it knows what a VOR's reference looks like: a tone at 9960 Hz
// whose frequency swings by 480 Hz, 30 times a second. Comparing the signal
// with that whole pattern, turned to every possible angle, finds the bearing
// of beacons that are far too weak for a receiver that needs to hear the tone.
//
// The tone lies on both sides of the carrier. The two are compared separately,
// because on the air they do not always add up: a real beacon, weakly heard,
// had them 12 degrees apart, evenly about the true bearing. A
// second bearing that fits nearly as well means a reflection, and then none is
// given. Both were present there on one antenna, 80 degrees apart.
type Reader struct {
	buf   []complex64
	fft   *dsp.FFT
	win   []float32
	n     int64
	fit   [2][120]float64 // for the part above the carrier and the part below
	count float64
	depth float64 // of the reference, squared, averaged like fit
	kind  string
	since int
	keyer
}

const (
	hop   = Rate / 4
	low   = 4000 // rate after filtering
	ratio = Rate / low
)

func New() *Reader {
	f, _ := dsp.NewFFT(Rate)
	return &Reader{fft: f}
}

// Process returns a reading for every quarter of a second.
func (r *Reader) Process(z []complex64, emit func(Reading)) {
	r.buf = append(r.buf, z...)
	for len(r.buf) >= Rate+4*ratio {
		emit(r.second(r.buf))
		r.n++
		r.buf = append(r.buf[:0], r.buf[hop:]...)
	}
}

// swing is one turn of the reference as the phase it gives the 9960 Hz tone.
var swing = func() (t [2048]complex128) {
	for i := range t {
		t[i] = cmplx.Rect(1, -16*math.Sin(2*math.Pi*(float64(i)+.5)/float64(len(t))))
	}
	return
}()

// around moves hz to zero and reduces the rate. The filter is a double
// running mean, whose zeros fall on what would fold onto the signal.
func around(z []complex64, hz float64, t0 float64) []complex128 {
	out := make([]complex128, low)
	st := cmplx.Rect(1, -2*math.Pi*hz/Rate)
	osc := cmplx.Rect(1, -2*math.Pi*math.Mod(hz*t0, 1))
	var a [low + 2]complex128
	for i := range a {
		for k := 0; k < ratio; k++ {
			a[i] += complex128(z[i*ratio+k]) * osc
			osc *= st
		}
	}
	for i := range out {
		out[i] = (a[i]/2 + a[i+1] + a[i+2]/2) / (2 * ratio)
	}
	return out
}

func (r *Reader) second(z []complex64) Reading {
	t0 := float64(r.n%4) / 4
	// The carrier is the strongest line within 1 kHz of the channel.
	x := append([]complex64(nil), z[:Rate]...)
	for i := range x {
		x[i] *= complex(float32(.5-.5*math.Cos(2*math.Pi*(float64(i)+.5)/Rate)), 0)
	}
	r.fft.Forward(x)
	pw := func(k int) float64 { v := x[(k+Rate)%Rate]; return float64(real(v)*real(v) + imag(v)*imag(v)) }
	best := 0
	for k := -1000; k <= 1000; k++ {
		if pw(k) > pw(best) {
			best = k
		}
	}
	var noise []float64
	for k := 3000; k < 5000; k += 2 {
		noise = append(noise, pw(k), pw(-k))
	}
	sort.Float64s(noise)
	floor := noise[len(noise)/2] / math.Ln2
	out := Reading{Signal: math.Round(10*math.Log10(pw(best)/floor+1e-9)*10) / 10}
	if out.Signal < 18 { // no carrier: nothing heard before is true any more
		r.count, r.depth, r.kind, r.keyer = 0, 0, "", keyer{}
		return out
	}
	r.forget()
	out.Ident, out.Tone, out.Morse, out.Age = r.name, r.on, r.sent, float64(r.quiet)/4
	near, side := math.Sqrt(pw(best+1)/pw(best)), 1.0
	if pw(best-1) > pw(best+1) {
		near, side = math.Sqrt(pw(best-1)/pw(best)), -1
	}
	fc := float64(best) + side*math.Max(0, math.Min(.5, (2*near-1)/(near+1)))

	mid, up, down := around(z, fc, t0), around(z, fc+9960, t0), around(z, fc-9960, t0)
	// Phase of the carrier: a running mean over a tenth of a second.
	car := make([]complex128, low)
	const half = low / 20
	var sum complex128
	cnt := 0
	for i := -half; i < low; i++ {
		if j := i + half; j < low {
			sum += mid[j]
			cnt++
		}
		if j := i - half; j >= 0 {
			sum -= mid[j]
			cnt--
		}
		if i >= 0 {
			car[i] = sum / complex(float64(cnt), 0)
		}
	}
	audio := make([]float64, low)
	var sub [2][]complex128
	sub[0], sub[1] = make([]complex128, low), make([]complex128, low)
	for i, c := range car {
		u := cmplx.Conj(c) / complex(real(c)*real(c)+imag(c)*imag(c)+1e-30, 0)
		audio[i] = real(mid[i]*u) - 1
		sub[0][i], sub[1][i] = up[i]*u, cmplx.Conj(down[i]*u)
	}
	tone := func(hz float64) complex128 {
		var a complex128
		for i, v := range audio {
			a += complex(v, 0) * cmplx.Rect(1, -2*math.Pi*hz*(t0+(float64(i)+1.5)/low))
		}
		return a * 2 / low
	}
	v30 := tone(30)
	out.Var, out.M90, out.M150 = cmplx.Abs(v30), cmplx.Abs(tone(90)), cmplx.Abs(tone(150))

	pattern := func(side int, deg float64) float64 {
		var a complex128
		at, step := (30*(t0+1.5/low)+deg/360)*float64(len(swing)), 30.0/low*float64(len(swing))
		at = math.Mod(at, float64(len(swing))) + float64(len(swing))
		for _, v := range sub[side] {
			a += v * swing[int(at)%len(swing)]
			at += step
		}
		return cmplx.Abs(a)
	}
	// How well every bearing fits, averaged over the last seconds: the beacon
	// does not move, so what is steady is real.
	vari := cmplx.Phase(v30) * 180 / math.Pi
	r.count = math.Min(r.count+1, 120)
	for side := range r.fit {
		var fit [120]float64
		for i := range fit {
			p := pattern(side, vari+float64(3*i))
			fit[i] = p * p
		}
		order := fit
		sort.Float64s(order[:])
		for i := range fit { // noise alone now has a median of 1
			fit[i] /= order[60] + 1e-30
			r.fit[side][i] += (fit[i] - r.fit[side][i]) / r.count
		}
	}
	rad, _, peak, rival := bearing(&r.fit)
	// Its depth is measured by power, not by the pattern: the tone may be some
	// hertz off, which a pattern of a whole second does not forgive. One second
	// is too short to tell it from the noise, so this too is an average.
	power := -floor * 2 * 1121
	for k := -560; k <= 560; k++ {
		power += pw(best+9960+k) + pw(best-9960+k)
	}
	carrier := pw(best-2) + pw(best-1) + pw(best) + pw(best+1) + pw(best+2)
	r.depth += (2*power/carrier - r.depth) / r.count
	if r.count >= 60 {
		out.Ref = math.Round(math.Sqrt(math.Max(0, r.depth))*1000) / 1000
	}
	r.key(audio, t0)
	switch {
	case out.Var > .15 && out.Var < .6 && peak > 1.44+9.5/math.Sqrt(math.Ceil(r.count/4)) && rival-1.44 < .5*(peak-1.44):
		r.kind, r.since = "vor", 0
		out.Radial = &rad
		out.Quality = math.Min(1, peak/30)
		out.Phases = [2]float64{math.Mod(vari+rad+720, 360), math.Mod(vari+360, 360)}
	case out.Var > .2 && out.Var < .4: // a VOR, but its bearing cannot be read
		r.kind, r.since = "vor", 0
	case out.M90+out.M150 > .15 && out.Var < .08:
		r.kind, r.since = "ils", 0
		d := out.M90 - out.M150
		out.DDM = &d
		out.Quality = math.Min(1, (out.M90+out.M150)/.4)
	default:
		if r.since++; r.since > 8 {
			r.kind = ""
		}
	}
	out.Kind = r.kind
	return out
}

// bearing finds the angle that suits both sides best, allowing them to lean
// apart evenly by up to 9 degrees each way, and how well the best quite
// different angle does.
func bearing(fit *[2][120]float64) (deg, lean, peak, rival float64) {
	var sum [120]float64
	var lag [120]int
	for i := range sum {
		for d := -3; d <= 3; d++ {
			if v := (fit[0][(i+d+120)%120] + fit[1][(i-d+120)%120]) / 2; v > sum[i] {
				sum[i], lag[i] = v, d
			}
		}
	}
	best := 0
	for i := range sum {
		if sum[i] > sum[best] {
			best = i
		}
	}
	for i := range sum {
		if d := (i - best + 120) % 120; d > 8 && d < 112 {
			rival = math.Max(rival, sum[i])
		}
	}
	// Between the 3 degree steps: each side's own top.
	top := func(f *[120]float64, k int) float64 {
		// k can lie past either end; the angle keeps that, so that both can be averaged
		l, m, h := f[(k+119)%120], f[(k+120)%120], f[(k+121)%120]
		if c := l - 2*m + h; c < 0 {
			return 3 * (float64(k) + math.Max(-.5, math.Min(.5, .5*(l-h)/c)))
		}
		return 3 * float64(k)
	}
	a, b := top(&fit[0], best+lag[best]), top(&fit[1], best-lag[best])
	return math.Mod((a+b)/2+360, 360), (a - b) / 2, sum[best], rival
}

/* ---- Morse ---- */

// keyer reads the 1020 Hz identification.
type keyer struct {
	on    bool
	run   int // length of the present state in steps of 10 ms
	marks []int
	sign  string
	word  string
	seen  map[string]int
	name  string
	sent  string // the signs of name as they came
	signs string // the signs of word
	quiet int    // quarter seconds since name was heard
	high  float64
	side  float64
	low   float64
	unit  float64
	rest  []float64
}

// key looks at the last quarter of a second of audio.
func (k *keyer) key(audio []float64, t0 float64) {
	const step = low / 100
	if k.seen == nil {
		k.seen = map[string]int{}
		k.unit = 11 // 110 ms, usual for beacons
	}
	for s := low * 3 / 4; s+step <= low; s += step {
		tone := func(hz float64) float64 {
			var a complex128
			for i := s; i < s+step; i++ {
				a += complex(audio[i], 0) * cmplx.Rect(1, -2*math.Pi*hz*(t0+float64(i)/low))
			}
			return cmplx.Abs(a) * 2 / step
		}
		v := tone(1020)
		// Noise is as strong beside the tone as on it.
		k.side += ((tone(820)+tone(1220))/2 - k.side) * .01
		k.rest = append(k.rest, v)
		if len(k.rest) < 3 {
			continue
		}
		v = (k.rest[0] + k.rest[1] + k.rest[2]) / 3
		k.rest = k.rest[1:]
		if v > k.high {
			k.high += (v - k.high) * .5
		} else {
			k.high += (v - k.high) * .001
		}
		if v < k.low || k.low == 0 {
			k.low += (v - k.low) * .3
		} else {
			k.low += (v - k.low) * .002
		}
		on := v > k.low+(k.high-k.low)*.5 && k.high > 2.8*k.low && k.high > 2.2*k.side && k.high > .03 && k.high < .25
		k.run++
		if on != k.on {
			if k.on {
				k.mark(k.run)
			} else {
				k.space(k.run)
			}
			k.on, k.run = on, 0
		} else if !on && k.run == 60 {
			k.finish()
		}
	}
}

func (k *keyer) mark(n int) {
	if n < 4 || n > 80 {
		return
	}
	k.marks = append(k.marks, n)
	if len(k.marks) > 12 {
		k.marks = k.marks[1:]
	}
	// Dots and dashes separate at the middle between shortest and longest.
	lo, hi := 1000, 0
	for _, m := range k.marks {
		lo, hi = min(lo, m), max(hi, m)
	}
	if hi > 2*lo {
		k.unit = float64(lo+hi) / 4
	}
	if float64(n) > 2*k.unit {
		k.sign += "-"
	} else {
		k.sign += "."
	}
}

func (k *keyer) space(n int) {
	if float64(n) > 2*k.unit {
		k.letter()
	}
	if float64(n) > 5*k.unit {
		k.finish()
	}
}

func (k *keyer) letter() {
	if k.sign == "" {
		return
	}
	k.signs += k.sign + " "
	if c, ok := morse[k.sign]; ok {
		k.word += c
	} else {
		k.word += "?"
	}
	k.sign = ""
}

func (k *keyer) finish() {
	k.letter()
	if n := len(k.word); n >= 2 && n <= 4 && len(k.signs) >= 4+n && !strings.Contains(k.word, "?") {
		k.seen[k.word]++
		if k.seen[k.word] >= 2 && k.seen[k.word] >= k.seen[k.name] {
			k.name = k.word
		}
		if k.word == k.name {
			k.sent, k.quiet = strings.TrimSpace(k.signs), 0
		}
	}
	k.word, k.signs = "", ""
}

// forget drops a name that has not come again. Beacons send theirs at least
// every 30 seconds.
func (k *keyer) forget() {
	if k.quiet++; k.quiet > 4*75 {
		k.name, k.sent, k.seen, k.quiet = "", "", nil, 0
	}
}

var morse = map[string]string{".-": "A", "-...": "B", "-.-.": "C", "-..": "D", ".": "E", "..-.": "F", "--.": "G", "....": "H", "..": "I", ".---": "J", "-.-": "K", ".-..": "L", "--": "M", "-.": "N", "---": "O", ".--.": "P", "--.-": "Q", ".-.": "R", "...": "S", "-": "T", "..-": "U", "...-": "V", ".--": "W", "-..-": "X", "-.--": "Y", "--..": "Z",
	"-----": "0", ".----": "1", "..---": "2", "...--": "3", "....-": "4", ".....": "5", "-....": "6", "--...": "7", "---..": "8", "----.": "9"}

// Package rds reads the text that FM broadcast stations send beside the
// music, and measures the parts their signal is made of. The format is
// IEC 62106 and, for North America, NRSC-4-B. How others go about it:
// redsea (https://github.com/windytan/redsea, MIT).
package rds

import (
	"math"
	"math/cmplx"
	"strings"
)

// Rate is the sample rate a Reader wants.
const Rate = 240000

const (
	decim = 24 // to 10 kHz for the data
	slow  = Rate / decim
	baud  = 1187.5
)

// Station is what is known of a broadcast.
type Station struct {
	PI      uint16  `json:"pi,omitempty"`
	Call    string  `json:"call,omitempty"` // call sign worked out from PI, for the United States
	Name    string  `json:"name,omitempty"` // eight letters, often used as a ticker
	Text    string  `json:"text,omitempty"` // song or programme
	Genre   string  `json:"genre,omitempty"`
	Traffic bool    `json:"traffic"`
	Stereo  bool    `json:"stereo"`
	Good    float64 `json:"good"`  // part of the data that arrives intact
	Pilot   float64 `json:"pilot"` // deviation in kHz of the 19 kHz tone, normally 7
	Data    float64 `json:"data"`  // deviation of the data signal, normally 2 to 4
	Peak    float64 `json:"peak"`  // deviation of everything, at most 75 to 82
	MPX     []uint8 `json:"mpx"`   // spectrum of the multiplex 0 to 80 kHz, half dB steps from -120
}

type Reader struct {
	prev   complex64
	n      int
	pilot  complex128 // running phasor at 19 kHz
	osc    complex128
	lp     [3]complex128
	acc    complex128
	cnt    int
	hist   []complex128
	base   int
	mpx    []float64
	win    int
	peak   float64
	phase  complex128 // running average of the squared data: twice its phase
	clock  float64
	energy [8]float64
	last   byte
	sr     uint32
	bits   int
	synced bool
	want   int
	group  [4]uint16
	have   [4]bool
	okRun  float64
	name   [8]byte
	text   [64]byte
	ab     int
	s      Station
	pi     map[uint16]int
	nameOK [4]bool
	buf    []complex128
	amp    float64
	spec   []float64
}

func New() *Reader { return &Reader{osc: 1, ab: -1, pi: map[uint16]int{}, spec: make([]float64, 160)} }

// Process takes samples of the station, centred, and calls emit four times a second.
func (r *Reader) Process(z []complex64, emit func(Station)) {
	st := cmplx.Rect(1, -2*math.Pi*19000/Rate)
	for _, v := range z {
		d := v * complex(real(r.prev), -imag(r.prev))
		r.prev = v
		f := math.Atan2(float64(imag(d)), float64(real(d))) / 2 / math.Pi * Rate // hertz
		// The data carrier is three times the pilot, so the pilot removes any
		// error of frequency.
		x := complex(f, 0) * r.osc
		r.osc *= st
		r.pilot += (x - r.pilot) / 6000
		o3 := r.osc * r.osc * r.osc
		r.lp[0] += (complex(f, 0)*o3 - r.lp[0]) * .12
		r.lp[1] += (r.lp[0] - r.lp[1]) * .12
		r.acc += r.lp[1]
		if r.n++; r.n%decim == 0 {
			p := r.pilot
			if a := cmplx.Abs(p); a > 1 {
				p /= complex(a, 0)
				p = p * p * p
			} else {
				p = 1
			}
			r.symbol(r.acc / decim * cmplx.Conj(p))
			r.acc = 0
		}
		r.mpx = append(r.mpx, f)
		if len(r.mpx) == Rate/4 {
			r.osc /= complex(cmplx.Abs(r.osc), 0)
			r.measure()
			r.mpx = r.mpx[:0]
			emit(r.s)
		}
	}
}

func (r *Reader) measure() {
	r.s.Pilot = 2 * cmplx.Abs(r.pilot) / 1000
	r.s.Stereo = r.s.Pilot > 3
	r.s.Data = r.amp * 2 / 1000
	const n = 960 // 250 Hz per bin
	pw := make([]float64, 320)
	mean, top := 0.0, 0.0
	for _, v := range r.mpx {
		mean += v / float64(len(r.mpx))
	}
	for _, v := range r.mpx {
		top = math.Max(top, math.Abs(v-mean))
	}
	r.s.Peak = top / 1000
	cos := make([]complex128, n)
	for i := range cos {
		cos[i] = cmplx.Rect(1, -2*math.Pi*float64(i)/n)
	}
	const looks = 12
	for l := 0; l < looks; l++ {
		s := r.mpx[l*len(r.mpx)/looks:]
		for k := range pw {
			var a complex128
			for i := 0; i < n; i++ {
				w := .5 - .5*real(cos[i])
				a += complex((s[i]-mean)*w, 0) * cos[i*k%n]
			}
			pw[k] += real(a)*real(a) + imag(a)*imag(a)
		}
	}
	r.s.MPX = make([]uint8, 160)
	for i := range r.s.MPX {
		p := math.Max(pw[2*i], pw[2*i+1]) / looks * 16 / n / n / 75000 / 75000
		r.spec[i] += (p - r.spec[i]) * .5
		r.s.MPX[i] = uint8(math.Max(0, math.Min(255, (10*math.Log10(r.spec[i]+1e-13)+120)*2)))
	}
}

const perBit = slow / baud // 8.42 samples

// symbol takes data samples at 10 kHz.
func (r *Reader) symbol(v complex128) {
	r.hist = append(r.hist, v)
	if len(r.hist) < 64 {
		return
	}
	// One bit is a wave: up then down, or the other way round.
	for {
		if r.clock+perBit+3 >= float64(len(r.hist)) {
			break
		}
		bit := r.wave(r.clock)
		early, late := cmplx.Abs(r.wave(r.clock-.8)), cmplx.Abs(r.wave(r.clock+.8))
		half := cmplx.Abs(r.wave(r.clock + perBit/2))
		full := cmplx.Abs(bit)
		r.amp += (full/perBit*1.5 - r.amp) * .01
		// The wrong half of the clock gives nothing whenever two bits differ.
		r.energy[0] += (full - r.energy[0]) * .01
		r.energy[1] += (half - r.energy[1]) * .01
		r.clock += perBit + (late-early)/(full+1e-9)*.12
		if r.energy[1] > 1.15*r.energy[0] {
			r.clock += perBit / 2
			r.energy[0], r.energy[1] = r.energy[1], r.energy[0]
		}
		r.phase += (bit*bit - r.phase) * .02
		ref := cmplx.Sqrt(r.phase)
		if real(ref)*real(r.buf0())+imag(ref)*imag(r.buf0()) < 0 {
			ref = -ref
		}
		r.buf = append(r.buf[:0], ref)
		var b byte
		if real(bit*cmplx.Conj(ref)) > 0 {
			b = 1
		}
		r.bit(b ^ r.last)
		r.last = b
	}
	if cut := int(r.clock) - 4; cut > 0 {
		r.hist = append(r.hist[:0], r.hist[cut:]...)
		r.clock -= float64(cut)
	}
}

func (r *Reader) buf0() complex128 {
	if len(r.buf) == 0 {
		return 1
	}
	return r.buf[0]
}

func (r *Reader) wave(at float64) (a complex128) {
	for i := math.Ceil(math.Max(at, 0)); i < at+perBit && int(i) < len(r.hist); i++ {
		a += r.hist[int(i)] * complex(math.Sin(2*math.Pi*(i-at)/perBit), 0)
	}
	return a
}

// Each block of 26 bits ends in a check word mixed with an offset that tells
// its place in the group.
var offsets = [5]uint32{0x0fc, 0x198, 0x168, 0x1b4, 0x350}

func check(v uint32) uint32 { // v: 16 bits
	r := v << 10
	for i := 25; i >= 10; i-- {
		if r>>i&1 != 0 {
			r ^= 0x5b9 << (i - 10)
		}
	}
	return r & 0x3ff
}

func (r *Reader) bit(b byte) {
	r.sr = r.sr<<1 | uint32(b)
	r.bits++
	place := func() int {
		syn := check(r.sr>>10&0xffff) ^ r.sr&0x3ff
		for i, o := range offsets {
			if syn == o {
				return i
			}
		}
		return -1
	}
	if !r.synced {
		// Two good blocks in the right distance.
		if p := place(); p >= 0 {
			if p == 4 {
				p = 2
			}
			if r.want == p && r.bits == 26 {
				r.synced = true
				r.okRun = .5
				r.take(p, true)
			}
			r.want, r.bits = (p+1)%4, 0
		}
		return
	}
	if r.bits < 26 {
		return
	}
	r.bits = 0
	p := place()
	good := p == r.want || p == 4 && r.want == 2
	if !good { // a short burst of errors can be put right
		off := offsets[r.want]
		syn := check(r.sr>>10&0xffff) ^ r.sr&0x3ff ^ off
		for i := 0; i < 26 && !good; i++ {
			for _, e := range []uint32{1, 3} {
				w := e << i & 0x3ffffff
				if check(w>>10&0xffff)^w&0x3ff == syn {
					r.sr ^= w
					good = true
					break
				}
			}
		}
		r.okRun -= .02
	}
	t := 0.0
	if good {
		t = 1
	}
	r.okRun += (t - r.okRun) * .03
	r.take(r.want, good)
	r.want = (r.want + 1) % 4
	if r.okRun < .15 {
		r.lose()
		return
	}
	r.s.Good = math.Max(0, r.okRun)
}

// lose forgets the station when its data stops: what was read before says
// nothing about what is on the air now.
func (r *Reader) lose() {
	r.synced, r.want, r.ab, r.pi = false, 0, -1, map[uint16]int{}
	r.name, r.text, r.nameOK, r.have = [8]byte{}, [64]byte{}, [4]bool{}, [4]bool{}
	r.s.PI, r.s.Call, r.s.Name, r.s.Text, r.s.Genre, r.s.Traffic, r.s.Good = 0, "", "", "", "", false, 0
}

func (r *Reader) take(p int, good bool) {
	r.group[p], r.have[p] = uint16(r.sr>>10), good
	if p != 3 {
		return
	}
	g, h := r.group, r.have
	r.have = [4]bool{}
	if h[0] {
		if r.pi[g[0]]++; r.pi[g[0]] >= 3 && g[0] != r.s.PI {
			best := true
			for _, n := range r.pi {
				best = best && n <= r.pi[g[0]]
			}
			if best {
				r.s.PI, r.s.Call = g[0], call(g[0])
			}
		}
	}
	if !h[1] {
		return
	}
	r.s.Genre = genres[g[1]>>5&31]
	r.s.Traffic = g[1]>>10&1 != 0
	switch g[1] >> 11 {
	case 0, 1: // name, two letters at a time
		if h[3] {
			i := int(g[1] & 3)
			a, b := byte(g[3]>>8), byte(g[3])
			if r.name[2*i] != a || r.name[2*i+1] != b {
				r.nameOK = [4]bool{}
			}
			r.name[2*i], r.name[2*i+1], r.nameOK[i] = a, b, true
			if r.nameOK == [4]bool{true, true, true, true} {
				r.s.Name = clean(r.name[:])
			}
		}
	case 4: // text, four letters at a time
		if ab := int(g[1] >> 4 & 1); ab != r.ab {
			r.ab = ab
			r.text = [64]byte{}
		}
		i := int(g[1]&15) * 4
		if h[2] {
			r.text[i], r.text[i+1] = byte(g[2]>>8), byte(g[2])
		}
		if h[3] {
			r.text[i+2], r.text[i+3] = byte(g[3]>>8), byte(g[3])
		}
		t := r.text[:]
		for k, c := range t {
			if c == 0 {
				return // incomplete
			}
			if c == '\r' {
				t = t[:k]
				break
			}
		}
		r.s.Text = clean(t)
	}
}

func clean(b []byte) string {
	return strings.TrimSpace(strings.Map(func(c rune) rune {
		if c < ' ' || c > '~' {
			return ' '
		}
		return c
	}, string(b)))
}

// call works out a North American call sign (NRSC-4-B, annex D).
func call(pi uint16) string {
	n, first := int(pi), "K"
	switch {
	case pi >= 0x1000 && pi < 0x54a8:
		n -= 0x1000
	case pi >= 0x54a8 && pi < 0x994f:
		n, first = n-0x54a8, "W"
	default:
		return ""
	}
	return first + string([]byte{byte('A' + n/676), byte('A' + n/26%26), byte('A' + n%26)})
}

// genres of the North American list.
var genres = [32]string{"", "News", "Information", "Sports", "Talk", "Rock", "Classic rock", "Adult hits", "Soft rock", "Top 40", "Country", "Oldies", "Soft", "Nostalgia", "Jazz", "Classical", "Rhythm and blues", "Soft R&B", "Language", "Religious music", "Religious talk", "Personality", "Public", "College", "Spanish talk", "Spanish music", "Hip hop", "", "", "Weather", "Emergency test", "Emergency"}

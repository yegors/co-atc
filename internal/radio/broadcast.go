package radio

import (
	"math"
	"slices"

	"github.com/yegors/co-atc/internal/dsp"
)

// A strong broadcast station on medium wave does more to the first amplifier
// than leave copies of carriers (see ghosts): its voltage also moves the gain,
// a little less for everything while the station is loud. So its programme is
// on every channel, however strong the aircraft: a second voice under the
// first, and louder than it where a pilot speaks softly.
//
// The copies tell what is needed to undo that. A copy is the carrier times the
// voltage of the station. Divided by the carrier the aircraft's own speech
// drops out, and what is left is the programme alone. All strong carriers
// carry the same, so they are averaged. The gain follows its square, by the
// same factor on all channels, which is measured from the carriers too, and is
// then divided out of each channel before anything is decoded.
type broadcasts struct {
	score  []float64 // for each spacing of 500 Hz: how strong the copies are
	seen   []float64 // and how often there were two
	looks  int
	on     []*broadcast
	refs   []*reference
	inner  map[int]int      // bins with signals of the radio's own, and for how many looks to leave them out
	gain   [leakLen]float32 // what every channel is multiplied by now
	active bool
}

// broadcast is one station.
type broadcast struct {
	hz     float64 // its frequency, as the radio sees it
	depth  float64 // amplitude of a copy, relative to its carrier
	factor float64 // what the gain changes by when the square of the programme does by 1
	xy, xx float64 // its measurement
	ms     int
	low    float64
	mean   float64 // of the square of the programme
	signal float64
	noise  float64
	trust  float64
	idle   int // verdicts without copies
	sum    [leakLen]float64
	off    [leakLen]float64
	div    [leakLen]float64
	square [leakLen]float64
}

// reference is a strong carrier from which programmes are read.
type reference struct {
	hz    float64
	own   *dsp.Slice
	z     [leakLen]complex128
	level float64 // power of the carrier
	slow  float64 // of its amplitude, to take the speech from
	audio [leakLen]float64
	busy  float64 // power of audio
	sides map[*broadcast]*[2]side
	fresh int
}

type side struct {
	cut   *dsp.Slice
	phase complex128 // mean of copy times conjugate carrier
	last  complex128
	age   int
	good  int // ms it has been as strong as copies should be
}

const (
	leakRate  = dsp.AudioRate
	leakLen   = leakRate / 1000
	leakRefs  = 5
	leakMost  = 2     // stations
	leakLow   = 500e3 // hertz
	leakHigh  = 1720e3
	leakDepth = .05 // copies weaker than this mean less than a thousandth of the gain
	leakSlow  = .08 // of a high-pass filter, 200 Hz
	leakLines = int((leakHigh - leakLow) / dsp.BinHz)
)

func newBroadcasts() broadcasts {
	return broadcasts{score: make([]float64, leakLines), seen: make([]float64, leakLines), inner: map[int]int{}}
}

// look searches for stations, ten times a second, and picks the carriers that
// are the references until the next time.
func (b *broadcasts) look(g *ghosts, rate int) {
	edge := float64(rate) * .47
	strong := 0
	for _, p := range g.peaks[:min(4, len(g.peaks))] {
		k0 := int(math.Round(p.hz / dsp.BinHz))
		if p.power < g.floor(k0)*db2p(32) {
			break
		}
		strong++
		for i := range leakLines {
			d := i + int(leakLow/dsp.BinHz)
			if math.Abs(p.hz)+float64(d)*dsp.BinHz > edge {
				break
			}
			u, l := g.at(k0+d), g.at(k0-d)
			low, high := min(u, l), max(u, l)
			hit := 0.0
			if low > p.power*leakDepth*leakDepth/3 && high < low*db2p(ghostEven+2) && u >= g.at(k0+d-1) && u >= g.at(k0+d+1) {
				hit = 1
			}
			b.seen[i] += (hit - b.seen[i]) * .02
			if hit > 0 {
				b.score[i] += (math.Sqrt(low/p.power) - b.score[i]) * .1
			}
		}
	}
	if strong > 0 {
		b.looks++
		b.stations()
	}
	b.choose(g, rate)
}

func (b *broadcasts) stations() {
	at := func(hz float64) (best int) {
		c := int(math.Round((hz - leakLow) / dsp.BinHz))
		best = max(0, min(leakLines-1, c))
		for i := max(0, c-2); i <= min(leakLines-1, c+2); i++ {
			if b.seen[i] > b.seen[best] {
				best = i
			}
		}
		return best
	}
	b.on = slices.DeleteFunc(b.on, func(s *broadcast) bool {
		if b.seen[at(s.hz)] < .08 {
			s.idle++
		} else {
			s.idle = 0
		}
		return s.idle > 300
	})
	if len(b.on) >= leakMost {
		return
	}
	best := -1
	for i, v := range b.seen {
		hz := leakLow + float64(i)*dsp.BinHz
		if v > .3 && b.score[i] > leakDepth && (best < 0 || b.score[i] > b.score[best]) &&
			!slices.ContainsFunc(b.on, func(s *broadcast) bool { return math.Abs(s.hz-hz) < 4500 }) {
			best = i
		}
	}
	if best >= 0 {
		b.on = append(b.on, &broadcast{hz: leakLow + float64(best)*dsp.BinHz, depth: b.score[best]})
	}
}

func (b *broadcasts) choose(g *ghosts, rate int) {
	if len(b.on) == 0 {
		b.refs = nil
		return
	}
	for k, v := range b.inner {
		if b.inner[k]--; v <= 1 {
			delete(b.inner, k)
		}
	}
	for _, r := range b.refs {
		if r.fresh > 400 && !r.useful() {
			b.inner[int(math.Round(r.hz/dsp.BinHz))] = 100
		}
	}
	var keep []*reference
	for _, p := range g.peaks {
		if len(keep) == leakRefs {
			break
		}
		k := int(math.Round(p.hz / dsp.BinHz))
		if math.Abs(p.hz) > float64(rate)*.47 || b.inner[k]+b.inner[k-1]+b.inner[k+1] > 0 {
			continue
		}
		var r *reference
		for _, o := range b.refs {
			if math.Abs(o.hz-p.hz) < 700 && !slices.Contains(keep, o) {
				r = o
			}
		}
		if r == nil {
			own, err := dsp.NewSlice(rate, leakRate, 8000)
			if err != nil {
				return
			}
			own.SetOffset(p.hz)
			r = &reference{hz: p.hz, own: own, sides: map[*broadcast]*[2]side{}}
		}
		for _, s := range b.on {
			if r.sides[s] == nil {
				pair := new([2]side)
				for i := range pair {
					cut, err := dsp.NewSlice(rate, leakRate, 8000)
					if err != nil {
						return
					}
					pair[i].cut = cut
				}
				r.sides[s] = pair
			}
		}
		for s := range r.sides {
			if !slices.Contains(b.on, s) {
				delete(r.sides, s)
			}
		}
		keep = append(keep, r)
	}
	b.refs = keep
}

// useful reports whether the carrier has copies. The radio's own signals never
// went through the amplifier and have none.
func (r *reference) useful() bool {
	for _, p := range r.sides {
		if p[0].good+p[1].good > 0 {
			return true
		}
	}
	return false
}

// process takes the transform of one millisecond and finds the gain that
// makes up for the stations during it.
func (b *broadcasts) process(x []complex64, seq int) {
	b.active = len(b.on) > 0
	if !b.active {
		return
	}
	for _, r := range b.refs {
		p := 0.0
		for i, v := range r.own.Take(x, seq) {
			r.z[i] = complex128(v)
			p += real(r.z[i])*real(r.z[i]) + imag(r.z[i])*imag(r.z[i])
		}
		p /= leakLen
		if r.fresh++; r.fresh < 4 || p > 8*r.level || p < r.level/8 {
			r.level, r.slow, r.busy, r.fresh = p, math.Sqrt(p), 0, min(r.fresh, 4)
		}
		r.level += (p - r.level) * .05
		r.listen()
	}
	var total [leakLen]float64
	for _, s := range b.on {
		s.read(b.refs, x, seq)
		for i := range total {
			total[i] += s.factor * s.trust * (s.square[i] - s.mean)
		}
	}
	for i, v := range total {
		b.gain[i] = float32(1 / (1 + max(-.5, min(.5, v))))
	}
	for _, s := range b.on {
		s.measure(b.refs)
	}
}

// read finds the programme of a station.
func (s *broadcast) read(refs []*reference, x []complex64, seq int) {
	clear(s.sum[:])
	clear(s.off[:])
	for i := range s.div {
		s.div[i] = 1e-30
	}
	turned, weight := complex128(0), 0.0
	depth, parts := 0.0, 0.0
	mean := 0.0
	for _, r := range refs {
		pair := r.sides[s]
		if pair == nil {
			continue
		}
		for j := range pair {
			d := &pair[j]
			sign := 1 - 2*float64(j)
			d.cut.SetOffset(r.hz + sign*s.hz)
			var q [leakLen]complex128
			sum := complex128(0)
			for i, v := range d.cut.Take(x, seq) {
				z := r.z[i]
				q[i] = complex128(v) * complex(real(z), -imag(z))
				sum += q[i]
			}
			sum /= leakLen
			d.age++
			d.phase += (sum - d.phase) * complex(max(.02, 1/float64(d.age)), 0)
			a := math.Hypot(real(d.phase), imag(d.phase))
			// How far the mean turns in a millisecond tells how far the
			// frequency of the station is from what was thought.
			if d.age > 30 && d.last != 0 {
				t := d.phase * complex(real(d.last), -imag(d.last))
				if sign < 0 {
					t = complex(real(t), -imag(t))
				}
				turned += t / complex(a+1e-30, 0)
				weight += a
			}
			d.last = d.phase
			part := a / (r.level + 1e-30)
			// Something else may speak where a copy should be.
			if d.age < 12 || part < s.depth/1.7 || part > s.depth*1.7 {
				d.good = 0
				continue
			}
			d.good++
			depth += part * r.level
			parts += r.level
			mean += part * r.level
			u := complex(real(d.phase)/a, -imag(d.phase)/a)
			for i, v := range q {
				v *= u
				s.sum[i] += real(v)
				s.off[i] += imag(v)
				z := r.z[i]
				s.div[i] += part * (real(z)*real(z) + imag(z)*imag(z))
			}
		}
	}
	if weight > 0 {
		step := math.Atan2(imag(turned), real(turned)) / (2 * math.Pi) * 1000
		s.hz += max(-200, min(200, step)) * .02
	}
	if parts == 0 {
		s.trust *= .8
		return
	}
	s.depth += (depth/parts - s.depth) * .001
	sig, noise, square := 0.0, 0.0, 0.0
	for i := range s.sum {
		// Where the aircraft's own speech brings the carrier near zero
		// nothing can be read.
		d := max(s.div[i], .1*mean)
		v := max(0, min(3, s.sum[i]/d))
		o := s.off[i] / d
		s.square[i] = v * v
		square += v * v / leakLen
		sig += (v - 1) * (v - 1) / leakLen
		noise += o * o / leakLen
	}
	s.mean += (square - s.mean) * .004
	s.signal += (sig - s.signal) * .02
	s.noise += (noise - s.noise) * .02
	s.trust += (max(0, 1-s.noise/(s.signal+1e-9)) - s.trust) * .1
}

// measure finds how much the gain follows the programme. The speech of the
// aircraft has nothing to do with the programme, so it averages out. Slow
// changes are left out, and carriers without speech count most.
func (s *broadcast) measure(refs []*reference) {
	var v [leakLen]float64
	for i, q := range s.square {
		s.low += (q - s.low) * leakSlow
		v[i] = q - s.low
	}
	if s.trust < .8 {
		return
	}
	for _, r := range refs {
		// The radio's own signals never went through the amplifier.
		if pair := r.sides[s]; r.fresh < 200 || r.busy == 0 || pair == nil || pair[0].good < 200 && pair[1].good < 200 {
			continue
		}
		w := 1 / (r.busy + 1e-3)
		xy, xx := 0.0, 0.0
		for i, a := range r.audio {
			xy += v[i] * a * w
			xx += v[i] * v[i] * w
		}
		const keep = 1 - 1.0/100000 // a minute or so
		s.xy, s.xx, s.ms = s.xy*keep+xy, s.xx*keep+xx, s.ms+1
	}
	if s.ms > 3000 && s.xx > 0 {
		s.factor = max(-.3, min(.3, s.xy/s.xx))
	}
}

// listen notes what is heard on the carrier itself.
func (r *reference) listen() {
	e := 0.0
	for i, z := range r.z {
		a := math.Hypot(real(z), imag(z))
		if r.slow == 0 {
			r.slow = a
		}
		r.slow += (a - r.slow) * leakSlow
		r.audio[i] = max(-1, min(1, a/(r.slow+1e-30)-1))
		e += r.audio[i] * r.audio[i] / leakLen
	}
	r.busy += (e - r.busy) * .02
}

// Broadcast tells of a station on medium wave that disturbs the radio.
type Broadcast struct {
	KHz     float64 `json:"khz"`
	Copies  float64 `json:"copies"`  // dB, a copy relative to its carrier
	Removed bool    `json:"removed"` // its sound is taken out of the voice channels
}

func (b *broadcasts) list(skew float64) (out []Broadcast) {
	for _, s := range b.on {
		out = append(out, Broadcast{math.Round(s.hz/skew/1000*10) / 10, math.Round(20 * math.Log10(s.depth)), math.Abs(s.factor) > .001})
	}
	return out
}

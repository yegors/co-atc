package radio

import (
	"math"
	"slices"

	"github.com/yegors/co-atc/internal/dsp"
)

// Where a broadcast station on medium wave is strong, its signal reaches the
// first amplifier too and mixes there with everything else. Every strong
// carrier in the airband then has weak copies of itself, as far above and below
// it as the broadcast frequency: 1.05 MHz, say, which is exactly another
// channel. A copy talks like the original and opens the squelch of a channel
// on which nobody said a word.
//
// Mixing gives itself away. It always makes two copies, equally strong and
// equally far from the original. So a carrier is a copy if there is a much
// stronger one, and its mirror image on the other side of that is as strong as
// itself. Nothing has to be known about the stations.
type ghosts struct {
	acc   []float64
	count int
	peaks []line
	known []spacing
}

// spacing is a distance at which copies were seen in pairs. Once it is known,
// one copy is enough, for when somebody really speaks in the mirror place.
type spacing struct {
	hz    float64
	below float64 // dB the copies are weaker
	seen  int
	idle  int // verdicts since it was last seen
}

type line struct{ hz, power float64 } // hertz from the centre

const (
	ghostLooks = 25  // transforms in one verdict, every fourth: 100 ms
	ghostBelow = 12  // dB a copy is weaker than its original, at least
	ghostEven  = 4   // dB the two copies may differ
	ghostClear = 7   // dB they are above the noise, at least
	ghostSkew  = 300 // hertz they may be off the exact mirror place
	ghostNear  = 20e3
	ghostFar   = 2.3e6 // medium wave ends at 1.7 MHz, but two stations can add up
)

// add takes a transform and reports true when there is something new to judge.
func (g *ghosts) add(x []complex64) bool {
	n := len(x)
	if len(g.acc) != n {
		g.acc, g.count = make([]float64, n), 0
	}
	if g.count == 0 {
		clear(g.acc)
	}
	prev, cur := x[n-1], x[0]
	for i := range x { // a Hann window, see spectrum.add
		next := x[0]
		if i+1 < n {
			next = x[i+1]
		}
		re := 0.5*real(cur) - 0.25*(real(prev)+real(next))
		im := 0.5*imag(cur) - 0.25*(imag(prev)+imag(next))
		g.acc[i] += float64(re*re + im*im)
		prev, cur = cur, next
	}
	if g.count++; g.count < ghostLooks {
		return false
	}
	g.count = 0
	return true
}

// find lists the carriers strong enough to have visible copies.
func (g *ghosts) find() {
	g.peaks = g.peaks[:0]
	g.known = slices.DeleteFunc(g.known, func(k spacing) bool { return k.idle > 36000 || k.seen < 20 && k.idle > 3000 })
	for i := range g.known {
		g.known[i].idle++
	}
	n := len(g.acc)
	bar := g.floor(0) * db2p(ghostBelow+ghostClear)
	for k := -n * 9 / 20; k < n*9/20; k++ {
		p := g.at(k)
		if p > bar && p >= g.at(k-1) && p > g.at(k+1) && p > g.floor(k)*db2p(ghostBelow+ghostClear) {
			g.peaks = append(g.peaks, g.fine(k))
		}
	}
	slices.SortFunc(g.peaks, func(a, b line) int { return int(math.Copysign(1, b.power-a.power)) })
	// Sidebands of the strongest are not carriers of their own.
	kept := g.peaks[:0]
	for _, p := range g.peaks {
		if len(kept) < 24 && !slices.ContainsFunc(kept, func(q line) bool { return math.Abs(p.hz-q.hz) < 6000 }) {
			kept = append(kept, p)
		}
	}
	g.peaks = kept
}

func db2p(db float64) float64 { return math.Pow(10, db/10) }

func (g *ghosts) at(k int) float64 { n := len(g.acc); return g.acc[(k%n+n)%n] }

// floor is the noise in a bin near k.
func (g *ghosts) floor(k int) float64 {
	var v [65]float64
	for i := range v {
		v[i] = g.at(k + (i-32)*7)
	}
	slices.Sort(v[:])
	return v[26]
}

// fine finds where between the bins the line at k is.
func (g *ghosts) fine(k int) line {
	m, side, near := g.at(k), 1.0, g.at(k+1)
	if l := g.at(k - 1); l > near {
		side, near = -1, l
	}
	r := math.Sqrt(near / (m + 1e-30))
	return line{(float64(k) + side*max(0, min(.5, (2*r-1)/(r+1)))) * dsp.BinHz, m}
}

// strongest is the strongest line within some hertz of a place.
func (g *ghosts) strongest(hz, within float64) line {
	best := int(math.Round(hz / dsp.BinHz))
	for k := int(math.Ceil((hz - within) / dsp.BinHz)); float64(k)*dsp.BinHz <= hz+within; k++ {
		if g.at(k) > g.at(best) {
			best = k
		}
	}
	return g.fine(best)
}

// verdict is what one look says about a channel.
type verdict struct {
	carrier bool    // something is there
	of      float64 // the carrier it is a copy of, hertz; 0 if it is not
	power   float64
}

// source judges what is at hz. Like hz, the answer counts from the centre.
func (g *ghosts) source(hz float64) verdict {
	c := g.strongest(hz, 1500)
	edge := float64(len(g.acc)) * dsp.BinHz * .47
	if c.power < db2p(ghostClear)*g.floor(int(c.hz/dsp.BinHz)) {
		return verdict{}
	}
	for _, s := range g.peaks {
		if s.power < c.power*db2p(ghostBelow) {
			break // they are sorted
		}
		there := 2*s.hz - c.hz
		if math.Abs(s.hz-c.hz) < ghostNear || math.Abs(s.hz-c.hz) > ghostFar || math.Abs(there) > edge {
			continue
		}
		m := g.strongest(there, ghostSkew)
		if math.Abs(m.hz-there) <= ghostSkew && math.Abs(10*math.Log10(m.power/c.power)) < ghostEven && m.power > db2p(ghostClear)*g.floor(int(m.hz/dsp.BinHz)) {
			g.learn(math.Abs(s.hz-c.hz), 10*math.Log10(s.power/c.power))
			return verdict{true, s.hz, c.power}
		}
		if g.knows(math.Abs(s.hz-c.hz), 10*math.Log10(s.power/c.power)) && m.power > c.power {
			return verdict{true, s.hz, c.power}
		}
	}
	return verdict{carrier: true, power: c.power}
}

func (g *ghosts) learn(hz, below float64) {
	for i := range g.known {
		if k := &g.known[i]; math.Abs(k.hz-hz) < 150 {
			k.hz += (hz - k.hz) * .1
			k.below += (below - k.below) * .1
			k.seen, k.idle = k.seen+1, 0
			return
		}
	}
	if len(g.known) < 64 {
		g.known = append(g.known, spacing{hz, below, 1, 0})
	}
}

func (g *ghosts) knows(hz, below float64) bool {
	return slices.ContainsFunc(g.known, func(k spacing) bool {
		return k.seen >= 20 && math.Abs(k.hz-hz) < 150 && math.Abs(k.below-below) < 6
	})
}

// quietest is the noise per hertz in the emptiest part of the window, for
// signals so wide that there is no noise beside them.
func (g *ghosts) quietest() float64 {
	n := len(g.acc)
	v := make([]float64, 0, n/8)
	for k := -n * 2 / 5; k < n*2/5; k += 8 {
		v = append(v, g.at(k))
	}
	slices.Sort(v)
	// The transform is not scaled, and the window leaves 3/8 of the power.
	return v[len(v)/10] / ghostLooks / .375 / float64(n) / (float64(n) * dsp.BinHz)
}

// suspect turns single verdicts into a steady one.
type suspect struct {
	hold  int     // verdicts until the suspicion ends
	proof int     // verdicts for it, while the carrier counts as real
	alone int     // verdicts in a row, up to realFor, that found a carrier of its own
	level float64 // of that carrier
	of    float64
}

const (
	realFor  = 20 // a carrier that was there for 2 s without an original ...
	realHold = 40 // ... needs 4 s of evidence to become a copy: the match may be chance
)

func (s *suspect) hear(v verdict) float64 {
	if v.power < s.level/10 { // it has ended, and this is something weaker
		s.alone, s.proof, s.level = 0, 0, 0
	}
	if v.of != 0 {
		if s.proof++; s.alone < realFor || s.proof >= realHold {
			s.of, s.hold, s.alone = v.of, 4, 0
		}
		return s.of
	}
	s.proof = max(0, s.proof-1)
	if s.hold = max(0, s.hold-1); s.hold == 0 {
		s.of = 0
	}
	if !v.carrier {
		s.alone = max(0, s.alone-4) // fading, or the end of it
	} else if s.of == 0 {
		s.alone, s.level = min(realFor, s.alone+1), max(s.level*.98, v.power)
	}
	return s.of
}

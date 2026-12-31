package comms

import (
	"math"
	"slices"
	"time"

	"github.com/yegors/co-atc/internal/dsp"
	"github.com/yegors/co-atc/internal/radio"
)

// On a voice channel one speaks after the other, and the answer often comes
// within a tenth of a second. No squelch can close in between, so the change is
// found in the carrier: it goes away when the button is released, and the next
// transmitter's comes back some hertz beside it, because no two are tuned
// exactly alike.
const (
	msLen     = dsp.AudioRate / 1000
	breath    = 12  // ms without a carrier that may be a change of speaker
	released  = 260 // and that end what one speaker says, whoever is next
	fading    = 700 // the same while a weak rest of the carrier shows that it only faded
	confirm   = 70  // ms a new carrier is looked at before it is judged
	drift     = 150 // ms that a carrier must stay elsewhere, if it never went away
	otherHz   = 7.0 // further apart than this are two transmitters
	otherFast = 14.0
	otherDB   = 9.0
	lead      = 60 // ms kept before the carrier
)

// turn is what one speaker said.
type turn struct {
	pcm   []int16
	marks []dsp.Mark
	start time.Time
	on    int // ms with a carrier
}

func (t *turn) empty() bool { return len(t.pcm) == 0 }

// splitter cuts the sound of a channel into turns.
type splitter struct {
	done func(turn)

	cur   turn
	gap   int  // ms without a carrier up to now
	faint int  // of them with some rest of it
	back  int  // ms since it returned, while that is being judged
	hole  int  // length of the gap before that
	quiet int  // ms the squelch has been closed
	plain bool // no carrier to go by
}

// typical returns the middle offset and strength of the marks with a carrier.
func typical(m []dsp.Mark) (hz, cn0 float64, n int) {
	var h, c []float32
	for _, v := range m {
		if v.CN0 >= dsp.Heard {
			h, c = append(h, v.Hz), append(c, v.CN0)
		}
	}
	if len(h) == 0 {
		return 0, 0, 0
	}
	slices.Sort(h)
	slices.Sort(c)
	return float64(h[len(h)/2]), float64(c[len(c)/2]), len(h)
}

func tail(m []dsp.Mark, n int) []dsp.Mark { return m[max(0, len(m)-n):] }

// add takes the next frame, whose last sample was heard at now.
func (s *splitter) add(a radio.Audio, now time.Time) {
	pcm := a.Speech()
	if s.cur.empty() {
		if !a.Open {
			return
		}
		s.cur.start = now.Add(-time.Duration(len(pcm)) * time.Second / dsp.AudioRate)
		s.gap, s.faint, s.back, s.hole, s.quiet, s.plain = 0, 0, 0, 0, 0, len(a.Marks) == 0
	}
	s.cur.pcm = append(s.cur.pcm, pcm...)
	ms := len(pcm) / msLen
	if a.Open {
		s.quiet = 0
	} else {
		s.quiet += ms
	}
	if s.plain || len(a.Marks) != ms {
		if a.Open {
			s.cur.on += ms
		}
		s.cur.marks = append(s.cur.marks, make([]dsp.Mark, ms)...)
		if s.quiet >= fading {
			s.end(len(s.cur.marks) - s.quiet)
		} else if s.cur.on >= int(longest.Milliseconds()) {
			s.end(len(s.cur.marks))
		}
		return
	}
	for _, m := range a.Marks {
		s.cur.marks = append(s.cur.marks, m)
		if s.step(m, len(s.cur.marks)) {
			break
		}
	}
	if !s.cur.empty() && s.quiet >= released && s.cur.on == 0 {
		s.cur = turn{} // it opened, but for nothing
	}
}

// step judges the millisecond that was just added as number n, and reports
// whether that ended the turn without beginning another.
func (s *splitter) step(m dsp.Mark, n int) bool {
	if m.CN0 < dsp.Heard {
		s.gap++
		if m.CN0 > 0 {
			s.faint++
		}
		if s.back > 0 && s.gap > breath { // too short to say who that was
			s.back = 0
		}
		limit := released
		if s.faint > s.gap/5 { // still there, but too weak
			limit = fading
		}
		if s.gap >= limit && s.cur.on > 0 {
			s.end(n - s.gap)
			return true
		}
		return false
	}
	if s.gap >= breath && s.cur.on > 0 {
		s.back, s.hole = 1, s.gap
	}
	s.gap, s.faint = 0, 0
	s.cur.on++
	if s.back > 0 {
		if s.back++; s.back < confirm {
			return false
		}
		at := n - s.back // where the new carrier begins
		s.back = 0
		h0, c0, k := typical(tail(s.cur.marks[:at-s.hole+1], 1000))
		h1, c1, _ := typical(tail(s.cur.marks, confirm-35)) // the measurement needs a moment to settle
		if k > 0 && (math.Abs(h1-h0) > otherHz || math.Abs(c1-c0) > otherDB) {
			s.cut(at-s.hole+1, at)
		}
		return false
	}
	// One speaker straight after the other, or over the other.
	if n%20 == 0 && n > 2*drift {
		h1, _, k := typical(s.cur.marks[n-drift:])
		h0, _, l := typical(tail(s.cur.marks[:n-drift-40], 600))
		if k > drift*9/10 && l > drift && math.Abs(h1-h0) > otherFast && s.settled(n-drift, h1) {
			s.cut(n-drift, n-drift)
			return false
		}
	}
	if s.cur.on >= int(longest.Milliseconds()) {
		s.end(n)
		return true
	}
	return false
}

// settled reports whether the carrier has stayed near hz since from.
func (s *splitter) settled(from int, hz float64) bool {
	far := 0
	for _, m := range s.cur.marks[from:] {
		if math.Abs(float64(m.Hz)-hz) > otherFast/2 {
			far++
		}
	}
	return far < drift/5
}

// cut ends a turn after end ms and begins the next at from ms.
func (s *splitter) cut(end, from int) {
	t := s.cur
	next := turn{pcm: slices.Clone(t.pcm[min(len(t.pcm), from*msLen):]), marks: slices.Clone(t.marks[from:]), start: t.start.Add(time.Duration(from) * time.Millisecond)}
	_, _, next.on = typical(next.marks)
	s.end(end)
	s.cur = next
}

// end hands over the first n ms.
func (s *splitter) end(n int) {
	t := s.cur
	n = max(0, min(n, len(t.marks)))
	first := 0
	if !s.plain {
		first = max(0, slices.IndexFunc(t.marks[:n], func(m dsp.Mark) bool { return m.CN0 >= dsp.Heard })-lead)
	}
	t.marks, t.pcm = t.marks[first:n], t.pcm[min(first*msLen, len(t.pcm)):min(n*msLen, len(t.pcm))]
	t.start = t.start.Add(time.Duration(first) * time.Millisecond)
	s.cur, s.gap, s.faint, s.back, s.quiet = turn{}, 0, 0, 0, 0
	if t.on >= int(shortest.Milliseconds()) {
		s.done(t)
	}
}

// flush ends the running turn.
func (s *splitter) flush() {
	if !s.cur.empty() {
		s.end(len(s.cur.marks) - s.gap)
	}
}

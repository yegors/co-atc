package radio

import (
	"encoding/binary"
	"hash/fnv"
	"math"
	"slices"
	"time"
)

// Want is a frequency somebody would like to receive.
type Want struct {
	Freq  float64
	Width float64
	Value float64 // of being heard at all
	Voice bool    // several radios together hear it better
	Radio string  // only this one will do
	// Ears says how well single radios hear it, in dB above the average one.
	Ears map[string]float64
	New  bool // the radios have not been compared yet
}

// slot is a radio that may be moved, or that stays and only counts.
type slot struct {
	id     string
	center float64
	reach  float64 // to each side
	fixed  bool
	lo, hi float64 // what it can tune to
}

const (
	edge    = 60e3             // keep signals this far inside the window
	step    = 50e3             // centres are round numbers
	spur    = 40e3             // receivers have a false signal in the middle
	heard   = 30               // being heard at all counts so much more than being heard better
	loyalty = 3                // a radio moves only if it is worth it
	perDB   = 0.7              // what a decibel is worth; a voice is worth 10
	curious = 0.8              // for a chance to compare radios
	patient = 40               // seconds a move waits for a conversation to end
	calm    = 3                // seconds the wish for a move must last
	lull    = 10 * time.Second // between searches while nothing is missed
	dwell   = 10 * time.Minute // between moves that are only improvements
	airband = 118e6            // for people who have no channels yet
)

func worth(slots []slot, wants []Want) float64 {
	total := 0.0
	for i := range wants {
		w := &wants[i]
		n, power := 0, 0.0
		for _, s := range slots {
			d := math.Abs(w.Freq - s.center)
			if d+w.Width/2 > s.reach || w.Radio != "" && w.Radio != s.id {
				continue
			}
			if d < spur {
				total -= w.Value / 4
			}
			if n++; w.Voice || n == 1 {
				power += math.Pow(10, w.Ears[s.id]/10)
			}
		}
		if n == 0 {
			continue
		}
		total += heard * w.Value
		if w.Voice {
			total += perDB * 10 * math.Log10(power)
			if n > 1 && w.New {
				total += curious
			}
		}
	}
	return total
}

// arrange finds centres that make the most of all movable radios together. It
// tries every window that begins or ends at a wanted signal: a best one is
// always among them.
func arrange(slots []slot, wants []Want) []slot {
	slots = slices.Clone(slots)
	tries := make([][]float64, len(slots))
	free := 0
	for i, s := range slots {
		tries[i] = []float64{s.center}
		if s.fixed {
			continue
		}
		free++
		for _, w := range wants {
			r := s.reach - w.Width/2 - edge
			for _, c := range []float64{math.Ceil((w.Freq-r)/step) * step, math.Floor((w.Freq+r)/step) * step} {
				if c >= s.lo && c <= s.hi && !slices.Contains(tries[i], c) {
					tries[i] = append(tries[i], c)
				}
			}
		}
	}
	was := slices.Clone(slots)
	best, top := slices.Clone(slots), worth(slots, wants)+loyalty*float64(free)
	value := func() float64 {
		v := worth(slots, wants)
		for i := range slots {
			if slots[i].center == was[i].center && !slots[i].fixed {
				v += loyalty
			}
		}
		return v
	}
	note := func() {
		if v := value(); v > top+1e-6 {
			top = v
			copy(best, slots)
		}
	}
	// Pairs are tried in every combination, with the others at their best so far.
	for i := range slots {
		for k := i; k < len(slots); k++ {
			if slots[i].fixed && slots[k].fixed {
				continue
			}
			copy(slots, best)
			for _, a := range tries[i] {
				slots[i].center = a
				if k == i {
					note()
					continue
				}
				for _, b := range tries[k] {
					slots[k].center = b
					note()
				}
			}
		}
	}
	return best
}

// missed is a fingerprint of what no radio hears.
func missed(slots []slot, wants []Want) uint64 {
	h := uint64(14695981039346656037)
	for _, w := range wants {
		if !slices.ContainsFunc(slots, func(s slot) bool {
			return math.Abs(w.Freq-s.center)+w.Width/2 <= s.reach && (w.Radio == "" || w.Radio == s.id)
		}) {
			h = (h ^ uint64(w.Freq)) * 1099511628211
		}
	}
	return h
}

// situation is a fingerprint of all that decides where the radios belong.
func situation(slots []slot, wants []Want) uint64 {
	h := fnv.New64a()
	var b [8]byte
	add := func(v float64) {
		binary.LittleEndian.PutUint64(b[:], math.Float64bits(v))
		h.Write(b[:])
	}
	flag := func(v bool) {
		if v {
			add(1)
		} else {
			add(0)
		}
	}
	for _, s := range slots {
		h.Write([]byte(s.id))
		add(s.center)
		add(s.reach)
		flag(s.fixed)
	}
	for _, w := range wants {
		add(w.Freq)
		add(w.Width)
		add(w.Value)
		flag(w.Voice)
		flag(w.New)
		h.Write([]byte(w.Radio))
		for _, s := range slots {
			add(math.Round(w.Ears[s.id] * 10))
		}
	}
	return h.Sum64()
}

// arrange moves radios that are locked to the airband to where they are most
// useful. Unlocked ones stay where somebody put them, and count.
// It runs once a second.
func (m *Manager) arrange() {
	var wants []Want
	busy := map[string]bool{}
	for _, rx := range m.allReceivers() {
		s := rx.Status()
		w := Want{Freq: float64(s.Freq), Width: s.Mode.Span(s.Width), Value: 10, Radio: s.Radio, Voice: s.Mode == "am" && s.Radio == ""}
		if w.Voice {
			w.Ears, w.New = m.ears.at(s.Freq)
		}
		if s.Minor { // all of them together must not outweigh one important channel
			w.Value, w.Voice = 0.1, false
		}
		if s.Temp { // someone is listening to it right now
			if w.Freq < airband-1e6 || w.Freq > airband+20e6 {
				continue // for that a radio has to be unlocked
			}
			w.Value = 60
		}
		wants = append(wants, w)
		if s.Open {
			busy[s.Source] = true
			for _, a := range s.Antennas {
				if a.Share > .3 {
					busy[a.Radio] = true
				}
			}
		}
	}
	if m.Wants != nil {
		wants = append(wants, m.Wants()...)
	}
	if len(wants) == 0 {
		wants = []Want{{Freq: airband + 2e6, Width: 1e4, Value: 1}}
	}
	var slots []slot
	auto := map[string]*Radio{}
	for _, r := range m.allRadios() {
		s := r.Status()
		if s.Health.State != "running" {
			continue
		}
		// Quiet aircraft on 1090 MHz matter more than an occasional loud one,
		// and somebody who reserved a radio wants the gain that was set.
		r.tameGain(s.Reservation == nil && !r.Covers(1090e6, 2e6))
		if s.Reservation != nil && s.Auto {
			continue // its frequency is somebody else's business
		}
		slots = append(slots, slot{id: r.ID, center: float64(s.Freq), reach: float64(s.Rate) / 2 * s.Caps.Usable, fixed: !s.Auto, lo: float64(s.Caps.MinFreq), hi: float64(s.Caps.MaxFreq)})
		if s.Auto {
			auto[r.ID] = r
		}
	}
	if len(auto) == 0 {
		m.moveKey = ""
		return
	}
	team := ""
	for _, s := range slots {
		if !s.fixed {
			team += s.id + " "
		}
	}
	if team != m.team { // a radio came or went, so everything is open again
		m.team, m.movedAt, m.lookedAt = team, time.Time{}, time.Time{}
	}
	// Trying every window is a lot of work, and mostly nothing has changed.
	// Only something nobody hears is worth looking at once.
	now, unheard := situation(slots, wants), missed(slots, wants)
	if now == m.settled {
		m.moveKey = ""
		return
	}
	if m.moveKey == "" && unheard == m.unheard && time.Since(m.lookedAt) < lull {
		return
	}
	m.lookedAt, m.unheard = time.Now(), unheard
	next := arrange(slots, wants)
	moves := worth(next, wants) - worth(slots, wants)
	key := ""
	wait := false
	for i, s := range next {
		if s.center != slots[i].center {
			key += s.id + time.Duration(s.center).String()
			wait = wait || busy[s.id]
		}
	}
	if key == "" {
		m.moveKey, m.settled = "", now
		return
	}
	if key != m.moveKey {
		m.moveKey, m.moveAge = key, 0
	}
	m.moveAge++
	urgent := moves >= 9*heard // something wanted cannot be heard at all
	if !urgent && time.Since(m.movedAt) < dwell {
		m.moveKey = ""
		return
	}
	if (!urgent || m.moveAge < 2) && (m.moveAge < calm || wait && m.moveAge < patient) {
		return
	}
	m.moveKey, m.movedAt = "", time.Now()
	for i, s := range next {
		if s.center == slots[i].center {
			continue
		}
		r := auto[s.id]
		r.mu.Lock()
		if !r.hold.active() && r.cfg.Auto {
			c := r.cfg
			c.Freq = uint64(s.center)
			if err := r.adopt(c); err != nil {
				r.log.Error("autopilot", "error", err)
			}
		}
		r.mu.Unlock()
		r.log.Info("moved the radio within the airband", "from_mhz", slots[i].center/1e6, "to_mhz", s.center/1e6)
	}
	m.plan()
}

// tameGain turns a radio down while strong signals overload it, and up again
// when they are gone.
func (r *Radio) tameGain(wanted bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.dev == nil {
		r.cut, r.cutWait = 0, 0
		return
	}
	cut := r.cut
	switch h := r.health; {
	case !wanted:
		cut = 0
	case h.Clipping > .02:
		cut += 2
	case h.Clipping > .0005:
		cut++
	case h.Level < -14 && cut > 0:
		if r.quiet++; r.quiet > r.cutWait {
			cut--
		}
	default:
		r.quiet = 0
	}
	cut = min(cut, 9)
	if cut == r.cut {
		return
	}
	if cut > r.cut && r.quiet == 0 {
		r.cutWait = min(600, r.cutWait*2+10) // raising it did not work, so do not hurry
	}
	r.quiet, r.cut = 0, cut
	r.health.GainCut = cut * 10
	for _, g := range r.caps.Gains {
		if err := r.dev.SetGain(g.Name, r.trimmed(g.Name, r.cfg.Gains[g.Name])); err != nil {
			r.log.Error("gain", "error", err)
		}
	}
}

// trimmed is the gain to set while overload protection holds some back.
func (r *Radio) trimmed(name string, v int) int {
	for _, g := range r.caps.Gains {
		if g.Name == name && r.cut > 0 {
			s := max(1, g.Step)
			return max(g.Min, v*(10-r.cut)/10/s*s)
		}
	}
	return v
}

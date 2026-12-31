package comms

import (
	"math"
	"slices"
	"time"

	"github.com/yegors/co-atc/internal/history"
)

// Who spoke? Three things tell, none of them alone:
//
//   - the words, when somebody gives or is called by a callsign;
//   - the carrier: a controller's transmitter comes back within a fraction of a
//     hertz for hours, an aircraft's with its own error, shifted by its speed;
//   - the order: after a call to an aircraft, that aircraft answers.
//
// How each name was found is kept with it (history.Transmission.How), so that
// a conclusion is never shown as something that was heard.

// Speaker roles.
const (
	Controller = "atc"
	Aircraft   = "aircraft"
)

// Ways to know an aircraft.
const (
	Said    = "said"    // it was named in this transmission
	Number  = "number"  // its number was, without the airline
	Carrier = "carrier" // the same transmitter gave its name before
	Order   = "order"   // it was called just before, or answered just after
)

const (
	answer   = 6 * time.Second // that may pass before somebody answers
	trusted  = 10 * time.Minute
	forget   = time.Hour
	fixedHz  = 1.6 // a transmitter on the ground stays this close to its offset
	fixedDB  = 6.0
	warming  = 6.0 // hertz a minute that a radio may drift while it warms up
	recalled = 60  // turns of a channel that are looked at again
)

// Mention is an aircraft named in a transcript, in the order of the words.
type Mention struct {
	Hex, Callsign string
	First, Last   bool // the text begins or ends with it
	Number        bool // only its number was understood
}

func (m Mention) how() string {
	if m.Number {
		return Number
	}
	return Said
}

// Words is what a transcript says about the speaker.
type Words struct {
	Named []Mention
	Calls bool // it calls a station by its name, as crews do
	Order bool // it tells somebody to do something
	Other bool // it begins with a callsign, though none that is known
}

// transmitter is one carrier offset seen on a channel.
type transmitter struct {
	id         int
	hz, db     float64
	steady     int // transmissions in a row without a jump
	n          int
	first, at  time.Time
	source     string // the radio that measured it: each has its own error
	atc, crew  int    // what the words of its transmissions point to
	orders     int    // transmissions with an order in them
	called     []string
	hex, name  string // the aircraft it belongs to
	hexAt      time.Time
	shift      float64 // Doppler shift when hz was measured
	shiftKnown bool
	clock      float64 // of its radio, when hz was measured
}

// fixed reports whether it behaves like one on the ground.
func (x *transmitter) fixed() bool {
	return x.steady >= 3 && x.at.Sub(x.first) > time.Minute && (x.hex == "" && x.crew <= 1+x.orders/3 || x.controller())
}
func (x *transmitter) controller() bool {
	return x.atc >= 2 && x.atc > x.crew || x.steady >= 8 && x.orders >= 4 && x.orders > 2*x.crew
}

// controls reports whether a transmitter is the controller's: by its words, or,
// if they cannot be made out, because it never moves and speaks with everybody.
func (k *talk) controls(x *transmitter) bool {
	if x.controller() {
		return true
	}
	if !x.fixed() || x.n < 8 || x.crew > max(x.atc, x.orders/3) {
		return false
	}
	others := 0
	for _, o := range k.tx {
		if o == x || x.at.Sub(o.at) > trusted {
			continue
		}
		if 2*o.n > x.n && 2*o.orders >= x.orders || o.controller() {
			return false
		}
		others++
	}
	return others >= 3 || x.orders >= 3
}

// said is one transmission with what is needed to judge it again.
type said struct {
	t     history.Transmission
	words Words
	end   time.Time
	relay bool // a ground station repeating a crew from another channel
}

// talk is the conversation on one channel.
type talk struct {
	list []*said
	tx   []*transmitter
	last int // id
	// shift tells by how many hertz the motion of an aircraft moves its carrier now.
	shift func(hex string, freq uint64) (hz float64, ok bool)
	// clock is how far each radio's oscillator has moved, as a fraction. When all
	// ground stations on all channels seem to move, it was the radio.
	clock map[string]float64
}

// find returns the transmitter a carrier belongs to, or nil if it is new.
func (k *talk) find(hz, db float64, source string, freq uint64, at time.Time) *transmitter {
	// One on the ground is where it always is: that settles it, even if an
	// aircraft happens to be near.
	if x := k.nearest(true, hz, db, source, freq, at); x != nil {
		return x
	}
	return k.nearest(false, hz, db, source, freq, at)
}

func (k *talk) nearest(fixed bool, hz, db float64, source string, freq uint64, at time.Time) *transmitter {
	var best *transmitter
	near := 1.0
	for _, x := range k.tx {
		if x.fixed() != fixed {
			continue
		}
		age := at.Sub(x.at)
		if x.source != source || age > forget {
			continue
		}
		moved := (k.clock[source] - x.clock) * float64(freq)
		want, room := x.hz+moved, 0.0
		switch {
		case x.fixed():
			room = fixedHz + math.Min(6, age.Minutes()*2) // what is left of the drift of the clock
			if math.Abs(db-x.db) > fixedDB {
				continue
			}
		default:
			room = 5 + math.Min(18, age.Seconds()*.12)
			if x.hex != "" && x.shiftKnown && k.shift != nil {
				if s, ok := k.shift(x.hex, freq); ok {
					want, room = x.hz+moved+s-x.shift, 6+math.Min(6, age.Minutes())
				}
			}
			if math.Abs(db-x.db) > 10 {
				continue
			}
		}
		if d := math.Abs(hz-want) / room; d < near {
			near, best = d, x
		}
	}
	return best
}

// add takes a new transmission and returns those whose speaker became known,
// itself always included.
func (k *talk) add(t history.Transmission) []history.Transmission {
	if t.Offset != 0 {
		x := k.find(t.Offset, t.Signal, t.Radio, t.Freq, t.At)
		if x == nil {
			x = k.create(k.last+1, t)
		}
		k.note(x, t)
		t.TX = x.id
	}
	k.keep(t)
	out := k.judge()
	if i := k.index(t.ID); !has(out, t.ID) {
		out = append(out, k.list[i].t)
	}
	return out
}

func (k *talk) create(id int, t history.Transmission) *transmitter {
	k.last = max(k.last, id)
	x := &transmitter{id: id, hz: t.Offset, db: t.Signal, first: t.At, source: t.Radio}
	k.tx = slices.DeleteFunc(k.tx, func(x *transmitter) bool { return t.At.Sub(x.at) > forget })
	k.tx = append(k.tx, x)
	return x
}

func (k *talk) keep(t history.Transmission) *said {
	e := &said{t: t, end: t.At.Add(time.Duration(t.Seconds * float64(time.Second)))}
	k.list = append(k.list, e)
	if n := len(k.list) - recalled; n > 0 {
		k.list = append(k.list[:0], k.list[n:]...)
	}
	return e
}

// recall is add for a transmission from before a start.
func (k *talk) recall(t history.Transmission, w Words) {
	x := k.of(t.TX)
	if x == nil {
		x = k.create(t.TX, t)
	}
	k.note(x, t)
	// What was concluded then stands: the aircraft may be out of range by now.
	e := k.keep(t)
	e.relay = t.Same != 0 && t.Role == Aircraft && x.fixed()
	if e.relay {
		return
	}
	named := t.How == Said || t.How == Number
	if w.Order {
		x.orders++
	}
	w.Named = nil // whoever is in range now need not have been then
	switch t.Role {
	case Controller:
		x.atc++
		if named {
			w.Named = []Mention{{Hex: t.To, Callsign: t.ToName, First: true, Number: t.How == Number}}
		}
	case Aircraft:
		if named { // what followed from it follows again
			x.crew++
			x.hex, x.name, x.hexAt = t.From, t.FromName, t.At
			w.Named = []Mention{{Hex: t.From, Callsign: t.FromName, Last: true, Number: t.How == Number}}
		}
	}
	e.words = w
}

func has(list []history.Transmission, id int64) bool {
	return slices.ContainsFunc(list, func(t history.Transmission) bool { return t.ID == id })
}

func (k *talk) index(id int64) int {
	return slices.IndexFunc(k.list, func(e *said) bool { return e.t.ID == id })
}

// find1 returns the transmitter of a transmission.
func (k *talk) find1(id int64) *transmitter {
	if i := k.index(id); i >= 0 {
		return k.of(k.list[i].t.TX)
	}
	return nil
}

// same notes which transmission on another channel this one repeats.
func (k *talk) same(id, as int64, relay bool) []history.Transmission {
	i := k.index(id)
	if i < 0 {
		return nil
	}
	k.list[i].t.Same, k.list[i].relay = as, relay
	out := k.judge()
	if !has(out, id) {
		out = append(out, k.list[i].t)
	}
	return out
}

// copy gives e what is known of t, the same words on another channel.
func (k *talk) copy(t history.Transmission, e *said) []history.Transmission {
	n := e.t
	if n.Text == "" && t.Text != "" {
		n.Text, n.State = t.Text, t.State
	}
	if e.relay && n.Same == t.ID {
		n.Role, n.From, n.FromName, n.To, n.ToName, n.How = t.Role, t.From, t.FromName, t.To, t.ToName, t.How
	}
	if equal(n, e.t) && n.Text == e.t.Text && n.State == e.t.State {
		return nil
	}
	e.t = n
	out := k.judge()
	if !has(out, n.ID) {
		out = append(out, n)
	}
	return out
}

// note adds what was measured of a transmission to what is known of its
// transmitter.
func (k *talk) note(x *transmitter, t history.Transmission) {
	moved := (k.clock[x.source] - x.clock) * float64(t.Freq)
	if x.n > 0 {
		if math.Abs(t.Offset-x.hz-moved) < fixedHz/2+warming*min(1.5, t.At.Sub(x.at).Minutes()) && math.Abs(t.Signal-x.db) < fixedDB/2 {
			x.steady = min(12, x.steady+1)
		} else { // one odd measurement is forgiven after many good ones
			x.steady = max(0, x.steady-4)
		}
	}
	if x.fixed() { // follow the clock of the radio, not one odd measurement
		if k.clock != nil {
			k.clock[x.source] += (t.Offset - x.hz - moved) * .6 / float64(t.Freq)
			moved = (k.clock[x.source] - x.clock) * float64(t.Freq)
		}
		x.hz += moved
		x.hz += (t.Offset - x.hz) * .5
		x.db += (t.Signal - x.db) * .2
	} else {
		x.hz, x.db = t.Offset, t.Signal
		x.shiftKnown = false
		if x.hex != "" && k.shift != nil {
			x.shift, x.shiftKnown = k.shift(x.hex, t.Freq)
		}
	}
	x.n, x.at, x.clock = x.n+1, t.At, k.clock[x.source]
}

// heard adds the words of a transmission.
func (k *talk) heard(t history.Transmission, w Words) []history.Transmission {
	i := k.index(t.ID)
	if i < 0 {
		return []history.Transmission{t}
	}
	e := k.list[i]
	e.t.Text, e.t.State, e.words = t.Text, t.State, w
	if x := k.of(e.t.TX); x != nil && !e.relay {
		if w.Order {
			x.orders++
		}
		a, c := vote(w, x)
		x.atc, x.crew = x.atc+a, x.crew+c
	}
	out := k.judge()
	if !has(out, t.ID) {
		out = append(out, e.t)
	}
	return out
}

func (k *talk) of(id int) *transmitter {
	for _, x := range k.tx {
		if x.id == id && id != 0 {
			return x
		}
	}
	return nil
}

// vote tells whether words sound like a controller or like a crew.
func vote(w Words, x *transmitter) (atc, crew int) {
	if len(w.Named) == 0 {
		return 0, 0
	}
	first, last := w.Named[0], w.Named[len(w.Named)-1]
	switch {
	case w.Calls && !first.First:
		return 0, 2
	case first.First && w.Order:
		atc = 1
		// A crew speaks for one aircraft, a controller to many.
		if !slices.Contains(x.called, first.Hex) {
			x.called = append(x.called, first.Hex)
			if len(x.called) > 1 {
				atc = 2
			}
		}
	case last.Last && (!x.fixed() || x.n < 8): // one that is always there also ends with a callsign now and then
		crew = 1
	}
	return
}

// judge goes through the conversation and works out who spoke to whom. It
// returns what changed.
func (k *talk) judge() (changed []history.Transmission) {
	for i, e := range k.list {
		x := k.of(e.t.TX)
		n := e.t
		n.Role, n.From, n.FromName, n.To, n.ToName, n.How = "", "", "", "", "", ""
		n.Aircraft = nil
		for _, m := range e.words.Named {
			if !slices.Contains(n.Aircraft, m.Hex) {
				n.Aircraft = append(n.Aircraft, m.Hex)
			}
		}
		if e.relay { // see Log.mirror
			n.Role, n.From, n.FromName, n.To, n.ToName, n.How = e.t.Role, e.t.From, e.t.FromName, e.t.To, e.t.ToName, e.t.How
		} else if x != nil {
			switch {
			case k.controls(x):
				n.Role = Controller
				k.addressed(i, &n)
			case x.crew > x.atc || x.hex != "" || !x.fixed() && k.spokenTo(i):
				n.Role = Aircraft
				k.speaking(i, x, &n)
			}
		}
		if !equal(n, e.t) {
			e.t = n
			changed = append(changed, n)
		}
	}
	return
}

// spokenTo reports whether a controller spoke just before.
func (k *talk) spokenTo(i int) bool { return k.before(i) != nil }

// before returns the controller's call that number i may answer.
func (k *talk) before(i int) *said {
	if i == 0 {
		return nil
	}
	p, e := k.list[i-1], k.list[i]
	if p.t.Role != Controller || e.t.At.Sub(p.end) > answer {
		return nil
	}
	return p
}

// addressed finds out whom a controller speaks to.
func (k *talk) addressed(i int, n *history.Transmission) {
	e := k.list[i]
	if len(e.words.Named) > 0 {
		m := e.words.Named[0]
		n.To, n.ToName, n.How = m.Hex, m.Callsign, m.how()
		return
	}
	if i > 0 && !e.words.Other { // the crew that called, or that is being answered
		if p := k.list[i-1]; p.t.Role == Aircraft && p.t.From != "" && e.t.At.Sub(p.end) < answer {
			n.To, n.ToName, n.How = p.t.From, p.t.FromName, Order
		}
	}
}

// speaking finds out which aircraft a transmission came from.
func (k *talk) speaking(i int, x *transmitter, n *history.Transmission) {
	e := k.list[i]
	call := k.before(i)
	known := x.hex != "" && absolute(e.t.At.Sub(x.hexAt)) < trusted
	if w := e.words.Named; len(w) > 0 {
		m := w[len(w)-1]
		if len(w) > 1 { // crews also talk about others
			for _, o := range w {
				if known && o.Hex == x.hex || call != nil && o.Hex == call.t.To {
					m = o
				}
			}
		}
		// A number that was all that was understood does not outweigh the rest.
		if other := call != nil && call.t.To != "" && call.t.How == Said && call.t.To != m.Hex; !m.Number || !other && !(known && x.hex != m.Hex) {
			n.From, n.FromName, n.How = m.Hex, m.Callsign, m.how()
			if !e.t.At.Before(x.hexAt) || x.hex == "" {
				k.assign(x, m, e.t.At, e.t.Freq)
			}
			return
		}
	}
	// The one that was called answers. If the carrier says otherwise, it is
	// the carrier that knows, but only if they do not contradict each other.
	switch {
	case known:
		n.From, n.FromName, n.How = x.hex, x.name, Carrier
	case call != nil && call.t.To != "" && call.t.How != Order:
		n.From, n.FromName, n.How = call.t.To, call.t.ToName, Order
	}
}

func (k *talk) assign(x *transmitter, m Mention, at time.Time, freq uint64) {
	if x.hex != m.Hex {
		x.shiftKnown = false
	}
	x.hex, x.name, x.hexAt = m.Hex, m.Callsign, at
	if k.shift != nil && !x.shiftKnown {
		x.shift, x.shiftKnown = k.shift(m.Hex, freq)
	}
}

func absolute(d time.Duration) time.Duration { return max(d, -d) }

func equal(a, b history.Transmission) bool {
	return a.Role == b.Role && a.From == b.From && a.To == b.To && a.How == b.How && a.FromName == b.FromName && a.ToName == b.ToName && slices.Equal(a.Aircraft, b.Aircraft)
}

// Speaking is a transmission that is still going on.
type Speaking struct {
	Since time.Time `json:"since"`
	TX    int       `json:"tx,omitempty"`
	Role  string    `json:"role,omitempty"`
	From  string    `json:"from,omitempty"`
	Name  string    `json:"from_name,omitempty"`
	How   string    `json:"how,omitempty"`
	// Offset of the carrier, hertz.
	Offset float64 `json:"-"`
	freq   uint64
}

// now judges a transmission that has just begun by its carrier and by what
// was said before.
func (k *talk) now(hz, db float64, source string, freq uint64, since time.Time) Speaking {
	s := Speaking{Since: since}
	x := k.find(hz, db, source, freq, since)
	var last *said
	if n := len(k.list); n > 0 && since.Sub(k.list[n-1].end) < answer {
		last = k.list[n-1]
	}
	if x != nil {
		s.TX = x.id
		if k.controls(x) {
			s.Role = Controller
			return s
		}
		if x.hex != "" && since.Sub(x.hexAt) < trusted {
			s.Role, s.From, s.Name, s.How = Aircraft, x.hex, x.name, Carrier
			return s
		}
		if x.fixed() && x.crew <= x.atc {
			return s
		}
	}
	if last != nil && last.t.Role == Controller {
		s.Role = Aircraft
		if last.t.To != "" && last.t.How != Order {
			s.From, s.Name, s.How = last.t.To, last.t.ToName, Order
		}
	}
	return s
}

/* ---- the same words on two channels ---- */

// Controllers who look after two channels send on both, and what a crew says on
// one is repeated on the other by the ground station. Both are heard here, a
// fraction of a second apart.
const (
	stepMs = 20
	lagMax = 500 / stepMs
	alike  = .85 // measured: unrelated ones stay below .7, repeats are between .72 and .95

	alikeLinked = .72
)

// outline is the loudness of every 20 ms.
func outline(pcm []int16) []float64 {
	const n = stepMs * msLen
	out := make([]float64, 0, len(pcm)/n)
	for ; len(pcm) >= n; pcm = pcm[n:] {
		e := 0.0
		for _, v := range pcm[:n] {
			e += float64(v) * float64(v)
		}
		out = append(out, math.Sqrt(e/n))
	}
	return out
}

// likeness compares two outlines at the best shift: 1 is the same.
func likeness(a, b []float64) float64 {
	best := 0.0
	for lag := -lagMax; lag <= lagMax; lag++ {
		lo, hi := max(0, -lag), min(len(a), len(b)-lag)
		if hi-lo < 1000/stepMs || float64(hi-lo) < .8*float64(max(len(a), len(b))) {
			continue
		}
		var x, y, xx, yy, xy float64
		n := float64(hi - lo)
		for i := lo; i < hi; i++ {
			p, q := a[i], b[i+lag]
			x, y, xx, yy, xy = x+p, y+q, xx+p*p, yy+q*q, xy+p*q
		}
		if d := math.Sqrt((xx - x*x/n) * (yy - y*y/n)); d > 0 {
			best = math.Max(best, (xy-x*y/n)/d)
		}
	}
	return best
}

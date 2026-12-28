// Package traffic keeps the live picture of all aircraft in range.
//
// Every value carries the time it was received. A value that is too old is
// reported as unknown, never as its last state or as zero.
package traffic

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yegors/co-atc/internal/modes"
	"github.com/yegors/co-atc/internal/ref"
)

const (
	fresh     = 60 * time.Second // values older than this are unknown
	forget    = 5 * time.Minute  // aircraft not heard for this long are dropped
	pairLimit = 10 * time.Second // longest gap between an even and an odd position
	maxRange  = 300.0            // nm; nothing beyond is receivable
)

// reading is a value and when it was received.
type reading[T any] struct {
	v  T
	at time.Time
}

func (r *reading[T]) set(v *T, at time.Time) {
	if v != nil {
		r.v, r.at = *v, at
	}
}

func (r *reading[T]) get(now time.Time) *T {
	if r.at.IsZero() || now.Sub(r.at) > fresh {
		return nil
	}
	v := r.v
	return &v
}

// Point is one kept position of a track.
type Point struct {
	At    time.Time
	Lat   float64
	Lon   float64
	Alt   *int
	GS    *float64
	Track *float64
}

// Aircraft is a snapshot of one aircraft. Nil means unknown.
type Aircraft struct {
	Hex      string `json:"hex"`
	Callsign string `json:"callsign,omitempty"`
	ref.Airframe
	Airline   string    `json:"airline,omitempty"`
	Category  string    `json:"category,omitempty"`
	Squawk    string    `json:"squawk,omitempty"`
	Lat       *float64  `json:"lat,omitempty"`
	Lon       *float64  `json:"lon,omitempty"`
	PosAt     time.Time `json:"pos_at,omitzero"`
	Alt       *int      `json:"alt,omitempty"`
	GeomAlt   *int      `json:"geom_alt,omitempty"`
	OnGround  *bool     `json:"on_ground,omitempty"`
	GS        *float64  `json:"gs,omitempty"`
	Track     *float64  `json:"track,omitempty"`
	Heading   *float64  `json:"heading,omitempty"` // magnetic
	IAS       *float64  `json:"ias,omitempty"`
	TAS       *float64  `json:"tas,omitempty"`
	Mach      *float64  `json:"mach,omitempty"`
	VRate     *int      `json:"vrate,omitempty"`
	Roll      *float64  `json:"roll,omitempty"`
	SelAlt    *int      `json:"sel_alt,omitempty"`
	QNH       *float64  `json:"qnh,omitempty"`
	Emergency int       `json:"emergency,omitempty"`
	Distance  *float64  `json:"distance,omitempty"` // nm from the station
	Bearing   *float64  `json:"bearing,omitempty"`  // from the station
	Signal    float64   `json:"signal"`             // dBFS
	Messages  int       `json:"messages"`
	First     time.Time `json:"first"`
	Seen      time.Time `json:"seen"`
	Source    string    `json:"source"`
	// Link is how the position came: adsb; tisb or adsr, repeated by a ground
	// station; mode_s, radar replies without position; mlat; internet.
	Link    string `json:"link"`
	Version *int   `json:"version,omitempty"` // of the ADS-B standard on board
	NIC     *int   `json:"nic,omitempty"`     // position integrity, 0-11
	NACp    *int   `json:"nac_p,omitempty"`   // position accuracy, 0-11
	SIL     *int   `json:"sil,omitempty"`     // chance of exceeding the NIC radius, 0-3
	Wind    *Wind  `json:"wind,omitempty"`

	// Age is the seconds since each value was received, by its name here;
	// "position" is lat and lon. Only in answers to requests.
	Age map[string]float64 `json:"age,omitempty"`

	// Filled in by the ATC logic.
	Phase      string    `json:"phase"`
	PhaseSince time.Time `json:"phase_since,omitzero"`
	Runway     string    `json:"runway,omitempty"`
}

// PhaseChange is the start of a flight phase.
type PhaseChange struct {
	At     time.Time `json:"at"`
	Phase  string    `json:"phase"`
	Runway string    `json:"runway,omitempty"`
}

type cprAt struct {
	c  modes.CPR
	at time.Time
}

type target struct {
	addr        uint32
	frame       ref.Airframe
	airline     string
	callsign    reading[string]
	category    string
	squawk      reading[string]
	newSquawk   string // seen once; accepted when repeated
	alt, geom   reading[int]
	oddAlt      *int // an implausible altitude waiting for a second opinion
	ground      reading[bool]
	gs, track   reading[float64]
	heading     reading[float64]
	ias, tas    reading[float64]
	mach, roll  reading[float64]
	vrate       reading[int]
	selAlt      reading[int]
	qnh         reading[float64]
	emergency   reading[int]
	nic, nacp   reading[int]
	sil         reading[int]
	version     reading[int]
	nicA, nicC  reading[bool]
	link        reading[string]
	wind        reading[Wind]
	windKept    time.Time
	track1      reading[float64] // earlier tracks, at least 5 s apart
	track2      reading[float64]
	even, odd   cprAt
	lat, lon    float64
	posAt       time.Time
	candLat     float64 // a position waiting to be confirmed
	candLon     float64
	candAt      time.Time
	signal      float64
	messages    int
	first, seen time.Time
	points      []Point
	history     []PhaseChange
	phase       string
	phaseSince  time.Time
	runway      string
	source      string
	dirty       bool // something changed since it was last reported
	urgent      bool // report at once rather than within a second
	reported    time.Time
}

// Station is where the antenna is.
type Station struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

type Tracker struct {
	mu      sync.Mutex
	station Station
	targets map[uint32]*target
	gone    []string
	winds   []windSample // oldest first

	messages, positions, rejected uint64

	// OnPoint receives each kept track point. It must not block.
	OnPoint func(addr uint32, p Point)
}

func New(st Station) *Tracker {
	return &Tracker{station: st, targets: map[uint32]*target{}, OnPoint: func(uint32, Point) {}}
}

func (t *Tracker) SetStation(st Station) {
	t.mu.Lock()
	t.station = st
	t.mu.Unlock()
}

// Counts returns totals of messages, accepted and rejected positions.
func (t *Tracker) Counts() (messages, positions, rejected uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.messages, t.positions, t.rejected
}

// foreign marks addresses that are not ICAO aircraft addresses, such as those
// ground stations make up for radar targets. They are written with a "~".
const foreign = 1 << 24

func Hex(addr uint32) string {
	if addr&foreign != 0 {
		return fmt.Sprintf("~%06x", addr&^foreign)
	}
	return fmt.Sprintf("%06x", addr)
}

func ParseHex(s string) (addr uint32, ok bool) {
	s, other := strings.CutPrefix(s, "~")
	n, err := fmt.Sscanf(strings.ToLower(s), "%06x", &addr)
	if other {
		addr |= foreign
	}
	return addr, n == 1 && err == nil && len(s) == 6
}

// Handle adds one message to the picture.
func (t *Tracker) Handle(f modes.Frame, source string) {
	m := modes.Decode(f)
	if m.Addr == 0 || m.Relay != "" && m.TypeCode == 0 {
		return
	}
	if m.NonICAO {
		m.Addr |= foreign
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.messages++
	a := t.targets[m.Addr]
	if a == nil {
		a = &target{addr: m.Addr, first: f.Time, signal: f.Signal, phase: "new", phaseSince: f.Time}
		if !m.NonICAO {
			a.frame, _ = ref.Lookup(m.Addr)
		}
		t.targets[m.Addr] = a
	}
	at := f.Time
	es := m.DF == 17 || m.DF == 18
	if es {
		link := "adsb"
		if m.Relay != "" {
			link = m.Relay
		}
		if link != a.link.v {
			// What the aircraft says itself is better than what is repeated.
			if link != "adsb" && a.link.v == "adsb" && at.Sub(a.link.at) < 10*time.Second {
				return
			}
			a.even, a.odd = cprAt{}, cprAt{}
		}
		a.link.set(&link, at)
	}
	a.seen, a.source, a.dirty = at, source, true
	a.messages++
	a.signal += (f.Signal - a.signal) * .1

	if m.Callsign != "" && m.Callsign != a.callsign.v {
		a.airline = ""
		if l, ok := ref.AirlineOf(m.Callsign); ok {
			a.airline = l.Name
		}
	}
	if m.Callsign != "" {
		a.callsign.set(&m.Callsign, at)
	}
	if m.Category != "" {
		a.category = m.Category
	}
	if m.Squawk != "" {
		// Identity replies carry no parity of their own, so a new code must
		// be heard twice.
		if m.Squawk == a.squawk.v || m.Squawk == a.newSquawk {
			a.squawk.set(&m.Squawk, at)
		}
		a.newSquawk = m.Squawk
	}
	a.altitude(m.Altitude, at)
	a.geom.set(m.GeomAlt, at)
	if m.GeomAlt == nil && m.GeomDelta != nil && a.alt.get(at) != nil {
		a.geom = reading[int]{a.alt.v + *m.GeomDelta, at}
	}
	// "On the ground" from a squat switch beats the vaguer flight status bit,
	// which some aircraft leave at "airborne or on ground".
	if m.DF == 17 || m.DF == 18 || m.DF == 11 || m.DF == 4 || m.DF == 5 || m.DF == 20 || m.DF == 21 {
		a.ground.set(m.OnGround, at)
	}
	// Replies to radar are recognised by plausibility only, so they never
	// replace fresh values the aircraft broadcast itself.
	setF := func(r *reading[float64], v *float64, tolerance float64) {
		if v == nil || !es && !r.at.IsZero() && at.Sub(r.at) < 10*time.Second && math.Abs(*v-r.v) > tolerance {
			return
		}
		r.set(v, at)
	}
	setF(&a.gs, m.Speed, 30)
	if es || a.track.get(at) == nil {
		a.track.set(m.Track, at)
	}
	setF(&a.ias, m.IAS, 40)
	setF(&a.tas, m.TAS, 60)
	a.heading.set(m.Heading, at)
	a.mach.set(m.Mach, at)
	a.roll.set(m.Roll, at)
	if m.BaroRate != nil && (es || a.vrate.get(at) == nil) {
		a.vrate.set(m.BaroRate, at)
	} else if m.BaroRate == nil {
		a.vrate.set(m.GeomRate, at)
	}
	a.selAlt.set(m.SelAlt, at)
	a.qnh.set(m.QNH, at)
	a.emergency.set(m.Emergency, at)
	a.version.set(m.Version, at)
	a.nacp.set(m.NACp, at)
	a.sil.set(m.SIL, at)
	a.nicA.set(m.NICA, at)
	a.nicC.set(m.NICC, at)
	a.nic.set(modes.Integrity(m, a.version.v, a.nicA.v, a.nicC.v), at)
	if m.CPR != nil {
		t.position(a, *m.CPR, at)
	}
	a.followTrack(at)
	if m.Heading != nil || m.TAS != nil || m.Track != nil {
		t.measure(a, at)
	}
}

// Report is an aircraft as described by another tracker. Nil is unknown.
type Report struct {
	Addr                          uint32
	Callsign, Category, Squawk    string
	Lat, Lon, GS, Track, IAS, TAS *float64
	Mach, Heading, QNH            *float64
	Alt, VRate, SelAlt            *int
	Version, NIC, NACp, SIL       *int
	Link                          string // tisb, adsr or mlat, if known
	OnGround                      *bool
	Seen, PosAt                   time.Time
}

// Observe adds a report from the internet.
func (t *Tracker) Observe(r Report) {
	t.mu.Lock()
	defer t.mu.Unlock()
	a := t.targets[r.Addr]
	if a == nil {
		a = &target{addr: r.Addr, first: r.Seen, phase: "new", phaseSince: r.Seen, messages: 3}
		a.frame, _ = ref.Lookup(r.Addr)
		t.targets[r.Addr] = a
	}
	if r.Seen.Before(a.seen) {
		return
	}
	at := r.Seen
	a.seen, a.source, a.dirty = at, "internet", true
	a.messages++
	if r.Callsign != "" {
		a.callsign.set(&r.Callsign, at)
		l, _ := ref.AirlineOf(r.Callsign)
		a.airline = l.Name
	}
	if r.Category != "" {
		a.category = r.Category
	}
	if r.Squawk != "" {
		a.squawk.set(&r.Squawk, at)
	}
	a.alt.set(r.Alt, at)
	a.ground.set(r.OnGround, at)
	a.gs.set(r.GS, at)
	a.track.set(r.Track, at)
	a.ias.set(r.IAS, at)
	a.tas.set(r.TAS, at)
	a.mach.set(r.Mach, at)
	a.heading.set(r.Heading, at)
	a.qnh.set(r.QNH, at)
	a.vrate.set(r.VRate, at)
	a.selAlt.set(r.SelAlt, at)
	if r.Lat != nil && r.Lon != nil && r.PosAt.After(a.posAt) {
		t.accept(a, *r.Lat, *r.Lon, r.PosAt)
	}
	link := r.Link
	if link == "" {
		link = "internet"
	}
	a.link.set(&link, at)
	a.version.set(r.Version, at)
	a.nic.set(r.NIC, at)
	a.nacp.set(r.NACp, at)
	a.sil.set(r.SIL, at)
	a.followTrack(at)
	t.measure(a, at)
}

// Clear forgets all aircraft, when the source changes.
func (t *Tracker) Clear() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for addr := range t.targets {
		t.gone = append(t.gone, Hex(addr))
	}
	t.targets, t.winds = map[uint32]*target{}, nil
}

func (a *target) altitude(v *int, at time.Time) {
	if v == nil || *v < -1500 || *v > 60000 {
		return
	}
	if old := a.alt.get(at); old != nil {
		limit := 500 + at.Sub(a.alt.at).Seconds()*200 // 12,000 ft/min
		if math.Abs(float64(*v-*old)) > limit {
			if a.oddAlt == nil || math.Abs(float64(*v-*a.oddAlt)) > 500 {
				a.oddAlt = v
				return
			}
		}
	}
	a.oddAlt = nil
	a.alt.set(v, at)
}

// reachable reports whether an aircraft could have flown between two fixes.
func (a *target) reachable(lat1, lon1 float64, at1 time.Time, lat2, lon2 float64, at2 time.Time, ground bool) bool {
	kt := 700.0
	if gs := a.gs.get(at2); gs != nil {
		kt = *gs*1.3 + 60
	} else if ground {
		kt = 200
	}
	limit := .25 + kt*math.Abs(at2.Sub(at1).Hours())
	return ref.Distance(lat1, lon1, lat2, lon2) <= limit
}

func (t *Tracker) position(a *target, c modes.CPR, at time.Time) {
	slot := &a.even
	if c.Odd {
		slot = &a.odd
	}
	*slot = cprAt{c, at}

	lat, lon, ok := 0.0, 0.0, false
	known := !a.posAt.IsZero() && at.Sub(a.posAt) < fresh
	gap := a.even.at.Sub(a.odd.at).Abs()
	switch {
	case known:
		// Decoding against the last position also checks it: a wrong one
		// makes the next fixes unreachable.
		lat, lon = modes.Local(c, a.lat, a.lon)
		ok = true
	case !a.even.at.IsZero() && !a.odd.at.IsZero() && gap < pairLimit && a.even.c.Surface == a.odd.c.Surface:
		lat, lon, ok = modes.Global(a.even.c, a.odd.c, c.Odd, t.station.Lat, t.station.Lon)
	}
	if !ok {
		return
	}
	if ref.Distance(t.station.Lat, t.station.Lon, lat, lon) > maxRange {
		t.rejected++
		return
	}
	if known && a.reachable(a.lat, a.lon, a.posAt, lat, lon, at, c.Surface) {
		t.accept(a, lat, lon, at)
		return
	}
	if known {
		// Does not follow from the last position. Decode it on its own, so
		// that two such fixes in a row can overrule a wrong start.
		t.rejected++
		if gap >= pairLimit || a.even.c.Surface != a.odd.c.Surface {
			return
		}
		if lat, lon, ok = modes.Global(a.even.c, a.odd.c, c.Odd, t.station.Lat, t.station.Lon); !ok || ref.Distance(t.station.Lat, t.station.Lon, lat, lon) > maxRange {
			return
		}
	}
	// A first position counts only once a second one agrees with it.
	if !a.candAt.IsZero() && at.Sub(a.candAt) < 30*time.Second && a.reachable(a.candLat, a.candLon, a.candAt, lat, lon, at, c.Surface) {
		if !a.posAt.IsZero() && !known {
			a.even, a.odd = cprAt{}, cprAt{}
		}
		t.accept(a, lat, lon, at)
		return
	}
	a.candLat, a.candLon, a.candAt = lat, lon, at
}

func (t *Tracker) accept(a *target, lat, lon float64, at time.Time) {
	a.lat, a.lon, a.posAt, a.candAt = lat, lon, at, time.Time{}
	a.urgent = true
	t.positions++
	p := Point{At: at, Lat: lat, Lon: lon, Alt: a.alt.get(at), GS: a.gs.get(at), Track: a.track.get(at)}
	if n := len(a.points); n > 0 && !worthKeeping(a.points[n-1], p) {
		return
	}
	a.points = append(a.points, p)
	t.OnPoint(a.addr, p)
}

// worthKeeping reports whether p says something the last kept point does not
// already predict. Straight flight needs a point only every 30 seconds.
func worthKeeping(last, p Point) bool {
	dt := p.At.Sub(last.At)
	if dt < time.Second {
		return false
	}
	if dt >= 30*time.Second {
		return !(p.GS != nil && *p.GS < 1 && ref.Distance(last.Lat, last.Lon, p.Lat, p.Lon) < .01) || dt > 10*time.Minute
	}
	if (last.Alt == nil) != (p.Alt == nil) || last.Alt != nil && absInt(*last.Alt-*p.Alt) >= 100 {
		return true
	}
	lat, lon := last.Lat, last.Lon
	if last.GS != nil && last.Track != nil {
		lat, lon = ref.Project(lat, lon, *last.Track, *last.GS*dt.Hours())
	}
	return ref.Distance(lat, lon, p.Lat, p.Lon) > .027 // 50 m
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func (t *Tracker) snapshot(a *target, now time.Time) Aircraft {
	s := Aircraft{
		Hex: Hex(a.addr), Airframe: a.frame, Airline: a.airline, Category: a.category,
		Alt: a.alt.get(now), GeomAlt: a.geom.get(now), OnGround: a.ground.get(now), GS: a.gs.get(now), Track: a.track.get(now),
		Heading: a.heading.get(now), IAS: a.ias.get(now), TAS: a.tas.get(now), Mach: a.mach.get(now), VRate: a.vrate.get(now),
		Roll: a.roll.get(now), SelAlt: a.selAlt.get(now), QNH: a.qnh.get(now),
		Signal: math.Round(a.signal*10) / 10, Messages: a.messages, First: a.first, Seen: a.seen, Source: a.source,
		Phase: a.phase, PhaseSince: a.phaseSince, Runway: a.runway,
		NIC: a.nic.get(now), NACp: a.nacp.get(now), SIL: a.sil.get(now), Wind: a.wind.get(now), Link: "mode_s",
		Callsign: a.callsign.v, Squawk: a.squawk.v, // identity does not go stale while in view
	}
	if l := a.link.get(now); l != nil {
		s.Link = *l
	}
	if !a.version.at.IsZero() { // fixed equipment
		v := a.version.v
		s.Version = &v
	}
	if e := a.emergency.get(now); e != nil {
		s.Emergency = *e
	}
	for _, v := range []*float64{s.GS, s.Track, s.Heading, s.IAS, s.TAS, s.Roll} {
		if v != nil {
			*v = math.Round(*v*10) / 10
		}
	}
	if !a.posAt.IsZero() {
		lat, lon := math.Round(a.lat*1e5)/1e5, math.Round(a.lon*1e5)/1e5 // shown even when old, with its time
		d := math.Round(ref.Distance(t.station.Lat, t.station.Lon, lat, lon)*100) / 100
		b := math.Round(ref.Bearing(t.station.Lat, t.station.Lon, lat, lon))
		s.Lat, s.Lon, s.PosAt, s.Distance, s.Bearing = &lat, &lon, a.posAt, &d, &b
	}
	return s
}

// ages tells how old each value in a snapshot is.
func (a *target) ages(now time.Time) map[string]float64 {
	out := map[string]float64{}
	add := func(name string, at time.Time, always bool) {
		if d := now.Sub(at); !at.IsZero() && (always || d <= fresh) {
			out[name] = math.Round(10*math.Max(0, d.Seconds())) / 10
		}
	}
	add("position", a.posAt, true)
	add("callsign", a.callsign.at, true)
	add("squawk", a.squawk.at, true)
	add("version", a.version.at, true)
	for name, at := range map[string]time.Time{
		"alt": a.alt.at, "geom_alt": a.geom.at, "on_ground": a.ground.at, "gs": a.gs.at, "track": a.track.at, "heading": a.heading.at, "ias": a.ias.at,
		"tas": a.tas.at, "mach": a.mach.at, "vrate": a.vrate.at, "roll": a.roll.at, "sel_alt": a.selAlt.at, "qnh": a.qnh.at, "emergency": a.emergency.at,
		"nic": a.nic.at, "nac_p": a.nacp.at, "sil": a.sil.at, "wind": a.wind.at, "link": a.link.at,
	} {
		add(name, at, false)
	}
	return out
}

// visible hides addresses heard only once: they may be decoding accidents.
func (a *target) visible() bool { return a.messages > 2 }

// All returns every aircraft, ordered by address.
func (t *Tracker) All() []Aircraft { return t.all(false) }

// Aged is All with the age of every value.
func (t *Tracker) Aged() []Aircraft { return t.all(true) }

func (t *Tracker) all(aged bool) []Aircraft {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	out := make([]Aircraft, 0, len(t.targets))
	for _, a := range t.targets {
		if a.visible() {
			s := t.snapshot(a, now)
			if aged {
				s.Age = a.ages(now)
			}
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Hex < out[j].Hex })
	return out
}

// Look returns an aircraft without its path.
func (t *Tracker) Look(addr uint32) (Aircraft, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	a, ok := t.targets[addr]
	if !ok {
		return Aircraft{}, false
	}
	return t.snapshot(a, time.Now()), true
}

// Get returns one aircraft and its track.
func (t *Tracker) Get(addr uint32) (Aircraft, []Point, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	a := t.targets[addr]
	if a == nil {
		return Aircraft{}, nil, false
	}
	now := time.Now()
	s := t.snapshot(a, now)
	s.Age = a.ages(now)
	return s, append([]Point(nil), a.points...), true
}

// Phases returns the flight phases an aircraft went through, oldest first.
func (t *Tracker) Phases(addr uint32) []PhaseChange {
	t.mu.Lock()
	defer t.mu.Unlock()
	if a := t.targets[addr]; a != nil {
		return append([]PhaseChange{}, a.history...)
	}
	return []PhaseChange{}
}

// Changes returns aircraft with news since the last call, and those dropped.
// New positions and phases are reported at once, the rest once a second.
func (t *Tracker) Changes() (changed []Aircraft, gone []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	for _, a := range t.targets {
		if a.dirty && a.visible() && (a.urgent || now.Sub(a.reported) >= time.Second) {
			a.dirty, a.urgent, a.reported = false, false, now
			changed = append(changed, t.snapshot(a, now))
		}
	}
	gone, t.gone = t.gone, nil
	return
}

// SetPhase stores the result of the ATC logic.
func (t *Tracker) SetPhase(hex, phase, runway string, since time.Time) {
	addr, _ := ParseHex(hex)
	t.mu.Lock()
	defer t.mu.Unlock()
	if a := t.targets[addr]; a != nil && (a.phase != phase || a.runway != runway) {
		a.phase, a.runway, a.phaseSince, a.dirty, a.urgent = phase, runway, since, true, true
		if a.history = append(a.history, PhaseChange{since, phase, runway}); len(a.history) > 50 {
			a.history = a.history[1:]
		}
	}
}

// Expire drops aircraft that have not been heard for a while.
func (t *Tracker) Expire(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for addr, a := range t.targets {
		if now.Sub(a.seen) > forget {
			delete(t.targets, addr)
			if a.visible() {
				t.gone = append(t.gone, Hex(addr))
			}
		}
	}
}

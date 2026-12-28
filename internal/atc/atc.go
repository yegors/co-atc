// Package atc turns the live picture into what a controller would say about
// it: flight phases, runways in use, landings, take-offs and go-arounds.
package atc

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/yegors/co-atc/internal/history"
	"github.com/yegors/co-atc/internal/ref"
	"github.com/yegors/co-atc/internal/traffic"
)

// Flight phases, from the station's point of view.
const (
	New       = "new"
	Parked    = "parked"
	Taxi      = "taxi"
	Takeoff   = "takeoff"
	Climb     = "climb" // initial climb from the home airport
	Departure = "departure"
	Cruise    = "cruise"
	Arrival   = "arrival"
	Approach  = "approach" // lined up with a runway
	Landed    = "landed"
	Enroute   = "enroute"
)

const (
	cruiseFt    = 18000
	terminalNM  = 60.0 // arrivals and departures are judged within this range
	approachNM  = 12.0
	approachAGL = 5000.0
	settle      = 3 * time.Second // a new phase must hold this long
)

type sample struct {
	at        time.Time
	alt, dist float64
	hasAlt    bool
}

type flight struct {
	phase     string
	since     time.Time
	runway    string
	next      string // phase waiting to be confirmed
	nextSince time.Time
	samples   []sample
	airborne  bool // last known state
	grounded  bool
	tookOff   time.Time
	landed    time.Time
	lowest    float64 // lowest height during this approach
	ident     string  // last emergency reported
	lostDone  bool
	guessed   bool // the landing was concluded, not seen
	guessedAt time.Time
	still     time.Time // when it stopped moving
}

type use struct {
	runway, hex, kind string
	at                time.Time
}

// RunwayUse says how a runway end is being used.
type RunwayUse struct {
	Runway   string    `json:"runway"`
	Arrivals float64   `json:"arrivals"` // share of recent arrivals, 0..1
	Departs  float64   `json:"departures"`
	Last     time.Time `json:"last"`
}

// Logic holds the state of all flights. It is used from one goroutine.
type Logic struct {
	home    ref.Airport
	flights map[string]*flight
	uses    []use
	past    map[string]time.Time // take-offs before the last restart
	qnh     float64
}

func NewLogic(home ref.Airport) *Logic {
	return &Logic{home: home, flights: map[string]*flight{}, past: map[string]time.Time{}, qnh: 1013.25}
}

// SetQNH corrects heights for the local pressure in hPa.
func (l *Logic) SetQNH(v float64) {
	if v > 900 && v < 1100 {
		l.qnh = v
	}
}

// Result is the judgement for one aircraft.
type Result struct {
	Hex, Phase, Runway string
	Since              time.Time
}

// agl converts a pressure altitude to height above the airport.
func (l *Logic) agl(alt int) float64 {
	return float64(alt) + (l.qnh-1013.25)*27.3 - l.home.ElevationFt
}

// lineUp finds the runway an aircraft is flying along: towards its threshold
// if landing, or away from it if departing. off is the distance along the
// extended centreline from the threshold, positive before it.
func (l *Logic) lineUp(lat, lon, track float64, departing bool) (runway string, off float64) {
	best := .3 // nm from the centreline
	for _, r := range l.home.Runways {
		if math.Abs(ref.Turn(r.Course, track)) > 20 {
			continue
		}
		d, b := ref.Distance(r.Lat, r.Lon, lat, lon), ref.Bearing(r.Lat, r.Lon, lat, lon)
		angle := ref.Turn(ref.Wrap(r.Course+180), b) * math.Pi / 180
		along, across := d*math.Cos(angle), math.Abs(d*math.Sin(angle))
		if departing && (along > 0 || along < -8) || !departing && (along < -1.5 || along > approachNM) {
			continue
		}
		if across < best {
			best, runway, off = across, r.Name, along
		}
	}
	return
}

// Update judges all aircraft; call it about once a second.
func (l *Logic) Update(list []traffic.Aircraft, now time.Time) (results []Result, events []history.Event) {
	seen := make(map[string]bool, len(list))
	for i := range list {
		a := &list[i]
		seen[a.Hex] = true
		f := l.flights[a.Hex]
		if f == nil {
			f = &flight{phase: New, since: now}
			if at := l.past[a.Hex]; now.Sub(at) < 30*time.Minute {
				f.tookOff = at
			}
			l.flights[a.Hex] = f
		}
		say := func(kind, runway, text string, inferred bool) {
			events = append(events, history.Event{At: now, Kind: kind, Hex: a.Hex, Callsign: Label(*a), Runway: runway, Text: text, Inferred: inferred})
		}
		l.emergency(a, f, say)
		l.judge(a, f, now, say)
		results = append(results, Result{a.Hex, f.phase, f.runway, f.since})
	}
	for hex := range l.flights {
		if !seen[hex] {
			delete(l.flights, hex)
		}
	}
	return
}

// Label is the best available name of an aircraft.
func Label(a traffic.Aircraft) string {
	switch {
	case a.Callsign != "":
		return a.Callsign
	case a.Reg != "":
		return a.Reg
	}
	return strings.ToUpper(a.Hex)
}

func (l *Logic) emergency(a *traffic.Aircraft, f *flight, say func(string, string, string, bool)) {
	what := map[string]string{"7500": "unlawful interference (7500)", "7600": "radio failure (7600)", "7700": "emergency (7700)"}[a.Squawk]
	if what != f.ident && what != "" {
		say("emergency", "", Label(*a)+" is squawking "+what, false)
	}
	f.ident = what
}

func (l *Logic) set(f *flight, phase, runway string, now time.Time) {
	if f.phase != phase {
		f.phase, f.since = phase, now
	}
	f.runway, f.next = runway, ""
}

type trend struct {
	climb  float64 // ft/min
	close  float64 // kt towards the airport, negative if leaving
	known  bool
	closes bool // close is known
}

func (f *flight) trend(a *traffic.Aircraft) (t trend) {
	if a.VRate != nil {
		t.climb, t.known = float64(*a.VRate), true
	}
	if len(f.samples) < 2 {
		return
	}
	first, last := f.samples[0], f.samples[len(f.samples)-1]
	if dt := last.at.Sub(first.at); dt >= 8*time.Second {
		if !t.known && first.hasAlt && last.hasAlt {
			t.climb, t.known = (last.alt-first.alt)/dt.Minutes(), true
		}
		t.close, t.closes = (first.dist-last.dist)/dt.Hours(), true
	}
	return
}

func (l *Logic) judge(a *traffic.Aircraft, f *flight, now time.Time, say func(string, string, string, bool)) {
	quiet := now.Sub(a.Seen)
	if quiet > 25*time.Second {
		// Low aircraft drop out of sight behind buildings. One that was about
		// to land when it vanished has landed.
		if f.phase == Approach && !f.lostDone && f.lowest < 900 && now.Sub(f.landed) > 5*time.Minute {
			f.lostDone, f.landed, f.airborne, f.grounded = true, now, false, true
			f.guessed, f.guessedAt = true, now
			rwy := f.runway
			l.used(rwy, a.Hex, "landing", now)
			say("landing", rwy, fmt.Sprintf("%s landed on runway %s", Label(*a), rwy), true)
			l.set(f, Landed, rwy, now)
		}
		return
	}
	f.lostDone = false

	// Position and height, only if they are current.
	pos := a.Lat != nil && now.Sub(a.PosAt) < 20*time.Second
	// Miles from the airport. a.Distance counts from the antenna, which may be
	// somewhere else entirely.
	var dist, height float64
	if a.Lat != nil {
		dist = ref.Distance(l.home.Lat, l.home.Lon, *a.Lat, *a.Lon)
	}
	hasHeight := a.Alt != nil
	if hasHeight {
		height = l.agl(*a.Alt)
	}
	if pos && (len(f.samples) == 0 || a.PosAt.After(f.samples[len(f.samples)-1].at)) {
		s := sample{at: a.PosAt, dist: dist, hasAlt: hasHeight}
		if hasHeight {
			s.alt = float64(*a.Alt)
		}
		f.samples = append(f.samples, s)
		for len(f.samples) > 0 && a.PosAt.Sub(f.samples[0].at) > 30*time.Second {
			f.samples = f.samples[1:]
		}
	}
	near := pos && dist < 5
	t := f.trend(a)

	// Ground or air. Without a clear statement the previous state stands; a
	// missing altitude never means the ground.
	ground := f.grounded
	if a.OnGround != nil {
		ground = *a.OnGround
	}
	if hasHeight && height > 400 && near || a.GS != nil && *a.GS > 250 {
		ground = false
	}

	if ground {
		speed := -1.0
		if a.GS != nil {
			speed = *a.GS
		}
		if f.airborne {
			f.landed = now
			rwy := f.runway
			if a.Track != nil && pos {
				if r, _ := l.lineUp(*a.Lat, *a.Lon, *a.Track, false); r != "" {
					rwy = r
				}
			}
			// One that was already concluded is not told twice.
			if told := f.guessed && now.Sub(f.guessedAt) < 5*time.Minute; !told && (near || rwy != "") {
				l.used(rwy, a.Hex, "landing", now)
				text := Label(*a) + " landed"
				if rwy != "" {
					text += " on runway " + rwy
				}
				say("landing", rwy, text, false)
			}
			l.set(f, Landed, rwy, now)
		}
		f.airborne, f.grounded, f.guessed = false, true, false
		if speed >= 2 {
			f.still = time.Time{}
		} else if f.still.IsZero() {
			f.still = now
		}
		switch {
		case f.phase == Landed && (speed > 40 || now.Sub(f.since) < 15*time.Second):
		case speed > 60:
			rwy := ""
			if a.Track != nil && pos {
				rwy, _ = l.lineUp(*a.Lat, *a.Lon, *a.Track, true)
			}
			l.set(f, Takeoff, rwy, now)
		case speed >= 2:
			l.set(f, Taxi, "", now)
		case speed >= 0 && now.Sub(f.still) > 2*time.Minute || f.phase == New:
			l.set(f, Parked, "", now)
		}
		return
	}

	if a.OnGround == nil && !hasHeight {
		return // nothing to judge by
	}

	departedHere := func(rwy string, inferred bool) {
		f.tookOff = now
		l.used(rwy, a.Hex, "takeoff", now)
		text := Label(*a) + " took off"
		if rwy != "" {
			text += " from runway " + rwy
		}
		say("takeoff", rwy, text, inferred)
		l.set(f, Climb, rwy, now)
	}
	track := func() (float64, bool) {
		if a.Track == nil {
			return 0, false
		}
		return *a.Track, true
	}
	trk, hasTrack := track()
	if f.grounded {
		f.grounded, f.airborne = false, true
		if f.guessed && now.Sub(f.guessedAt) < 2*time.Minute { // still on final after all
			l.set(f, Approach, f.runway, now)
			return
		}
		if near {
			rwy := f.runway
			if hasTrack {
				if r, _ := l.lineUp(*a.Lat, *a.Lon, trk, true); r != "" {
					rwy = r
				}
			}
			departedHere(rwy, false)
			return
		}
	}
	f.airborne = true

	if hasHeight && pos && hasTrack {
		// First seen just after take-off: antennas often miss the ground part.
		// Altitude is often received before the first position, so the aircraft
		// may already count as en route.
		if (f.phase == New || f.phase == Enroute) && f.tookOff.IsZero() && height < 2500 && t.known && t.climb > 400 && dist < 6 {
			r, _ := l.lineUp(*a.Lat, *a.Lon, trk, true)
			if r != "" || dist < 4 && t.climb > 700 && t.closes && t.close < -60 { // or already turned
				departedHere(r, true)
				return
			}
		}
		if f.phase == Approach {
			f.lowest = math.Min(f.lowest, height)
			if t.known && t.climb > 500 && f.lowest < 1800 {
				if height > f.lowest+250 {
					say("go-around", f.runway, fmt.Sprintf("%s is going around from runway %s", Label(*a), f.runway), false)
					l.set(f, Climb, f.runway, now)
					f.tookOff = now
				}
				return // climbing, but not yet clearly
			}
		}
		if height < approachAGL && !(t.known && t.climb > 300) && now.Sub(f.tookOff) > 3*time.Minute {
			r, along := l.lineUp(*a.Lat, *a.Lon, trk, false)
			// A normal glide path is about 320 ft per mile. Much higher traffic
			// is only crossing.
			if r != "" && height < 1500+along*450 && f.confirm(Approach, now) {
				if f.phase != Approach {
					f.lowest = height
					l.used(r, a.Hex, "approach", now)
				}
				l.set(f, Approach, r, now)
				return
			}
			if r != "" {
				return // being confirmed
			}
		}
	}

	// A position that has just been lost says nothing new: aircraft on short
	// final would otherwise turn into passing traffic before they land.
	if !pos && len(f.samples) > 0 && now.Sub(f.samples[len(f.samples)-1].at) < time.Minute {
		return
	}

	phase, runway := Enroute, ""
	here := !f.tookOff.IsZero() && now.Sub(f.tookOff) < 30*time.Minute
	within := pos && dist < terminalNM
	switch {
	case hasHeight && *a.Alt >= cruiseFt:
		phase = Cruise
	case here && hasHeight && height < 3000 && now.Sub(f.tookOff) < 4*time.Minute:
		phase, runway = Climb, f.runway
	case here && t.known && t.climb > -300, within && t.known && t.climb > 300 && t.closes && t.close < -20:
		phase = Departure
	case within && t.closes && t.close > 20 && !(t.known && t.climb > 300):
		phase = Arrival
	case (f.phase == Arrival || f.phase == Approach || f.phase == Departure) && within && now.Sub(f.since) < 5*time.Minute:
		phase = f.phase // turning traffic is briefly neither closing nor leaving
		if phase == Approach {
			phase = Arrival
		}
	case !t.known && !t.closes:
		return
	}
	if phase == f.phase || f.confirm(phase, now) {
		l.set(f, phase, runway, now)
	}
}

// confirm reports whether a phase has been suggested for long enough.
func (f *flight) confirm(phase string, now time.Time) bool {
	if f.phase == phase {
		return true
	}
	if f.next != phase {
		f.next, f.nextSince = phase, now
	}
	return now.Sub(f.nextSince) >= settle
}

func (l *Logic) used(runway, hex, kind string, now time.Time) {
	if runway == "" {
		return
	}
	for _, u := range l.uses {
		if u.hex == hex && u.kind == kind && u.runway == runway && now.Sub(u.at) < 20*time.Minute {
			return
		}
	}
	l.uses = append(l.uses, use{runway, hex, kind, now})
}

// Recall restores runway use from stored events after a restart.
func (l *Logic) Recall(events []history.Event) {
	for _, e := range events {
		if e.Runway != "" && (e.Kind == "landing" || e.Kind == "takeoff") {
			l.uses = append(l.uses, use{e.Runway, e.Hex, e.Kind, e.At})
		}
		if e.Kind == "takeoff" && e.At.After(l.past[e.Hex]) {
			l.past[e.Hex] = e.At
		}
	}
}

// Runways returns the ends in use, busiest first. Older evidence counts less:
// half as much every 20 minutes.
func (l *Logic) Runways(now time.Time) []RunwayUse {
	type tally struct {
		arr, dep float64
		last     time.Time
	}
	sum, arr, dep := map[string]*tally{}, 0.0, 0.0
	kept := l.uses[:0]
	for _, u := range l.uses {
		age := now.Sub(u.at)
		if age > 90*time.Minute {
			continue
		}
		kept = append(kept, u)
		t := sum[u.runway]
		if t == nil {
			t = &tally{}
			sum[u.runway] = t
		}
		w := math.Exp2(-age.Minutes() / 20)
		if u.kind == "takeoff" {
			t.dep += w
			dep += w
		} else {
			t.arr += w
			arr += w
		}
		if u.at.After(t.last) {
			t.last = u.at
		}
	}
	l.uses = kept
	out := []RunwayUse{}
	for name, t := range sum {
		r := RunwayUse{Runway: name, Last: t.last}
		if arr > 0 {
			r.Arrivals = math.Round(100*t.arr/arr) / 100
		}
		if dep > 0 {
			r.Departs = math.Round(100*t.dep/dep) / 100
		}
		if r.Arrivals >= .15 || r.Departs >= .15 {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Arrivals+out[i].Departs, out[j].Arrivals+out[j].Departs
		return a > b || a == b && out[i].Runway < out[j].Runway
	})
	return out
}

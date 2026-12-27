package traffic

import (
	"math"
	"testing"
	"time"

	"github.com/yegors/co-atc/internal/ref"
)

// fly sends reports of an aircraft in a wind from 270 at 50 kt, in air of
// -30 degrees. turn is in degrees per second; late delays the airspeed.
func fly(t *Tracker, addr uint32, begin time.Time, seconds int, turn float64, late time.Duration) {
	lat, lon, alt, tas, course := 43.9, -79.2, 24000, 420.0, 40.0
	a := t.targets[addr]
	if a == nil {
		a = &target{addr: addr}
		t.targets[addr] = a
	}
	for i := range seconds {
		at := begin.Add(time.Duration(i) * time.Second)
		course += turn
		s, c := math.Sincos(course * math.Pi / 180)
		x, y := tas*s+50, tas*c
		gs, trk := math.Hypot(x, y), ref.Wrap(math.Atan2(x, y)*180/math.Pi)
		mag, mach := ref.Wrap(course-ref.Declination(lat, lon, float64(alt), at)), tas/(38.967854*math.Sqrt(243.15))
		a.lat, a.lon, a.posAt = lat, lon, at
		a.alt.set(&alt, at)
		a.gs.set(&gs, at)
		a.track.set(&trk, at)
		a.heading.set(&mag, at)
		a.tas.set(&tas, at.Add(-late))
		a.mach.set(&mach, at)
		a.followTrack(at)
		t.measure(a, at)
	}
}

func TestWind(t *testing.T) {
	now := time.Now()
	tr := New(station)
	fly(tr, 1, now.Add(-2*time.Minute), 120, 0, 0)
	w := tr.targets[1].wind.v
	if math.Abs(w.Dir-270) > 1 || math.Abs(w.Kt-50) > 1 || w.TempC == nil || math.Abs(*w.TempC+30) > .2 {
		t.Fatalf("%+v", w)
	}
	fly(tr, 2, now.Add(-time.Minute), 60, 1.5, 0)
	if !tr.targets[2].wind.at.IsZero() {
		t.Error("measured in a turn")
	}
	fly(tr, 3, now.Add(-time.Minute), 60, 0, 8*time.Second)
	if !tr.targets[3].wind.at.IsZero() {
		t.Error("measured from values far apart")
	}
	// One aircraft with a wrong heading must not bend the profile.
	bad := tr.winds[len(tr.winds)-1]
	bad.addr, bad.x = 9, bad.x-80
	tr.winds = append(tr.winds, bad)
	l := tr.Winds(10*time.Minute, 100)
	if len(l) != 1 || l[0].From != 24000 || l[0].To != 26000 || l[0].Dir != 270 || l[0].Kt != 50 || l[0].Dropped != 1 || l[0].Aircraft != 1 || l[0].Samples < 5 || l[0].Age > 30 {
		t.Errorf("%+v", l)
	}
}

func TestAges(t *testing.T) {
	now := time.Now()
	tr := New(station)
	alt, gs := 5000, 200.0
	a := &target{addr: 5, messages: 9, seen: now}
	a.alt.set(&alt, now.Add(-4*time.Second))
	a.gs.set(&gs, now.Add(-2*time.Minute))
	tr.targets[5] = a
	s := tr.Aged()[0]
	if s.GS != nil || math.Abs(s.Age["alt"]-4) > .2 || len(s.Age) != 1 || s.Link != "mode_s" {
		t.Errorf("%+v", s)
	}
	if tr.All()[0].Age != nil {
		t.Error("ages only on request")
	}
}

func TestForeignAddresses(t *testing.T) {
	if Hex(foreign|0xabc) != "~000abc" {
		t.Error(Hex(foreign | 0xabc))
	}
	if a, ok := ParseHex("~000abc"); !ok || a != foreign|0xabc {
		t.Error(a, ok)
	}
}

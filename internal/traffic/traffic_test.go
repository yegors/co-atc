package traffic

import (
	"math"
	"testing"
	"time"

	"github.com/yegors/co-atc/internal/modes"
	"github.com/yegors/co-atc/internal/ref"
)

var station = Station{43.6777, -79.6248}

func fix(lat, lon float64, odd bool) modes.CPR {
	n := 60.0
	if odd {
		n = 59
	}
	enc := func(v, size float64) uint32 {
		return uint32(math.Floor((v/size-math.Floor(v/size))*131072+.5)) & 131071
	}
	dlat := 360 / n
	rlat := dlat * (float64(enc(lat, dlat))/131072 + math.Floor(lat/dlat))
	nl := math.Floor(2 * math.Pi / math.Acos(1-(1-math.Cos(math.Pi/30))/math.Pow(math.Cos(rlat*math.Pi/180), 2)))
	if odd {
		nl--
	}
	return modes.CPR{Odd: odd, Lat: enc(lat, dlat), Lon: enc(lon, 360/nl)}
}

func TestPositionsAreConfirmed(t *testing.T) {
	tr := New(station)
	at := time.Now().Add(-40 * time.Second)
	a := &target{addr: 1}
	say := func(lat, lon float64, odd bool) {
		at = at.Add(500 * time.Millisecond)
		tr.position(a, fix(lat, lon, odd), at)
	}
	say(43.9, -79.2, false)
	say(43.9, -79.2, true)
	if !a.posAt.IsZero() {
		t.Fatal("one fix must not be enough")
	}
	say(43.901, -79.2, false)
	if a.posAt.IsZero() || ref.Distance(a.lat, a.lon, 43.901, -79.2) > .01 {
		t.Fatalf("no position after confirmation: %v %v", a.lat, a.lon)
	}
	// A single wild position is ignored.
	say(44.9, -79.2, true)
	if ref.Distance(a.lat, a.lon, 43.901, -79.2) > .01 {
		t.Fatal("jumped to an impossible position")
	}
	for i := 0; i < 20; i++ {
		say(43.902+float64(i)*.0005, -79.2, i%2 == 0)
	}
	if ref.Distance(a.lat, a.lon, 43.9115, -79.2) > .02 {
		t.Fatalf("lost the aircraft: %v %v", a.lat, a.lon)
	}
	// If the known position was the wrong one, a consistent series wins.
	for i := 0; i < 20; i++ {
		say(44.9, -79.2, i%2 == 0)
	}
	if ref.Distance(a.lat, a.lon, 44.9, -79.2) > .02 {
		t.Fatalf("never recovered: %v %v", a.lat, a.lon)
	}
}

func TestStaleValuesAreUnknown(t *testing.T) {
	var r reading[int]
	now := time.Now()
	if r.get(now) != nil {
		t.Error("never received")
	}
	v := 0
	r.set(&v, now.Add(-time.Second))
	if g := r.get(now); g == nil || *g != 0 {
		t.Error("zero is a value")
	}
	r.set(&v, now.Add(-2*time.Minute))
	if r.get(now) != nil {
		t.Error("too old")
	}
}

func TestAltitudeSpikes(t *testing.T) {
	a, now := &target{}, time.Now()
	set := func(v int) { now = now.Add(time.Second); a.altitude(&v, now) }
	set(10000)
	set(35000)
	if a.alt.v != 10000 {
		t.Error("accepted a spike")
	}
	set(35025)
	if a.alt.v != 35025 {
		t.Error("two agreeing readings must win")
	}
}

func TestTrackThinning(t *testing.T) {
	gs, course, alt := 300.0, 90.0, 10000
	at := time.Now()
	p := Point{At: at, Lat: 43, Lon: -79, Alt: &alt, GS: &gs, Track: &course}
	move := func(sec, nm float64) Point {
		q := p
		q.At = at.Add(time.Duration(sec * float64(time.Second)))
		q.Lat, q.Lon = ref.Project(43, -79, 90, nm)
		return q
	}
	if worthKeeping(p, move(12, 1)) {
		t.Error("exactly as predicted")
	}
	if !worthKeeping(p, move(12, .9)) {
		t.Error("off the prediction")
	}
	if !worthKeeping(p, move(31, 2.6)) {
		t.Error("due after 30 seconds")
	}
}

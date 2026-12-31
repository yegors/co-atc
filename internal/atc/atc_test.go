package atc

import (
	"slices"
	"testing"
	"time"

	"github.com/yegors/co-atc/internal/history"
	"github.com/yegors/co-atc/internal/ref"
	"github.com/yegors/co-atc/internal/traffic"
)

func p[T any](v T) *T { return &v }

type sim struct {
	t      *testing.T
	l      *Logic
	home   ref.Airport
	now    time.Time
	events []history.Event
	res    Result
}

func newSim(t *testing.T) *sim {
	area, err := ref.Around("CYYZ", 5)
	if err != nil {
		t.Fatal(err)
	}
	return &sim{t: t, l: NewLogic(area.Home), home: area.Home, now: time.Unix(1.8e9, 0)}
}

// fromAntenna is what the tracker reports. The antenna need not stand at the
// airport, so nothing here may take it for the distance to the airport.
func (s *sim) fromAntenna(lat, lon float64) float64 {
	return ref.Distance(s.home.Lat+.15, s.home.Lon, lat, lon)
}

func (s *sim) runway(name string) ref.Runway {
	for _, r := range s.home.Runways {
		if r.Name == name {
			return r
		}
	}
	s.t.Fatal("no runway ", name)
	return ref.Runway{}
}

// step places the aircraft at a distance before the threshold of a runway.
func (s *sim) step(rwy string, before, alt, gs float64, vrate int, ground *bool, noAlt bool) {
	r := s.runway(rwy)
	lat, lon := ref.Project(r.Lat, r.Lon, r.Course+180, before)
	s.now = s.now.Add(time.Second)
	a := traffic.Aircraft{Hex: "c01234", Callsign: "ACA123", Lat: &lat, Lon: &lon, PosAt: s.now, Seen: s.now, GS: &gs, Track: p(r.Course), OnGround: ground,
		Distance: p(s.fromAntenna(lat, lon)), VRate: &vrate}
	if !noAlt {
		a.Alt = p(int(alt))
	}
	s.update(a)
}

func (s *sim) update(a traffic.Aircraft) {
	r, e := s.l.Update([]traffic.Aircraft{a}, s.now)
	s.res, s.events = r[0], append(s.events, e...)
}

func (s *sim) kinds() (k []string) {
	for _, e := range s.events {
		k = append(k, e.Kind+" "+e.Runway)
	}
	return
}

func (s *sim) want(phase, runway string) {
	s.t.Helper()
	if s.res.Phase != phase || s.res.Runway != runway {
		s.t.Errorf("phase %s runway %q, want %s %q", s.res.Phase, s.res.Runway, phase, runway)
	}
}

func TestLanding(t *testing.T) {
	s := newSim(t)
	for d := 9.0; d > 0; d -= .04 {
		s.step("24R", d, 569+d*320, 145, -750, p(false), false)
	}
	s.want(Approach, "24R") // not its parallel neighbour
	for d := 0.0; d > -1; d -= .03 {
		s.step("24R", d, 569, 90, 0, p(true), true)
	}
	s.want(Landed, "24R")
	for i := 0; i < 20; i++ {
		s.step("24R", -1, 0, 15, 0, p(true), true)
	}
	s.want(Taxi, "")
	if k := s.kinds(); !slices.Equal(k, []string{"landing 24R"}) {
		t.Error(k)
	}
	if u := s.l.Runways(s.now); len(u) != 1 || u[0].Runway != "24R" || u[0].Arrivals != 1 {
		t.Errorf("%+v", u)
	}
}

func TestLandingOutOfSight(t *testing.T) {
	s := newSim(t)
	var last traffic.Aircraft
	for d := 6.0; d > 1; d -= .04 {
		s.step("05", d, 569+d*320, 145, -750, p(false), false)
		last = traffic.Aircraft{Hex: "c01234", Seen: s.now}
	}
	for i := 0; i < 40; i++ {
		s.now = s.now.Add(time.Second)
		s.update(last)
	}
	s.want(Landed, "05")
	if k := s.kinds(); !slices.Equal(k, []string{"landing 05"}) || !s.events[0].Inferred {
		t.Error(k)
	}
}

// An aircraft that vanishes on short final and returns has landed once, and
// certainly not taken off.
func TestLandingGuessedThenSeen(t *testing.T) {
	s := newSim(t)
	d := 8.0
	for ; d > 2.2; d -= .04 {
		s.step("23", d, 569+d*320, 140, -750, p(false), false)
	}
	s.want(Approach, "23")
	last := s.now
	for i := 0; i < 30; i++ { // out of sight
		s.now = s.now.Add(time.Second)
		s.update(traffic.Aircraft{Hex: "c01234", Callsign: "ACA123", Seen: last})
	}
	s.want(Landed, "23")
	for d = 1.6; d > 0; d -= .04 {
		s.step("23", d, 569+d*320, 140, -750, p(false), false)
	}
	for ; d > -.8; d -= .03 {
		s.step("23", d, 0, 90, 0, p(true), true)
	}
	s.want(Landed, "23")
	if k := s.kinds(); !slices.Equal(k, []string{"approach 23", "landing 23"}) && !slices.Equal(k, []string{"landing 23"}) {
		t.Error(k)
	}
}

func TestTakeoffAndDeparture(t *testing.T) {
	s := newSim(t)
	for i := 0; i < 20; i++ {
		s.step("33R", 0, 0, 12, 0, p(true), true)
	}
	s.want(Taxi, "")
	d, h := 0.0, 0.0
	for ; d > -1; d -= .03 {
		s.step("33R", d, 0, 120, 0, p(true), true)
	}
	s.want(Takeoff, "33R")
	for ; d > -6; d, h = d-.05, h+40 {
		s.step("33R", d, 569+h, 180, 2400, p(false), false)
	}
	for ; d > -25; d, h = d-.08, h+40 {
		s.step("33R", d, 569+h, 280, 2400, p(false), false)
	}
	s.want(Departure, "")
	if k := s.kinds(); !slices.Equal(k, []string{"takeoff 33R"}) {
		t.Error(k)
	}
}

// The altitude of a departing aircraft is often known before its position.
func TestTakeoffPositionLate(t *testing.T) {
	s := newSim(t)
	h := 300.0
	for i := 0; i < 15; i, h = i+1, h+35 {
		s.now = s.now.Add(time.Second)
		s.update(traffic.Aircraft{Hex: "c01234", Seen: s.now, Alt: p(int(569 + h)), VRate: p(2100)})
	}
	for d := -1.6; d > -4; d, h = d-.05, h+35 {
		s.step("23", d, 569+h, 170, 2100, p(false), false)
	}
	if k := s.kinds(); !slices.Equal(k, []string{"takeoff 23"}) {
		t.Error(k)
	}
	s.want(Climb, "23")
	for d := -4.0; d > -20; d, h = d-.07, h+35 {
		s.step("23", d, 569+h, 260, 2100, p(false), false)
	}
	s.want(Departure, "")
}

func TestGoAround(t *testing.T) {
	s := newSim(t)
	d := 7.0
	for ; d > .8; d -= .04 {
		s.step("06L", d, 569+d*320, 145, -750, p(false), false)
	}
	h := d * 320
	for ; d > -3; d, h = d-.04, h+30 {
		s.step("06L", d, 569+h, 150, 1800, p(false), false)
	}
	if k := s.kinds(); !slices.Equal(k, []string{"go-around 06L"}) {
		t.Error(k)
	}
}

// An aircraft that stops reporting its altitude is not on the ground.
func TestMissingAltitude(t *testing.T) {
	s := newSim(t)
	for d := 40.0; d > 36; d -= .1 {
		s.step("05", d, 9000, 300, -1000, nil, false)
	}
	s.want(Arrival, "")
	for d := 36.0; d > 30; d -= .1 {
		s.step("05", d, 0, 300, -1000, nil, true)
	}
	s.want(Arrival, "")
	if len(s.events) != 0 {
		t.Error(s.kinds())
	}
}

func TestNamed(t *testing.T) {
	list := []traffic.Aircraft{{Hex: "1", Callsign: "ACA1174", Airline: "Air Canada"}, {Hex: "3", Callsign: "CGABC", Airframe: ref.Airframe{Reg: "C-GABC"}}, {Hex: "5", Callsign: "POE664", Airline: "Porter Airlines"}}
	for text, want := range map[string]Name{
		"Air Canada 1174 heavy, turn left heading 240":      {Hex: "1", First: true},
		"Left 240, Air Canada 1174 heavy, good evening":     {Hex: "1", Last: true},
		"Toronto Tower, Porter six six four with you":       {Hex: "5"},
		"Golf Alpha Bravo Charlie, cleared to land":         {Hex: "3", First: true},
		"Cleared to land, Charlie Golf Alpha Bravo Charlie": {Hex: "3", Last: true},
	} {
		got := Named(text, list)
		if len(got) != 1 || got[0].Hex != want.Hex || got[0].First != want.First || got[0].Last != want.Last {
			t.Errorf("%q: %+v, want %+v", text, got, want)
		}
	}
	if n := Named("Air Canada 1174, traffic is Porter 664", list); len(n) != 2 || n[0].Hex != "1" {
		t.Errorf("order: %+v", n)
	}
	for text, want := range map[string]bool{"Toronto Tower, Porter 664 on final": true, "Tower Porter 664": true, "Porter 664 contact tower": false, "Contact tower 118.7": false, "Good evening": false} {
		if CallsStation(text) != want {
			t.Errorf("%q calls a station: want %v", text, want)
		}
	}
}

func TestCallsSomebody(t *testing.T) {
	for text, want := range map[string]bool{"Canada 258, across Kilo, wind 320 at 4": true, "Speedbird five twenty cleared for takeoff": true, "Turn left heading 240": false, "Stand by": false, "Runway 23, cleared to land": false, "Roger": false} {
		if CallsSomebody(text) != want {
			t.Errorf("%q: want %v", text, want)
		}
	}
}

func TestMentioned(t *testing.T) {
	list := []traffic.Aircraft{
		{Hex: "1", Callsign: "ACA1174", Airline: "Air Canada"},
		{Hex: "2", Callsign: "JZA435", Airline: "Jazz"},
		{Hex: "3", Callsign: "CGABC", Airframe: ref.Airframe{Reg: "C-GABC"}},
		{Hex: "5", Callsign: "POE664", Airline: "Porter Airlines"},
		{Hex: "4", Callsign: "ACA117", Airline: "Air Canada"},
	}
	for text, want := range map[string][]string{
		"Air Canada eleven seventy-four, turn left heading two four zero.":  {"1"},
		"Air Canada 1174 heavy, contact tower one one eight decimal seven.": {"1"},
		"Jazz four thirty five cleared to land two four right":              {"2"},
		"Golf Alpha Bravo Charlie, squawk one two zero zero":                {"3"},
		"Charlie Golf Alpha Bravo Charlie report downwind":                  {"3"},
		"Air Canada one one seven, good evening":                            {"4"},
		"Porter six sixty-four, descend five thousand":                      {"5"},
		"Taxi via Alpha, Bravo, Charlie, hold short":                        nil,
		// Not all was understood, but only one aircraft fits.
		"1174, descend 3000":                         {"1"},
		"Envoy 1174, turn left heading 270":          {"1"},
		"Left 240, Envoy 435":                        {"2"},
		"Left three three zero, one one seven four.": {"1"},
		"Air Canada 1184, descend 3000":              {"1"},
		"Envoy 1184, descend 3000":                   nil,
		"Reduce speed 435":                           nil,
		"Turn left heading 117":                      nil,
		"117 and Porter 664":                         {"5"},
		"":                                           nil,
	} {
		if got := Mentioned(text, list); !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
}

// After a restart a departing aircraft must not take off a second time.
func TestRestartDuringDeparture(t *testing.T) {
	s := newSim(t)
	s.l.Recall([]history.Event{{Kind: "takeoff", Runway: "23", Hex: "c01234", At: s.now.Add(-20 * time.Second)}})
	for d, h := -1.5, 900.0; d > -5; d, h = d-.05, h+40 {
		s.step("23", d, 569+h, 180, 2400, p(false), false)
	}
	if len(s.events) != 0 {
		t.Error(s.kinds())
	}
	if u := s.l.Runways(s.now); len(u) != 1 || u[0].Departs != 1 {
		t.Errorf("%+v", u)
	}
}

// Position lost on short final: still an approach, then a landing.
func TestPositionLostOnFinal(t *testing.T) {
	s := newSim(t)
	d, h := 8.0, 2600.0
	for ; h > 350; d, h = d-.035, h-11 {
		s.step("24L", d, 569+h, 125, -660, p(false), false)
	}
	s.want(Approach, "24L")
	r := s.runway("24L")
	lat, lon := ref.Project(r.Lat, r.Lon, r.Course+180, d)
	last := s.now
	for i := 0; i < 40; i++ {
		s.now = s.now.Add(time.Second)
		seen := s.now
		if i > 15 {
			seen = last.Add(16 * time.Second) // then silence
		}
		s.update(traffic.Aircraft{Hex: "c01234", Callsign: "ACA123", Lat: &lat, Lon: &lon, PosAt: last, Seen: seen, GS: p(125.), Track: p(r.Course), OnGround: p(false),
			Distance: p(s.fromAntenna(lat, lon)), VRate: p(-660), Alt: p(int(569 + h))})
		if i < 30 {
			s.want(Approach, "24L")
		}
	}
	for i := 0; i < 10; i++ {
		s.now = s.now.Add(time.Second)
		s.update(traffic.Aircraft{Hex: "c01234", PosAt: last, Seen: last.Add(16 * time.Second)})
	}
	s.want(Landed, "24L")
	if k := s.kinds(); len(k) != 1 || k[0] != "landing 24L" {
		t.Error(k)
	}
}

package ref

import (
	"math"
	"testing"
)

func TestLookup(t *testing.T) {
	// The first, a middle, a missing and the last kind of record.
	for addr, reg := range map[uint32]string{0x004002: "Z-WPA", 0xC00004: "C-FAAD", 0xC00005: "C-FAAE"} {
		if a, ok := Lookup(addr); !ok || a.Reg != reg {
			t.Errorf("%06X = %+v, want %s", addr, a, reg)
		}
	}
	for _, addr := range []uint32{0, 0xFFFFFF, 0x000123} {
		if a, ok := Lookup(addr); ok {
			t.Errorf("%06X should be unknown, got %+v", addr, a)
		}
	}
	if a, ok := AirlineOf("ACA123"); !ok || a.Radio != "AIR CANADA" {
		t.Errorf("airline %+v", a)
	}
	if _, ok := AirlineOf("CGABC"); ok {
		t.Error("a registration is not a flight number")
	}
}

func TestAround(t *testing.T) {
	a, err := Around("cyyz", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Home.Runways) != 10 || len(a.Nearby) < 20 || len(a.Navaids) < 5 || len(a.Home.Frequencies) < 10 {
		t.Fatalf("%d runways, %d airports, %d navaids", len(a.Home.Runways), len(a.Nearby), len(a.Navaids))
	}
	for _, r := range a.Home.Runways {
		if r.Name == "05" && math.Abs(Turn(r.Course, 47)) > 1.5 {
			t.Errorf("runway 05 course %v", r.Course)
		}
	}
	if _, err := Around("NOPE", 10); err == nil {
		t.Error("unknown airport accepted")
	}
}

func TestGeo(t *testing.T) {
	lat, lon := Project(43.6777, -79.6248, 359, 20) // through north
	if d := Distance(43.6777, -79.6248, lat, lon); math.Abs(d-20) > 1e-6 {
		t.Error(d)
	}
	if b := Bearing(43.6777, -79.6248, lat, lon); math.Abs(b-359) > 1e-6 {
		t.Error(b)
	}
	if Turn(350, 10) != 20 || Turn(10, 350) != -20 {
		t.Error("turn through north")
	}
}

func BenchmarkLookup(b *testing.B) {
	for i := 0; i < b.N; i++ {
		Lookup(uint32(i*7919) & 0xffffff)
	}
}

func TestCorrectedAirline(t *testing.T) {
	if a, ok := AirlineOf("ROU1833"); !ok || a.Name != "Air Canada Rouge" || a.Radio != "ROUGE" {
		t.Errorf("%+v", a)
	}
}

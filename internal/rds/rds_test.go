package rds

import (
	"math"
	"math/rand"
	"testing"
)

// broadcast makes a station that sends the given groups over and over.
func broadcast(groups [][4]uint16, sec int, noise float64) []complex64 {
	var bits []byte
	last := byte(0)
	for _, g := range groups {
		for i, w := range g {
			o := offsets[i]
			v := uint32(w)<<10 | check(uint32(w)) ^ o
			for k := 25; k >= 0; k-- {
				last ^= byte(v >> k & 1)
				bits = append(bits, last)
			}
		}
	}
	r := rand.New(rand.NewSource(2))
	z := make([]complex64, sec*Rate)
	phase := 0.0
	for i := range z {
		t := float64(i) / Rate
		b := t * baud
		s := math.Sin(2 * math.Pi * b)
		if bits[int(b)%len(bits)] == 0 {
			s = -s
		}
		pilot := 2*math.Pi*19000.3*t + .7
		f := 20000*math.Sin(2*math.Pi*440*t) + 6750*math.Cos(pilot) + 2500*s*math.Cos(3*pilot)
		phase += 2 * math.Pi * (f + 900) / Rate
		sn, c := math.Sincos(phase)
		z[i] = complex(float32(c+noise*r.NormFloat64()), float32(sn+noise*r.NormFloat64()))
	}
	return z
}

func TestStation(t *testing.T) {
	const pi = 0x54a8 + 676*2 + 26*1 + 3 // WCBD
	var g [][4]uint16
	two := func(s string, i int) uint16 { return uint16(s[i])<<8 | uint16(s[i+1]) }
	name, text := "TESTING ", "Song of the day\r"
	for i := 0; i < 4; i++ {
		g = append(g, [4]uint16{pi, 5<<5 | uint16(i), 0xe0e0, two(name, 2*i)})
		g = append(g, [4]uint16{pi, 2<<12 | 5<<5 | uint16(i), two(text, 4*i), two(text, 4*i+2)})
	}
	var s Station
	New().Process(broadcast(g, 4, .06), func(x Station) { s = x })
	if s.Call != "WCBD" || s.Name != "TESTING" || s.Text != "Song of the day" || s.Genre != "Rock" || !s.Stereo {
		t.Errorf("got %+v", s)
	}
	if math.Abs(s.Pilot-6.75) > .5 {
		t.Errorf("pilot %.2f kHz, want 6.75", s.Pilot)
	}
}

// A song must not stay when the station is gone.
func TestStationGone(t *testing.T) {
	const pi = 0x54a8 + 676*2 + 26*1 + 3
	var g [][4]uint16
	text := "Song of the day\r"
	for i := 0; i < 4; i++ {
		g = append(g, [4]uint16{pi, 2<<12 | 5<<5 | uint16(i), uint16(text[4*i])<<8 | uint16(text[4*i+1]), uint16(text[4*i+2])<<8 | uint16(text[4*i+3])})
	}
	var s Station
	r := New()
	r.Process(broadcast(g, 4, .06), func(x Station) { s = x })
	if s.Text == "" || s.Good < .5 {
		t.Fatalf("before: %+v", s)
	}
	r.Process(broadcast(make([][4]uint16, 1), 6, 9), func(x Station) { s = x })
	if s.Text != "" || s.Call != "" || s.Good > .2 {
		t.Errorf("got %+v", s)
	}
}

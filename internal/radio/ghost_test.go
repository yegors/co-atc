package radio

import (
	"math"
	"math/rand"
	"testing"

	"github.com/yegors/co-atc/internal/dsp"
)

// judged runs carriers {hertz, dB over noise in one bin} through a window of
// 4 MHz and says which places hold copies.
func judged(t *testing.T, lines [][2]float64, places ...float64) []float64 {
	t.Helper()
	const rate = 4000000
	r := rand.New(rand.NewSource(1))
	b, err := dsp.NewBank(rate)
	if err != nil {
		t.Fatal(err)
	}
	var g ghosts
	done := false
	x := make([]complex64, rate/1000)
	for ms := 0; ms < 200 && !done; ms++ {
		for i := range x {
			at := float64(ms*len(x)+i) / rate
			v := complex(r.NormFloat64(), r.NormFloat64()) * complex(math.Sqrt(.5), 0)
			for k, l := range lines {
				a := math.Sqrt(db2p(l[1]) / 8000)
				sn, c := math.Sincos(2*math.Pi*l[0]*at + float64(k))
				v += complex(a*c, a*sn) * complex(1+.4*math.Sin(2*math.Pi*700*at), 0)
			}
			x[i] = complex64(v)
		}
		b.Process(x, func(x []complex64, seq int) {
			if seq&3 == 0 && !done {
				done = g.add(x)
			}
		})
	}
	g.find()
	var out []float64
	for _, p := range places {
		out = append(out, g.source(p).of)
	}
	return out
}

func TestCopiesOfAStrongSignal(t *testing.T) {
	// A strong one with two pairs of copies, and real ones: with a mirror place
	// that is empty, that is much stronger, and as strong as the strong one.
	got := judged(t, [][2]float64{{200060, 50}, {200060 + 1050000, 22}, {200060 - 1050000, 23}, {200060 - 300000, 30}, {200060 + 300000, 29},
		{-1500040, 24}, {900000, 20}, {200060 - (900000 - 200060), 36}, {-600050, 47}},
		1250000, -850000, -100000, 500000, -1500000, 900000, -600000, 200000, 1700000)
	for i, copied := range []bool{true, true, true, true, false, false, false, false, false} {
		if (got[i] != 0) != copied || copied && math.Abs(got[i]-200060) > 60 {
			t.Errorf("place %d: copy of %.0f, want a copy: %v", i, got[i], copied)
		}
	}
}

func TestClockErrorSpreadsTheWindow(t *testing.T) {
	// 24 ppm at 9 MHz from the centre are 216 Hz.
	if s := (Config{PPM: 24}).skew(); math.Abs(9e6*s-9e6-216) > .01 {
		t.Errorf("skew %v", s)
	}
}

func TestSuspect(t *testing.T) {
	var s suspect
	run := func(n int, v verdict) (last float64) {
		for range n {
			last = s.hear(v)
		}
		return
	}
	cp, own, none := verdict{true, 5e6, 1}, verdict{carrier: true, power: 1}, verdict{}
	if run(1, cp) == 0 {
		t.Error("a copy must be known at once, before the squelch opens")
	}
	if run(2, own) == 0 || run(8, none) != 0 {
		t.Error("it should last a moment and then end")
	}
	run(30, own)
	if run(25, cp) != 0 {
		t.Error("a station that was there before must survive a chance match")
	}
	if run(30, cp) == 0 {
		t.Error("but not for ever")
	}
	run(12, none)
	run(30, verdict{carrier: true, power: 100})
	if run(1, cp) == 0 {
		t.Error("a copy that follows a strong station is not that station")
	}
}

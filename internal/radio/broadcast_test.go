package radio

import (
	"log/slog"
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/yegors/co-atc/internal/dsp"
	"github.com/yegors/co-atc/internal/sdr"
)

// An amplifier is overloaded by a broadcast station: it copies every carrier
// and presses its programme (here a tone of 1100 Hz) on all of them. The
// aircraft says 700 Hz, and that must stay.
func TestBroadcastIsRemoved(t *testing.T) {
	const rate, station = 4000000, 1000000
	r := newRadio(sdr.Info{ID: "x"}, Config{}, slog.Default())
	r.center, r.rate, r.skew, r.leak = 125000000, rate, 1, newBroadcasts()
	b, err := dsp.NewBank(rate)
	if err != nil {
		t.Fatal(err)
	}
	var out [2][]complex64
	for i := range out {
		r.bands[&bandTap{freq: 125.1e6, rate: leakRate, pass: 10000, speech: i == 1, copy: func(verdict) {}, fn: func(z []complex64, _ time.Time) { out[i] = append(out[i], z...) }}] = struct{}{}
	}
	rnd := rand.New(rand.NewSource(1))
	noise := make([]complex64, 1<<16)
	for i := range noise {
		noise[i] = complex(float32(rnd.NormFloat64()), float32(rnd.NormFloat64())) * 3e-4
	}
	// One second repeats, as all frequencies are whole.
	one := make([]complex64, rate)
	for i := range one {
		at := float64(i) / rate
		osc := func(hz float64) complex128 {
			s, c := math.Sincos(2 * math.Pi * hz * at)
			return complex(c, s)
		}
		voice := 1 + .3*math.Cos(2*math.Pi*700*at)
		z := complex(.03*voice, 0)*osc(100000) + .02*osc(-300000)
		m := 1 + .7*math.Cos(2*math.Pi*1100*at)
		v := m * math.Cos(2*math.Pi*station*at)
		z *= complex(1+.36*v-.12*v*v, 0)
		one[i] = complex64(z + .02*osc(500000)) // one of the radio's own
	}
	x := make([]complex64, rate/1000)
	for ms := range 11000 {
		n := ms % 1000 * len(x)
		k := rnd.Intn(len(noise) - len(x))
		for i := range x {
			x[i] = one[n+i] + noise[k+i]
		}
		r.block(b, x, 0, time.Unix(0, 0).Add(time.Duration(ms)*time.Millisecond))
	}
	tone := func(z []complex64, hz float64) float64 {
		z = z[len(z)-leakRate:]
		var sum complex128
		mean := 0.0
		for i, v := range z {
			a := math.Hypot(float64(real(v)), float64(imag(v)))
			s, c := math.Sincos(2 * math.Pi * hz * float64(i) / leakRate)
			sum += complex(a*c, a*s)
			mean += a
		}
		return 2 * math.Hypot(real(sum), imag(sum)) / mean
	}
	before, after := tone(out[0], 1100), tone(out[1], 1100)
	if before < .04 || after > before/6 {
		t.Errorf("programme %.4f, then %.4f; stations %+v", before, after, r.leak.list(1))
	}
	if v := tone(out[1], 700); math.Abs(v-.3) > .015 {
		t.Errorf("the aircraft's own voice is %.3f, want .3", v)
	}
	if l := r.leak.list(1); len(l) != 1 || math.Abs(l[0].KHz-1000) > .2 || !l[0].Removed {
		t.Errorf("stations %+v", l)
	}
}

// Without a station nothing is found and nothing is touched.
func TestNoBroadcast(t *testing.T) {
	g := ghosts{acc: make([]float32, 8000)}
	rnd := rand.New(rand.NewSource(2))
	b := newBroadcasts()
	for range 300 {
		for i := range g.acc {
			g.acc[i] = 1 + rnd.Float32()
		}
		for _, k := range []int{200, 900, 7000, 5000} {
			g.acc[k] = 1e5
		}
		g.find()
		b.look(&g, 4000000)
	}
	b.process(make([]complex64, 8000), 0)
	if len(b.on) != 0 || b.active {
		t.Errorf("found %+v", b.list(1))
	}
}

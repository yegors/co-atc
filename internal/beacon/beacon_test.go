package beacon

import (
	"fmt"
	"math"
	"math/cmplx"
	"math/rand"
	"testing"
)

// vor makes a VOR signal as heard on a radial, cn0 dB-Hz strong.
func vor(sec int, radial, cn0 float64, ident string) []complex64 {
	r := rand.New(rand.NewSource(5))
	z := make([]complex64, sec*Rate)
	sigma := math.Sqrt(math.Pow(10, -cn0/10) * Rate / 2)
	for i := range z {
		t := float64(i) / Rate
		w := 2 * math.Pi * 30 * t
		a := 1 + .3*math.Cos(w-radial*math.Pi/180) + .3*math.Cos(2*math.Pi*9960*t+16*math.Sin(w))
		if u := int(t/.1) % 70; u < len(ident) && ident[u] == '=' {
			a += .1 * math.Sin(2*math.Pi*1020*t)
		}
		sn, c := math.Sincos(2*math.Pi*123*t + 1)
		z[i] = complex(float32(a*c+sigma*r.NormFloat64()), float32(a*sn+sigma*r.NormFloat64()))
	}
	return z
}

func TestVOR(t *testing.T) {
	const yyz = "===.=.===.===...===.=.===.===...===.===.=.=" // -.-- -.-- --..
	for _, c := range []struct {
		radial, cn0 float64
		ident       string
	}{{37, 70, yyz}, {271.4, 63, yyz}, {184, 40, ""}} {
		var last Reading
		New().Process(vor(25, c.radial, c.cn0, c.ident), func(r Reading) { last = r })
		if last.Radial == nil {
			t.Errorf("%.0f dB-Hz: no bearing", c.cn0)
			continue
		}
		t.Logf("%.0f dB-Hz: radial %.1f, want %.1f, quality %.2f, ident %q %s", c.cn0, *last.Radial, c.radial, last.Quality, last.Ident, last.Morse)
		if math.Abs(*last.Radial-c.radial) > 1.5 {
			t.Error("wrong bearing")
		}
		if c.ident != "" && last.Ident != "YYZ" {
			t.Errorf("ident %q", last.Ident)
		}
	}
	// Without the reference there must be no bearing, however strong the rest.
	z := vor(20, 100, 60, "")
	for i := range z {
		tm := float64(i) / Rate
		w := 2 * math.Pi * 30 * tm
		sn, cs := math.Sincos(2*math.Pi*123*tm + 1)
		z[i] -= complex(float32(.3*math.Cos(2*math.Pi*9960*tm+16*math.Sin(w))*cs), float32(.3*math.Cos(2*math.Pi*9960*tm+16*math.Sin(w))*sn))
	}
	New().Process(z, func(r Reading) {
		if r.Radial != nil {
			t.Fatalf("invented a bearing of %.0f", *r.Radial)
		}
	})
}

func TestILS(t *testing.T) {
	z := make([]complex64, 5*Rate)
	for i := range z {
		tm := float64(i) / Rate
		z[i] = complex(float32(1+.25*math.Sin(2*math.Pi*90*tm)+.15*math.Sin(2*math.Pi*150*tm)), 0)
	}
	var last Reading
	New().Process(z, func(r Reading) { last = r })
	if last.Kind != "ils" || last.DDM == nil || math.Abs(*last.DDM-.1) > .005 {
		t.Errorf("got %+v", last)
	}
}

// A beacon as heard on the air: the two sides of the reference lean apart, and
// a reflection may bring a second bearing.
func TestVORSidesAndReflection(t *testing.T) {
	const lean, noise = 6.0, 1.1 // noise for 40 dB of carrier in 1 Hz
	rng := rand.New(rand.NewSource(3))
	for _, ghost := range []float64{0, .15} {
		z := make([]complex64, 12*Rate)
		for i := range z {
			tm := float64(i) / Rate
			turn := 2 * math.Pi * 30 * tm
			ref := func(deg float64) float64 {
				return 2*math.Pi*9960*tm + 16*math.Sin(turn+deg*math.Pi/180)
			}
			v := complex(1+.3*math.Cos(turn), 0)
			for _, p := range [][2]float64{{240, .15}, {157, ghost}} {
				v += cmplx.Rect(p[1], ref(p[0]+lean)) + cmplx.Rect(p[1], -ref(p[0]-lean))
			}
			z[i] = complex64(v + complex(rng.NormFloat64()*noise, rng.NormFloat64()*noise))
		}
		var last Reading
		given := 0
		r := New()
		r.Process(z, func(x Reading) {
			last = x
			if x.Radial != nil {
				given++
			}
		})
		if ghost > 0 {
			if given > 2 {
				t.Errorf("two equal bearings, but one was given %d times", given)
			}
			continue
		}
		if last.Radial == nil || math.Abs(*last.Radial-240) > 2.5 {
			t.Errorf("radial %v, want 240 (%+v)", last.Radial, last)
		}
	}
}

// Bearings next to north lean across the ends of the table.
func TestBearingAcrossNorth(t *testing.T) {
	for want := 0; want < 120; want++ {
		for lag := -3; lag <= 3; lag++ {
			var fit [2][120]float64
			fit[0][(want+lag+120)%120] = 10
			fit[1][(want-lag+120)%120] = 10
			deg, _, _, _ := bearing(&fit)
			if d := math.Abs(math.Remainder(deg-float64(3*want), 360)); d > 3 {
				t.Errorf("bearing %d with lag %d: got %.1f", 3*want, lag, deg)
			}
		}
	}
}

// What is no longer on the air must not be shown, and noise has no name.
func TestNothingIsInvented(t *testing.T) {
	const yyz = "===.=.===.===...===.=.===.===...===.===.=.="
	r, last := New(), Reading{}
	r.Process(vor(25, 90, 66, yyz), func(x Reading) { last = x })
	if last.Ident != "YYZ" || last.Morse != "-.-- -.-- --.." || last.Age > 10 {
		t.Fatalf("before: %+v", last)
	}
	r.Process(vor(95, 90, 66, ""), func(x Reading) { last = x })
	if last.Ident != "" || last.Morse != "" || last.Radial == nil {
		t.Errorf("the ident stopped long ago: %+v", last)
	}
	r = New()
	r.Process(vor(25, 90, 66, yyz), func(Reading) {})
	r.Process(vor(3, 90, -20, ""), func(x Reading) { last = x })
	if last.Ident != "" || last.Radial != nil || last.Kind != "" {
		t.Errorf("the beacon is gone: %+v", last)
	}
	for _, cn0 := range []float64{-20, 30, 34, 36, 38, 40, 45, 50, 55, 60} {
		t.Run(fmt.Sprint(cn0), func(t *testing.T) {
			t.Parallel()
			New().Process(vor(60, 90, cn0, ""), func(x Reading) {
				if x.Ident != "" || cn0 < 20 && x.Radial != nil {
					t.Errorf("invented %q %v", x.Ident, x.Radial)
				}
			})
		})
	}
}

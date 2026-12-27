package dsp

import (
	"math"
	"testing"
)

// tone runs a carrier at an offset through a voice and returns the strength
// of the loudest audio frequency and that frequency.
func tone(mode Mode, offset float64) (level, hz float64) {
	v := NewVoice(mode, 0, 0)
	var out []float32
	z := make([]complex64, 16)
	n := 0
	for ms := 0; ms < 1500; ms++ {
		for i := range z {
			sn, c := math.Sincos(2 * math.Pi * offset * float64(n) / AudioRate)
			z[i] = complex(float32(c*.1), float32(sn*.1))
			n++
		}
		v.SetNoise(1e-9)
		out, _ = v.Process(z, out)
	}
	out = out[len(out)-8000:]
	for f := 100.0; f < 5000; f += 20 {
		var re, im float64
		for i, s := range out {
			sn, c := math.Sincos(2 * math.Pi * f * float64(i) / AudioRate)
			re, im = re+float64(s)*c, im+float64(s)*sn
		}
		if a := 2 * math.Hypot(re, im) / float64(len(out)); a > level {
			level, hz = a, f
		}
	}
	return
}

func TestSidebands(t *testing.T) {
	for _, c := range []struct {
		mode       Mode
		offset, hz float64
	}{{USB, 1000, 1000}, {LSB, -1000, 1000}, {USB, 2400, 2400}, {CW, 0, 700}, {CW, 100, 800}} {
		if l, f := tone(c.mode, c.offset); l < .2 || f != c.hz {
			t.Errorf("%s at %+.0f Hz: level %.3f at %.0f Hz, want %.0f", c.mode, c.offset, l, f, c.hz)
		}
	}
	// The wrong side must be silent: compare what passes the filter.
	for _, c := range []struct {
		mode   Mode
		offset float64
	}{{USB, -1000}, {LSB, 1000}, {CW, 1200}} {
		v := NewVoice(c.mode, 0, 0)
		z := make([]complex64, 16)
		for ms, n := 0, 0; ms < 300; ms++ {
			for i := range z {
				sn, k := math.Sincos(2 * math.Pi * c.offset * float64(n) / AudioRate)
				z[i] = complex(float32(k), float32(sn))
				n++
			}
			v.Process(z, nil)
		}
		if p, _, _ := v.Levels(); p > -50 {
			t.Errorf("%s lets %+.0f Hz through at %.0f dB", c.mode, c.offset, p)
		}
	}
}

func TestBroadcastRate(t *testing.T) {
	v := NewVoice(WFM, 0, 0)
	var out []float32
	n, ph := 0, 0.0
	z := make([]complex64, 240)
	for ms := 0; ms < 400; ms++ {
		for i := range z {
			ph += 2 * math.Pi * 50000 / 240000 * math.Sin(2*math.Pi*1000*float64(n)/240000)
			sn, c := math.Sincos(ph)
			z[i] = complex(float32(c), float32(sn))
			n++
		}
		out, _ = v.Process(z, out)
	}
	if len(out) != 400*48 {
		t.Fatal(len(out))
	}
	cross := 0
	tail := out[len(out)-4800:]
	for i := 1; i < len(tail); i++ {
		if tail[i-1] < 0 && tail[i] >= 0 {
			cross++
		}
	}
	if cross < 98 || cross > 102 {
		t.Errorf("%d cycles in 100 ms, want 100", cross)
	}
}

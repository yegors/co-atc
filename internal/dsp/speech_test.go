package dsp

import (
	"math"
	"math/rand"
	"testing"
)

// A carrier without speech falls silent, but not for good, and never on a
// broadcast that does not pause.
func TestSilentCarrier(t *testing.T) {
	const quiet, end = 16000, 19000 // ms
	run := func(steady bool) (muted, spoke bool, loud float64) {
		v := NewAMVoice(0, Auto)
		v.Steady = steady
		const cn0 = 50.0
		sigma := math.Sqrt(math.Pow(10, -cn0/10) * AudioRate / 2)
		v.SetNoise(math.Pow(10, -cn0/10))
		r := rand.New(rand.NewSource(3))
		z := make([]complex64, msLen)
		for ms := range end {
			for i := range z {
				s := float64(ms*msLen+i) / AudioRate
				a := 1.0
				if ms >= quiet && ms/150%2 == 0 { // syllables
					for h := 1.0; h < 15; h++ {
						a += .09 * math.Sin(2*math.Pi*140*h*s+h*h)
					}
				}
				z[i] = complex(float32(a+sigma*r.NormFloat64()), float32(sigma*r.NormFloat64()))
			}
			out, _ := v.Process(z, float64(ms)/1000, nil)
			_, _, open := v.Levels()
			switch {
			case ms == quiet-100:
				muted = !open
			case ms > quiet-1000 && ms < quiet-100 && !steady:
				for _, x := range out {
					loud = math.Max(loud, math.Abs(float64(x)))
				}
			case ms > quiet+500:
				spoke = spoke || open
			}
		}
		return
	}
	if muted, spoke, loud := run(false); !muted || !spoke || loud > 1e-3 {
		t.Errorf("empty carrier: muted %v, back with speech %v, loudest while muted %.4f", muted, spoke, loud)
	}
	if muted, _, _ := run(true); muted {
		t.Error("a steady broadcast was muted")
	}
}

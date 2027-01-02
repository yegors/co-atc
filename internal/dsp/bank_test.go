package dsp

import (
	"math"
	"math/rand"
	"slices"
	"testing"
)

func run(t *testing.T, rate, out int, offset, pass float64, ms int, sig func(i int) complex128) []complex64 {
	t.Helper()
	b, err := NewBank(rate)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSlice(rate, out, pass)
	if err != nil {
		t.Fatal(err)
	}
	s.SetOffset(offset)
	x := make([]complex64, rate/1000*ms)
	for i := range x {
		x[i] = complex64(sig(i))
	}
	var got []complex64
	for len(x) > 0 { // odd block sizes must not matter
		n := min(len(x), 7777)
		b.Process(x[:n], func(f []complex64, seq int) { got = append(got, s.Take(f, seq)...) })
		x = x[n:]
	}
	return got
}

func TestSliceToneIsExactAndContinuous(t *testing.T) {
	for _, offset := range []float64{2300000, -1200500, 1000000 + 137.5} {
		const rate, out, tone = 10000000, 240000, 31250.0
		got := run(t, rate, out, offset, 200000, 30, func(i int) complex128 {
			s, c := math.Sincos(2 * math.Pi * (offset + tone) * float64(i) / rate)
			return complex(.5*c, .5*s)
		})
		got = got[2000:]
		want := 2 * math.Pi * tone / out
		for i := 1; i < len(got); i++ {
			d := complex128(got[i]) * complex(real(complex128(got[i-1])), -imag(complex128(got[i-1])))
			if e := math.Abs(math.Atan2(imag(d), real(d)) - want); e > 2e-3 {
				t.Fatalf("offset %.1f: phase step off by %g at %d", offset, e, i)
			}
			if a := math.Hypot(float64(real(got[i])), float64(imag(got[i]))); math.Abs(a-.5) > 3e-3 {
				t.Fatalf("offset %.1f: amplitude %.4f at %d", offset, a, i)
			}
		}
	}
}

func TestSliceRejectsOutOfBand(t *testing.T) {
	const rate = 18000000
	got := run(t, rate, 2400000, 3000000, 2000000, 20, func(i int) complex128 {
		s, c := math.Sincos(2 * math.Pi * (3000000 + 1300000) * float64(i) / rate)
		return complex(c, s)
	})
	p := 0.0
	for _, v := range got[4800:] {
		p += float64(real(v)*real(v) + imag(v)*imag(v))
	}
	if d := db(p / float64(len(got)-4800)); d > -55 {
		t.Fatalf("signal outside the slice only suppressed to %.1f dB", d)
	}
}

func TestAMVoice(t *testing.T) {
	for _, e := range []float64{0, 3200, -2500} {
		testAMVoice(t, e)
	}
}

// testAMVoice receives a transmitter that is off frequency by err hertz.
func testAMVoice(t *testing.T, err float64) {
	const rate, offset = 2400000, 300000.0
	r := rand.New(rand.NewSource(1))
	b, _ := NewBank(rate)
	s, _ := NewSlice(rate, AudioRate, 12000)
	s.SetOffset(offset)
	v := NewAMVoice(0, Auto)
	var nm NoiseMeter
	var audio []float32
	openAt, closedAfter := -1, -1
	ms := 0
	const onMs, offMs = 400, 1200
	n := 0
	amp := math.Sqrt(math.Pow(10, 55./10) / rate * 2 * .01 * .01) // carrier 55 dB-Hz over the noise
	for ms < 1700 {
		x := make([]complex64, rate/1000)
		for i := range x {
			tm := float64(n) / rate
			a := 0.0
			if ms >= onMs && ms < offMs {
				a = amp * (1 + .6*math.Sin(2*math.Pi*1000*tm))
			}
			sn, c := math.Sincos(2 * math.Pi * (offset + err) * tm)
			x[i] = complex(float32(a*c+.01*r.NormFloat64()), float32(a*sn+.01*r.NormFloat64()))
			n++
		}
		b.Process(x, func(f []complex64, seq int) {
			if d, ok := nm.Add(f, rate, offset); ok {
				v.SetNoise(d)
			}
			var open bool
			audio, open = v.Process(s.Take(f, seq), float64(ms)/1000, audio)
			if open && openAt < 0 {
				openAt = ms
			}
			if !open && openAt >= 0 && closedAfter < 0 {
				closedAfter = ms
			}
		})
		ms++
	}
	if openAt < onMs || openAt > onMs+90 {
		t.Errorf("squelch opened at %d ms, signal started at %d", openAt, onMs)
	}
	if closedAfter < offMs || closedAfter > offMs+450 {
		t.Errorf("squelch closed at %d ms, signal ended at %d", closedAfter, offMs)
	}
	// Tone-to-noise ratio in the audio while the signal is on.
	seg := audio[(onMs+300)*16 : (offMs-50)*16]
	tone, total := 0.0, 0.0
	var re, im float64
	for i, a := range seg {
		sn, c := math.Sincos(2 * math.Pi * 1000 * float64(i) / AudioRate)
		re += float64(a) * c
		im += float64(a) * sn
		total += float64(a) * float64(a)
	}
	tone = 2 * (re*re + im*im) / float64(len(seg))
	snr := 10 * math.Log10(tone/(total-tone))
	t.Logf("%+.0f Hz off: audio tone/noise %.1f dB, measured %+.0f Hz", err, snr, v.Offset())
	if snr < 9 {
		t.Errorf("audio tone/noise %.1f dB, want at least 9", snr)
	}
}

func BenchmarkBank18M16Voices(b *testing.B) {
	bank, _ := NewBank(18000000)
	x := make([]complex64, 18000)
	for i := range x {
		x[i] = complex(rand.Float32()-.5, rand.Float32()-.5)
	}
	var sl [16]*Slice
	var vo [16]*AMVoice
	for i := range sl {
		sl[i], _ = NewSlice(18000000, AudioRate, 12000)
		sl[i].SetOffset(float64(i-8) * 1e6)
		vo[i] = NewAMVoice(0, 0)
		vo[i].SetNoise(1e-9)
	}
	var out []float32
	b.ResetTimer()
	for i := 0; i < b.N; i++ { // one iteration is one millisecond of signal
		bank.Process(x, func(f []complex64, seq int) {
			for k := range sl {
				out, _ = vo[k].Process(sl[k].Take(f, seq), 0, out[:0])
			}
		})
	}
}

// am makes one antenna's view of a transmission: a chord whose carrier
// is hz off and phase radians turned, late seconds behind, with its own noise.
func am(r *rand.Rand, n int, hz, phase, late, cn0 float64) []complex64 {
	z := make([]complex64, n)
	sigma := math.Sqrt(math.Pow(10, -cn0/10) * AudioRate / 2)
	for i := range z {
		t := float64(i)/AudioRate - late
		sn, c := math.Sincos(2*math.Pi*hz*t + phase)
		a := 1.0
		for _, f := range chord {
			a += .15 * math.Sin(2*math.Pi*f*t)
		}
		z[i] = complex(float32(a*c+sigma*r.NormFloat64()), float32(a*sn+sigma*r.NormFloat64()))
	}
	return z
}

var chord = []float64{310, 523, 711, 1130, 1490, 2070, 2610}

func purity(audio []float32) float64 {
	total, tone := 0.0, 0.0
	for _, a := range audio {
		total += float64(a) * float64(a)
	}
	for _, f := range chord {
		var re, im float64
		for i, a := range audio {
			sn, c := math.Sincos(2 * math.Pi * f * float64(i) / AudioRate)
			re, im = re+float64(a)*c, im+float64(a)*sn
		}
		tone += 2 * (re*re + im*im) / float64(len(audio))
	}
	return 10 * math.Log10(tone/(total-tone))
}

func TestTwoAntennas(t *testing.T) {
	const cn0, n = 48.0, 3 * AudioRate
	r := rand.New(rand.NewSource(3))
	const late = 5.3 / AudioRate // seconds the second radio's clock is unaware of
	x, y := am(r, n, 210, .3, 0, cn0), am(r, n, -35, 2, late, cn0)
	hear := func(two bool) float64 {
		v := NewAMVoice(0, Auto)
		v.Clean.Amount = 0
		v.SetNoise(math.Pow(10, -cn0/10))
		d := NewDetector(8000)
		d.SetNoise(math.Pow(10, -cn0/10))
		var f Feed
		if two {
			v.Join([]*Feed{&f})
		}
		var out []float32
		for i := 0; i < n; i += 16 {
			var s Soft
			d.Process(y[i:i+16], &s)
			f.Write(&s, float64(i-DetectorDelay)/AudioRate)
			out, _ = v.Process(x[i:i+16], float64(i)/AudioRate, out)
		}
		if two && math.Abs(f.Fine()-5.3) > .5 {
			t.Errorf("time difference found: %.2f samples, want 5.3", f.Fine())
		}
		return purity(out[2*AudioRate:])
	}
	one, two := hear(false), hear(true)
	t.Logf("one antenna %.1f dB, two %.1f dB", one, two)
	if two < one+2.3 {
		t.Errorf("two antennas gain %.1f dB, want nearly 3", two-one)
	}
}

func TestCleaner(t *testing.T) {
	r := rand.New(rand.NewSource(4))
	c := NewCleaner(8000)
	var quiet, loud, inQ, inL float64
	v, q := make([]float32, CleanHop), make([]float32, CleanHop)
	for f := 0; f < 400; f++ {
		on := f/50%2 == 1 // a tone that comes and goes
		for i := range v {
			v[i], q[i] = float32(.03*r.NormFloat64()), float32(.03*r.NormFloat64())
			if on {
				v[i] += float32(.2 * math.Sin(2*math.Pi*900*float64(f*CleanHop+i)/AudioRate))
			}
		}
		out := c.Process(v, q, true, nil)
		if f < 100 || f%50 < 10 {
			continue
		}
		for i := range out {
			if on {
				loud, inL = loud+float64(out[i]*out[i]), inL+float64(v[i]*v[i])
			} else {
				quiet, inQ = quiet+float64(out[i]*out[i]), inQ+float64(v[i]*v[i])
			}
		}
	}
	before, after := db(inL)-db(inQ), db(loud)-db(quiet)
	t.Logf("tone over noise: %.1f dB before, %.1f dB after", before, after)
	if after < before+10 {
		t.Errorf("noise between words is only %.1f dB lower", after-before)
	}
}

// Transforms come in order and hold the same whatever the size of the blocks.
func TestBankBlocks(t *testing.T) {
	const rate = 240000
	x := make([]complex64, rate/20)
	for i := range x {
		x[i] = complex(rand.Float32()-.5, rand.Float32()-.5)
	}
	run := func(size int) (out [][]complex64) {
		b, _ := NewBank(rate)
		for i := 0; i < len(x); i += size {
			b.Process(x[i:min(i+size, len(x))], func(f []complex64, seq int) {
				if seq != len(out) {
					t.Fatalf("blocks of %d: transform %d came as number %d", size, seq, len(out))
				}
				out = append(out, append([]complex64(nil), f...))
			})
		}
		return out
	}
	want := run(7) // never two at once
	if len(want) != 50 {
		t.Fatalf("%d transforms, want 50", len(want))
	}
	for _, size := range []int{240, 241, 800, 960, 1100, len(x)} {
		got := run(size)
		if len(got) != len(want) {
			t.Fatalf("blocks of %d: %d transforms", size, len(got))
		}
		for i := range got {
			if !slices.Equal(got[i], want[i]) {
				t.Fatalf("blocks of %d: transform %d differs", size, i)
			}
		}
	}
}

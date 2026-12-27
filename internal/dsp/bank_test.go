package dsp

import (
	"math"
	"math/rand"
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
	v := NewVoice(AM, 0, 6)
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
			audio, open = v.Process(s.Take(f, seq), audio)
			if open && openAt < 0 {
				openAt = ms
			}
			if !open && openAt >= 0 && closedAfter < 0 {
				closedAfter = ms
			}
		})
		ms++
	}
	if openAt < onMs || openAt > onMs+30 {
		t.Errorf("squelch opened at %d ms, signal started at %d", openAt, onMs)
	}
	if closedAfter < offMs || closedAfter > offMs+400 {
		t.Errorf("squelch closed at %d ms, signal ended at %d", closedAfter, offMs)
	}
	// Tone-to-noise ratio in the audio while the signal is on.
	seg := audio[(onMs+200)*16 : (offMs-50)*16]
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
	var vo [16]*Voice
	for i := range sl {
		sl[i], _ = NewSlice(18000000, AudioRate, 12000)
		sl[i].SetOffset(float64(i-8) * 1e6)
		vo[i] = NewVoice(AM, 0, 6)
	}
	var out []float32
	b.ResetTimer()
	for i := 0; i < b.N; i++ { // one iteration is one millisecond of signal
		bank.Process(x, func(f []complex64, seq int) {
			for k := range sl {
				out, _ = vo[k].Process(sl[k].Take(f, seq), out[:0])
			}
		})
	}
}

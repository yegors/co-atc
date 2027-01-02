package dsp

import (
	"math"
	"sync"
)

// An AM transmitter sends its carrier all the time and the speech twice, once
// on each side of it. A receiver that knows the exact phase of the carrier
// finds all of the speech in one half of the signal (in phase) and nothing
// but noise in the other (quadrature). That gives three things an envelope
// detector cannot:
//
//   - weak signals stay clean, because half of the noise is left out;
//   - antennas can be added so that speech adds up and noise does not;
//   - the noise is known at every moment, also while somebody speaks, which
//     is what noise reduction needs most.
//
// The phase is read from the carrier with a filter that looks both ways in
// time, so there is no loop that has to lock first. The first syllable is as
// clean as the last. The filter is only a few milliseconds long, because the
// phase of a cheap radio is not steady: a HackRF run too fast loses samples, and
// each loss is a jump.
const (
	seekSize  = 512 // samples in one look at the spectrum: 32 ms
	seekLimit = 3500.0
	seekSide  = int(seekLimit*seekSize/AudioRate) + 1 // bins looked at to each side, and a neighbour for the last
	refHalf   = 3                                     // milliseconds of carrier to each side for its phase
	ampHalf   = 12                                    // and before, for its amplitude, which must not follow the speech
	msLen     = AudioRate / 1000
	selTaps   = 63
)

// DetectorDelay is how much later than it came in, in samples, the signal
// leaves a Detector.
const DetectorDelay = seekSize/2 + (selTaps-1)/2 + (refHalf+1)*msLen

// Soft is one millisecond of detected signal.
type Soft struct {
	Voice   [msLen]float32 // in phase, without the carrier
	Noise   [msLen]float32 // in quadrature
	Carrier float32        // amplitude
	Power   float32        // expected noise power in Voice
	CN0     float32        // carrier over noise density, dB-Hz, at this moment
	Hz      float32        // carrier's distance from the channel
}

// Detector demodulates one channel from one antenna.
type Detector struct {
	sel    *FIR
	fft    *FFT
	gain   float64     // sum of the window, squared
	enbw   float64     // of one bin, hertz
	band   float64     // noise bandwidth of sel, hertz
	perHz  float64     // noise density
	past   []complex64 // what came in, the last seekSize samples of it at the end
	pow    []float64   // around the middle of the channel
	step   int
	offset float64
	cn0    float64
	osc    complex128
	mixed  []complex64
	hist   []complex64 // filtered signal waiting for its carrier phase
	mean   [2*refHalf + 1]complex128
	ref    [3]complex128 // carrier at the centres of three successive milliseconds
	taps   [2*refHalf + 1]float64
	late   []float32 // CN0 waiting for the signal it belongs to
	lateHz []float32
	amp    float64
	long   float64 // the same over a tenth of a second
	power  float64 // of everything in the filter
}

func NewDetector(width float64) *Detector {
	f, _ := NewFFT(seekSize)
	d := &Detector{sel: NewFIR(Lowpass(selTaps, math.Min(width/2/AudioRate, 0.46))), fft: f, osc: 1,
		past: make([]complex64, seekSize, 2*seekSize), pow: make([]float64, 2*seekSide+1),
		hist: make([]complex64, (refHalf+2)*msLen), late: make([]float32, (DetectorDelay-seekSize/2)/msLen), lateHz: make([]float32, (DetectorDelay-seekSize/2)/msLen)}
	sq := 0.0
	for _, w := range seekWin {
		d.gain += float64(real(w))
		sq += float64(real(w)) * float64(real(w))
	}
	d.gain *= d.gain
	d.enbw = sq / d.gain * AudioRate
	d.band = d.sel.NoiseBandwidth() * AudioRate
	sum := 0.0
	for i := range d.taps {
		d.taps[i] = .5 + .5*math.Cos(math.Pi*float64(i-refHalf)/(refHalf+1))
		sum += d.taps[i]
	}
	for i := range d.taps {
		d.taps[i] /= sum
	}
	return d
}

// seekWin is a Hann window, each factor twice.
var seekWin = func() (w []complex64) {
	for i := range seekSize {
		v := float32(.5 - .5*math.Cos(2*math.Pi*(float64(i)+.5)/seekSize))
		w = append(w, complex(v, v))
	}
	return w
}()

// seekSpare are buffers for seek, which hundreds of channels do in turn.
var seekSpare = sync.Pool{New: func() any { return new([2][seekSize]complex64) }}

// SetNoise sets the noise power per hertz measured beside the channel.
func (d *Detector) SetNoise(perHz float64) { d.perHz = perHz }

// seek finds the carrier: the strongest line near the middle of the channel.
func (d *Detector) seek(in []complex64) {
	spare := seekSpare.Get().(*[2][seekSize]complex64)
	defer seekSpare.Put(spare)
	x, spec := spare[0][:], spare[1][:]
	window(x, in, seekWin)
	d.fft.From(spec, x)
	scale := 1 / d.gain
	smooth := func(pow []float64, spec []complex64) {
		for i, v := range spec[:len(pow)] {
			p := float64(real(v)*real(v)+imag(v)*imag(v)) * scale
			pow[i] += (p - pow[i]) * .5
		}
	}
	smooth(d.pow[:seekSide], spec[seekSize-seekSide:])
	smooth(d.pow[seekSide:], spec)
	best, peak := 0, d.pow[seekSide]
	for i, p := range d.pow[1 : len(d.pow)-1] {
		if p > peak {
			best, peak = i+1-seekSide, p
		}
	}
	at := func(k int) float64 { return d.pow[seekSide+k] }
	noise := d.perHz * d.enbw
	if noise <= 0 || peak < 8*noise {
		d.cn0 = 0
		return
	}
	// With a Hann window the ratio to the larger neighbour tells how far
	// between two bins the line lies.
	side, near := 1.0, math.Sqrt(at(best+1)/peak)
	if at(best-1) > at(best+1) {
		side, near = -1, math.Sqrt(at(best-1)/peak)
	}
	shift := math.Max(0, math.Min(.5, (2*near-1)/(near+1)))
	hz := (float64(best) + side*shift) * AudioRate / seekSize
	// The line loses up to 1.4 dB between bins.
	d.cn0 = 10 * math.Log10(peak*(1+1.5*shift*shift)/d.perHz)
	if math.Abs(hz-d.offset) > 40 {
		d.offset = hz
	} else {
		d.offset += (hz - d.offset) * .15
	}
}

// Process takes and returns one millisecond.
func (d *Detector) Process(z []complex64, out *Soft) {
	if len(d.past)+msLen > cap(d.past) { // now and then, not every time
		d.past = d.past[:copy(d.past, d.past[len(d.past)-seekSize:])]
	}
	d.past = append(d.past, z[:msLen]...)
	in := d.past[len(d.past)-seekSize:]
	if d.step++; d.step&3 == 0 {
		d.seek(in)
	}
	copy(d.late, d.late[1:])
	d.late[len(d.late)-1] = float32(d.cn0)
	copy(d.lateHz, d.lateHz[1:])
	d.lateHz[len(d.lateHz)-1] = float32(d.offset)

	// The signal in the middle of what seek has looked at.
	d.mixed = spin(in[seekSize/2-msLen:seekSize/2], &d.osc, turn(-d.offset/AudioRate), d.mixed[:0])
	f := d.sel.Process(d.mixed)
	copy(d.hist, d.hist[msLen:])
	copy(d.hist[len(d.hist)-msLen:], f)
	var sum complex128
	p := 0.0
	for _, v := range f {
		sum += complex128(v)
		p += float64(real(v)*real(v) + imag(v)*imag(v))
	}
	d.power += (p/msLen - d.power) / 15
	copy(d.mean[:], d.mean[1:])
	d.mean[2*refHalf] = sum / msLen
	var c complex128
	for i, t := range d.taps {
		c += d.mean[i] * complex(t, 0)
	}
	d.ref[0], d.ref[1], d.ref[2] = d.ref[1], d.ref[2], c

	// d.ref[1] is the carrier in the middle of the block that now leaves. Its
	// strength is averaged for longer, from the part in phase.
	var mags [msLen]float64
	mean := 0.0
	for i, v := range d.hist[:msLen] {
		r := d.ref[1]
		if k := (float64(i) + .5) / msLen; k < .5 {
			r = d.ref[0]*complex(.5-k, 0) + d.ref[1]*complex(.5+k, 0)
		} else {
			r = d.ref[1]*complex(1.5-k, 0) + d.ref[2]*complex(k-.5, 0)
		}
		a := math.Sqrt(real(r)*real(r)+imag(r)*imag(r)) + 1e-15
		re, im := float64(real(v)), float64(imag(v))
		mags[i] = (re*real(r) + im*imag(r)) / a
		mean += mags[i] / msLen
		out.Noise[i] = float32((im*real(r) - re*imag(r)) / a)
	}
	k := 1.0 / ampHalf
	if mean > 2*d.amp || mean < d.amp/3 {
		k = .5 // a transmission began or ended
	}
	d.amp += (mean - d.amp) * k
	// While a transmission starts or ends there is nothing to hear but a click.
	if mean > 2*d.long || d.late[0] == 0 {
		d.long = mean
	}
	d.long += (mean - d.long) * .01
	edge := mean < .6*d.amp || mean > 1.6*d.amp || mean < .45*d.long
	for i, v := range mags {
		out.Voice[i] = 0
		if !edge { // speech cannot be stronger than its carrier
			out.Voice[i] = float32(max(-1.3*d.amp, min(1.3*d.amp, v-d.amp)))
		}
	}
	out.Carrier = float32(max(d.amp, 1e-9))
	out.CN0, out.Hz = d.late[0], d.lateHz[0]
	if mean < .45*d.long {
		out.CN0 = 0
	}
	out.Power = float32(math.Max(d.perHz*d.band/2, 1e-18))
}

// Levels returns signal and noise in the filter, dBFS.
func (d *Detector) Levels() (signal, noise float64) {
	return db(d.power), db(d.perHz * d.band)
}

// Offset is the last measured distance of the carrier from the channel, hertz.
func (d *Detector) Offset() float64 { return d.offset }

/* ---- several antennas ---- */

// Feed is the signal of one antenna on its way to a Combiner, which reads it
// at the times of another antenna's samples.
type Feed struct {
	buf   [feedLen]feedSample
	n     int64   // samples written
	first float64 // time of sample 0 on the common clock, in samples
	set   bool
	pos   float64 // next to read
	fine  float64 // correction found by comparing the speech, samples
	corr  [2*feedLags + 1]float64
	bias  float64 // hertz the first antenna's radio shows more than this one
	known int     // milliseconds bias was measured for
	// for display
	CN0   float64
	Share float64
}

type feedSample struct{ v, q, a, p, c, h float32 }

const (
	feedLen  = 4096
	feedLags = 20
)

// Write adds one millisecond whose first sample was taken at sec.
func (f *Feed) Write(s *Soft, sec float64) {
	first := sec*AudioRate - float64(f.n)
	if !f.set || math.Abs(first-f.first) > 32 {
		f.first, f.set = first, true
	} else {
		// The clock estimate moves in tiny steps, and the sample clocks of two
		// radios differ by some parts per million: follow slowly.
		f.first += (first - f.first) * .02
	}
	for i := range s.Voice {
		f.buf[f.n&(feedLen-1)] = feedSample{s.Voice[i], s.Noise[i], s.Carrier, s.Power, s.CN0, s.Hz}
		f.n++
	}
	f.CN0 = float64(s.CN0)
}

func (f *Feed) at(k int64) *feedSample { return &f.buf[k&(feedLen-1)] }

// read interpolates one millisecond that begins at sec.
func (f *Feed) read(sec float64, out *Soft) bool {
	p := sec*AudioRate - f.first + f.fine
	lo := math.Floor(p)
	if !f.set || int64(lo)-1 < f.n-feedLen+64 || int64(lo)+msLen+3 > f.n || lo < 1 {
		return false
	}
	t := float32(p - lo)
	// Cubic interpolation through four samples.
	w0, w1, w2, w3 := -t*(t-1)*(t-2)/6, (t+1)*(t-1)*(t-2)/2, -(t+1)*t*(t-2)/2, (t+1)*t*(t-1)/6
	a, b, c := f.at(int64(lo)-1), f.at(int64(lo)), f.at(int64(lo)+1)
	for i := range out.Voice {
		d := f.at(int64(lo) + int64(i) + 2)
		out.Voice[i] = w0*a.v + w1*b.v + w2*c.v + w3*d.v
		out.Noise[i] = w0*a.q + w1*b.q + w2*c.q + w3*d.q
		a, b, c = b, c, d
	}
	m := &f.buf[(int64(lo)+msLen/2)%feedLen]
	out.Carrier, out.Power, out.CN0, out.Hz = m.a, m.p, m.c, m.h
	return true
}

// learn compares the speech from this antenna with ref, the same moment from
// the reference antenna, and corrects the remaining difference in time.
func (f *Feed) learn(ref *Soft, sec float64) {
	at := int64(math.Round(sec*AudioRate - f.first + f.fine))
	if at-feedLags < f.n-feedLen+64 || at-feedLags < 0 || at+msLen+feedLags >= f.n {
		return
	}
	for l := -feedLags; l <= feedLags; l++ {
		s := 0.0
		for i, v := range ref.Voice {
			s += float64(v * f.buf[(at+int64(i+l))%feedLen].v)
		}
		f.corr[l+feedLags] = f.corr[l+feedLags]*.9995 + s/float64(ref.Carrier*f.buf[at%feedLen].a+1e-12)
	}
}

// adjust applies what learn found, if it is clear enough.
func (f *Feed) adjust() {
	best, sum := 0, 0.0
	for i, c := range f.corr {
		sum += math.Abs(c)
		if c > f.corr[best] {
			best = i
		}
	}
	if best == 0 || best == len(f.corr)-1 || f.corr[best] < 4*sum/float64(len(f.corr))*.5 || f.corr[best] < 20 {
		return
	}
	a, b, c := f.corr[best-1], f.corr[best], f.corr[best+1]
	shift := float64(best-feedLags) + .5*(a-c)/(a-2*b+c)
	f.fine = math.Max(-16, math.Min(16, f.fine+shift*.5))
	clear(f.corr[:])
}

// Combine adds what every antenna heard, each weighted by how clean it is, so
// that the result is at least as good as the best of them. Out is in units of
// the carrier: speech at full modulation is 1.
func Combine(in []Soft, share []float64, out *Soft) {
	var num float64
	best := 0.0
	for i := range in {
		best = math.Max(best, float64(in[i].CN0))
	}
	*out = Soft{}
	total := 0.0
	for i := range in {
		s := &in[i]
		share[i] = 0
		if best > 0 && (s.CN0 == 0 || float64(s.CN0) < best-20) {
			continue // it would add nothing but risk
		}
		w := float64(s.Carrier / s.Power)
		num += w * float64(s.Carrier)
		if s.CN0 == 0 { // only noise: keep it at a bearable level
			num += w * 4 * math.Sqrt(float64(s.Power))
		}
		share[i] = w * float64(s.Carrier)
		total += share[i]
		for j := range s.Voice {
			out.Voice[j] += float32(w) * s.Voice[j]
			out.Noise[j] += float32(w) * s.Noise[j]
		}
	}
	if total == 0 {
		return
	}
	k := float32(1 / num)
	cn := 0.0
	for j := range out.Voice {
		out.Voice[j] *= k
		out.Noise[j] *= k
	}
	for i := range in {
		share[i] /= total
		if share[i] > 0 && in[i].CN0 > 0 {
			cn += math.Pow(10, float64(in[i].CN0)/10)
		}
	}
	out.Carrier, out.Power = 1, k
	if cn > 0 {
		out.CN0 = float32(10 * math.Log10(cn))
	}
}

// Fine is the learned correction in samples.
func (f *Feed) Fine() float64 { return f.fine }

package dsp

import (
	"math"
	"slices"
)

// AudioRate is the sample rate of demodulated speech, and MusicRate that of
// broadcast FM.
const (
	AudioRate = 16000
	MusicRate = 48000
)

// Mode selects a demodulator.
type Mode string

const (
	AM  Mode = "am"
	NFM Mode = "nfm"
	WFM Mode = "wfm"
	USB Mode = "usb"
	LSB Mode = "lsb"
	CW  Mode = "cw"
)

const (
	voiceLow = 200.0 // lowest audio frequency kept in USB and LSB
	cwPitch  = 700.0 // tone heard for a CW signal exactly on frequency
)

// widths are the narrowest, usual and widest filter of each mode, in hertz.
var widths = map[Mode][3]float64{
	AM:  {3000, 8000, 15000},
	NFM: {5000, 12000, 15000},
	WFM: {80000, 180000, 220000},
	USB: {1200, 2700, 5000},
	LSB: {1200, 2700, 5000},
	CW:  {100, 500, 1000},
}

// Width returns a usable filter width; 0 asks for the usual one.
func (m Mode) Width(want float64) float64 {
	w := widths[m]
	if want <= 0 || math.IsNaN(want) {
		return w[1]
	}
	return max(w[0], min(w[2], want))
}

func (m Mode) sideband() bool { return m == USB || m == LSB || m == CW }

// OutRate is the sample rate of the audio a mode produces.
func (m Mode) OutRate() int {
	if m == WFM {
		return MusicRate
	}
	return AudioRate
}

// ChannelRate is the complex sample rate a mode wants as input.
func (m Mode) ChannelRate() int {
	if m == WFM {
		return 240000
	}
	return AudioRate
}

// Span is the spectrum needed around the nominal frequency for a filter width.
func (m Mode) Span(width float64) float64 {
	w := m.Width(width)
	if m == USB || m == LSB {
		return 2 * (voiceLow + w) // one side only, but slices are symmetrical
	}
	return w
}

func (m Mode) Valid() bool { _, ok := widths[m]; return ok }

// Voice turns channel samples of every mode but AM, which has AMVoice, into
// audio, with a squelch that compares the
// channel with the noise around it rather than with a fixed level.
type Voice struct {
	mode     Mode
	sel      *FIR
	enbw     float64 // hertz
	power    float64 // smoothed channel power
	noise    float64 // expected noise power inside the channel
	Squelch  float64 // dB above noise needed to open; <=0 keeps it open
	open     bool
	hang     int // ms left before closing
	prev     complex64
	hp       [2]float64
	agc      float64
	decim    []float64
	deTaps   []float32
	delay    []float32
	delayPos int
	fade     float32
	deemph   float64

	mixed []complex64

	// Sideband modes move the wanted band to zero, filter it there, and move
	// it to where it should be heard.
	down, up         complex128
	downStep, upStep complex128
	level            float64
}

const (
	lookahead = AudioRate * 40 / 1000 // audio delay so the squelch opens before speech
	hangMs    = 250
)

func NewVoice(mode Mode, width, squelch float64) *Voice {
	v := &Voice{mode: mode, Squelch: squelch, agc: 1, delay: make([]float32, lookahead), down: 1, up: 1}
	rate, width := float64(mode.ChannelRate()), mode.Width(width)
	taps := 63
	if mode.sideband() {
		taps = 255 // steep enough to remove the other sideband
		center, pitch := voiceLow+width/2, voiceLow+width/2
		switch mode {
		case LSB:
			center, pitch = -center, -pitch
		case CW:
			center, pitch = 0, cwPitch
		}
		v.downStep, v.upStep = turn(-center/rate), turn(pitch/rate)
	}
	v.sel = NewFIR(Lowpass(taps, math.Min(width/2/rate, 0.46)))
	v.enbw = v.sel.NoiseBandwidth() * rate
	if mode == WFM {
		// Broadcast stations fill the space where noise is measured.
		v.Squelch = 0
		v.deTaps = Lowpass(150, 16000/rate)
		v.decim = make([]float64, len(v.deTaps))
	}
	return v
}

// turn is the oscillator step for a frequency in cycles per sample.
func turn(f float64) complex128 {
	sn, c := math.Sincos(2 * math.Pi * f)
	return complex(c, sn)
}

func spin(z []complex64, osc *complex128, step complex128, out []complex64) []complex64 {
	for _, s := range z {
		out = append(out, mul(s, complex64(*osc)))
		*osc *= step
	}
	*osc /= complex(math.Hypot(real(*osc), imag(*osc)), 0)
	return out
}

// SetNoise sets the noise power density around the channel (power per hertz).
func (v *Voice) SetNoise(perHz float64) { v.noise = perHz * v.enbw }

// Levels returns signal and noise power in dBFS and whether audio is passing.
func (v *Voice) Levels() (signal, noise float64, open bool) {
	return db(v.power), db(v.noise), v.open
}

// SNR is what is in the filter over the noise in it, dB, and what it takes to
// open. ok is false while there is nothing but noise.
func (v *Voice) SNR() (snr, need float64, ok bool) {
	snr = db(v.power) - db(v.noise)
	return snr, v.Squelch, snr > 2 && v.noise > 0
}

func db(p float64) float64 { return 10 * math.Log10(math.Max(p, 1e-15)) }

// Process takes one millisecond of samples and appends one of audio.
func (v *Voice) Process(z []complex64, out []float32) ([]float32, bool) {
	if v.mode.sideband() {
		v.mixed = spin(z, &v.down, v.downStep, v.mixed[:0])
		z = v.mixed
	}
	z = v.sel.Process(z)
	p := 0.0
	for _, s := range z {
		p += float64(real(s)*real(s) + imag(s)*imag(s))
	}
	v.power += (p/float64(len(z)) - v.power) / 15
	v.gate()

	// Fraction of the power that is signal. Scaling by it silences the noise
	// tail between the end of a transmission and the squelch closing.
	clean := 1.0
	if v.Squelch > 0 && v.noise > 0 {
		clean = math.Max(0, 1-1.5*v.noise/math.Max(v.power, 1e-15))
	}
	push := func(a float64) {
		// 250 Hz high-pass removes hum and tones below speech.
		const r = 0.906
		y := a - v.hp[0] + r*v.hp[1]
		v.hp[0], v.hp[1] = a, y
		// Slow gain evens out quiet and loud speakers.
		s := y * v.agc
		if v.open {
			if m := math.Abs(s); m > 0.5 {
				v.agc *= 1 - 0.002*(m-0.5)
			} else if v.agc < 3 {
				v.agc *= 1.00003
			}
		}
		target := float32(0)
		if v.open {
			target = 1
		}
		v.fade += (target - v.fade) / 48 // 3 ms ramps avoid clicks
		old := v.delay[v.delayPos]
		v.delay[v.delayPos] = float32(math.Tanh(s*clean*0.9) * 0.9)
		v.delayPos = (v.delayPos + 1) % len(v.delay)
		out = append(out, old*v.fade)
	}
	switch v.mode {
	case USB, LSB, CW:
		for _, s := range z {
			a := real(complex128(s) * v.up)
			v.up *= v.upStep
			// Without a carrier to compare with, follow the peaks: quickly up,
			// slowly down.
			k := 1.0 / 8000
			if m := math.Hypot(float64(real(s)), float64(imag(s))); m > v.level {
				k = 1.0 / 40
				v.level += (m - v.level) * k
			} else {
				v.level -= (v.level - m) * k
			}
			push(a / math.Max(v.level, 1e-9) * 0.5)
		}
		v.up /= complex(math.Hypot(real(v.up), imag(v.up)), 0)
	default:
		dev := 3000.0 / AudioRate
		if v.mode == WFM {
			dev = 60000.0 / 240000
		}
		for i, s := range z {
			d := mul(s, complex(real(v.prev), -imag(v.prev)))
			v.prev = s
			a := math.Atan2(float64(imag(d)), float64(real(d))) / (2 * math.Pi * dev)
			if v.mode == NFM {
				push(a * 0.6)
				continue
			}
			v.deemph += (a - v.deemph) / 18 // 75 µs
			v.decim = append(v.decim, v.deemph)
			if (i+1)%5 == 0 {
				w := v.decim[len(v.decim)-len(v.deTaps):]
				sum := 0.0
				for j, t := range v.deTaps {
					sum += float64(t) * w[j]
				}
				v.fade += (1 - v.fade) / 480
				out = append(out, float32(math.Tanh(sum*0.7))*v.fade)
				v.decim = append(v.decim[:0], w...)
			}
		}
	}
	return out, v.open || v.fade > 0.01
}

func (v *Voice) gate() {
	if v.Squelch <= 0 {
		v.open = true
		return
	}
	if v.noise <= 0 {
		v.open = false
		return
	}
	snr := db(v.power) - db(v.noise)
	switch {
	case snr >= v.Squelch:
		v.open, v.hang = true, hangMs
	case v.open && snr >= v.Squelch-3:
		v.hang = hangMs
	case v.hang > 0:
		v.hang--
	default:
		v.open = false
	}
}

// NoiseMeter estimates the noise density beside a channel. It uses the median
// of the surrounding bins, so neighbouring transmissions, and a carrier that
// never stops, do not disturb it.
type NoiseMeter struct {
	acc   []float32
	count int
}

const (
	noiseSpan  = 200 // bins on each side: 100 kHz
	noiseGuard = 12
)

// Add accumulates one frame; it returns an estimate about every 100 ms.
func (n *NoiseMeter) Add(x []complex64, rate int, offset float64) (perHz float64, ok bool) {
	const side = noiseSpan - noiseGuard
	if n.acc == nil {
		n.acc = make([]float32, 2*side)
	}
	c := int(math.Round(offset / BinHz))
	around(n.acc[:side], x, c-noiseSpan+1)
	around(n.acc[side:], x, c+noiseGuard)
	if n.count++; n.count < 25 {
		return 0, false
	}
	slices.Sort(n.acc)
	med := float64(n.acc[side]) / float64(n.count)
	clear(n.acc)
	n.count = 0
	return med / float64(len(x)) / float64(rate), true
}

// around adds the power of the bins from number k on, going round the end.
func around(acc []float32, x []complex64, k int) {
	for k = (k%len(x) + len(x)) % len(x); len(acc) > 0; k = 0 {
		m := min(len(acc), len(x)-k)
		AddPower(acc[:m], x[k:k+m])
		acc = acc[m:]
	}
}

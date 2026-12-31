package dsp

import "math"

// Auto as a squelch lets the program decide: open whenever there is a carrier
// strong enough to carry words.
const Auto = -1

const (
	autoOpen = 39.5 // dB-Hz
	hold     = 4.0  // dB below the opening level that keeps it open
	feedWait = 14   // ms given to other antennas to deliver the same moment
	fadeHang = 220  // ms a fading signal may be gone
	deadTime = 12000
)

// Heard is how strong a carrier must be to carry words, dB-Hz. Weaker ones are
// the remains of a fading signal.
const Heard = autoOpen - hold

// Mark tells of the carrier during one millisecond of sound.
type Mark struct {
	Hz  float32 // distance from the channel
	CN0 float32 // dB-Hz; 0 without a carrier
}

// AMVoice turns what one or more antennas hear on an AM channel into speech.
type AMVoice struct {
	Squelch float64 // dB above the noise in the filter; 0 = always open; Auto
	Steady  bool    // a broadcast that never pauses: its carrier is no fault, however faint the speech
	Clean   *Cleaner
	Deaf    bool      // the first antenna has only the copy of another signal here: leave it out
	Marks   []Mark    // of the sound that Process returned last, one for each millisecond
	Share   []float64 // part of each antenna in the sound, own one first
	CN0     float64   // of the sum, dB-Hz; 0 without a carrier

	det   *Detector
	own   Feed
	side  []*Feed
	soft  Soft
	in    []Soft
	sum   Soft
	bw    float64
	width float64
	voice []float32
	noise []float32
	open  bool
	good  int // ms the carrier has been there
	gone  int // ms since it was
	fade  float32
	mute  float32 // 1 while a carrier without speech is kept silent
	rest  int     // frames still inside the cleaner
	lone  int     // ms of carrier without speech
	dead  bool
	clock int
	flags bool
	marks []Mark // of the sound still inside the cleaner
	lost  int    // ms without a carrier
}

func NewAMVoice(width, squelch float64) *AMVoice {
	w := AM.Width(width)
	return &AMVoice{Squelch: squelch, Clean: NewCleaner(w), det: NewDetector(w), bw: 10 * math.Log10(w), width: w, marks: make([]Mark, (CleanSize-CleanHop)/msLen)}
}

func (v *AMVoice) SetNoise(perHz float64) { v.det.SetNoise(perHz) }

// Join sets the feeds of the other antennas.
func (v *AMVoice) Join(f []*Feed) { v.side = f }

// Levels returns signal and noise in the filter in dBFS. The signal is that
// of all antennas together, as if the first one had heard it that well.
func (v *AMVoice) Levels() (signal, noise float64, open bool) {
	s, n := v.det.Levels()
	if v.CN0 > 0 {
		s = math.Max(s, n+v.CN0-v.bw)
	}
	return s, n, v.open && !v.dead
}

// SNR is the carrier over the noise in the filter, dB, and what it takes to
// open. There is none without a carrier.
func (v *AMVoice) SNR() (snr, need float64, ok bool) {
	need = autoOpen - v.bw
	if v.Squelch >= 0 {
		need = v.Squelch
	}
	return v.CN0 - v.bw, need, v.CN0 > 0
}

// OwnCN0 is the carrier over noise density at the first antenna.
func (v *AMVoice) OwnCN0() float64 { return v.own.CN0 }

func (v *AMVoice) Offset() float64 { return v.det.Offset() }

// Process takes one millisecond of the first antenna, taken at sec on the
// common clock, and appends finished sound: nothing, or 8 ms at once.
func (v *AMVoice) Process(z []complex64, sec float64, out []float32) ([]float32, bool) {
	v.det.Process(z, &v.soft)
	at := sec - float64(DetectorDelay)/AudioRate
	if v.Deaf {
		v.soft = Soft{Power: 1}
	}
	v.own.Write(&v.soft, at)
	v.in = v.in[:0]
	if len(v.side) == 0 {
		v.in = append(v.in, v.soft)
	} else {
		t := (v.own.first + float64(v.own.n) - (feedWait+1)*msLen) / AudioRate
		var s Soft
		if !v.own.read(t, &s) {
			s = Soft{Power: 1}
		}
		v.in = append(v.in, s)
		for _, f := range v.side {
			var o Soft
			if !f.read(t, &o) {
				o = Soft{Power: 1}
			} else if s.CN0 > 40 && o.CN0 > 40 {
				f.learn(&s, t)
			}
			v.in = append(v.in, o)
		}
		if v.clock++; v.clock%256 == 0 {
			for _, f := range v.side {
				f.adjust()
			}
		}
	}
	if len(v.Share) != len(v.in) {
		v.Share = make([]float64, len(v.in))
	}
	Combine(v.in, v.Share, &v.sum)
	v.CN0 = float64(v.sum.CN0)
	v.gate()
	v.mark()

	target := float32(0)
	if v.open && (v.CN0 > 0 || v.Squelch == 0) {
		target = 1
	}
	for i := range v.sum.Voice {
		v.fade += (target - v.fade) / 40
		v.voice = append(v.voice, v.sum.Voice[i]*v.fade)
		v.noise = append(v.noise, v.sum.Noise[i]*v.fade)
	}
	if len(v.voice) < CleanHop {
		return out, v.flags
	}
	v.Marks = append(v.Marks[:0], v.marks[:CleanHop/msLen]...)
	v.marks = append(v.marks[:0], v.marks[CleanHop/msLen:]...)
	if v.open || v.fade > .001 {
		v.rest = CleanSize / CleanHop
	}
	if v.rest > 0 {
		v.rest--
		v.Clean.Expect = float64(v.sum.Power) / v.width * AudioRate
		from := len(out)
		out = v.Clean.Process(v.voice, v.noise, target > 0, out)
		// Muted only now, so that the cleaner still notices when somebody speaks.
		still := float32(0)
		if v.dead {
			still = 1
		}
		for i := from; i < len(out); i++ {
			v.mute += (still - v.mute) / 40
			out[i] *= 1 - v.mute
		}
	} else {
		out = append(out, make([]float32, CleanHop)...)
	}
	v.voice, v.noise = v.voice[:0], v.noise[:0]
	v.flags = v.rest > 0 && !v.dead
	return out, v.flags
}

// mark notes what the carrier is like now. When the first antenna does not
// hear it, another one tells, corrected by what the clocks of the two radios
// were found to differ.
func (v *AMVoice) mark() {
	m := Mark{Hz: v.in[0].Hz, CN0: float32(v.CN0)}
	best := v.in[0].CN0
	for i, f := range v.side {
		o := &v.in[i+1]
		if o.CN0 == 0 {
			continue
		}
		if own := &v.in[0]; own.CN0 > 0 {
			if d := float64(own.Hz - o.Hz); f.known == 0 || math.Abs(d-f.bias) < 20 {
				f.known = min(f.known+1, 2000)
				f.bias += (d - f.bias) / float64(f.known)
			}
		} else if o.CN0 > best && f.known > 100 {
			best, m.Hz = o.CN0, o.Hz+float32(f.bias)
		}
	}
	// Somebody else, perhaps, and not as loud as the one before.
	if v.CN0 < Heard {
		v.lost++
	} else {
		if v.lost > 40 {
			v.Clean.Begin()
		}
		v.lost = 0
	}
	v.marks = append(v.marks, m)
}

// need is the carrier over noise density that opens the squelch.
func (v *AMVoice) need() float64 {
	if v.Squelch > 0 {
		return v.Squelch + v.bw
	}
	return autoOpen
}

func (v *AMVoice) gate() {
	if v.Deaf && v.CN0 == 0 { // no other antenna hears it either
		v.open, v.dead, v.good, v.lone = false, false, 0, 0
		return
	}
	need := v.need()
	if v.Squelch == 0 {
		v.open = true
		return
	}
	if v.open {
		need -= hold
	}
	if v.CN0 >= need {
		v.good++
		v.gone = 0
		if !v.open && v.good > 40 {
			v.open = true
			v.Clean.Begin()
		}
	} else {
		v.good = 0
		if v.gone++; v.gone > fadeHang || !v.open {
			v.open, v.dead, v.lone = false, false, 0
		}
	}
	// A carrier that never says anything is a fault or interference.
	if v.open && v.Squelch < 0 {
		if v.Steady || v.Clean.Voice > .3 {
			v.lone, v.dead = 0, false
		} else if v.lone++; v.lone > deadTime {
			v.dead = true
		}
	}
}

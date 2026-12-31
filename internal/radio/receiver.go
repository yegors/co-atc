package radio

import (
	"math"
	"slices"
	"sync"
	"time"

	"github.com/yegors/co-atc/internal/dsp"
)

// ReceiverConfig is something to listen to.
type ReceiverConfig struct {
	ID      int      `json:"id"`
	Name    string   `json:"name"`
	Group   string   `json:"group"`
	Freq    uint64   `json:"freq"`
	Mode    dsp.Mode `json:"mode"`
	Width   float64  `json:"width,omitempty"` // filter in hertz; 0 = usual for the mode
	Squelch float64  `json:"squelch"`         // dB above noise; 0 = always open; -1 = automatic
	Clean   string   `json:"clean,omitempty"` // noise reduction: off, light, strong; empty = normal
	Radio   string   `json:"radio,omitempty"` // empty = any radio that covers it
	Temp    bool     `json:"temp,omitempty"`  // not saved; removed when unused
	Text    bool     `json:"text"`            // transcribe, if transcription is on
	Minor   bool     `json:"minor,omitempty"` // heard when possible, but radios are not placed for it first
	NoLog   bool     `json:"nolog,omitempty"` // for broadcasts that never pause: no log, no replay
}

// Audio is 20 ms of sound from one receiver: 320 samples, or 960 for
// broadcast FM.
type Audio struct {
	Receiver int
	Open     bool
	PCM      []int16
	Marks    []dsp.Mark // the carrier during each millisecond (AM)
}

// Speech returns the sound at dsp.AudioRate whatever the mode.
func (a Audio) Speech() []int16 {
	const k = dsp.MusicRate / dsp.AudioRate
	if len(a.PCM) <= AudioFrame {
		return a.PCM
	}
	out := make([]int16, len(a.PCM)/k)
	for i := range out {
		out[i] = int16((int(a.PCM[k*i]) + int(a.PCM[k*i+1]) + int(a.PCM[k*i+2])) / k)
	}
	return out
}

// AudioFrame is the number of samples in 20 ms of speech.
const AudioFrame = dsp.AudioRate / 50

// sound makes audio out of one millisecond of channel samples at a time.
type sound interface {
	SetNoise(perHz float64)
	Levels() (signal, noise float64, open bool)
	SNR() (snr, need float64, ok bool)
	Process(z []complex64, sec float64, out []float32) ([]float32, bool)
}

// plain is every mode with a single antenna. Speech modes are cleaned.
type plain struct {
	*dsp.Voice
	clean *dsp.Cleaner
	raw   []float32
	zero  []float32
}

func (p *plain) Process(z []complex64, _ float64, out []float32) ([]float32, bool) {
	if p.clean == nil {
		return p.Voice.Process(z, out)
	}
	raw, open := p.Voice.Process(z, p.raw)
	if len(raw) >= dsp.CleanHop {
		out = p.clean.Process(raw[:dsp.CleanHop], nil, open, out)
		raw = append(raw[:0], raw[dsp.CleanHop:]...)
	}
	p.raw = raw
	return out, open
}

var amounts = map[string]int{"off": 0, "light": 1, "": 2, "normal": 2, "strong": 3}

// manual squelch for modes that have no automatic one.
func manual(c ReceiverConfig) float64 {
	if c.Squelch < 0 {
		return 6
	}
	return c.Squelch
}

// steady tells of transmitters whose carrier is not a fault when nobody speaks:
// broadcasts, and beacons, which send no more than their name in Morse.
func steady(c ReceiverConfig) bool { return c.NoLog || c.Freq >= 108e6 && c.Freq < 118e6 }

func newSound(c ReceiverConfig) sound {
	if c.Mode == dsp.AM {
		v := dsp.NewAMVoice(c.Width, c.Squelch)
		v.Clean.Amount = amounts[c.Clean]
		v.Steady = steady(c)
		return v
	}
	p := &plain{Voice: dsp.NewVoice(c.Mode, c.Width, manual(c))}
	if c.Mode != dsp.WFM && c.Mode != dsp.CW && amounts[c.Clean] > 0 {
		p.clean = dsp.NewCleaner(2 * c.Mode.Width(c.Width))
		if c.Mode == dsp.NFM {
			p.clean = dsp.NewCleaner(8000)
		}
		p.clean.Amount = amounts[c.Clean]
	}
	return p
}

// helper is another antenna that hears the same AM channel.
type helper struct {
	radio  *Radio
	det    *dsp.Detector
	feed   dsp.Feed
	noise  dsp.NoiseMeter
	soft   dsp.Soft
	copy   suspect
	freq   float64
	remove func()
}

// epoch is the zero of the common clock of all radios.
var epoch = time.Now()

// settling is how long, in milliseconds, a receiver stays silent after moving
// to a radio. Without it the squelch opens on plain noise.
const settling = 1200

// Receiver demodulates one frequency from whichever radio covers it.
type Receiver struct {
	mu     sync.Mutex
	cfg    ReceiverConfig
	voice  sound
	help   []*helper
	noise  dsp.NoiseMeter
	copy   suspect
	radio  *Radio // current source
	tap    *bandTap
	detach func()

	pcm      []float32
	marks    []dsp.Mark
	age      int // milliseconds since it was attached
	anyOpen  bool
	wasOpen  bool
	lastOpen time.Time
	loud     float64 // since Voices last asked
	subs     map[chan Audio]struct{}
	onSwitch func(ReceiverStatus)
	idle     time.Time // when the last listener left
}

// ReceiverStatus is a snapshot for the API.
type ReceiverStatus struct {
	ReceiverConfig
	Source    string     `json:"source"` // radio in use; empty = off air
	Open      bool       `json:"open"`
	Signal    float64    `json:"signal"`          // dBFS
	Noise     float64    `json:"noise"`           // dBFS
	Offset    float64    `json:"offset"`          // hertz, measured carrier error (AM)
	Ghost     float64    `json:"ghost,omitempty"` // hertz: what is here is a copy of the carrier there, made in the receiver, and not a transmission
	Antennas  []Antenna  `json:"antennas,omitempty"`
	LastHeard *time.Time `json:"last_heard,omitempty"`
}

// Antenna is what one radio contributes to the sound of an AM channel.
type Antenna struct {
	Radio string  `json:"radio"`
	SNR   float64 `json:"snr"`   // of the carrier, in the filter, dB; 0 without one
	Share float64 `json:"share"` // of the sound, 0 to 1
}

func newReceiver(cfg ReceiverConfig, onSwitch func(ReceiverStatus)) *Receiver {
	return &Receiver{cfg: cfg, voice: newSound(cfg), subs: map[chan Audio]struct{}{}, onSwitch: onSwitch, idle: time.Now()}
}

// retune changes frequency, name or squelch without interrupting the sound.
// It reports false if the change needs a new signal path.
func (rx *Receiver) retune(c ReceiverConfig) bool {
	rx.mu.Lock()
	old, r, tap := rx.cfg, rx.radio, rx.tap
	if r == nil || tap == nil || old.Mode != c.Mode || old.Width != c.Width || old.Clean != c.Clean && c.Mode != dsp.AM || c.Radio != "" && c.Radio != r.ID {
		rx.mu.Unlock()
		return false
	}
	rx.mu.Unlock()
	if !r.Covers(float64(c.Freq), c.Mode.Span(c.Width)) {
		return false
	}
	r.taps.Lock() // before rx.mu, in the order samples arrive
	defer r.taps.Unlock()
	rx.mu.Lock()
	defer rx.mu.Unlock()
	rx.cfg = c
	if c.Mode != dsp.WFM {
		switch v := rx.voice.(type) {
		case *dsp.AMVoice:
			v.Squelch = c.Squelch
			v.Clean.Amount = amounts[c.Clean]
			v.Steady = steady(c)
		case *plain:
			v.Squelch = manual(c)
		}
	}
	if c.Freq != old.Freq {
		tap.freq = float64(c.Freq)
		rx.noise, rx.copy = dsp.NoiseMeter{}, suspect{}
		if v, ok := rx.voice.(*dsp.AMVoice); ok {
			v.Deaf = false
		}
		rx.age = max(0, min(rx.age, settling-110)) // until the noise is measured again
	}
	return true
}

// attach moves the receiver to a radio, or off air if r is nil.
func (rx *Receiver) attach(r *Radio) {
	rx.mu.Lock()
	if rx.radio == r {
		rx.mu.Unlock()
		return
	}
	detach := rx.detach
	rx.radio, rx.detach = r, nil
	help := rx.help
	rx.help = nil
	rx.voice = newSound(rx.cfg)
	rx.noise, rx.copy = dsp.NoiseMeter{}, suspect{}
	rx.age = 0
	rx.tap = nil
	if rx.cfg.Temp { // someone is turning the dial and wants to hear it now
		rx.age = settling - 250
	}
	cfg := rx.cfg
	rx.mu.Unlock()
	// Detaching waits for the radio's current block, which may be waiting for
	// rx.mu, so it must happen unlocked.
	if detach != nil {
		detach()
	}
	for _, h := range help {
		h.remove()
	}
	rx.mu.Lock() // only now: the last block may have opened it
	changed := rx.wasOpen
	rx.wasOpen, rx.anyOpen, rx.loud = false, false, 0
	rx.mu.Unlock()
	if changed {
		rx.onSwitch(rx.Status())
	}
	if r == nil {
		return
	}
	pass := cfg.Mode.Span(cfg.Width)
	tap := &bandTap{
		freq: float64(cfg.Freq), rate: cfg.Mode.ChannelRate(), pass: min(pass*1.7, float64(cfg.Mode.ChannelRate())*0.9),
		fn: func(z []complex64) { rx.samples(z, r.at) },
		frame: func(x []complex64, rate int, offset float64) {
			rx.mu.Lock()
			if n, ok := rx.noise.Add(x, rate, offset); ok {
				rx.voice.SetNoise(n)
			}
			rx.mu.Unlock()
		},
	}
	if cfg.Mode == dsp.AM {
		tap.speech = true
		tap.copy = func(of verdict) {
			rx.mu.Lock()
			if v, ok := rx.voice.(*dsp.AMVoice); ok {
				v.Deaf = rx.copy.hear(of) != 0
			}
			rx.mu.Unlock()
		}
	}
	d := r.addBand(tap)
	rx.mu.Lock()
	rx.detach, rx.tap = d, tap
	rx.mu.Unlock()
}

// support sets the other radios that hear this channel too. With AM their
// signals are added, which makes weak voices clearer.
func (rx *Receiver) support(radios []*Radio) {
	rx.mu.Lock()
	v, ok := rx.voice.(*dsp.AMVoice)
	if !ok {
		radios = nil
	}
	freq := float64(rx.cfg.Freq)
	var stay, gone []*helper
	have := map[*Radio]bool{}
	for _, h := range rx.help {
		if slices.Contains(radios, h.radio) && h.freq == freq {
			stay = append(stay, h)
			have[h.radio] = true
		} else {
			gone = append(gone, h)
		}
	}
	if len(gone) == 0 && len(stay) == len(radios) {
		rx.mu.Unlock()
		return
	}
	width := dsp.AM.Width(rx.cfg.Width)
	rx.mu.Unlock()
	for _, r := range radios {
		if have[r] {
			continue
		}
		h := &helper{radio: r, det: dsp.NewDetector(width), freq: freq}
		h.remove = r.addBand(&bandTap{freq: freq, rate: dsp.AudioRate, pass: min(width*1.7, dsp.AudioRate*.9), speech: true,
			fn: func(z []complex64) {
				h.det.Process(z, &h.soft)
				if h.copy.of != 0 {
					h.soft = dsp.Soft{Power: 1}
				}
				rx.mu.Lock()
				h.feed.Write(&h.soft, r.at.Sub(epoch).Seconds()-float64(dsp.DetectorDelay)/dsp.AudioRate)
				rx.mu.Unlock()
			},
			copy: func(of verdict) { h.copy.hear(of) },
			frame: func(x []complex64, rate int, offset float64) {
				if n, ok := h.noise.Add(x, rate, offset); ok {
					h.det.SetNoise(n)
				}
			}})
		stay = append(stay, h)
	}
	rx.mu.Lock()
	rx.help = stay
	if v != nil && rx.voice == sound(v) {
		feeds := make([]*dsp.Feed, len(stay))
		for i, h := range stay {
			feeds[i] = &h.feed
		}
		v.Join(feeds)
	}
	rx.mu.Unlock()
	for _, h := range gone {
		h.remove()
	}
}

// samples handles one millisecond of channel data on the radio's goroutine.
func (rx *Receiver) samples(z []complex64, at time.Time) {
	rx.mu.Lock()
	var open bool
	had := len(rx.pcm)
	rx.pcm, open = rx.voice.Process(z, at.Sub(epoch).Seconds(), rx.pcm)
	am, _ := rx.voice.(*dsp.AMVoice)
	if am != nil && len(rx.pcm) > had {
		rx.marks = append(rx.marks, am.Marks...)
	}
	if rx.age < settling { // the noise level is not known yet
		rx.age++
		open = false
		clear(rx.pcm[had:])
	}
	rx.anyOpen = rx.anyOpen || open
	frame := rx.cfg.Mode.OutRate() / 50
	if len(rx.pcm) < frame {
		rx.mu.Unlock()
		return
	}
	a := Audio{Receiver: rx.cfg.ID, Open: rx.anyOpen}
	if len(rx.subs) > 0 {
		a.PCM = make([]int16, frame)
		for i, v := range rx.pcm[:frame] {
			a.PCM[i] = int16(math.Round(float64(v) * 32000))
		}
		if am != nil && len(rx.marks) >= 20 {
			a.Marks = slices.Clone(rx.marks[:20])
		}
		for ch := range rx.subs {
			select {
			case ch <- a:
			default: // a slow listener misses audio rather than delaying others
			}
		}
	}
	if rx.anyOpen {
		e := 0.0
		for _, v := range rx.pcm[:frame] {
			e += float64(v) * float64(v)
		}
		rx.loud = max(rx.loud, math.Sqrt(e/float64(frame)))
	}
	rx.pcm = append(rx.pcm[:0], rx.pcm[frame:]...)
	rx.marks = append(rx.marks[:0], rx.marks[min(20, len(rx.marks)):]...)
	if rx.anyOpen {
		rx.lastOpen = time.Now()
	}
	changed := rx.anyOpen != rx.wasOpen
	rx.wasOpen, rx.anyOpen = rx.anyOpen, false
	rx.mu.Unlock()
	if changed {
		rx.onSwitch(rx.Status())
	}
}

// Loudness of some speech on a scale people would agree with: 0 is silence,
// 255 as loud as it gets.
func Loudness(pcm []int16) byte {
	e := 0.0
	for _, v := range pcm {
		e += float64(v) * float64(v) / 32768 / 32768
	}
	return loudness(math.Sqrt(e / float64(max(1, len(pcm)))))
}

func loudness(rms float64) byte {
	return byte(max(0, min(255, (20*math.Log10(rms+1e-9)+46)*255/40)))
}

// Voice is one channel somebody speaks on right now.
type Voice struct {
	ID       int       `json:"id"`
	Loud     byte      `json:"loud"`
	SNR      float64   `json:"snr"`
	Offset   float64   `json:"offset"`
	Antennas []Antenna `json:"antennas,omitempty"`
}

// Voices returns the open receivers with the loudness since the last call.
func (m *Manager) Voices() []Voice {
	out := []Voice{}
	for _, rx := range m.allReceivers() {
		rx.mu.Lock()
		open, loud := rx.wasOpen && time.Since(rx.lastOpen) < time.Second, rx.loud
		rx.loud = 0
		rx.mu.Unlock()
		if open {
			s := rx.Status()
			out = append(out, Voice{s.ID, loudness(loud), math.Round((s.Signal-s.Noise)*10) / 10, s.Offset, s.Antennas})
		}
	}
	return out
}

// Listen subscribes to the audio. Frames arrive every 20 ms while the
// receiver is on air, silent ones included.
func (rx *Receiver) Listen() (<-chan Audio, func()) {
	ch := make(chan Audio, 25)
	rx.mu.Lock()
	rx.subs[ch] = struct{}{}
	rx.mu.Unlock()
	return ch, func() {
		rx.mu.Lock()
		delete(rx.subs, ch)
		rx.idle = time.Now()
		rx.mu.Unlock()
	}
}

func (rx *Receiver) Status() ReceiverStatus {
	rx.mu.Lock()
	defer rx.mu.Unlock()
	s := ReceiverStatus{ReceiverConfig: rx.cfg, Open: rx.wasOpen, Signal: -150, Noise: -150}
	if rx.radio != nil {
		s.Source = rx.radio.ID
		s.Signal, s.Noise, _ = rx.voice.Levels()
		if v, ok := rx.voice.(*dsp.AMVoice); ok {
			s.Offset, s.Ghost = math.Round(v.Offset()), math.Round(rx.copy.of/1e3)*1e3
			bw := 10 * math.Log10(dsp.AM.Width(rx.cfg.Width))
			add := func(id string, cn0 float64, i int) {
				a := Antenna{Radio: id, SNR: math.Round(max(0, cn0-bw)*10) / 10}
				if i < len(v.Share) {
					a.Share = math.Round(v.Share[i]*100) / 100
				}
				s.Antennas = append(s.Antennas, a)
			}
			add(rx.radio.ID, v.OwnCN0(), 0)
			for i, h := range rx.help {
				add(h.radio.ID, h.feed.CN0, i+1)
			}
		}
	}
	if !rx.lastOpen.IsZero() {
		t := rx.lastOpen
		s.LastHeard = &t
	}
	return s
}

func (rx *Receiver) abandoned() bool {
	rx.mu.Lock()
	defer rx.mu.Unlock()
	return rx.cfg.Temp && len(rx.subs) == 0 && time.Since(rx.idle) > 30*time.Second
}

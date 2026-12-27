package radio

import (
	"math"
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
	Squelch float64  `json:"squelch"`         // dB above noise; 0 = always open
	Radio   string   `json:"radio,omitempty"` // empty = any radio that covers it
	Temp    bool     `json:"temp,omitempty"`  // not saved; removed when unused
	Text    bool     `json:"text"`            // transcribe, if transcription is on
}

// Audio is 20 ms of sound from one receiver: 320 samples, or 960 for
// broadcast FM.
type Audio struct {
	Receiver int
	Open     bool
	PCM      []int16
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

// settling is how long, in milliseconds, a receiver stays silent after moving
// to a radio. Without it the squelch opens on plain noise.
const settling = 1200

// Receiver demodulates one frequency from whichever radio covers it.
type Receiver struct {
	mu     sync.Mutex
	cfg    ReceiverConfig
	voice  *dsp.Voice
	noise  dsp.NoiseMeter
	radio  *Radio // current source
	tap    *bandTap
	detach func()

	pcm      []float32
	age      int // milliseconds since it was attached
	anyOpen  bool
	wasOpen  bool
	lastOpen time.Time
	peak     float64
	subs     map[chan Audio]struct{}
	onSwitch func(ReceiverStatus)
	idle     time.Time // when the last listener left
}

// ReceiverStatus is a snapshot for the API.
type ReceiverStatus struct {
	ReceiverConfig
	Source    string     `json:"source"` // radio in use; empty = off air
	Open      bool       `json:"open"`
	Signal    float64    `json:"signal"` // dBFS
	Noise     float64    `json:"noise"`  // dBFS
	Offset    float64    `json:"offset"` // hertz, measured carrier error (AM)
	LastHeard *time.Time `json:"last_heard,omitempty"`
}

func newReceiver(cfg ReceiverConfig, onSwitch func(ReceiverStatus)) *Receiver {
	return &Receiver{cfg: cfg, voice: dsp.NewVoice(cfg.Mode, cfg.Width, cfg.Squelch), subs: map[chan Audio]struct{}{}, onSwitch: onSwitch, idle: time.Now()}
}

// retune changes frequency, name or squelch without interrupting the sound.
// It reports false if the change needs a new signal path.
func (rx *Receiver) retune(c ReceiverConfig) bool {
	rx.mu.Lock()
	old, r, tap := rx.cfg, rx.radio, rx.tap
	if r == nil || tap == nil || old.Mode != c.Mode || old.Width != c.Width || c.Radio != "" && c.Radio != r.ID {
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
		rx.voice.Squelch = c.Squelch
	}
	if c.Freq != old.Freq {
		tap.freq = float64(c.Freq)
		rx.noise = dsp.NoiseMeter{}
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
	rx.voice = dsp.NewVoice(rx.cfg.Mode, rx.cfg.Width, rx.cfg.Squelch)
	rx.noise = dsp.NoiseMeter{}
	rx.age = 0
	rx.tap = nil
	if rx.cfg.Temp { // someone is turning the dial and wants to hear it now
		rx.age = settling - 250
	}
	cfg := rx.cfg
	changed := rx.wasOpen
	rx.wasOpen = false
	rx.mu.Unlock()
	// Detaching waits for the radio's current block, which may be waiting for
	// rx.mu, so it must happen unlocked.
	if detach != nil {
		detach()
	}
	if changed {
		rx.onSwitch(rx.Status())
	}
	if r == nil {
		return
	}
	pass := cfg.Mode.Span(cfg.Width)
	tap := &bandTap{
		freq: float64(cfg.Freq), rate: cfg.Mode.ChannelRate(), pass: min(pass*1.7, float64(cfg.Mode.ChannelRate())*0.9),
		fn: rx.samples,
		frame: func(x []complex64, rate int, offset float64) {
			rx.mu.Lock()
			if n, ok := rx.noise.Add(x, rate, offset); ok {
				rx.voice.SetNoise(n)
			}
			rx.mu.Unlock()
		},
	}
	d := r.addBand(tap)
	rx.mu.Lock()
	rx.detach, rx.tap = d, tap
	rx.mu.Unlock()
}

// samples handles one millisecond of channel data on the radio's goroutine.
func (rx *Receiver) samples(z []complex64) {
	rx.mu.Lock()
	var open bool
	had := len(rx.pcm)
	rx.pcm, open = rx.voice.Process(z, rx.pcm)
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
		for ch := range rx.subs {
			select {
			case ch <- a:
			default: // a slow listener misses audio rather than delaying others
			}
		}
	}
	rx.pcm = append(rx.pcm[:0], rx.pcm[frame:]...)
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
		s.Offset = math.Round(rx.voice.Offset())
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

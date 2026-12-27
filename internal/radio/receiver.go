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
	Squelch float64  `json:"squelch"`         // dB above noise; 0 = always open
	Radio   string   `json:"radio,omitempty"` // empty = any radio that covers it
	Temp    bool     `json:"temp,omitempty"`  // not saved; removed when unused
	Text    bool     `json:"text"`            // transcribe, if transcription is on
}

// Audio is 20 ms of sound from one receiver.
type Audio struct {
	Receiver int
	Open     bool
	PCM      []int16
}

// AudioFrame is the number of samples in one Audio.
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
	return &Receiver{cfg: cfg, voice: dsp.NewVoice(cfg.Mode, cfg.Squelch), subs: map[chan Audio]struct{}{}, onSwitch: onSwitch, idle: time.Now()}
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
	rx.voice = dsp.NewVoice(rx.cfg.Mode, rx.cfg.Squelch)
	rx.noise = dsp.NoiseMeter{}
	rx.age = 0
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
	pass := cfg.Mode.Passband()
	d := r.addBand(&bandTap{
		freq: float64(cfg.Freq), rate: cfg.Mode.ChannelRate(), pass: min(pass*1.7, float64(cfg.Mode.ChannelRate())*0.9),
		fn: rx.samples,
		frame: func(x []complex64, rate int, offset float64) {
			rx.mu.Lock()
			if n, ok := rx.noise.Add(x, rate, offset); ok {
				rx.voice.SetNoise(n)
			}
			rx.mu.Unlock()
		},
	})
	rx.mu.Lock()
	rx.detach = d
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
	if len(rx.pcm) < AudioFrame {
		rx.mu.Unlock()
		return
	}
	a := Audio{Receiver: rx.cfg.ID, Open: rx.anyOpen}
	if len(rx.subs) > 0 {
		a.PCM = make([]int16, AudioFrame)
		for i, v := range rx.pcm[:AudioFrame] {
			a.PCM[i] = int16(math.Round(float64(v) * 32000))
		}
		for ch := range rx.subs {
			select {
			case ch <- a:
			default: // a slow listener misses audio rather than delaying others
			}
		}
	}
	rx.pcm = append(rx.pcm[:0], rx.pcm[AudioFrame:]...)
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

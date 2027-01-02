package radio

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/yegors/co-atc/internal/dsp"
)

// Level is what a radio receives on a frequency right now. It is measured by
// the same code that opens the squelch of a receiver, so that a meter and a
// squelch never disagree.
type Level struct {
	Carrier bool    `json:"carrier"`         // there is something besides noise
	SNR     float64 `json:"snr"`             // dB in the filter, if there is
	Need    float64 `json:"need"`            // SNR that opens the squelch
	Signal  float64 `json:"signal"`          // dBFS, of everything in the filter
	Noise   float64 `json:"noise"`           // dBFS, in the filter
	Offset  float64 `json:"offset"`          // hertz of the carrier from the frequency (AM)
	Ghost   float64 `json:"ghost,omitempty"` // hertz: only a copy of the carrier there, see ghosts
}

// Measure reports ten times a second what one radio receives, for as long as
// ctx lives. Nothing comes while the frequency is outside its window.
func (m *Manager) Measure(ctx context.Context, id string, c ReceiverConfig, emit func(Level)) error {
	r, err := m.Radio(id)
	if err != nil {
		return err
	}
	if !c.Mode.Valid() || c.Freq == 0 {
		return errors.New("needs freq in hertz and a known mode")
	}
	v, noise, sus := newSound(c), dsp.NoiseMeter{}, suspect{}
	wide, known, ms := c.Mode == dsp.WFM, false, 0
	var pcm []float32
	// Noise makes a carrier now and then, and a weak one fades for a moment.
	seen, held := 0, Level{}
	out := make(chan Level, 4)
	t := &bandTap{freq: float64(c.Freq), rate: c.Mode.ChannelRate(), pass: min(c.Mode.Span(c.Width)*1.7, float64(c.Mode.ChannelRate())*.9)}
	t.gap = func(int, int, string) { known, ms = false, 0 }
	t.frame = func(x []complex64, rate int, offset float64) {
		if n, ok := noise.Add(x, rate, offset); ok && !wide {
			v.SetNoise(n)
			known = true
		}
	}
	t.copy = func(of verdict) {
		sus.hear(of)
		if wide {
			v.SetNoise(r.mix.quietest())
			known = true
		}
	}
	t.fn = func(z []complex64, at time.Time) { // nothing else here runs meanwhile
		pcm, _ = v.Process(z, at.Sub(epoch).Seconds(), pcm[:0])
		if ms++; ms%100 != 0 || !known || ms < 200 {
			return
		}
		l := Level{Ghost: math.Round(sus.of/1e3) * 1e3}
		l.Signal, l.Noise, _ = v.Levels()
		l.SNR, l.Need, l.Carrier = v.SNR()
		if a, ok := v.(*dsp.AMVoice); ok && l.Carrier {
			l.Offset = math.Round(a.Offset())
		}
		if l.Carrier {
			if seen = min(8, seen+1); l.SNR >= l.Need+3 {
				seen = 8
			}
			held = l
		} else if seen = max(0, seen-1); seen >= 4 {
			l.Carrier, l.SNR, l.Offset = true, held.SNR, held.Offset
		}
		if seen < 4 {
			l.Carrier, l.Offset = false, 0
			l.SNR = 0
		}
		for _, p := range []*float64{&l.SNR, &l.Need, &l.Signal, &l.Noise} {
			*p = math.Round(*p*10) / 10
		}
		select {
		case out <- l:
		default:
		}
	}
	defer r.addBand(t)()
	for {
		select {
		case <-ctx.Done():
			return nil
		case l := <-out:
			emit(l)
		}
	}
}

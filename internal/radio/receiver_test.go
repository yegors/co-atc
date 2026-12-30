package radio

import (
	"testing"

	"github.com/yegors/co-atc/internal/dsp"
)

func TestBeaconsAndBroadcastsAreNeverMuted(t *testing.T) {
	for _, c := range []struct {
		cfg  ReceiverConfig
		want bool
	}{
		{ReceiverConfig{Freq: 113300000, Mode: dsp.AM, Squelch: dsp.Auto}, true},
		{ReceiverConfig{Freq: 120825000, Mode: dsp.AM, Squelch: dsp.Auto, NoLog: true}, true},
		{ReceiverConfig{Freq: 118350000, Mode: dsp.AM, Squelch: dsp.Auto}, false},
	} {
		if got := newSound(c.cfg).(*dsp.AMVoice).Steady; got != c.want {
			t.Errorf("%d: steady %v, want %v", c.cfg.Freq, got, c.want)
		}
	}
}

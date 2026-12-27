package radio

import (
	"math"
	"testing"
)

func TestArrange(t *testing.T) {
	var wants []Want
	for _, f := range []float64{118.35, 118.7, 119.1, 119.3, 121.3, 121.5, 121.65, 121.9, 124.475, 125.4, 127, 128.275, 132.8, 133.4, 127.575, 128.8} {
		wants = append(wants, Want{Freq: f * 1e6, Width: 8e3, Value: 10, Also: 2})
	}
	voice := wants
	for f := 136.65; f < 137; f += .025 {
		wants = append(wants, Want{Freq: f * 1e6, Width: 2e4, Value: 1.5})
	}
	hears := func(s slot, f float64) bool { return math.Abs(s.center-f)+1e4 < s.reach }
	big := slot{id: "big", center: 125.9e6, reach: 17.28e6 / 2 * .93, lo: 1e6, hi: 6e9}
	small := slot{id: "small", center: 100e6, reach: 5e6 * .88, lo: 24e6, hi: 1.7e9}

	// Two radios together reach the data channels as well.
	got := arrange([]slot{big, small}, wants)
	for _, w := range wants {
		if !hears(got[0], w.Freq) && !hears(got[1], w.Freq) {
			t.Errorf("nobody hears %.3f: centres %.2f and %.2f", w.Freq/1e6, got[0].center/1e6, got[1].center/1e6)
		}
	}
	if again := arrange(got, wants); again[0] != got[0] || again[1] != got[1] {
		t.Error("moves without a reason")
	}
	// Alone, the big one keeps every voice.
	got = arrange([]slot{big}, wants)
	for _, w := range voice {
		if !hears(got[0], w.Freq) {
			t.Errorf("alone it misses %.3f", w.Freq/1e6)
		}
	}
	// Music for a listener sends one radio away, not both.
	got = arrange([]slot{big, small}, append(voice[:len(voice):len(voice)], Want{Freq: 99.9e6, Width: 2e5, Value: 60}))
	if !hears(got[1], 99.9e6) || worth(got[:1], voice) != 160 {
		t.Errorf("centres %.2f and %.2f", got[0].center/1e6, got[1].center/1e6)
	}
}

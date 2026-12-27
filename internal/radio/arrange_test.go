package radio

import (
	"math"
	"path/filepath"
	"testing"

	"github.com/yegors/co-atc/internal/store"
)

func TestArrange(t *testing.T) {
	var wants []Want
	for _, f := range []float64{118.35, 118.7, 119.1, 119.3, 121.3, 121.5, 121.65, 121.9, 124.475, 125.4, 127, 128.275, 132.8, 133.4, 127.575, 128.8} {
		wants = append(wants, Want{Freq: f * 1e6, Width: 8e3, Value: 10, Voice: true})
	}
	voice := wants
	for f := 136.65; f < 137; f += .025 {
		wants = append(wants, Want{Freq: f * 1e6, Width: 2e4, Value: 1.2})
	}
	hears := func(s slot, f float64) bool { return math.Abs(s.center-f)+1e4 < s.reach }
	big := slot{id: "big", center: 125.9e6, reach: 16.384e6 / 2 * .93, lo: 1e6, hi: 6e9}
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
	// Where the small one hears much better, it belongs there.
	low := append([]Want(nil), wants...)
	for i := range low[:16] {
		if low[i].Freq < 126e6 {
			low[i].Ears = map[string]float64{"big": -2.5, "small": 2.5}
		}
	}
	got = arrange([]slot{big, small}, low)
	for _, w := range low {
		if w.Freq < 126e6 && !hears(got[1], w.Freq) || !hears(got[0], w.Freq) && !hears(got[1], w.Freq) {
			t.Errorf("the better radio is not on %.3f: centres %.2f and %.2f", w.Freq/1e6, got[0].center/1e6, got[1].center/1e6)
		}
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

// One radio of 20 MS/s holds every voice and the data channels in use. If it is
// too narrow for both, the voices win.
func TestArrangeAlone(t *testing.T) {
	var wants []Want
	for _, f := range []float64{118.35, 121.9, 127.575, 133.4} {
		wants = append(wants, Want{Freq: f * 1e6, Width: 8e3, Value: 10, Voice: true})
	}
	for i := range 14 {
		w := Want{Freq: 136.65e6 + float64(i)*25e3, Width: 18e3, Value: .05}
		if i == 0 || i == 6 || i == 13 {
			w.Value = 1.8
		}
		wants = append(wants, w)
	}
	for reach, need := range map[float64]int{9.5e6: 18, 9.2e6: 4} {
		c := arrange([]slot{{id: "a", center: 127.9e6, reach: reach, lo: 1e6, hi: 6e9}}, wants)[0].center
		for _, w := range wants[:need] {
			if math.Abs(w.Freq-c)+w.Width/2 > reach {
				t.Errorf("reach %.1f: %.3f is lost at centre %.2f", reach/1e6, w.Freq/1e6, c/1e6)
			}
		}
	}
}

func TestEars(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := ears{list: map[uint64]*ear{}}
	for range 40 {
		e.learn(st, 118.7e6, []Antenna{{Radio: "a", SNR: 10}, {Radio: "b", SNR: 16}})
	}
	if g, fresh := e.at(118.7e6); fresh || math.Abs(g["b"]-g["a"]-6) > .01 {
		t.Errorf("got %v", g)
	}
	if g, fresh := e.at(119.1e6); !fresh || math.Abs(g["b"]-3) > .01 {
		t.Errorf("next door: %v", g)
	}
	if g, _ := e.at(130e6); len(g) != 0 {
		t.Errorf("far away: %v", g)
	}
}

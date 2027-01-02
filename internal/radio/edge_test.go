package radio

import (
	"io"
	"log/slog"
	"testing"

	"github.com/yegors/co-atc/internal/dsp"
	"github.com/yegors/co-atc/internal/sdr"
)

// The whole window receives, but its edge only serves a channel that no other
// radio has in the clean part of its window.
func TestEdgeOfWindow(t *testing.T) {
	f := newFake(t)
	f.r.caps.Usable = .8
	at := func(hz uint64) *Receiver {
		st, err := f.m.SaveReceiver(ReceiverConfig{Freq: hz, Mode: dsp.AM})
		if err != nil {
			t.Fatal(err)
		}
		rx, err := f.m.Receiver(st.ID)
		if err != nil {
			t.Fatal(err)
		}
		f.m.plan()
		return rx
	}
	on := func(rx *Receiver) *Radio { rx.mu.Lock(); defer rx.mu.Unlock(); return rx.radio }
	edge, out := at(100.47e6), at(100.51e6)
	if on(edge) != f.r || on(out) != nil {
		t.Fatalf("edge on %v, outside on %v", on(edge), on(out))
	}
	o := newRadio(sdr.Info{ID: "fake-2", Driver: "fake"}, Config{Enabled: true, Freq: 100.5e6, Rate: 2 * fakeRate}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	o.caps.Usable, o.health.State, o.center, o.rate = .8, "running", 100.5e6, 2*fakeRate
	f.m.radios[o.ID] = o
	f.m.plan()
	if on(edge) != o || on(out) != o {
		t.Errorf("a radio that has both clean does not take them")
	}
	f.m.plan()
	if on(edge) != o {
		t.Error("it went back to the edge")
	}
}

package radio

import (
	"testing"

	"github.com/yegors/co-atc/internal/dsp"
)

// A locked radio that is held does not move, even if something is unheard, and
// does as soon as it is let go. Unlocking ends the hold.
func TestStay(t *testing.T) {
	f := newFake(t)
	yes, no, hz := true, false, uint64(125e6)
	f.r.caps.MinFreq, f.r.caps.MaxFreq = 1e6, 6e9
	tune := func(c Change) Status {
		s, err := f.m.Tune(f.r.ID, c)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := tune(Change{Freq: &hz, Auto: &yes, Stay: &yes}); !s.Auto || !s.Stay || s.Freq != hz {
		t.Fatalf("held: %+v", s.Config)
	}
	if _, err := f.m.SaveReceiver(ReceiverConfig{Freq: 130e6, Mode: dsp.AM}); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		f.m.arrange()
	}
	if s := f.r.Status(); s.Freq != hz {
		t.Fatalf("moved to %d although held", s.Freq)
	}
	tune(Change{Stay: &no})
	for range 5 {
		f.m.arrange()
	}
	if s := f.r.Status(); s.Freq == hz {
		t.Error("does not move after it was let go")
	}
	tune(Change{Stay: &yes})
	if s := tune(Change{Auto: &no}); s.Stay {
		t.Error("still held after unlocking")
	}
}

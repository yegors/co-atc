package radio

import (
	"log/slog"
	"testing"

	"github.com/yegors/co-atc/internal/sdr"
)

// A new gain is set in full, not trimmed for the overload the old one caused.
func TestNewGainEndsGainCut(t *testing.T) {
	d := &fakeDevice{gain: 7}
	r := newRadio(sdr.Info{ID: "x"}, Config{Gains: map[string]int{"lna": 10}}, slog.Default())
	r.dev, r.cut, r.cutWait, r.health.GainCut = d, 3, 600, 30
	name := "tower"
	if _, err := r.apply(Change{Label: &name}); err != nil || r.cut != 3 || d.gain != 7 {
		t.Fatalf("another change touched the gain: cut %d, gain %d, %v", r.cut, d.gain, err)
	}
	if _, err := r.apply(Change{Gains: map[string]int{"lna": 6}}); err != nil {
		t.Fatal(err)
	}
	if d.gain != 6 || r.cut != 0 || r.cutWait != 0 || r.health.GainCut != 0 {
		t.Fatalf("gain %d, cut %d, wait %d, shown %d", d.gain, r.cut, r.cutWait, r.health.GainCut)
	}
}

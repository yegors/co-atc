package radio

import (
	"log/slog"
	"testing"

	"github.com/yegors/co-atc/internal/sdr"
)

type fakeDevice struct {
	sdr.Device
	gain int
	bias bool
}

func (d *fakeDevice) SetGain(_ string, v int) error { d.gain = v; return nil }
func (d *fakeDevice) SetBiasTee(on bool) error      { d.bias = on; return nil }

// Without its amplifier a radio gets its full gain back at once.
func TestAntennaPowerOffEndsGainCut(t *testing.T) {
	d := &fakeDevice{gain: 2, bias: true}
	r := newRadio(sdr.Info{ID: "x"}, Config{BiasTee: true, Gains: map[string]int{"lna": 10}}, slog.Default())
	r.dev, r.cut, r.cutWait, r.health.GainCut = d, 8, 600, 80
	off := false
	if _, err := r.apply(Change{BiasTee: &off}); err != nil {
		t.Fatal(err)
	}
	if d.bias || d.gain != 10 || r.cut != 0 || r.cutWait != 0 || r.health.GainCut != 0 {
		t.Fatalf("bias %v, gain %d, cut %d, wait %d, shown %d", d.bias, d.gain, r.cut, r.cutWait, r.health.GainCut)
	}
}

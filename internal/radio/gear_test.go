package radio

import (
	"log/slog"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yegors/co-atc/internal/sdr"
	"github.com/yegors/co-atc/internal/store"
)

func TestGear(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := NewManager(st, slog.Default())
	for _, id := range []string{"a", "b"} {
		m.radios[id] = newRadio(sdr.Info{ID: id}, Config{}, slog.Default())
	}
	hz := func(v uint64) *uint64 { return &v }
	for name, bad := range map[string]Gear{
		"no name": {Name: " ", Kind: "amp"}, "no kind": {Name: "x"}, "half a range": {Name: "x", Kind: "amp", Low: hz(1)}, "backwards": {Name: "x", Kind: "amp", Low: hz(2), High: hz(1)},
	} {
		if m.SaveGear(bad.Name, bad) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for _, g := range []Gear{{Name: "LNA", Kind: "amp"}, {Name: "FM / stop", Kind: "block", Tag: "FM", Low: hz(88e6), High: hz(108e6)}, {Name: "Discone", Kind: "antenna"}} {
		if err := m.SaveGear(g.Name, g); err != nil {
			t.Fatal(err)
		}
	}
	if m.SaveGear("LNA", Gear{Name: "Discone", Kind: "amp"}) == nil {
		t.Error("two pieces have the same name")
	}
	ant, chain := "Discone", []string{"FM / stop", "LNA"}
	for _, id := range []string{"a", "b"} {
		if _, err := m.Tune(id, Change{Antenna: &ant, Chain: &chain}); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]Change{"amplifier as antenna": {Antenna: &chain[1]}, "antenna in the line": {Chain: &[]string{"Discone"}}, "unknown piece": {Chain: &[]string{"?"}}} {
		if _, err := m.Tune("a", c); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if m.SaveGear("Discone", Gear{Name: "Discone", Kind: "amp"}) == nil {
		t.Error("an antenna in use became an amplifier")
	}
	// A new name goes along with the radios, also over a restart.
	if err := m.SaveGear("FM / stop", Gear{Name: "Notch", Kind: "block"}); err != nil {
		t.Fatal(err)
	}
	var saved Config
	if err := st.Get(kindRadio, "b", &saved); err != nil || saved.Antenna != "Discone" || !slices.Equal(saved.Chain, []string{"Notch", "LNA"}) {
		t.Errorf("saved %q %q, %v", saved.Antenna, saved.Chain, err)
	}
	if err := m.RemoveGear("Notch"); err != nil || !slices.Equal(m.radios["a"].Status().Chain, []string{"LNA"}) {
		t.Errorf("chain %q after removing, %v", m.radios["a"].Status().Chain, err)
	}
	if err := m.RemoveGear("Discone"); err != nil || m.radios["a"].Status().Antenna != "" {
		t.Errorf("still on %q, %v", m.radios["a"].Status().Antenna, err)
	}
	if m.RemoveGear("Discone") != ErrNotFound {
		t.Error("removed twice")
	}
	if list, err := m.Gear(); err != nil || len(list) != 1 || list[0].Name != "LNA" {
		t.Errorf("list %+v, %v", list, err)
	}
}

// The model outlives the radio: one that is off or unplugged still has it.
func TestModelIsRemembered(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := NewManager(st, slog.Default())
	r := newRadio(sdr.Info{ID: "a", Type: "Airspy"}, Config{}, slog.Default())
	r.connected = true
	m.radios["a"] = r
	if got := r.Status().Model; got != "Airspy" {
		t.Errorf("before it was opened: %q", got)
	}
	r.caps.Model = "Airspy Mini"
	m.housekeeping()
	var saved Config
	if err := st.Get(kindRadio, "a", &saved); err != nil || saved.Model != "Airspy Mini" {
		t.Errorf("saved %q, %v", saved.Model, err)
	}
	if got := newRadio(sdr.Info{ID: "a", Name: "a"}, saved, slog.Default()).Status().Model; got != "Airspy Mini" {
		t.Errorf("after a restart: %q", got)
	}
}

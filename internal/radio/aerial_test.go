package radio

import (
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/yegors/co-atc/internal/sdr"
	"github.com/yegors/co-atc/internal/store"
)

func TestAerials(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := NewManager(st, slog.Default())
	for _, id := range []string{"a", "b"} {
		m.radios[id] = newRadio(sdr.Info{ID: id}, Config{Antenna: "Discone"}, slog.Default())
	}
	hz := func(v uint64) *uint64 { return &v }
	for name, bad := range map[string]Aerial{
		"no name": {Name: " "}, "half a range": {Name: "x", Low: hz(1)}, "backwards": {Name: "x", Low: hz(2), High: hz(1)},
	} {
		if m.SaveAerial(bad.Name, bad) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for _, a := range []Aerial{{Name: "Discone", Low: hz(25e6), High: hz(3e9)}, {Name: "Indoor / generic"}} {
		if err := m.SaveAerial(a.Name, a); err != nil {
			t.Fatal(err)
		}
	}
	if m.SaveAerial("Discone", Aerial{Name: "Indoor / generic"}) == nil {
		t.Error("two antennas have the same name")
	}
	// A new name goes along with the radios, also over a restart.
	if err := m.SaveAerial("Discone", Aerial{Name: "Roof", Low: hz(25e6), High: hz(3e9)}); err != nil {
		t.Fatal(err)
	}
	var saved Config
	if err := st.Get(kindRadio, "b", &saved); err != nil || saved.Antenna != "Roof" || m.radios["a"].Status().Antenna != "Roof" {
		t.Errorf("after the new name: saved %q, shown %q, %v", saved.Antenna, m.radios["a"].Status().Antenna, err)
	}
	list, err := m.Aerials()
	if err != nil || len(list) != 2 || list[0].Name != "Indoor / generic" || list[0].Low != nil || *list[1].High != 3e9 {
		t.Errorf("list %+v, %v", list, err)
	}
	if err := m.RemoveAerial("Roof"); err != nil || m.radios["a"].Status().Antenna != "" {
		t.Errorf("still connected to %q, %v", m.radios["a"].Status().Antenna, err)
	}
	if m.RemoveAerial("Roof") != ErrNotFound {
		t.Error("removed twice")
	}
}

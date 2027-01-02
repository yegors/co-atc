package radio

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

const kindAerial = "antenna"

// Aerial is an antenna that radios can be connected to. Several radios may
// share one through a splitter. A radio refers to it by name. (Antenna is what
// one radio adds to the sound of a channel.)
type Aerial struct {
	Name string  `json:"name"`
	Low  *uint64 `json:"low,omitempty"` // where it works well, in hertz; nil if unknown
	High *uint64 `json:"high,omitempty"`
	Note string  `json:"note,omitempty"` // filters, amplifiers, place
}

// Aerials lists the known antennas by name.
func (m *Manager) Aerials() ([]Aerial, error) {
	out := []Aerial{}
	err := m.store.Each(kindAerial, func(_ string, raw []byte) error {
		var a Aerial
		if err := json.Unmarshal(raw, &a); err != nil {
			return err
		}
		out = append(out, a)
		return nil
	})
	slices.SortFunc(out, func(a, b Aerial) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, err
}

// SaveAerial adds the antenna called was, or changes it. Under a new name its
// radios stay connected to it.
func (m *Manager) SaveAerial(was string, a Aerial) error {
	a.Name, a.Note = strings.TrimSpace(a.Name), strings.TrimSpace(a.Note)
	switch {
	case a.Name == "":
		return errors.New("an antenna needs a name")
	case len(a.Name) > 80 || len(a.Note) > 400:
		return errors.New("that text is too long")
	case (a.Low == nil) != (a.High == nil):
		return errors.New("give both ends of the frequency range, or none")
	case a.Low != nil && (*a.Low >= *a.High || *a.High > 100e9):
		return errors.New("the frequency range must go from low to high")
	}
	if a.Name != was {
		var other Aerial
		if m.store.Get(kindAerial, a.Name, &other) == nil {
			return errors.New("there is already an antenna with this name")
		}
	}
	if err := m.store.Put(kindAerial, a.Name, a); err != nil || a.Name == was {
		return err
	}
	if err := m.connect(was, a.Name); err != nil {
		return err
	}
	return m.store.Delete(kindAerial, was)
}

// RemoveAerial forgets an antenna. Its radios then have none.
func (m *Manager) RemoveAerial(name string) error {
	var a Aerial
	if m.store.Get(kindAerial, name, &a) != nil {
		return ErrNotFound
	}
	if err := m.connect(name, ""); err != nil {
		return err
	}
	return m.store.Delete(kindAerial, name)
}

// connect notes that the radios on one antenna are on another.
func (m *Manager) connect(from, to string) error {
	if from == "" {
		return nil
	}
	for _, r := range m.allRadios() {
		if r.Status().Antenna == from {
			if _, err := m.Tune(r.ID, Change{Antenna: &to}); err != nil {
				return err
			}
		}
	}
	return nil
}

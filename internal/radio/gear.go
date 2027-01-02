package radio

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

const kindGear = "gear"

// Gear is a piece of equipment between the sky and a radio: an antenna, or
// something in its line. Radios refer to it by name, and several may share
// one. All of it is what people entered, nothing is measured.
type Gear struct {
	Name string `json:"name"`
	// antenna; block: a filter that stops its range; pass: one that lets only
	// its range through; amp; passamp: filter and amplifier in one; split:
	// splitter; pad: attenuator; other.
	Kind string `json:"kind"`
	Tag  string `json:"tag,omitempty"` // a word or two characters for its symbol, such as FM
	// The range it is made for, or blocks, in hertz. Nil if unknown.
	Low  *uint64 `json:"low,omitempty"`
	High *uint64 `json:"high,omitempty"`
}

var gearKinds = []string{"antenna", "block", "pass", "amp", "passamp", "split", "pad", "other"}

const maxChain = 12

// Gear lists the known equipment, antennas first.
func (m *Manager) Gear() ([]Gear, error) {
	out := []Gear{}
	err := m.store.Each(kindGear, func(_ string, raw []byte) error {
		var g Gear
		if err := json.Unmarshal(raw, &g); err != nil {
			return err
		}
		out = append(out, g)
		return nil
	})
	slices.SortFunc(out, func(a, b Gear) int {
		return cmp.Or(cmp.Compare(slices.Index(gearKinds, a.Kind), slices.Index(gearKinds, b.Kind)), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
	})
	return out, err
}

func (m *Manager) gear(name string) (g Gear, ok bool) {
	return g, m.store.Get(kindGear, name, &g) == nil
}

// SaveGear adds the piece called was, or changes it. Under a new name it stays
// where it is connected.
func (m *Manager) SaveGear(was string, g Gear) error {
	g.Name, g.Tag = strings.TrimSpace(g.Name), strings.TrimSpace(g.Tag)
	switch {
	case g.Name == "":
		return errors.New("it needs a name")
	case utf8.RuneCountInString(g.Name) > 60 || utf8.RuneCountInString(g.Tag) > 6:
		return errors.New("a name has up to 60 characters, a short label up to 6")
	case !slices.Contains(gearKinds, g.Kind):
		return fmt.Errorf("kind must be one of %s", strings.Join(gearKinds, ", "))
	case (g.Low == nil) != (g.High == nil):
		return errors.New("give both ends of the frequency range, or none")
	case g.Low != nil && (*g.Low >= *g.High || *g.High > 100e9):
		return errors.New("the frequency range must go from low to high")
	}
	old, known := m.gear(was)
	if g.Name != was {
		if _, taken := m.gear(g.Name); taken {
			return errors.New("there is already something with this name")
		}
	}
	if known && (old.Kind == "antenna") != (g.Kind == "antenna") && m.connected(was) {
		return errors.New("a radio uses it. Disconnect it there before making an antenna of it, or something else of an antenna")
	}
	if err := m.store.Put(kindGear, g.Name, g); err != nil || g.Name == was || !known {
		return err
	}
	if err := m.reconnect(was, g.Name); err != nil {
		return err
	}
	return m.store.Delete(kindGear, was)
}

// RemoveGear forgets a piece of equipment, also at the radios that had it.
func (m *Manager) RemoveGear(name string) error {
	if _, ok := m.gear(name); !ok {
		return ErrNotFound
	}
	if err := m.reconnect(name, ""); err != nil {
		return err
	}
	return m.store.Delete(kindGear, name)
}

func (m *Manager) connected(name string) bool {
	return slices.ContainsFunc(m.allRadios(), func(r *Radio) bool {
		s := r.Status()
		return s.Antenna == name || slices.Contains(s.Chain, name)
	})
}

// reconnect puts something else, or nothing, in the place of a piece.
func (m *Manager) reconnect(from, to string) error {
	for _, r := range m.allRadios() {
		s, c := r.Status(), Change{}
		if s.Antenna == from {
			c.Antenna = &to
		}
		if slices.Contains(s.Chain, from) {
			chain := []string{}
			for _, n := range s.Chain {
				if n != from {
					chain = append(chain, n)
				} else if to != "" {
					chain = append(chain, to)
				}
			}
			c.Chain = &chain
		}
		if c.Antenna != nil || c.Chain != nil {
			if _, err := m.Tune(r.ID, c); err != nil {
				return err
			}
		}
	}
	return nil
}

// fits tells whether a radio can be connected as asked.
func (m *Manager) fits(c Change) error {
	if c.Antenna != nil && *c.Antenna != "" {
		if g, ok := m.gear(*c.Antenna); !ok || g.Kind != "antenna" {
			return fmt.Errorf("there is no antenna called %q", *c.Antenna)
		}
	}
	if c.Chain == nil {
		return nil
	}
	if len(*c.Chain) > maxChain {
		return fmt.Errorf("at most %d pieces fit in front of a radio", maxChain)
	}
	for _, n := range *c.Chain {
		if g, ok := m.gear(n); !ok || g.Kind == "antenna" {
			return fmt.Errorf("there is no filter, amplifier or the like called %q", n)
		}
	}
	return nil
}

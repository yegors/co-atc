package radio

import (
	"math"
	"math/rand"
	"slices"
	"testing"
)

// arrangePlain is the plain way to find what arrange finds: centres that make the most of all movable radios together. It
// tries every window that begins or ends at a wanted signal: a best one is
// always among them.
func arrangePlain(slots []slot, wants []Want) []slot {
	slots = slices.Clone(slots)
	tries := make([][]float64, len(slots))
	free := 0
	for i, s := range slots {
		tries[i] = []float64{s.center}
		if s.fixed {
			continue
		}
		free++
		for _, w := range wants {
			r := s.reach - w.Width/2 - edge
			for _, c := range []float64{math.Ceil((w.Freq-r)/step) * step, math.Floor((w.Freq+r)/step) * step} {
				if c >= s.lo && c <= s.hi && !slices.Contains(tries[i], c) {
					tries[i] = append(tries[i], c)
				}
			}
		}
	}
	was := slices.Clone(slots)
	best, top := slices.Clone(slots), worth(slots, wants)+loyalty*float64(free)
	value := func() float64 {
		v := worth(slots, wants)
		for i := range slots {
			if slots[i].center == was[i].center && !slots[i].fixed {
				v += loyalty
			}
		}
		return v
	}
	note := func() {
		if v := value(); v > top+1e-6 {
			top = v
			copy(best, slots)
		}
	}
	// Pairs are tried in every combination, with the others at their best so far.
	for i := range slots {
		for k := i; k < len(slots); k++ {
			if slots[i].fixed && slots[k].fixed {
				continue
			}
			copy(slots, best)
			for _, a := range tries[i] {
				slots[i].center = a
				if k == i {
					note()
					continue
				}
				for _, b := range tries[k] {
					slots[k].center = b
					note()
				}
			}
		}
	}
	return best
}

func station(rnd *rand.Rand, radios, channels int) ([]slot, []Want) {
	var slots []slot
	for i := range radios {
		s := slot{id: string(rune('a' + i)), center: math.Round((118+rnd.Float64()*19)*20) * 5e4, reach: 5e6 * .88, lo: 24e6, hi: 1.8e9, fixed: rnd.Intn(4) == 0}
		if rnd.Intn(3) == 0 {
			s.reach = 10e6 * .95
		}
		slots = append(slots, s)
	}
	var wants []Want
	for range channels {
		w := Want{Freq: math.Round((118+rnd.Float64()*19)*40) * 25e3, Width: 8e3, Value: 10, Voice: true, New: rnd.Intn(5) == 0}
		switch rnd.Intn(8) {
		case 0:
			w.Value, w.Voice = .1, false
		case 1:
			w.Radio, w.Voice = slots[rnd.Intn(radios)].id, false
		case 2:
			w.Value = 60
		}
		if w.Voice && rnd.Intn(3) > 0 {
			w.Ears = map[string]float64{}
			for _, s := range slots {
				w.Ears[s.id] = rnd.NormFloat64() * 6
			}
		}
		wants = append(wants, w)
	}
	return slots, wants
}

func TestArrangeLikePlain(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	for n := range 60 {
		slots, wants := station(rnd, 1+n%4, 5+rnd.Intn(20))
		got, want := arrange(slots, wants), arrangePlain(slots, wants)
		if !slices.Equal(got, want) {
			t.Errorf("station %d: value %.9f, plainly %.9f", n, worth(got, wants), worth(want, wants))
		}
	}
}

func BenchmarkArrange(b *testing.B) {
	slots, wants := station(rand.New(rand.NewSource(2)), 6, 130)
	for i := range slots {
		slots[i].fixed = i > 3
	}
	for name, fn := range map[string]func([]slot, []Want) []slot{"now": arrange, "plain": arrangePlain} {
		b.Run(name, func(b *testing.B) {
			for range b.N {
				fn(slots, wants)
			}
		})
	}
}

package radio

import (
	"context"
	"math"
	"time"
)

// Watch delivers one band to fn for as long as ctx lives, from whichever
// running radio covers it. prefer names a radio to use when it can. fn also gets the time
// of the first sample; it runs on
// the radio's goroutine and must copy what it keeps. source is told which
// radio is in use, empty while there is none.
func (m *Manager) Watch(ctx context.Context, freq uint64, rate uint32, width float64, prefer func() string, source func(id string), fn func(iq []complex64, at time.Time)) {
	m.watch(ctx, "", freq, rate, width, prefer, source, fn)
}

// WatchOn is Watch on one radio and no other: nothing comes while that one
// does not cover the band.
func (m *Manager) WatchOn(ctx context.Context, id string, freq uint64, rate uint32, width float64, source func(id string), fn func(iq []complex64, at time.Time)) {
	m.watch(ctx, id, freq, rate, width, func() string { return id }, source, fn)
}

func (m *Manager) watch(ctx context.Context, only string, freq uint64, rate uint32, width float64, prefer func() string, source func(id string), fn func(iq []complex64, at time.Time)) {
	var cur *Radio
	var remove func()
	var whole bool // taking the radio's own samples rather than a slice
	stop := func() {
		if remove != nil {
			remove()
		}
		cur, remove = nil, nil
	}
	defer stop()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		var best *Radio
		for _, r := range m.allRadios() {
			if only != "" && r.ID != only {
				continue
			}
			st := r.Status()
			if st.Health.State != "running" || math.Abs(float64(st.Freq)-float64(freq))+width/2 > float64(st.Rate)/2 {
				continue
			}
			if best == nil || r.ID == prefer() || r == cur && best.ID != prefer() {
				best = r
			}
		}
		exact := false
		if best != nil {
			st := best.Status()
			exact = st.Freq == freq && st.Rate == rate
		}
		if best != cur || best != nil && exact != whole {
			stop()
			cur, whole = best, exact
			r := best
			switch {
			case best == nil:
				source("")
			case exact:
				remove = best.addRaw(&rawTap{fn: func(iq []complex64, center uint64, got uint32) {
					if got == rate {
						fn(iq, r.at)
					}
				}})
				source(best.ID)
			default:
				remove = best.addBand(&bandTap{freq: float64(freq), rate: int(rate), pass: width, fn: func(iq []complex64) { fn(iq, r.at) }})
				source(best.ID)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

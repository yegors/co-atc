package radio

import (
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/yegors/co-atc/internal/store"
)

// ears remembers which radio hears which channel better. It learns whenever
// two radios hear the same voice at the same moment, so antennas need no
// description by anybody.
type ears struct {
	mu   sync.Mutex
	list map[uint64]*ear
}

type ear struct {
	Gain  map[string]float64 `json:"gain"`  // radio: dB above the average of those that heard it
	Count map[string]int     `json:"count"` // comparisons
	saved time.Time
}

const (
	kindEars  = "ears"
	compared  = 25   // comparisons of a tenth of a second that settle a channel
	alike     = 3e6  // channels this close are heard alike
	remembers = 1200 // comparisons it takes to forget
)

func (e *ears) learn(st *store.Store, freq uint64, heard []Antenna) {
	sum, n := 0.0, 0.0
	for _, a := range heard {
		if a.SNR > 0 {
			sum += a.SNR
			n++
		}
	}
	if n < 1 || len(heard) < 2 || sum/n < 2 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	x := e.list[freq]
	if x == nil {
		x = &ear{Gain: map[string]float64{}, Count: map[string]int{}}
		e.list[freq] = x
	}
	mean := 0.0
	for _, a := range heard { // a radio that hears nothing is near its limit of 0 dB
		mean += a.SNR / float64(len(heard))
	}
	for _, a := range heard {
		c := x.Count[a.Radio]
		x.Gain[a.Radio] += (a.SNR - mean - x.Gain[a.Radio]) / float64(min(c+1, remembers))
		x.Count[a.Radio] = min(c+1, remembers)
	}
	if time.Since(x.saved) > 10*time.Minute {
		x.saved = time.Now()
		_ = st.Put(kindEars, strconv.FormatUint(freq, 10), x)
	}
}

// at returns what is known about a frequency, from the channel itself or from
// those near it. fresh is true if the radios were not compared on it yet.
func (e *ears) at(freq uint64) (gain map[string]float64, fresh bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if x := e.list[freq]; x != nil {
		n := 0
		for _, c := range x.Count {
			n = max(n, c)
		}
		if n >= compared {
			gain = map[string]float64{}
			for id, g := range x.Gain {
				gain[id] = g
			}
			return gain, false
		}
	}
	gain = map[string]float64{}
	weight := map[string]float64{}
	for f, x := range e.list {
		d := math.Abs(float64(f) - float64(freq))
		if d > alike {
			continue
		}
		for id, g := range x.Gain {
			if x.Count[id] >= compared {
				w := 1 - d/alike
				gain[id] += g * w
				weight[id] += w
			}
		}
	}
	for id, w := range weight {
		if w > 0 {
			gain[id] /= w
		}
	}
	return gain, true
}

package traffic

import (
	"math"
	"slices"
	"time"

	"github.com/yegors/co-atc/internal/ref"
)

// Wind is what an aircraft's own instruments say about the air around it.
type Wind struct {
	Dir   float64   `json:"dir"` // degrees true, where it comes from
	Kt    float64   `json:"kt"`
	TempC *float64  `json:"temp_c,omitempty"`
	At    time.Time `json:"at"`
}

type windSample struct {
	addr     uint32
	at       time.Time
	alt      int
	x, y     float64 // knots, towards east and north
	temp     *float64
	lat, lon float64
}

// The wind is the small difference between two large movements, over the
// ground and through the air, so they must be from the same moment, in
// straight flight. One degree is worth 8 kt in cruise.
const (
	windSpread = 5 * time.Second  // between the oldest and the newest value used
	windEvery  = 20 * time.Second // samples kept per aircraft
	windKeep   = 2 * time.Hour
	maxBank    = 3.0 // degrees
	maxTurn    = 2.0 // degrees of track within about 10 s
)

// together reports whether all times lie within windSpread before now.
func together(now time.Time, at ...time.Time) bool {
	for _, t := range at {
		if t.IsZero() || now.Sub(t) > windSpread || now.Before(t) {
			return false
		}
	}
	return true
}

// followTrack keeps earlier tracks, to tell a turn from straight flight.
func (a *target) followTrack(at time.Time) {
	if a.track.at.Equal(at) && at.Sub(a.track1.at) >= windSpread {
		a.track2, a.track1 = a.track1, a.track
	}
}

func (a *target) straight(now time.Time) bool {
	if a.roll.at.IsZero() || now.Sub(a.roll.at) > 2*windSpread {
		// Without the bank angle, the track alone has to show it.
		if a.track2.at.IsZero() || now.Sub(a.track2.at) > 5*windSpread {
			return false
		}
	} else if math.Abs(a.roll.v) > maxBank {
		return false
	}
	for _, t := range []reading[float64]{a.track1, a.track2} {
		if !t.at.IsZero() && now.Sub(t.at) < 5*windSpread && math.Abs(ref.Turn(t.v, a.track.v)) > maxTurn {
			return false
		}
	}
	return true
}

// measure works out the wind if the values received allow it.
func (t *Tracker) measure(a *target, now time.Time) {
	if now.Sub(a.wind.at) < 2*time.Second || a.posAt.IsZero() || now.Sub(a.posAt) > 30*time.Second || a.ground.v ||
		!together(now, a.track.at, a.gs.at, a.heading.at, a.tas.at) || a.alt.get(now) == nil || a.tas.v < 80 || a.gs.v < 40 || !a.straight(now) {
		return
	}
	heading := a.heading.v + ref.Declination(a.lat, a.lon, float64(a.alt.v), now)
	if math.Abs(ref.Turn(heading, a.track.v)) > 45 {
		return
	}
	sg, cg := math.Sincos(a.track.v * math.Pi / 180)
	sa, ca := math.Sincos(heading * math.Pi / 180)
	x, y := a.gs.v*sg-a.tas.v*sa, a.gs.v*cg-a.tas.v*ca
	if math.Hypot(x, y) > 250 {
		return
	}
	w := Wind{At: now, Kt: math.Round(math.Hypot(x, y)), Dir: direction(x, y)}
	// The Mach number is true airspeed over the speed of sound, which depends
	// only on temperature. At low speed the rounding of both spoils it.
	if together(now, a.mach.at) && a.mach.v >= .4 {
		r := a.tas.v / a.mach.v / 38.967854
		if c := math.Round(10*(r*r-273.15)) / 10; c > -95 && c < 55 {
			w.TempC = &c
		}
	}
	a.wind = reading[Wind]{w, now}
	if now.Sub(a.windKept) >= windEvery {
		a.windKept = now
		t.winds = append(t.winds, windSample{a.addr, now, a.alt.v, x, y, w.TempC, a.lat, a.lon})
	}
	if n := slices.IndexFunc(t.winds, func(s windSample) bool { return now.Sub(s.at) < windKeep }); n > 0 {
		t.winds = slices.Delete(t.winds, 0, n)
	}
}

func direction(x, y float64) float64 {
	return math.Mod(math.Round(ref.Wrap(math.Atan2(-x, -y)*180/math.Pi)), 360)
}

// WindLevel is the wind in one layer of air.
type WindLevel struct {
	From     int       `json:"from"` // feet, pressure altitude
	To       int       `json:"to"`
	Alt      int       `json:"alt"` // mean altitude of the samples
	Dir      float64   `json:"dir"`
	Kt       float64   `json:"kt"`
	SpreadKt float64   `json:"spread_kt"` // typical distance of a sample from this wind
	TempC    *float64  `json:"temp_c,omitempty"`
	Temps    int       `json:"temp_samples"`
	Samples  int       `json:"samples"`
	Dropped  int       `json:"dropped"` // samples that disagree with the rest
	Aircraft int       `json:"aircraft"`
	Newest   time.Time `json:"newest"`
	Oldest   time.Time `json:"oldest"`
	Age      float64   `json:"age_s"` // of the newest sample
}

// Winds returns the wind by altitude, lowest layer first, from samples taken
// within the given time and distance of the station.
func (t *Tracker) Winds(within time.Duration, nm float64) []WindLevel {
	t.mu.Lock()
	now := time.Now()
	layers := map[int][]windSample{}
	for _, s := range t.winds {
		if now.Sub(s.at) <= within && ref.Distance(t.station.Lat, t.station.Lon, s.lat, s.lon) <= nm {
			from := s.alt / 1000
			if from >= 10 {
				from -= from % 2 // layers of 2,000 ft higher up
			}
			layers[from] = append(layers[from], s)
		}
	}
	t.mu.Unlock()
	out := []WindLevel{}
	for from, list := range layers {
		l := layer(list)
		if l.From, l.To = from*1000, from*1000+1000; from >= 10 {
			l.To += 1000
		}
		l.Age = math.Round(10*now.Sub(l.Newest).Seconds()) / 10
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b WindLevel) int { return a.From - b.From })
	return out
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	v = slices.Sorted(slices.Values(v))
	return (v[len(v)/2] + v[(len(v)-1)/2]) / 2
}

func layer(list []windSample) (l WindLevel) {
	var xs, ys, off, temps []float64
	for _, s := range list {
		xs, ys = append(xs, s.x), append(ys, s.y)
	}
	mx, my := median(xs), median(ys)
	for _, s := range list {
		off = append(off, math.Hypot(s.x-mx, s.y-my))
	}
	l.SpreadKt = math.Round(median(off))
	limit := math.Max(15, 3*median(off))
	who := map[uint32]bool{}
	var x, y, alt float64
	for i, s := range list {
		if off[i] > limit {
			l.Dropped++
			continue
		}
		l.Samples++
		who[s.addr] = true
		x, y, alt = x+s.x, y+s.y, alt+float64(s.alt)
		if s.temp != nil {
			temps = append(temps, *s.temp)
		}
		if l.Oldest.IsZero() || s.at.Before(l.Oldest) {
			l.Oldest = s.at
		}
		if s.at.After(l.Newest) {
			l.Newest = s.at
		}
	}
	n := float64(max(1, l.Samples))
	l.Dir, l.Kt, l.Alt, l.Aircraft, l.Temps = direction(x/n, y/n), math.Round(math.Hypot(x, y)/n), int(math.Round(alt/n)), len(who), len(temps)
	if len(temps) > 0 {
		c := math.Round(10*median(temps)) / 10
		l.TempC = &c
	}
	return
}

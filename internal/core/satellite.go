package core

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yegors/co-atc/internal/ref"
	"github.com/yegors/co-atc/internal/satcom"
	"github.com/yegors/co-atc/internal/vdl2"
)

// SatCarrier is one steady signal from an Inmarsat satellite.
type SatCarrier struct {
	ID       int       `json:"id"`
	Freq     uint64    `json:"freq"` // as measured
	Radio    string    `json:"radio"`
	Width    float64   `json:"width"`
	SNR      float64   `json:"snr"`
	Kind     string    `json:"kind"`  // aero, ships; empty while not known; other: cannot be read
	State    string    `json:"state"` // testing, reading, lost, unknown
	Baud     int       `json:"baud,omitempty"`
	Good     int       `json:"good"` // units with a good checksum
	Bad      int       `json:"bad"`
	Station  string    `json:"station,omitempty"` // ground station, as sent
	Texts    int       `json:"texts"`
	Since    time.Time `json:"since"`
	Last     time.Time `json:"last"`
	Symbols  []int8    `json:"symbols,omitempty"`
	seen     time.Time
	near     float64 // where the survey puts it
	stop     context.CancelFunc
	retry    time.Time
	stations map[byte]int
}

// SatAircraft is an aircraft that a ground station talks to by satellite.
type SatAircraft struct {
	Hex      string    `json:"hex"`
	Reg      string    `json:"reg,omitempty"`
	Type     string    `json:"type,omitempty"`
	Callsign string    `json:"callsign,omitempty"`
	Station  string    `json:"station"`
	Freq     uint64    `json:"freq"`
	What     string    `json:"what"`
	First    time.Time `json:"first"`
	Last     time.Time `json:"last"`
	Count    int       `json:"count"`
	Texts    int       `json:"texts"`
	TextAt   time.Time `json:"text_at,omitzero"` // the last one
}

// SatNotice is a safety broadcast to ships.
type SatNotice struct {
	ID       string    `json:"id"`
	Time     time.Time `json:"time"`
	Freq     uint64    `json:"freq"`
	Priority string    `json:"priority"`
	Service  string    `json:"service"`
	Area     string    `json:"area,omitempty"`
	Text     string    `json:"text"`
	Whole    bool      `json:"whole"`
}

// SatIridium is an Iridium satellite, from its ring alerts.
type SatIridium struct {
	Number int       `json:"number"`
	First  time.Time `json:"first"` // of this pass
	Last   time.Time `json:"last"`
	Count  int       `json:"count"`
	Beam   int       `json:"beam"` // the last one
	Beams  []int     `json:"beams"`
	SNR    float64   `json:"snr"`
	Shift  float64   `json:"shift"`            // hertz, by its motion and the error of the radio's clock
	Pos    *SatPos   `json:"pos,omitempty"`    // where it said it was
	Ground *SatPos   `json:"ground,omitempty"` // middle of the last beam on the ground
	Track  []SatPos  `json:"track"`
}

// SatPos is a place a satellite sent.
type SatPos struct {
	At        time.Time `json:"at"`
	Lat       float64   `json:"lat"`
	Lon       float64   `json:"lon"`
	Altitude  float64   `json:"altitude"` // km
	Azimuth   float64   `json:"az"`       // worked out from the antenna's place
	Elevation float64   `json:"el"`
}

// SatFix is a navigation satellite in the last look at the sky.
type SatFix struct {
	satcom.Fix
	Last time.Time `json:"last"`
}

// SatState is everything received from satellites.
type SatState struct {
	Services []SatService  `json:"services"`
	Carriers []SatCarrier  `json:"carriers"`
	Aircraft []SatAircraft `json:"aircraft"`
	Notices  []SatNotice   `json:"notices"`
	Iridium  []SatIridium  `json:"iridium"`
	Alerts   int           `json:"alerts"` // ring alerts read
	Bursts   int           `json:"bursts"` // bursts noticed on that channel, of any kind
	Sky      []SatFix      `json:"sky"`
	SkyAt    *time.Time    `json:"sky_at,omitempty"`
}

// SatService says which radio is receiving what at the moment.
type SatService struct {
	Kind  string    `json:"kind"` // inmarsat, iridium, navigation
	Radio string    `json:"radio"`
	Since time.Time `json:"since"`
}

type satlog struct {
	mu       sync.Mutex
	services []SatService
	carriers []*SatCarrier
	count    int // of carriers so far
	aircraft map[string]*SatAircraft
	notices  []SatNotice
	iridium  map[int]*SatIridium
	alerts   int
	bursts   int
	sky      []SatFix
	skyAt    time.Time
}

// Where the services are.
const (
	inmarsatLow, inmarsatHigh = 1525e6, 1559e6
	satKept                   = 300
	noticeKind                = "notice"
)

// satellites follows the radios. Whatever one is tuned to between 1.5 and 1.7
// GHz is received there; nothing here ever moves a radio.
func (a *App) satellites(ctx context.Context) {
	type task struct {
		key  string
		stop context.CancelFunc
	}
	tasks := map[string]task{}
	var wg sync.WaitGroup
	defer wg.Wait()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		want := map[string]func(context.Context){}
		var services []SatService
		for _, r := range a.Radios.Radios() {
			if r.Health.State != "running" || r.Freq < 1.4e9 || r.Freq > 1.8e9 {
				continue
			}
			id, freq, rate := r.ID, r.Freq, r.Rate
			half := float64(rate) / 2 * r.Caps.Usable
			lo, hi := float64(freq)-half, float64(freq)+half
			key := func(kind string) string { return fmt.Sprintf("%s %s %d %d", kind, id, freq, rate) }
			if min(hi, inmarsatHigh)-max(lo, inmarsatLow) > 200e3 {
				want[key("inmarsat")] = func(c context.Context) { a.inmarsat(c, id, freq, rate, r.Caps.Usable) }
				services = append(services, SatService{Kind: "inmarsat", Radio: id})
			}
			if lo < satcom.RingFreq-satcom.RingWidth/2 && hi > satcom.RingFreq+satcom.RingWidth/2 {
				want[key("iridium")] = func(c context.Context) { a.iridium(c, id) }
				services = append(services, SatService{Kind: "iridium", Radio: id})
			}
			if lo < satcom.SkyFreq-satcom.SkyWidth/2 && hi > satcom.SkyFreq+satcom.SkyWidth/2 {
				want[key("navigation")] = func(c context.Context) { a.navigation(c, id) }
				services = append(services, SatService{Kind: "navigation", Radio: id})
			}
		}
		for k, t := range tasks {
			if want[k] == nil {
				t.stop()
				delete(tasks, k)
			}
		}
		a.sat.mu.Lock()
		for i, s := range services {
			services[i].Since = time.Now()
			for _, o := range a.sat.services {
				if o.Kind == s.Kind && o.Radio == s.Radio {
					services[i].Since = o.Since
				}
			}
		}
		a.sat.services = services
		a.sat.mu.Unlock()
		for k, run := range want {
			if _, ok := tasks[k]; ok {
				continue
			}
			c, stop := context.WithCancel(ctx)
			tasks[k] = task{k, stop}
			wg.Add(1)
			go func() { defer wg.Done(); run(c) }()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

/* ---- Inmarsat ---- */

func (a *App) inmarsat(ctx context.Context, id string, freq uint64, rate uint32, usable float64) {
	var wg sync.WaitGroup
	defer func() {
		a.sat.mu.Lock()
		a.sat.carriers = slices.DeleteFunc(a.sat.carriers, func(c *SatCarrier) bool { return c.Radio == id })
		a.sat.mu.Unlock()
		wg.Wait()
	}()
	again(ctx, func() bool {
		s, err := satcom.NewSurvey(int(rate))
		if err != nil {
			<-ctx.Done()
			return true
		}
		last, n := time.Now(), 0
		return a.receive(ctx, id, freq, rate, 0, nil, func(_ string, iq []complex64, _ time.Time) {
			if n++; n%5 == 0 {
				s.Add(iq)
			}
			if time.Since(last) < 4*time.Second || s.Looks() < 200 {
				return
			}
			last = time.Now()
			a.carriers(ctx, &wg, id, freq, s.Carriers(usable))
		})
	})
}

// carriers compares a survey with what is known, and starts reading new ones.
func (a *App) carriers(ctx context.Context, wg *sync.WaitGroup, id string, center uint64, found []satcom.Carrier) {
	a.sat.mu.Lock()
	defer a.sat.mu.Unlock()
	now := time.Now()
	for _, f := range found {
		hz := float64(center) + f.Offset
		if hz < inmarsatLow || hz > inmarsatHigh {
			continue
		}
		var c *SatCarrier
		for _, o := range a.sat.carriers {
			if o.Radio == id && math.Abs(o.near-hz) < max(1300, o.Width/4) {
				c = o
			}
		}
		if c == nil {
			a.sat.count++
			c = &SatCarrier{ID: a.sat.count, Radio: id, Since: now, State: "testing", stations: map[byte]int{}}
			a.sat.carriers = append(a.sat.carriers, c)
		}
		c.near, c.seen, c.Width, c.SNR = hz, now, f.Width, math.Round(f.SNR*10)/10
		if c.State != "reading" && c.State != "lost" {
			c.Freq = uint64(hz)
		}
		if f.Width > 13000 || f.Width < 1000 {
			c.State = "unknown"
			continue
		}
		if c.stop == nil && now.After(c.retry) {
			var run context.Context
			run, c.stop = context.WithCancel(ctx)
			c.State = "testing"
			wide := f.Width > 4500
			wg.Add(1)
			go func() { defer wg.Done(); a.carrier(run, c, uint64(hz), wide) }()
		}
	}
	a.sat.carriers = slices.DeleteFunc(a.sat.carriers, func(c *SatCarrier) bool {
		if c.Radio == id && now.Sub(c.seen) > time.Minute && now.Sub(c.Last) > time.Minute {
			if c.stop != nil {
				c.stop()
			}
			return true
		}
		return false
	})
}

// carrier reads one signal. What it is shows by which decoder gets good
// checksums out of it.
func (a *App) carrier(ctx context.Context, c *SatCarrier, freq uint64, wide bool) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	began := time.Now()
	defer func() {
		a.sat.mu.Lock()
		if c.stop = nil; c.State != "reading" {
			c.State = "unknown"
		} else {
			c.State = "lost"
		}
		c.retry = time.Now().Add(3 * time.Minute)
		a.sat.mu.Unlock()
	}()
	rate, width := uint32(satcom.AeroRate(600)), satcom.AeroWidth(600)
	var aero []*satcom.Aero
	var ships *satcom.Fleet
	if wide {
		rate, width = uint32(satcom.AeroRate(10500)), satcom.AeroWidth(10500)
		aero = append(aero, satcom.NewAero(10500))
	} else {
		aero = append(aero, satcom.NewAero(600), satcom.NewAero(1200))
		ships = satcom.NewFleet()
	}
	var kept *satcom.Aero
	a.receive(ctx, c.Radio, freq, rate, width, nil, func(id string, iq []complex64, at time.Time) {
		for _, d := range aero {
			if kept != nil && d != kept {
				continue
			}
			good := d.Good
			d.Process(iq, func(u satcom.Unit) { a.unit(c, d, u, at) })
			if d.Good >= 6 && kept == nil {
				kept, ships = d, nil
			}
			if d.Good > good && d == kept {
				a.heard(c, "aero", d.Baud, d.Good, d.Bad, freq, d.Offset(), d.Points(), at)
			}
		}
		if ships != nil {
			good := ships.Good
			ships.Process(iq, func(p []byte) { a.packet(c, ships, p, at) })
			if ships.Good > good {
				aero = nil
				a.heard(c, "ships", 1200, ships.Good, ships.Bad, freq, ships.Offset(), ships.Points(), at)
			}
		}
		a.sat.mu.Lock()
		last := c.Last
		a.sat.mu.Unlock()
		if last.Before(began) {
			last = began
		}
		if at.Sub(last) > 45*time.Second {
			cancel()
		}
	})
}

func (a *App) heard(c *SatCarrier, kind string, baud, good, bad int, freq uint64, offset float64, points []complex64, at time.Time) {
	a.sat.mu.Lock()
	defer a.sat.mu.Unlock()
	c.Kind, c.State, c.Baud, c.Good, c.Bad, c.Last = kind, "reading", baud, good, bad, at
	c.Freq = uint64(math.Round(float64(freq) + offset))
	c.Symbols = dots(points)
}

func dots(p []complex64) []int8 {
	out := make([]int8, 0, 2*len(p))
	lim := func(v float32) int8 { return int8(max(-127, min(127, v*80))) }
	for _, v := range p {
		out = append(out, lim(real(v)), lim(imag(v)))
	}
	return out
}

// What a ground station says to an aircraft besides texts.
var satSays = map[byte]string{0x10: "Log-on request", 0x11: "Log-on confirmed", 0x12: "Log-off", 0x13: "Log-on refused", 0x30: "Call progress", 0x31: "Voice channel, distress", 0x32: "Voice channel, flight safety", 0x33: "Voice channel, safety", 0x34: "Voice channel",
	0x40: "Channels assigned", 0x41: "Channels assigned", 0x51: "Time slot to send", 0x61: "Asked to confirm", 0x62: "Receipt for its message", 0x71: "Message"}

func (a *App) unit(c *SatCarrier, d *satcom.Aero, u satcom.Unit, at time.Time) {
	if u.Aircraft == 0 {
		return
	}
	hex, station := fmt.Sprintf("%06X", u.Aircraft), fmt.Sprintf("%02X", u.Station)
	what := satSays[u.Type]
	if what == "" {
		what = "Signalling"
	}
	text := len(u.Data) >= 16 && u.Data[0] == 0xff && u.Data[1] == 0xff && u.Data[2] == 1
	var x DataText
	if text {
		x = DataText{Message: vdl2.Text(u.Data[3:]), Hex: hex, From: vdl2.Address{ID: uint32(u.Station)}, To: vdl2.Address{ID: u.Aircraft, Aircraft: true}}
		x.Down = false
		x.Missing = u.Broken
	}
	frame, _ := ref.Lookup(u.Aircraft)
	live, _ := a.Traffic.Look(u.Aircraft)
	a.sat.mu.Lock()
	c.stations[u.Station]++
	top := byte(0)
	for s, n := range c.stations {
		if n > c.stations[top] {
			top = s
		}
	}
	c.Station = fmt.Sprintf("%02X", top)
	p := a.sat.aircraft[hex]
	if p == nil {
		p = &SatAircraft{Hex: hex, First: at}
		a.sat.aircraft[hex] = p
		if len(a.sat.aircraft) > 2*satKept {
			for k, o := range a.sat.aircraft {
				if at.Sub(o.Last) > time.Hour {
					delete(a.sat.aircraft, k)
				}
			}
		}
	}
	p.Reg, p.Type, p.Station, p.Freq, p.What, p.Last = frame.Reg, frame.Type, station, c.Freq, what, at
	p.Count++
	if live.Callsign != "" {
		p.Callsign = live.Callsign
	}
	if text && x.Kind == "text" {
		p.Texts++
		p.TextAt = at
		c.Texts++
		if p.Reg == "" {
			p.Reg = x.Reg
		}
	}
	x.Callsign = p.Callsign
	t := DataBurst{Time: at, Freq: c.Freq, Radio: c.Radio, Link: "sat", SNR: c.SNR, Offset: math.Round(d.Offset()), Error: math.Round(d.Error()*1000) / 1000}
	a.sat.mu.Unlock()
	if !text || x.Kind != "text" { // receipts for texts are only counted
		return
	}
	if x.Reg == "" {
		x.Reg = frame.Reg
	}
	t.ID, t.Symbols = a.History.NextID(), dots(d.Points())
	broken := x.Missing
	a.explain(&x, t.ID, at)
	x.Missing = x.Missing || broken
	t.Texts = []DataText{x}
	a.logData(t, true)
}

func (a *App) packet(c *SatCarrier, f *satcom.Fleet, p []byte, at time.Time) {
	n := f.Broadcast(p, at)
	if n == nil {
		return
	}
	a.sat.mu.Lock()
	defer a.sat.mu.Unlock()
	id := fmt.Sprintf("%02x-%d-%s", n.Service, n.ID, at.Format("20060102"))
	x := SatNotice{ID: id, Time: at, Freq: c.Freq, Priority: [4]string{"Routine", "Safety", "Urgent", "Distress"}[n.Priority], Service: satcom.ServiceName(n.Service), Area: n.Area, Text: strings.TrimSpace(n.Text), Whole: n.Done}
	if i := slices.IndexFunc(a.sat.notices, func(o SatNotice) bool { return o.ID == id }); i >= 0 {
		o := a.sat.notices[i]
		if o.Whole || !x.Whole && len(x.Text) < len(o.Text) { // a repetition, or fewer parts than before
			return
		}
		x.Time = o.Time
		a.sat.notices[i] = x
	} else {
		c.Texts++
		a.sat.notices = append([]SatNotice{x}, a.sat.notices...)
	}
	for len(a.sat.notices) > satKept {
		o := a.sat.notices[len(a.sat.notices)-1]
		a.sat.notices = a.sat.notices[:len(a.sat.notices)-1]
		_ = a.store.Delete(noticeKind, o.ID)
	}
	if !x.Whole { // the store remembers every change, so it gets the finished text only
		return
	}
	if err := a.store.Put(noticeKind, id, x); err != nil {
		a.log.Error("keeping a notice", "error", err)
	}
}

func (a *App) restoreNotices() {
	a.sat.aircraft, a.sat.iridium = map[string]*SatAircraft{}, map[int]*SatIridium{}
	_ = a.store.Each(noticeKind, func(_ string, raw []byte) error {
		var n SatNotice
		if json.Unmarshal(raw, &n) == nil {
			a.sat.notices = append(a.sat.notices, n)
		}
		return nil
	})
	slices.SortFunc(a.sat.notices, func(x, y SatNotice) int { return y.Time.Compare(x.Time) })
}

/* ---- Iridium ---- */

func (a *App) iridium(ctx context.Context, id string) {
	again(ctx, func() bool {
		d := satcom.NewIridium()
		n := 0
		return a.receive(ctx, id, satcom.RingFreq, satcom.RingRate, satcom.RingWidth, nil, func(_ string, iq []complex64, at time.Time) {
			d.Process(iq, func(r satcom.Ring) { a.ring(r, at) })
			a.sat.mu.Lock()
			a.sat.bursts += d.Heard - n
			a.sat.mu.Unlock()
			n = d.Heard
		})
	})
}

func (a *App) ring(r satcom.Ring, at time.Time) {
	p := SatPos{At: at, Lat: r.Lat, Lon: r.Lon, Altitude: math.Round(r.Altitude)}
	own := r.Altitude > 300 // otherwise a place on the ground
	if own {
		lat, lon := a.antenna()
		p.Azimuth, p.Elevation = above(lat, lon, r.Lat, r.Lon, r.Altitude)
	}
	a.sat.mu.Lock()
	defer a.sat.mu.Unlock()
	a.sat.alerts++
	for k, s := range a.sat.iridium {
		if at.Sub(s.Last) > 30*time.Minute {
			delete(a.sat.iridium, k)
		}
	}
	s := a.sat.iridium[r.Satellite]
	if s == nil || at.Sub(s.Last) > 15*time.Minute { // a new pass
		s = &SatIridium{Number: r.Satellite, First: at}
		a.sat.iridium[r.Satellite] = s
	}
	s.Last, s.Beam, s.SNR, s.Shift = at, r.Beam, math.Round(r.SNR*10)/10, math.Round(r.Shift)
	s.Count++
	if !slices.Contains(s.Beams, r.Beam) {
		s.Beams = append(slices.Clone(s.Beams), r.Beam)
	}
	if !own {
		s.Ground = &p
		return
	}
	s.Pos = &p
	if n := len(s.Track); n == 0 || at.Sub(s.Track[n-1].At) > 5*time.Second {
		s.Track = append(s.Track[:n:n], p)
	}
}

// antenna is where we are, or the airport if nobody said.
func (a *App) antenna() (lat, lon float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.settings.Station; s.Lat != nil && s.Lon != nil {
		return *s.Lat, *s.Lon
	}
	return a.area.Home.Lat, a.area.Home.Lon
}

// above gives the direction and height in degrees of a point km above the
// ground, seen from a place.
func above(lat, lon, lat2, lon2, km float64) (az, el float64) {
	const R = 6371
	d := ref.Distance(lat, lon, lat2, lon2) * 1.852 / R
	return ref.Bearing(lat, lon, lat2, lon2), math.Atan2(math.Cos(d)-R/(R+km), math.Sin(d)) * 180 / math.Pi
}

/* ---- navigation ---- */

func (a *App) navigation(ctx context.Context, id string) {
	again(ctx, func() bool {
		s := satcom.NewSky()
		var buf []complex64
		var next, gone time.Time
		return a.receive(ctx, id, satcom.SkyFreq, satcom.SkyRate, satcom.SkyWidth, nil, func(_ string, iq []complex64, at time.Time) {
			if at.Before(next) {
				return
			}
			if len(buf) > 0 && at.Sub(gone) > 5*time.Millisecond { // pieces must join without a gap
				buf = buf[:0]
			}
			buf, gone = append(buf, iq...), at.Add(time.Duration(len(iq))*time.Second/satcom.SkyRate)
			if len(buf) < satcom.SkyLook {
				return
			}
			fixes := s.Look(buf)
			buf, next = buf[:0], time.Now().Add(8*time.Second)
			a.sat.mu.Lock()
			defer a.sat.mu.Unlock()
			a.sat.sky, a.sat.skyAt = a.sat.sky[:0:0], at
			for _, f := range fixes {
				a.sat.sky = append(a.sat.sky, SatFix{f, at})
			}
		})
	})
}

// Satellites returns the present state.
//
// The symbols, which are many, come only for one carrier.
func (a *App) Satellites(symbols uint64) SatState {
	a.sat.mu.Lock()
	defer a.sat.mu.Unlock()
	s := SatState{Services: append([]SatService{}, a.sat.services...), Carriers: []SatCarrier{}, Aircraft: []SatAircraft{}, Notices: append([]SatNotice{}, a.sat.notices...), Iridium: []SatIridium{}, Alerts: a.sat.alerts, Bursts: a.sat.bursts, Sky: append([]SatFix{}, a.sat.sky...)}
	if !a.sat.skyAt.IsZero() {
		at := a.sat.skyAt
		s.SkyAt = &at
	}
	for _, c := range a.sat.carriers {
		x := *c
		if math.Abs(float64(x.Freq)-float64(symbols)) > 500 {
			x.Symbols = nil
		}
		s.Carriers = append(s.Carriers, x)
	}
	slices.SortFunc(s.Carriers, func(x, y SatCarrier) int { return int(int64(x.Freq) - int64(y.Freq)) })
	for _, p := range a.sat.aircraft {
		s.Aircraft = append(s.Aircraft, *p)
	}
	for _, x := range a.sat.iridium {
		s.Iridium = append(s.Iridium, *x)
	}
	slices.SortFunc(s.Iridium, func(x, y SatIridium) int { return y.Last.Compare(x.Last) })
	slices.SortFunc(s.Aircraft, func(x, y SatAircraft) int { // texts first; an order that holds still
		return cmp.Or(y.TextAt.Compare(x.TextAt), y.First.Compare(x.First), cmp.Compare(x.Hex, y.Hex))
	})
	return s
}

// RemoveRadio forgets a radio that was unplugged for good.
func (a *App) RemoveRadio(id string) error {
	r, err := a.Radios.Radio(id)
	if err != nil {
		return err
	}
	if err := a.Radios.Remove(r.ID); err != nil {
		return err
	}
	a.mu.Lock()
	own := a.settings.ADSB.Radio == r.ID
	a.mu.Unlock()
	if own {
		_, err := a.Change("adsb", []byte(`{"radio":""}`))
		return err
	}
	return nil
}

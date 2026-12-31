package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yegors/co-atc/internal/acars"
	"github.com/yegors/co-atc/internal/beacon"
	"github.com/yegors/co-atc/internal/history"
	"github.com/yegors/co-atc/internal/modes"
	"github.com/yegors/co-atc/internal/radio"
	"github.com/yegors/co-atc/internal/rds"
	"github.com/yegors/co-atc/internal/ref"
	"github.com/yegors/co-atc/internal/traffic"
	"github.com/yegors/co-atc/internal/vdl2"
)

// DataBurst is one transmission of the text link between aircraft and ground.
type DataBurst struct {
	ID      int64      `json:"id"`
	Time    time.Time  `json:"time"`
	Freq    uint64     `json:"freq"`
	Radio   string     `json:"radio"`
	Link    string     `json:"link,omitempty"` // sat: through a satellite, otherwise VDL mode 2
	Signal  float64    `json:"signal"`         // dBFS
	SNR     float64    `json:"snr"`
	Offset  float64    `json:"offset"`  // hertz off the channel
	Error   float64    `json:"error"`   // how blurred the symbols are, 0 = perfect
	Length  float64    `json:"length"`  // milliseconds
	Fixed   int        `json:"fixed"`   // octets repaired
	Symbols []int8     `json:"symbols"` // i, q, i, q ... of up to 300 symbols; 100 = 1.0
	Texts   []DataText `json:"texts"`   // empty if it could not be read
}

// DataText is one message in it.
type DataText struct {
	vdl2.Message
	// Long messages come in parts. Group is the same for all of them; Full and
	// Meaning cover everything received so far.
	Group    int64          `json:"group,omitempty"`
	Parts    int            `json:"parts,omitempty"`
	Missing  bool           `json:"missing,omitempty"` // parts are missing, or still to come
	Repeat   bool           `json:"repeat,omitempty"`  // this part was heard before
	Full     string         `json:"full,omitempty"`    // if there is more than one part
	Meaning  *acars.Meaning `json:"meaning,omitempty"`
	Hex      string         `json:"hex,omitempty"` // of the aircraft
	Callsign string         `json:"callsign,omitempty"`
	From     vdl2.Address   `json:"from"`
	To       vdl2.Address   `json:"to"`
}

// dataChannels carry the text link in most of the world: 136.650 to 136.975
// MHz. Every 25 kHz one is possible; these are in use.
var dataChannels = []uint64{136650000, 136675000, 136700000, 136725000, 136750000, 136775000, 136800000, 136825000, 136850000, 136875000, 136900000, 136925000, 136950000, 136975000}

const (
	dataCommon = 136975000 // where aircraft everywhere make first contact
	dataWidth  = 18000
	dataKept   = 1500
)

type datalog struct {
	mu   sync.Mutex
	list []DataBurst
	sat  []DataBurst // those through satellites, which would crowd out the others
	join acars.Joiner
	on   map[uint64]string // radio that covers a channel
	seen map[uint64]int    // transmissions per channel
	used map[uint64]int    // those with texts, also from before a restart
}

// wants tells the radios in the airband about the data channels. The ones in
// use are worth something, but all together less than one important voice. The
// others are only taken along if that costs nothing.
func (a *App) wants() []radio.Want {
	if !a.Settings().Datalink.Enabled {
		return nil
	}
	a.data.mu.Lock()
	defer a.data.mu.Unlock()
	out := make([]radio.Want, len(dataChannels))
	for i, f := range dataChannels {
		out[i] = radio.Want{Freq: float64(f), Width: dataWidth, Value: .05}
		if f == dataCommon || a.data.used[f] >= 3 {
			out[i].Value = 1.8
		}
	}
	return out
}

func (a *App) datalink(ctx context.Context) {
	var wg sync.WaitGroup
	for _, f := range dataChannels {
		wg.Add(1)
		go func() { defer wg.Done(); a.dataChannel(ctx, f) }()
	}
	wg.Wait()
}

func (a *App) dataChannel(ctx context.Context, freq uint64) {
	again(ctx, func() bool {
		d := vdl2.NewDemod()
		return a.receive(ctx, "", freq, vdl2.Rate, dataWidth, func(id string) {
			a.data.mu.Lock()
			a.data.on[freq] = id
			a.data.mu.Unlock()
		}, func(id string, iq []complex64, at time.Time) {
			if !a.Settings().Datalink.Enabled {
				return
			}
			d.Process(iq, func(b vdl2.Burst) { a.burst(b, freq, id, at) })
		})
	})
}

// receive hands a band to fn in pieces of 20 ms, in a goroutine of its own
// with a short queue, so that slow work costs samples here and nowhere else.
// It returns when ctx ends, or with false when fn has failed.
func (a *App) receive(ctx context.Context, only string, freq uint64, rate uint32, width float64, source func(string), fn func(id string, iq []complex64, at time.Time)) (ok bool) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type block struct {
		iq []complex64
		at time.Time
		id string
	}
	queue := make(chan block, 25)
	var mu sync.Mutex
	cur := ""
	var pend []complex64
	var began time.Time
	watch := func(source func(string), fn func([]complex64, time.Time)) {
		if only != "" {
			a.Radios.WatchOn(ctx, only, freq, rate, width, source, fn)
		} else {
			a.Radios.Watch(ctx, freq, rate, width, func() string { return "" }, source, fn)
		}
	}
	go watch(func(id string) {
		mu.Lock()
		cur = id
		mu.Unlock()
		if source != nil {
			source(id)
		}
	}, func(iq []complex64, at time.Time) {
		if len(pend) == 0 {
			pend, began = make([]complex64, 0, rate/50+uint32(len(iq))), at
		}
		pend = append(pend, iq...)
		if len(pend) < int(rate/50) {
			return
		}
		mu.Lock()
		id := cur
		mu.Unlock()
		select {
		case queue <- block{pend, began, id}:
		default:
		}
		pend = nil
	})
	for {
		select {
		case <-ctx.Done():
			return true
		case b := <-queue:
			if !a.contain(freq, func() { fn(b.id, b.iq, b.at) }) {
				return false
			}
		}
	}
}

// contain runs a decoder. What comes off the air can be anything, and a
// mistake in reading it must not take the station down.
func (a *App) contain(freq uint64, work func()) (ok bool) {
	defer func() {
		if e := recover(); e != nil {
			a.log.Error("decoder failed, starting it again", "freq", freq, "error", e, "stack", string(debug.Stack()))
			ok = false
		}
	}()
	work()
	return true
}

// again repeats a receiver that failed, with a new decoder, after a pause.
func again(ctx context.Context, run func() bool) {
	for !run() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

var reader = acars.Reader{Airport: ref.AirportName}

func (a *App) burst(b vdl2.Burst, freq uint64, id string, at time.Time) {
	frames, _ := b.Frames()
	if len(frames) == 0 && (b.Error > .19 || len(b.Points) < 12) { // pure noise has .227
		return // noise
	}
	r := func(v float64, k float64) float64 { return math.Round(v*k) / k }
	t := DataBurst{Time: at, Freq: freq, Radio: id, Signal: r(b.Signal, 10), SNR: r(b.Signal-b.Noise, 10), Offset: math.Round(b.Offset),
		Error: r(b.Error, 1000), Length: r(float64(len(b.Points))/vdl2.Baud*1000, 10), Texts: []DataText{}}
	for _, p := range b.Points[:min(300, len(b.Points))] {
		lim := func(v float64) int8 { return int8(max(-127, min(127, math.Round(v*100)))) }
		t.Symbols = append(t.Symbols, lim(real(p)), lim(imag(p)))
	}
	t.ID = a.History.NextID()
	keep := false
	for _, f := range frames {
		t.Fixed = f.Fixed
		x := DataText{Message: vdl2.Read(f), From: f.From, To: f.To}
		for _, s := range []vdl2.Address{f.From, f.To} {
			if s.Aircraft {
				x.Hex = fmt.Sprintf("%06X", s.ID)
			}
		}
		if addr, ok := traffic.ParseHex(x.Hex); ok {
			ac, _ := a.Traffic.Look(addr)
			x.Callsign = ac.Callsign
			if x.Reg == "" {
				frame, _ := ref.Lookup(addr)
				x.Reg = frame.Reg
			}
		}
		if x.Kind == "text" {
			keep = true
			a.explain(&x, t.ID, at)
		}
		t.Texts = append(t.Texts, x)
	}
	a.logData(t, keep)
}

// explain joins a text with the parts before it and says what it means.
func (a *App) explain(x *DataText, id int64, at time.Time) {
	a.data.mu.Lock()
	first, text, parts, missing, repeat := a.data.join.Add(acars.Part{Reg: x.Reg, Number: x.Number, Text: x.Text, More: x.More, Time: at}, id)
	a.data.mu.Unlock()
	x.Group, x.Parts, x.Missing, x.Repeat = first, parts, missing, repeat
	if x.Parts > 1 || x.Missing {
		x.Full = text
	}
	m := reader.Read(x.Label, text, x.Down)
	x.Meaning, x.Title = &m, m.Title
}

func (a *App) logData(t DataBurst, keep bool) {
	if keep { // the signal itself is only of interest while it is fresh
		c := t
		c.Symbols = nil
		a.History.AddDatalink(t.ID, t.Time, c)
	}
	a.data.mu.Lock()
	list := &a.data.sat
	if t.Link == "" {
		list = &a.data.list
		a.data.seen[t.Freq]++
		if len(t.Texts) > 0 {
			a.data.used[t.Freq]++
		}
	}
	*list = append(*list, t)
	if len(*list) > dataKept+200 {
		*list = slices.Clone((*list)[200:])
	}
	a.data.mu.Unlock()
	a.Publish("datalink", t)
}

// DataState is the text link as a whole.
type DataState struct {
	Enabled  bool          `json:"enabled"`
	Channels []DataChannel `json:"channels"`
	List     []DataBurst   `json:"list"` // newest first
}

type DataChannel struct {
	Freq  uint64 `json:"freq"`
	Radio string `json:"radio"` // empty: out of every radio's reach at the moment
	Heard int    `json:"heard"` // transmissions since co-atc started
}

// restoreData brings back the texts from before a restart.
func (a *App) restoreData() {
	for _, link := range []string{"vhf", "sat"} {
		list, err := a.oldData(0, 1000, "", link)
		if err != nil {
			a.log.Error("reading old texts", "error", err)
			return
		}
		slices.Reverse(list)
		if link == "sat" {
			a.data.sat = list
			continue
		}
		a.data.list = list
		for _, t := range list {
			a.data.used[t.Freq]++
		}
	}
}

func onLink(t DataBurst, link string) bool {
	return link == "" || (t.Link == "sat") == (link == "sat")
}

// oldData reads the history, newest first. One link may fill it for hours, so
// it goes on until it has enough of the other.
func (a *App) oldData(before int64, limit int, search, link string) ([]DataBurst, error) {
	out := []DataBurst{}
	limit = max(1, min(limit, 1000))
	term := search
	if term == "" && link == "sat" {
		term = `"link":"sat"`
	}
	for range 40 {
		list, err := history.Datalink[DataBurst](a.History, before, 1000, term)
		if err != nil {
			return out, err
		}
		for _, t := range list {
			if onLink(t, link) {
				if out = append(out, t); len(out) == limit {
					return out, nil
				}
			}
		}
		if len(list) < 1000 {
			break
		}
		before = list[len(list)-1].ID
	}
	return out, nil
}

// DataLog returns recent transmissions, of one aircraft if hex is given, over
// one link (vhf, sat) or all. With a search or a time to start from, it looks
// in the history of seven days, which has only transmissions with texts.
func (a *App) DataLog(hex string, before int64, limit int, search, link string) (DataState, error) {
	s := DataState{Enabled: a.Settings().Datalink.Enabled, List: []DataBurst{}}
	if before > 0 || search != "" {
		if search == "" {
			search = hex
		}
		list, err := a.oldData(before, limit, search, link)
		s.List = list
		return s, err
	}
	a.data.mu.Lock()
	defer a.data.mu.Unlock()
	for _, f := range dataChannels {
		s.Channels = append(s.Channels, DataChannel{f, a.data.on[f], a.data.seen[f]})
	}
	for _, list := range [][]DataBurst{a.data.list, a.data.sat} {
		n := 0
		for i := len(list) - 1; i >= 0 && n < limit; i-- {
			t := list[i]
			if onLink(t, link) && (hex == "" || slices.ContainsFunc(t.Texts, func(x DataText) bool { return strings.EqualFold(x.Hex, hex) })) {
				s.List = append(s.List, t)
				n++
			}
		}
	}
	slices.SortFunc(s.List, func(x, y DataBurst) int { return cmp.Compare(y.ID, x.ID) })
	s.List = s.List[:max(0, min(len(s.List), limit))]
	return s, nil
}

// Heard is one 1090 MHz message in the raw feed.
type Heard struct {
	ID    int64    `json:"id"` // counts up from 1 for each client
	Time  int64    `json:"t"`  // milliseconds since 1970
	Hex   string   `json:"hex"`
	DF    int      `json:"df"`
	TC    int      `json:"tc,omitempty"`
	Topic string   `json:"topic"`
	Value string   `json:"v"`
	RSSI  float64  `json:"rssi"`
	Fixed int      `json:"fix,omitempty"` // repaired bits
	Data  string   `json:"data"`
	Lat   *float64 `json:"lat,omitempty"` // where the message puts the aircraft
	Lon   *float64 `json:"lon,omitempty"`
}

// Anatomy is one of these messages with the signal it was made of.
type Anatomy struct {
	Heard
	Wave  []uint8      `json:"wave,omitempty"` // strength at 2.4 million values a second; 255 = strongest
	Lead  float64      `json:"lead"`           // values before the first pulse
	Parts []modes.Part `json:"parts"`
}

// HeardKept is how many messages a client can ask details of: the last ones.
const HeardKept = 16384

// Feed streams every 1090 MHz message, four times a second, until ctx ends.
// Numbers sent on open are answered with an Anatomy.
func (a *App) Feed(ctx context.Context, addr uint32, open <-chan int64, list func([]Heard), detail func(Anatomy)) {
	in, stop := a.ADSB.Samples(addr, 2048)
	defer stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	type kept struct {
		Heard
		frame modes.Frame
		wave  []uint8
	}
	ring := make([]kept, 0, 1024)
	at := func(id int64) *kept { return &ring[(id-1)%HeardKept] }
	next := int64(1)
	var out []Heard
	for {
		select {
		case <-ctx.Done():
			return
		case s := <-in:
			m := modes.Decode(s.Frame)
			h := Heard{ID: next, Time: s.Time.UnixMilli(), Hex: fmt.Sprintf("%06X", s.Addr), DF: m.DF, TC: m.TypeCode, Topic: modes.Topic(m), Value: modes.Brief(m),
				RSSI: math.Round(s.Signal*10) / 10, Fixed: s.Fixed, Data: fmt.Sprintf("%X", s.Data)}
			next++
			if m.CPR != nil {
				// Only if this message was accepted: an older place is not its own.
				if ac, ok := a.Traffic.Look(s.Addr); ok && s.Time.Sub(ac.PosAt).Abs() < 500*time.Millisecond {
					h.Lat, h.Lon = ac.Lat, ac.Lon
				}
			}
			top := float32(0)
			for _, v := range s.Wave {
				top = max(top, v)
			}
			k := kept{h, s.Frame, make([]uint8, len(s.Wave))}
			k.frame.Data = slices.Clone(s.Data)
			for i, v := range s.Wave {
				k.wave[i] = uint8(v / (top + 1e-9) * 255)
			}
			if len(ring) < HeardKept {
				ring = append(ring, k)
			} else {
				*at(h.ID) = k
			}
			out = append(out, h)
		case id := <-open:
			if id > 0 && id < next && next-id <= HeardKept {
				k := at(id)
				detail(Anatomy{Heard: k.Heard, Wave: k.wave, Lead: 5, Parts: modes.Explain(k.frame)})
			}
		case <-tick.C:
			if len(out) > 0 {
				list(out)
				out = nil
			}
		}
	}
}

// Decode turns a signal into its meaning for as long as ctx lives. kind is
// beacon or fm. emit gets beacon.Reading or rds.Station. With a radio named,
// only what that one receives counts.
func (a *App) Decode(ctx context.Context, kind, only string, freq uint64, emit func(any)) error {
	switch kind {
	case "beacon":
		if freq < 108e6 || freq > 118e6 {
			return errors.New("beacons are between 108 and 118 MHz")
		}
		again(ctx, func() bool {
			d := beacon.New()
			return a.receive(ctx, only, freq, beacon.Rate, 24000, nil, func(_ string, iq []complex64, _ time.Time) {
				d.Process(iq, func(r beacon.Reading) { emit(r) })
			})
		})
	case "fm":
		if freq < 64e6 || freq > 108e6 {
			return errors.New("broadcast stations are between 64 and 108 MHz")
		}
		again(ctx, func() bool {
			d := rds.New()
			return a.receive(ctx, only, freq, rds.Rate, 200000, nil, func(_ string, iq []complex64, _ time.Time) {
				d.Process(iq, func(s rds.Station) { emit(s) })
			})
		})
	default:
		return errors.New("kind must be beacon or fm")
	}
	return nil
}

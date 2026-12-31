// Package core connects the radios with everything that uses what they
// receive. Parts communicate only through this package.
package core

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yegors/co-atc/internal/adsb"
	"github.com/yegors/co-atc/internal/atc"
	"github.com/yegors/co-atc/internal/cloud"
	"github.com/yegors/co-atc/internal/comms"
	"github.com/yegors/co-atc/internal/history"
	"github.com/yegors/co-atc/internal/modes"
	"github.com/yegors/co-atc/internal/radio"
	"github.com/yegors/co-atc/internal/ref"
	"github.com/yegors/co-atc/internal/store"
	"github.com/yegors/co-atc/internal/traffic"
	"github.com/yegors/co-atc/internal/weather"
)

// surroundings is how far airports and navaids are loaded for, in nm.
const surroundings = 150

type App struct {
	Radios   *radio.Manager
	Traffic  *traffic.Tracker
	ADSB     *adsb.Receiver
	Messages *adsb.Log       // the last 24 hours as received
	Recorder *radio.Recorder // set by Start
	Comms    *comms.Log
	History  *history.Store
	Weather  *weather.Service

	// Publish sends an event to everyone who is watching live.
	Publish func(kind string, data any)

	log   *slog.Logger
	store *store.Store
	dir   string
	wg    sync.WaitGroup

	mu          sync.Mutex
	settings    Settings
	area        ref.Area
	outages     map[int][]ref.Outage // by place in area.Navaids
	noticesAt   time.Time
	logic       *atc.Logic
	runways     []atc.RunwayUse
	speechError string
	internet    bool // aircraft currently come from the internet
	started     time.Time
	data        datalog
	sat         satlog
}

// Open prepares everything stored in dir. Nothing runs until Start.
func Open(dir string, log *slog.Logger) (*App, error) {
	st, err := store.Open(filepath.Join(dir, "co-atc.db"))
	if err != nil {
		return nil, err
	}
	hist, err := history.Open(filepath.Join(dir, "history.db"), log)
	if err != nil {
		st.Close()
		return nil, err
	}
	a := &App{log: log, store: st, dir: dir, History: hist, Traffic: traffic.New(traffic.Station{}), Weather: weather.New(log),
		Publish: func(string, any) {}, runways: []atc.RunwayUse{}, started: time.Now()}
	a.Radios = radio.NewManager(st, log)
	a.ADSB = adsb.New(a.Radios, log)
	a.Messages = adsb.NewLog(filepath.Join(dir, "messages"), log)
	a.Comms = comms.New(a.Radios, log)
	if err := a.loadSettings(); err != nil {
		a.Close()
		return nil, err
	}
	if a.settings.Station.Airport != "" {
		if err := a.useStation(a.settings.Station); err != nil {
			log.Error("station", "error", err)
		}
	}
	a.data.on, a.data.seen, a.data.used = map[uint64]string{}, map[uint64]int{}, map[uint64]int{}
	a.restoreData()
	a.restoreNotices()
	a.connect()
	return a, nil
}

func (a *App) connect() {
	a.Radios.Wants = a.wants
	a.Traffic.OnPoint = a.History.AddPoint
	a.ADSB.Prefer = func() string { a.mu.Lock(); defer a.mu.Unlock(); return a.settings.ADSB.Radio }
	a.ADSB.Handle = func(f modes.Frame, source string) {
		a.Traffic.Handle(f, source)
		a.Messages.Add(f)
	}
	a.Weather.Airport = func() string {
		a.mu.Lock()
		defer a.mu.Unlock()
		if !a.settings.Weather.Enabled {
			return ""
		}
		return a.area.Home.Ident
	}
	a.Weather.Updated = func(r weather.Report) { a.Publish("weather", r); a.notices(r) }
	a.Comms.NextID = a.History.NextID
	a.Comms.Changed = func(t history.Transmission) {
		if t.State != "pending" {
			a.History.AddTransmission(t)
		}
		a.Publish("transmission", t)
	}
	a.Comms.Wanted = func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.settings.Speech.Enabled && a.speechError == ""
	}
	a.Comms.Words = func(text string) (w comms.Words) {
		if text == "" {
			return
		}
		for _, n := range atc.Named(text, a.Traffic.All()) {
			w.Named = append(w.Named, comms.Mention{Hex: n.Hex, Callsign: n.Callsign, First: n.First, Last: n.Last, Number: n.Number})
		}
		w.Calls, w.Order = atc.CallsStation(text), atc.GivesOrder(text)
		w.Other = len(w.Named) == 0 && atc.CallsSomebody(text)
		return
	}
	a.Comms.Shift = a.doppler
	a.Comms.Before = func() []history.Transmission {
		list, err := a.History.Transmissions(0, 1500, "")
		if err != nil {
			a.log.Warn("last transmissions", "error", err)
		}
		return list
	}
	a.Comms.Transcribe = a.transcribe
}

// Start runs everything until ctx ends; then call Close.
func (a *App) Start(ctx context.Context) error {
	if err := a.Radios.Start(ctx); err != nil {
		return err
	}
	var err error
	if a.Recorder, err = radio.NewRecorder(ctx, a.Radios, filepath.Join(a.dir, "recordings"), func() int64 {
		a.mu.Lock()
		defer a.mu.Unlock()
		return int64(a.settings.Recordings.MaxGB * 1e9)
	}, a.log); err != nil {
		return err
	}
	if p := a.settings.ADSB.BeastPort; p != 0 {
		if err := a.ADSB.ServeBeast(ctx, p); err != nil {
			a.log.Warn("Beast output is off", "error", err) // another decoder may be running
		}
	}
	for _, run := range []func(context.Context){a.ADSB.Run, a.Messages.Run, a.Comms.Run, a.History.Run, a.Weather.Run, a.borrow, a.think, a.stream, a.datalink, a.satellites} {
		a.wg.Add(1)
		go func() { defer a.wg.Done(); run(ctx) }()
	}
	return nil
}

// Close waits for all parts to stop, then saves what is left.
func (a *App) Close() {
	a.Radios.Wait()
	a.wg.Wait()
	if a.Recorder != nil {
		a.Recorder.Wait()
	}
	for _, ac := range a.Traffic.All() {
		a.History.AddFlight(ac)
	}
	if err := a.History.Close(); err != nil {
		a.log.Error("closing history", "error", err)
	}
	_ = a.store.Close()
}

func (a *App) useStation(s Station) error {
	area, err := ref.Around(s.Airport, surroundings)
	if err != nil {
		return err
	}
	at := traffic.Station{Lat: area.Home.Lat, Lon: area.Home.Lon}
	if s.Lat != nil {
		at = traffic.Station{Lat: *s.Lat, Lon: *s.Lon}
	}
	a.Traffic.SetStation(at)
	logic := atc.NewLogic(area.Home)
	a.mu.Lock()
	same := a.logic == nil // not a move to another airport
	a.mu.Unlock()
	if past, err := a.History.Events(0, 200, ""); err == nil && same {
		logic.Recall(past)
	}
	a.mu.Lock()
	a.outages, a.noticesAt = nil, time.Time{}
	a.area, a.logic, a.runways = area, logic, logic.Runways(time.Now())
	a.mu.Unlock()
	return nil
}

// Area returns the airport and its surroundings.
func (a *App) Area() ref.Area {
	a.mu.Lock()
	defer a.mu.Unlock()
	area := a.area
	area.NOTAMsAt = a.noticesAt
	if len(a.outages) > 0 {
		area.Navaids = slices.Clone(area.Navaids)
		now := time.Now()
		for i, list := range a.outages {
			list = slices.Clone(list)
			for k := range list {
				o := &list[k]
				o.Active = !now.Before(o.From) && (o.Permanent || o.Estimated || o.To.IsZero() || now.Before(o.To))
			}
			area.Navaids[i].Outages = list
		}
	}
	return area
}

// notices marks the navaids that new notices declare out of service.
func (a *App) notices(r weather.Report) {
	a.mu.Lock()
	if r.Airport != a.area.Home.Ident || r.NOTAMsAt.Equal(a.noticesAt) {
		a.mu.Unlock()
		return
	}
	a.outages, a.noticesAt = weather.Outages(r.NOTAMs, a.area.Navaids, time.Now()), r.NOTAMsAt
	a.mu.Unlock()
	a.Publish("area", a.Area())
}

// think runs the ATC logic once a second.
func (a *App) think(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	last := map[string]traffic.Aircraft{}
	for {
		var now time.Time
		select {
		case <-ctx.Done():
			return
		case now = <-tick.C:
		}
		a.Traffic.Expire(now)
		list := a.Traffic.All()
		here := make(map[string]traffic.Aircraft, len(list))
		for _, ac := range list {
			here[ac.Hex] = ac
			delete(last, ac.Hex)
		}
		for _, ac := range last { // left since the previous round
			a.History.AddFlight(ac)
		}
		last = here

		a.mu.Lock()
		logic := a.logic
		if logic == nil {
			a.mu.Unlock()
			continue
		}
		if q := a.pressure(list); q > 0 {
			logic.SetQNH(q)
		}
		results, events := logic.Update(list, now)
		runways := logic.Runways(now)
		changed := !slices.Equal(names(runways), names(a.runways))
		a.runways = runways
		a.mu.Unlock()

		for _, r := range results {
			a.Traffic.SetPhase(r.Hex, r.Phase, r.Runway, r.Since)
		}
		for _, e := range events {
			e.ID = a.History.NextID()
			a.History.AddEvent(e)
			a.Publish("event", e)
		}
		if changed {
			a.Publish("runways", runways)
		}
	}
}

func names(u []atc.RunwayUse) (out []string) {
	for _, r := range u {
		out = append(out, r.Runway)
	}
	return
}

// pressure prefers the airport's own report; without one, the setting most
// low aircraft nearby have dialled in is used.
func (a *App) pressure(list []traffic.Aircraft) float64 {
	if w := a.Weather.Report(); w.QNH != nil && time.Since(w.Observed) < 3*time.Hour {
		return *w.QNH
	}
	var q []float64
	for _, ac := range list {
		if ac.QNH != nil && ac.Alt != nil && *ac.Alt < 10000 && ac.Distance != nil && *ac.Distance < 40 && math.Abs(*ac.QNH-1013.25) > .5 {
			q = append(q, *ac.QNH)
		}
	}
	if len(q) < 3 {
		return 0
	}
	slices.Sort(q)
	return q[len(q)/2]
}

// Picture is a set of changes to the aircraft in view.
type Picture struct {
	Full    bool               `json:"full,omitempty"` // replaces everything known
	Changed []traffic.Aircraft `json:"changed"`
	Gone    []string           `json:"gone,omitempty"`
}

// stream publishes changes to the picture ten times a second.
func (a *App) stream(ctx context.Context) {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	status := time.NewTicker(2 * time.Second)
	defer status.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if changed, gone := a.Traffic.Changes(); len(changed)+len(gone) > 0 {
				a.Publish("aircraft", Picture{Changed: changed, Gone: gone})
			}
		case <-status.C:
			a.Publish("status", a.Status())
		}
	}
}

// Status is a short summary of how co-atc is doing.
type Status struct {
	Now         time.Time       `json:"now"` // lets clients correct their clocks
	Started     time.Time       `json:"started"`
	Aircraft    int             `json:"aircraft"`
	Positions   int             `json:"positions"`
	RangeNM     float64         `json:"range_nm"` // farthest aircraft now
	ADSB        adsb.Status     `json:"adsb"`
	Runways     []atc.RunwayUse `json:"runways"`
	Internet    bool            `json:"internet"` // aircraft come from the internet, not from a radio
	SpeechError string          `json:"speech_error,omitempty"`
	OldKey      bool            `json:"old_key"` // an API key can be imported
}

func (a *App) Status() Status {
	s := Status{Now: time.Now(), Started: a.started, ADSB: a.ADSB.Status()}
	for _, ac := range a.Traffic.All() {
		s.Aircraft++
		if ac.Distance != nil && time.Since(ac.PosAt) < time.Minute {
			s.Positions++
			s.RangeNM = math.Max(s.RangeNM, math.Round(*ac.Distance))
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s.Runways, s.SpeechError, s.Internet = a.runways, a.speechError, a.internet
	if a.settings.Speech.Key == "" {
		_, err := os.Stat(a.oldConfig())
		s.OldKey = err == nil
	}
	return s
}

func (a *App) transcribe(ctx context.Context, t history.Transmission, wav []byte) (string, error) {
	a.mu.Lock()
	s, area := a.settings.Speech, a.area
	a.mu.Unlock()
	p := comms.Speech{URL: s.URL, Key: s.Key, Model: s.Model, Language: s.Language, Prompt: s.Prompt + a.vocabulary(area, t)}
	text, err := p.Transcribe(ctx, wav)
	if errors.Is(err, comms.ErrRejected) {
		// Stop until someone corrects the settings.
		a.mu.Lock()
		a.speechError = err.Error()
		a.mu.Unlock()
	}
	return text, err
}

// doppler tells by how many hertz the motion of an aircraft moves its carrier,
// as it arrives here.
func (a *App) doppler(hex string, freq uint64) (float64, bool) {
	addr, _ := traffic.ParseHex(hex)
	ac, ok := a.Traffic.Look(addr)
	if !ok || ac.Distance == nil || ac.Bearing == nil || time.Since(ac.PosAt) > 20*time.Second {
		return 0, false
	}
	if ac.OnGround != nil && *ac.OnGround && ac.GS != nil && *ac.GS < 40 {
		return 0, true
	}
	if ac.GS == nil || ac.Track == nil {
		return 0, false
	}
	up := 0.0 // height in nautical miles
	if ac.Alt != nil {
		up = float64(*ac.Alt) / 6076
	}
	slant := math.Hypot(*ac.Distance, up)
	if slant < .5 {
		return 0, false
	}
	away := *ac.GS * math.Cos((*ac.Track-*ac.Bearing)*math.Pi/180) * *ac.Distance / slant
	if ac.VRate != nil {
		away += float64(*ac.VRate) * 60 / 6076 * up / slant
	}
	return -away * 1852 / 3600 / 299792458 * float64(freq), true
}

// vocabulary gives the names likely to be heard now. Flight numbers are left
// out on purpose: a recogniser tends to repeat what it was told, and a wrong
// callsign is worse than an unclear one.
func (a *App) vocabulary(area ref.Area, t history.Transmission) string {
	if area.Home.Ident == "" {
		return ""
	}
	var rwy, lines []string
	for _, r := range area.Home.Runways {
		rwy = append(rwy, r.Name)
	}
	for _, ac := range a.Traffic.All() {
		if l, ok := ref.AirlineOf(ac.Callsign); ok && l.Radio != "" && !slices.Contains(lines, l.Radio) && len(lines) < 40 {
			lines = append(lines, l.Radio)
		}
	}
	return " Frequency: " + area.Home.Name + " " + t.Name + ". Runways: " + strings.Join(rwy, ", ") + ". Airlines: " + strings.Join(lines, ", ") + "."
}

// borrow supplies aircraft from the internet, if allowed, for as long as no
// radio receives them. The two are never mixed.
func (a *App) borrow(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		a.mu.Lock()
		home, was := a.area.Home, a.internet
		use := a.settings.ADSB.Internet && home.Ident != "" && a.ADSB.Status().Radio == ""
		a.internet = use
		a.mu.Unlock()
		if use != was {
			a.Traffic.Clear()
		}
		if !use {
			continue
		}
		list, err := cloud.Aircraft(ctx, home.Lat, home.Lon, 100)
		if err != nil {
			a.log.Warn("internet aircraft data", "error", err)
			continue
		}
		for _, r := range list {
			a.Traffic.Observe(r)
		}
	}
}

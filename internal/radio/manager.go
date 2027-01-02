package radio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/yegors/co-atc/internal/dsp"
	"github.com/yegors/co-atc/internal/sdr"
	"github.com/yegors/co-atc/internal/store"
)

const (
	kindRadio    = "radio"
	kindReceiver = "receiver"
)

var ErrNotFound = errors.New("not found")

// Manager finds radios, runs them and assigns receivers to them.
type Manager struct {
	log   *slog.Logger
	store *store.Store
	ctx   context.Context
	wg    sync.WaitGroup

	mu        sync.Mutex
	radios    map[string]*Radio
	receivers map[int]*Receiver
	nextID    int
	planning  sync.Mutex

	// OnReceiver is called when a receiver opens, closes or changes source.
	OnReceiver func(ReceiverStatus)
	// Wants lists what else is worth receiving, for radios locked to the airband.
	Wants    func() []Want
	ears     ears
	moveKey  string    // the move being considered
	settled  uint64    // the situation in which no radio had to move
	lookedAt time.Time // when places were last searched for
	unheard  uint64    // what nobody could hear then
	moveAge  int       // seconds
	movedAt  time.Time
	team     string // the radios that may be moved
}

func NewManager(st *store.Store, log *slog.Logger) *Manager {
	return &Manager{log: log, store: st, radios: map[string]*Radio{}, receivers: map[int]*Receiver{}, nextID: 1, ears: ears{list: map[uint64]*ear{}}, OnReceiver: func(ReceiverStatus) {}}
}

// Start loads saved settings and runs until ctx ends. Wait blocks until every
// radio has been released.
func (m *Manager) Start(ctx context.Context) error {
	m.ctx = ctx
	if err := m.store.Each(kindRadio, func(id string, raw []byte) error {
		var c Config
		if err := json.Unmarshal(raw, &c); err != nil {
			return err
		}
		m.adopt(sdr.Info{ID: id, Name: id}, &c)
		return nil
	}); err != nil {
		return err
	}
	if err := m.store.Each(kindReceiver, func(id string, raw []byte) error {
		var c ReceiverConfig
		if err := json.Unmarshal(raw, &c); err != nil {
			return err
		}
		m.receivers[c.ID] = newReceiver(c, func(s ReceiverStatus) { m.OnReceiver(s) })
		m.nextID = max(m.nextID, c.ID+1)
		return nil
	}); err != nil {
		return err
	}
	if err := m.store.Each(kindEars, func(id string, raw []byte) error {
		var x ear
		f, err := strconv.ParseUint(id, 10, 64)
		if err == nil && json.Unmarshal(raw, &x) == nil && x.Gain != nil && x.Count != nil {
			m.ears.list[f] = &x
		}
		return nil
	}); err != nil {
		return err
	}
	m.wg.Add(1)
	go func() { // compare the radios whenever somebody speaks
		defer m.wg.Done()
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			for _, rx := range m.allReceivers() {
				if s := rx.Status(); s.Open && len(s.Antennas) > 1 {
					m.ears.learn(m.store, s.Freq, s.Antennas)
				}
			}
		}
	}()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for i := 0; ; i++ {
			if i%5 == 0 {
				m.discover()
			}
			m.housekeeping()
			m.plan()
			m.arrange()
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return nil
}

func (m *Manager) Wait() { m.wg.Wait() }

func (m *Manager) discover() {
	list, err := sdr.List()
	if err != nil {
		m.log.Error("listing radios", "error", err)
		return
	}
	here := map[string]bool{}
	for _, in := range list {
		here[in.ID] = true
		m.adopt(in, nil)
	}
	for _, r := range m.allRadios() {
		r.mu.Lock()
		r.connected = here[r.ID]
		r.mu.Unlock()
	}
}

func (m *Manager) adopt(in sdr.Info, cfg *Config) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.radios[in.ID]; ok {
		r.mu.Lock()
		if r.health.State != "running" {
			r.info = in
		}
		r.mu.Unlock()
		return
	}
	if cfg == nil {
		// New hardware waits until someone enables it: another program may
		// be using it.
		cfg = &Config{Freq: 100e6, Rate: 2400000, Label: in.Name}
		m.log.Info("found radio", "id", in.ID, "port", in.Port)
	}
	r := newRadio(in, *cfg, m.log)
	r.life, r.end = context.WithCancel(m.ctx)
	m.radios[in.ID] = r
	m.wg.Add(2)
	go func() { defer m.wg.Done(); r.run(r.life) }()
	go func() { defer m.wg.Done(); m.serveRTLTCP(r) }()
}

func (m *Manager) housekeeping() {
	for _, r := range m.allRadios() {
		r.mu.Lock()
		if r.saved != nil && !r.hold.active() {
			back := *r.saved
			r.saved, r.hold = nil, Reservation{}
			if err := r.adopt(back); err != nil {
				r.log.Error("restoring radio after reservation", "error", err)
			}
		}
		var learned *Config
		if now := r.model(); now != r.cfg.Model && r.connected {
			r.cfg.Model = now
			keep := r.cfg
			if r.saved != nil {
				r.saved.Model = now
				keep = *r.saved
			}
			keep.Gains = maps.Clone(keep.Gains)
			learned = &keep
		}
		r.mu.Unlock()
		if learned != nil {
			if err := m.store.Put(kindRadio, r.ID, learned); err != nil {
				r.log.Error("saving the model", "error", err)
			}
		}
	}
	m.mu.Lock()
	var gone []*Receiver
	for id, rx := range m.receivers {
		if rx.abandoned() {
			delete(m.receivers, id)
			gone = append(gone, rx)
		}
	}
	m.mu.Unlock()
	for _, rx := range gone {
		rx.attach(nil)
	}
}

// plan gives every receiver a radio whose window covers it. A receiver stays
// where it is if it can, otherwise the narrowest suitable radio wins, which
// leaves wide ones free. The edge of a window serves only if no radio has the
// channel in the clean part of its own.
func (m *Manager) plan() {
	m.planning.Lock()
	defer m.planning.Unlock()
	radios := m.allRadios()
	for _, rx := range m.allReceivers() {
		rx.mu.Lock()
		cfg, cur := rx.cfg, rx.radio
		rx.mu.Unlock()
		freq, width := float64(cfg.Freq), cfg.Mode.Span(cfg.Width)
		var best *Radio
		clean := false
		for _, r := range radios {
			if cfg.Radio != "" && cfg.Radio != r.ID || !r.Covers(freq, width) {
				continue
			}
			c := r.Clean(freq, width)
			if best == nil || c && !clean || c == clean && best != cur && (r == cur || r.Status().Rate < best.Status().Rate) {
				best, clean = r, c
			}
		}
		if best != cur {
			rx.attach(best)
			m.OnReceiver(rx.Status())
		}
		var others []*Radio
		for _, r := range radios {
			if best != nil && r != best && cfg.Radio == "" && cfg.Mode == dsp.AM && r.Clean(freq, width) {
				others = append(others, r)
			}
		}
		rx.support(others)
	}
}

func (m *Manager) allRadios() []*Radio {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Radio, 0, len(m.radios))
	for _, r := range m.radios {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (m *Manager) allReceivers() []*Receiver {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]int, 0, len(m.receivers))
	for id := range m.receivers {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	out := make([]*Receiver, len(ids))
	for i, id := range ids {
		out[i] = m.receivers[id]
	}
	return out
}

// Radios returns the state of every known radio.
func (m *Manager) Radios() []Status {
	out := []Status{}
	for _, r := range m.allRadios() {
		out = append(out, r.Status())
	}
	return out
}

// Radio finds a radio by id, or by driver name if that is unambiguous.
func (m *Manager) Radio(id string) (*Radio, error) {
	var match *Radio
	for _, r := range m.allRadios() {
		if r.ID == id {
			return r, nil
		}
		if r.Status().Driver == id {
			if match != nil {
				return nil, fmt.Errorf("more than one %s radio; use the full id", id)
			}
			match = r
		}
	}
	if match == nil {
		return nil, ErrNotFound
	}
	return match, nil
}

// Tune changes a radio's settings. Changes made under a reservation are
// temporary and are not saved.
func (m *Manager) Tune(id string, c Change) (Status, error) {
	r, err := m.Radio(id)
	if err != nil {
		return Status{}, err
	}
	if err := m.fits(c); err != nil {
		return Status{}, err
	}
	cfg, err := r.apply(c)
	if err != nil {
		return Status{}, err
	}
	r.mu.Lock()
	temporary := r.saved != nil
	if temporary { // names and ports are not part of the borrowed state
		r.saved.Label, r.saved.Antenna, r.saved.Chain, r.saved.Notes, r.saved.TCPPort, r.saved.VFO = cfg.Label, cfg.Antenna, cfg.Chain, cfg.Notes, cfg.TCPPort, cfg.VFO
		cfg = *r.saved
	}
	r.mu.Unlock()
	if err := m.store.Put(kindRadio, r.ID, cfg); err != nil {
		return Status{}, err
	}
	m.plan()
	return r.Status(), nil
}

// Remove forgets a radio that is no longer connected, with its settings. It
// comes back as a new one if it is ever plugged in again.
func (m *Manager) Remove(id string) error {
	r, err := m.Radio(id)
	if err != nil {
		return err
	}
	list, err := sdr.List()
	if err != nil {
		return err
	}
	for _, in := range list {
		if in.ID == r.ID {
			return errors.New("this radio is still connected. Unplug it first, or turn it off")
		}
	}
	if s := r.Status(); s.Reservation != nil {
		return &ReservedError{*s.Reservation}
	}
	if err := m.store.Delete(kindRadio, r.ID); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.radios, r.ID)
	m.mu.Unlock()
	r.end()
	for _, rx := range m.allReceivers() { // channels tied to it may use any other
		if c := rx.Status().ReceiverConfig; c.Radio == r.ID {
			c.Radio = ""
			if _, err := m.SaveReceiver(c); err != nil {
				return err
			}
		}
	}
	m.plan()
	m.log.Info("removed radio", "id", r.ID)
	return nil
}

// Reserve holds a radio's tuning for one client. When it ends the radio
// returns to how it was.
func (m *Manager) Reserve(id, who string, d time.Duration) (Status, error) {
	r, err := m.Radio(id)
	if err != nil {
		return Status{}, err
	}
	if who == "" {
		return Status{}, errors.New("who is required")
	}
	if d <= 0 || d > 24*time.Hour {
		return Status{}, errors.New("duration must be between 1 second and 24 hours")
	}
	r.mu.Lock()
	if r.hold.active() && r.hold.Who != who {
		h := r.hold
		r.mu.Unlock()
		return Status{}, &ReservedError{h}
	}
	if r.saved == nil {
		c := r.cfg
		r.saved = &c
	}
	r.hold = Reservation{Who: who, Until: time.Now().Add(d)}
	r.mu.Unlock()
	return r.Status(), nil
}

// Release ends a reservation early. Only its holder may.
func (m *Manager) Release(id, who string) (Status, error) {
	r, err := m.Radio(id)
	if err != nil {
		return Status{}, err
	}
	r.mu.Lock()
	if r.hold.active() && r.hold.Who != who {
		h := r.hold
		r.mu.Unlock()
		return Status{}, &ReservedError{h}
	}
	r.hold = Reservation{}
	r.mu.Unlock()
	m.housekeeping()
	m.plan()
	return r.Status(), nil
}

// WatchSpectrum subscribes to a radio's display frames.
func (m *Manager) WatchSpectrum(id string) (*View, error) {
	r, err := m.Radio(id)
	if err != nil {
		return nil, err
	}
	return r.viewer.subscribe(), nil
}

// Receivers returns the state of every receiver.
func (m *Manager) Receivers() []ReceiverStatus {
	out := []ReceiverStatus{}
	for _, r := range m.allReceivers() {
		out = append(out, r.Status())
	}
	return out
}

func (m *Manager) Receiver(id int) (*Receiver, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rx, ok := m.receivers[id]; ok {
		return rx, nil
	}
	return nil, ErrNotFound
}

// SaveReceiver creates (ID 0) or replaces a receiver.
func (m *Manager) SaveReceiver(c ReceiverConfig) (ReceiverStatus, error) {
	if c.Mode == "" {
		c.Mode = dsp.AM
	}
	if !c.Mode.Valid() {
		return ReceiverStatus{}, fmt.Errorf("unknown mode %q", c.Mode)
	}
	if c.Freq < 1e6 || c.Freq > 6e9 {
		return ReceiverStatus{}, errors.New("freq must be in hertz, between 1 MHz and 6 GHz")
	}
	if math.IsNaN(c.Squelch) || c.Squelch < 0 && c.Squelch != dsp.Auto || c.Squelch > 60 {
		return ReceiverStatus{}, errors.New("squelch must be 0-60 dB, or -1 for automatic")
	}
	if _, ok := amounts[c.Clean]; !ok {
		return ReceiverStatus{}, errors.New("clean must be off, light, normal or strong")
	}
	if c.Name == "" {
		c.Name = strconv.FormatFloat(float64(c.Freq)/1e6, 'f', 3, 64)
	}
	if c.Width != 0 {
		c.Width = c.Mode.Width(c.Width)
	}
	m.mu.Lock()
	old := m.receivers[c.ID]
	if c.ID != 0 && old == nil {
		m.mu.Unlock()
		return ReceiverStatus{}, ErrNotFound
	}
	if c.ID == 0 {
		c.ID = m.nextID
		m.nextID++
	}
	var rx *Receiver
	if old != nil {
		rx = old
	} else {
		rx = newReceiver(c, func(s ReceiverStatus) { m.OnReceiver(s) })
		m.receivers[c.ID] = rx
	}
	m.mu.Unlock()
	if old != nil && !old.retune(c) { // keep listeners; rebuild the signal path
		m.planning.Lock()
		old.attach(nil)
		old.mu.Lock()
		old.cfg = c
		old.mu.Unlock()
		m.planning.Unlock()
	}
	if !c.Temp {
		if err := m.store.Put(kindReceiver, fmt.Sprintf("%06d", c.ID), c); err != nil {
			return ReceiverStatus{}, err
		}
	}
	m.plan()
	return rx.Status(), nil
}

func (m *Manager) DeleteReceiver(id int) error {
	m.mu.Lock()
	rx, ok := m.receivers[id]
	delete(m.receivers, id)
	m.mu.Unlock()
	if !ok {
		return ErrNotFound
	}
	m.planning.Lock()
	rx.attach(nil)
	m.planning.Unlock()
	return m.store.Delete(kindReceiver, fmt.Sprintf("%06d", id))
}

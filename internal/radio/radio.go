// Package radio runs the connected SDRs and everything fed directly by their
// samples: voice receivers, spectrum displays and raw IQ streams.
//
// A radio covers a window of spectrum. Consumers ask for a frequency, not a
// radio setting, and are served whenever some radio's window contains it. Any
// number of consumers share one radio without affecting each other.
package radio

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/yegors/co-atc/internal/dsp"
	"github.com/yegors/co-atc/internal/sdr"
)

// Config is the saved setup of one radio.
type Config struct {
	Enabled bool           `json:"enabled"`
	Freq    uint64         `json:"freq"`
	Rate    uint32         `json:"rate"`
	Gains   map[string]int `json:"gains"`
	PPM     float64        `json:"ppm"` // clock error: positive if signals appear too high
	Label   string         `json:"label"`
	Antenna string         `json:"antenna"`         // name of the Gear it is connected to
	Chain   []string       `json:"chain,omitempty"` // names of the Gear between them, from the antenna on
	Notes   string         `json:"notes,omitempty"` // whatever people want to remember
	Model   string         `json:"model,omitempty"` // as last recognized
	TCPPort int            `json:"tcp_port"`        // rtl_tcp compatible server, 0 = off
	VFO     *VFO           `json:"vfo,omitempty"`
	BiasTee bool           `json:"bias_tee"` // power on the antenna line, for an amplifier up there
	Auto    bool           `json:"auto"`     // locked to the airband: co-atc chooses the frequency within it
	Stay    bool           `json:"stay"`     // with Auto: it stays where it is, and the others are placed around it
}

// VFO is how a radio was last used for listening. Each radio remembers its
// own, so switching between them changes nothing.
type VFO struct {
	Freq    uint64   `json:"freq"`
	Mode    dsp.Mode `json:"mode"`
	Width   float64  `json:"width"` // 0 = usual for the mode
	Squelch float64  `json:"squelch"`
	Step    uint32   `json:"step"` // hertz per click of the dial
}

// Health describes how the radio is doing right now.
type Health struct {
	State       string      `json:"state"` // off, missing, starting, running, error
	Error       string      `json:"error,omitempty"`
	Since       time.Time   `json:"since"`
	ActualRate  float64     `json:"actual_rate"`
	LostSamples uint64      `json:"lost_samples"`    // dropped inside this computer
	Missing     float64     `json:"missing"`         // fraction the radio never delivered, last 10 s
	Skipped     uint64      `json:"skipped_samples"` // never delivered by the radio, found by timing
	Overruns    int         `json:"overruns"`        // per second, counted by the radio: USB fetched its samples too late
	Restarts    int         `json:"restarts"`
	Level       float64     `json:"level"`                // dBFS
	Clipping    float64     `json:"clipping"`             // fraction of samples at full scale
	Load        float64     `json:"load"`                 // fraction of one CPU core
	Broadcasts  []Broadcast `json:"broadcasts,omitempty"` // stations on medium wave that get into everything
	GainCut     int         `json:"gain_cut"`             // percent of the gain held back because signals were too strong
}

// Radio owns one SDR.
type Radio struct {
	ID  string
	log *slog.Logger

	mu                  sync.Mutex // guards the fields below and all device setters
	info                sdr.Info
	caps                sdr.Caps
	cfg                 Config
	dev                 sdr.Device
	overruns            uint32 // the radio's count when last asked
	cut, quiet, cutWait int    // overload protection, see tameGain
	health              Health
	restart             context.CancelFunc // ends the current stream so settings apply
	hold                Reservation
	saved               *Config         // what to return to when the reservation ends
	connected           bool            // seen on USB when last looked
	life                context.Context // ends when the radio is removed
	end                 context.CancelFunc

	list   []*bandTap // scratch of serve
	due    []moment   // scratch of take
	taps   sync.Mutex // guards consumers; held while a block is processed
	raw    map[*rawTap]struct{}
	bands  map[*bandTap]struct{}
	viewer *spectrum
	center uint64
	rate   uint32
	skew   float64 // how much further out signals appear than they are, from the clock error
	mix    ghosts
	leak   broadcasts
	clock  clock
	at     time.Time // when the first sample now being handed out was taken

	recent [10]float64 // delivered rate in each of the last seconds
	stats  struct {
		samples, lost, clipped, skipped uint64
		energy                          float64
		measured                        int
		busy, transforms                time.Duration // the slower one limits the radio
	}
}

// Raw taps run on the radio's goroutine and may read Radio.at. gap, if set, tells
// that samples are missing: immediately before the next ones, or, if ago is
// not 0, about that many of the radio's samples earlier.
type rawTap struct {
	fn  func(iq []complex64, center uint64, rate uint32)
	gap func(lost, ago int, why string)
}

// bandTap receives one narrow band, cut from the wide stream.
//
// A block of samples holds several transforms, and a tap gets all of them
// before the next tap has its turn. at is when the samples were taken.
type bandTap struct {
	freq   float64
	rate   int
	pass   float64
	fn     func(iq []complex64, at time.Time)
	gap    func(lost, ago int, why string)
	frame  func(x []complex64, rate int, offset float64) // optional look at the full FFT
	copy   func(v verdict)                               // ten times a second: is this a copy of something else
	speech bool                                          // free it from broadcast stations
	slice  *dsp.Slice
	seen   uint32 // input rate the slice was built for
	on     bool   // inside the window
}

func newRadio(info sdr.Info, cfg Config, log *slog.Logger) *Radio {
	return &Radio{
		ID: info.ID, info: info, cfg: cfg, log: log.With("radio", info.ID),
		health: Health{State: "off", Since: time.Now()},
		raw:    map[*rawTap]struct{}{}, bands: map[*bandTap]struct{}{}, viewer: newSpectrum(),
	}
}

// run keeps the radio streaming until ctx ends, reopening it after faults.
func (r *Radio) run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		r.mu.Lock()
		enabled := r.cfg.Enabled
		streamCtx, cancel := context.WithCancel(ctx)
		r.restart = cancel
		r.mu.Unlock()

		if !enabled {
			r.setState("off", nil)
			<-streamCtx.Done()
			continue
		}
		started := time.Now()
		err := r.stream(streamCtx)
		requested := streamCtx.Err() != nil
		cancel()
		if requested || ctx.Err() != nil {
			backoff = time.Second
			continue
		}
		if time.Since(started) > time.Minute {
			backoff = time.Second
		}
		r.log.Warn("radio stopped, will retry", "error", err, "in", backoff)
		r.setState("error", err)
		r.mu.Lock()
		r.health.Restarts++
		r.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 15*time.Second)
	}
}

var errMissing = errors.New("not connected")

func (r *Radio) stream(ctx context.Context) error {
	// Look the device up again: its bus address changes when it reconnects.
	list, err := sdr.List()
	if err != nil {
		return err
	}
	found := false
	for _, in := range list {
		if in.ID == r.ID {
			r.mu.Lock()
			r.info, found = in, true
			r.mu.Unlock()
		}
	}
	if !found {
		return errMissing
	}
	r.setState("starting", nil)
	r.mu.Lock()
	info := r.info
	r.mu.Unlock()
	dev, err := sdr.Open(info)
	if err != nil {
		return err
	}
	defer func() {
		r.mu.Lock()
		r.dev = nil
		r.mu.Unlock()
		_ = dev.SetBiasTee(false) // the chip would keep it on
		dev.Close()
	}()

	r.mu.Lock()
	r.caps = dev.Caps()
	r.normalize(&r.cfg)
	cfg := r.cfg
	r.dev = dev
	r.cut, r.quiet, r.cutWait, r.health.GainCut = 0, 0, 0, 0
	err = dev.SetRate(cfg.Rate)
	if err == nil {
		err = dev.SetFreq(cfg.hardwareFreq())
	}
	for _, g := range r.caps.Gains {
		if err == nil {
			err = dev.SetGain(g.Name, cfg.Gains[g.Name]) // in full: overload is measured anew
		}
	}
	if err == nil && cfg.BiasTee && r.caps.BiasTee { // drivers start with it off
		if err = dev.SetBiasTee(true); err == nil {
			r.log.Info("antenna power", "on", true)
		}
	}
	r.mu.Unlock()
	if err != nil {
		return err
	}
	bank, err := dsp.NewBank(int(cfg.Rate))
	if err != nil {
		return err
	}
	r.taps.Lock()
	r.center, r.rate, r.clock, r.skew, r.mix = cfg.Freq, cfg.Rate, clock{}, cfg.skew(), ghosts{}
	r.leak = newBroadcasts()
	r.gap(0, 0, "the radio was restarted")
	r.taps.Unlock()

	r.recent = [10]float64{}
	first := true
	meter := time.Now()
	// Transforms are one stage and everything done with them is another, so a
	// fast radio has two blocks in work at once. When the second falls behind,
	// the first waits, and then the driver drops samples and says so.
	type work struct {
		frames dsp.Frames
		lost   int
		at     time.Time
		behind int
		spent  time.Duration
	}
	free, full, done := make(chan *work, 2), make(chan *work, 2), make(chan struct{})
	for range cap(free) {
		free <- new(work)
	}
	handle := func(w *work) {
		if first {
			first = false
			meter = time.Now()
			r.setState("running", nil)
			r.log.Info("radio running", "freq_mhz", float64(cfg.Freq)/1e6, "rate", cfg.Rate)
		}
		begin := time.Now()
		r.take(&w.frames, w.behind, w.lost, w.at)
		r.stats.busy += time.Since(begin)
		r.stats.transforms += w.spent
		if el := time.Since(meter); el >= time.Second {
			r.publishStats(el)
			meter = time.Now()
		}
	}
	go func() {
		defer close(done)
		for w := range full {
			handle(w)
			free <- w
		}
	}()
	err = dev.Stream(ctx, func(iq []complex64, lost int, at time.Time) {
		w := <-free
		begin := time.Now()
		w.lost, w.at, w.behind = lost, at, bank.Pending()
		bank.Transform(iq, &w.frames)
		w.spent = time.Since(begin)
		full <- w
	})
	close(full)
	<-done
	return err
}

// block does both stages for one buffer of samples.
func (r *Radio) block(bank *dsp.Bank, iq []complex64, lost int, arrived time.Time) {
	behind := bank.Pending()
	var f dsp.Frames
	bank.Transform(iq, &f)
	r.take(&f, behind, lost, arrived)
}

// take hands out a buffer of samples and its transforms. behind is how many
// older samples waited for the first of them.
func (r *Radio) take(frames *dsp.Frames, behind, lost int, arrived time.Time) {
	iq := frames.IQ
	s := &r.stats
	s.samples += uint64(len(iq))
	s.lost += uint64(lost)
	for i := 0; i < len(iq); i += 61 { // a sample of the samples is enough
		re, im := real(iq[i]), imag(iq[i])
		s.energy += float64(re*re + im*im)
		if re > .98 || re < -.98 || im > .98 || im < -.98 {
			s.clipped++
		}
		s.measured++
	}

	r.taps.Lock()
	defer r.taps.Unlock()
	if lost > 0 {
		r.gap(lost, 0, "this computer was too busy")
	}
	began, skipped, good := r.clock.arrive(arrived, r.rate, len(iq), lost)
	if skipped > 0 {
		s.skipped += uint64(skipped)
		r.gap(skipped, int(r.clock.n-good)-skipped-len(iq), "the radio skipped samples")
	}
	r.at = began
	for t := range r.raw {
		t.fn(iq, r.center, r.rate)
	}
	hop := time.Second / 1000 // a transform's news is its second half
	done := began.Add(-time.Duration(behind) * time.Second / time.Duration(r.rate))
	r.due = r.due[:0]
	for i, x := range frames.X {
		seq := frames.Seq + i
		r.viewer.add(x, r.center, r.rate, r.skew)
		r.leak.process(x, seq)
		r.due = append(r.due, moment{x, seq, done, r.leak.active, r.leak.gain})
		done = done.Add(hop)
		// What the bands are told next must come after what they heard so far.
		verdict := seq&3 == 0 && r.wanted() && r.mix.add(x)
		if verdict || i == len(frames.X)-1 {
			r.serve(r.due)
			r.due = r.due[:0]
		}
		if verdict {
			r.judge()
		}
	}
}

// moment is one transform with what every channel needs to know about it.
type moment struct {
	x     []complex64
	seq   int
	at    time.Time
	clean bool // multiply speech with gain
	gain  [leakLen]float32
}

// crowd is how many channels one goroutine serves. A radio may have a hundred,
// too many for one core together with the transform.
const crowd = 32

// serve gives some transforms to every channel. They do not depend on each
// other. Each gets all its transforms in a row, because what it needs to
// remember is then still in the processor's cache.
func (r *Radio) serve(run []moment) {
	r.list = r.list[:0]
	for t := range r.bands {
		r.list = append(r.list, t)
	}
	some := func(part []*bandTap) {
		for _, t := range part {
			for i := range run {
				r.band(t, &run[i])
			}
		}
	}
	var wait sync.WaitGroup
	for len(r.list) > crowd {
		part := r.list[len(r.list)-crowd:]
		r.list = r.list[:len(r.list)-crowd]
		wait.Add(1)
		go func() {
			defer wait.Done()
			some(part)
		}()
	}
	some(r.list)
	wait.Wait()
}

// wanted reports whether any band wants to know about copies.
func (r *Radio) wanted() bool {
	for t := range r.bands {
		if t.copy != nil {
			return true
		}
	}
	return false
}

// judge tells every band that wants to know whether it holds a copy of a
// stronger signal.
func (r *Radio) judge() {
	r.mix.find()
	r.leak.look(&r.mix, int(r.rate))
	for t := range r.bands {
		if t.copy == nil || !t.on {
			continue
		}
		v := r.mix.source((t.freq - float64(r.center)) * r.skew)
		if v.of != 0 {
			v.of = float64(r.center) + v.of/r.skew
		}
		t.copy(v)
	}
}

func (r *Radio) band(t *bandTap, m *moment) {
	x, seq := m.x, m.seq
	offset := (t.freq - float64(r.center)) * r.skew
	was := t.on
	t.on = math.Abs(offset)+t.pass/2 < float64(r.rate)/2
	if was && !t.on && t.gap != nil {
		t.gap(0, 0, "the radio was tuned away")
	}
	if !t.on {
		return
	}
	if t.seen != r.rate {
		sl, err := dsp.NewSlice(int(r.rate), t.rate, t.pass)
		if err != nil {
			t.on = false
			return
		}
		t.slice, t.seen = sl, r.rate
	}
	t.slice.SetOffset(offset)
	if t.frame != nil && seq&3 == 0 {
		t.frame(x, int(r.rate), offset)
	}
	z := t.slice.Take(x, seq)
	if t.speech && m.clean && len(z) == leakLen {
		for i, g := range m.gain {
			z[i] *= complex(g, 0)
		}
	}
	t.fn(z, m.at)
}

// gap tells every consumer about missing samples. The caller holds r.taps.
func (r *Radio) gap(lost, ago int, why string) {
	for t := range r.raw {
		if t.gap != nil {
			t.gap(lost, ago, why)
		}
	}
	for t := range r.bands {
		if t.gap != nil {
			t.gap(lost, ago, why)
		}
	}
}

func (r *Radio) publishStats(el time.Duration) {
	s := &r.stats
	r.mu.Lock()
	h := &r.health
	h.ActualRate = float64(s.samples+s.lost) / el.Seconds()
	h.LostSamples += s.lost
	h.Skipped += s.skipped
	// A full USB bus makes radios skip samples without any error. The only
	// sign is that fewer arrive than the clock produces.
	copy(r.recent[:], r.recent[1:])
	r.recent[9] = h.ActualRate
	h.Missing = 0
	if r.recent[0] > 0 {
		sum := 0.0
		for _, v := range r.recent {
			sum += v
		}
		if m := 1 - sum/10/float64(r.cfg.Rate); m > 0.0005 {
			h.Missing = m
		}
	}
	if s.measured > 0 {
		h.Level = 10 * math.Log10(s.energy/float64(s.measured)+1e-12)
		h.Clipping = float64(s.clipped) / float64(s.measured)
	}
	h.Load = max(s.busy, s.transforms).Seconds() / el.Seconds()
	h.Broadcasts = r.leak.list(r.skew)
	dev := r.dev
	r.mu.Unlock()
	if d, ok := dev.(sdr.Overruns); ok {
		go r.countOverruns(d, el) // a USB request may take a while
	}
	r.stats.samples, s.lost, s.skipped, s.clipped, s.energy, s.measured, s.busy, s.transforms = 0, 0, 0, 0, 0, 0, 0, 0
}

func (r *Radio) countOverruns(d sdr.Overruns, el time.Duration) {
	n, err := d.Overruns()
	if err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if n < r.overruns { // the radio started again
		r.overruns = 0
	}
	r.health.Overruns = int(math.Round(float64(n-r.overruns) / el.Seconds()))
	r.overruns = n
}

func (r *Radio) setState(state string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if errors.Is(err, errMissing) {
		state = "missing"
	}
	if r.health.State != state {
		r.health.Since = time.Now()
	}
	r.health.State, r.health.Error = state, ""
	if err != nil {
		r.health.Error = err.Error()
	}
	if state != "running" {
		r.health.ActualRate, r.health.Load = 0, 0
	}
}

// normalize replaces values the hardware cannot do with the nearest it can.
// The caller holds r.mu.
func (r *Radio) normalize(c *Config) {
	best := c.Rate
	for i, x := range r.caps.Rates {
		if i == 0 || absDiff(x, c.Rate) < absDiff(best, c.Rate) {
			best = x
		}
	}
	c.Rate = best
	c.Freq = max(r.caps.MinFreq, min(r.caps.MaxFreq, c.Freq))
	gains := map[string]int{}
	for _, g := range r.caps.Gains {
		v, ok := c.Gains[g.Name]
		if !ok {
			v = g.Default
		}
		gains[g.Name] = max(g.Min, min(g.Max, v))
	}
	c.Gains = gains
}

func absDiff(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}

// Change is a partial update; nil fields stay as they are.
type Change struct {
	Enabled *bool          `json:"enabled"`
	Freq    *uint64        `json:"freq"`
	Rate    *uint32        `json:"rate"`
	Gains   map[string]int `json:"gains"`
	PPM     *float64       `json:"ppm"`
	Label   *string        `json:"label"`
	Antenna *string        `json:"antenna"`
	Chain   *[]string      `json:"chain"`
	Notes   *string        `json:"notes"`
	TCPPort *int           `json:"tcp_port"`
	VFO     *VFO           `json:"vfo"`
	BiasTee *bool          `json:"bias_tee"`
	Auto    *bool          `json:"auto"`
	Stay    *bool          `json:"stay"`
	Who     string         `json:"who"` // must match the reservation, if any
}

func (r *Radio) apply(c Change) (Config, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	touches := c.Enabled != nil || c.Freq != nil || c.Rate != nil || c.PPM != nil || c.Gains != nil || c.Auto != nil || c.Stay != nil || c.BiasTee != nil
	if touches && r.hold.active() && r.hold.Who != c.Who {
		return r.cfg, &ReservedError{r.hold}
	}
	next := r.cfg
	next.Gains = maps.Clone(r.cfg.Gains)
	if c.Enabled != nil {
		next.Enabled = *c.Enabled
	}
	if c.Freq != nil {
		next.Freq = *c.Freq
	}
	if c.Rate != nil {
		next.Rate = *c.Rate
	}
	if c.Freq != nil { // whoever tunes by hand wants it to stay there
		next.Auto = false
	}
	if c.Auto != nil {
		next.Auto = *c.Auto
	}
	if c.Stay != nil {
		next.Stay = *c.Stay
	}
	next.Stay = next.Stay && next.Auto // the others stay anyway
	if c.BiasTee != nil {
		if *c.BiasTee && len(r.caps.Rates) > 0 && !r.caps.BiasTee {
			return r.cfg, errors.New("this radio cannot power an antenna")
		}
		next.BiasTee = *c.BiasTee
	}
	if c.PPM != nil {
		if !(math.Abs(*c.PPM) <= 200) {
			return r.cfg, errors.New("ppm must be between -200 and 200")
		}
		next.PPM = *c.PPM
	}
	if c.Label != nil {
		next.Label = *c.Label
	}
	if c.Antenna != nil {
		next.Antenna = *c.Antenna
	}
	if c.Chain != nil {
		next.Chain = slices.Clone(*c.Chain)
	}
	if c.Notes != nil {
		if len(*c.Notes) > 10000 {
			return r.cfg, errors.New("these notes are too long")
		}
		next.Notes = *c.Notes
	}
	if c.TCPPort != nil {
		next.TCPPort = *c.TCPPort
	}
	if c.VFO != nil {
		if !c.VFO.Mode.Valid() || c.VFO.Freq > 6e9 || !(c.VFO.Squelch >= 0 && c.VFO.Squelch <= 60 || c.VFO.Squelch == dsp.Auto) || !(c.VFO.Width >= 0 && c.VFO.Width < 1e6) {
			return r.cfg, errors.New("vfo needs freq in hertz, a known mode, and squelch 0-60 dB")
		}
		next.VFO = c.VFO
	}
	if len(r.caps.Rates) > 0 {
		for name := range c.Gains {
			if _, ok := next.Gains[name]; !ok {
				return r.cfg, fmt.Errorf("this radio has no gain %q", name)
			}
		}
		if c.Freq != nil && (*c.Freq < r.caps.MinFreq || *c.Freq > r.caps.MaxFreq) {
			return r.cfg, fmt.Errorf("%.3f MHz is outside this radio's range of %.0f-%.0f MHz",
				float64(*c.Freq)/1e6, float64(r.caps.MinFreq)/1e6, float64(r.caps.MaxFreq)/1e6)
		}
	}
	for name, v := range c.Gains {
		if next.Gains == nil {
			next.Gains = map[string]int{}
		}
		next.Gains[name] = v
	}
	if len(r.caps.Rates) > 0 {
		r.normalize(&next)
	}
	return next, r.adopt(next)
}

// adopt makes cfg current, touching the hardware only where needed.
// The caller holds r.mu.
func (r *Radio) adopt(next Config) error {
	old := r.cfg
	r.cfg = next
	if next.Enabled != old.Enabled || next.Rate != old.Rate {
		if r.restart != nil {
			r.restart()
		}
		return nil
	}
	if r.dev == nil {
		return nil
	}
	if !maps.Equal(next.Gains, old.Gains) {
		if r.cut > 0 { // the overload belonged to the old gain: measure it anew
			r.cut, r.quiet, r.cutWait, r.health.GainCut = 0, 0, 0, 0
			old.Gains = nil
		}
		for name, v := range next.Gains {
			if was, ok := old.Gains[name]; !ok || was != v {
				if err := r.dev.SetGain(name, v); err != nil {
					return err
				}
			}
		}
	}
	if next.BiasTee != old.BiasTee {
		if err := r.dev.SetBiasTee(next.BiasTee); err != nil {
			return err
		}
		r.log.Info("antenna power", "on", next.BiasTee)
		if !next.BiasTee && r.cut > 0 { // the overload was the amplifier's: measure it anew
			r.cut, r.quiet, r.cutWait, r.health.GainCut = 0, 0, 0, 0
			for name, v := range next.Gains {
				if err := r.dev.SetGain(name, v); err != nil {
					return err
				}
			}
		}
	}
	if next.hardwareFreq() != old.hardwareFreq() {
		if err := r.dev.SetFreq(next.hardwareFreq()); err != nil {
			return err
		}
		r.taps.Lock()
		r.center, r.skew, r.mix.count = next.Freq, next.skew(), 0
		for t := range r.raw {
			if t.gap != nil {
				t.gap(0, 0, "the radio was retuned")
			}
		}
		r.taps.Unlock()
	}
	return nil
}

// Covers reports whether the radio can currently deliver a band.
func (r *Radio) Covers(freq, width float64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.health.State == "running" && r.cfg.covers(freq, width, 1)
}

// Clean says whether that lies away from the edges of the window as well, where
// filters weaken what arrives.
func (r *Radio) Clean(freq, width float64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.health.State == "running" && r.cfg.covers(freq, width, r.caps.Usable)
}

// hardwareFreq is what to ask of a radio whose clock is off by PPM.
func (c Config) hardwareFreq() uint64 {
	return uint64(math.Round(float64(c.Freq) * (1 + c.PPM/1e6)))
}

// skew is the same error in the sample rate: a slow clock spreads the window,
// so that a signal appears further from the centre than it is.
func (c Config) skew() float64 { return 1 + c.PPM/1e6 }

func (c Config) covers(freq, width, share float64) bool {
	return math.Abs(freq-float64(c.Freq))+width/2 <= float64(c.Rate)/2*share
}

func (r *Radio) addBand(t *bandTap) (remove func()) {
	r.taps.Lock()
	r.bands[t] = struct{}{}
	r.taps.Unlock()
	return func() { r.taps.Lock(); delete(r.bands, t); r.taps.Unlock() }
}

func (r *Radio) addRaw(t *rawTap) (remove func()) {
	r.taps.Lock()
	r.raw[t] = struct{}{}
	r.taps.Unlock()
	return func() { r.taps.Lock(); delete(r.raw, t); r.taps.Unlock() }
}

// Reservation lets one client keep a radio to itself for a while. Listening
// and streaming stay open to everyone; only changing the tuning is held.
type Reservation struct {
	Who   string    `json:"who"`
	Until time.Time `json:"until"`
}

func (h Reservation) active() bool { return h.Who != "" && time.Now().Before(h.Until) }

// ReservedError is returned when someone else holds the radio.
type ReservedError struct{ Reservation }

func (e *ReservedError) Error() string {
	return fmt.Sprintf("radio is reserved by %s until %s", e.Who, e.Until.Format("15:04:05"))
}

// Status is a snapshot for the API.
type Status struct {
	sdr.Info
	Config
	Connected   bool         `json:"connected"`
	Caps        sdr.Caps     `json:"caps"`
	Health      Health       `json:"health"`
	Reservation *Reservation `json:"reservation,omitempty"`
	// What the gains are set to at this moment. Overload protection may hold some back.
	GainsNow map[string]int `json:"gains_now"`
}

// model is what kind of radio this is. The caller holds r.mu.
func (r *Radio) model() string { return cmp.Or(r.caps.Model, r.cfg.Model, r.info.Type) }

func (r *Radio) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := Status{Info: r.info, Config: r.cfg, Connected: r.connected || r.health.State == "running", Caps: r.caps, Health: r.health}
	s.Gains, s.GainsNow, s.Chain = maps.Clone(r.cfg.Gains), map[string]int{}, slices.Clone(r.cfg.Chain)
	s.Config.Model = r.model()
	for name, v := range r.cfg.Gains {
		s.GainsNow[name] = r.trimmed(name, v)
	}
	if r.hold.active() {
		h := r.hold
		s.Reservation = &h
	}
	return s
}

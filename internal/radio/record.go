package radio

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Recording describes one file of raw samples. The same text is saved beside
// the file, so a copied pair explains itself.
type Recording struct {
	ID       string         `json:"id"`
	State    string         `json:"state"` // recording, complete, stopped, gap (strict), interrupted, failed
	Error    string         `json:"error,omitempty"`
	File     string         `json:"file"`
	Radio    string         `json:"radio"`
	Antenna  string         `json:"antenna"`
	Chain    []string       `json:"chain,omitempty"` // filters and amplifiers in the line
	Freq     uint64         `json:"freq"`            // centre
	Rate     uint32         `json:"rate"`
	Format   string         `json:"format"`
	Scale    float64        `json:"scale"`
	Gains    map[string]int `json:"gains"`
	PPM      float64        `json:"ppm"`
	Start    time.Time      `json:"start,omitzero"`             // UTC of the first sample
	Accuracy *float64       `json:"start_accuracy_s,omitempty"` // absent: the clock was not synchronised
	Asked    float64        `json:"seconds_asked"`
	Seconds  float64        `json:"seconds"` // recorded so far
	Samples  uint64         `json:"samples"`
	Bytes    int64          `json:"bytes"`
	Strict   bool           `json:"strict"`
	Lost     uint64         `json:"lost_samples"`
	Gaps     []Gap          `json:"gaps"`
	Changes  []Setting      `json:"changes,omitempty"`
}

// Setting is a change of the radio's settings during a recording.
type Setting struct {
	Sample uint64         `json:"sample"` // approximately
	Freq   uint64         `json:"radio_freq"`
	Gains  map[string]int `json:"gains"`
}

// Recorder writes raw samples to files on this machine.
type Recorder struct {
	log   *slog.Logger
	m     *Manager
	dir   string
	wg    sync.WaitGroup
	ctx   context.Context
	limit func() int64 // bytes all recordings may use together

	mu   sync.Mutex
	list map[string]*entry
}

type entry struct {
	Recording
	expect int64 // size when complete; 0 once finished
	stop   context.CancelFunc
	done   chan struct{}
}

const spareDisk = 10 << 30 // never fill the disk beyond this

var recordingID = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[a-z0-9]+-[0-9]+(-[0-9]+)?$`)

// NewRecorder finds earlier recordings in dir.
func NewRecorder(ctx context.Context, m *Manager, dir string, limit func() int64, log *slog.Logger) (*Recorder, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	r := &Recorder{log: log, m: m, dir: dir, ctx: ctx, limit: limit, list: map[string]*entry{}}
	names, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		var e entry
		b, err := os.ReadFile(name)
		if err == nil {
			err = json.Unmarshal(b, &e.Recording)
		}
		if err != nil || e.ID+".json" != filepath.Base(name) || !recordingID.MatchString(e.ID) || e.File != e.ID+"."+e.Format {
			log.Warn("not a recording", "file", name, "error", err)
			continue
		}
		if e.State == "recording" { // the program stopped without warning
			e.State = "interrupted"
			if st, err := os.Stat(r.path(e.File)); err == nil {
				if n := encoders[e.Format].bytes; n > 0 {
					e.Samples = uint64(st.Size()) / uint64(n)
					e.Bytes, e.Seconds = st.Size(), float64(e.Samples)/float64(e.Rate)
				}
			}
			_ = r.save(e.Recording)
		}
		r.list[e.ID] = &e
	}
	return r, nil
}

func (r *Recorder) path(name string) string { return filepath.Join(r.dir, name) }

func (r *Recorder) save(rec Recording) error {
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	tmp := r.path(rec.ID + ".tmp")
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, r.path(rec.ID+".json"))
}

// Wait blocks until running recordings are closed, after ctx has ended.
func (r *Recorder) Wait() { r.wg.Wait() }

// List returns all recordings, newest first.
func (r *Recorder) List() []Recording {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []Recording{}
	for _, e := range r.list {
		out = append(out, e.Recording)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out
}

func (r *Recorder) Get(id string) (Recording, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.list[id]; e != nil {
		return e.Recording, nil
	}
	return Recording{}, ErrNotFound
}

// Path returns where a recording's samples are.
func (r *Recorder) Path(id string) (string, error) {
	rec, err := r.Get(id)
	return r.path(rec.File), err
}

// Usage returns the space in use, including what running recordings will
// still need, and the limit.
func (r *Recorder) Usage() (used, limit int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.list {
		used += max(e.Bytes, e.expect)
	}
	return used, r.limit()
}

// Start begins a recording and returns at once.
func (r *Recorder) Start(q IQRequest) (Recording, error) {
	if !(q.Seconds > 0 && q.Seconds <= 86400) {
		return Recording{}, errors.New("seconds must be above 0 and at most 86400")
	}
	if q.Format == "" {
		q.Format = "cs16"
	}
	rate := q.Rate
	if rate == 0 {
		rad, err := r.m.Radio(q.Radio)
		if err != nil {
			return Recording{}, fmt.Errorf("without a rate, name a radio: %w", err)
		}
		rate = rad.Status().Rate
	}
	size := int64(math.Ceil(q.Seconds*float64(rate))) * int64(encoders[q.Format].bytes)
	var disk syscall.Statfs_t
	if err := syscall.Statfs(r.dir, &disk); err != nil {
		return Recording{}, err
	}
	s, err := r.m.OpenIQ(q)
	if err != nil {
		return Recording{}, err
	}
	st := s.radio.Status()
	now := time.Now().UTC()
	rec := Recording{ID: fmt.Sprintf("%s-%s-%d", now.Format("20060102-150405"), st.Driver, s.Center/1000), State: "recording", Radio: s.Radio, Antenna: st.Antenna, Chain: st.Chain,
		Freq: s.Center, Rate: s.Rate, Format: s.Format, Scale: s.Scale, Gains: st.Gains, PPM: st.PPM, Asked: q.Seconds, Strict: q.Strict, Gaps: []Gap{}}
	ctx, stop := context.WithCancel(r.ctx)
	fail := func(err error) (Recording, error) { stop(); s.Close(); return Recording{}, err }

	r.mu.Lock()
	defer r.mu.Unlock()
	used, coming := size, size
	for _, e := range r.list {
		used += max(e.Bytes, e.expect)
		coming += max(0, e.expect-e.Bytes)
	}
	const gb = 1e9
	if limit := r.limit(); used > limit {
		return fail(fmt.Errorf("this needs %.1f GB, but only %.1f of the %.0f GB for recordings are free; delete some or raise the limit", float64(size)/gb, float64(max(0, limit-used+size))/gb, float64(limit)/gb))
	}
	if free := int64(disk.Bavail) * int64(disk.Bsize); coming+spareDisk > free {
		return fail(fmt.Errorf("this needs %.1f GB and the disk has only %.1f GB free", float64(size)/gb, float64(free)/gb))
	}
	for i, id := 2, rec.ID; r.list[rec.ID] != nil; i++ {
		rec.ID = fmt.Sprintf("%s-%d", id, i)
	}
	rec.File = rec.ID + "." + rec.Format
	f, err := os.OpenFile(r.path(rec.File), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err == nil {
		if err = r.save(rec); err != nil {
			f.Close()
			_ = os.Remove(r.path(rec.File))
		}
	}
	if err != nil {
		return fail(err)
	}
	e := &entry{Recording: rec, expect: size, stop: stop, done: make(chan struct{})}
	r.list[rec.ID] = e
	r.wg.Add(1)
	go r.run(ctx, e, s, f)
	return rec, nil
}

func (r *Recorder) run(ctx context.Context, e *entry, s *IQStream, f *os.File) {
	defer r.wg.Done()
	defer close(e.done)
	defer e.stop()
	defer s.Close()
	w := bufio.NewWriterSize(f, 1<<20)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var bytes int64
	var state string
	var err error
	heard, ticks := time.Now(), 0
	update := func() Recording {
		r.mu.Lock()
		defer r.mu.Unlock()
		e.Bytes, e.Samples = bytes, uint64(bytes)/uint64(s.Bytes)
		e.Seconds = float64(e.Samples) / float64(s.Rate)
		if e.Samples > 0 && e.Start.IsZero() {
			at, off, ok := s.Start()
			if e.Start = at.UTC(); ok {
				e.Accuracy = &off
			}
		}
		e.Gaps, e.Lost = s.Gaps()
		if st := s.radio.Status(); st.Freq != 0 {
			freq, gains := st.Freq, e.Gains
			if n := len(e.Changes); n > 0 {
				freq, gains = e.Changes[n-1].Freq, e.Changes[n-1].Gains
			} else if s.tap == nil {
				freq = e.Freq
			}
			if (freq != st.Freq || !maps.Equal(gains, st.Gains)) && len(e.Changes) < 1000 {
				e.Changes = append(e.Changes, Setting{e.Samples, st.Freq, st.Gains})
			}
		}
		return e.Recording
	}
	for state == "" {
		select {
		case <-ctx.Done():
			state = "stopped"
		case b, ok := <-s.C:
			if !ok {
				state = "complete"
				if gaps, _ := s.Gaps(); s.req.Strict && len(gaps) > 0 {
					state = "gap"
					// Losses inside the radio are noticed late.
					if good := int64(gaps[0].Sample) * int64(s.Bytes); good < bytes {
						if err = w.Flush(); err == nil {
							err = f.Truncate(good)
						}
						bytes = good
					}
				}
				break
			}
			heard = time.Now()
			var n int
			n, err = w.Write(b)
			bytes += int64(n)
		case <-tick.C:
			rec := update()
			if ticks++; ticks%10 == 0 {
				if err = w.Flush(); err == nil {
					err = r.save(rec)
				}
			}
			if time.Since(heard) > 30*time.Second {
				err = errors.New("the radio stopped delivering samples")
			}
		}
		if err != nil {
			state = "failed"
		}
	}
	if e := w.Flush(); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		state = "failed"
		if st, e := os.Stat(r.path(e.File)); e == nil {
			bytes = st.Size()
		}
	}
	update()
	r.mu.Lock()
	e.State, e.expect = state, 0
	if err != nil {
		e.Error = err.Error()
	}
	rec := e.Recording
	r.mu.Unlock()
	if err := r.save(rec); err != nil {
		r.log.Error("describing recording", "id", rec.ID, "error", err)
	}
	r.log.Info("recording ended", "id", rec.ID, "state", state, "seconds", rec.Seconds, "lost_samples", rec.Lost, "error", err)
}

// Stop ends a recording early and keeps it.
func (r *Recorder) Stop(id string) (Recording, error) {
	r.mu.Lock()
	e := r.list[id]
	r.mu.Unlock()
	if e == nil {
		return Recording{}, ErrNotFound
	}
	if e.stop != nil {
		e.stop()
		<-e.done
	}
	return r.Get(id)
}

// Delete removes a recording, stopping it first if necessary.
func (r *Recorder) Delete(id string) error {
	rec, err := r.Stop(id)
	if err != nil {
		return err
	}
	var bad []string
	for _, name := range []string{rec.File, rec.ID + ".json"} {
		if err := os.Remove(r.path(name)); err != nil && !os.IsNotExist(err) {
			bad = append(bad, err.Error())
		}
	}
	if bad != nil {
		return errors.New(strings.Join(bad, "; "))
	}
	r.mu.Lock()
	delete(r.list, id)
	r.mu.Unlock()
	return nil
}

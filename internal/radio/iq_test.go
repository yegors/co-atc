package radio

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yegors/co-atc/internal/dsp"
	"github.com/yegors/co-atc/internal/sdr"
	"github.com/yegors/co-atc/internal/store"
)

// fake is a radio whose samples and arrival times the test makes up. Its
// signal is a ramp in steps that identify each sample.
type fake struct {
	t    *testing.T
	m    *Manager
	r    *Radio
	bank *dsp.Bank
	base time.Time
	n    int // samples taken so far, delivered or not
	make func(n int) complex64
}

const fakeRate, fakeBlock = 1000000, 5000

func newFake(t *testing.T) *fake {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := NewManager(st, log)
	r := newRadio(sdr.Info{ID: "fake-1", Driver: "fake"}, Config{Enabled: true, Freq: 100e6, Rate: fakeRate, Gains: map[string]int{"lna": 3}, Antenna: "wire"}, log)
	r.caps.Usable = 1
	r.health.State = "running"
	r.center, r.rate = 100e6, fakeRate
	m.radios[r.ID] = r
	bank, _ := dsp.NewBank(fakeRate)
	f := &fake{t: t, m: m, r: r, bank: bank, base: time.Now().Add(-time.Hour).Truncate(time.Second)}
	f.make = func(n int) complex64 { return complex(float32(n%30000)/32768, 0) }
	return f
}

// run delivers blocks, each up to 0.2 ms late.
func (f *fake) run(seconds float64) {
	for range int(seconds * fakeRate / fakeBlock) {
		f.block(0, time.Duration(f.n/fakeBlock*7919%200)*time.Microsecond)
	}
}
func (f *fake) block(lost int, late time.Duration) {
	iq := make([]complex64, fakeBlock)
	for i := range iq {
		iq[i] = f.make(f.n + i)
	}
	f.n += fakeBlock
	f.r.block(f.bank, iq, lost, f.when(f.n).Add(late))
}
func (f *fake) when(n int) time.Time { return f.base.Add(time.Duration(n) * time.Microsecond) }

func (f *fake) open(q IQRequest) *IQStream {
	f.t.Helper()
	q.Radio = "fake"
	s, err := f.m.OpenIQ(q)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(s.Close)
	return s
}

// drain returns the samples waiting, by the number each carries.
func drain(s *IQStream) (out []int, closed bool) {
	for {
		select {
		case b, ok := <-s.C:
			if !ok {
				return out, true
			}
			for i := 0; i < len(b); i += s.Bytes {
				out = append(out, int(int16(uint16(b[i])|uint16(b[i+1])<<8)))
			}
		default:
			return out, false
		}
	}
}

func TestStartTime(t *testing.T) {
	f := newFake(t)
	f.run(3)
	s := f.open(IQRequest{})
	first := f.n
	f.run(.1)
	got, _ := drain(s)
	at, _, _ := s.Start()
	if d := at.Sub(f.when(first)).Abs(); len(got) != 100000 || got[0] != first%30000 || d > 50*time.Microsecond {
		t.Errorf("%d samples from %d, start off by %v", len(got), got[0], d)
	}
	// A slice: a pulse must come out at the time it went in.
	pulse := f.n + 123456
	f.make = func(n int) complex64 {
		if n >= pulse-50 && n < pulse+50 {
			return .5
		}
		return 0
	}
	n := f.open(IQRequest{Rate: 50000})
	f.run(.3)
	out, _ := drain(n)
	best := 0
	for i, v := range out {
		if v > out[best] {
			best = i
		}
	}
	at, _, _ = n.Start()
	if d := at.Add(time.Duration(best) * time.Second / 50000).Sub(f.when(pulse)).Abs(); out[best] < 1000 || d > 60*time.Microsecond {
		t.Errorf("pulse of %d is off by %v", out[best], d)
	}
}

func TestLostSamplesAreTold(t *testing.T) {
	f := newFake(t)
	f.run(3)
	s, strict := f.open(IQRequest{}), f.open(IQRequest{Strict: true})
	f.run(.5)
	f.n += 777
	f.block(777, 0) // dropped in this computer
	f.run(.5)
	gaps, lost := s.Gaps()
	if len(gaps) != 1 || lost != 777 || gaps[0].Sample != 500000 || gaps[0].Approx {
		t.Fatalf("%+v %d", gaps, lost)
	}
	got, closed := drain(strict)
	if !closed || len(got) != 500000 {
		t.Errorf("a strict stream must end at the gap: %d samples, closed %v", len(got), closed)
	}
	if got, closed = drain(s); closed || len(got) != 1005000 {
		t.Errorf("others go on: %d %v", len(got), closed)
	}
}

func TestSilentLossIsFound(t *testing.T) {
	f := newFake(t)
	f.run(3)
	s := f.open(IQRequest{})
	f.run(1)
	drain(s)
	// The computer was busy for a while: late, but nothing is missing.
	for i := range 100 {
		f.block(0, time.Duration(100-i)*3*time.Millisecond)
	}
	for range 30 {
		f.run(.1)
		drain(s)
	}
	if gaps, _ := s.Gaps(); len(gaps) != 0 {
		t.Fatalf("delays are not losses: %+v", gaps)
	}
	drain(s)
	strict := f.open(IQRequest{Strict: true})
	before := f.n
	f.run(1)
	drain(strict)
	at := f.n
	f.n += 4000 // the radio skips 4 ms
	for range 20 {
		f.run(.1)
		drain(s)
		drain(strict)
	}
	gaps, lost := s.Gaps()
	if len(gaps) != 1 || !gaps[0].Approx || math.Abs(float64(lost)-4000) > 300 {
		t.Fatalf("%+v %d", gaps, lost)
	}
	gaps, _ = strict.Gaps()
	if early := at - before - int(gaps[0].Sample); early < 0 || early > 270000 {
		t.Errorf("gap at %d, reported at %d", at-before, gaps[0].Sample)
	}
	if n := f.r.stats.skipped; n < 3700 || n > 4300 {
		t.Error("not counted", n)
	}
	// After the correction, times are right again.
	c := f.open(IQRequest{})
	first := f.n
	f.run(.1)
	if start, _, _ := c.Start(); start.Sub(f.when(first)).Abs() > 100*time.Microsecond {
		t.Error("start is off by", start.Sub(f.when(first)))
	}
}

func TestStrictLength(t *testing.T) {
	f := newFake(t)
	f.run(3)
	s := f.open(IQRequest{Strict: true, Seconds: .5})
	f.run(.6)
	if got, closed := drain(s); closed || len(got) >= 500000 {
		t.Error("the end must wait for the verdict", len(got), closed)
	}
	f.run(1.5)
	got, closed := drain(s)
	if gaps, _ := s.Gaps(); !closed || len(gaps) != 0 || s.sent != 500000 {
		t.Error("not complete", len(got), closed, gaps, s.sent)
	}
	// Skipped samples in the last moments are caught by the wait, those after
	// the end do not matter.
	for _, after := range []bool{false, true} {
		s = f.open(IQRequest{Strict: true, Seconds: 1})
		f.run(.8)
		if after {
			f.run(.5)
		}
		f.n += 4000
		f.run(2)
		if gaps, _ := s.Gaps(); (len(gaps) == 0) != after || (s.sent == 1000000) != after {
			t.Error("after", after, gaps, s.sent)
		}
	}
}

func TestSlowClient(t *testing.T) {
	f := newFake(t)
	f.run(3)
	s, strict := f.open(IQRequest{}), f.open(IQRequest{Strict: true})
	f.run(2) // nobody reads; 256 blocks fit
	gaps, lost := s.Gaps()
	if len(gaps) != 1 || gaps[0].Sample != 256*fakeBlock || lost != (400-256)*fakeBlock || gaps[0].Why != reasonSlow {
		t.Errorf("%+v %d", gaps, lost)
	}
	if got, closed := drain(strict); !closed || len(got) != 256*fakeBlock {
		t.Error(len(got), closed)
	}
}

func TestScale(t *testing.T) {
	f := newFake(t)
	f.run(3)
	x := uint32(1)
	f.make = func(int) complex64 { // quiet noise, far below one step of 8 bits
		x = x*1664525 + 1013904223
		return complex(float32(int32(x))/2147483648*.002, 0)
	}
	f.run(.01)
	levels := func(scale float64) (int, float64) {
		stop := make(chan bool)
		done := make(chan bool)
		go func() { // the look at the signal needs a running radio
			defer close(done)
			for {
				select {
				case <-stop:
					return
				default:
					f.run(.01)
				}
			}
		}()
		s := f.open(IQRequest{Rate: 50000, Format: "cu8", Scale: scale})
		seen := map[byte]bool{}
		for range 20 {
			for _, b := range <-s.C {
				seen[b] = true
			}
		}
		close(stop)
		<-done
		return len(seen), s.Scale
	}
	if n, k := levels(0); n != 1 || k != 1 {
		t.Error("unscaled", n, k)
	}
	if n, k := levels(-1); n < 8 || k < 16 {
		t.Error("auto", n, k)
	}
}

func TestOnlyTheHolderReleases(t *testing.T) {
	f := newFake(t)
	if _, err := f.m.Reserve("fake", "a", time.Hour); err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{"", "b"} {
		if _, err := f.m.Release("fake", who); err == nil {
			t.Errorf("released by %q", who)
		}
	}
	if st, err := f.m.Release("fake", "a"); err != nil || st.Reservation != nil {
		t.Error(err, st.Reservation)
	}
}

func TestRecording(t *testing.T) {
	f := newFake(t)
	f.run(3)
	dir, limit := t.TempDir(), int64(10e6)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	open := func() *Recorder {
		r, err := NewRecorder(context.Background(), f.m, dir, func() int64 { return limit }, log)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	rec := open()
	finish := func(id string) Recording {
		for range 500 {
			if v, _ := rec.Get(id); v.State != "recording" {
				return v
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("never finished")
		return Recording{}
	}
	a, err := rec.Start(IQRequest{Radio: "fake", Seconds: 1})
	if err != nil {
		t.Fatal(err)
	}
	first := f.n
	f.run(1.2)
	a = finish(a.ID)
	st, _ := os.Stat(filepath.Join(dir, a.File))
	if a.State != "complete" || a.Samples != 1000000 || st.Size() != 4000000 || a.Start.Sub(f.when(first)).Abs() > 100*time.Microsecond ||
		a.Antenna != "wire" || a.Gains["lna"] != 3 || a.Freq != 100e6 || len(a.Changes) != 0 {
		t.Errorf("%+v", a)
	}
	// Skipped samples are noticed late; a strict file is cut back to them.
	b, err := rec.Start(IQRequest{Radio: "fake", Seconds: 1.5, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	f.run(.3)
	f.n += 4000
	f.run(1.4)
	b = finish(b.ID)
	st, _ = os.Stat(filepath.Join(dir, b.File))
	if b.State != "gap" || b.Samples > 300000 || st.Size() != int64(b.Samples)*4 || len(b.Gaps) != 1 {
		t.Errorf("%+v, %d bytes", b, st.Size())
	}
	if _, err := rec.Start(IQRequest{Radio: "fake", Seconds: 2}); err == nil {
		t.Error("over the limit")
	}
	// A crash leaves the description of a running recording behind.
	b.State = "recording"
	raw, _ := json.Marshal(b)
	_ = os.WriteFile(filepath.Join(dir, b.ID+".json"), raw, 0o644)
	_ = os.WriteFile(filepath.Join(dir, "evil.json"), []byte(`{"id":"../x","format":"cs16"}`), 0o644)
	rec = open()
	if v, err := rec.Get(b.ID); err != nil || v.State != "interrupted" || len(rec.List()) != 2 {
		t.Error(v.State, err, len(rec.List()))
	}
	for _, id := range []string{a.ID, b.ID} {
		if err := rec.Delete(id); err != nil {
			t.Error(err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "20*")); len(left) != 0 || rec.Delete("../x") != ErrNotFound {
		t.Error(left)
	}
}

// Package comms keeps a log of radio transmissions: who spoke on which
// frequency and when, the sound for replay, and, if enabled, the words.
package comms

import (
	"bytes"
	"context"
	"encoding/binary"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/yegors/co-atc/internal/dsp"
	"github.com/yegors/co-atc/internal/history"
	"github.com/yegors/co-atc/internal/radio"
)

const (
	shortest = 400 * time.Millisecond // anything less is a click
	longest  = 60 * time.Second
	memory   = 96 << 20 // bytes of recent sound kept for replay: 50 minutes of speech
)

type Log struct {
	log    *slog.Logger
	radios *radio.Manager

	order  sync.Mutex // see tell
	mu     sync.Mutex
	recent []history.Transmission // oldest first, those with sound
	sound  map[int64][]int16
	size   int
	jobs   chan history.Transmission
	talks  map[uint64]*talk   // by frequency
	live   map[int]*Speaking  // by receiver; nil while nobody speaks
	fresh  []echo             // that ended in the last seconds, on all channels
	clock  map[string]float64 // drift of each radio's oscillator
	linked map[[2]uint64]int  // channels that repeated each other, and how often

	NextID func() int64
	// Changed is called for each new transmission and again when its text arrives.
	Changed func(history.Transmission)
	// Transcribe turns sound into words. Nil result settings disable it.
	Transcribe func(ctx context.Context, t history.Transmission, wav []byte) (text string, err error)
	Wanted     func() bool
	// Words tells which aircraft are named in a text, and what it sounds like.
	Words func(text string) Words
	// Shift tells by how many hertz the motion of an aircraft moves its carrier now.
	Shift func(hex string, freq uint64) (hz float64, ok bool)
	// Source names the last transmissions, newest first, to go on from after a start.
	Before func() []history.Transmission
}

func New(m *radio.Manager, log *slog.Logger) *Log {
	return &Log{log: log, radios: m, sound: map[int64][]int16{}, jobs: make(chan history.Transmission, 128),
		talks: map[uint64]*talk{}, live: map[int]*Speaking{}, linked: map[[2]uint64]int{}, clock: map[string]float64{}}
}

// Run follows all saved receivers until ctx ends.
func (l *Log) Run(ctx context.Context) {
	l.recall()
	for i := 0; i < 8; i++ {
		go l.work(ctx)
	}
	type follower struct {
		rx   *radio.Receiver
		stop context.CancelFunc
	}
	active := map[int]follower{}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		now := map[int]bool{}
		for _, st := range l.radios.Receivers() {
			if st.Temp {
				continue
			}
			rx, err := l.radios.Receiver(st.ID)
			if err != nil {
				continue
			}
			now[st.ID] = true
			if f, ok := active[st.ID]; ok {
				if f.rx == rx {
					continue
				}
				f.stop()
			}
			c, stop := context.WithCancel(ctx)
			active[st.ID] = follower{rx, stop}
			go l.follow(c, rx)
		}
		for id, f := range active {
			if !now[id] {
				f.stop()
				delete(active, id)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (l *Log) follow(ctx context.Context, rx *radio.Receiver) {
	id := rx.Status().ID
	ch, stop := rx.Listen()
	defer stop()
	sp := splitter{done: func(t turn) { l.add(rx, t) }}
	defer func() {
		sp.flush()
		l.mu.Lock()
		delete(l.live, id)
		l.mu.Unlock()
	}()
	l.speak(id, nil)
	frames := 0
	for {
		select {
		case <-ctx.Done():
			return
		case a := <-ch:
			talking := !sp.cur.empty()
			sp.add(a, time.Now())
			if frames++; sp.cur.empty() || sp.cur.on == 0 || sp.gap > 60 {
				if talking {
					l.speak(id, nil)
				}
			} else if frames%4 == 0 || !talking {
				l.watch(rx, &sp.cur)
			}
		}
	}
}

func (l *Log) speak(id int, s *Speaking) {
	l.mu.Lock()
	l.live[id] = s
	l.mu.Unlock()
}

// watch judges who is speaking at this moment.
func (l *Log) watch(rx *radio.Receiver, t *turn) {
	c := rx.Status()
	hz, cn0, n := typical(tail(t.marks, 400))
	l.mu.Lock()
	defer l.mu.Unlock()
	s := Speaking{Since: t.start}
	if n >= 90 {
		s = l.talk(c.Freq).now(hz, snr(cn0, c), c.Source, c.Freq, t.start)
		s.Offset = tenth(hz)
		if s.From == "" { // repeated from a channel where it is heard directly?
			for id, o := range l.live {
				if id == c.ID || o == nil || o.Role != Aircraft {
					continue
				}
				if d := t.start.Sub(o.Since); d > -200*time.Millisecond && d < 600*time.Millisecond && l.linked[link(c.Freq, o.freq)] > 1 {
					s.Role, s.From, s.Name, s.How = o.Role, o.From, o.Name, o.How
				}
			}
		}
	}
	s.freq = c.Freq
	l.live[c.ID] = &s
}

// Speaking tells who speaks on a receiver now. The second result is false if
// this log does not follow the receiver.
func (l *Log) Speaking(id int) (*Speaking, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.live[id]
	return s, ok
}

func (l *Log) talk(freq uint64) *talk { // with l.mu held
	k := l.talks[freq]
	if k == nil {
		k = &talk{shift: l.Shift, clock: l.clock}
		l.talks[freq] = k
	}
	return k
}

// tell reports what changed, in the order in which it did. It is called with
// l.mu held and releases it.
func (l *Log) tell(list []history.Transmission) {
	l.order.Lock()
	defer l.order.Unlock()
	l.mu.Unlock()
	for _, t := range list {
		l.Changed(t)
	}
}

func link(a, b uint64) [2]uint64 { return [2]uint64{min(a, b), max(a, b)} }

func snr(cn0 float64, c radio.ReceiverStatus) float64 {
	return cn0 - 10*math.Log10(dsp.AM.Width(c.Width))
}

func tenth(v float64) float64 { return math.Round(v*10) / 10 }

// recall goes on with the conversations of the last hour after a start.
func (l *Log) recall() {
	if l.Before == nil {
		return
	}
	list := l.Before()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, t := range slices.Backward(list) {
		if t.TX != 0 && time.Since(t.At) < forget {
			l.talk(t.Freq).recall(t, l.Words(t.Text))
		}
	}
}

func (l *Log) add(rx *radio.Receiver, u turn) {
	c := rx.Status()
	if c.NoLog {
		return
	}
	hz, cn0, n := typical(u.marks)
	pcm := u.pcm
	t := history.Transmission{ID: l.NextID(), At: u.start, Seconds: math.Round(float64(len(pcm))/dsp.AudioRate*10) / 10,
		Receiver: c.ID, Name: c.Name, Group: c.Group, Freq: c.Freq, Radio: c.Source, Signal: math.Round(c.Signal - c.Noise), Shape: shape(pcm), Audio: true}
	if n > 0 {
		t.Signal, t.Offset = math.Round(snr(cn0, c)), tenth(hz)
		if t.Offset == 0 { // which would mean unknown
			t.Offset = .1
		}
	}
	want := c.Text && l.Wanted()
	if want {
		t.State = "pending"
	}
	l.mu.Lock()
	l.live[c.ID] = nil
	out, ask := l.enter(t, pcm)
	l.tell(out)
	if ask {
		select {
		case l.jobs <- t:
		default:
			l.settle(t, "", "failed")
		}
	}
}

// enter puts a transmission into the log and its conversation. It returns
// what is new or has changed, and whether the words have to be asked for. With
// l.mu held.
func (l *Log) enter(t history.Transmission, pcm []int16) (out []history.Transmission, ask bool) {
	l.sound[t.ID] = pcm
	l.recent = append(l.recent, t)
	l.size += 2 * len(pcm)
	for l.size > memory {
		old := l.recent[0].ID
		l.size -= 2 * len(l.sound[old])
		delete(l.sound, old)
		l.recent = l.recent[1:]
	}
	first := l.twin(&t, pcm)
	out = l.talk(t.Freq).add(t)
	if first != nil {
		// Of a crew and the ground station that repeats it, the crew is the one who spoke.
		a, b := l.talk(first.freq).find1(first.id), l.talk(t.Freq).find1(t.ID)
		switch {
		case a == nil || b == nil || a.fixed() == b.fixed(): // a controller on two channels, or not known yet
		case b.fixed():
			out = append(out, l.talk(t.Freq).same(t.ID, t.Same, true)...)
		default:
			out = append(out, l.talk(t.Freq).same(t.ID, 0, false)...)
			out = append(out, l.talk(first.freq).same(first.id, t.ID, true)...)
		}
	}
	out = l.mirror(out)
	// The words are the same: one of the two is enough.
	ask = t.State == "pending" && (first == nil || !first.asked)
	if n := len(l.fresh); n > 0 && l.fresh[n-1].id == t.ID {
		l.fresh[n-1].asked = ask || first != nil && first.asked
	}
	return out, ask
}

// echo is a transmission that ended a moment ago.
type echo struct {
	id         int64
	freq       uint64
	start, end time.Time
	outline    []float64
	asked      bool // it is being transcribed
}

// twin looks for the same words on another channel. With l.mu held.
func (l *Log) twin(t *history.Transmission, pcm []int16) *echo {
	e := echo{id: t.ID, freq: t.Freq, start: t.At, end: t.At.Add(time.Duration(t.Seconds * float64(time.Second))), outline: outline(pcm)}
	var found *echo
	best := alike
	l.fresh = slices.DeleteFunc(l.fresh, func(o echo) bool { return e.end.Sub(o.end) > 5*time.Second })
	for i := range l.fresh {
		o := &l.fresh[i]
		if o.freq == e.freq || absolute(o.start.Sub(e.start)) > 600*time.Millisecond || absolute(o.end.Sub(e.end)) > 700*time.Millisecond {
			continue
		}
		s := likeness(o.outline, e.outline)
		if l.linked[link(o.freq, e.freq)] > 1 { // less proof will do
			s += alike - alikeLinked
		}
		if s > best {
			best, found = s, o
		}
	}
	var out *echo
	if found != nil {
		c := *found
		out = &c
		t.Same = c.id
		if k, i := l.talk(c.freq), l.talk(c.freq).index(c.id); i >= 0 && k.list[i].t.Same != 0 {
			t.Same = k.list[i].t.Same
		}
		l.linked[link(t.Freq, c.freq)]++
	}
	l.fresh = append(l.fresh, e)
	return out
}

// mirror copies what is known of a transmission to the same one on other
// channels, and back. With l.mu held.
func (l *Log) mirror(list []history.Transmission) []history.Transmission {
	for _, t := range slices.Clone(list) {
		for _, k := range l.talks {
			for _, e := range k.list {
				switch {
				case t.Same == 0 && e.t.Same == t.ID && e.relay, t.Same == e.t.ID && e.t.Text == "" && t.Text != "":
					list = append(list, k.copy(t, e)...)
				}
			}
		}
		if t.Same != 0 { // it learns from the one that is judged
			for _, k := range l.talks {
				if i := k.index(t.Same); i >= 0 {
					for _, j := range l.talks {
						if n := j.index(t.ID); n >= 0 && j.list[n].relay {
							list = append(list, j.copy(k.list[i].t, j.list[n])...)
						}
					}
				}
			}
		}
	}
	// Only the last state of each counts.
	seen := map[int64]bool{}
	var out []history.Transmission
	for _, t := range slices.Backward(list) {
		if !seen[t.ID] {
			seen[t.ID] = true
			out = append(out, t)
		}
	}
	slices.Reverse(out)
	return out
}

// settle notes the words of a transmission.
func (l *Log) settle(t history.Transmission, text, state string) {
	l.mu.Lock()
	k := l.talk(t.Freq)
	if i := k.index(t.ID); i >= 0 {
		t = k.list[i].t
	}
	t.Text, t.State = text, state
	w := l.Words(text)
	ids := []int64{t.ID}
	if t.Same != 0 {
		ids = append(ids, t.Same)
	}
	var out []history.Transmission
	found := false
	for _, k := range l.talks {
		for _, e := range slices.Clone(k.list) {
			if slices.Contains(ids, e.t.ID) || e.t.Same != 0 && slices.Contains(ids, e.t.Same) {
				n := e.t
				n.Text, n.State = text, state
				out = append(out, k.heard(n, w)...)
				found = found || n.ID == t.ID
			}
		}
	}
	if !found {
		out = append(out, t)
	}
	out = l.mirror(out)
	l.tell(out)
}

// shape is the outline of the sound for drawing: the loudness of every tenth
// of a second. 255 is as loud as it gets.
func shape(pcm []int16) []byte {
	const n = dsp.AudioRate / 10
	out := make([]byte, 0, len(pcm)/n)
	for ; len(pcm) >= n; pcm = pcm[n:] {
		out = append(out, radio.Loudness(pcm[:n]))
	}
	return out
}

// HasSound reports whether a transmission can still be replayed.
func (l *Log) HasSound(id int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.sound[id]
	return ok
}

// WAV returns the sound of a recent transmission.
func (l *Log) WAV(id int64) ([]byte, bool) {
	l.mu.Lock()
	pcm, ok := l.sound[id]
	l.mu.Unlock()
	if !ok {
		return nil, false
	}
	return WAV(pcm), true
}

// WAV wraps samples in a file.
func WAV(pcm []int16) []byte {
	var b bytes.Buffer
	n := uint32(2 * len(pcm))
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, 36+n)
	b.WriteString("WAVEfmt ")
	_ = binary.Write(&b, binary.LittleEndian, struct {
		Size          uint32
		Format, Chans uint16
		Rate, Bytes   uint32
		Align, Bits   uint16
	}{16, 1, 1, dsp.AudioRate, 2 * dsp.AudioRate, 2, 16})
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, n)
	_ = binary.Write(&b, binary.LittleEndian, pcm)
	return b.Bytes()
}

func (l *Log) work(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case t := <-l.jobs:
			wav, ok := l.WAV(t.ID)
			if !ok {
				continue
			}
			c, cancel := context.WithTimeout(ctx, 40*time.Second)
			text, err := l.Transcribe(c, t, wav)
			cancel()
			state := ""
			if err != nil {
				text, state = "", "failed"
				l.log.Warn("transcription", "error", err)
			}
			l.settle(t, text, state)
		}
	}
}

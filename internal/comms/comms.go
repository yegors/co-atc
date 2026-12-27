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
	hang     = 700 * time.Millisecond // silence that ends a transmission
	shortest = 400 * time.Millisecond // anything less is a click
	longest  = 60 * time.Second
	memory   = 96 << 20 // bytes of recent sound kept for replay: 50 minutes of speech
)

type Log struct {
	log    *slog.Logger
	radios *radio.Manager

	mu     sync.Mutex
	recent []history.Transmission // oldest first, those with sound
	sound  map[int64][]int16
	size   int
	jobs   chan history.Transmission

	NextID func() int64
	// Changed is called for each new transmission and again when its text arrives.
	Changed func(history.Transmission)
	// Transcribe turns sound into words. Nil result settings disable it.
	Transcribe func(ctx context.Context, t history.Transmission, wav []byte) (text string, err error)
	Wanted     func() bool
	Aircraft   func(text string) []string
}

func New(m *radio.Manager, log *slog.Logger) *Log {
	return &Log{log: log, radios: m, sound: map[int64][]int16{}, jobs: make(chan history.Transmission, 64)}
}

// Run follows all saved receivers until ctx ends.
func (l *Log) Run(ctx context.Context) {
	for i := 0; i < 4; i++ {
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
	ch, stop := rx.Listen()
	defer stop()
	const frame = time.Second / 50
	var pcm []int16
	var start time.Time
	var quiet, spoken time.Duration
	var best float64
	var offs []float64
	finish := func() {
		if spoken >= shortest {
			end := len(pcm) - int(quiet.Seconds()*dsp.AudioRate)
			slices.Sort(offs)
			off := 0.0
			if len(offs) > 0 {
				off = offs[len(offs)/2]
			}
			l.add(rx, start, pcm[:max(0, end)], best, off)
		}
		pcm, quiet, spoken, best, offs = nil, 0, 0, 0, offs[:0]
	}
	for {
		select {
		case <-ctx.Done():
			finish()
			return
		case a := <-ch:
			if !a.Open && pcm == nil {
				continue
			}
			if pcm == nil {
				start = time.Now()
			}
			pcm = append(pcm, a.Speech()...)
			if a.Open {
				if spoken%(200*time.Millisecond) == 0 {
					s := rx.Status()
					best = math.Max(best, s.Signal-s.Noise)
					offs = append(offs, s.Offset)
				}
				quiet, spoken = 0, spoken+frame
			} else {
				quiet += frame
			}
			if quiet >= hang || spoken >= longest {
				finish()
			}
		}
	}
}

func (l *Log) add(rx *radio.Receiver, at time.Time, pcm []int16, signal, offset float64) {
	c := rx.Status()
	if c.NoLog {
		return
	}
	t := history.Transmission{ID: l.NextID(), At: at, Seconds: math.Round(float64(len(pcm))/dsp.AudioRate*10) / 10,
		Receiver: c.ID, Name: c.Name, Group: c.Group, Freq: c.Freq, Signal: math.Round(signal), Offset: int(offset), Shape: shape(pcm), Audio: true}
	want := c.Text && l.Wanted()
	if want {
		t.State = "pending"
	}
	l.mu.Lock()
	l.sound[t.ID] = pcm
	l.recent = append(l.recent, t)
	l.size += 2 * len(pcm)
	for l.size > memory {
		old := l.recent[0].ID
		l.size -= 2 * len(l.sound[old])
		delete(l.sound, old)
		l.recent = l.recent[1:]
	}
	l.mu.Unlock()
	l.Changed(t)
	if want {
		select {
		case l.jobs <- t:
		default:
			t.State = "failed"
			l.Changed(t)
		}
	}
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
			t.State, t.Text = "", text
			if err != nil {
				t.State = "failed"
				l.log.Warn("transcription", "error", err)
			} else {
				t.Aircraft = l.Aircraft(text)
			}
			l.Changed(t)
		}
	}
}

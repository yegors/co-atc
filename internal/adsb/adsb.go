// Package adsb connects a radio to the 1090 MHz decoder, and offers the
// received messages to other programs in Beast format.
package adsb

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net"
	"sync"
	"time"

	"github.com/yegors/co-atc/internal/modes"
	"github.com/yegors/co-atc/internal/radio"
)

const Freq = 1090000000

type Status struct {
	Radio    string  `json:"radio"` // empty: no radio is tuned to 1090 MHz
	Rate     float64 `json:"rate"`  // messages per second
	Repaired float64 `json:"repaired"`
	Strong   float64 `json:"strong"` // fraction close to overload; lower the gain above 5%
	Noise    float64 `json:"noise"`  // dBFS
	Dropped  uint64  `json:"dropped"`
	Clients  int     `json:"clients"` // Beast connections
}

type Receiver struct {
	log    *slog.Logger
	radios *radio.Manager
	mu     sync.Mutex
	status Status
	beast  map[chan []byte]struct{}

	// Prefer names the radio to use if several could. Handle gets every message.
	Prefer func() string
	Handle func(f modes.Frame, source string)

	samples map[chan Sample]uint32
}

// Sample is a message together with the signal that carried it.
type Sample struct {
	modes.Frame
	Wave []float32
}

// Samples offers messages with their signals, of one aircraft or, if addr is
// 0, of all. Up to depth of them wait for the client; the rest is skipped.
func (r *Receiver) Samples(addr uint32, depth int) (<-chan Sample, func()) {
	ch := make(chan Sample, depth)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.samples == nil {
		r.samples = map[chan Sample]uint32{}
	}
	r.samples[ch] = addr
	return ch, func() { r.mu.Lock(); delete(r.samples, ch); r.mu.Unlock() }
}

func (r *Receiver) sample(d *modes.Demod, f modes.Frame) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for ch, addr := range r.samples {
		if (addr == 0 || addr == f.Addr) && len(ch) < cap(ch) {
			ch <- Sample{f, d.Wave(f)}
		}
	}
}

func New(m *radio.Manager, log *slog.Logger) *Receiver {
	return &Receiver{log: log, radios: m, beast: map[chan []byte]struct{}{}, Prefer: func() string { return "" }}
}

func (r *Receiver) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.status
	s.Clients = len(r.beast)
	return s
}

// Run decodes until ctx ends.
func (r *Receiver) Run(ctx context.Context) {
	type block struct {
		iq []complex64
		at time.Time
	}
	// Decoding has its own goroutine, so a burst of traffic cannot make the
	// radio lose samples. The queue holds roughly half a second.
	queue := make(chan block, 256)
	pool := sync.Pool{New: func() any { return []complex64(nil) }}
	var pend []complex64
	go r.radios.Watch(ctx, Freq, modes.Rate, 2.2e6, r.Prefer, func(id string) {
		r.mu.Lock()
		r.status.Radio = id
		r.mu.Unlock()
		r.log.Info("ADS-B source", "radio", id)
	}, func(iq []complex64, at time.Time) {
		if pend == nil {
			pend = pool.Get().([]complex64)[:0]
		}
		pend = append(pend, iq...)
		if len(pend) < 4800 {
			return
		}
		select {
		case queue <- block{pend, at.Add(time.Duration(len(iq)) * time.Second / modes.Rate)}:
		default:
			r.mu.Lock()
			r.status.Dropped += uint64(len(pend))
			r.mu.Unlock()
		}
		pend = nil
	})

	d := modes.NewDemod()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	var last modes.Stats
	lastAt := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case b := <-queue:
			src := r.Status().Radio
			d.Process(b.iq, b.at, func(f modes.Frame) {
				r.Handle(f, src)
				r.forward(f)
				r.sample(d, f)
			})
			pool.Put(b.iq) //nolint:staticcheck // a slice header is small
		case now := <-tick.C:
			s := d.Stats()
			dt := now.Sub(lastAt).Seconds()
			n := float64(s.Accepted - last.Accepted)
			r.mu.Lock()
			r.status.Rate = math.Round(n / dt)
			r.status.Repaired, r.status.Strong = 0, 0
			if n > 0 {
				r.status.Repaired = float64(s.Repaired-last.Repaired) / n
				r.status.Strong = float64(s.Strong-last.Strong) / n
			}
			if c := s.NoiseCount - last.NoiseCount; c > 0 {
				r.status.Noise = math.Round(100*math.Log10((s.NoisePower-last.NoisePower)/float64(c)+1e-15)) / 10
			}
			r.mu.Unlock()
			last, lastAt = s, now
		}
	}
}

// encode writes one message in the Beast binary format: escape, type, 48-bit
// time at 12 MHz, signal level, message; escapes inside are doubled. Described
// at https://wiki.jetvision.de/wiki/Mode-S_Beast:Data_Output_Formats.
func encode(f modes.Frame) []byte { return beast(f, f.Sample*5) } // 2.4 MHz to 12 MHz

func beast(f modes.Frame, ts uint64) []byte {
	kind := byte('2')
	if len(f.Data) == 14 {
		kind = '3'
	}
	out := []byte{0x1a, kind}
	put := func(b byte) {
		if b == 0x1a {
			out = append(out, b)
		}
		out = append(out, b)
	}
	for s := 40; s >= 0; s -= 8 {
		put(byte(ts >> s))
	}
	put(byte(max(1, min(255, math.Round(255*math.Pow(10, f.Signal/20))))))
	for _, b := range f.Data {
		put(b)
	}
	return out
}

func (r *Receiver) forward(f modes.Frame) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.beast) == 0 {
		return
	}
	b := encode(f)
	for ch := range r.beast {
		select {
		case ch <- b:
		default:
		}
	}
}

// ServeBeast offers messages on a TCP port, usually 30005.
func (r *Receiver) ServeBeast(ctx context.Context, port int) error {
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return err
	}
	go func() { <-ctx.Done(); ln.Close() }()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go r.client(ctx, c)
		}
	}()
	return nil
}

func (r *Receiver) client(ctx context.Context, c net.Conn) {
	defer c.Close()
	ch := make(chan []byte, 2048)
	r.mu.Lock()
	r.beast[ch] = struct{}{}
	r.mu.Unlock()
	defer func() { r.mu.Lock(); delete(r.beast, ch); r.mu.Unlock() }()
	closed := make(chan struct{})
	go func() { // notice when the client leaves; its commands are ignored
		buf := make([]byte, 256)
		for {
			if _, err := c.Read(buf); err != nil {
				close(closed)
				return
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-closed:
			return
		case b := <-ch:
			_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if _, err := c.Write(b); err != nil {
				return
			}
		}
	}
}

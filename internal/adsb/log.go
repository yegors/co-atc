package adsb

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yegors/co-atc/internal/modes"
)

// Log keeps every received message for a day, in files of one hour.
//
// A file starts with a line naming the format. Each message is a signed
// varint, the time since the previous message in units of 100 ns (the first
// counts from 1970), a byte with the signal level in half dB below full
// scale, and the 7 or 14 bytes received. That is about 18 bytes per message.
type Log struct {
	dir string
	log *slog.Logger
	in  chan modes.Frame
	ask chan chan error
}

const (
	logKeep  = 24 * time.Hour
	logPart  = time.Hour
	logMax   = 4 << 30 // bytes, in case of an extreme rate
	logMagic = "co-atc messages 1\n"
)

func NewLog(dir string, log *slog.Logger) *Log {
	return &Log{dir: dir, log: log, in: make(chan modes.Frame, 4096), ask: make(chan chan error)}
}

// Add stores a message. It never blocks.
func (l *Log) Add(f modes.Frame) {
	select {
	case l.in <- f:
	default: // the disk is stuck
	}
}

type part struct {
	path  string
	start time.Time
	size  int64
}

func (l *Log) parts() []part {
	names, _ := filepath.Glob(filepath.Join(l.dir, "*.msg"))
	var out []part
	for _, name := range names {
		ms, err := strconv.ParseInt(strings.TrimSuffix(filepath.Base(name), ".msg"), 10, 64)
		if st, e := os.Stat(name); err == nil && e == nil {
			out = append(out, part{name, time.UnixMilli(ms), st.Size()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].start.Before(out[j].start) })
	return out
}

func (l *Log) expire(now time.Time) {
	list := l.parts()
	total := int64(0)
	for _, p := range list {
		total += p.size
	}
	for i := range list {
		if now.Sub(list[i].start) < logKeep+logPart && (total < logMax || i == len(list)-1) {
			break
		}
		if err := os.Remove(list[i].path); err != nil {
			l.log.Error("deleting old messages", "error", err)
		}
		total -= list[i].size
	}
}

// Run writes until ctx ends. A crash loses at most five seconds.
func (l *Log) Run(ctx context.Context) {
	var f *os.File
	var w *bufio.Writer
	var last int64
	var began, retry time.Time
	bad := false
	check := func(err error) {
		if err != nil && !bad {
			l.log.Error("messages are not being saved", "error", err)
		}
		if bad = err != nil; bad && f != nil {
			f.Close()
			f, retry = nil, time.Now().Add(10*time.Second)
		}
	}
	shut := func() {
		if f != nil {
			err := w.Flush()
			if e := f.Close(); err == nil {
				err = e
			}
			f = nil
			check(err)
		}
	}
	defer shut()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	l.expire(time.Now())
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if f != nil {
				check(w.Flush())
			}
		case r := <-l.ask:
			var err error
			if f != nil {
				err = w.Flush()
				check(err)
			}
			r <- err
		case m := <-l.in:
			if f != nil && m.Time.Sub(began) >= logPart {
				shut()
			}
			if f == nil {
				if time.Now().Before(retry) {
					continue
				}
				err := os.MkdirAll(l.dir, 0o755)
				if err == nil {
					f, err = os.OpenFile(filepath.Join(l.dir, fmt.Sprintf("%013d.msg", m.Time.UnixMilli())), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
				}
				if err != nil {
					f, retry = nil, time.Now().Add(10*time.Second)
					check(err)
					continue
				}
				w, last, began = bufio.NewWriterSize(f, 64<<10), 0, m.Time
				_, _ = w.WriteString(logMagic)
				l.expire(m.Time)
			}
			at := m.Time.UnixNano() / 100
			b := binary.AppendVarint(make([]byte, 0, 32), at-last)
			last = at
			b = append(b, byte(max(0, min(255, math.Round(-2*m.Signal)))))
			_, err := w.Write(append(b, m.Data...))
			if err != nil {
				check(err)
			}
		}
	}
}

// Each calls fn for the messages received between two times, in order. addr
// selects one aircraft; 0 is all.
func (l *Log) Each(ctx context.Context, from, to time.Time, addr uint32, fn func(modes.Frame) error) error {
	r := make(chan error, 1)
	select { // write out what is still in memory
	case l.ask <- r:
		if err := <-r; err != nil {
			return err
		}
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
		return errors.New("the message log is not running")
	}
	list := l.parts()
	for i, p := range list {
		// Messages may be a little out of order across the edges.
		if p.start.After(to.Add(time.Second)) || i+1 < len(list) && list[i+1].start.Before(from.Add(-time.Second)) {
			continue
		}
		if err := each(ctx, p.path, from, to, addr, fn); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func each(ctx context.Context, path string, from, to time.Time, addr uint32, fn func(modes.Frame) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 256<<10)
	if head := make([]byte, len(logMagic)); true {
		if _, err := io.ReadFull(r, head); err != nil || string(head) != logMagic {
			return nil // nothing written yet, or not ours
		}
	}
	at := int64(0)
	for n := 0; ; n++ {
		if n%10000 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		d, err := binary.ReadVarint(r)
		if err != nil {
			return nil // the end; a crash may have cut the last message short
		}
		at += d
		var b [15]byte
		if _, err := io.ReadFull(r, b[:8]); err != nil {
			return nil
		}
		size := 7
		if b[1]&0x80 != 0 { // formats from 16 up are long
			size = 14
			if _, err := io.ReadFull(r, b[8:]); err != nil {
				return nil
			}
		}
		t := time.Unix(0, at*100)
		if t.Before(from) || t.After(to) {
			continue
		}
		m := modes.Frame{Data: append([]byte(nil), b[1:1+size]...), Time: t, Signal: -float64(b[0]) / 2}
		if m.Addr = modes.Sender(m.Data); addr != 0 && m.Addr != addr {
			continue
		}
		if err := fn(m); err != nil {
			return err
		}
	}
}

// BeastUTC encodes a message with the time of day, as Radarcape receivers do:
// the upper 18 bits are seconds since midnight UTC, the lower 30 nanoseconds.
func BeastUTC(f modes.Frame) []byte {
	t := f.Time.UTC()
	return beast(f, uint64(t.Hour()*3600+t.Minute()*60+t.Second())<<30|uint64(t.Nanosecond()))
}

// BeastTicks encodes a message with a 12 MHz counter that is 0 at start.
func BeastTicks(f modes.Frame, start time.Time) []byte {
	return beast(f, uint64(max(0, f.Time.Sub(start).Nanoseconds()))*12/1000)
}

package adsb

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yegors/co-atc/internal/modes"
)

func TestMessageLog(t *testing.T) {
	dir := t.TempDir()
	l := NewLog(dir, slog.New(slog.NewTextHandler(io.Discard, nil)))
	old := filepath.Join(dir, "0001000000000.msg") // long expired
	_ = os.WriteFile(old, []byte(logMagic), 0o644)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.Run(ctx); close(done) }()
	long, _ := hex.DecodeString("8D4840D6202CC371C32CE0576098")
	short, _ := hex.DecodeString("2A00516D492B80") // a reply; the address is in its parity
	at := time.Now().Add(-90 * time.Minute).Truncate(100)
	for i := range 90 { // over more than an hour, so in two files
		f := modes.Frame{Data: long, Time: at.Add(time.Duration(i) * time.Minute), Signal: -12.5}
		if i%2 == 1 {
			f.Data = short
		}
		l.Add(f)
	}
	get := func(from, to time.Time, addr uint32) (out []modes.Frame) {
		if err := l.Each(ctx, from, to, addr, func(f modes.Frame) error { out = append(out, f); return nil }); err != nil {
			t.Fatal(err)
		}
		return
	}
	for range 100 { // the writer works in the background
		if len(get(at, time.Now(), 0)) == 90 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	all := get(at, time.Now(), 0)
	if len(all) != 90 || !all[7].Time.Equal(at.Add(7*time.Minute)) || all[7].Signal != -12.5 || hex.EncodeToString(all[7].Data) != "2a00516d492b80" {
		t.Fatalf("%d messages, %+v", len(all), all[7])
	}
	if n := len(l.parts()); n != 2 {
		t.Error("files:", n)
	}
	if one := get(at.Add(time.Minute), at.Add(70*time.Minute), 0x4840D6); len(one) != 35 || one[0].Addr != 0x4840D6 {
		t.Error(len(one))
	}
	// A crash in the middle of a message.
	last := l.parts()[1].path
	stop()
	<-done
	st, _ := os.Stat(last)
	_ = os.Truncate(last, st.Size()-3)
	n := 0
	if err := each(context.Background(), last, at, time.Now(), 0, func(modes.Frame) error { n++; return nil }); err != nil || n != 29 {
		t.Error("cut file:", n, err)
	}
}

func TestBeastTime(t *testing.T) {
	d, _ := hex.DecodeString("8D4840D6202CC371C32CE0576098")
	f := modes.Frame{Data: d, Time: time.Date(2026, 12, 26, 3, 4, 5, 678, time.UTC), Signal: -6}
	read := func(b []byte) uint64 { // undo the doubled escapes
		var out []byte
		for i := 2; i < len(b); i++ {
			if out = append(out, b[i]); b[i] == 0x1a {
				i++
			}
		}
		if len(out) != 7+14 || out[6] != 128 {
			t.Error("level or length", len(out), out[6])
		}
		return binary.BigEndian.Uint64(append([]byte{0, 0}, out[:6]...))
	}
	if v := read(BeastUTC(f)); v>>30 != 3*3600+4*60+5 || v&(1<<30-1) != 678 {
		t.Error("utc", v>>30, v&(1<<30-1))
	}
	if v := read(BeastTicks(f, f.Time.Add(-2*time.Second))); v != 24e6 {
		t.Error("ticks", v)
	}
}

package history

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/yegors/co-atc/internal/ref"
	"github.com/yegors/co-atc/internal/traffic"
)

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "h.db")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s, err := Open(path, log)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Millisecond)
	alt, gs := 0, 251.4
	s.AddPoint(0xc01234, traffic.Point{At: now, Lat: 43.12345, Lon: -79.54321, Alt: &alt, GS: &gs})
	s.AddPoint(0xc01234, traffic.Point{At: now.Add(time.Second), Lat: 43.2, Lon: -79.5})
	s.AddPoint(0xabcdef, traffic.Point{At: now, Lat: 44, Lon: -80})
	s.AddPoint(0xabcdef, traffic.Point{At: now.Add(-8 * 24 * time.Hour), Lat: 44, Lon: -80})
	first, second := s.NextID(), s.NextID()
	if second <= first {
		t.Error("ids must rise")
	}
	s.AddEvent(Event{ID: first, At: now, Kind: "landing", Text: "ACA1 landed"})
	s.AddTransmission(Transmission{ID: second, At: now, State: "failed"})
	s.AddTransmission(Transmission{ID: second, At: now, Text: "Cleared to land"})
	s.AddFlight(traffic.Aircraft{Hex: "c01234", Callsign: "ACA1", Airframe: ref.Airframe{Type: "B738"}, First: now, Seen: now})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	if s, err = Open(path, log); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.expire()
	one, err := s.Track(0xc01234, now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	p := one[0xc01234]
	if len(one) != 1 || len(p) != 2 || p[0].Lat != 43.12345 || p[0].Alt == nil || *p[0].Alt != 0 || p[1].Alt != nil {
		t.Errorf("track %+v", p)
	}
	all, _ := s.Track(0, now.Add(-30*24*time.Hour), now.Add(time.Hour))
	if len(all) != 2 || len(all[0xabcdef]) != 1 {
		t.Errorf("old points must be gone: %v", all)
	}
	if e, err := s.Events(0, 10, ""); err != nil || len(e) != 1 || e[0].Text != "ACA1 landed" {
		t.Errorf("events %v %v", e, err)
	}
	if x, err := s.Transmissions(0, 10, "cleared"); err != nil || len(x) != 1 || x[0].State != "" {
		t.Errorf("transmissions %v %v", x, err)
	}
	if x, _ := s.Transmissions(0, 10, "nothing"); len(x) != 0 {
		t.Error("search matches everything")
	}
	if f, err := s.Flights("b738", 10); err != nil || len(f) != 1 || f[0].Hex != "c01234" {
		t.Errorf("flights %v %v", f, err)
	}
}

package radio

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/yegors/co-atc/internal/dsp"
	"github.com/yegors/co-atc/internal/sdr"
)

// TestReplay runs recorded samples of several radios through everything that
// happens to them live, and reports the processor time and what was heard.
// Run it with two versions of the code to compare them:
//
//	REPLAY=dir OUT=dir go test ./internal/radio -run TestReplay -v
//
// dir holds recordings from /api/iq (NAME.cs16), and the answers of
// /api/receivers and /api/radios as receivers.json and radios.json. NAME must
// be a key of files below.
func TestReplay(t *testing.T) {
	dir, out := os.Getenv("REPLAY"), os.Getenv("OUT")
	if dir == "" {
		t.Skip("no recordings")
	}
	files := []struct {
		name  string
		freq  uint64
		rate  uint32
		block int
	}{{"r2", 125600000, 10000000, 49152}, {"r2b", 122650000, 10000000, 49152}, {"hackrf", 125700000, 20000000, 65536}}
	m := NewManager(nil, slog.Default())
	type source struct {
		r    *Radio
		bank *dsp.Bank
		f    *os.File
		iq   []complex64
		raw  []byte
		n    int64
		view *View
	}
	var all []*source
	for _, x := range files {
		f, err := os.Open(filepath.Join(dir, x.name+".cs16"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		r := newRadio(sdr.Info{ID: x.name}, Config{Freq: x.freq, Rate: x.rate, Auto: true}, slog.Default())
		r.caps.Usable = .88
		r.health.State = "running"
		r.center, r.rate, r.skew, r.leak = x.freq, x.rate, 1, newBroadcasts()
		if x.name == "hackrf" {
			r.cfg.PPM = 24.1
			r.skew = r.cfg.skew()
			r.caps.Usable = .95
		}
		b, err := dsp.NewBank(int(x.rate))
		if err != nil {
			t.Fatal(err)
		}
		m.radios[x.name] = r
		s := &source{r: r, bank: b, f: f, iq: make([]complex64, x.block), raw: make([]byte, 4*x.block)}
		if os.Getenv("VIEW") != "" {
			s.view = r.viewer.subscribe()
		}
		all = append(all, s)
	}
	var list []ReceiverConfig
	b, err := os.ReadFile(filepath.Join(dir, "receivers.json"))
	if err != nil || json.Unmarshal(b, &list) != nil {
		t.Fatal("receivers.json", err)
	}
	heard := map[int][]int16{}
	ears := map[int]<-chan Audio{}
	for _, c := range list {
		rx := newReceiver(c, func(ReceiverStatus) {})
		m.receivers[c.ID] = rx
		ears[c.ID], _ = rx.Listen()
	}
	m.plan()
	start := epoch.Add(time.Second)
	limit := 8.0
	var use0, use1 syscall.Rusage
	var spent time.Duration
	begun := time.Now()
	for done := 0; done < len(all); {
		// The radio that is furthest behind goes next.
		var s *source
		for _, x := range all {
			if x.f != nil && (s == nil || float64(x.n)/float64(x.r.rate) < float64(s.n)/float64(s.r.rate)) {
				s = x
			}
		}
		k, _ := s.f.Read(s.raw)
		if k < len(s.raw) || float64(s.n)/float64(s.r.rate) > limit {
			s.f = nil
			done++
			continue
		}
		for i := range s.iq {
			s.iq[i] = complex(float32(int16(binary.LittleEndian.Uint16(s.raw[4*i:])))/32768, float32(int16(binary.LittleEndian.Uint16(s.raw[4*i+2:])))/32768)
		}
		s.n += int64(len(s.iq))
		_ = syscall.Getrusage(syscall.RUSAGE_SELF, &use0)
		s.r.block(s.bank, s.iq, 0, start.Add(time.Duration(float64(s.n)/float64(s.r.rate)*1e9)))
		_ = syscall.Getrusage(syscall.RUSAGE_SELF, &use1)
		spent += time.Duration(use1.Utime.Nano() + use1.Stime.Nano() - use0.Utime.Nano() - use0.Stime.Nano())
		if s.view != nil {
			for len(s.view.C) > 0 {
				<-s.view.C
			}
		}
		for id, ch := range ears {
			for len(ch) > 0 {
				a := <-ch
				if !a.Open {
					clear(a.PCM)
				}
				heard[id] = append(heard[id], a.PCM...)
			}
		}
	}
	sec := float64(all[0].n) / float64(all[0].r.rate)
	fmt.Printf("replay: %.2f s of signal took %.2f s of processor time: %.2f threads; %.2f s on the clock\n", sec, spent.Seconds(), spent.Seconds()/sec, time.Since(begun).Seconds())
	if out == "" {
		return
	}
	type row struct {
		ID                    int
		Freq                  uint64
		Source                string
		Signal, Noise, Offset float64
		Ghost                 float64
		Antennas              []Antenna
	}
	var rows []row
	for _, rx := range m.allReceivers() {
		s := rx.Status()
		rows = append(rows, row{s.ID, s.Freq, s.Source, s.Signal, s.Noise, s.Offset, s.Ghost, s.Antennas})
		pcm := make([]byte, 0, 2*len(heard[s.ID]))
		for _, v := range heard[s.ID] {
			pcm = binary.LittleEndian.AppendUint16(pcm, uint16(v))
		}
		if err := os.WriteFile(filepath.Join(out, fmt.Sprintf("%d.pcm", s.ID)), pcm, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	j, _ := json.Marshal(rows)
	if err := os.WriteFile(filepath.Join(out, "status.json"), j, 0o644); err != nil {
		t.Fatal(err)
	}
}

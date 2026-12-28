package server

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/yegors/co-atc/internal/adsb"
	"github.com/yegors/co-atc/internal/modes"
	"github.com/yegors/co-atc/internal/radio"
	"github.com/yegors/co-atc/internal/traffic"
)

// recordings offers raw samples recorded on this machine.
func (s *Server) recordings(mux *http.ServeMux) {
	rec := func() *radio.Recorder { return s.app.Recorder }
	mux.HandleFunc("GET /api/recordings", func(w http.ResponseWriter, r *http.Request) {
		used, limit := rec().Usage()
		reply(w, map[string]any{"used_bytes": used, "limit_bytes": limit, "recordings": rec().List()}, nil)
	})
	mux.HandleFunc("POST /api/recordings", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			radio.IQRequest
			Scale any `json:"scale"` // a number or "auto"
		}
		err := decode(r, &q)
		switch v := q.Scale.(type) {
		case nil:
		case float64:
			if q.IQRequest.Scale = v; v < 0 {
				err = errors.New("scale must be positive, or \"auto\"")
			}
		default:
			if q.IQRequest.Scale = -1; v != "auto" {
				err = errors.New("scale must be a number or \"auto\"")
			}
		}
		if err != nil {
			reply(w, nil, err)
			return
		}
		v, err := rec().Start(q.IQRequest)
		reply(w, v, err)
	})
	mux.HandleFunc("GET /api/recordings/{id}", func(w http.ResponseWriter, r *http.Request) {
		v, err := rec().Get(r.PathValue("id"))
		reply(w, v, err)
	})
	mux.HandleFunc("POST /api/recordings/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
		v, err := rec().Stop(r.PathValue("id"))
		reply(w, v, err)
	})
	mux.HandleFunc("DELETE /api/recordings/{id}", func(w http.ResponseWriter, r *http.Request) {
		reply(w, struct{}{}, rec().Delete(r.PathValue("id")))
	})
	mux.HandleFunc("GET /api/recordings/{id}/data", func(w http.ResponseWriter, r *http.Request) {
		v, err := rec().Get(r.PathValue("id"))
		if err == nil && v.State == "recording" {
			err = errors.New("still recording; stop it or wait")
		}
		if err != nil {
			reply(w, nil, err)
			return
		}
		name, _ := rec().Path(v.ID)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", v.File))
		http.ServeFile(w, r, name) // can resume an interrupted download
	})
}

func (s *Server) winds(r *http.Request) (any, error) {
	q := r.URL.Query()
	minutes, err := number(q.Get("minutes"))
	if err != nil {
		return nil, err
	}
	nm, err := number(q.Get("nm"))
	if err != nil {
		return nil, err
	}
	if minutes == 0 {
		minutes = 30
	}
	if nm == 0 {
		nm = 100
	}
	type one struct {
		Hex      string   `json:"hex"`
		Callsign string   `json:"callsign,omitempty"`
		Lat      *float64 `json:"lat"`
		Lon      *float64 `json:"lon"`
		Alt      *int     `json:"alt"`
		traffic.Wind
		Age float64 `json:"age_s"`
	}
	now, list := time.Now(), []one{}
	for _, a := range s.app.Traffic.All() {
		if a.Wind != nil {
			list = append(list, one{a.Hex, a.Callsign, a.Lat, a.Lon, a.Alt, *a.Wind, math.Round(10*now.Sub(a.Wind.At).Seconds()) / 10})
		}
	}
	return map[string]any{"now": now, "minutes": min(minutes, 120), "nm": nm, "levels": s.app.Traffic.Winds(time.Duration(minutes*float64(time.Minute)), nm), "aircraft": list}, nil
}

// messages exports what was received on 1090 MHz.
func (s *Server) messages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	fail := func(err error) { reply(w, nil, err) }
	now := time.Now()
	to := when(q.Get("to"), now)
	from := when(q.Get("from"), to.Add(-10*time.Minute))
	for _, k := range []string{"from", "to"} {
		if v := q.Get(k); v != "" && when(v, time.Time{}).IsZero() {
			fail(fmt.Errorf("%s: give unix seconds or RFC 3339, not %q", k, v))
			return
		}
	}
	addr := uint32(0)
	if h := q.Get("hex"); h != "" {
		var ok bool
		if addr, ok = traffic.ParseHex(h); !ok || addr > 0xffffff {
			fail(errors.New("hex must be a 6-digit aircraft address"))
			return
		}
	}
	var line func(modes.Frame) []byte
	kind, name := "application/octet-stream", "beast"
	switch q.Get("format") {
	case "", "beast":
		switch q.Get("clock") {
		case "", "utc":
			line = adsb.BeastUTC
		case "12mhz":
			line = func(f modes.Frame) []byte { return adsb.BeastTicks(f, from) }
		default:
			fail(errors.New("clock must be utc or 12mhz"))
			return
		}
	case "jsonl":
		kind, name = "application/x-ndjson", "jsonl"
		line = func(f modes.Frame) []byte {
			b, _ := json.Marshal(struct {
				At     string  `json:"at"`
				Hex    string  `json:"hex"`
				Signal float64 `json:"signal"`
				Data   string  `json:"data"`
			}{f.Time.UTC().Format("2006-01-02T15:04:05.000000Z"), traffic.Hex(f.Addr), f.Signal, fmt.Sprintf("%x", f.Data)})
			return append(b, '\n')
		}
	default:
		fail(errors.New("format must be beast or jsonl"))
		return
	}
	h := w.Header()
	h.Set("Content-Type", kind)
	h.Set("X-Start-Time", from.UTC().Format("2006-01-02T15:04:05.000000Z"))
	h.Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"messages_%s.%s\"", from.UTC().Format("20060102-150405"), name))
	out := bufio.NewWriterSize(w, 64<<10)
	started := false
	err := s.app.Messages.Each(r.Context(), from, to, addr, func(f modes.Frame) error {
		started = true
		_, err := out.Write(line(f))
		return err
	})
	if err != nil {
		if !started {
			h.Del("Content-Disposition")
			fail(err)
			return
		}
		s.log.Warn("message export", "error", err)
		panic(http.ErrAbortHandler) // an incomplete file must not look complete
	}
	_ = out.Flush()
}

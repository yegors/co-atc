package server

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yegors/co-atc/internal/assistant"
	"github.com/yegors/co-atc/internal/radio"
	"github.com/yegors/co-atc/internal/traffic"
)

// Track is a compact list of points: seconds since 1970, latitude, longitude,
// altitude in feet (null if unknown), ground speed.
type Track [][5]any

func compact(points []traffic.Point) Track {
	out := make(Track, len(points))
	for i, p := range points {
		out[i] = [5]any{math.Round(float64(p.At.UnixMilli())/100) / 10, math.Round(p.Lat*1e5) / 1e5, math.Round(p.Lon*1e5) / 1e5, nil, nil}
		if p.Alt != nil {
			out[i][3] = *p.Alt
		}
		if p.GS != nil {
			out[i][4] = math.Round(*p.GS)
		}
	}
	return out
}

func when(s string, or time.Time) time.Time {
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return time.UnixMilli(int64(v * 1000))
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	return or
}

func page(r *http.Request) (before int64, limit int, search string) {
	q := r.URL.Query()
	before, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	limit, _ = strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 100
	}
	return before, limit, q.Get("q")
}

func (s *Server) routes(mux *http.ServeMux) {
	a := s.app
	get := func(path string, fn func(*http.Request) (any, error)) {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) { v, err := fn(r); reply(w, v, err) })
	}
	get("/api/status", func(*http.Request) (any, error) { return a.Status(), nil })
	get("/api/aircraft", func(*http.Request) (any, error) { return a.Traffic.Aged(), nil })
	get("/api/aircraft/{hex}", func(r *http.Request) (any, error) {
		addr, ok := traffic.ParseHex(r.PathValue("hex"))
		if !ok {
			return nil, radio.ErrNotFound
		}
		ac, points, ok := a.Traffic.Get(addr)
		if !ok {
			return nil, radio.ErrNotFound
		}
		return struct {
			traffic.Aircraft
			Path   Track                 `json:"path"`
			Phases []traffic.PhaseChange `json:"phases"`
		}{ac, compact(points), a.Traffic.Phases(addr)}, nil
	})
	get("/api/area", func(*http.Request) (any, error) { return a.Area(), nil })
	get("/api/weather", func(*http.Request) (any, error) { return a.Weather.Report(), nil })
	get("/api/weather/nearby", func(r *http.Request) (any, error) {
		home := a.Area().Home
		return a.Weather.Nearby(r.Context(), home.Lat, home.Lon)
	})
	get("/api/datalink", func(r *http.Request) (any, error) {
		before, limit, search := page(r)
		return a.DataLog(r.URL.Query().Get("hex"), before, limit, search, r.URL.Query().Get("link"))
	})
	get("/api/winds", s.winds)
	get("/api/satellite", func(r *http.Request) (any, error) {
		freq, _ := strconv.ParseUint(r.URL.Query().Get("symbols"), 10, 64)
		return a.Satellites(freq), nil
	})
	mux.HandleFunc("GET /api/messages", s.messages)
	s.recordings(mux)
	get("/api/events", func(r *http.Request) (any, error) { return a.History.Events(page(r)) })
	get("/api/transmissions", func(r *http.Request) (any, error) {
		list, err := a.History.Transmissions(page(r))
		for i := range list {
			list[i].Audio = a.Comms.HasSound(list[i].ID)
		}
		return list, err
	})
	mux.HandleFunc("GET /api/transmissions/{id}/audio", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		wav, ok := a.Comms.WAV(id)
		if !ok {
			reply(w, nil, radio.ErrNotFound)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		w.Header().Set("Content-Length", strconv.Itoa(len(wav)))
		_, _ = w.Write(wav)
	})
	get("/api/history/flights", func(r *http.Request) (any, error) {
		_, limit, q := page(r)
		return a.History.Flights(q, limit)
	})
	// Tracks of a period: all aircraft, or one with ?hex=.
	get("/api/history/tracks", func(r *http.Request) (any, error) {
		q := r.URL.Query()
		to := when(q.Get("to"), time.Now())
		from := when(q.Get("from"), to.Add(-10*time.Minute))
		if to.Sub(from) > 24*time.Hour {
			from = to.Add(-24 * time.Hour)
		}
		addr, _ := traffic.ParseHex(q.Get("hex"))
		found, err := a.History.Track(addr, from, to)
		out := map[string]Track{}
		for who, points := range found {
			out[traffic.Hex(who)] = compact(points)
		}
		return out, err
	})
	mux.HandleFunc("GET /api/assistant", s.assistant)
	get("/api/settings", func(*http.Request) (any, error) { return a.Settings(), nil })
	mux.HandleFunc("PATCH /api/settings/{section}", func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			reply(w, nil, err)
			return
		}
		v, err := a.Change(r.PathValue("section"), b)
		reply(w, v, err)
	})
	mux.HandleFunc("POST /api/settings/import-key", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.ImportKey()
		reply(w, v, err)
	})
}

// assistant carries one conversation; see package assistant for the messages.
func (s *Server) assistant(w http.ResponseWriter, r *http.Request) {
	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	in := make(chan assistant.Request, 256)
	c, gone := s.socket(w, r, func(b []byte) {
		var q assistant.Request
		if json.Unmarshal(b, &q) == nil {
			select {
			case in <- q:
			case <-ctx.Done():
			}
		}
	})
	if c == nil {
		return
	}
	defer c.Close()
	go func() { <-gone; stop() }()
	var mu sync.Mutex
	reply := func(v assistant.Reply) {
		mu.Lock()
		defer mu.Unlock()
		_ = c.SetWriteDeadline(time.Now().Add(writeWait))
		_ = c.WriteJSON(v)
	}
	if err := s.app.Converse(ctx, in, reply); err != nil {
		reply(assistant.Reply{Type: "error", Text: err.Error()})
	}
}

// snapshot is what a new live client needs before changes make sense.
func (s *Server) snapshot() []message {
	a := s.app
	return []message{
		{"settings", a.Settings()}, {"area", a.Area()}, {"status", a.Status()}, {"weather", a.Weather.Report()},
		{"radios", s.radios.Radios()}, {"receivers", s.radios.Receivers()},
		{"aircraft", map[string]any{"full": true, "changed": a.Traffic.All()}},
	}
}

type zipped struct {
	http.ResponseWriter
	z *gzip.Writer
}

func (z zipped) Write(b []byte) (int, error) { return z.z.Write(b) }

// compress shortens JSON and page files. Streams and sockets are left alone.
func compress(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		stream := strings.HasPrefix(p, "/api/iq") || strings.HasPrefix(p, "/api/recordings/") || strings.HasPrefix(p, "/api/audio") || strings.HasSuffix(p, "/audio") || r.Header.Get("Upgrade") != "" || r.Header.Get("Range") != ""
		if stream || r.Method == http.MethodHead || !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			h.ServeHTTP(w, r)
			return
		}
		z, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Add("Vary", "Accept-Encoding")
		h.ServeHTTP(noLength{zipped{w, z}}, r)
		_ = z.Close()
	})
}

// noLength drops the length of the uncompressed body before headers go out.
type noLength struct{ zipped }

func (n noLength) WriteHeader(code int) {
	n.Header().Del("Content-Length")
	n.ResponseWriter.WriteHeader(code)
}

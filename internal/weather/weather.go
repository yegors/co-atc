// Package weather fetches airport reports from the US Aviation Weather Center
// (https://aviationweather.gov/data/api/, public domain, worldwide) and
// notices from Windy. It is optional: nothing else waits for it.
package weather

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"
)

type Report struct {
	Airport  string    `json:"airport"`
	Fetched  time.Time `json:"fetched,omitzero"`
	Error    string    `json:"error,omitempty"`
	METAR    string    `json:"metar,omitempty"`
	Observed time.Time `json:"observed,omitzero"`
	WindDir  *float64  `json:"wind_dir,omitempty"` // true; nil = variable or unknown
	WindKt   *float64  `json:"wind_kt,omitempty"`
	GustKt   *float64  `json:"gust_kt,omitempty"`
	TempC    *float64  `json:"temp_c,omitempty"`
	DewC     *float64  `json:"dew_c,omitempty"`
	QNH      *float64  `json:"qnh,omitempty"` // hPa
	Category string    `json:"category,omitempty"`
	Visible  any       `json:"visibility,omitempty"`
	TAF      string    `json:"taf,omitempty"`
	NOTAMs   []string  `json:"notams,omitempty"`
	NOTAMsAt time.Time `json:"notams_at,omitzero"` // when they were last read
}

type Service struct {
	log  *slog.Logger
	mu   sync.Mutex
	last Report

	nearMu sync.Mutex
	near   []Station
	nearAt time.Time
	nearID string

	// Airport names the station; empty pauses fetching.
	Airport func() string
	Updated func(Report)
}

func New(log *slog.Logger) *Service { return &Service{log: log} }

func (s *Service) Report() Report {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// Run refreshes every ten minutes, or sooner after a failure or a move.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	var next time.Time
	var at string
	for {
		if ident := s.Airport(); ident != at || time.Now().After(next) && ident != "" {
			at = ident
			r := Report{Airport: ident}
			if old := s.Report(); old.Airport == ident { // kept if the service does not answer
				r.NOTAMs, r.NOTAMsAt = old.NOTAMs, old.NOTAMsAt
			}
			next = time.Now().Add(10 * time.Minute)
			if ident != "" {
				if err := r.fetch(ctx); err != nil {
					s.log.Warn("weather", "error", err)
					next = time.Now().Add(time.Minute)
					if old := s.Report(); old.Airport == ident {
						r = old // still useful; its times say how old it is
					}
					r.Error = err.Error()
				}
			}
			s.mu.Lock()
			s.last = r
			s.mu.Unlock()
			s.Updated(r)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Station is another airport's current report.
type Station struct {
	Ident    string   `json:"ident"`
	Lat      float64  `json:"lat"`
	Lon      float64  `json:"lon"`
	METAR    string   `json:"metar"`
	Category string   `json:"category,omitempty"`
	WindDir  *float64 `json:"wind_dir,omitempty"`
	WindKt   *float64 `json:"wind_kt,omitempty"`
	GustKt   *float64 `json:"gust_kt,omitempty"`
}

// Nearby returns the reports of airports within a few degrees. They are only
// fetched when someone asks, at most every ten minutes.
func (s *Service) Nearby(ctx context.Context, lat, lon float64) ([]Station, error) {
	s.nearMu.Lock()
	defer s.nearMu.Unlock()
	if s.Airport() == "" {
		return []Station{}, nil
	}
	id := s.Airport()
	if s.near != nil && id == s.nearID && time.Since(s.nearAt) < 10*time.Minute {
		return s.near, nil
	}
	var m []struct {
		ID   string   `json:"icaoId"`
		Lat  float64  `json:"lat"`
		Lon  float64  `json:"lon"`
		Raw  string   `json:"rawOb"`
		Cat  string   `json:"fltCat"`
		Dir  any      `json:"wdir"`
		Kt   *float64 `json:"wspd"`
		Gust *float64 `json:"wgst"`
	}
	u := fmt.Sprintf("https://aviationweather.gov/api/data/metar?format=json&bbox=%.2f,%.2f,%.2f,%.2f", lat-2.5, lon-3.5, lat+2.5, lon+3.5)
	if err := get(ctx, u, &m); err != nil {
		return nil, err
	}
	out := []Station{}
	for _, o := range m {
		st := Station{Ident: o.ID, Lat: o.Lat, Lon: o.Lon, METAR: o.Raw, Category: o.Cat, WindKt: o.Kt, GustKt: o.Gust}
		if d, ok := o.Dir.(float64); ok {
			st.WindDir = &d
		}
		out = append(out, st)
	}
	s.near, s.nearAt, s.nearID = out, time.Now(), id
	return out, nil
}

var client = &http.Client{Timeout: 15 * time.Second}

func get(ctx context.Context, u string, v any) error {
	q, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	q.Header.Set("User-Agent", "co-atc")
	res, err := client.Do(q)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNoContent {
		return nil
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", q.URL.Host, res.Status)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(v)
}

func (r *Report) fetch(ctx context.Context) error {
	const base = "https://aviationweather.gov/api/data/"
	id := url.QueryEscape(r.Airport)
	var m []struct {
		Raw  string   `json:"rawOb"`
		Obs  int64    `json:"obsTime"`
		Dir  any      `json:"wdir"` // a number, or "VRB"
		Kt   *float64 `json:"wspd"`
		Gust *float64 `json:"wgst"`
		Temp *float64 `json:"temp"`
		Dew  *float64 `json:"dewp"`
		QNH  *float64 `json:"altim"`
		Cat  string   `json:"fltCat"`
		Vis  any      `json:"visib"`
	}
	if err := get(ctx, base+"metar?format=json&ids="+id, &m); err != nil {
		return err
	}
	if len(m) > 0 {
		o := m[0]
		r.METAR, r.Observed, r.WindKt, r.GustKt, r.TempC, r.DewC, r.QNH, r.Category, r.Visible = o.Raw, time.Unix(o.Obs, 0), o.Kt, o.Gust, o.Temp, o.Dew, o.QNH, o.Cat, o.Vis
		if d, ok := o.Dir.(float64); ok {
			r.WindDir = &d
		}
	}
	var t []struct {
		Raw string `json:"rawTAF"`
	}
	if err := get(ctx, base+"taf?format=json&ids="+id, &t); err != nil {
		return err
	}
	if len(t) > 0 {
		r.TAF = t[0].Raw
	}
	// Notices are a bonus from an undocumented service; failure is not an error.
	var n any
	if get(ctx, "https://node.windy.com/airports/notams/"+url.PathEscape(r.Airport), &n) == nil && n != nil {
		r.NOTAMs, r.NOTAMsAt = texts(n), time.Now()
	}
	r.Fetched = time.Now()
	return nil
}

// texts collects the notice texts from whatever structure they arrive in.
func texts(v any) (out []string) {
	switch v := v.(type) {
	case []any:
		for _, e := range v {
			if s, ok := e.(string); ok {
				out = append(out, s)
				continue
			}
			out = append(out, texts(e)...)
		}
	case map[string]any:
		for _, k := range []string{"raw", "text", "all", "message"} {
			if s, ok := v[k].(string); ok && s != "" {
				return []string{s}
			}
		}
		for _, e := range v {
			out = append(out, texts(e)...)
		}
	}
	return
}

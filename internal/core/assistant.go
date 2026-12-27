package core

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/yegors/co-atc/internal/assistant"
	"github.com/yegors/co-atc/internal/atc"
	"github.com/yegors/co-atc/internal/ref"
	"github.com/yegors/co-atc/internal/traffic"
	"github.com/yegors/co-atc/prompts"
)

// Converse runs one conversation with the assistant.
func (a *App) Converse(ctx context.Context, requests <-chan assistant.Request, reply func(assistant.Reply)) error {
	a.mu.Lock()
	s, home := a.settings, a.area.Home
	a.mu.Unlock()
	if !s.Assistant.Enabled {
		return errors.New("the assistant is off")
	}
	assistant.Run(ctx, assistant.Config{URL: s.Speech.URL, Key: s.Speech.Key, Model: s.Assistant.Model, Voice: s.Assistant.Voice,
		Instructions: strings.ReplaceAll(prompts.Assistant, "{airport}", home.Name+" ("+home.Ident+")"), Tools: a.tools()}, requests, reply)
	return nil
}

func (a *App) tools() []assistant.Tool {
	text := func(what string) map[string]any { return map[string]any{"type": "string", "description": what} }
	return []assistant.Tool{
		{Name: "aircraft", Description: "Live data on aircraft in range. Call it for every question about an aircraft or traffic: the data changes each second. Without a query it lists the nearest 40.",
			Parameters: map[string]any{"query": text("callsign such as ACA123, registration, type, airline, or phase (arrival, approach, departure, taxi, cruise)")},
			Run:        func(in map[string]any) any { q, _ := in["query"].(string); return a.describe(q) }},
		{Name: "airport", Description: "Weather report and forecast, runways in use, and recent take-offs, landings and go-arounds.", Parameters: map[string]any{},
			Run: func(map[string]any) any {
				w := a.Weather.Report()
				events, _ := a.History.Events(0, 15, "")
				var recent []string
				for _, e := range events {
					recent = append(recent, fmt.Sprintf("%s ago: %s", time.Since(e.At).Round(time.Minute), e.Text))
				}
				return map[string]any{"metar": w.METAR, "taf": w.TAF, "runways_in_use": a.Status().Runways, "recent": recent, "utc": time.Now().UTC().Format("15:04")}
			}},
		{Name: "radio", Description: "What was recently said on the radio, newest first. Text is present only if transcription is on.",
			Parameters: map[string]any{"query": text("words to look for, or empty")},
			Run: func(in map[string]any) any {
				q, _ := in["query"].(string)
				list, _ := a.History.Transmissions(0, 30, q)
				var out []string
				for _, t := range list {
					if t.Text != "" {
						out = append(out, fmt.Sprintf("%s ago, %s %.3f: %s", time.Since(t.At).Round(time.Second), t.Name, float64(t.Freq)/1e6, t.Text))
					}
				}
				return out
			}},
	}
}

// describe gives the model aircraft in words with units, so that nothing has
// to be guessed. Unknown values are left out.
func (a *App) describe(query string) any {
	home := a.Area().Home
	query = strings.ToLower(strings.ReplaceAll(query, " ", ""))
	list := a.Traffic.All()
	var hits []traffic.Aircraft
	for _, ac := range list {
		all := strings.ToLower(strings.ReplaceAll(strings.Join([]string{ac.Callsign, ac.Reg, strings.ReplaceAll(ac.Reg, "-", ""), ac.Type, ac.TypeName, ac.Airline, ac.Phase, ac.Squawk}, "|"), " ", ""))
		if strings.Contains(all, query) && time.Since(ac.Seen) < 90*time.Second {
			hits = append(hits, ac)
		}
	}
	sortByDistance(hits)
	out := []map[string]any{}
	for _, ac := range hits[:min(len(hits), 40)] {
		m := map[string]any{"callsign": atc.Label(ac), "phase": ac.Phase}
		put := func(k, v string) {
			if v != "" {
				m[k] = v
			}
		}
		put("airline", ac.Airline)
		put("type", strings.TrimSpace(ac.Type+" "+ac.TypeName))
		put("registration", ac.Reg)
		put("runway", ac.Runway)
		put("squawk", ac.Squawk)
		if l, ok := ref.AirlineOf(ac.Callsign); ok {
			put("spoken_as", l.Radio+" "+ac.Callsign[3:])
		}
		if ac.OnGround != nil && *ac.OnGround {
			m["altitude"] = "on the ground"
		} else if ac.Alt != nil {
			m["altitude_ft"] = *ac.Alt
		}
		if ac.VRate != nil {
			m["vertical_speed_fpm"] = *ac.VRate
		}
		if ac.GS != nil {
			m["ground_speed_kt"] = math.Round(*ac.GS)
		}
		if ac.TAS != nil {
			m["true_airspeed_kt"] = math.Round(*ac.TAS)
		}
		if ac.Track != nil {
			m["track_deg_true"] = math.Round(*ac.Track)
		}
		if ac.SelAlt != nil {
			m["selected_altitude_ft"] = *ac.SelAlt
		}
		if ac.Lat != nil && home.Ident != "" {
			m["miles_from_airport"] = math.Round(10*ref.Distance(home.Lat, home.Lon, *ac.Lat, *ac.Lon)) / 10
			m["bearing_from_airport"] = math.Round(ref.Bearing(home.Lat, home.Lon, *ac.Lat, *ac.Lon))
			m["course_to_airport"] = math.Round(ref.Bearing(*ac.Lat, *ac.Lon, home.Lat, home.Lon))
			m["position_age_s"] = math.Round(time.Since(ac.PosAt).Seconds())
		}
		out = append(out, m)
	}
	return map[string]any{"matching": len(hits), "in_range": len(list), "aircraft": out}
}

func sortByDistance(l []traffic.Aircraft) {
	far := func(a traffic.Aircraft) float64 {
		if a.Distance == nil {
			return math.Inf(1)
		}
		return *a.Distance
	}
	for i := 1; i < len(l); i++ {
		for j := i; j > 0 && far(l[j]) < far(l[j-1]); j-- {
			l[j], l[j-1] = l[j-1], l[j]
		}
	}
}

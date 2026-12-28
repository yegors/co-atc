// Package cloud borrows aircraft data from the internet for stations without
// a 1090 MHz radio. It is second choice by design: slower, coarser, and
// dependent on others. The source is adsb.lol (https://api.adsb.lol/docs,
// data under ODbL), whose format several other networks share.
package cloud

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/yegors/co-atc/internal/traffic"
)

var base = "https://api.adsb.lol/v2/point/%.3f/%.3f/%d"

var client = &http.Client{Timeout: 10 * time.Second}

// Aircraft returns what is known around a point.
func Aircraft(ctx context.Context, lat, lon float64, nm int) ([]traffic.Report, error) {
	q, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf(base, lat, lon, nm), nil)
	if err != nil {
		return nil, err
	}
	q.Header.Set("User-Agent", "co-atc")
	res, err := client.Do(q)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", q.URL.Host, res.Status)
	}
	var v struct {
		AC []struct {
			Hex      string   `json:"hex"`
			Flight   string   `json:"flight"`
			Category string   `json:"category"`
			Squawk   string   `json:"squawk"`
			Alt      any      `json:"alt_baro"` // feet, or "ground"
			Lat      *float64 `json:"lat"`
			Lon      *float64 `json:"lon"`
			GS       *float64 `json:"gs"`
			Track    *float64 `json:"track"`
			IAS      *float64 `json:"ias"`
			TAS      *float64 `json:"tas"`
			Mach     *float64 `json:"mach"`
			Heading  *float64 `json:"mag_heading"`
			QNH      *float64 `json:"nav_qnh"`
			Rate     *float64 `json:"baro_rate"`
			SelAlt   *float64 `json:"nav_altitude_mcp"`
			Version  *int     `json:"version"`
			NIC      *int     `json:"nic"`
			NACp     *int     `json:"nac_p"`
			SIL      *int     `json:"sil"`
			Type     string   `json:"type"` // adsb_icao, tisb_icao, mlat ...
			Seen     float64  `json:"seen"`
			SeenPos  float64  `json:"seen_pos"`
		} `json:"ac"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&v); err != nil {
		return nil, err
	}
	now := time.Now()
	whole := func(f *float64) *int {
		if f == nil {
			return nil
		}
		n := int(*f)
		return &n
	}
	var out []traffic.Report
	for _, a := range v.AC {
		addr, ok := traffic.ParseHex(a.Hex)
		if !ok || strings.HasPrefix(a.Hex, "~") { // "~" marks addresses that are not aircraft registrations
			continue
		}
		r := traffic.Report{Addr: addr, Callsign: strings.TrimSpace(a.Flight), Category: a.Category, Squawk: a.Squawk, Lat: a.Lat, Lon: a.Lon,
			GS: a.GS, Track: a.Track, IAS: a.IAS, TAS: a.TAS, Mach: a.Mach, Heading: a.Heading, QNH: a.QNH, VRate: whole(a.Rate), SelAlt: whole(a.SelAlt),
			Version: a.Version, NIC: a.NIC, NACp: a.NACp, SIL: a.SIL,
			Seen: now.Add(-time.Duration(a.Seen * float64(time.Second))), PosAt: now.Add(-time.Duration(a.SeenPos * float64(time.Second)))}
		for _, l := range []string{"tisb", "adsr", "mlat"} {
			if strings.HasPrefix(a.Type, l) {
				r.Link = l
			}
		}
		switch alt := a.Alt.(type) {
		case float64:
			ground := false
			r.Alt, r.OnGround = whole(&alt), &ground
		case string:
			ground := alt == "ground"
			r.OnGround = &ground
		}
		out = append(out, r)
	}
	return out, nil
}

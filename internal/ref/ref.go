package ref

import (
	"encoding/csv"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yegors/co-atc/assets"
)

// Airframe is what the register says about a transponder address.
type Airframe struct {
	Reg      string `json:"reg,omitempty"`
	Type     string `json:"type,omitempty"`      // ICAO code, B738
	TypeName string `json:"type_name,omitempty"` // BOEING 737-800
	Owner    string `json:"owner,omitempty"`
}

// Lookup finds an airframe by address.
func Lookup(addr uint32) (Airframe, bool) {
	key := fmt.Sprintf("%06X", addr)
	db := assets.Aircraft
	// Binary search over the text itself: the file is sorted.
	lo, hi := 0, len(db)
	for lo < hi {
		mid := (lo + hi) / 2
		start := strings.LastIndexByte(db[lo:mid], '\n') + 1 + lo
		end := strings.IndexByte(db[start:], '\n')
		if end < 0 {
			end = len(db)
		} else {
			end += start
		}
		line := db[start:end]
		switch k := line[:min(6, len(line))]; {
		case k == key:
			f := strings.Split(strings.TrimSpace(line), ";")
			for len(f) < 7 {
				f = append(f, "")
			}
			return Airframe{Reg: f[1], Type: f[2], TypeName: f[4], Owner: f[6]}, true
		case k < key:
			lo = min(end+1, hi)
		default:
			hi = start
		}
	}
	return Airframe{}, false
}

type Airline struct{ Name, Radio string }

// corrections replace entries that are out of date in the OpenFlights list.
var corrections = map[string]Airline{
	"ROU": {"Air Canada Rouge", "ROUGE"},
	"POE": {"Porter Airlines", "PORTER"},
	"SWR": {"Swiss", "SWISS"},
	"PDT": {"Piedmont Airlines", "PIEDMONT"},
	"LXJ": {"Flexjet", "FLEXJET"},
}

var airlines = sync.OnceValue(func() map[string]Airline {
	m := map[string]Airline{}
	r := csv.NewReader(strings.NewReader(assets.Airlines))
	r.FieldsPerRecord, r.LazyQuotes = -1, true
	for {
		f, err := r.Read()
		if len(f) >= 8 && len(f[4]) == 3 {
			if old, dup := m[f[4]]; !dup || f[7] == "Y" || old.Name == "" {
				m[f[4]] = Airline{f[1], f[5]}
			}
		}
		if err != nil && f == nil {
			for code, a := range corrections {
				m[code] = a
			}
			return m
		}
	}
})

// AirlineOf returns the operator of a flight such as ACA123.
func AirlineOf(callsign string) (Airline, bool) {
	if len(callsign) < 4 || callsign[3] < '0' || callsign[3] > '9' {
		return Airline{}, false
	}
	a, ok := airlines()[callsign[:3]]
	return a, ok
}

// Runway is one end of a strip: the direction aircraft land and take off.
type Runway struct {
	Name     string  `json:"name"`
	Lat      float64 `json:"lat"` // landing threshold
	Lon      float64 `json:"lon"`
	EndLat   float64 `json:"end_lat"`
	EndLon   float64 `json:"end_lon"`
	Course   float64 `json:"course"` // true
	LengthFt float64 `json:"length_ft"`
	WidthFt  float64 `json:"width_ft"`
}

type Frequency struct {
	Type string  `json:"type"`
	Name string  `json:"name"`
	MHz  float64 `json:"mhz"`
}

type Airport struct {
	Ident       string      `json:"ident"`
	IATA        string      `json:"iata,omitempty"`
	Name        string      `json:"name"`
	City        string      `json:"city,omitempty"`
	Kind        string      `json:"kind"`
	Lat         float64     `json:"lat"`
	Lon         float64     `json:"lon"`
	ElevationFt float64     `json:"elevation_ft"`
	Runways     []Runway    `json:"runways,omitempty"`
	Frequencies []Frequency `json:"frequencies,omitempty"`
}

type Navaid struct {
	Ident string  `json:"ident"`
	Name  string  `json:"name"`
	Type  string  `json:"type"`
	KHz   float64 `json:"khz"`
	Lat   float64 `json:"lat"`
	Lon   float64 `json:"lon"`
	// Outages are filled in from notices, where those are available.
	Outages []Outage `json:"outages,omitempty"`
}

// Outage is a notice that a navaid is out of service.
type Outage struct {
	NOTAM     string    `json:"notam"`
	Part      string    `json:"part"` // what is out: a VOR-DME may still have its DME
	From      time.Time `json:"from,omitzero"`
	To        time.Time `json:"to,omitzero"`
	Estimated bool      `json:"estimated,omitempty"` // the end is a guess; it lasts until a new notice
	Permanent bool      `json:"permanent,omitempty"`
	Active    bool      `json:"active"` // now
	Text      string    `json:"text"`
}

// table reads a CSV file with a header row.
func table(text string, row func(get func(string) string)) {
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord, r.LazyQuotes, r.ReuseRecord = -1, true, true
	head, err := r.Read()
	if err != nil {
		return
	}
	col := make(map[string]int, len(head))
	for i, h := range head {
		col[strings.Clone(h)] = i
	}
	for {
		f, err := r.Read()
		if f == nil && err != nil {
			return
		}
		row(func(name string) string {
			if i, ok := col[name]; ok && i < len(f) {
				return f[i]
			}
			return ""
		})
	}
}

func num(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }

// Area is the surroundings of a station.
type Area struct {
	Home    Airport   `json:"home"`
	Nearby  []Airport `json:"nearby"`
	Navaids []Navaid  `json:"navaids"`
	// Declination is the angle from true to magnetic north, east positive.
	Declination float64 `json:"declination"`
	// NOTAMsAt is when the notices behind the navaids' outages were read;
	// without it nothing is known about them.
	NOTAMsAt time.Time `json:"notams_at,omitzero"`
}

var ErrUnknownAirport = errors.New("unknown airport")

// Around loads an airport and what lies within some distance of it.
func Around(ident string, nm float64) (Area, error) {
	var a Area
	ident = strings.ToUpper(strings.TrimSpace(ident))
	var all []Airport
	table(assets.Airports, func(get func(string) string) {
		kind := get("type")
		if kind == "closed" || kind == "balloonport" {
			return
		}
		p := Airport{Ident: strings.Clone(get("ident")), IATA: strings.Clone(get("iata_code")), Name: strings.Clone(get("name")), City: strings.Clone(get("municipality")),
			Kind: strings.Clone(kind), Lat: num(get("latitude_deg")), Lon: num(get("longitude_deg")), ElevationFt: num(get("elevation_ft"))}
		if p.Ident == ident {
			a.Home = p
		}
		all = append(all, p)
	})
	if ident == "" || a.Home.Ident == "" {
		return a, fmt.Errorf("%w: %q", ErrUnknownAirport, ident)
	}
	near := map[string]*Airport{ident: &a.Home}
	for _, p := range all {
		if p.Ident != ident && Distance(a.Home.Lat, a.Home.Lon, p.Lat, p.Lon) < nm {
			a.Nearby = append(a.Nearby, p)
		}
	}
	for i := range a.Nearby {
		near[a.Nearby[i].Ident] = &a.Nearby[i]
	}
	table(assets.Runways, func(get func(string) string) {
		p := near[get("airport_ident")]
		if p == nil || get("closed") == "1" || get("le_latitude_deg") == "" || get("he_latitude_deg") == "" {
			return
		}
		lat1, lon1, lat2, lon2 := num(get("le_latitude_deg")), num(get("le_longitude_deg")), num(get("he_latitude_deg")), num(get("he_longitude_deg"))
		// The course comes from the coordinates; the listed heading is rounded.
		c := Bearing(lat1, lon1, lat2, lon2)
		add := func(name string, la, lo, ela, elo, course, displaced float64) {
			la, lo = Project(la, lo, course, displaced/6076.12)
			p.Runways = append(p.Runways, Runway{strings.Clone(name), la, lo, ela, elo, course, num(get("length_ft")), num(get("width_ft"))})
		}
		add(get("le_ident"), lat1, lon1, lat2, lon2, c, num(get("le_displaced_threshold_ft")))
		add(get("he_ident"), lat2, lon2, lat1, lon1, Wrap(c+180), num(get("he_displaced_threshold_ft")))
	})
	table(assets.Frequencies, func(get func(string) string) {
		if p := near[get("airport_ident")]; p != nil {
			p.Frequencies = append(p.Frequencies, Frequency{strings.Clone(get("type")), strings.Clone(get("description")), num(get("frequency_mhz"))})
		}
	})
	table(assets.Navaids, func(get func(string) string) {
		n := Navaid{strings.Clone(get("ident")), strings.Clone(get("name")), strings.Clone(get("type")), num(get("frequency_khz")), num(get("latitude_deg")), num(get("longitude_deg")), nil}
		if Distance(a.Home.Lat, a.Home.Lon, n.Lat, n.Lon) < nm {
			a.Navaids = append(a.Navaids, n)
		}
	})
	a.Declination = math.Round(100*Declination(a.Home.Lat, a.Home.Lon, a.Home.ElevationFt, time.Now())) / 100
	sort.Slice(a.Nearby, func(i, j int) bool { return a.Nearby[i].Ident < a.Nearby[j].Ident })
	return a, nil
}

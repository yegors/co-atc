// Package acars reads what aircraft and the ground write to each other. ACARS
// itself only carries characters; every sender has formats of its own for
// them: flight computers (ARINC 702A), controllers (ARINC 622, FANS 1/A),
// condition monitoring, airlines. Formats known only from watching them are
// marked as inferred.
package acars

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Fact is one thing a message says. Guess marks values whose meaning was
// concluded from traffic, not from a published format.
type Fact struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Guess bool   `json:"guess,omitempty"`
}

// Meaning is a message in the terms of aviation.
type Meaning struct {
	Kind    string   `json:"kind"`    // atc, position, movement, weather, performance, maintenance, link, company, private
	Title   string   `json:"title"`   // what sort of message it is
	Summary string   `json:"summary"` // what it says, in one line
	System  string   `json:"system,omitempty"`
	Facts   []Fact   `json:"facts,omitempty"`
	Lat     *float64 `json:"lat,omitempty"`
	Lon     *float64 `json:"lon,omitempty"`
	Open    string   `json:"open,omitempty"` // the text after unpacking
}

func (m *Meaning) add(name, value string) {
	if value = strings.TrimSpace(value); value != "" {
		m.Facts = append(m.Facts, Fact{Name: name, Value: value})
	}
}
func (m *Meaning) guess(name, value string) {
	if value = strings.TrimSpace(value); value != "" {
		m.Facts = append(m.Facts, Fact{name, value, true})
	}
}
func (m *Meaning) at(lat, lon float64) {
	if math.Abs(lat) <= 90 && math.Abs(lon) <= 180 && (lat != 0 || lon != 0) {
		m.Lat, m.Lon = &lat, &lon
		m.add("Position", spot(lat, lon))
	}
}
func spot(lat, lon float64) string {
	one := func(v float64, w int, a, b string) string {
		if v < 0 {
			a, v = b, -v
		}
		m := math.Round(v*600) / 10
		return fmt.Sprintf("%s%0*d°%04.1f′", a, w, int(m/60), math.Mod(m, 60))
	}
	return one(lat, 2, "N", "S") + " " + one(lon, 3, "E", "W")
}

// Reader knows airports, to tell routes from other letters.
type Reader struct {
	Airport func(code string) (name string, ok bool) // ICAO or IATA
}

// labels: kind and title of ACARS labels in common use.
var labels = map[string][2]string{
	"_d": {"link", "Acknowledgement"}, "Q0": {"link", "Link test"}, "SQ": {"link", "Ground station ID"}, "SA": {"link", "Media advisory"},
	"QA": {"movement", "OUT, fuel report"}, "QB": {"movement", "OFF"}, "QC": {"movement", "ON"}, "QD": {"movement", "IN, fuel report"}, "QE": {"movement", "OUT, fuel and destination"}, "QF": {"movement", "OFF, destination"}, "QG": {"movement", "OUT, return IN"}, "QH": {"movement", "OUT"}, "QK": {"movement", "ON"}, "QL": {"movement", "IN"}, "QM": {"movement", "IN, fuel"}, "QN": {"movement", "Diversion"}, "QP": {"movement", "OUT"}, "QQ": {"movement", "OFF"}, "QR": {"movement", "ON"}, "QS": {"movement", "IN"}, "QT": {"movement", "OUT, return IN"},
	"A9": {"weather", "ATIS"}, "B9": {"weather", "ATIS request"}, "5D": {"weather", "ATIS request"}, "5U": {"weather", "Weather request"}, "31": {"company", "Airline message"}, "32": {"company", "Airline message"},
	"A3": {"atc", "Departure clearance"}, "B3": {"atc", "Departure clearance request"}, "B4": {"atc", "Departure clearance readback"}, "A4": {"atc", "Departure clearance"}, "A1": {"atc", "Oceanic clearance"}, "B1": {"atc", "Oceanic clearance request"}, "B2": {"atc", "Oceanic clearance readback"}, "A6": {"atc", "ADS-C request"}, "B6": {"atc", "ADS-C report"}, "AA": {"atc", "CPDLC"}, "BA": {"atc", "CPDLC"}, "A0": {"atc", "ATC logon"}, "B0": {"atc", "ATC logon"},
	"54": {"company", "Voice contact request"}, "HX": {"link", "Undelivered message"}, "5Z": {"company", "Airline message"}, "80": {"company", "Airline message"}, "RA": {"company", "Uplink to the crew"}, "C1": {"company", "Uplink to the cockpit printer"}, "10": {"company", "Airline message"}, "MA": {"company", "Compressed message (MIAM)"}, "H1": {"company", "Avionics message"},
}

var systems = map[string]string{
	"M1": "FMC, left", "M2": "FMC, right", "M3": "FMC, centre", "MD": "FMC", "DF": "Condition monitoring (ACMS/DFDAU)", "CF": "Central maintenance", "T1": "Central maintenance", "T8": "Engine monitoring", "WO": "Weather observation", "PS": "Keyboard display unit", "EI": "Electronic flight bag", "TT": "Cabin terminal", "S1": "Satcom",
}

var system = regexp.MustCompile(`^(?:- )?#([A-Z][A-Z0-9])B?`)

// Read explains a whole message, parts already joined.
func (r Reader) Read(label, text string, down bool) Meaning {
	m := Meaning{Kind: "company", Title: "Airline message"}
	if l, ok := labels[label]; ok {
		m.Kind, m.Title = l[0], l[1]
	}
	text = strings.TrimSpace(text)
	if s := system.FindStringSubmatch(text); s != nil {
		if m.System = systems[s[1]]; m.System == "" {
			m.System = "Subsystem " + s[1]
		}
		text = text[len(s[0]):]
	}
	if label == "MA" {
		if len(text) > 5 && text[0] == 'T' && strings.IndexByte(text, '|') == len(text)-1 { // a header and no body
			m.Kind, m.Summary = "private", "Receipt for a compressed message"
			return m
		}
		if open, ok := inflate(strings.ReplaceAll(text, "\n", "")); ok {
			text, m.Open = open, open
		} else {
			m.Kind, m.Summary = "private", "Compressed, and part of it was not received"
			return m
		}
	}
	switch {
	case r.services(&m, text, down):
	case strings.HasPrefix(m.System, "FMC") && r.flightComputer(&m, text):
	case r.monitoring(&m, text):
	case label == "SA" && media(&m, text):
	case strings.HasPrefix(label, "Q") && len(label) == 2 && r.movement(&m, text):
	case r.company(&m, label, text):
	}
	if len(m.Facts) == 0 {
		r.route(&m, text)
	}
	if m.Summary == "" {
		m.Summary = r.short(&m, label, text)
	}
	return m
}

// short is the last resort: the readable beginning of a text.
func (r Reader) short(m *Meaning, label, text string) string {
	if text == "" {
		return ""
	}
	odd, letters := 0, 0
	for _, c := range text {
		if strings.ContainsRune("()[]{}<>;:!?\"'@#$%^&*_=+|\\~`", c) {
			odd++
		}
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			letters++
		}
	}
	if odd*8 > len(text) || m.Kind == "company" && (label == "37" || label == "17") {
		m.Kind = "private"
		return "Encoded with a private code of the airline"
	}
	for _, f := range m.Facts {
		if f.Name == "Route" {
			return m.Title + ", " + f.Value
		}
	}
	if letters*4 < len(text) {
		return "Data without a published format"
	}
	s := strings.Join(strings.Fields(text), " ")
	if len(s) > 110 {
		s = s[:110] + "…"
	}
	return s
}

/* ---- controllers ---- */

var (
	service  = regexp.MustCompile(`^(?:/?[AB][0-9A-Z] )?/?([A-Z0-9]{4,7})\.([A-Z][A-Z0-9]{2})([./\-].*|[A-Z0-9].*|)$`)
	centres  = map[string]string{"YYZ": "Toronto Centre", "YUL": "Montréal Centre", "YWG": "Winnipeg Centre", "YEG": "Edmonton Centre", "YVR": "Vancouver Centre", "YQM": "Moncton Centre", "YQX": "Gander", "USA": "FAA (US en route)", "KZN": "New York Oceanic", "NYC": "New York Oceanic", "SOU": "Shanwick Oceanic", "PIK": "Shanwick Oceanic", "ANC": "Anchorage Oceanic", "OAK": "Oakland Oceanic"}
	fir      = map[string]string{"CZYZ": "Toronto Centre", "CZUL": "Montréal Centre", "CZWG": "Winnipeg Centre", "CZEG": "Edmonton Centre", "CZVR": "Vancouver Centre", "CZQM": "Moncton Centre", "CZQX": "Gander", "KUSA": "FAA (US en route)", "EGGX": "Shanwick Oceanic"}
	hexTail  = regexp.MustCompile(`^[0-9A-F]+$`)
	afnField = regexp.MustCompile(`^(FMH|FPO|FCO|FAK|FCP|FCA|FRP)(.*)$`)
)

func (r Reader) services(m *Meaning, text string, down bool) bool {
	s := service.FindStringSubmatch(strings.ReplaceAll(text, "\n", ""))
	if s == nil {
		return false
	}
	unit, imi, rest := s[1], s[2], s[3]
	name := fir[unit]
	if name == "" && len(unit) == 7 {
		name = centres[unit[:3]]
	}
	if name == "" {
		name = unit
	}
	switch imi {
	case "AT1", "CR1", "CC1", "DR1":
		m.Kind, m.Title = "atc", "CPDLC"
		m.add("Unit", name)
		b := []byte(nil)
		if len(rest) >= 11 && hexTail.MatchString(rest[7:]) {
			b = unhex(rest[7:])
		}
		if len(b) < 2 || !sum622(imi+rest[:7], b) {
			m.Summary = "Damaged: the checksum does not match"
			return true
		}
		b = b[:len(b)-2]
		who := "Crew"
		if !down {
			who = "Controller"
		}
		switch imi {
		case "CR1":
			m.Title, m.Summary = "CPDLC connection", name+" asks to connect CPDLC"
		case "CC1":
			m.Title, m.Summary = "CPDLC connection", "CPDLC connected with "+name
		case "DR1":
			m.Title, m.Summary = "CPDLC connection", "CPDLC with "+name+" ended"
		}
		if len(b) == 0 {
			return true
		}
		c, ok := readCPDLC(b, down)
		if !ok {
			if m.Summary == "" {
				m.Summary = "Intact, but in a form this program cannot read"
			}
			return true
		}
		if m.Summary == "" {
			m.Summary = who + ": " + strings.Join(c.phrases, " / ")
		}
		m.add("Message", strings.Join(c.phrases, "\n"))
		m.add("Sent", c.time+"Z")
		m.add("Message number", strconv.Itoa(c.id))
		if c.ref >= 0 {
			m.add("Answers message", strconv.Itoa(c.ref))
		}
	case "AFN":
		m.Kind, m.Title = "atc", "ATC data link logon"
		m.add("Unit", name)
		if len(rest) > 4 {
			rest = rest[:len(rest)-4]
		}
		var apps []string
		for _, f := range strings.Split(rest, "/") {
			p := afnField.FindStringSubmatch(f)
			if p == nil {
				continue
			}
			v := strings.Split(p[2], ",")
			switch p[1] {
			case "FMH":
				m.add("Flight", v[0])
				if len(v) > 4 {
					m.add("Sent", clock(v[4]))
				}
			case "FPO":
				if lat, lon, ok := place(v[0]); ok {
					m.at(lat, lon)
				}
			case "FCO":
				apps = append(apps, map[string]string{"ATC": "CPDLC", "ADS": "ADS-C"}[v[0]])
			case "FAK":
				m.Title = "ATC data link logon answer"
				if len(v) > 1 {
					m.add("Answer", map[string]string{"0": "accepted", "00": "accepted"}[v[0]])
				}
			case "FCP", "FCA":
				m.Title = "Handover to another data link centre"
				m.add("Next centre", v[0])
			}
		}
		if len(apps) > 0 {
			m.add("Offers", strings.Join(apps, ", "))
			m.Summary = "Logs on to " + name + " for " + strings.Join(apps, " and ")
		} else {
			m.Summary = m.Title + ", " + name
		}
	case "ADS", "DIS":
		m.Kind, m.Title = "atc", "ADS-C"
		m.add("Unit", name)
		m.Summary = map[bool]string{true: "Automatic position report to ", false: "Position reports requested by "}[down] + name
	case "TI2":
		m.Kind = "weather"
		if down {
			m.Title = "ATIS request"
			if p := regexp.MustCompile(`^/\d*([A-Z]{4})([ADE])`).FindStringSubmatch(rest); p != nil {
				kind := map[string]string{"A": "arrival", "D": "departure", "E": "en route"}[p[2]]
				m.Summary = "Requests " + kind + " ATIS for " + r.named(p[1])
				m.add("Airport", r.named(p[1]))
				m.add("ATIS", kind)
			}
			return true
		}
		m.Title = "ATIS"
		m.Summary = strings.TrimLeft(rest, "/")
	default:
		return false
	}
	return true
}

/* ---- flight computers ---- */

func (r Reader) flightComputer(m *Meaning, text string) bool {
	text = strings.ReplaceAll(text, "\n", "")
	if len(text) < 8 {
		return false
	}
	if hexTail.MatchString(text[len(text)-4:]) {
		text = text[:len(text)-4] // checksum
	}
	parts := strings.Split(text, "/")
	kind, first := parts[0], ""
	if len(kind) > 3 {
		kind, first = kind[:3], kind[3:]
	}
	ok := true
	switch kind {
	case "POS":
		m.Kind, m.Title = "position", "FMC position report"
		v := append(strings.Split(first, ","), make([]string, 11)...)
		if lat, lon, ok := place(v[0]); ok {
			m.at(lat, lon)
		}
		fl := level(v[3])
		m.add("Over", strings.TrimSpace(v[1]+" "+clock(v[2])))
		m.add("Level", fl)
		m.add("Next", strings.TrimSpace(v[4]+" "+clock(v[5])))
		m.add("Then", v[6])
		m.add("Outside air", celsius(v[7]))
		m.add("Wind", wind(v[8]))
		m.guess("Fuel on board", tenths(v[9]))
		if v[1] != "" {
			m.Summary = join("Over "+v[1], "at "+clock(v[2]), fl)
			if v[4] != "" {
				m.Summary += ", next " + strings.TrimSpace(v[4]+" at "+clock(v[5]))
			}
		}
	case "PRG":
		m.Kind, m.Title = "position", "FMC progress report"
	case "FPN":
		m.Kind, m.Title = "performance", "Flight plan"
		if p := regexp.MustCompile(`:DA:([A-Z]{4}):AA:([A-Z]{4})`).FindStringSubmatch(text); p != nil {
			m.add("Route", p[1]+" → "+p[2])
			m.Summary = "Flight plan " + p[1] + " → " + p[2]
		}
		if _, f, ok := strings.Cut(text, ":F:"); ok {
			m.add("Via", strings.NewReplacer("..", " DCT ", ".", " ").Replace(f))
		}
	case "REJ":
		m.Kind, m.Title, m.Summary = "performance", "FMC reply", "FMC rejected an uplink"
		m.add("Refers to", map[string]string{"REQ": "a request", "POS": "a position request", "FPN": "a flight plan", "PWI": "forecast winds", "LDI": "take-off data", "PER": "performance data"}[first[:min(3, len(first))]])
	case "RES":
		m.Kind, m.Title, m.Summary = "performance", "FMC reply", "FMC accepted an uplink"
		what := map[string]string{"PWI": "forecast winds", "FPN": "a flight plan", "LDI": "take-off data", "PER": "performance data", "REQ": "a request"}[first[:min(3, len(first))]]
		if what != "" {
			m.add("Loaded", what)
			m.Summary = "FMC loaded " + what
		}
	case "REQ":
		m.Kind, m.Title = "performance", "FMC request"
		what := map[string]string{"PWI": "forecast winds", "FPN": "a flight plan", "LDI": "take-off data", "PER": "performance data", "POS": "a position report"}[first[:min(3, len(first))]]
		m.Summary = "FMC requests " + what
		if what == "" {
			m.Summary = "FMC sends a request"
		}
	default:
		ok = false
	}
	for _, p := range parts[1:] {
		if len(p) < 3 {
			continue
		}
		v := append(strings.Split(p[2:], ","), "", "", "", "")
		switch p[:2] {
		case "FN":
			m.add("Flight", v[0])
		case "TS":
			m.add("Sent", clock(v[0]))
		case "DT":
			m.add("Destination", r.named(v[0]))
			m.add("Runway", v[1])
			m.guess("Fuel at landing", tenths(v[2]))
			m.add("ETA", clock(v[3]))
			if kind == "PRG" {
				m.Summary = join("ETA", v[0], clock(v[3]))
				if v[1] != "" {
					m.Summary += ", runway " + v[1]
				}
			}
		case "PR":
			if kind == "PRG" {
				m.guess("Level", level(v[2]))
			}
		}
	}
	return ok
}

/* ---- condition monitoring and maintenance ---- */

var airbus = map[string]string{"001": "Engine cruise report", "002": "Cruise performance report", "003": "Entry report", "004": "Take-off report", "005": "Report on request", "006": "Engine gas path advisory", "007": "Engine mechanical advisory", "009": "Engine divergence report", "010": "Engine start report", "011": "Engine run-up report", "013": "APU report", "014": "APU report", "015": "Load report (hard landing)", "019": "Air conditioning report"}

// ata names the chapters that maintenance messages are numbered by.
var ata = map[string]string{"21": "Air conditioning", "22": "Autoflight", "23": "Communications", "24": "Electrical power", "25": "Cabin equipment", "26": "Fire protection", "27": "Flight controls", "28": "Fuel", "29": "Hydraulics", "30": "Ice protection", "31": "Instruments and recording", "32": "Landing gear", "33": "Lights", "34": "Navigation", "35": "Oxygen", "36": "Bleed air", "38": "Water and waste", "42": "Integrated avionics", "44": "Cabin systems", "45": "Central maintenance", "46": "Information systems", "47": "Fuel tank inerting", "49": "APU", "52": "Doors", "70": "Engine", "71": "Powerplant", "72": "Engine", "73": "Engine fuel", "74": "Ignition", "75": "Engine air", "76": "Engine controls", "77": "Engine indicating", "78": "Thrust reversers", "79": "Engine oil", "80": "Engine starting"}

var (
	airbusHead = regexp.MustCompile(`^A3\d\d,\d{6},.*?/REP(\d{3})`)
	airbusID   = regexp.MustCompile(`/CC([A-Z0-9-]+),([A-Z]{3}\d{2}),(\d{6}),([A-Z]{4}),([A-Z]{4}),`)
	airbusAir  = regexp.MustCompile(`/CE([N\d]?\d{3}),(\d{5}),(\d{3}),(\d{3}),(\d{4}),(\d{3}),`)
	airbusEng  = regexp.MustCompile(`/E[CE](\d{6}),`)
	headTitle  = regexp.MustCompile(`/H03,\s*([^/]+?)\s*/`)
	fault      = regexp.MustCompile(`MSG (\d{2})(\d{5}) ([A-Z])`)
	trigger    = regexp.MustCompile(`([A-Z][A-Z_]{2,})_#?\d+\((\d\d:\d\d:\d\d)\)`)
	noaBoeing  = regexp.MustCompile(`^(TKO|ENG|CRZ|APU|STA)[A-Z]{2}-[A-Z]{3}`)
	acmsPos    = regexp.MustCompile(`^POS[A-Z0-9 ]+?\s([A-Z]{4})([A-Z]{4})\d{6}(\d{6})[\s\S]*?W([NS][\d ]{5,6}\s?[EW][\d ]{6,7})\s?(\d{6})(\d{5})([- ]\d{3})\d{0,2}\s?(\d{2,3})\s?(\d{2,3})`)
)

func (r Reader) monitoring(m *Meaning, text string) bool {
	flat := strings.ReplaceAll(text, "\n", "")
	if a := airbusHead.FindStringSubmatch(flat); a != nil {
		m.Kind, m.Title = "performance", airbus[a[1]]
		if m.Title == "" {
			m.Title = "Aircraft condition report " + a[1]
		}
		m.System = "Condition monitoring (ACMS)"
		m.add("Aircraft", flat[:4])
		m.add("Report", a[1])
		if h := headTitle.FindStringSubmatch(flat); h != nil && strings.TrimSpace(h[1]) != "" {
			m.Title = h[1]
		}
		r.route(m, flat)
		if c := airbusID.FindStringSubmatch(flat); c != nil {
			m.add("Recorded", c[2]+" "+clock(c[3]))
		}
		m.Summary = m.Title
		if len(m.Facts) > 2 && m.Facts[2].Name == "Route" {
			m.Summary += ", " + m.Facts[2].Value
		}
		if c := airbusAir.FindStringSubmatch(flat); c != nil {
			alt, _ := strconv.Atoi(c[2])
			cas, _ := strconv.Atoi(c[3])
			gw, _ := strconv.ParseFloat(c[5], 64)
			cg, _ := strconv.ParseFloat(c[6], 64)
			m.add("Altitude", fmt.Sprintf("%d ft", alt))
			m.add("Airspeed", fmt.Sprintf("%d kt, Mach .%s", cas, c[4]))
			if t, err := strconv.ParseFloat(strings.Replace(c[1], "N", "-", 1), 64); err == nil {
				m.add("Total air temperature", fmt.Sprintf("%.1f °C", t/10))
			}
			m.add("Gross weight", fmt.Sprintf("%.1f t", gw/100))
			m.add("Centre of gravity", fmt.Sprintf("%.1f%%", cg/10))
			m.Summary += fmt.Sprintf(", %d ft, Mach .%s, %.1f t", alt, c[4], gw/100)
		}
		var esn []string
		for _, e := range airbusEng.FindAllStringSubmatch(flat, 4) {
			esn = append(esn, e[1])
		}
		m.add("Engine serials", strings.Join(esn, ", "))
		return true
	}
	if f := fault.FindAllStringSubmatch(text, -1); f != nil {
		m.Kind, m.Title = "maintenance", "Fault report"
		r.route(m, flat)
		var names []string
		for _, v := range f {
			n := ata[v[1]]
			if n == "" {
				n = "Chapter " + v[1]
			}
			m.add("Fault "+v[1]+v[2], n+" (ATA "+v[1]+")")
			if !strings.Contains(strings.Join(names, ","), n) {
				names = append(names, n)
			}
		}
		m.Summary = fmt.Sprintf("%d maintenance messages: %s", len(f), strings.Join(names, ", "))
		if len(f) == 1 {
			m.Summary = "Maintenance message: " + names[0]
		}
		return true
	}
	if p := acmsPos.FindStringSubmatch(text); p != nil {
		m.Kind, m.Title = "position", "Position report"
		m.add("Route", p[1]+" → "+p[2])
		if lat, lon, ok := place(p[4]); ok {
			m.at(lat, lon)
		}
		alt, _ := strconv.Atoi(p[6])
		m.add("At", clock(p[5]))
		m.add("Altitude", fmt.Sprintf("%d ft", alt))
		m.add("Outside air", celsius(strings.Replace(p[7], " ", "", 1)))
		m.add("Wind", wind(fmt.Sprintf("%03s%s", p[8], p[9])))
		m.Summary = fmt.Sprintf("%s → %s, %d ft at %s", p[1], p[2], alt, clock(p[5]))
		return true
	}
	if m.System == "" {
		return false
	}
	switch t := trigger.FindStringSubmatch(flat); {
	case t != nil:
		m.Kind, m.Title = "performance", "Engine event report"
		what := strings.ToLower(strings.ReplaceAll(t[1], "_", " "))
		if t[1] == "ITT" {
			what = "engine temperature (ITT)"
		}
		m.add("Trigger", what)
		m.add("At", t[2]+"Z")
		r.route(m, flat)
		m.Summary = "Engine data recorded on " + what + " at " + t[2][:5] + "Z"
		return true
	case noaBoeing.MatchString(flat):
		m.Kind, m.Title = "performance", map[string]string{"TKO": "Take-off report", "ENG": "Engine report", "CRZ": "Cruise report", "APU": "APU report", "STA": "Engine start report"}[flat[:3]]
	case strings.HasPrefix(m.System, "Condition"):
		m.Kind, m.Title = "performance", "Condition monitoring report"
	case strings.HasPrefix(m.System, "Central"):
		m.Kind, m.Title = "maintenance", "Maintenance report"
	case strings.HasPrefix(m.System, "Engine"):
		m.Kind, m.Title = "performance", "Engine report"
	default:
		return false
	}
	r.route(m, flat)
	m.Summary = m.Title
	for _, f := range m.Facts {
		if f.Name == "Route" {
			m.Summary += ", " + f.Value
		}
	}
	return true
}

/* ---- links, movements, airlines ---- */

func media(m *Meaning, text string) bool {
	if len(text) < 10 || text[0] != '0' {
		return false
	}
	name := map[byte]string{'V': "VHF ACARS", 'S': "Satcom", 'H': "HF", '2': "VDL mode 2", 'X': "Inmarsat", 'I': "Iridium", 'G': "Globalstar", 'C': "ICO satcom"}
	state := map[byte]string{'E': "established", 'L': "lost"}[text[1]]
	if state == "" || name[text[2]] == "" {
		return false
	}
	m.Summary = name[text[2]] + " link " + state + " at " + clock(text[3:9])
	m.add("Link", name[text[2]]+", "+state)
	var left []string
	links, _, _ := strings.Cut(text[9:], "/")
	for i := range links {
		if n := name[links[i]]; n != "" {
			left = append(left, n)
		}
	}
	m.add("Available", strings.Join(left, ", "))
	return true
}

func (r Reader) movement(m *Meaning, text string) bool {
	if len(text) < 8 {
		return false
	}
	from, to := text[:4], text[4:8]
	if _, ok := r.airport(from); !ok {
		return false
	}
	m.add("From", r.named(from))
	route := from
	if _, ok := r.airport(to); ok {
		m.add("To", r.named(to))
		route += " → " + to
	}
	m.Summary = m.Title + ", " + route
	if t := regexp.MustCompile(`^.{8}\D*(\d{4})`).FindStringSubmatch(text); t != nil && clock(t[1]) != "" {
		m.add("Time", clock(t[1]))
		m.Summary += " at " + clock(t[1])
	}
	return true
}

var (
	jazzETA    = regexp.MustCompile(`^(EAA|ETA) +([A-Z]{2}\d+)/\d+/\d+ +([A-Z]{3}) +(\d{4})Z`)
	acOps      = regexp.MustCompile(`([A-Z]{2}\d{3,4})/\d+/\d+ +([A-Z]{3}) +([A-Z]{3}) +(\d{3}) +(\d{4})Z`)
	acPos      = regexp.MustCompile(`^AGFSR ([A-Z]{2}\d+)/\d+/\d+/([A-Z]{3})([A-Z]{3})/(\d{4})Z/(\d+)/([\d.]+[NS] ?[\d.]+[EW])/(\d+)\s*/`)
	acWind     = regexp.MustCompile(`/([MP]) ?(\d+)/(\d{3})(\d{3})/`)
	porterOver = regexp.MustCompile(`^POS (\w+) +/(\d{4})/(\d+)/FL(\d{3})/(\d{3})(\d{3})`)
	porterPos  = regexp.MustCompile(`^(\d{6}),[\w-]+/\w+,(N[\d.]+ W[\d.]+),\d*,\s*(\d+),\s*(\d+),(\d{3})(\d{3})`)
	flairPos   = regexp.MustCompile(`^(\d{6}),(\d+),(\d{4}),\s*(\d+),([NS] ?[\d.]+ [EW] ?[\d.]+)`)
	routePos   = regexp.MustCompile(`^([A-Z]{4}),([A-Z]{4}),(\d{2})(\d{4}), ?(-? ?[\d.]+),(-? ?[\d.]+),(\d+),(\d+), *([\d.]+), *(\d+)`)
	wxr        = regexp.MustCompile(`^WXR\d*\s+([A-Z]{4})`)
)

var (
	freePos  = regexp.MustCompile(`(?s)^\d{3}(N\d{5}W\d{6})(\d{3})\s+(\S.*)$`)
	datedPos = regexp.MustCompile(`^\d{3}PR\d{2}(\d{6})(N\d{4}\.\dW\d{5}\.\d)`)
)

// company reads formats of single airlines, worked out from what their
// aircraft were doing at the time.
func (r Reader) company(m *Meaning, label, text string) bool {
	pos := func(s string) {
		m.Kind, m.Title = "position", "Position report"
		if lat, lon, ok := place(s); ok {
			m.at(lat, lon)
		}
	}
	switch {
	case jazzETA.MatchString(text):
		v := jazzETA.FindStringSubmatch(text)
		m.Kind, m.Title = "movement", "Arrival estimate"
		m.add("Flight", v[2])
		m.add("Destination", r.named(v[3]))
		m.add("ETA", clock(v[4]))
		m.Summary = "ETA " + v[3] + " " + clock(v[4])
	case porterOver.MatchString(text):
		v := porterOver.FindStringSubmatch(text)
		pos("")
		m.add("Over", v[1]+" "+clock(v[2]))
		m.add("Level", level(v[4]))
		m.add("Wind", wind(v[5]+v[6]))
		m.guess("Fuel on board", v[3]+" lb")
		m.Summary = "Over " + v[1] + " at " + clock(v[2]) + ", " + level(v[4]) + ", wind " + wind(v[5]+v[6])
	case porterPos.MatchString(text):
		v := porterPos.FindStringSubmatch(text)
		pos(v[2])
		m.add("At", clock(v[1]))
		m.add("Level", level(v[4]))
		m.add("Wind", wind(v[5]+v[6]))
		m.guess("Fuel on board", v[3]+" lb")
		m.Summary = fmt.Sprintf("%s at %s, wind %s", level(v[4]), clock(v[1]), wind(v[5]+v[6]))
	case acPos.MatchString(text):
		v := acPos.FindStringSubmatch(text)
		pos(v[6])
		m.add("Flight", v[1])
		m.add("Route", v[2]+" → "+v[3])
		m.add("At", clock(v[4]))
		m.guess("Level", level(v[7]))
		if w := acWind.FindStringSubmatch(text); w != nil {
			m.guess("Outside air", celsius(w[1]+w[2]))
			m.guess("Wind", wind(w[3]+w[4]))
		}
		m.Summary = fmt.Sprintf("%s → %s, %s at %s", v[2], v[3], level(v[7]), clock(v[4]))
	case acOps.MatchString(text):
		v := acOps.FindStringSubmatch(text)
		m.Kind, m.Title = "movement", "Flight progress"
		m.add("Flight", v[1])
		m.add("Route", v[2]+" → "+v[3])
		m.guess("Aircraft", "fin "+v[4])
		m.guess("ETA", clock(v[5]))
		m.Summary = v[2] + " → " + v[3] + ", ETA " + clock(v[5])
	case flairPos.MatchString(text):
		v := flairPos.FindStringSubmatch(text)
		pos(v[5])
		m.add("At", clock(v[1]))
		m.add("Altitude", v[2]+" ft")
		m.guess("ETA", clock(v[3]))
		m.guess("Fuel on board", strings.Replace(tenths(v[4]), "thousand kg or lb", "t", 1))
		m.Summary = v[2] + " ft at " + clock(v[1]) + ", ETA " + clock(v[3])
	case routePos.MatchString(text):
		v := routePos.FindStringSubmatch(text)
		m.Kind, m.Title = "position", "Position report"
		m.add("Route", v[1]+" → "+v[2])
		lat, e1 := strconv.ParseFloat(strings.ReplaceAll(v[5], " ", ""), 64)
		lon, e2 := strconv.ParseFloat(strings.ReplaceAll(v[6], " ", ""), 64)
		if e1 == nil && e2 == nil {
			m.at(lat, lon)
		}
		m.add("At", clock(v[4]))
		m.add("Altitude", v[7]+" ft")
		m.guess("Airspeed", v[8]+" kt")
		m.guess("Heading", v[9]+"°")
		m.guess("Fuel on board", v[10]+" kg")
		m.Summary = v[1] + " → " + v[2] + ", " + v[7] + " ft at " + clock(v[4])
	case freePos.MatchString(text):
		// A message typed by the crew, with the position the computer puts before it.
		v := freePos.FindStringSubmatch(text)
		m.Title = "Message from the crew"
		if lat, lon, ok := place(v[1]); ok {
			m.at(lat, lon)
		}
		m.guess("Level", level(v[2]))
		m.Summary = strings.Join(strings.Fields(v[3]), " ")
	case datedPos.MatchString(text):
		v := datedPos.FindStringSubmatch(text)
		pos(v[2])
		m.add("At", clock(v[1]))
		m.Summary = "Position report at " + clock(v[1])
	case wxr.MatchString(text):
		v := wxr.FindStringSubmatch(text)
		m.Kind, m.Title = "weather", "Weather request"
		m.add("Airport", r.named(v[1]))
		m.Summary = "Requests weather for " + r.named(v[1])
	default:
		return false
	}
	return true
}

/* ---- small things ---- */

func (r Reader) airport(code string) (string, bool) {
	if r.Airport == nil {
		return "", false
	}
	return r.Airport(code)
}

func (r Reader) named(code string) string {
	if n, ok := r.airport(code); ok && n != "" {
		return code + " " + n
	}
	return code
}

var pair = regexp.MustCompile(`([A-Z]{4})[ /,]?([A-Z]{4})`)

// route finds two airports next to each other.
func (r Reader) route(m *Meaning, text string) {
	for i := 0; i+8 <= len(text); i++ {
		if i > 0 && (text[i-1] >= 'A' && text[i-1] <= 'Z' || text[i-1] == '-') {
			continue
		}
		p := pair.FindStringSubmatchIndex(text[i:min(len(text), i+9)])
		if p == nil || p[0] != 0 {
			continue
		}
		from, to := text[i+p[2]:i+p[3]], text[i+p[4]:i+p[5]]
		_, ok1 := r.airport(from)
		_, ok2 := r.airport(to)
		if ok1 && ok2 && from != to {
			m.add("Route", from+" → "+to)
			return
		}
	}
}

func join(s ...string) string {
	var out []string
	for _, v := range s {
		if v = strings.TrimSpace(v); v != "" && v != "at" {
			out = append(out, v)
		}
	}
	return strings.Join(out, " ")
}

// clock writes hhmm or hhmmss with a colon; anything else gives nothing.
func clock(s string) string {
	if len(s) != 4 && len(s) != 6 {
		return ""
	}
	h, e1 := strconv.Atoi(s[:2])
	n, e2 := strconv.Atoi(s[2:4])
	if e1 != nil || e2 != nil || h > 23 || n > 59 {
		return ""
	}
	if len(s) == 6 {
		return s[:2] + ":" + s[2:4] + ":" + s[4:] + "Z"
	}
	return s[:2] + ":" + s[2:] + "Z"
}

// level writes hundreds of feet the way pilots do.
func level(s string) string {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 || n > 600 {
		return ""
	}
	if n < 180 {
		return fmt.Sprintf("%d ft", n*100)
	}
	return fmt.Sprintf("FL%03d", n)
}

func celsius(s string) string {
	s = strings.NewReplacer("M", "-", "P", "", "N", "-").Replace(s)
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < -99 || n > 60 {
		return ""
	}
	return fmt.Sprintf("%d °C", n)
}

// wind reads dddss or dddsss: direction and knots.
func wind(s string) string {
	s = strings.ReplaceAll(s, " ", "0")
	if len(s) < 5 {
		return ""
	}
	d, e1 := strconv.Atoi(s[:3])
	k, e2 := strconv.Atoi(s[3:])
	if e1 != nil || e2 != nil || d > 360 || k > 300 {
		return ""
	}
	return fmt.Sprintf("%03d°/%d kt", d, k)
}

func tenths(s string) string {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%.1f thousand kg or lb", float64(n)/10)
}

var coord = regexp.MustCompile(`^([NS]?) ?([\d.]+) ?([NS]?) ?([EW]?) ?([\d.]+) ?([EW]?)$`)

// place reads the many ways to write a position: N43395W079209 (degrees,
// minutes, tenths), N4335.86 W07922.00, 4339.2N 7959.2W, N 43.306 W 79.361.
func place(s string) (lat, lon float64, ok bool) {
	p := coord.FindStringSubmatch(strings.TrimSpace(s))
	if p == nil || p[1]+p[3] == "" || p[4]+p[6] == "" {
		return 0, 0, false
	}
	one := func(v string, whole int) (float64, bool) {
		dot := strings.IndexByte(v, '.')
		if dot >= 0 && dot <= whole { // degrees with decimals
			if dot < whole-1 && dot < 2 {
				return 0, false
			}
			d, err := strconv.ParseFloat(v, 64)
			return d, err == nil
		}
		if dot >= 0 { // the last two digits before the point are minutes
			whole = dot - 2
		}
		if len(v) < whole+2 {
			return 0, false
		}
		d, e1 := strconv.ParseFloat(v[:whole], 64)
		m := v[whole:]
		if dot < 0 && len(m) > 2 {
			m = m[:2] + "." + m[2:]
		}
		n, e2 := strconv.ParseFloat(m, 64)
		return d + n/60, e1 == nil && e2 == nil && n < 60
	}
	lat, ok1 := one(p[2], 2)
	lon, ok2 := one(p[5], 3)
	if p[1]+p[3] == "S" {
		lat = -lat
	}
	if p[4]+p[6] == "W" {
		lon = -lon
	}
	return lat, lon, ok1 && ok2
}

/* ---- joining the parts of a long message ---- */

// Part is one block as received. Number is three characters for the message
// and a letter for the block.
type Part struct {
	Reg, Number, Text string
	More              bool
	Time              time.Time
}

// Joiner puts long messages together again.
type Joiner struct{ open map[string]*pile }

type pile struct {
	parts map[byte]Part
	last  byte // letter of the final block, 0 if not heard
	at    time.Time
	id    int64
}

// Add takes a block and returns the message as known so far. id is the one
// given with the first block. again tells that this block was heard before.
func (j *Joiner) Add(p Part, id int64) (first int64, text string, have int, missing, again bool) {
	if j.open == nil {
		j.open = map[string]*pile{}
	}
	for k, v := range j.open {
		if p.Time.Sub(v.at) > 10*time.Minute {
			delete(j.open, k)
		}
	}
	if len(p.Number) != 4 || p.Reg == "" {
		return id, p.Text, 1, p.More, false
	}
	key, letter := p.Reg+p.Number[:3], p.Number[3]
	x := j.open[key]
	if x == nil {
		x = &pile{parts: map[byte]Part{}, id: id}
		j.open[key] = x
	}
	if o, ok := x.parts[letter]; ok {
		if o.Text == p.Text {
			again = true
		} else { // the number was used again for something new
			x = &pile{parts: map[byte]Part{}, id: id}
			j.open[key] = x
		}
	}
	x.parts[letter], x.at = p, p.Time
	if !p.More {
		x.last = letter
	}
	top := x.last
	for l := range x.parts {
		top = max(top, l)
	}
	head := system.FindString(p.Text)
	missing = x.last == 0
	for l := byte('A'); l <= top; l++ {
		q, ok := x.parts[l]
		if !ok {
			missing = true
			if text != "" {
				text += "\n[part missing]\n"
			}
			continue
		}
		t := q.Text
		if text != "" { // every block repeats the name of the system
			t = strings.TrimPrefix(t, head)
		}
		text += t
	}
	return x.id, text, len(x.parts), missing, again
}

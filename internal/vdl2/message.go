package vdl2

import (
	"regexp"
	"strings"
	"unicode"
)

// Message is what a frame says, in terms people can read.
type Message struct {
	Kind   string `json:"kind"`             // text, ack, link, atn, other
	Title  string `json:"title"`            // what it is, in plain words
	Label  string `json:"label,omitempty"`  // ACARS label
	Reg    string `json:"reg,omitempty"`    // registration
	Flight string `json:"flight,omitempty"` // as in the message, for example AC0432
	Number string `json:"number,omitempty"` // of the message
	Text   string `json:"text,omitempty"`
	More   bool   `json:"more,omitempty"` // another part follows
	Down   bool   `json:"down"`           // from the aircraft
}

// labels gives common ACARS labels a meaning. Airlines use many more in ways
// of their own.
var labels = map[string]string{
	"_d": "Received, thank you", "Q0": "Link test", "SQ": "Ground station introduces itself", "SA": "Which data link is in use",
	"H1": "Report from the aircraft's own systems", "5Z": "Airline operations", "80": "Airline operations", "81": "Airline operations", "RA": "Message for the crew", "C1": "Message for the cockpit printer",
	"QA": "Left the gate, fuel report", "QB": "Took off", "QC": "Landed", "QD": "Arrived at the gate, fuel report", "QE": "Left the gate", "QF": "Took off", "QG": "Left the gate again", "QH": "Out again", "QK": "Landed", "QL": "Arrived at the gate", "QM": "Arrived at the gate", "QN": "Diversion", "QP": "Left the gate", "QQ": "Took off", "QR": "Landed", "QS": "Arrived at the gate", "QT": "Out and back",
	"A9": "Airport information (ATIS)", "B9": "Asks for airport information (ATIS)", "A3": "Departure clearance", "B3": "Asks for departure clearance", "B4": "Accepts the departure clearance", "A1": "Oceanic clearance", "B1": "Asks for oceanic clearance", "B2": "Reads back the oceanic clearance",
	"A6": "Controller asks for position reports", "B6": "Position report to controllers", "AA": "Message from the controller", "BA": "Message to the controller", "A0": "Data link sign-on answer", "B0": "Data link sign-on to controllers",
	"10": "Free text", "11": "Free text", "12": "Free text", "13": "Free text", "14": "Free text", "15": "Position report", "16": "Position and weather", "17": "Position report", "20": "Position report", "21": "Position report", "22": "Position report", "30": "Airline message", "36": "Airline message", "37": "Airline message", "44": "Position report", "4T": "Airline message", "83": "Position report", "57": "Position report",
	"2Z": "Airline message", "32": "Weather or route", "33": "Weather or route", "7A": "Engine data", "MA": "Compressed airline message", "54": "Talk to the company by voice", "5D": "ATIS request", "5U": "Asks for weather", "1L": "Off message", "26": "Weather or schedule", "HX": "Could not deliver",
}

var flightNo = regexp.MustCompile(`^[A-Z0-9]{2}[0-9]{3,4}[A-Z]?$`)

// Read interprets a frame.
func Read(f Frame) Message {
	m := Message{Down: f.From.Aircraft, Kind: "other", Title: "Something this program cannot read"}
	d := f.Data
	switch {
	case len(d) >= 16 && d[0] == 0xff && d[1] == 0xff && d[2] == 1:
		acars(&m, d[3:])
	case f.Control&1 == 1 && f.Control&3 == 1:
		m.Kind, m.Title = "ack", map[byte]string{0: "Received, go on", 1: "Received, but wait", 2: "Please repeat", 3: "Please repeat one part"}[f.Control>>2&3]
	case f.Control&3 == 3:
		m.Kind = "link"
		switch f.Control &^ 0x10 {
		case 0xaf:
			m.Title = "Agrees how to talk with a ground station"
			if m.Down {
				m.Title = "Looks for the best ground station"
			}
			if f.To.All {
				m.Title = "Ground station announces itself"
			}
			m.Text = exchange(d)
		case 0x43:
			m.Title = "Ends the link"
		case 0x0f:
			m.Title = "No link here"
		case 0x63:
			m.Title = "Link accepted"
		case 0xe3:
			m.Title = "Test"
		default:
			m.Title = "Link management"
		}
	case f.Control&1 == 0 && len(d) > 0:
		m.Kind, m.Title = "atn", "Controller and pilot data link (ATN)"
	}
	return m
}

func acars(m *Message, d []byte) {
	b := make([]byte, len(d))
	for i, v := range d {
		b[i] = v & 0x7f // the top bit is parity
	}
	m.Reg = strings.Trim(string(b[1:8]), ". ")
	m.Label = string(b[9:11])
	if m.Label[1] == 0x7f {
		m.Label = m.Label[:1] + "d"
	}
	id := b[11]
	m.Kind = "text"
	text := b[12:]
	end := len(text)
	for i, v := range text {
		if v == 0x03 || v == 0x17 {
			end, m.More = i, v == 0x17
			break
		}
	}
	text = text[:end]
	if len(text) > 0 && text[0] == 0x02 {
		text = text[1:]
	}
	if id >= '0' && id <= '9' { // from an aircraft: number and flight come first
		m.Down = true
		if len(text) >= 10 {
			m.Number, m.Flight = strings.TrimSpace(string(text[:4])), strings.TrimSpace(string(text[4:10]))
			if !flightNo.MatchString(m.Flight) {
				m.Flight = strings.TrimLeft(m.Flight, "0 ")
			}
			text = text[10:]
		}
	}
	m.Text = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || r >= ' ' && r < 0x7f {
			return r
		}
		return -1
	}, strings.ReplaceAll(string(text), "\r\n", "\n")))
	m.Title = labels[m.Label]
	if m.Title == "" {
		m.Title = "Airline message"
	}
	if m.Label == "_d" || m.Label == "Q0" || m.Text == "" && m.Label == "_d" {
		m.Kind = "ack"
	}
	if strings.HasPrefix(m.Label, "Q") && m.Label != "Q0" && len(m.Text) >= 8 {
		if from, to := m.Text[:4], m.Text[4:8]; letters(from) && letters(to) {
			m.Title += ", " + from + " to " + to
		}
	}
}

func letters(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return !unicode.IsUpper(r) }) < 0
}

// exchange finds readable parts in the parameters stations swap to set up a
// link: airports and names.
func exchange(d []byte) string {
	var found []string
	for i := 0; i+2 < len(d); i++ {
		n := int(d[i+1])
		if (d[i] == 0x83 || d[i] == 0xc1 || d[i] == 0xc0 || d[i] == 0x40) && n%4 == 0 && n >= 4 && n <= 48 && i+2+n <= len(d) {
			ok := true
			for k := i + 2; k+4 <= i+2+n; k += 4 {
				ok = ok && letters(string(d[k:k+4]))
			}
			if ok {
				for k := i + 2; k+4 <= i+2+n; k += 4 {
					found = append(found, string(d[k:k+4]))
				}
				i += 1 + n
			}
		}
	}
	return strings.Join(found, " ")
}

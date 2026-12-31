package vdl2

import (
	"regexp"
	"strings"
	"unicode"
)

// Message is what a frame says, in terms people can read.
type Message struct {
	Kind   string `json:"kind"`             // text, ack, link, atn, other
	Title  string `json:"title"`            // what it is
	Label  string `json:"label,omitempty"`  // ACARS label
	Reg    string `json:"reg,omitempty"`    // registration
	Flight string `json:"flight,omitempty"` // as in the message, for example AC0432
	Number string `json:"number,omitempty"` // of the message
	Text   string `json:"text,omitempty"`
	More   bool   `json:"more,omitempty"` // another part follows
	Down   bool   `json:"down"`           // from the aircraft
}

var flightNo = regexp.MustCompile(`^[A-Z0-9]{2}[0-9]{3,4}[A-Z]?$`)

// Read interprets a frame.
func Read(f Frame) Message {
	m := Message{Down: f.From.Aircraft, Kind: "other", Title: "Unreadable frame"}
	d := f.Data
	switch {
	case len(d) >= 16 && d[0] == 0xff && d[1] == 0xff && d[2] == 1:
		acars(&m, d[3:])
	case f.Control&1 == 1 && f.Control&3 == 1:
		m.Kind, m.Title = "ack", map[byte]string{0: "RR, acknowledge", 1: "RNR, receiver not ready", 2: "REJ, repeat request", 3: "SREJ, repeat request"}[f.Control>>2&3]
	case f.Control&3 == 3:
		m.Kind = "link"
		switch f.Control &^ 0x10 {
		case 0xaf:
			m.Title = "XID, link parameters"
			if m.Down {
				m.Title = "XID, link or handoff request"
			}
			if f.To.All {
				m.Title = "XID, ground station beacon"
			}
			m.Text = exchange(d)
		case 0x43:
			m.Title = "DISC, link closed"
		case 0x0f:
			m.Title = "DM, not connected"
		case 0x63:
			m.Title = "UA, link accepted"
		case 0xe3:
			m.Title = "TEST"
		default:
			m.Title = "Link management"
		}
	case f.Control&1 == 0 && len(d) > 0:
		m.Kind, m.Title = "atn", "ATN data (CPDLC over ATN)"
	}
	return m
}

// Text reads an ACARS message, from its mode character on. It looks the same
// through a satellite.
func Text(d []byte) (m Message) {
	if len(d) >= 13 {
		acars(&m, d)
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
	m.Title = "ACARS " + m.Label
	if m.Label == "_d" || m.Label == "Q0" || m.Text == "" && m.Label == "_d" {
		m.Kind = "ack"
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

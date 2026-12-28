package modes

import (
	"fmt"
	"math"
	"strings"
)

// Part is a run of bits in a message and what it means in plain words.
type Part struct {
	From  int    `json:"from"` // first bit, counting from 0
	Bits  int    `json:"bits"`
	Group string `json:"group"` // frame, who, what, altitude, position, speed, check, spare
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
	Plain string `json:"plain"` // what it is for
}

var formats = map[int][2]string{
	0:  {"ACAS reply", "Another aircraft's collision warning system asked how high this one is."},
	4:  {"Altitude reply", "A radar asked: how high are you?"},
	5:  {"Identity reply", "A radar asked: which code did the controller give you?"},
	11: {"All-call reply", "The aircraft says its address, so that radars and other aircraft find it."},
	16: {"ACAS reply, long", "Two aircraft's collision warning systems agree on how high they are."},
	17: {"ADS-B", "The aircraft tells everyone, without being asked."},
	18: {"TIS-B, ADS-R or ground", "A ground station or vehicle, or a ground station repeating what it knows of an aircraft."},
	20: {"Comm-B, altitude", "A radar asked how high the aircraft is, and for a page of its instruments."},
	21: {"Comm-B, identity", "A radar asked for the controller's code, and for a page of the aircraft's instruments."},
}

func number(v int) string {
	s := fmt.Sprint(max(v, -v))
	if len(s) > 3 {
		s = s[:len(s)-3] + "," + s[len(s)-3:]
	}
	if v < 0 {
		s = "-" + s
	}
	return s
}

func feet(v *int) string {
	if v == nil {
		return "not given"
	}
	return number(*v) + " ft"
}

func show(v *float64, format string) string {
	if v == nil {
		return "not given"
	}
	return fmt.Sprintf(format, *v)
}

// Topic names the kind of message as the standards do.
func Topic(m Message) string {
	switch tc := m.TypeCode; {
	case m.DF != 17 && m.DF != 18:
		if n, ok := formats[m.DF]; ok {
			return n[0]
		}
		return fmt.Sprintf("DF%d", m.DF)
	case tc >= 1 && tc <= 4:
		return "Identification"
	case tc >= 5 && tc <= 8:
		return "Surface position"
	case tc >= 9 && tc <= 18:
		return "Airborne position"
	case tc >= 20 && tc <= 22:
		return "Airborne position, GNSS"
	case tc == 19:
		return "Airborne velocity"
	case tc == 28:
		return "Aircraft status"
	case tc == 29:
		return "Target state"
	case tc == 31:
		return "Operational status"
	}
	return fmt.Sprintf("Type %d", m.TypeCode)
}

// Brief gives the values in a message in the shortest usual form.
func Brief(m Message) string {
	var s []string
	add := func(f string, a ...any) { s = append(s, fmt.Sprintf(f, a...)) }
	if m.DF >= 20 && m.DF <= 21 { // the reply does not name its register; it was recognised
		switch {
		case m.Callsign != "":
			add("BDS 2,0")
		case m.SelAlt != nil:
			add("BDS 4,0")
		case m.Roll != nil:
			add("BDS 5,0")
		case m.Mach != nil:
			add("BDS 6,0")
		}
	}
	if m.Callsign != "" {
		add("%s", m.Callsign)
	}
	if m.Category != "" {
		add("CAT %s", m.Category)
	}
	if m.Squawk != "" {
		add("SQ %s", m.Squawk)
	}
	if m.Altitude != nil {
		add("ALT %s", number(*m.Altitude))
	}
	if m.GeomAlt != nil {
		add("GNSS ALT %s", number(*m.GeomAlt))
	}
	if m.OnGround != nil && *m.OnGround {
		add("GND")
	}
	val := func(name string, v *float64, format string) {
		if v != nil {
			add(name+" "+format, *v)
		}
	}
	val("GS", m.Speed, "%.0f")
	val("TRK", m.Track, "%03.0f")
	val("HDG", m.Heading, "%03.0f")
	val("IAS", m.IAS, "%.0f")
	val("TAS", m.TAS, "%.0f")
	val("M", m.Mach, "%.3f")
	if m.BaroRate != nil {
		add("VS %+d", *m.BaroRate)
	} else if m.GeomRate != nil {
		add("VS %+d GNSS", *m.GeomRate)
	}
	if m.GeomDelta != nil {
		add("GNSS-BARO %+d", *m.GeomDelta)
	}
	val("ROLL", m.Roll, "%+.0f")
	if m.SelAlt != nil {
		add("SEL ALT %s", number(*m.SelAlt))
	}
	val("SEL HDG", m.SelHeading, "%03.0f")
	val("QNH", m.QNH, "%.1f")
	if m.Emergency != nil && *m.Emergency != 0 {
		add("EMERGENCY %d", *m.Emergency)
	}
	if m.Ident {
		add("IDENT")
	}
	if m.Alert {
		add("ALERT")
	}
	if m.Version != nil {
		add("V%d", *m.Version)
	}
	if m.NACp != nil {
		add("NACp %d", *m.NACp)
	}
	if m.SIL != nil {
		add("SIL %d", *m.SIL)
	}
	if m.NIC != nil && m.CPR != nil {
		add("NIC %d", *m.NIC)
	}
	if m.CPR != nil {
		add("CPR %s", map[bool]string{true: "odd", false: "even"}[m.CPR.Odd])
	}
	if m.Relay != "" {
		add("%s", map[string]string{"tisb": "TIS-B", "adsr": "ADS-R"}[m.Relay])
	}
	return strings.Join(s, "  ")
}

// Explain takes a frame apart.
func Explain(f Frame) []Part {
	m, d := Decode(f), f.Data
	df := m.DF
	var out []Part
	at := 0
	add := func(bits int, group, name, value, plain string) {
		out = append(out, Part{at, bits, group, name, value, plain})
		at += bits
	}
	get := func(bits int) uint32 { return field(d, at+1, bits) }
	fm := formats[df]
	add(5, "frame", "Downlink format (DF)", fmt.Sprintf("%d: %s", df, fm[0]), fm[1])
	address := func() {
		add(24, "who", "ICAO address", fmt.Sprintf("%06X", f.Addr), "A number that belongs to this airframe alone, everywhere in the world, like a car's chassis number.")
	}
	check := func() {
		if df == 11 || df == 17 || df == 18 {
			add(24, "check", "Parity", "correct", "Computed from all the other bits. If noise had changed even one, it would not match, and the message would be thrown away.")
		} else {
			add(24, "who", "Address and parity (AP)", fmt.Sprintf("%06X", f.Addr), "The aircraft's address mixed with a checksum. It only comes out as a known aircraft if every bit arrived right.")
		}
	}
	yes := func(b bool, y, n string) string {
		if b {
			return y
		}
		return n
	}
	status := func() {
		names := []string{"in the air", "on the ground", "in the air, code changed", "on the ground, code changed", "code changed", "pressed IDENT", "", ""}
		add(3, "what", "Flight status", names[get(3)], "In the air or on the ground, and whether the crew just changed the code or pressed the button a controller asked for.")
		add(5, "spare", "Downlink request", "", "Housekeeping between the radar and the aircraft.")
		add(6, "spare", "Utility message", "", "Which radar this answer belongs to.")
	}
	switch df {
	case 0, 16:
		add(1, "what", "Vertical status", yes(get(1) == 1, "on the ground", "in the air"), "In the air or on the ground.")
		add(13, "spare", "ACAS capability", "", "What the aircraft's collision warning system can do.")
		add(13, "altitude", "Altitude", feet(m.Altitude), "Height by air pressure, as the altimeter shows it with the standard setting.")
		if df == 16 {
			add(56, "spare", "ACAS message (MV)", "", "What the two systems agreed on. Usually empty, because nothing is wrong.")
		}
		check()
	case 4, 5, 20, 21:
		status()
		if df == 4 || df == 20 {
			add(13, "altitude", "Altitude", feet(m.Altitude), "Height by air pressure, as the altimeter shows it with the standard setting.")
		} else {
			add(13, "what", "Squawk", m.Squawk, "Four digits the controller asked the crew to set, also called squawk. 7700 means emergency.")
		}
		if len(d) == 14 {
			value := "a page this program does not recognise"
			switch {
			case m.Callsign != "":
				value = "flight name " + m.Callsign
			case m.SelAlt != nil:
				value = "autopilot set to " + feet(m.SelAlt)
			case m.TAS != nil:
				value = fmt.Sprintf("true airspeed %.0f kt, bank %s", *m.TAS, show(m.Roll, "%.0f°"))
			case m.Heading != nil:
				value = fmt.Sprintf("nose to %.0f°, airspeed %s", *m.Heading, show(m.IAS, "%.0f kt"))
			}
			add(56, "speed", "Comm-B register (BDS)", value, "Radars can ask for pages of flight data. The answer does not say which page it is, so this program works it out from what makes sense.")
		}
		check()
	case 11:
		add(3, "what", "Capability (CA)", yes(get(3) == 4, "on the ground", yes(get(3) == 5, "in the air", "")), "What the transponder can do, and often whether the aircraft flies.")
		address()
		check()
	case 17, 18:
		add(3, "what", "Capability (CA)", yes(get(3) == 4, "on the ground", yes(get(3) == 5, "in the air", "")), "What the transponder can do, and often whether the aircraft flies.")
		address()
		explainExtended(m, get, add)
		if at < 88 {
			add(88-at, "spare", "Rest", "", "Details this program does not need, or empty.")
		}
		check()
	}
	return out
}

func explainExtended(m Message, get func(int) uint32, add func(int, string, string, string, string)) {
	tc := m.TypeCode
	add(5, "frame", "Type code (TC)", fmt.Sprintf("%d: %s", tc, Topic(m)), "What this message is about. An aircraft takes turns: position twice a second, speed twice a second, its name every five seconds.")
	switch {
	case tc >= 1 && tc <= 4:
		add(3, "what", "Category", sizes[m.Category], "How heavy the aircraft is. Heavy ones leave stronger wakes, so others keep more distance.")
		for i := 0; i < 8; i++ {
			c := callsignLetter(get(6))
			add(6, "who", fmt.Sprintf("Letter %d", i+1), c, "One letter or digit of the flight's name. The crew types it in before departure.")
		}
	case tc >= 5 && tc <= 8:
		add(7, "speed", "Ground speed", show(m.Speed, "%.0f kt"), "Speed over the ground while taxiing. Slow speeds get finer steps.")
		add(1, "spare", "Track valid", "", "Whether the next number means anything.")
		add(7, "speed", "Track", show(m.Track, "%.0f°"), "Where the aircraft moves to, clockwise from true north.")
		explainPosition(m, get, add)
	case tc >= 9 && tc <= 18, tc >= 20 && tc <= 22:
		add(2, "what", "Surveillance status", map[uint32]string{0: "none", 1: "emergency", 2: "code changed", 3: "pressed IDENT"}[get(2)], "Whether something needs the controller's attention.")
		add(1, "spare", "NIC supplement B", "", "Part of how sure the aircraft is about its position.")
		if tc <= 18 {
			add(12, "altitude", "Altitude", feet(m.Altitude), "Height by air pressure, as the altimeter shows it with the standard setting.")
		} else {
			add(12, "altitude", "GNSS altitude", feet(m.GeomAlt), "Height measured by GPS rather than air pressure.")
		}
		explainPosition(m, get, add)
	case tc == 19:
		add(3, "frame", "Subtype", "", "Over the ground by GPS, or through the air by the instruments.")
		add(5, "spare", "Velocity accuracy (NACv)", "", "How good the speed is.")
		if m.Track != nil || m.Speed != nil {
			a := []float64{math.Sin(*orZero(m.Track)*math.Pi/180) * *orZero(m.Speed), math.Cos(*orZero(m.Track)*math.Pi/180) * *orZero(m.Speed)}
			side := func(v float64, p, n string) string {
				if v < 0 {
					return fmt.Sprintf("%.0f kt %s", -v, n)
				}
				return fmt.Sprintf("%.0f kt %s", v, p)
			}
			add(11, "speed", "East-west velocity", side(a[0], "east", "west"), "Speed is sent as two arrows, one to the side and one up the map. Together they give direction and speed.")
			add(11, "speed", "North-south velocity", side(a[1], "north", "south"), "The other arrow. "+fmt.Sprintf("Together: %.0f kt towards %03.0f°.", *orZero(m.Speed), *orZero(m.Track)))
		} else {
			add(11, "speed", "Heading", show(m.Heading, "%.0f°"), "Clockwise from magnetic north.")
			v, name := m.IAS, "indicated"
			if v == nil {
				v, name = m.TAS, "true"
			}
			add(11, "speed", "Airspeed", show(v, "%.0f kt "+name), "Speed through the air.")
		}
		rate := m.BaroRate
		if rate == nil {
			rate = m.GeomRate
		}
		v := "not given"
		if rate != nil {
			v = number(*rate) + " ft/min"
		}
		add(11, "altitude", "Vertical rate", v, "How fast the height changes. Above zero is climbing.")
		add(2, "spare", "Empty", "", "Not used yet.")
		v = "not given"
		if m.GeomDelta != nil {
			v = number(*m.GeomDelta) + " ft"
		}
		add(8, "altitude", "GNSS minus baro altitude", v, "The two disagree when the weather differs from the textbook. The difference reveals the air pressure.")
	case tc == 28 && m.Squawk != "":
		add(3, "frame", "Subtype", "", "Which status this is.")
		add(3, "what", "Emergency", yes0(m.Emergency), "The reason, if the crew declared an emergency.")
		add(13, "what", "Squawk", m.Squawk, "Four digits the controller asked the crew to set, also called squawk.")
	case tc == 29:
		add(4, "frame", "Subtype", "", "Which kind of status this is.")
		add(11, "altitude", "Selected altitude", feet(m.SelAlt), "Where the crew told the aircraft to go. It shows the plan before the aircraft moves.")
		add(9, "altitude", "QNH setting", show(m.QNH, "%.1f hPa"), "The air pressure the crew set their altimeter to.")
		add(10, "speed", "Selected heading", show(m.SelHeading, "%.0f°"), "The direction the crew told the aircraft to fly.")
		add(8, "spare", "Integrity and accuracy", "", "How sure the aircraft is about its position.")
	}
}

func yes0(v *int) string {
	if v == nil || *v == 0 {
		return "none"
	}
	return "declared"
}

func orZero(v *float64) *float64 {
	if v == nil {
		return new(float64)
	}
	return v
}

func explainPosition(m Message, get func(int) uint32, add func(int, string, string, string, string)) {
	add(1, "spare", "Time sync (T)", "", "Whether the position was taken exactly on a GPS second.")
	which := "even"
	if get(1) == 1 {
		which = "odd"
	}
	add(1, "position", "CPR format", which, "Positions are sent as a place within a grid square. Two grids of different size take turns, and only one spot on Earth fits both.")
	add(17, "position", "CPR latitude", fmt.Sprintf("%.1f%%", float64(get(17))/1310.72), "How far north inside the grid square, to about five metres.")
	add(17, "position", "CPR longitude", fmt.Sprintf("%.1f%%", float64(get(17))/1310.72), "How far east inside the grid square.")
}

func callsignLetter(v uint32) string {
	const set = "?ABCDEFGHIJKLMNOPQRSTUVWXYZ????? ???????????????0123456789??????"
	if c := set[v&63]; c != ' ' && c != '?' {
		return string(c)
	}
	return "blank"
}

var sizes = map[string]string{"": "not given", "A1": "light", "A2": "small", "A3": "large", "A4": "large, strong wake", "A5": "heavy", "A6": "fast and agile", "A7": "helicopter",
	"B1": "glider", "B2": "balloon", "B3": "parachutist", "B4": "ultralight", "B6": "drone", "B7": "spacecraft", "C1": "emergency vehicle", "C2": "service vehicle", "C3": "obstacle"}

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
	Plain string `json:"plain"` // what it is for, for people who are not engineers
}

var formats = map[int][2]string{
	0:  {"Collision warning answer", "Another aircraft's collision warning system asked how high this one is."},
	4:  {"Altitude reply", "A radar asked: how high are you?"},
	5:  {"Identity reply", "A radar asked: which code did the controller give you?"},
	11: {"Here I am", "The aircraft says its address, so that radars and other aircraft find it."},
	16: {"Collision warning answer, long", "Two aircraft's collision warning systems agree on how high they are."},
	17: {"ADS-B broadcast", "The aircraft tells everyone, without being asked."},
	18: {"Broadcast from the ground", "A ground station or vehicle, or a ground station repeating what it knows of an aircraft."},
	20: {"Altitude reply with data", "A radar asked how high the aircraft is, and for a page of its instruments."},
	21: {"Identity reply with data", "A radar asked for the controller's code, and for a page of the aircraft's instruments."},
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

// Topic names the kind of message in a few words.
func Topic(m Message) string {
	switch tc := m.TypeCode; {
	case m.DF != 17 && m.DF != 18:
		if n, ok := formats[m.DF]; ok {
			return n[0]
		}
		return "Unknown"
	case tc >= 1 && tc <= 4:
		return "Name"
	case tc >= 5 && tc <= 8:
		return "Position on the ground"
	case tc >= 9 && tc <= 18:
		return "Position in the air"
	case tc >= 20 && tc <= 22:
		return "Position, satellite height"
	case tc == 19:
		return "Speed and direction"
	case tc == 28:
		return "Status and emergencies"
	case tc == 29:
		return "Autopilot targets"
	case tc == 31:
		return "Equipment and accuracy"
	}
	return "Other"
}

// Sentence says what the message says, as a person would.
func Sentence(m Message) string {
	var s []string
	add := func(f string, a ...any) { s = append(s, fmt.Sprintf(f, a...)) }
	switch {
	case m.Callsign != "":
		add("My name is %s.", m.Callsign)
	case m.Squawk != "":
		add("My code from the controller is %s.", m.Squawk)
	}
	if m.Altitude != nil {
		add("I am at %s feet.", number(*m.Altitude))
	} else if m.OnGround != nil && *m.OnGround {
		add("I am on the ground.")
	}
	if m.CPR != nil {
		add("This is where I am.")
	}
	if m.Speed != nil && m.Track != nil {
		add("I move at %.0f knots towards %03.0f°.", *m.Speed, *m.Track)
	} else if m.Speed != nil {
		add("I move at %.0f knots.", *m.Speed)
	}
	if r := m.BaroRate; r != nil || m.GeomRate != nil {
		if r == nil {
			r = m.GeomRate
		}
		switch {
		case *r > 200:
			add("I climb %s feet per minute.", number(*r))
		case *r < -200:
			add("I descend %s feet per minute.", number(-*r))
		default:
			add("I hold my height.")
		}
	}
	if m.SelAlt != nil {
		add("My autopilot is set to %s feet.", number(*m.SelAlt))
	}
	if m.Heading != nil {
		add("My nose points to %03.0f°.", *m.Heading)
	}
	if m.Roll != nil && math.Abs(*m.Roll) > 3 {
		add("I am banking %.0f°.", math.Abs(*m.Roll))
	}
	if m.QNH != nil && len(s) < 3 {
		add("My altimeter is set to %.0f hPa.", *m.QNH)
	}
	if m.Emergency != nil && *m.Emergency != 0 {
		add("I have an emergency!")
	}
	if m.DF == 11 {
		add("I am here.")
	}
	if len(s) == 0 {
		return "I am here, and this is how my equipment is doing."
	}
	return strings.Join(s, " ")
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
	add(5, "frame", "Kind of message", fmt.Sprintf("%d: %s", df, fm[0]), fm[1])
	address := func() {
		add(24, "who", "Aircraft address", fmt.Sprintf("%06X", f.Addr), "A number that belongs to this airframe alone, everywhere in the world, like a car's chassis number.")
	}
	check := func() {
		if df == 11 || df == 17 || df == 18 {
			add(24, "check", "Checksum", "correct", "Computed from all the other bits. If noise had changed even one, it would not match, and the message would be thrown away.")
		} else {
			add(24, "who", "Address and checksum in one", fmt.Sprintf("%06X", f.Addr), "The aircraft's address mixed with a checksum. It only comes out as a known aircraft if every bit arrived right.")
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
		add(5, "spare", "Radar's wish", "", "Housekeeping between the radar and the aircraft.")
		add(6, "spare", "Radar housekeeping", "", "Which radar this answer belongs to.")
	}
	switch df {
	case 0, 16:
		add(1, "what", "Where", yes(get(1) == 1, "on the ground", "in the air"), "In the air or on the ground.")
		add(13, "spare", "Collision warning system", "", "What the aircraft's collision warning system can do.")
		add(13, "altitude", "Altitude", feet(m.Altitude), "Height by air pressure, as the altimeter shows it with the standard setting.")
		if df == 16 {
			add(56, "spare", "Collision warning data", "", "What the two systems agreed on. Usually empty, because nothing is wrong.")
		}
		check()
	case 4, 5, 20, 21:
		status()
		if df == 4 || df == 20 {
			add(13, "altitude", "Altitude", feet(m.Altitude), "Height by air pressure, as the altimeter shows it with the standard setting.")
		} else {
			add(13, "what", "Code from the controller", m.Squawk, "Four digits the controller asked the crew to set, also called squawk. 7700 means emergency.")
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
			add(56, "speed", "Page of instruments", value, "Radars can ask for pages of flight data. The answer does not say which page it is, so this program works it out from what makes sense.")
		}
		check()
	case 11:
		add(3, "what", "Abilities", yes(get(3) == 4, "on the ground", yes(get(3) == 5, "in the air", "")), "What the transponder can do, and often whether the aircraft flies.")
		address()
		check()
	case 17, 18:
		add(3, "what", "Abilities", yes(get(3) == 4, "on the ground", yes(get(3) == 5, "in the air", "")), "What the transponder can do, and often whether the aircraft flies.")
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
	add(5, "frame", "Subject", fmt.Sprintf("%d: %s", tc, strings.ToLower(Topic(m))), "What this message is about. An aircraft takes turns: position twice a second, speed twice a second, its name every five seconds.")
	switch {
	case tc >= 1 && tc <= 4:
		add(3, "what", "Size of aircraft", sizes[m.Category], "How heavy the aircraft is. Heavy ones leave stronger wakes, so others keep more distance.")
		for i := 0; i < 8; i++ {
			c := callsignLetter(get(6))
			add(6, "who", fmt.Sprintf("Letter %d", i+1), c, "One letter or digit of the flight's name. The crew types it in before departure.")
		}
	case tc >= 5 && tc <= 8:
		add(7, "speed", "Speed", show(m.Speed, "%.0f kt"), "Speed over the ground while taxiing. Slow speeds get finer steps.")
		add(1, "spare", "Direction known", "", "Whether the next number means anything.")
		add(7, "speed", "Direction", show(m.Track, "%.0f°"), "Where the aircraft moves to, clockwise from true north.")
		explainPosition(m, get, add)
	case tc >= 9 && tc <= 18, tc >= 20 && tc <= 22:
		add(2, "what", "Alarm", map[uint32]string{0: "none", 1: "emergency", 2: "code changed", 3: "pressed IDENT"}[get(2)], "Whether something needs the controller's attention.")
		add(1, "spare", "Accuracy hint", "", "Part of how sure the aircraft is about its position.")
		if tc <= 18 {
			add(12, "altitude", "Altitude", feet(m.Altitude), "Height by air pressure, as the altimeter shows it with the standard setting.")
		} else {
			add(12, "altitude", "Height by satellite", feet(m.GeomAlt), "Height measured by GPS rather than air pressure.")
		}
		explainPosition(m, get, add)
	case tc == 19:
		add(3, "frame", "Measured by", "", "Over the ground by GPS, or through the air by the instruments.")
		add(5, "spare", "Accuracy", "", "How good the speed is.")
		if m.Track != nil || m.Speed != nil {
			a := []float64{math.Sin(*orZero(m.Track)*math.Pi/180) * *orZero(m.Speed), math.Cos(*orZero(m.Track)*math.Pi/180) * *orZero(m.Speed)}
			side := func(v float64, p, n string) string {
				if v < 0 {
					return fmt.Sprintf("%.0f kt %s", -v, n)
				}
				return fmt.Sprintf("%.0f kt %s", v, p)
			}
			add(11, "speed", "East or west", side(a[0], "east", "west"), "Speed is sent as two arrows, one to the side and one up the map. Together they give direction and speed.")
			add(11, "speed", "North or south", side(a[1], "north", "south"), "The other arrow. "+fmt.Sprintf("Together: %.0f kt towards %03.0f°.", *orZero(m.Speed), *orZero(m.Track)))
		} else {
			add(11, "speed", "Nose points to", show(m.Heading, "%.0f°"), "Clockwise from magnetic north.")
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
		add(11, "altitude", "Climb or descent", v, "How fast the height changes. Above zero is climbing.")
		add(2, "spare", "Empty", "", "Not used yet.")
		v = "not given"
		if m.GeomDelta != nil {
			v = number(*m.GeomDelta) + " ft"
		}
		add(8, "altitude", "GPS height minus pressure height", v, "The two disagree when the weather differs from the textbook. The difference reveals the air pressure.")
	case tc == 28 && m.Squawk != "":
		add(3, "frame", "Part", "", "Which status this is.")
		add(3, "what", "Emergency", yes0(m.Emergency), "The reason, if the crew declared an emergency.")
		add(13, "what", "Code from the controller", m.Squawk, "Four digits the controller asked the crew to set, also called squawk.")
	case tc == 29:
		add(4, "frame", "Part", "", "Which kind of status this is.")
		add(11, "altitude", "Height set in the autopilot", feet(m.SelAlt), "Where the crew told the aircraft to go. It shows the plan before the aircraft moves.")
		add(9, "altitude", "Pressure setting", show(m.QNH, "%.1f hPa"), "The air pressure the crew set their altimeter to.")
		add(10, "speed", "Heading set in the autopilot", show(m.SelHeading, "%.0f°"), "The direction the crew told the aircraft to fly.")
		add(8, "spare", "Accuracy", "", "How sure the aircraft is about its position.")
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
	add(1, "spare", "Clock", "", "Whether the position was taken exactly on a GPS second.")
	which := "even"
	if get(1) == 1 {
		which = "odd"
	}
	add(1, "position", "Which map grid", which, "Positions are sent as a place within a grid square. Two grids of different size take turns, and only one spot on Earth fits both.")
	add(17, "position", "Up the square", fmt.Sprintf("%.1f%%", float64(get(17))/1310.72), "How far north inside the grid square, to about five metres.")
	add(17, "position", "Across the square", fmt.Sprintf("%.1f%%", float64(get(17))/1310.72), "How far east inside the grid square.")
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

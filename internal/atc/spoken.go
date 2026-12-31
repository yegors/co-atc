package atc

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/yegors/co-atc/internal/ref"
	"github.com/yegors/co-atc/internal/traffic"
)

var units = map[string]int{"zero": 0, "oh": 0, "one": 1, "two": 2, "three": 3, "tree": 3, "four": 4, "fower": 4, "five": 5, "fife": 5, "six": 6, "seven": 7, "eight": 8, "ait": 8, "nine": 9, "niner": 9}
var teens = map[string]int{"ten": 10, "eleven": 11, "twelve": 12, "thirteen": 13, "fourteen": 14, "fifteen": 15, "sixteen": 16, "seventeen": 17, "eighteen": 18, "nineteen": 19}
var tens = map[string]int{"twenty": 20, "thirty": 30, "forty": 40, "fifty": 50, "sixty": 60, "seventy": 70, "eighty": 80, "ninety": 90}
var phonetic = map[string]string{"alpha": "A", "alfa": "A", "bravo": "B", "charlie": "C", "delta": "D", "echo": "E", "foxtrot": "F", "golf": "G", "hotel": "H", "india": "I", "juliet": "J", "juliett": "J", "kilo": "K", "lima": "L", "mike": "M", "november": "N", "oscar": "O", "papa": "P", "quebec": "Q", "romeo": "R", "sierra": "S", "tango": "T", "uniform": "U", "victor": "V", "whiskey": "W", "whisky": "W", "xray": "X", "yankee": "Y", "zulu": "Z"}

var word = regexp.MustCompile(`[a-z]+|[0-9]+|[,;.?!](?:\s|$)`)

// tokens splits speech into words, with numbers joined the way flight numbers
// are read: "eleven seventy four" becomes "1174".
func tokens(text string) []string {
	text = strings.NewReplacer("x-ray", "xray", "'", "").Replace(strings.ToLower(text))
	var out []string
	num := "" // digits collected so far
	flush := func() {
		if num != "" {
			out = append(out, num)
			num = ""
		}
	}
	open := false // the last word was a multiple of ten waiting for a unit
	for _, w := range word.FindAllString(text, -1) {
		u, isUnit := units[w]
		t, isTeen := teens[w]
		d, isTen := tens[w]
		switch {
		case strings.ContainsAny(w[:1], ",;.?!"):
			// A pause ends a number, unless single digits are being listed.
			if len(num) >= 3 {
				flush()
			}
			open = false
		case w[0] >= '0' && w[0] <= '9':
			num += w
			open = false
		case isUnit && open && u > 0:
			num = num[:len(num)-1] + strconv.Itoa(u)
			open = false
		case isUnit:
			num += strconv.Itoa(u)
			open = false
		case isTeen:
			num += strconv.Itoa(t)
			open = false
		case isTen:
			num += strconv.Itoa(d)
			open = true
		case w == "hundred" && num != "":
			num += "00"
			open = false
		default:
			flush()
			open = false
			out = append(out, w)
		}
	}
	flush()
	return out
}

// shortName drops the words crews leave out: Porter Airlines says "Porter".
func shortName(name string) string {
	t := tokens(name)
	for len(t) > 1 {
		switch t[len(t)-1] {
		case "air", "airlines", "airline", "airways", "lines", "inc", "ltd":
			t = t[:len(t)-1]
			continue
		}
		break
	}
	return strings.Join(t, " ")
}

// Name is an aircraft named in a transcript.
type Name struct {
	Hex, Callsign string
	First, Last   bool // the text begins or ends with it
	Number        bool // only the number was understood, but it fits one aircraft
	at            int
}

// Mentioned returns the aircraft named in a transcript.
func Mentioned(text string, list []traffic.Aircraft) (hex []string) {
	for _, n := range Named(text, list) {
		hex = append(hex, n.Hex)
	}
	return
}

// Named returns the aircraft named in a transcript in the order of the words:
// an airline's radio name followed by the flight number, or a registration
// spelled out.
func Named(text string, list []traffic.Aircraft) (out []Name) {
	tok := tokens(text)
	if len(tok) == 0 {
		return nil
	}
	said := " " + strings.Join(tok, " ") + " "
	var spelled strings.Builder // letters and digits only, words kept apart
	from := []int{0}            // where each word begins in it
	for _, t := range tok {
		if p, ok := phonetic[t]; ok {
			spelled.WriteString(p)
		} else if t[0] >= '0' && t[0] <= '9' {
			spelled.WriteString(t)
		} else {
			spelled.WriteString(" ")
		}
		from = append(from, spelled.Len())
	}
	letters := " " + spelled.String() + " "
	add := func(a traffic.Aircraft, first, after int) { // words
		// "heavy" belongs to the name, and a greeting before it means nothing.
		for after < len(tok) && slices.Contains([]string{"heavy", "super", "good", "day", "evening", "night", "morning", "bye", "thanks", "thank", "you", "sir", "maam", "see", "ya"}, tok[after]) {
			after++
		}
		name := a.Callsign
		if name == "" {
			name = a.Reg
		}
		out = append(out, Name{Hex: a.Hex, Callsign: name, First: first <= 1, Last: after >= len(tok), at: first})
	}
	for _, a := range list {
		if a.Airline != "" && len(a.Callsign) > 3 {
			l, _ := ref.AirlineOf(a.Callsign)
			number := strings.TrimLeft(a.Callsign[3:], "0")
			for _, name := range []string{l.Radio, l.Name} {
				name = shortName(name)
				if name == "" {
					continue
				}
				full := " " + name + " " + number + " "
				if i := strings.Index(said, full); i >= 0 {
					first := strings.Count(said[:i+1], " ") - 1
					add(a, first, first+strings.Count(full, " ")-1)
					break
				}
			}
			continue
		}
		reg := strings.ReplaceAll(strings.ToUpper(a.Reg), "-", "")
		if len(reg) < 4 {
			continue
		}
		// Usually shortened to the last three characters after first contact,
		// but three letters alone are too common in clearances.
		i, n := strings.Index(letters, reg), len(reg)
		if i < 0 {
			if i, n = strings.Index(letters, " "+reg[1:]+" "), len(reg)-1; i >= 0 {
				i++
			}
		}
		if i > 0 {
			first := sort.SearchInts(from, i) // letters has a space in front
			for first > 0 && from[first] > i-1 {
				first--
			}
			add(a, first, max(first+1, sort.SearchInts(from, i-1+n)))
		}
	}
	if len(out) == 0 {
		if a, first, after := almost(tok, list); after > 0 {
			add(a, first, after)
			out[0].Number = true
		}
	}
	slices.SortStableFunc(out, func(a, b Name) int { return a.at - b.at })
	return
}

// almost finds a callsign that was not understood in full: the number of a
// flight often comes through when the name of the airline does not, or the
// name and all digits but one. It must fit one aircraft in range and no other,
// and stand where callsigns do, at the beginning or the end.
func almost(tok []string, list []traffic.Aircraft) (a traffic.Aircraft, first, after int) {
	number := func(i int) bool {
		n := tok[i]
		return len(n) >= 3 && len(n) <= 4 && n[0] >= '1' && n[0] <= '9' && !strings.HasSuffix(n, "00") && (i == 0 || !figures[tok[i-1]])
	}
	var at []int
	for i := range tok[:min(4, len(tok))] {
		if number(i) {
			at = append(at, i)
			break
		}
		if orders[tok[i]] {
			break
		}
	}
	end := len(tok) - 1
	if tok[end] == "heavy" && end > 0 {
		end--
	}
	if number(end) && (len(at) == 0 || at[0] != end) {
		at = append(at, end)
	}
	for _, exact := range []bool{true, false} {
		for _, i := range at {
			var fits []traffic.Aircraft
			for _, a := range list {
				if a.Airline == "" || len(a.Callsign) < 6 {
					continue
				}
				n := strings.TrimLeft(a.Callsign[3:], "0")
				if exact && n == tok[i] || !exact && oneOff(n, tok[i]) && names(a, tok[:i]) {
					fits = append(fits, a)
				}
			}
			if len(fits) == 1 {
				return fits[0], max(0, i-1), i + 1
			}
		}
	}
	return
}

// oneOff reports whether two numbers differ in one digit.
func oneOff(a, b string) bool {
	n := 0
	for i := 0; len(a) == len(b) && i < len(a); i++ {
		if a[i] != b[i] {
			n++
		}
	}
	return n == 1
}

// names reports whether words end with the name of the aircraft's airline.
func names(a traffic.Aircraft, words []string) bool {
	l, _ := ref.AirlineOf(a.Callsign)
	said := " " + strings.Join(words, " ")
	for _, n := range []string{shortName(l.Radio), shortName(l.Name)} {
		if n != "" && strings.HasSuffix(said, " "+n) {
			return true
		}
	}
	return false
}

// figures has words whose number is no callsign.
var figures = map[string]bool{"heading": true, "speed": true, "runway": true, "to": true, "level": true, "altimeter": true, "squawk": true, "squawking": true, "at": true, "of": true, "by": true, "climb": true, "climbing": true, "descend": true, "descending": true, "through": true, "maintain": true, "knots": true, "knot": true, "thousand": true, "point": true, "decimal": true, "wind": true, "cross": true, "turn": true, "on": true, "information": true, "passing": true, "leaving": true, "contact": true, "ils": true, "reduce": true, "increase": true, "final": true, "about": true, "gate": true, "is": true}

var facilities = map[string]bool{"tower": true, "ground": true, "departure": true, "departures": true, "arrival": true, "arrivals": true, "terminal": true, "center": true, "centre": true, "delivery": true, "clearance": true, "apron": true, "radio": true, "advisory": true, "coordinator": true, "unicom": true, "traffic": true, "ramp": true}
var orders = map[string]bool{"turn": true, "descend": true, "climb": true, "contact": true, "cleared": true, "taxi": true, "reduce": true, "increase": true, "cross": true, "hold": true, "fly": true, "proceed": true, "maintain": true, "squawk": true, "line": true, "expect": true, "follow": true, "continue": true, "report": true, "caution": true, "give": true, "push": true, "monitor": true, "resume": true, "intercept": true, "speed": true, "say": true}

// CallsStation reports whether a text begins by calling a station, "Toronto Tower,
// ...", as crews do when they come to a new frequency.
func CallsStation(text string) bool {
	tok := tokens(text)
	for i, w := range tok[:min(4, len(tok))] {
		if orders[w] {
			return false
		}
		if facilities[w] {
			return i > 0 || len(tok) > 1 && !orders[tok[1]]
		}
	}
	return false
}

// CallsSomebody reports whether a text begins with what must be a callsign,
// whoever it belongs to.
func CallsSomebody(text string) bool {
	tok := tokens(text)
	for i, w := range tok[:min(4, len(tok))] {
		if orders[w] {
			return false
		}
		if w[0] >= '0' && w[0] <= '9' {
			return len(w) > 1 && (i == 0 || !figures[tok[i-1]])
		}
	}
	return false
}

// GivesOrder reports whether a text tells somebody to do something.
func GivesOrder(text string) bool {
	return slices.ContainsFunc(tokens(text), func(w string) bool { return orders[w] })
}

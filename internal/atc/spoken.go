package atc

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/yegors/co-atc/internal/ref"
	"github.com/yegors/co-atc/internal/traffic"
)

var units = map[string]int{"zero": 0, "oh": 0, "one": 1, "two": 2, "three": 3, "tree": 3, "four": 4, "fower": 4, "five": 5, "fife": 5, "six": 6, "seven": 7, "eight": 8, "ait": 8, "nine": 9, "niner": 9}
var teens = map[string]int{"ten": 10, "eleven": 11, "twelve": 12, "thirteen": 13, "fourteen": 14, "fifteen": 15, "sixteen": 16, "seventeen": 17, "eighteen": 18, "nineteen": 19}
var tens = map[string]int{"twenty": 20, "thirty": 30, "forty": 40, "fifty": 50, "sixty": 60, "seventy": 70, "eighty": 80, "ninety": 90}
var phonetic = map[string]string{"alpha": "A", "alfa": "A", "bravo": "B", "charlie": "C", "delta": "D", "echo": "E", "foxtrot": "F", "golf": "G", "hotel": "H", "india": "I", "juliet": "J", "juliett": "J", "kilo": "K", "lima": "L", "mike": "M", "november": "N", "oscar": "O", "papa": "P", "quebec": "Q", "romeo": "R", "sierra": "S", "tango": "T", "uniform": "U", "victor": "V", "whiskey": "W", "whisky": "W", "xray": "X", "yankee": "Y", "zulu": "Z"}

var word = regexp.MustCompile(`[a-z]+|[0-9]+`)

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

// Mentioned returns the aircraft named in a transcript: an airline's radio
// name followed by the flight number, or a registration spelled out.
func Mentioned(text string, list []traffic.Aircraft) (hex []string) {
	tok := tokens(text)
	if len(tok) == 0 {
		return nil
	}
	said := " " + strings.Join(tok, " ") + " "
	var spelled strings.Builder // letters and digits only, words kept apart
	for _, t := range tok {
		if p, ok := phonetic[t]; ok {
			spelled.WriteString(p)
		} else if t[0] >= '0' && t[0] <= '9' {
			spelled.WriteString(t)
		} else {
			spelled.WriteString(" ")
		}
	}
	letters := " " + spelled.String() + " "
	for _, a := range list {
		if a.Airline != "" && len(a.Callsign) > 3 {
			l, _ := ref.AirlineOf(a.Callsign)
			number := strings.TrimLeft(a.Callsign[3:], "0")
			for _, name := range []string{l.Radio, l.Name} {
				name = shortName(name)
				if name != "" && strings.Contains(said, " "+name+" "+number+" ") {
					hex = append(hex, a.Hex)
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
		if strings.Contains(letters, reg) || strings.Contains(letters, " "+reg[1:]+" ") {
			hex = append(hex, a.Hex)
		}
	}
	return
}

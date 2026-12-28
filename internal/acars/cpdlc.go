package acars

import (
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

// Messages between crews and controllers travel as hexadecimal digits inside
// ACARS (ARINC 622). The bits follow the packed encoding rules of ASN.1: every
// number takes just as many bits as its range needs.

type bitReader struct {
	b   []byte
	at  int
	bad bool
}

func (r *bitReader) bits(n int) (v int) {
	for ; n > 0; n-- {
		if r.at >= 8*len(r.b) {
			r.bad = true
			return 0
		}
		v = v<<1 | int(r.b[r.at/8]>>(7-r.at%8)&1)
		r.at++
	}
	return v
}

// num reads a number between lo and hi.
func (r *bitReader) num(lo, hi int) int {
	n := 0
	for hi-lo >= 1<<n {
		n++
	}
	v := lo + r.bits(n)
	if v > hi {
		r.bad = true
	}
	return v
}

// str reads a string of lo to hi characters.
func (r *bitReader) str(lo, hi int) string {
	n := r.num(lo, hi)
	b := make([]byte, 0, n)
	for i := 0; i < n && !r.bad; i++ {
		c := byte(r.bits(7))
		if c < ' ' && c != '\n' && c != '\r' || c == 0x7f {
			r.bad = true
		}
		b = append(b, c)
	}
	return strings.TrimSpace(string(b))
}

func (r *bitReader) time() string {
	h := r.num(0, 23)
	return fmt.Sprintf("%02d%02dZ", h, r.num(0, 59))
}

func (r *bitReader) altitude() string {
	switch r.num(0, 7) {
	case 0:
		return fmt.Sprintf("%d FT", 10*r.num(0, 2500))
	case 1:
		return fmt.Sprintf("%d M", r.num(0, 16000))
	case 2:
		return fmt.Sprintf("%d FT QFE", 10*r.num(0, 2100))
	case 3:
		return fmt.Sprintf("%d M QFE", r.num(0, 7000))
	case 4:
		return fmt.Sprintf("%d FT GNSS", r.num(0, 150000))
	case 5:
		return fmt.Sprintf("%d M GNSS", r.num(0, 50000))
	case 6:
		return fmt.Sprintf("FL%03d", r.num(30, 600))
	}
	return fmt.Sprintf("FL%04d M", 10*r.num(100, 2000))
}

func (r *bitReader) speed() string {
	switch r.num(0, 7) {
	case 0:
		return fmt.Sprintf("%d KT", 10*r.num(7, 38))
	case 1:
		return fmt.Sprintf("%d KM/H", 10*r.num(10, 137))
	case 2:
		return fmt.Sprintf("%d KT TRUE", 10*r.num(7, 70))
	case 3:
		return fmt.Sprintf("%d KM/H TRUE", 10*r.num(10, 137))
	case 4:
		return fmt.Sprintf("%d KT GROUND SPEED", 10*r.num(7, 70))
	case 5:
		return fmt.Sprintf("%d KM/H GROUND SPEED", 10*r.num(10, 265))
	case 6:
		return fmt.Sprintf("MACH .%02d", r.num(61, 92))
	}
	return fmt.Sprintf("MACH %.2f", float64(r.num(93, 604))/100)
}

func (r *bitReader) latlon() string {
	one := func(top int, digits string, side [2]string) string {
		minutes := r.bits(1) == 1
		s := fmt.Sprintf(digits, r.num(0, top))
		if minutes {
			s += fmt.Sprintf("%04.1f", float64(r.num(0, 599))/10)
		}
		return side[r.bits(1)] + s
	}
	return one(90, "%02d", [2]string{"N", "S"}) + " " + one(180, "%03d", [2]string{"E", "W"})
}

func (r *bitReader) degrees() string {
	if r.bits(1) == 0 {
		return fmt.Sprintf("%03d", r.num(1, 360))
	}
	return fmt.Sprintf("%03d TRUE", r.num(1, 360))
}

func (r *bitReader) position() string {
	switch r.num(0, 4) {
	case 0:
		return r.str(1, 5)
	case 1:
		return r.str(1, 4)
	case 2:
		return r.str(4, 4)
	case 3:
		return r.latlon()
	}
	more := r.bits(1) == 1
	s := r.str(1, 5)
	if more {
		r.latlon()
	}
	s += " " + r.degrees()
	if r.bits(1) == 0 {
		return s + fmt.Sprintf(" %.1f NM", float64(r.num(0, 9999))/10)
	}
	return s + fmt.Sprintf(" %d KM", r.num(1, 1024))
}

func (r *bitReader) offset() string {
	if r.bits(1) == 0 {
		return fmt.Sprintf("%d NM", r.num(1, 128))
	}
	return fmt.Sprintf("%d KM", r.num(1, 256))
}

func (r *bitReader) frequency() string {
	switch r.num(0, 3) {
	case 0:
		return fmt.Sprintf("%d KHZ", r.num(2850, 28000))
	case 1:
		return fmt.Sprintf("%.3f", float64(r.num(117000, 138000))/1000)
	case 2:
		return fmt.Sprintf("%.3f", float64(r.num(225000, 399975))/1000)
	}
	r.bad = true // a satellite channel
	return ""
}

func (r *bitReader) unit() string {
	name := ""
	if r.bits(1) == 0 {
		name = r.str(4, 4)
	} else {
		name = r.str(3, 18)
	}
	return name + " " + [...]string{"CENTER", "APPROACH", "TOWER", "FINAL", "GROUND", "CLEARANCE DELIVERY", "DEPARTURE", "CONTROL"}[r.num(0, 7)]
}

func (r *bitReader) param(kind string) string {
	switch kind {
	case "altitude":
		return r.altitude()
	case "time":
		return r.time()
	case "position":
		return r.position()
	case "speed":
		return r.speed()
	case "degrees":
		return r.degrees()
	case "distanceoffset":
		return r.offset()
	case "frequency":
		return r.frequency()
	case "icaounitname":
		return r.unit()
	case "freetext":
		return r.str(1, 256)
	case "icaofacilitydesignation":
		return r.str(4, 4)
	case "atiscode":
		return r.str(1, 1)
	case "beaconcode":
		return fmt.Sprintf("%d%d%d%d", r.bits(3), r.bits(3), r.bits(3), r.bits(3))
	case "direction":
		return [...]string{"LEFT", "RIGHT", "EITHER SIDE", "NORTH", "SOUTH", "EAST", "WEST", "NORTHEAST", "NORTHWEST", "SOUTHEAST", "SOUTHWEST"}[min(10, r.num(0, 10))]
	case "verticalrate":
		if r.bits(1) == 0 {
			return fmt.Sprintf("%d FT/MIN", 100*r.num(0, 60))
		}
		return fmt.Sprintf("%d M/MIN", 10*r.num(0, 200))
	case "altimeter":
		if r.bits(1) == 0 {
			return fmt.Sprintf("%.2f", float64(r.num(2200, 3200))/100)
		}
		return fmt.Sprintf("%.1f HPA", float64(r.num(7500, 12500))/10)
	case "versionnumber":
		return fmt.Sprintf("CPDLC VERSION %d", r.num(0, 15))
	case "remainingfuel":
		h := r.num(0, 23)
		return fmt.Sprintf("%d H %02d MIN", h, r.num(0, 59))
	case "remainingsouls":
		return fmt.Sprint(r.num(1, 1024))
	case "procedurename":
		more := r.bits(1) == 1
		t := [...]string{"ARRIVAL", "APPROACH", "DEPARTURE"}[min(2, r.num(0, 2))]
		s := r.str(1, 6)
		if more {
			s += "." + r.str(1, 5)
		}
		return s + " " + t
	case "errorinformation":
		return fmt.Sprintf("CODE %d", r.num(0, 16))
	}
	return "" // too long to be worth it: routes, clearances, position reports
}

var bracket = regexp.MustCompile(`\[(\w+)\]`)

// element reads one phrase. whole is false if something after it cannot be
// read because this phrase was only read in part.
func (r *bitReader) element(phrases map[int]string, top int) (s string, whole bool) {
	n := r.num(0, top)
	p, ok := phrases[n]
	if !ok {
		r.bad = true
		return "", false
	}
	whole = true
	return bracket.ReplaceAllStringFunc(p, func(k string) string {
		v := ""
		if whole {
			v = r.param(k[1 : len(k)-1])
		}
		if v == "" {
			whole = false
			return "[" + strings.ReplaceAll(k[1:len(k)-1], "clearance", " clearance") + " not decoded]"
		}
		return v
	}), whole
}

type cpdlc struct {
	id, ref int // number of this message, and of the one it answers (-1: none)
	time    string
	phrases []string
}

func readCPDLC(b []byte, down bool) (m cpdlc, ok bool) {
	r := &bitReader{b: b}
	phrases, top := uplink, 182
	if down {
		phrases, top = downlink, 128
	}
	more, hasRef, hasTime := r.bits(1) == 1, r.bits(1) == 1, r.bits(1) == 1
	m.id, m.ref = r.num(0, 63), -1
	if hasRef {
		m.ref = r.num(0, 63)
	}
	if hasTime {
		h, min := r.num(0, 23), r.num(0, 59)
		m.time = fmt.Sprintf("%02d:%02d:%02d", h, min, r.num(0, 59))
	}
	s, whole := r.element(phrases, top)
	m.phrases = append(m.phrases, s)
	if more && whole {
		for n := r.num(1, 4); n > 0 && whole && !r.bad; n-- {
			s, whole = r.element(phrases, top)
			m.phrases = append(m.phrases, s)
		}
	}
	return m, !r.bad
}

// sum622 checks a message as ARINC 622 asks: over its kind, the registration
// and the bytes, check digits included.
func sum622(head string, b []byte) bool {
	crc := uint16(0xffff)
	for _, v := range append([]byte(head), b...) {
		crc ^= uint16(v) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc == 0x1d0f
}

func unhex(s string) []byte {
	b, err := hex.DecodeString(s[:len(s)/2*2])
	if err != nil {
		return nil
	}
	return b
}

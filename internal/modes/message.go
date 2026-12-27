package modes

import (
	"math"
	"strings"
)

// Message is the meaning of one Frame. Pointers are nil when the message
// does not carry the value: absent is never confused with zero.
type Message struct {
	DF       int
	Addr     uint32
	TypeCode int // extended squitter type, 0 otherwise
	NonICAO  bool
	Relay    string // "tisb" or "adsr": sent by a ground station about this aircraft

	Altitude   *int // feet, barometric
	GeomAlt    *int // feet
	OnGround   *bool
	Squawk     string
	Callsign   string
	Category   string
	Speed      *float64 // knots over ground
	Track      *float64 // degrees true
	Heading    *float64 // degrees magnetic
	IAS, TAS   *float64
	Mach       *float64
	BaroRate   *int // ft/min
	GeomRate   *int
	GeomDelta  *int // geometric minus barometric altitude
	Roll       *float64
	TrackRate  *float64
	SelAlt     *int
	SelHeading *float64
	QNH        *float64 // hPa
	Emergency  *int
	Version    *int
	NACp, SIL  *int
	NIC        *int  // containment category as far as this message tells; see Integrity
	NICA, NICC *bool // supplements that refine it, sent separately
	NICB       bool
	Alert      bool
	Ident      bool
	CPR        *CPR
}

// CPR is a compressed position. Two of opposite parity, or one and a rough
// location, give a latitude and longitude.
type CPR struct {
	Odd      bool
	Surface  bool
	Lat, Lon uint32 // 17 bits each
}

func ptr[T any](v T) *T { return &v }

// field reads n bits starting at bit `from`, counting from 1 as the
// specification does.
func field(m []byte, from, n int) uint32 {
	v := uint32(0)
	for i := from - 1; i < from-1+n; i++ {
		v = v<<1 | uint32(m[i/8]>>(7-i%8)&1)
	}
	return v
}

// Decode interprets a frame.
func Decode(f Frame) Message {
	m := Message{DF: int(f.Data[0] >> 3), Addr: f.Addr}
	d := f.Data
	switch m.DF {
	case 0, 16:
		m.Altitude = altitude13(field(d, 20, 13))
		m.OnGround = ptr(field(d, 6, 1) == 1)
	case 4, 5, 20, 21:
		switch fs := field(d, 6, 3); fs {
		case 0, 2:
			m.OnGround, m.Alert = ptr(false), fs == 2
		case 1, 3:
			m.OnGround, m.Alert = ptr(true), fs == 3
		case 4:
			m.Alert, m.Ident = true, true
		case 5:
			m.Ident = true
		}
		if m.DF == 4 || m.DF == 20 {
			m.Altitude = altitude13(field(d, 20, 13))
		} else {
			m.Squawk = squawk(field(d, 20, 13))
		}
		if len(d) == 14 {
			commB(&m, d[4:11])
		}
	case 11:
		switch field(d, 6, 3) {
		case 4:
			m.OnGround = ptr(true)
		case 5:
			m.OnGround = ptr(false)
		}
	case 17, 18:
		if m.DF == 18 {
			// Ground stations rebroadcast radar targets (TIS-B) and aircraft
			// heard on other links (ADS-R). A flag tells if the address is a
			// real one; its place depends on the message.
			tc, flag := field(d, 33, 5), 0
			switch {
			case tc >= 5 && tc <= 8:
				flag = 33 + 20
			case tc >= 9 && tc <= 18 || tc >= 20 && tc <= 22:
				flag = 33 + 7
			case tc == 19:
				flag = 33 + 8
			case tc == 28 || tc == 31:
				flag = 33 + 55
			case tc == 29:
				flag = 33 + 50
			}
			switch cf := field(d, 6, 3); cf {
			case 0:
			case 1:
				m.NonICAO = true
			case 2, 5, 6:
				m.Relay = "tisb"
				if cf == 6 {
					m.Relay = "adsr"
				}
				m.NonICAO = cf == 5 || flag != 0 && field(d, flag, 1) == 1
			default:
				m.Relay = "tisb"
				return m // management and coarse formats
			}
		}
		extended(&m, d[4:11])
	}
	return m
}

func extended(m *Message, me []byte) {
	tc := int(field(me, 1, 5))
	m.TypeCode = tc
	switch {
	case tc >= 1 && tc <= 4:
		m.Callsign = callsign(me)
		if c := field(me, 6, 3); c != 0 {
			m.Category = string(rune('A'+4-tc)) + string(rune('0'+c))
		}
	case tc >= 5 && tc <= 8:
		m.OnGround = ptr(true)
		m.Speed = surfaceSpeed(field(me, 6, 7))
		if field(me, 13, 1) == 1 {
			m.Track = ptr(float64(field(me, 14, 7)) * 360 / 128)
		}
		m.NIC = ptr([]int{11, 10, 8, 0}[tc-5])
		m.CPR = &CPR{Odd: field(me, 22, 1) == 1, Surface: true, Lat: field(me, 23, 17), Lon: field(me, 40, 17)}
	case tc >= 9 && tc <= 18 || tc >= 20 && tc <= 22:
		m.OnGround = ptr(false)
		raw := field(me, 9, 12)
		if tc <= 18 {
			// The altitude is the 13-bit form without its metric bit.
			m.Altitude = altitude13(raw&0xfc0<<1 | raw&0x3f)
		} else if raw != 0 {
			m.GeomAlt = ptr(int(math.Round(float64(raw) * 3.28084)))
		}
		if s := field(me, 6, 2); s == 1 || s == 2 {
			m.Alert = true
		} else if s == 3 {
			m.Ident = true
		}
		m.NIC = ptr([]int{11, 10, 8, 7, 6, 5, 4, 2, 1, 0, 0, 11, 10, 0}[tc-9])
		m.NICB = field(me, 8, 1) == 1 && m.Relay == ""
		lat, lon := field(me, 23, 17), field(me, 40, 17)
		if raw != 0 || lat != 0 || lon != 0 {
			m.CPR = &CPR{Odd: field(me, 22, 1) == 1, Lat: lat, Lon: lon}
		}
	case tc == 19:
		velocity(m, me)
	case tc == 28 && field(me, 6, 3) == 1:
		m.Emergency = ptr(int(field(me, 9, 3)))
		m.Squawk = squawk(field(me, 12, 13))
	case tc == 29 && field(me, 6, 2) == 1:
		if a := field(me, 10, 11); a != 0 && field(me, 9, 1) == 0 { // 1: from the flight computer, not the selector
			m.SelAlt = ptr(int(a-1) * 32)
		}
		if q := field(me, 21, 9); q != 0 {
			m.QNH = ptr(800 + float64(q-1)*0.8)
		}
		if field(me, 30, 1) == 1 {
			m.SelHeading = ptr(float64(field(me, 31, 9)) * 180 / 256)
		}
		m.NACp = ptr(int(field(me, 40, 4)))
		m.SIL = ptr(int(field(me, 45, 2)))
	case tc == 31 && field(me, 6, 3) <= 1:
		m.Version = ptr(int(field(me, 41, 3)))
		if *m.Version >= 1 {
			m.NACp = ptr(int(field(me, 45, 4)))
			m.SIL = ptr(int(field(me, 51, 2)))
			m.NICA = ptr(field(me, 44, 1) == 1)
			if field(me, 6, 3) == 1 && *m.Version >= 2 {
				m.NICC = ptr(field(me, 20, 1) == 1)
			}
		}
	}
}

// Integrity works out the navigation integrity category of a position: how
// large the circle is that surely contains the aircraft. Most types of
// position message stand for one category; for some, extra bits decide between
// two or three. RTCA DO-260B table 2-14, as told in "The 1090 Megahertz Riddle".
func Integrity(m Message, version int, a, c bool) *int {
	if m.NIC == nil {
		return nil
	}
	n, b := *m.NIC, m.NICB
	switch tc := m.TypeCode; {
	case version == 1 && tc == 7 && a, version >= 2 && tc == 7 && a && !c:
		n = 9
	case version >= 2 && tc == 8 && a && c:
		n = 7
	case version >= 2 && tc == 8 && (a || c):
		n = 6
	case version == 1 && tc == 11 && a, version >= 2 && tc == 11 && a && b:
		n = 9
	case version >= 2 && tc == 16 && a && b, version == 1 && tc == 16 && a:
		n = 3
	}
	return &n
}

// Sender returns the address in a message that has been accepted. Replies to
// radar carry it mixed into the parity.
func Sender(d []byte) uint32 {
	switch d[0] >> 3 {
	case 11, 17, 18:
		return uint32(d[1])<<16 | uint32(d[2])<<8 | uint32(d[3])
	}
	return residual(d)
}

func velocity(m *Message, me []byte) {
	sub := field(me, 6, 3)
	if sub < 1 || sub > 4 {
		return
	}
	scale := 1.0
	if sub == 2 || sub == 4 {
		scale = 4 // supersonic
	}
	a, b := field(me, 15, 10), field(me, 26, 10)
	if sub <= 2 {
		if a != 0 && b != 0 {
			ew, ns := float64(a-1)*scale, float64(b-1)*scale
			if field(me, 14, 1) == 1 {
				ew = -ew
			}
			if field(me, 25, 1) == 1 {
				ns = -ns
			}
			m.Speed = ptr(math.Hypot(ew, ns))
			if ew != 0 || ns != 0 {
				m.Track = ptr(wrap(math.Atan2(ew, ns) * 180 / math.Pi))
			}
		}
	} else {
		if field(me, 14, 1) == 1 {
			m.Heading = ptr(float64(a) * 360 / 1024)
		}
		if b != 0 {
			v := ptr(float64(b-1) * scale)
			if field(me, 25, 1) == 1 {
				m.TAS = v
			} else {
				m.IAS = v
			}
		}
	}
	if r := field(me, 38, 9); r != 0 {
		v := int(r-1) * 64
		if field(me, 37, 1) == 1 {
			v = -v
		}
		if field(me, 36, 1) == 1 {
			m.BaroRate = &v
		} else {
			m.GeomRate = &v
		}
	}
	if g := field(me, 50, 7); g != 0 && m.Relay != "tisb" {
		v := int(g-1) * 25
		if field(me, 49, 1) == 1 {
			v = -v
		}
		m.GeomDelta = &v
	}
}

func wrap(deg float64) float64 {
	deg = math.Mod(deg, 360)
	if deg < 0 {
		deg += 360
	}
	return deg
}

func surfaceSpeed(v uint32) *float64 {
	steps := []struct {
		from       uint32
		base, step float64
	}{{124, 175, 0}, {109, 100, 5}, {94, 70, 2}, {39, 15, 1}, {13, 2, 0.5}, {9, 1, 0.25}, {2, 0.125, 0.125}, {1, 0, 0}}
	if v == 0 || v > 124 {
		return nil
	}
	for _, s := range steps {
		if v >= s.from {
			return ptr(s.base + float64(v-s.from)*s.step)
		}
	}
	return nil
}

func callsign(b []byte) string {
	const set = "?ABCDEFGHIJKLMNOPQRSTUVWXYZ????? ???????????????0123456789??????"
	var s [8]byte
	for i := range s {
		s[i] = set[field(b, 9+6*i, 6)]
	}
	out := strings.TrimRight(string(s[:]), " ")
	if strings.ContainsAny(out, "?") {
		return ""
	}
	return out
}

// altitude13 decodes the 13-bit altitude field, in feet.
func altitude13(v uint32) *int {
	if v == 0 {
		return nil
	}
	if v&0x40 != 0 { // metric, not used in practice
		return nil
	}
	if v&0x10 != 0 { // 25 ft steps
		n := v&0x1f80>>2 | v&0x20>>1 | v&0xf
		return ptr(int(n)*25 - 1000)
	}
	return gillham(v)
}

// squawk decodes the interleaved identity field C1 A1 C2 A2 C4 A4 X B1 D1 B2 D2 B4 D4.
func squawk(v uint32) string {
	bit := func(n uint) uint32 { return v >> n & 1 }
	a := bit(11) | bit(9)<<1 | bit(7)<<2
	b := bit(5) | bit(3)<<1 | bit(1)<<2
	c := bit(12) | bit(10)<<1 | bit(8)<<2
	d := bit(4) | bit(2)<<1 | bit(0)<<2
	return string([]byte{'0' + byte(a), '0' + byte(b), '0' + byte(c), '0' + byte(d)})
}

// gillham decodes altitudes in 100 ft steps, a Gray code laid out like a
// squawk.
func gillham(v uint32) *int {
	bit := func(n uint) uint32 { return v >> n & 1 }
	gray := func(bits ...uint32) (n uint32) {
		acc := uint32(0)
		for _, b := range bits {
			acc ^= b
			n = n<<1 | acc
		}
		return
	}
	// 500 ft steps: D2 D4 A1 A2 A4 B1 B2 B4. 100 ft steps: C1 C2 C4.
	fives := gray(bit(2), bit(0), bit(11), bit(9), bit(7), bit(5), bit(3), bit(1))
	ones := gray(bit(12), bit(10), bit(8))
	switch ones {
	case 0, 5, 6:
		return nil
	case 7:
		ones = 5
	}
	if fives&1 == 1 {
		ones = 6 - ones
	}
	return ptr(int(fives)*500 + int(ones)*100 - 1300)
}

// commB recognises the registers aircraft send when radar asks for them. The
// reply does not say which register it holds, so a register is accepted only
// if its reserved bits, status bits and value ranges all fit, and only one
// interpretation fits. The tracker checks the values against ADS-B as well.
func commB(m *Message, b []byte) {
	if b[0] == 0x20 {
		m.Callsign = callsign(b)
		return
	}
	var fits []func()
	if v, ok := bds40(b); ok {
		fits = append(fits, func() { m.SelAlt, m.QNH = v.selAlt, v.qnh })
	}
	if v, ok := bds50(b); ok {
		fits = append(fits, func() { m.Roll, m.Track, m.Speed, m.TrackRate, m.TAS = v.roll, v.track, v.gs, v.rate, v.tas })
	}
	if v, ok := bds60(b); ok {
		fits = append(fits, func() { m.Heading, m.IAS, m.Mach, m.BaroRate = v.heading, v.ias, v.mach, v.rate })
	}
	if len(fits) == 1 {
		fits[0]()
	}
}

// status returns a value guarded by a status bit; ok is false if the value
// is non-zero although it is marked as absent.
func status(b []byte, at, n int, signed bool) (v *float64, ok bool) {
	raw := int32(field(b, at+1, n))
	if field(b, at, 1) == 0 {
		return nil, raw == 0
	}
	if signed && raw>>(n-1) == 1 {
		raw -= 1 << n
	}
	return ptr(float64(raw)), true
}

func scaled(v *float64, k float64) *float64 {
	if v == nil {
		return nil
	}
	return ptr(*v * k)
}

type selected struct {
	selAlt *int
	qnh    *float64
}

func bds40(b []byte) (s selected, ok bool) {
	mcp, ok1 := status(b, 1, 12, false)
	fms, ok2 := status(b, 14, 12, false)
	qnh, ok3 := status(b, 27, 12, false)
	if !ok1 || !ok2 || !ok3 || field(b, 40, 8) != 0 || field(b, 52, 2) != 0 || mcp == nil || qnh == nil {
		return s, false
	}
	p := 800 + *qnh*0.1
	alt := *mcp * 16
	if p < 900 || p > 1100 || alt < 500 || alt > 50000 || fms != nil && *fms*16 > 50000 {
		return s, false
	}
	return selected{ptr(int(alt)), &p}, true
}

type trackTurn struct{ roll, track, gs, rate, tas *float64 }

func bds50(b []byte) (t trackTurn, ok bool) {
	roll, a := status(b, 1, 10, true)
	trk, c := status(b, 12, 11, true)
	gs, d := status(b, 24, 10, false)
	rate, e := status(b, 35, 10, true)
	tas, f := status(b, 46, 10, false)
	if !(a && c && d && e && f) || roll == nil || trk == nil || gs == nil || tas == nil {
		return t, false
	}
	t = trackTurn{scaled(roll, 45./256), ptr(wrap(*trk * 90 / 512)), scaled(gs, 2), scaled(rate, 8./256), scaled(tas, 2)}
	if math.Abs(*t.roll) > 50 || *t.gs < 50 || *t.gs > 700 || *t.tas < 80 || *t.tas > 600 || math.Abs(*t.gs-*t.tas) > 200 {
		return t, false
	}
	if t.rate != nil && (*t.rate)*(*t.roll) < 0 && math.Abs(*t.roll) > 5 { // banks one way, turns the other
		return t, false
	}
	return t, true
}

type headingSpeed struct {
	heading, ias, mach *float64
	rate               *int
}

func bds60(b []byte) (h headingSpeed, ok bool) {
	hdg, a := status(b, 1, 11, true)
	ias, c := status(b, 13, 10, false)
	mach, d := status(b, 24, 10, false)
	baro, e := status(b, 35, 10, true)
	inertial, f := status(b, 46, 10, true)
	if !(a && c && d && e && f) || hdg == nil || ias == nil || mach == nil {
		return h, false
	}
	h = headingSpeed{heading: ptr(wrap(*hdg * 90 / 512)), ias: ias, mach: scaled(mach, 2.048/512)}
	if *ias < 60 || *ias > 500 || *h.mach < 0.1 || *h.mach > 1 {
		return h, false
	}
	// Airspeed and Mach number only fit together within the atmosphere's
	// range of pressures.
	if r := *ias / (*h.mach * 661.5); r < 0.35 || r > 1.12 {
		return h, false
	}
	for _, v := range []*float64{baro, inertial} {
		if v != nil && math.Abs(*v*32) > 6500 {
			return h, false
		}
	}
	if baro != nil {
		h.rate = ptr(int(*baro * 32))
	}
	return h, true
}

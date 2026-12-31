package satcom

import (
	"strings"
	"time"
)

// Fleet receives one Inmarsat-C channel from the satellite to ships: 1200 bits
// per second in frames of 8.64 seconds.
type Fleet struct {
	sym  *symbols
	rows [64]int
	got  []float32
	in   bool
	miss int
	open map[uint32]*Notice
	part []byte // of a packet spread over several frames
	// Good and Bad count packets by their checksums.
	Good, Bad int
}

// Notice is a broadcast to ships.
type Notice struct {
	Service  byte
	Priority int // 0 routine, 1 safety, 2 urgency, 3 distress
	ID       int
	Station  byte   // that sent it
	Area     string // where it is meant for, as sent
	Text     string
	Parts    map[int]string `json:"-"`
	Last     int            `json:"-"`
	At       time.Time      `json:"-"`
	Done     bool
}

const (
	fleetFrame = 64 * 162
	fleetSync  = 0x07EACDDA4E2F28C2
)

func NewFleet() *Fleet {
	return &Fleet{sym: newSymbols(shape{rate: 12000, baud: 1200, pulse: 1200, roll: 1, plain: true, hold: 40}), rows: order(23), open: map[uint32]*Notice{}}
}

func (f *Fleet) Locked() bool        { return f.in }
func (f *Fleet) Offset() float64     { return f.sym.carrier }
func (f *Fleet) Points() []complex64 { return f.sym.points }

// match compares the first two bits of each of the 64 rows with the
// synchronisation word: +128 or -128 is perfect.
func match(x []float32) (n int) {
	for r := range 64 {
		one := uint64(fleetSync)>>(63-r)&1 == 1
		for _, v := range x[r*162 : r*162+2] {
			if v < 0 == one {
				n++
			} else {
				n--
			}
		}
	}
	return
}

// Process takes samples at 12 kHz. packet gets each packet with a good
// checksum, frame the number of a frame when it is complete.
func (f *Fleet) Process(iq []complex64, packet func(p []byte)) {
	f.sym.process(iq, func(v float32) {
		f.got = append(f.got, v)
		if len(f.got) < fleetFrame {
			return
		}
		x := f.got[len(f.got)-fleetFrame:]
		if f.in && len(f.got) < 2*fleetFrame {
			return
		}
		n := match(x)
		if n > 95 || n < -95 {
			f.in, f.miss = true, 0
		} else if f.in {
			if f.miss++; f.miss > 1 {
				f.in = false
			}
		}
		if !f.in {
			if len(f.got) > 4*fleetFrame {
				f.got = append(f.got[:0], x...)
			}
			return
		}
		f.frame(x, n < 0, packet)
		f.got = append(f.got[:0], x...) // the next one ends a frame later
	})
}

// flips tells which groups of four octets are sent inverted.
var flips = func() (s [160]bool) {
	s[7] = true
	for i := 8; i < len(s); i++ {
		s[i] = s[i-4] != s[i-5] != s[i-6] != s[i-8]
	}
	return
}()

func (f *Fleet) frame(x []float32, neg bool, packet func(p []byte)) {
	soft := make([]float32, 0, 64*160)
	for r := range 64 {
		soft = append(soft, x[r*162+2:(r+1)*162]...)
	}
	if neg {
		for i := range soft {
			soft[i] = -soft[i]
		}
	}
	var d decoder
	soft = spread(soft, &f.rows)
	for i := 0; i < len(soft); i += 2 {
		d.step(soft[i], soft[i+1])
	}
	b := octets(d.trace(0))
	for i := range b {
		if flips[i/4] {
			b[i] = ^b[i]
		}
	}
	for len(b) > 3 && b[0] != 0 {
		n := size(b)
		if n < 4 || n > len(b) || !fletcher(b[:n]) {
			f.Bad++
			return
		}
		f.Good++
		f.split(b[:n], packet)
		b = b[n:]
	}
}

// size of a packet, by its first bytes.
func size(b []byte) int {
	switch b[0] & 0xc0 {
	case 0x80:
		return int(b[1]) + 2
	case 0xc0:
		return int(b[1])<<8 + int(b[2]) + 3
	}
	return int(b[0]&15) + 1
}

// split joins a packet that did not fit into one frame: BD holds the first
// part of it, BE the others.
func (f *Fleet) split(p []byte, packet func(p []byte)) {
	switch p[0] {
	case 0xbd:
		f.part = append(f.part[:0], p[2:len(p)-2]...)
	case 0xbe:
		if len(f.part) == 0 {
			return
		}
		f.part = append(f.part, p[2:len(p)-2]...)
	default:
		packet(p)
		return
	}
	if len(f.part) < 3 {
		return
	}
	// It comes without its own checksum; those of the parts were good.
	if n := size(f.part); len(f.part) >= n-2 {
		if len(f.part) == n-2 && n > 4 {
			packet(append(f.part, 0, 0))
		}
		f.part = f.part[:0]
	}
}

func fletcher(p []byte) bool {
	var a, c byte
	n := len(p) - 2
	for i, v := range p {
		if i >= n {
			v = 0
		}
		a += v
		c += a
	}
	return p[n] == a-c && p[n+1] == c-2*a
}

// addressed gives the length of the address for each service.
func addressed(service byte) int {
	switch service {
	case 0x00:
		return 1
	case 0x11, 0x31:
		return 4
	case 0x02, 0x72:
		return 5
	case 0x13, 0x23, 0x33, 0x73:
		return 6
	case 0x04, 0x14, 0x24, 0x34, 0x44:
		return 7
	}
	return 3
}

// public tells whether a service is a safety broadcast to everyone, rather
// than one that shipping companies and news agencies pay for.
func public(service byte) bool {
	switch service {
	case 0x00, 0x04, 0x13, 0x14, 0x24, 0x31, 0x34, 0x44:
		return true
	}
	return false
}

// Broadcast reads a packet of the enhanced group call service. Only safety
// broadcasts to all ships are read; private messages are left alone.
func (f *Fleet) Broadcast(p []byte, at time.Time) (n *Notice) {
	if len(p) < 12 || p[0] < 0xb0 || p[0] > 0xb2 || !public(p[2]) {
		return nil
	}
	for k, v := range f.open {
		if at.Sub(v.At) > 20*time.Minute {
			delete(f.open, k)
		}
	}
	id, part, adr := int(p[4])<<8|int(p[5]), int(p[6]), addressed(p[2])
	if len(p) < 8+adr+3 {
		return nil
	}
	key := uint32(p[2])<<16 | uint32(id)
	n = f.open[key]
	if n == nil {
		n = &Notice{Service: p[2], Priority: int(p[3] >> 5 & 3), ID: id, Area: area(p[2], p[9]), Parts: map[int]string{}, Last: -1}
		f.open[key] = n
	}
	n.At = at
	var t strings.Builder
	for _, c := range p[8+adr : len(p)-2] {
		if p[7] != 0 { // not plain letters
			break
		}
		if c &= 0x7f; c == '\n' || c >= ' ' && c < 0x7f {
			t.WriteByte(c)
		}
	}
	// Most packets come in two pieces with the same number, a short B1 and a
	// long B2.
	part *= 2
	switch p[0] {
	case 0xb0:
		n.Parts[part+1] = ""
	case 0xb2:
		part++
	}
	n.Parts[part] = t.String()
	if p[3]&0x80 == 0 {
		n.Last = part | 1
	}
	n.Text, n.Done = "", n.Last >= 0
	top := n.Last
	for k := range n.Parts {
		top = max(top, k)
	}
	gap := false
	for k := 2; k <= top; k++ { // numbers start at 1
		s, ok := n.Parts[k]
		if !ok && !gap {
			s = "\n[part missing]\n"
		}
		gap = !ok
		n.Done = n.Done && ok
		n.Text += s
	}
	return n
}

// ServiceName says what kind of broadcast it is.
func ServiceName(s byte) string {
	switch s {
	case 0x00:
		return "To all ships"
	case 0x04:
		return "Navigation or weather warning, rectangle"
	case 0x13:
		return "Coastal warning"
	case 0x14:
		return "Shore to ship distress alert"
	case 0x24:
		return "Urgency or warning, circle"
	case 0x31:
		return "Navigation or weather warning"
	case 0x34:
		return "Search and rescue, rectangle"
	case 0x44:
		return "Search and rescue, circle"
	}
	return ""
}

// area names the sea area that some services put into the address.
func area(service, code byte) string {
	if (service == 0x31 || service == 0x13) && code >= 1 && code <= 21 {
		return "NAVAREA " + roman(int(code))
	}
	return ""
}

func roman(n int) (s string) {
	for _, x := range []struct {
		n int
		s string
	}{{10, "X"}, {9, "IX"}, {5, "V"}, {4, "IV"}, {1, "I"}} {
		for n >= x.n {
			s += x.s
			n -= x.n
		}
	}
	return
}

package satcom

import (
	"math"
	"math/bits"
)

// Aero receives one channel on which a ground station talks to all aircraft
// under a satellite without a pause (P channel, ICAO Annex 10 volume III
// chapter 4): 600 or 1200 bits per second, or 10500 on the fast ones.
type Aero struct {
	Baud  int
	sym   *symbols
	code  decoder
	rows  [64]int
	last  float32
	word  [2]uint64 // recent bits, for the two ways to read the axes
	k     int
	blind int // bits since the last sign of a frame
	way   int // which of them, and its sign
	sign  float32
	got   []float32
	in    bool
	miss  int
	info  []byte
	open  map[byte]*long
	// Good and Bad count units by their checksums since the channel was found.
	Good, Bad int
}

// Unit is what one signal unit or a finished series of them says.
type Unit struct {
	Type     byte
	Aircraft uint32 // ICAO address, 0 if none
	Station  byte   // ground station
	Data     []byte // of a finished message
	Broken   bool   // parts of the message were lost
	Raw      []byte
}

type long struct {
	head   Unit
	next   int
	whole  int // octets
	data   []byte
	broken bool
}

const aeroSync = 0xE15AE893

type layout struct {
	frame, start, block, cols int
}

func (a *Aero) layout() layout {
	switch a.Baud {
	case 600:
		return layout{1200, 48, 384, 6}
	case 1200:
		return layout{1200, 48, 576, 9}
	}
	return layout{5250, 258, 4992, 78}
}

// AeroRate is the sample rate for a channel of that speed, AeroWidth the
// bandwidth it needs.
func AeroRate(baud int) int {
	if baud > 1200 {
		return 48000
	}
	return 12000
}

func AeroWidth(baud int) float64 {
	if baud > 1200 {
		return 14000
	}
	return 5000
}

func NewAero(baud int) *Aero {
	s := shape{rate: 12000, baud: float64(baud), pulse: float64(baud), roll: .4, hold: 24}
	if baud > 1200 {
		s = shape{rate: 48000, baud: 10500, pulse: 5250, roll: 1, hold: 120}
	}
	return &Aero{Baud: baud, sym: newSymbols(s), rows: order(27), open: map[byte]*long{}}
}

func (a *Aero) Locked() bool        { return a.in }
func (a *Aero) Offset() float64     { return a.sym.carrier }
func (a *Aero) Points() []complex64 { return a.sym.points }

// Error is how far the bits are from their places, 0 = perfect, about .6 = noise.
func (a *Aero) Error() float64 { return math.Sqrt(a.sym.eye) }

// Process takes samples and hands every unit with a good checksum to emit.
func (a *Aero) Process(iq []complex64, emit func(Unit)) {
	l := a.layout()
	a.sym.process(iq, func(v float32) {
		a.k++
		if a.blind++; a.blind > 6*l.frame && !a.in { // perhaps not a carrier at all
			a.blind = 0
			a.sym.reset()
			return
		}
		var soft [2]float32
		if a.Baud > 1200 { // the two axes in turn, each with its own sign
			soft = [2]float32{v, v}
			if a.k>>1&1 == 1 {
				soft[0] = -v
			}
			if (a.k+1)>>1&1 == 1 {
				soft[1] = -v
			}
		} else { // the difference between neighbours carries the bit
			d := -v * a.last
			a.last = v
			soft[0] = max(-1.6, min(1.6, d))
		}
		if a.in {
			a.got = append(a.got, a.sign*soft[a.way])
			if len(a.got) == l.frame {
				a.frame(l, emit)
				a.got = a.got[:0]
			}
			return
		}
		for w := range soft {
			a.word[w] = a.word[w] << 1
			if soft[w] < 0 {
				a.word[w] |= 1
			}
			if a.Baud <= 1200 {
				if w == 0 && bits.OnesCount32(uint32(a.word[0])^aeroSync) <= 3 {
					a.begin(0, 1, false)
					return
				}
				continue
			}
			n := bits.OnesCount64(a.word[w] ^ twice)
			if n <= 6 || n >= 58 {
				sign := float32(1)
				if n >= 58 {
					sign = -1
				}
				a.begin(w, sign, true)
				return
			}
		}
	})
}

// twice is the synchronisation word with every bit doubled: both axes send it.
var twice = func() (w uint64) {
	for i := 31; i >= 0; i-- {
		b := uint64(aeroSync) >> i & 1
		w = w<<2 | b<<1 | b
	}
	return
}()

func (a *Aero) begin(way int, sign float32, fast bool) {
	a.way, a.sign, a.in, a.miss, a.blind = way, sign, true, 0, 0
	a.code, a.info = decoder{}, nil
	n := 32
	if fast {
		n = 64
	}
	a.got = make([]float32, n, a.layout().frame) // the word itself, already checked
	for i := range a.got {
		b := uint32(aeroSync) >> (31 - i*32/n) & 1
		a.got[i] = 1 - 2*float32(b)
	}
}

func (a *Aero) frame(l layout, emit func(Unit)) {
	wrong, n := 0, 32
	if l.frame > 1200 {
		n = 64
	}
	for i := range n {
		if (a.got[i] < 0) != (uint32(aeroSync)>>(31-i*32/n)&1 == 1) {
			wrong++
		}
	}
	if wrong > n/4 {
		if a.miss++; a.miss > 3 { // lost
			a.in, a.blind = false, 0
			a.sym.reset()
			clear(a.open)
			return
		}
	} else {
		a.miss = 0
	}
	for at := l.start; at < l.frame; at += l.block {
		a.info = append(a.info, a.code.push(spread(a.got[at:at+l.block], &a.rows))...)
	}
	size := (l.frame - l.start) / 2
	for len(a.info) >= size {
		scramble(a.info[:size])
		b := octets(a.info[:size])
		a.info = append(a.info[:0], a.info[size:]...)
		for i := 0; i+12 <= len(b); i += 12 {
			u := b[i : i+12]
			if s := sum16(u[:10]); byte(s) != u[10] || byte(s>>8) != u[11] {
				a.Bad++
				continue
			}
			a.Good++
			a.unit(u[:10], emit)
		}
	}
}

// scramble undoes the whitening, which starts anew in every frame.
func scramble(b []byte) {
	r := uint16(0b110100101011001) // first stage on the left
	for i := range b {
		v := byte(r>>14 ^ r&1)
		b[i] ^= v & 1
		r = r>>1 | uint16(v&1)<<14
	}
}

func (a *Aero) unit(u []byte, emit func(Unit)) {
	x := Unit{Type: u[0], Raw: append([]byte(nil), u...)}
	if u[0] >= 0xc0 { // continues a message; they count down to zero
		m, n := a.open[u[1]], int(u[0]&0x3f)
		if m == nil {
			return
		}
		if n > m.next { // the start of another one was lost
			delete(a.open, u[1])
			return
		}
		m.broken = m.broken || n != m.next
		m.next = n - 1
		m.data = append(m.data, u[2:]...)
		if n == 0 {
			delete(a.open, u[1])
			y := m.head
			y.Data, y.Broken = m.data[:min(len(m.data), m.whole)], m.broken
			emit(y)
		}
		return
	}
	switch u[0] {
	case 0x71: // begins a message to an aircraft
		x.address(u)
		n := int(u[6] & 0x3f)
		m := &long{head: x, next: n - 1, whole: 2 + (n-1)*8 + int(u[7]>>4), data: append([]byte(nil), u[8:]...)}
		if n == 0 {
			x.Data = m.data
			emit(x)
			return
		}
		a.open[u[5]] = m
		return
	case 0x10, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x30, 0x31, 0x32, 0x33, 0x34, 0x40, 0x41, 0x51, 0x61, 0x62:
		x.address(u)
	}
	emit(x)
}

func (x *Unit) address(u []byte) {
	x.Aircraft, x.Station = uint32(u[1])<<16|uint32(u[2])<<8|uint32(u[3]), u[4]
}

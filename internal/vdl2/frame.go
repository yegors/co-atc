package vdl2

// Frame is one link-layer frame (AVLC).
type Frame struct {
	To, From Address
	Command  bool
	Control  byte
	Data     []byte
	Fixed    int // octets repaired in the transmission
}

// Address of a station.
type Address struct {
	ID       uint32 `json:"id"`
	Aircraft bool   `json:"aircraft"`
	All      bool   `json:"all,omitempty"` // a broadcast
	Ground   bool   `json:"on_ground"`     // an aircraft that says it is on the ground
}

// Frames returns the frames in a burst. ok is false if it could not be read.
func (b Burst) Frames() (out []Frame, ok bool) {
	if len(b.Bits) < 25 {
		return nil, false
	}
	n := length(b.Bits)
	octets := (n + 7) / 8
	if n < 88 || len(b.Bits) < 25+8*coded(octets) {
		return nil, false
	}
	raw := make([]byte, coded(octets))
	for i := range raw {
		for k := 0; k < 8; k++ {
			raw[i] |= b.Bits[25+8*i+k] << k
		}
	}
	data, fixed := unpack(raw, octets)
	if fixed < 0 {
		return nil, false
	}
	// Frames lie between flags, 01111110; after five ones a zero was stuffed.
	var cur []byte
	var v byte
	bits, ones := 0, 0
	end := func() {
		if bits == 7 && len(cur) >= 11 && sum(cur) == 0xf0b8 { // the flag's first bits are in v
			if f, good := parse(cur[:len(cur)-2]); good {
				f.Fixed = fixed
				out = append(out, f)
			}
		}
		cur, v, bits = nil, 0, 0
	}
	for i := 0; i < n; i++ {
		bit := data[i/8] >> (i % 8) & 1
		if bit == 1 {
			ones++
		} else {
			if ones == 6 {
				ones = 0
				end()
				continue
			}
			if ones == 5 {
				ones = 0
				continue
			}
			ones = 0
		}
		v |= bit << bits
		if bits++; bits == 8 {
			cur = append(cur, v)
			v, bits = 0, 0
		}
	}
	return out, true
}

// sum is the frame check, CRC-16/X-25; a good frame leaves 0xf0b8.
func sum(b []byte) uint16 {
	c := uint16(0xffff)
	for _, v := range b {
		c ^= uint16(v)
		for i := 0; i < 8; i++ {
			if c&1 != 0 {
				c = c>>1 ^ 0x8408
			} else {
				c >>= 1
			}
		}
	}
	return c
}

func parse(b []byte) (f Frame, ok bool) {
	if len(b) < 9 {
		return f, false
	}
	to, from := address(b[:4]), address(b[4:8])
	f = Frame{To: station(to), From: station(from), Control: b[8], Data: b[9:]}
	f.Command = from>>27&1 == 0
	if f.From.Aircraft { // here the first bit has another meaning in each address
		f.From.Ground = to>>27&1 != 0
	}
	return f, true
}

// address collects the 28 bits of an address, which are sent highest first.
func address(b []byte) (a uint32) {
	for _, o := range b {
		for k := 1; k < 8; k++ {
			a = a<<1 | uint32(o>>k&1)
		}
	}
	return a
}

func station(a uint32) Address {
	kind := a >> 24 & 7
	return Address{ID: a & 0xffffff, Aircraft: kind == 1, All: kind == 7}
}

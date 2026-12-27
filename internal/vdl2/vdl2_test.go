package vdl2

import (
	"math"
	"math/cmplx"
	"math/rand"
	"strings"
	"testing"
)

// send makes the signal of a burst that carries one frame.
func send(frame []byte, offset, sigma float64) []complex64 {
	c := ^sum(frame)
	frame = append(append([]byte(nil), frame...), byte(c), byte(c>>8))
	var bits []byte
	flag := []byte{0, 1, 1, 1, 1, 1, 1, 0}
	bits = append(bits, flag...)
	ones := 0
	for _, v := range frame {
		for k := 0; k < 8; k++ {
			b := v >> k & 1
			bits = append(bits, b)
			if ones++; b == 0 {
				ones = 0
			}
			if ones == 5 {
				bits, ones = append(bits, 0), 0
			}
		}
	}
	bits = append(bits, flag...)
	n := len(bits)
	data := make([]byte, (n+7)/8)
	for i, b := range bits {
		data[i/8] |= b << (i % 8)
	}
	// Check octets: ask the decoder to fill in six that are missing.
	rows := (len(data) + block - 1) / block
	tab := make([][]byte, rows)
	for r := range tab {
		tab[r] = make([]byte, 255)
		copy(tab[r], data[r*block:min(len(data), (r+1)*block)])
		if repair(tab[r], checks) < 0 {
			panic("encoder")
		}
	}
	var raw []byte
	for col := 0; col < 255; col++ {
		for r := range tab {
			size, chk := min(block, len(data)-r*block), checks
			if size < block {
				chk = parity(size)
			}
			if col < size || col >= block && col-block < chk {
				raw = append(raw, tab[r][col])
			}
		}
	}
	raw[7] ^= 0x5a // an error on the way
	air := make([]byte, 25, 25+8*len(raw)+2)
	for i := 0; i < 17; i++ {
		air[3+i] = byte(n >> i & 1)
	}
	for _, v := range raw {
		for k := 0; k < 8; k++ {
			air = append(air, v>>k&1)
		}
	}
	for len(air)%3 != 0 {
		air = append(air, 0)
	}
	lfsr := uint16(0x6959)
	turns := append([]int{0, 0, 0, 0, 0}, unique...)
	for i := 0; i < len(air); i += 3 {
		t := 0
		for k := 0; k < 3; k++ {
			b := (lfsr ^ lfsr>>14) & 1
			lfsr = lfsr>>1 | b<<14
			t = t<<1 | int(air[i+k]^byte(b))
		}
		turns = append(turns, gray[t])
	}
	r := rand.New(rand.NewSource(9))
	z := make([]complex64, int(float64(len(turns)+20)*perSym)+Rate/20)
	sym := make([]complex128, len(turns))
	at := 0
	for i, t := range turns {
		at += t
		sym[i] = step(at)
	}
	for i := range z {
		p := float64(i-Rate/40) / perSym
		var v complex128
		for k := max(0, int(p)-6); k < min(len(sym), int(p)+7); k++ { // raised cosine
			t := p - float64(k)
			w := 1.0
			if t != 0 {
				w = math.Sin(math.Pi*t) / math.Pi / t
			}
			if d := 1 - 4*.36*t*t; math.Abs(d) > 1e-9 {
				w *= math.Cos(math.Pi*.6*t) / d
			}
			v += sym[k] * complex(w, 0)
		}
		v = v*cmplx.Rect(.1, 2*math.Pi*offset*float64(i)/Rate) + complex(sigma*r.NormFloat64(), sigma*r.NormFloat64())
		z[i] = complex64(v)
	}
	return z
}

func odd(s string) []byte { // ACARS characters carry parity
	b := []byte(s)
	for i, v := range b {
		p := byte(1)
		for k := 0; k < 7; k++ {
			p ^= v >> k & 1
		}
		b[i] = v | p<<7
	}
	return b
}

func TestMessage(t *testing.T) {
	for _, long := range []int{0, 300} {
		text := "N 43.811,W 79.439,3000" + strings.Repeat("X", long)
		// From aircraft ABCDEF to a ground station.
		addr := func(kind, id uint32) []byte {
			a := kind<<24 | id
			b := make([]byte, 4)
			for i := range b {
				for k := 0; k < 7; k++ {
					b[i] |= byte(a>>(27-7*i-k)&1) << (k + 1)
				}
			}
			return b
		}
		f := append(addr(4, 0x1024fa), addr(1, 0xabcdef)...)
		f[7] |= 1
		f = append(f, 0x24, 0xff, 0xff, 1)
		f = append(f, odd("2.N123AB\x15165\x02M01AXX0123"+text+"\x03")...)
		f = append(f, 0, 0, 0x7f)
		var got []Message
		z := send(f, 210, .008)
		d := NewDemod()
		for i := 0; i < len(z); i += 480 {
			d.Process(z[i:min(len(z), i+480)], func(b Burst) {
				fr, ok := b.Frames()
				if !ok {
					t.Errorf("burst not readable, error %.2f, length %d", b.Error, length(b.Bits))
				}
				for _, x := range fr {
					if x.From.ID != 0xabcdef || !x.From.Aircraft || x.To.ID != 0x1024fa || x.Fixed != 1 {
						t.Errorf("frame %+v", x)
					}
					got = append(got, Read(x))
				}
				if math.Abs(b.Offset-210) > 10 {
					t.Errorf("offset %.0f Hz, want 210", b.Offset)
				}
			})
		}
		if len(got) != 1 || got[0].Text != text || got[0].Reg != "N123AB" || got[0].Flight != "XX0123" || got[0].Label != "16" || !got[0].Down {
			t.Errorf("got %+v", got)
		}
	}
}

func TestNoise(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	z := make([]complex64, Rate*4)
	for i := range z {
		z[i] = complex(float32(r.NormFloat64()), float32(r.NormFloat64()))
	}
	NewDemod().Process(z, func(b Burst) {
		if f, _ := b.Frames(); len(f) > 0 {
			t.Error("a message out of noise")
		}
	})
}

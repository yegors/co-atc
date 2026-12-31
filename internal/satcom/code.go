// Package satcom reads what satellites send between 1.5 and 1.7 GHz: messages
// to aircraft and ships through Inmarsat, the ring alerts of Iridium, and
// which navigation satellites are heard and how well.
//
// Written from the published formats (ICAO Annex 10 volume III, ETSI and IMO
// documents, IS-GPS-200) and checked against signals off the air. JAERO,
// SatDump, Scytale-C and iridium-toolkit showed what matters in practice; no
// code was taken from them.
package satcom

import "math/bits"

// The convolutional code all Inmarsat services use: rate 1/2, 64 states. Of
// each pair the first value belongs to octal 133.
const (
	codeA, codeB = 0o133, 0o171
	traceback    = 96
)

type decoder struct {
	metric [64]float32
	past   [][64]uint8 // which of the two ways led to each state
}

// expect holds the pair of each transition as signs: +1 for a zero.
var expect = func() (t [64][2][2]float32) {
	for s := range t {
		for k := range t[s] {
			reg := uint(s>>5)<<6 | uint(s<<1&63) | uint(k)
			for i, g := range []uint{codeA, codeB} {
				t[s][k][i] = 1 - 2*float32(bits.OnesCount(reg&g)&1)
			}
		}
	}
	return
}()

func (d *decoder) step(a, b float32) {
	var next [64]float32
	var way [64]uint8
	top := float32(-1e30)
	for s := range next {
		p := s << 1 & 63
		e := &expect[s]
		x, y := d.metric[p]+a*e[0][0]+b*e[0][1], d.metric[p|1]+a*e[1][0]+b*e[1][1]
		if y > x {
			x, way[s] = y, 1
		}
		next[s] = x
		top = max(top, x)
	}
	for s := range next {
		next[s] -= top
	}
	d.metric = next
	d.past = append(d.past, way)
}

// trace returns the oldest bits, leaving keep undecided.
func (d *decoder) trace(keep int) []byte {
	n := len(d.past) - keep
	if n <= 0 {
		return nil
	}
	best := 0
	for s, v := range d.metric {
		if v > d.metric[best] {
			best = s
		}
	}
	out := make([]byte, n)
	for i := len(d.past) - 1; i >= 0; i-- {
		if i < n {
			out[i] = byte(best >> 5)
		}
		best = best<<1&63 | int(d.past[i][best])
	}
	d.past = append(d.past[:0], d.past[n:]...)
	return out
}

// push takes soft values, positive for zero, and returns the bits decided.
func (d *decoder) push(soft []float32) []byte {
	for i := 0; i+1 < len(soft); i += 2 {
		d.step(soft[i], soft[i+1])
	}
	return d.trace(traceback)
}

// order is the sequence of the rows after interleaving: every k-th of 64.
func order(k int) (r [64]int) {
	for i := range r {
		r[i] = i * k & 63
	}
	return
}

// spread undoes an interleaver of 64 rows: written by columns, sent by rows.
func spread(x []float32, rows *[64]int) []float32 {
	n := len(x) / 64
	out := make([]float32, len(x))
	for c := range n {
		for r, from := range rows {
			out[c*64+r] = x[from*n+c]
		}
	}
	return out
}

// octets packs bits, the first one lowest.
func octets(b []byte) []byte {
	out := make([]byte, len(b)/8)
	for i := range out {
		for k := range 8 {
			out[i] |= b[i*8+k] << k
		}
	}
	return out
}

// sum16 is the CRC of HDLC.
func sum16(b []byte) uint16 {
	c := uint16(0xffff)
	for _, v := range b {
		c ^= uint16(v)
		for range 8 {
			if c&1 == 1 {
				c = c>>1 ^ 0x8408
			} else {
				c >>= 1
			}
		}
	}
	return ^c
}

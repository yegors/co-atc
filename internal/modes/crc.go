package modes

// Mode S parity: a 24-bit CRC with generator 0xFFF409, as specified in ICAO
// Annex 10 Volume IV.
const generator = 0xFFF409

var crcTable = func() (t [256]uint32) {
	for i := range t {
		c := uint32(i) << 16
		for b := 0; b < 8; b++ {
			c <<= 1
			if c&0x1000000 != 0 {
				c ^= 0x1000000 | generator
			}
		}
		t[i] = c
	}
	return
}()

// residual is zero for an intact extended squitter. For replies whose parity
// is overlaid with an address it is that address.
func residual(m []byte) uint32 {
	c := uint32(0)
	n := len(m) - 3
	for _, b := range m[:n] {
		c = (c<<8 ^ crcTable[byte(c>>16)^b]) & 0xffffff
	}
	return c ^ uint32(m[n])<<16 ^ uint32(m[n+1])<<8 ^ uint32(m[n+2])
}

// syndromes maps the residual caused by one wrong bit to its position, for
// long and short messages.
var longSyndrome, shortSyndrome = syndromes(14), syndromes(7)

func syndromes(n int) map[uint32]int {
	t := make(map[uint32]int, n*8)
	for i := 0; i < n*8; i++ {
		m := make([]byte, n)
		m[i/8] = 0x80 >> (i % 8)
		t[residual(m)] = i
	}
	return t
}

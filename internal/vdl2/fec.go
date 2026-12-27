package vdl2

// Data is protected by a Reed-Solomon code: blocks of 249 octets with 6 check
// octets, fewer for a short last block, interleaved over the transmission.
const (
	block  = 249
	checks = 6
	first  = 120 // power of the first root
)

var exp, logs = func() (e [512]byte, l [256]int) {
	x := 1
	for i := 0; i < 255; i++ {
		e[i], e[i+255] = byte(x), byte(x)
		l[x] = i
		if x <<= 1; x > 255 {
			x ^= 0x187
		}
	}
	return
}()

func times(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return exp[logs[a]+logs[b]]
}

// parity is the number of check octets sent for n data octets.
func parity(n int) int {
	switch {
	case n < 3:
		return 0
	case n < 31:
		return 2
	case n < 68:
		return 4
	}
	return 6
}

// coded is the number of octets on the air for n data octets.
func coded(n int) int {
	c := n + n/block*checks
	if r := n % block; r > 0 {
		c += parity(r)
	}
	return c
}

// unpack undoes the interleaving and repairs errors. fixed is the number of
// repaired octets, -1 if there were too many errors.
func unpack(raw []byte, n int) (data []byte, fixed int) {
	rows := (n + block - 1) / block
	tab := make([][]byte, rows)
	size, check := make([]int, rows), make([]int, rows)
	for i := range tab {
		tab[i] = make([]byte, 255)
		size[i], check[i] = block, checks
	}
	if r := n % block; r > 0 {
		size[rows-1], check[rows-1] = r, parity(r)
	}
	at := 0
	fill := func(from, to int, has func(row, col int) bool) {
		for c := from; c < to; c++ {
			for r := range tab {
				if has(r, c) && at < len(raw) {
					tab[r][c] = raw[at]
					at++
				}
			}
		}
	}
	fill(0, block, func(r, c int) bool { return c < size[r] })
	fill(block, 255, func(r, c int) bool { return c-block < check[r] })
	for r, t := range tab {
		f := repair(t, checks-check[r])
		if f < 0 {
			return nil, -1
		}
		fixed += f
		data = append(data, t[:size[r]]...)
	}
	return data, fixed
}

// repair corrects a block in place. The last missing octets were not sent.
// Berlekamp-Massey with erasures, Chien search and Forney's formula.
func repair(t []byte, missing int) int {
	var syn [checks]byte
	bad := false
	for i := range syn {
		var s byte
		for _, v := range t {
			s = times(s, exp[(first+i)%255]) ^ v
		}
		syn[i] = s
		bad = bad || s != 0
	}
	if !bad {
		return 0
	}
	// Locator that starts with the known erasures.
	loc := make([]byte, checks+1)
	loc[0] = 1
	for m := 0; m < missing; m++ {
		x := exp[m] // position counted from the end
		for i := checks; i > 0; i-- {
			loc[i] ^= times(loc[i-1], x)
		}
	}
	prev := append([]byte(nil), loc...)
	el := missing
	for r := missing; r < checks; r++ {
		var d byte
		for i := 0; i <= r; i++ {
			d ^= times(loc[i], syn[r-i])
		}
		prev = append([]byte{0}, prev[:checks]...)
		if d == 0 {
			continue
		}
		next := append([]byte(nil), loc...)
		for i := range next {
			next[i] ^= times(d, prev[i])
		}
		if 2*el <= r+missing {
			el = r + 1 + missing - el
			inv := exp[255-logs[d]]
			for i := range prev {
				prev[i] = times(loc[i], inv)
			}
		}
		loc = next
	}
	deg := 0
	for i, v := range loc {
		if v != 0 {
			deg = i
		}
	}
	var om [checks]byte
	for i := range om {
		for j := 0; j <= i; j++ {
			om[i] ^= times(syn[i-j], loc[j])
		}
	}
	found := 0
	for p := 0; p < 255; p++ { // position from the end
		inv := (255 - p) % 255
		var v byte
		for i := deg; i >= 0; i-- {
			v = times(v, exp[inv]) ^ loc[i]
		}
		if v != 0 {
			continue
		}
		found++
		var num, den byte
		for i := checks - 1; i >= 0; i-- {
			num = times(num, exp[inv]) ^ om[i]
		}
		for i := 1; i <= deg; i += 2 {
			den ^= times(loc[i], exp[inv*(i-1)%255])
		}
		if den == 0 {
			return -1
		}
		// X^(1-first)
		k := ((1-first)*p%255 + 255) % 255
		t[254-p] ^= times(times(num, exp[255-logs[den]]), exp[k])
	}
	if found != deg {
		return -1
	}
	for i := range syn { // verify
		var s byte
		for _, v := range t {
			s = times(s, exp[(first+i)%255]) ^ v
		}
		if s != 0 {
			return -1
		}
	}
	return max(0, found-missing)
}

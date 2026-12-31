package satcom

import (
	"math"
	"math/bits"
	"math/cmplx"
	"math/rand"
	"strings"
	"testing"
	"time"
)

// All signals here are made by the test itself, from the published formats.

func encode(info []byte) (out []byte) {
	s := uint(0)
	for _, u := range info {
		reg := uint(u)<<6 | s
		out = append(out, byte(bits.OnesCount(reg&codeA)&1), byte(bits.OnesCount(reg&codeB)&1))
		s = reg >> 1
	}
	return
}

func interleave(x []byte, k int) []byte {
	rows, n := order(k), len(x)/64
	out := make([]byte, len(x))
	for c := range n {
		for r, to := range rows {
			out[to*n+c] = x[c*64+r]
		}
	}
	return out
}

func unpack(b []byte) (out []byte) {
	for _, v := range b {
		for k := range 8 {
			out = append(out, v>>k&1)
		}
	}
	return
}

// modulate sends values, each turned by a quarter against the last unless plain.
func modulate(v []float64, s shape, hz, noise float64) []complex64 {
	r := rand.New(rand.NewSource(1))
	n := int(float64(len(v)+40) / s.baud * float64(s.rate))
	out := make([]complex64, n)
	for i := range out {
		t := float64(i) / float64(s.rate)
		var z complex128
		mid := int(t * s.baud)
		reach := int(8 * s.baud / s.pulse)
		for k := max(0, mid-reach-20); k <= min(len(v)-1, mid+reach-20); k++ {
			p := complex(v[k]*rootCosine((t-(float64(k)+20)/s.baud)*s.pulse, s.roll), 0)
			if !s.plain {
				p *= [4]complex128{1, 1i, -1, -1i}[k&3]
			}
			z += p
		}
		z *= cmplx.Exp(complex(0, 2*math.Pi*hz*t+.7))
		out[i] = complex64(z + complex(r.NormFloat64()*noise, r.NormFloat64()*noise))
	}
	return out
}

func unit12(b ...byte) []byte {
	u := make([]byte, 12)
	copy(u, b)
	s := sum16(u[:10])
	u[10], u[11] = byte(s), byte(s>>8)
	return u
}

func TestAero(t *testing.T) {
	text := "\xff\xff\x01HELLO AIRCRAFT!"
	units := [][]byte{unit12(0x71, 0xab, 0xcd, 0xef, 0x44, 7, 2, 0x80, text[0], text[1]), unit12(0xc1, 7, text[2], text[3], text[4], text[5], text[6], text[7], text[8], text[9]), unit12(0xc0, 7, text[10], text[11], text[12], text[13], text[14], text[15], text[16], text[17])}
	for _, baud := range []int{600, 1200, 10500} {
		a := NewAero(baud)
		l := a.layout()
		size := (l.frame - l.start) / 2
		var info []byte
		frames := 14
		for f := range frames {
			var b []byte
			for i := range size / 96 {
				u := unit12(0x01, byte(f), byte(i))
				if f > 6 && f < 10 && i < 3 {
					u = units[i]
				}
				b = append(b, unpack(u)...)
			}
			scramble(b)
			info = append(info, b...)
		}
		coded := encode(info)
		var v []float64
		last := 1.0
		for f := range frames {
			var x []byte
			for i := 31; i >= 0; i-- {
				b := byte(uint32(aeroSync) >> i & 1)
				if x = append(x, b); baud > 1200 {
					x = append(x, b)
				}
			}
			x = append(x, make([]byte, l.start-len(x))...)
			for i := len(x) / 3; i < l.start; i++ {
				if i >= 64 || baud <= 1200 && i >= 32 {
					x[i] = byte(i*i/3) & 1
				}
			}
			c := coded[f*size*2 : (f+1)*size*2]
			for i := 0; i < len(c); i += l.block {
				x = append(x, interleave(c[i:i+l.block], 27)...)
			}
			for _, b := range x {
				s := 1 - 2*float64(b)
				if baud > 1200 {
					if len(v)>>1&1 == 1 {
						s = -s
					}
				} else {
					last *= -s
					s = last
				}
				v = append(v, s)
			}
		}
		iq := modulate(v, a.sym.shape, 137, .25)
		got, all := 0, 0
		for i := 0; i+240 <= len(iq); i += 240 {
			a.Process(iq[i:i+240], func(u Unit) {
				if all++; u.Data != nil {
					got++
					if string(u.Data) != text || u.Aircraft != 0xabcdef || u.Station != 0x44 || u.Broken {
						t.Errorf("%d: %+v", baud, u)
					}
				}
			})
		}
		if got < 2 || a.Bad > 0 || math.Abs(a.Offset()-137) > 3 {
			t.Errorf("%d bit/s: %d messages, %d units good, %d bad, offset %.1f", baud, got, a.Good, a.Bad, a.Offset())
		}
	}
}

func seal(p []byte) []byte {
	p = append(p, 0, 0)
	var a, c byte
	for _, v := range p {
		a += v
		c += a
	}
	n := len(p) - 2
	p[n], p[n+1] = a-c, c-2*a
	return p
}

func TestFleet(t *testing.T) {
	head := func(kind byte, private, more bool, part byte, text string) []byte {
		p := []byte{kind, 0, 0x31, 0x21, 0x12, 0x34, part, 0, 0x28, 5, 0, 0}
		if private {
			p[2] = 0x02
			p = append(p, 0)
		}
		if more {
			p[3] |= 0x80
		}
		p = append(p, text...)
		p[1] = byte(len(p))
		return seal(p)
	}
	whole := head(0xb2, false, false, 2, " AND THE END") // sent in two parts
	inner := whole[:len(whole)-2]
	frames := [][]byte{{}, nil, nil}
	for _, p := range [][]byte{head(0xb1, false, true, 1, "SECURITE "), head(0xb2, false, true, 1, "BUOY ADRIFT"), head(0xb0, true, false, 1, "SECRET"), head(0xb1, false, false, 2, ", CAUTION"), seal(append([]byte{0xbd, 12}, inner[:10]...))} {
		frames[0] = append(frames[0], p...)
	}
	frames[1] = seal(append([]byte{0xbe, byte(len(inner) - 10 + 2)}, inner[10:]...))
	var v []float64
	for _, f := range frames {
		b := append(append([]byte{}, f...), make([]byte, 640-len(f))...)
		for i := range b {
			if flips[i/4] {
				b[i] = ^b[i]
			}
		}
		x := interleave(encode(unpack(b)), 23)
		for r := range 64 {
			s := byte(uint64(fleetSync) >> (63 - r) & 1)
			for _, c := range append([]byte{s, s}, x[r*160:(r+1)*160]...) {
				v = append(v, 2*float64(c)-1)
			}
		}
	}
	d := NewFleet()
	iq := modulate(v, d.sym.shape, -210, .25)
	var last Notice
	for i := 0; i+240 <= len(iq); i += 240 {
		d.Process(iq[i:i+240], func(p []byte) {
			if n := d.Broadcast(p, time.Unix(0, 0)); n != nil {
				last = *n
				if strings.Contains(n.Text, "SECRET") {
					t.Error("a private message was read")
				}
			}
		})
	}
	if last.Text != "SECURITE BUOY ADRIFT, CAUTION AND THE END" || !last.Done || last.Area != "NAVAREA V" || last.Priority != 1 || d.Bad > 0 {
		t.Errorf("%+v, %d good, %d bad", last, d.Good, d.Bad)
	}
}

func TestIridium(t *testing.T) {
	// Satellite 42, beam 17, over 0 N 90 E at 780 km.
	var v uint64
	put := func(x uint64, n int) { v = v<<n | x&(1<<n-1) }
	put(42, 7)
	put(17, 6)
	for _, k := range []int{0, 1788, 0} {
		put(0, 1)
		put(uint64(k), 11)
	}
	put(0, 14)
	var w [3]uint32
	for i := range w {
		d := uint32(v>>(42-21*i)) & (1<<21 - 1)
		x := d << 10
		x |= remainder(x)
		w[i] = x<<1 | uint32(bits.OnesCount32(x)&1)
	}
	b := make([]int, 96)
	var seen [3]int
	for i := 47; i >= 0; i-- {
		k := (47 - i) % 3
		p := int(w[k] >> (30 - 2*seen[k]) & 3)
		seen[k]++
		b[2*i+1], b[2*i] = p>>1, p&1
	}
	phase := 0
	syms := make([]float64, 0, 200)
	for range 64 {
		syms = append(syms, 0)
	}
	for _, x := range ringWord {
		syms = append(syms, float64(x))
		phase = x
	}
	for i := 0; i < 96; i += 2 {
		phase += [4]int{0, 1, 3, 2}[b[i]<<1|b[i+1]]
		syms = append(syms, float64(phase&3))
	}
	for range 100 {
		syms = append(syms, 0)
	}
	r := rand.New(rand.NewSource(2))
	iq := make([]complex64, 25000)
	for i := range iq {
		var z complex128
		if m := (i - 9000) / 10; i >= 9000 {
			for k := max(0, m-7); k <= min(len(syms)-1, m+7); k++ {
				z += cmplx.Exp(complex(0, syms[k]*math.Pi/2)) * complex(rootCosine(float64(i-9000-k*10)/10, .4), 0)
			}
		}
		z *= cmplx.Exp(complex(0, 2*math.Pi*12345*float64(i)/RingRate))
		iq[i] = complex64(z + complex(r.NormFloat64()*.5, r.NormFloat64()*.5))
	}
	d := NewIridium()
	var got []Ring
	for i := 0; i+5000 <= len(iq); i += 5000 {
		d.Process(iq[i:i+5000], func(r Ring) { got = append(got, r) })
	}
	if len(got) != 1 || got[0].Satellite != 42 || got[0].Beam != 17 || math.Abs(got[0].Lat) > .1 || math.Abs(got[0].Lon-90) > .1 || math.Abs(got[0].Altitude-781) > 1 || math.Abs(got[0].Shift-12345) > 60 {
		t.Errorf("%+v, %d tones", got, d.Heard)
	}
}

func TestSky(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	iq := make([]complex64, SkyLook)
	add := func(prn, delay int, hz, cn0 float64) {
		c := gold(goldDelay[prn])
		a := math.Sqrt(2 * math.Pow(10, cn0/10) / SkyRate)
		for i := range iq {
			bit := float64(1 - 2*(i/40000&1))
			iq[i] += complex64(cmplx.Exp(complex(0, 2*math.Pi*hz*float64(i)/SkyRate)) * complex(a*bit*float64(c[((i+delay)%skyN)*1023/skyN]), 0))
		}
	}
	for i := range iq {
		iq[i] = complex(float32(r.NormFloat64()), float32(r.NormFloat64()))
	}
	add(7, 333, 1230, 45)
	add(131, 1200, -400, 40)
	got := NewSky().Look(iq)
	if len(got) != 2 || got[0].PRN != 7 || got[1].PRN != 131 || got[1].System != "SBAS" || math.Abs(got[0].CN0-45) > 1.5 || math.Abs(got[1].CN0-40) > 2 || math.Abs(got[0].Doppler-1230) > 15 {
		t.Errorf("%+v", got)
	}
}

// Noise alone must give nothing at all.
func TestNoise(t *testing.T) {
	r := rand.New(rand.NewSource(4))
	iq := make([]complex64, 48000*12)
	for i := range iq {
		iq[i] = complex(float32(r.NormFloat64()), float32(r.NormFloat64()))
	}
	a, b, f, i, s := NewAero(600), NewAero(10500), NewFleet(), NewIridium(), NewSky()
	s2, _ := NewSurvey(2400000)
	for k := 0; k+4800 <= len(iq); k += 4800 {
		x := iq[k : k+4800]
		a.Process(x, func(u Unit) { t.Errorf("aero %+v", u) })
		b.Process(x, func(u Unit) { t.Errorf("fast aero %+v", u) })
		f.Process(x, func(p []byte) { t.Errorf("ships % x", p) })
		i.Process(x, func(r Ring) { t.Errorf("ring %+v", r) })
		s2.Add(x)
	}
	if got := s.Look(iq); len(got) > 0 {
		t.Errorf("sky %+v", got)
	}
	if got := s2.Carriers(.85); len(got) > 0 {
		t.Errorf("carriers %+v", got)
	}
}

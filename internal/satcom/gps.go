package satcom

import (
	"math"

	"github.com/yegors/co-atc/internal/dsp"
)

// Sky finds navigation satellites on 1575.42 MHz by the codes they send: GPS,
// and the geostationary ones that send corrections for aviation (WAAS, EGNOS).
// It measures how strong they are; it does not work out a position.
type Sky struct {
	fft   *dsp.FFT
	codes map[int][]complex64 // spectra, conjugated
	order []int
}

// Fix is one satellite heard.
type Fix struct {
	PRN     int     `json:"prn"`
	System  string  `json:"system"`
	CN0     float64 `json:"cn0"`     // dB-Hz
	Doppler float64 `json:"doppler"` // hertz, with the error of the radio's clock
	Ratio   float64 `json:"-"`       // of the peak to the next best place
}

const (
	SkyFreq  = 1575420000
	SkyRate  = 2000000
	SkyWidth = 1900000
	skyN     = SkyRate / 1000
	// SkyLook is how many samples Look takes: 80 ms.
	SkyLook = 80 * skyN
)

// goldDelay of the second register for each satellite.
var goldDelay = map[int]int{1: 5, 2: 6, 3: 7, 4: 8, 5: 17, 6: 18, 7: 139, 8: 140, 9: 141, 10: 251, 11: 252, 12: 254, 13: 255, 14: 256, 15: 257, 16: 258, 17: 469, 18: 470, 19: 471, 20: 472, 21: 473, 22: 474, 23: 509, 24: 512, 25: 513, 26: 514, 27: 515, 28: 516, 29: 859, 30: 860, 31: 861, 32: 862,
	123: 21, 127: 657, 128: 634, 131: 1012, 133: 603, 135: 359, 136: 595, 138: 386}

func gold(delay int) (c [1023]float32) {
	var a, b [1023]int
	r, s := [10]int{}, [10]int{}
	for i := range r {
		r[i], s[i] = 1, 1
	}
	for i := range a {
		a[i], b[i] = r[9], s[9]
		x, y := r[2]^r[9], s[1]^s[2]^s[5]^s[7]^s[8]^s[9]
		copy(r[1:], r[:9])
		copy(s[1:], s[:9])
		r[0], s[0] = x, y
	}
	for i := range c {
		c[i] = 1 - 2*float32(a[i]^b[(i-delay+1023)%1023])
	}
	return
}

func NewSky() *Sky {
	s := &Sky{codes: map[int][]complex64{}}
	s.fft, _ = dsp.NewFFT(skyN)
	for prn := 1; prn <= 138; prn++ {
		d, ok := goldDelay[prn]
		if !ok {
			continue
		}
		c := gold(d)
		x := make([]complex64, skyN)
		for i := range x {
			x[i] = complex(c[i*1023/skyN], 0)
		}
		s.fft.Forward(x)
		for i, v := range x {
			x[i] = complex(real(v), -imag(v))
		}
		s.codes[prn] = x
		s.order = append(s.order, prn)
	}
	return s
}

// Look searches SkyLook samples. It takes about a second of one processor.
func (s *Sky) Look(iq []complex64) (out []Fix) {
	const step, most = 500, 7000
	blocks := SkyLook / skyN
	type cell struct {
		peak float64
		hz   int
		at   int
	}
	best := map[int]cell{}
	next := map[int]float64{}
	mean := map[int]float64{}
	spectra := make([][]complex64, blocks)
	buf := make([]complex64, skyN)
	for hz := -most; hz <= most; hz += step {
		for b := range blocks {
			x := make([]complex64, skyN)
			for i := range x {
				sn, cs := math.Sincos(-2 * math.Pi * float64(hz) * float64(b*skyN+i) / SkyRate)
				x[i] = iq[b*skyN+i] * complex(float32(cs), float32(sn))
			}
			s.fft.Forward(x)
			spectra[b] = x
		}
		for _, prn := range s.order {
			code := s.codes[prn]
			sum := make([]float64, skyN)
			for _, x := range spectra {
				for i := range buf {
					buf[i] = x[i] * code[i]
				}
				s.fft.Inverse(buf)
				for i, v := range buf {
					sum[i] += float64(real(v)*real(v) + imag(v)*imag(v))
				}
			}
			at, total := 0, 0.0
			for i, v := range sum {
				total += v
				if v > sum[at] {
					at = i
				}
			}
			if sum[at] > best[prn].peak {
				best[prn] = cell{sum[at], hz, at}
				mean[prn] = total / skyN
			}
			for i, v := range sum { // the best elsewhere
				d := (i - at + skyN) % skyN
				if d > 4 && d < skyN-4 {
					next[prn] = max(next[prn], v)
				}
			}
		}
	}
	for _, prn := range s.order {
		c := best[prn]
		if c.peak < 1.35*next[prn] {
			continue
		}
		snr := c.peak/mean[prn] - 1 // in one millisecond
		f := Fix{PRN: prn, System: "GPS", CN0: math.Round(10*math.Log10(snr*1000)*10) / 10, Doppler: s.fine(iq, prn, c.hz, c.at), Ratio: c.peak / next[prn]}
		if prn > 32 {
			f.System = "SBAS"
		}
		out = append(out, f)
	}
	return
}

// fine measures the frequency better than the search steps, from the turn
// between neighbouring milliseconds. Data bits turn it by half; so it squares.
func (s *Sky) fine(iq []complex64, prn, hz, at int) float64 {
	c := gold(goldDelay[prn])
	var last, sum complex128
	for b := 0; b < SkyLook/skyN-1; b++ {
		var v complex128
		for i := range skyN {
			sn, cs := math.Sincos(-2 * math.Pi * float64(hz) * float64(b*skyN+i) / SkyRate)
			v += complex128(iq[b*skyN+i]*complex(float32(cs), float32(sn))) * complex(float64(c[((i-at+skyN)%skyN)*1023/skyN]), 0)
		}
		v *= v
		sum += v * complex(real(last), -imag(last))
		last = v
	}
	return float64(hz) + math.Round(math.Atan2(imag(sum), real(sum))/4/math.Pi*1000)
}

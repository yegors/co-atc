package satcom

import (
	"math"
	"slices"

	"github.com/yegors/co-atc/internal/dsp"
)

// Survey finds the steady carriers in a wide window.
type Survey struct {
	rate  int
	fft   *dsp.FFT
	sum   []float64
	win   []float32
	looks int
}

// Carrier is one hump in the spectrum.
type Carrier struct {
	Offset float64 // hertz from the middle of the window
	Width  float64
	SNR    float64 // dB, strongest 500 Hz over the noise beside it
}

func NewSurvey(rate int) (*Survey, error) {
	f, err := dsp.NewFFT(rate / dsp.BinHz)
	if err != nil {
		return nil, err
	}
	s := &Survey{rate: rate, fft: f, sum: make([]float64, f.Size())}
	for i := range f.Size() {
		s.win = append(s.win, float32(1-math.Cos(2*math.Pi*float64(i)/float64(f.Size()))))
	}
	return s, nil
}

// Add looks at some samples. A few percent of all are enough.
func (s *Survey) Add(iq []complex64) {
	n := s.fft.Size()
	buf := make([]complex64, n)
	for ; len(iq) >= n; iq = iq[n:] {
		for i, v := range iq[:n] {
			buf[i] = v * complex(s.win[i], 0)
		}
		s.fft.Forward(buf)
		for i, v := range buf {
			s.sum[(i+n/2)%n] += float64(real(v)*real(v) + imag(v)*imag(v))
		}
		s.looks++
	}
}

// Looks is how many spectra went in since the last result.
func (s *Survey) Looks() int { return s.looks }

// Carriers returns what stands out and starts over. usable is the part of the
// window that is not dampened at the edges.
func (s *Survey) Carriers(usable float64) (out []Carrier) {
	n := len(s.sum)
	d := make([]float64, n)
	for i, v := range s.sum {
		d[i] = 10 * math.Log10(v+1e-20)
	}
	s.sum, s.looks = make([]float64, n), 0
	const reach = 300 // bins to each side
	floor := make([]float64, n)
	for i := 0; i < n; i += 20 {
		w := slices.Clone(d[max(0, i-reach):min(n, i+reach)])
		slices.Sort(w)
		for k := i; k < min(n, i+20); k++ {
			floor[k] = w[len(w)/4]
		}
	}
	edge := int(float64(n) * (1 - usable) / 2)
	on := func(i int) bool { return i >= edge && i < n-edge && d[i]-floor[i] > 3.5 }
	for i := 0; i < n; i++ {
		if !on(i) {
			continue
		}
		e := i
		for on(e+1) || on(e+2) {
			e++
		}
		var c Carrier
		sum := 0.0
		for k := i; k <= e; k++ {
			p := math.Pow(10, d[k]/10)
			sum += p
			c.Offset += p * float64(k-n/2) * dsp.BinHz
			c.SNR = max(c.SNR, d[k]-floor[k])
		}
		c.Offset /= sum
		c.Width = float64(e-i+1) * dsp.BinHz
		if c.Width < 13000 { // a ripple on something wide is not a carrier
			near := append(slices.Clone(d[max(0, i-30):max(0, i-2)]), d[min(n, e+3):min(n, e+31)]...)
			slices.Sort(near)
			if len(near) == 0 || slices.Max(d[i:e+1])-near[len(near)/2] < 3.5 {
				i = e
				continue
			}
		}
		if c.Width > dsp.BinHz || c.SNR > 6 {
			if math.Abs(c.Offset) > dsp.BinHz || c.Width > 4*dsp.BinHz { // not the radio's own line in the middle
				out = append(out, c)
			}
		}
		i = e
	}
	return
}

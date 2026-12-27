package dsp

import "math"

// Cleaner removes noise from speech and evens out its loudness.
//
// It works on the short-time spectrum. For every frequency and moment it
// estimates how far the signal stands above the noise and turns down what is
// only noise: the log-spectral amplitude estimator of Y. Ephraim and D. Malah
// (IEEE Trans. ASSP, 1985), with a floor that leaves a trace of the noise,
// because complete silence between words tires the listener.
//
// What usually limits such methods is not knowing the noise while somebody
// speaks. For AM it is measured: the quadrature half of the signal holds the
// same noise and no speech. Steady tones from interference are in both halves
// and disappear the same way. The wobble of the radio's oscillator is only in
// the quadrature half, though, so the noise is taken to be no more than what
// the pauses of the speech show. Other modes have only the pauses.
type Cleaner struct {
	Amount int     // 0 off, 1 light, 2 normal, 3 strong
	Expect float64 // power of the noise in one sample, if known

	fft      *FFT
	win      []float32
	in       []complex64 // speech real, noise reference imaginary
	x        []complex64
	tail     []float32
	noise    []float64
	pause    []float64 // noise seen in the pauses
	prior    []float64 // last cleaned power over noise
	gains    []float64
	low, top int
	minNow   []float64
	minWas   []float64
	smooth   []float64
	fresh    int // frames since the signal began

	level float64 // running loudness of speech
	gain  float64
	Voice float64 // 0..1, how much this moment sounds like speech
}

const (
	CleanSize = 512 // 32 ms
	CleanHop  = CleanSize / 4
	loudness  = 0.13 // RMS of speech after levelling
)

func NewCleaner(width float64) *Cleaner {
	f, _ := NewFFT(CleanSize)
	n := CleanSize/2 + 1
	c := &Cleaner{Amount: 2, fft: f, in: make([]complex64, CleanSize), x: make([]complex64, CleanSize), tail: make([]float32, CleanSize),
		noise: make([]float64, n), pause: make([]float64, n), prior: make([]float64, n), gains: make([]float64, n), minNow: make([]float64, n), minWas: make([]float64, n), smooth: make([]float64, n),
		gain: 1, level: .1}
	for i := range CleanSize {
		c.win = append(c.win, float32(math.Sin(math.Pi*(float64(i)+.5)/CleanSize)))
	}
	c.low = 220 * CleanSize / AudioRate
	c.top = min(n-1, int(math.Min(width/2, 7000)*CleanSize/AudioRate)+1)
	return c
}

// Begin tells that a new transmission starts: nothing is known of its loudness.
func (c *Cleaner) Begin() { c.fresh = 0 }

// Process takes CleanHop samples of speech and, if known, of noise, and
// returns as many cleaned ones, CleanSize-CleanHop samples late.
func (c *Cleaner) Process(voice, noise []float32, open bool, out []float32) []float32 {
	copy(c.in, c.in[CleanHop:])
	for i, v := range voice {
		q := float32(0)
		if noise != nil {
			q = noise[i]
		}
		c.in[CleanSize-CleanHop+i] = complex(v, q)
	}
	for i, w := range c.win {
		c.x[i] = c.in[i] * complex(w, 0)
	}
	c.fft.Forward(c.x)
	n := CleanSize/2 + 1
	floor := [4]float64{1, .35, .14, .06}[c.Amount&3]
	excess := [4]float64{1, .75, .85, 1.15}[c.Amount&3]
	speech, count := 0.0, 0.0
	energy := 0.0
	for k := range n {
		a, b := c.x[k], c.x[(CleanSize-k)%CleanSize]
		// Both spectra come out of one transform.
		v := complex(real(a)+real(b), imag(a)-imag(b)) / 2
		q := complex(imag(a)+imag(b), real(b)-real(a)) / 2
		p := float64(real(v)*real(v) + imag(v)*imag(v))
		if noise != nil {
			r := float64(real(q)*real(q) + imag(q)*imag(q))
			rate := .06
			if c.fresh < 12 {
				rate = .3
			}
			c.noise[k] += (r - c.noise[k]) * rate
		}
		c.quietest(k, p)
		if noise == nil {
			if c.noise[k] = c.pause[k]; math.IsInf(c.noise[k], 1) {
				c.noise[k] = c.smooth[k] * .3
			}
		}
		if k < c.low || k > c.top {
			c.gains[k] = 0
			continue
		}
		lam := c.noise[k]
		if noise != nil { // neighbouring frequencies steady the estimate
			lam = (c.noise[k-1] + 2*c.noise[k] + c.noise[k+1]) / 4
			if k+2 < n {
				lam = math.Max(lam, (c.noise[k-2]+c.noise[k-1]+c.noise[k]+c.noise[k+1]+c.noise[k+2])/5)
			}
		}
		if noise != nil {
			most := 1.4 * c.pause[k]
			if expect := c.Expect * CleanSize / 2; expect > 0 {
				most = math.Max(math.Min(most, 4*expect), expect)
			}
			lam = math.Min(lam, most)
		}
		lam = lam*excess + 1e-14
		post := math.Min(p/lam, 1000)
		xi := math.Max(.97*c.prior[k]+.03*math.Max(post-1, 0), .003)
		if post > 8 { // a clear onset need not wait for the average
			xi = math.Max(xi, (post-1)*.3)
		}
		nu := xi / (1 + xi) * post
		g := math.Min(1, xi/(1+xi)*math.Exp(.5*expint(nu)))
		c.prior[k] = g * g * post
		// Where speech is unlikely, fall to the floor. At any one frequency it
		// is there about a quarter of the time (I. Cohen's OM-LSA, 2001).
		likely := 1 / (1 + 3*(1+xi)*math.Exp(-math.Min(nu, 60)))
		g = math.Pow(math.Max(g, floor), likely) * math.Pow(floor, 1-likely)
		c.gains[k] = g
		if k > 5 && k < 110 { // 160 Hz to 3.4 kHz
			speech += likely
			count++
		}
		energy += p * g * g
	}
	c.Voice = 0
	if count > 0 {
		c.Voice = math.Max(0, math.Min(1, (speech/count-.33)*5))
	}
	for k := range n {
		a, b := c.x[k], c.x[(CleanSize-k)%CleanSize]
		v := complex(real(a)+real(b), imag(a)-imag(b)) / 2
		g := c.gains[k]
		if c.Amount == 0 && k >= c.low && k <= c.top {
			g = 1
		}
		v *= complex(float32(g), 0)
		c.x[k] = v
		if k > 0 && k < CleanSize/2 {
			c.x[CleanSize-k] = complex(real(v), -imag(v))
		}
	}
	c.fft.Inverse(c.x)
	// Windowed twice and overlapped four times the sum is 2.
	scale := float32(1.0 / CleanSize / 2)
	copy(c.tail, c.tail[CleanHop:])
	clear(c.tail[CleanSize-CleanHop:])
	for i, w := range c.win {
		c.tail[i] += real(c.x[i]) * w * scale
	}
	c.even(math.Sqrt(energy*2/CleanSize/CleanSize*2), open)
	was := float32(c.gain)
	c.gain += (c.target() - c.gain) * .25
	now := float32(c.gain)
	for i, v := range c.tail[:CleanHop] {
		v *= was + (now-was)*float32(i)/CleanHop
		out = append(out, soft(v))
	}
	c.fresh++
	return out
}

// even follows the loudness of speech, not of pauses.
func (c *Cleaner) even(rms float64, open bool) {
	if !open || c.Voice < .15 {
		return
	}
	up, down := .10, .004
	if c.fresh < 60 {
		up, down = .3, .06
	}
	if rms > c.level {
		c.level += (rms - c.level) * up
	} else {
		c.level += (rms - c.level) * down
	}
}

func (c *Cleaner) target() float64 {
	return math.Max(.3, math.Min(6, loudness/math.Max(c.level, 1e-4)))
}

// soft leaves normal levels alone and rounds off peaks.
func soft(v float32) float32 {
	const knee = .6
	a := v
	if a < 0 {
		a = -a
	}
	if a <= knee {
		return v
	}
	a = knee + (1-knee)*.92*float32(math.Tanh(float64((a-knee)/(1-knee))))
	if v < 0 {
		return -a
	}
	return a
}

// quietest tracks the noise from the quietest moments of the last seconds
// (R. Martin, "Noise Power Spectral Density Estimation Based on Optimal
// Smoothing and Minimum Statistics", 2001, much simplified).
func (c *Cleaner) quietest(k int, p float64) {
	const filled, length = 6, 80 // frames
	switch at := c.fresh - filled; {
	case at < 0: // the first frames are not full yet
		c.pause[k] = math.Inf(1)
		c.smooth[k] = p
		return
	case at == 0:
		c.minNow[k], c.minWas[k] = math.Inf(1), math.Inf(1)
	case at%length == 0:
		c.minWas[k], c.minNow[k] = c.minNow[k], c.smooth[k]
	}
	c.smooth[k] += (p - c.smooth[k]) * .15
	if c.fresh < 25 { // too early to have seen a pause
		return
	}
	c.minNow[k] = math.Min(c.minNow[k], c.smooth[k])
	c.pause[k] = 1.8 * math.Min(c.minNow[k], c.minWas[k])
}

// expint is the exponential integral E1 (Abramowitz and Stegun 5.1.53, 5.1.56).
func expint(x float64) float64 {
	if x < 1e-6 {
		x = 1e-6
	}
	if x <= 1 {
		return -math.Log(x) - .57721566 + x*(.99999193+x*(-.24991055+x*(.05519968+x*(-.00976004+x*.00107857))))
	}
	if x > 50 {
		return 0
	}
	num := x*(x*(x*(x+8.5733287401)+18.0590169730)+8.6347608925) + .2677737343
	den := x*(x*(x*(x+9.5733223454)+25.6329561486)+21.0996530827) + 3.9584969228
	return num / den * math.Exp(-x) / x
}

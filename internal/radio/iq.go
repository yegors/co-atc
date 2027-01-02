package radio

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
)

// IQRequest asks for raw samples. With Rate 0 the radio's whole window is
// delivered; otherwise a slice of it, centred on Freq.
type IQRequest struct {
	Radio  string  `json:"radio"` // empty = any radio that covers the slice
	Freq   uint64  `json:"freq"`
	Rate   uint32  `json:"rate"`
	Format string  `json:"format"` // cs8, cu8, cs16 or cf32
	Scale  float64 `json:"scale"`  // samples are multiplied by this; 0 = 1, below 0 = chosen to suit 8 bits
	Strict bool    `json:"strict"` // end at the first missing sample
	// Seconds of signal after which to end; 0 = never.
	Seconds float64 `json:"seconds"`
	count   uint64
	brief   bool // prefer losing samples to falling far behind
}

// Gap is a place where samples are missing.
type Gap struct {
	Sample uint64 `json:"sample"` // index in the stream of the first sample after it
	Lost   uint64 `json:"lost"`   // how many are missing; 0 = unknown
	Why    string `json:"why"`
	// The radio did not tell. The place is the earliest possible; the gap
	// lies within the next quarter second.
	Approx bool `json:"approx,omitempty"`
}

// IQStream is a running raw sample stream. C is closed when the stream is
// complete or, if strict, at a gap.
type IQStream struct {
	Radio  string
	Center uint64
	Rate   uint32
	Format string
	Scale  float64
	Bytes  int // per sample
	C      <-chan []byte

	tap   *bandTap
	radio *Radio
	stop  func()

	mu    sync.Mutex
	req   IQRequest
	ch    chan []byte
	put   func([]byte, []complex64, float32)
	start time.Time
	sent  uint64 // samples handed on
	pend  []byte
	held  []byte // the end of a strict stream, until it is known to be good
	wait  uint64 // samples to go before held may leave
	ended bool
	gaps  []Gap
	lost  uint64
}

const (
	reasonSlow = "the client was too slow"
	maxGaps    = 1000 // kept in detail; the total goes on counting
)

// Start returns when the first sample was taken and how far off that may be,
// in seconds. Valid once C has delivered. ok is false if the computer's clock
// is not synchronised.
func (s *IQStream) Start() (at time.Time, accuracy float64, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := clockError()
	return s.start, e + usbDelay, ok
}

// Gaps returns where samples are missing, and how many in total.
func (s *IQStream) Gaps() ([]Gap, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Gap{}, s.gaps...), s.lost
}

// Count returns how many samples were asked for; 0 = no end.
func (s *IQStream) Count() uint64 { return s.req.count }

func (s *IQStream) Close() { s.stop() }

// Move retunes a slice inside the radio's window without interrupting it.
func (s *IQStream) Move(freq uint64) bool {
	if s.tap == nil || !s.radio.Covers(float64(freq), 0) {
		return false
	}
	s.radio.taps.Lock()
	s.tap.freq = float64(freq)
	s.radio.taps.Unlock()
	return true
}

// take runs on the radio's goroutine for every block. at is when its first
// sample was taken.
func (s *IQStream) take(iq []complex64, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	if s.wait > 0 { // everything is delivered but the last piece
		if s.wait -= min(s.wait, uint64(len(iq))); s.wait == 0 {
			s.push(s.held)
			s.end()
		}
		return
	}
	if s.start.IsZero() {
		if at.IsZero() {
			return
		}
		s.start = at
	}
	total := s.sent + uint64(len(s.pend)/s.Bytes)
	complete := s.req.count > 0 && total+uint64(len(iq)) >= s.req.count
	if complete {
		iq = iq[:s.req.count-total]
	}
	off := len(s.pend)
	s.pend = append(s.pend, make([]byte, len(iq)*s.Bytes)...)
	s.put(s.pend[off:], iq, float32(s.Scale))
	if !complete && len(s.pend) < 4096 && s.Rate >= 250000 { // merge tiny pieces
		return
	}
	b := s.pend
	s.pend = nil
	switch {
	case complete && s.req.Strict:
		// Samples the radio skipped are noticed about a second later. Keep
		// the end back until then, so that a complete stream is a good one.
		s.held, s.wait = b, uint64(s.Rate)*3/2
	default:
		s.push(b)
		if complete {
			s.end()
		}
	}
}

func (s *IQStream) push(b []byte) {
	n := uint64(len(b) / s.Bytes)
	select {
	case s.ch <- b:
		s.sent += n
	default:
		s.note(Gap{Sample: s.sent, Lost: n, Why: reasonSlow})
	}
}

func (s *IQStream) end() {
	if !s.ended {
		s.ended = true
		close(s.ch)
	}
}

func (s *IQStream) note(g Gap) {
	s.lost += g.Lost
	if n := len(s.gaps); n > 0 && s.gaps[n-1].Sample == g.Sample && s.gaps[n-1].Why == g.Why {
		s.gaps[n-1].Lost += g.Lost
	} else if n < maxGaps {
		s.gaps = append(s.gaps, g)
	}
	if s.req.Strict {
		s.end()
	}
}

// gap runs on the radio's goroutine. lost and ago count the radio's samples.
func (s *IQStream) gap(lost, ago int, why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended || s.start.IsZero() {
		return
	}
	ratio := 1.0
	if s.tap != nil && s.radio.rate > 0 {
		ratio = float64(s.Rate) / float64(s.radio.rate)
	}
	g := Gap{Sample: s.sent + uint64((len(s.pend)+len(s.held))/s.Bytes), Lost: uint64(math.Ceil(float64(lost) * ratio)), Why: why, Approx: ago > 0}
	if s.wait > 0 { // samples after the end have been counted down
		ago -= int(float64(uint64(s.Rate)*3/2-s.wait) / ratio)
		if ago <= 0 {
			return // after the end
		}
	}
	g.Sample -= min(g.Sample, uint64(float64(max(ago, 0))*ratio))
	if len(s.pend) > 0 && ago == 0 { // what came before the gap is good
		s.push(s.pend)
		s.pend = nil
		if s.ended {
			return
		}
	}
	s.note(g)
}

// probe looks at a signal for a moment and returns a factor, a power of two,
// that lifts its noise to a few steps of an 8-bit number, with room for
// signals 30 dB stronger. A narrow slice holds little of the radio's noise, so
// without this it can be smaller than one step.
func (r *Radio) probe(freq, pass float64, rate uint32) float64 {
	type seen struct{ sum, peak float64 }
	done := make(chan seen, 1)
	var s seen
	n, want := 0, int(rate/20)
	look := func(iq []complex64) {
		if n >= want {
			return
		}
		for _, v := range iq {
			p := float64(real(v)*real(v) + imag(v)*imag(v))
			s.sum += p
			s.peak = max(s.peak, p)
		}
		if n += len(iq); n >= want {
			s.sum /= 2 * float64(n)
			done <- s
		}
	}
	var stop func()
	if pass == 0 {
		stop = r.addRaw(&rawTap{fn: func(iq []complex64, _ uint64, _ uint32) { look(iq) }})
	} else {
		stop = r.addBand(&bandTap{freq: freq, rate: int(rate), pass: pass, fn: func(iq []complex64, _ time.Time) { look(iq) }})
	}
	defer stop()
	select {
	case v := <-done:
		k := min(4.0/128/math.Sqrt(v.sum+1e-15), .25/math.Sqrt(v.peak+1e-15))
		return math.Exp2(math.Floor(math.Log2(max(1, k))))
	case <-time.After(time.Second):
		return 1
	}
}

var encoders = map[string]struct {
	bytes int
	put   func(dst []byte, iq []complex64, k float32)
}{
	"cs8": {2, func(d []byte, iq []complex64, k float32) {
		for i, v := range iq {
			d[2*i], d[2*i+1] = byte(int8(quant(real(v)*k, 128, 127))), byte(int8(quant(imag(v)*k, 128, 127)))
		}
	}},
	"cu8": {2, func(d []byte, iq []complex64, k float32) {
		for i, v := range iq {
			d[2*i], d[2*i+1] = byte(quant(real(v)*k, 128, 127)+128), byte(quant(imag(v)*k, 128, 127)+128)
		}
	}},
	"cs16": {4, func(d []byte, iq []complex64, k float32) {
		for i, v := range iq {
			binary.LittleEndian.PutUint16(d[4*i:], uint16(int16(quant(real(v)*k, 32768, 32767))))
			binary.LittleEndian.PutUint16(d[4*i+2:], uint16(int16(quant(imag(v)*k, 32768, 32767))))
		}
	}},
	"cf32": {8, func(d []byte, iq []complex64, k float32) {
		for i, v := range iq {
			binary.LittleEndian.PutUint32(d[8*i:], math.Float32bits(real(v)*k))
			binary.LittleEndian.PutUint32(d[8*i+4:], math.Float32bits(imag(v)*k))
		}
	}},
}

func quant(v, scale, top float32) int32 {
	v *= scale
	if v >= 0 {
		v += 0.5
	} else {
		v -= 0.5
	}
	return int32(max(-scale, min(top, v)))
}

// OpenIQ starts a raw sample stream.
func (m *Manager) OpenIQ(q IQRequest) (*IQStream, error) {
	if q.Format == "" {
		q.Format = "cs16"
	}
	enc, ok := encoders[q.Format]
	if !ok {
		return nil, fmt.Errorf("unknown format %q; use cs8, cu8, cs16 or cf32", q.Format)
	}
	var r *Radio
	if q.Radio != "" {
		var err error
		if r, err = m.Radio(q.Radio); err != nil {
			return nil, err
		}
	} else {
		if q.Freq == 0 {
			return nil, errors.New("give a radio or a freq")
		}
		for _, c := range m.allRadios() {
			if c.Clean(float64(q.Freq), 0.8*float64(q.Rate)) {
				r = c
				break
			}
			if r == nil && c.Covers(float64(q.Freq), 0.8*float64(q.Rate)) {
				r = c // the edge of a window, unless another has it clean
			}
		}
		if r == nil {
			return nil, fmt.Errorf("no running radio covers %.3f MHz; tune one first", float64(q.Freq)/1e6)
		}
	}
	st := r.Status()
	if st.Health.State != "running" {
		return nil, fmt.Errorf("radio %s is %s", r.ID, st.Health.State)
	}

	if q.Scale == 0 {
		q.Scale = 1
	}
	if math.IsNaN(q.Scale) || q.Scale > 1e6 {
		return nil, errors.New("scale must be a number up to 1000000, or auto")
	}
	// A second or more for clients that want everything.
	depth := 1024
	whole := q.Rate == 0 || q.Rate == st.Rate && (q.Freq == 0 || q.Freq == st.Freq)
	if whole || q.brief {
		depth = 256
	}
	ch := make(chan []byte, depth)
	s := &IQStream{Radio: r.ID, Center: q.Freq, Rate: q.Rate, Format: q.Format, Scale: q.Scale, Bytes: enc.bytes, C: ch, ch: ch, put: enc.put, req: q, radio: r}
	if !(q.Seconds >= 0 && q.Seconds < 1e7) {
		return nil, errors.New("seconds must be a positive number")
	}
	length := func() uint64 {
		if q.Seconds == 0 {
			return 0
		}
		return max(1, uint64(math.Round(q.Seconds*float64(s.Rate))))
	}
	// began is when a block was taken, or zero while that is not yet known.
	began := func(at time.Time, delay float64) time.Time {
		if !r.clock.ready() {
			return time.Time{}
		}
		return at.Add(-time.Duration(delay * 1e9))
	}
	if whole {
		s.Center, s.Rate = st.Freq, st.Rate
		s.req.count = length()
		if q.Scale < 0 {
			s.Scale = r.probe(0, 0, st.Rate)
		}
		s.stop = r.addRaw(&rawTap{fn: func(iq []complex64, _ uint64, rate uint32) {
			if rate == s.Rate { // a changed rate must not be mislabelled
				s.take(iq, began(r.at, 0))
			}
		}, gap: s.gap})
		return s, nil
	}
	if q.Freq == 0 {
		s.Center = st.Freq
	}
	if !r.Covers(float64(s.Center), 0) {
		return nil, fmt.Errorf("%s is tuned to %.3f MHz and does not cover %.3f MHz", r.ID, float64(st.Freq)/1e6, float64(s.Center)/1e6)
	}
	pass := 0.8 * float64(q.Rate)
	check, err := newSliceCheck(int(st.Rate), int(q.Rate), pass)
	if err != nil {
		return nil, err
	}
	if q.Scale < 0 {
		s.Scale = r.probe(float64(s.Center), pass, q.Rate)
	}
	delay := check.Delay()
	s.req.count = length()
	s.tap = &bandTap{freq: float64(s.Center), rate: int(q.Rate), pass: pass, gap: s.gap,
		fn: func(iq []complex64, at time.Time) { s.take(iq, began(at, delay)) }}
	s.stop = r.addBand(s.tap)
	return s, nil
}

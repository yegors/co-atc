package radio

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync/atomic"
)

// IQRequest asks for raw samples. With Rate 0 the radio's whole window is
// delivered; otherwise a slice of it, centred on Freq.
type IQRequest struct {
	Radio  string // empty = any radio that covers the slice
	Freq   uint64
	Rate   uint32
	Format string // cs8, cu8, cs16 or cf32
}

// IQStream is a running raw sample stream.
type IQStream struct {
	Radio  string
	Center uint64
	Rate   uint32
	Format string
	C      <-chan []byte
	drops  *atomic.Uint64
	tap    *bandTap
	radio  *Radio
	stop   func()
}

// Dropped returns how many samples were discarded because the client was slow.
func (s *IQStream) Dropped() uint64 { return s.drops.Load() }
func (s *IQStream) Close()          { s.stop() }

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

var encoders = map[string]struct {
	bytes int
	put   func(dst []byte, iq []complex64)
}{
	"cs8": {2, func(d []byte, iq []complex64) {
		for i, v := range iq {
			d[2*i], d[2*i+1] = byte(int8(quant(real(v), 128, 127))), byte(int8(quant(imag(v), 128, 127)))
		}
	}},
	"cu8": {2, func(d []byte, iq []complex64) {
		for i, v := range iq {
			d[2*i], d[2*i+1] = byte(quant(real(v), 128, 127)+128), byte(quant(imag(v), 128, 127)+128)
		}
	}},
	"cs16": {4, func(d []byte, iq []complex64) {
		for i, v := range iq {
			binary.LittleEndian.PutUint16(d[4*i:], uint16(int16(quant(real(v), 32768, 32767))))
			binary.LittleEndian.PutUint16(d[4*i+2:], uint16(int16(quant(imag(v), 32768, 32767))))
		}
	}},
	"cf32": {8, func(d []byte, iq []complex64) {
		for i, v := range iq {
			binary.LittleEndian.PutUint32(d[8*i:], math.Float32bits(real(v)))
			binary.LittleEndian.PutUint32(d[8*i+4:], math.Float32bits(imag(v)))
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
			if c.Covers(float64(q.Freq), 0.8*float64(q.Rate)) {
				r = c
				break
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

	// About a quarter second of buffering per client.
	ch := make(chan []byte, 256)
	s := &IQStream{Radio: r.ID, Center: q.Freq, Rate: q.Rate, Format: q.Format, C: ch, drops: new(atomic.Uint64), radio: r}
	var pend []byte
	send := func(iq []complex64) {
		off := len(pend)
		pend = append(pend, make([]byte, len(iq)*enc.bytes)...)
		enc.put(pend[off:], iq)
		if len(pend) < 4096 && len(iq) < 4096 && q.Rate >= 250000 { // merge tiny pieces
			return
		}
		select {
		case ch <- pend:
		default:
			s.drops.Add(uint64(len(pend) / enc.bytes))
		}
		pend = nil
	}

	if q.Rate == 0 || q.Rate == st.Rate && (q.Freq == 0 || q.Freq == st.Freq) {
		s.Center, s.Rate = st.Freq, st.Rate
		s.stop = r.addRaw(&rawTap{fn: func(iq []complex64, _ uint64, rate uint32, _ int) {
			if rate == s.Rate { // a changed rate must not be mislabelled
				send(iq)
			}
		}})
		return s, nil
	}
	if q.Freq == 0 {
		s.Center = st.Freq
	}
	if !r.Covers(float64(s.Center), 0) {
		return nil, fmt.Errorf("%s is tuned to %.3f MHz and does not cover %.3f MHz", r.ID, float64(st.Freq)/1e6, float64(s.Center)/1e6)
	}
	pass := 0.8 * float64(q.Rate)
	if _, err := newSliceCheck(int(st.Rate), int(q.Rate), pass); err != nil {
		return nil, err
	}
	s.tap = &bandTap{freq: float64(s.Center), rate: int(q.Rate), pass: pass, fn: send}
	s.stop = r.addBand(s.tap)
	return s, nil
}

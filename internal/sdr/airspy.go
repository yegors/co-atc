package sdr

// Airspy R2 and Mini.
//
// The USB requests, packing layout and the idea of trading the three gain
// stages along one "linearity" scale were learned from libairspy
// (https://github.com/airspy/airspyone_host, BSD-3-Clause). The code is our own.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/yegors/co-atc/internal/usb"
)

const (
	aspyMode     = 1
	aspySetRate  = 12
	aspySetFreq  = 13
	aspyLNAGain  = 14
	aspyMixGain  = 15
	aspyVGAGain  = 16
	aspyLNAAGC   = 17
	aspyMixAGC   = 18
	aspyGPIO     = 21
	aspyGetRates = 25
	aspyPacking  = 26

	aspyBiasPin = 1<<5 | 13 // GPIO port 1, pin 13
)

var airspyDriver = driver{
	name:  "airspy",
	match: func(v, p uint16) bool { return v == 0x1d50 && p == 0x60a1 },
	open:  openAirspy,
}

type airspy struct {
	info  Info
	h     *usb.Handle
	rates []uint32
}

func openAirspy(info Info) (Device, error) {
	h, err := usb.Open(info.usb)
	if err != nil {
		return nil, err
	}
	d := &airspy{info: info, h: h}
	if err := d.init(); err != nil {
		h.Close()
		return nil, err
	}
	return d, nil
}

func (d *airspy) init() error {
	if err := d.mode(0); err != nil {
		return err
	}
	var n [4]byte
	if _, err := d.h.Control(usb.VendorIn, aspyGetRates, 0, 0, n[:]); err != nil {
		return err
	}
	count := int(binary.LittleEndian.Uint32(n[:]))
	if count < 1 || count > 32 {
		return errors.New("airspy reported no sample rates")
	}
	b := make([]byte, 4*count)
	if _, err := d.h.Control(usb.VendorIn, aspyGetRates, 0, uint16(count), b); err != nil {
		return err
	}
	for i := 0; i < count; i++ {
		d.rates = append(d.rates, binary.LittleEndian.Uint32(b[4*i:]))
	}
	// 12-bit packing cuts USB traffic by a quarter.
	if err := d.set(aspyPacking, 1); err != nil {
		return err
	}
	if err := d.set(aspyLNAAGC, 0); err != nil {
		return err
	}
	if err := d.set(aspyMixAGC, 0); err != nil {
		return err
	}
	return d.SetBiasTee(false)
}

func (d *airspy) Info() Info { return d.info }

// model goes by the sample rates on offer: over USB all Airspys look alike.
func (d *airspy) model() string {
	switch {
	case slices.Contains(d.rates, 6e6):
		return "Airspy Mini"
	case slices.Contains(d.rates, 10e6):
		return "Airspy R2"
	}
	return ""
}

func (d *airspy) Caps() Caps {
	return Caps{
		Model:   d.model(),
		MinFreq: 24e6, MaxFreq: 1800e6, Rates: d.rates,
		Gains: []Gain{
			{Name: "lna", Min: 0, Max: 14, Step: 1, Default: 10},
			{Name: "mixer", Min: 0, Max: 15, Step: 1, Default: 8},
			{Name: "vga", Min: 0, Max: 15, Step: 1, Default: 10},
		},
		Bits: 12, BiasTee: true, Usable: 0.88,
	}
}

func (d *airspy) mode(on uint16) error {
	_, err := d.h.Control(usb.VendorOut, aspyMode, on, 0, nil)
	return err
}

// set issues one of the requests that carry their value in wIndex.
func (d *airspy) set(req uint8, v int) error {
	var r [1]byte
	_, err := d.h.Control(usb.VendorIn, req, 0, uint16(v), r[:])
	return err
}

func (d *airspy) SetFreq(hz uint64) error {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], uint32(hz))
	_, err := d.h.Control(usb.VendorOut, aspySetFreq, 0, 0, b[:])
	return err
}

func (d *airspy) SetRate(sps uint32) error {
	for i, r := range d.rates {
		if r == sps {
			return d.set(aspySetRate, i)
		}
	}
	return fmt.Errorf("airspy does not support %d samples/s", sps)
}

func (d *airspy) SetGain(name string, v int) error {
	switch name {
	case "lna":
		return d.set(aspyLNAGain, clamp(v, 0, 14))
	case "mixer":
		return d.set(aspyMixGain, clamp(v, 0, 15))
	case "vga":
		return d.set(aspyVGAGain, clamp(v, 0, 15))
	}
	return fmt.Errorf("airspy has no gain %q", name)
}

func (d *airspy) SetBiasTee(on bool) error {
	var v uint16
	if on {
		v = 1
	}
	_, err := d.h.Control(usb.VendorOut, aspyGPIO, v, aspyBiasPin, nil)
	return err
}

func (d *airspy) Stream(ctx context.Context, fn func([]complex64, int, time.Time)) error {
	if err := d.mode(0); err != nil {
		return err
	}
	_ = d.h.ClearHalt(0x81)
	if err := d.mode(1); err != nil {
		return err
	}
	defer d.mode(0)

	const size = 6144 * 24 // whole number of packed groups and USB packets
	samples := make([]float32, size/12*8)
	conv, rest := newRealToIQ(), level{}
	// Converting takes a third of the time of everything that follows. A stage
	// of its own lets one radio use two processor cores. When fn falls behind,
	// this stage waits, and the queue in pump fills up as usual.
	type block struct {
		iq   []complex64
		lost int
		at   time.Time
	}
	const spare = 3
	free, full, done := make(chan []complex64, spare), make(chan block, spare), make(chan struct{})
	for range spare {
		free <- make([]complex64, size/12*4)
	}
	go func() {
		defer close(done)
		for b := range full {
			fn(b.iq, b.lost, b.at)
			free <- b.iq[:cap(b.iq)]
		}
	}()
	// 8 real samples occupy 12 bytes and become 4 complex ones: 3 bytes each.
	err := pump(ctx, d.h, size, 12, 3, func(raw []byte, lost int, at time.Time) {
		n := unpack12(samples, raw)
		rest.remove(samples[:n])
		full <- block{conv.process(<-free, samples[:n]), lost, at}
	})
	close(full)
	<-done
	return err
}

func (d *airspy) Close() error {
	_ = d.mode(0)
	return d.h.Close()
}

// unpack12 expands packed 12-bit offset-binary samples. Groups of eight
// samples are stored most significant bit first across three 32-bit
// little-endian words.
func unpack12(dst []float32, raw []byte) int {
	n := 0
	if k := len(raw)/12 - 1; fast && k > 0 { // it reads four bytes ahead
		_ = dst[:8*k]
		unpackBlocks(&dst[0], &raw[0], k)
		raw, n = raw[12*k:], 8*k
	}
	for len(raw) >= 12 {
		a := uint64(binary.LittleEndian.Uint32(raw))
		b := uint64(binary.LittleEndian.Uint32(raw[4:]))
		c := uint64(binary.LittleEndian.Uint32(raw[8:]))
		raw = raw[12:]
		hi := a<<16 | b>>16      // first 48 bits
		lo := (b&0xffff)<<32 | c // last 48 bits
		out := dst[n : n+8 : n+8]
		out[0] = f12(hi >> 36)
		out[1] = f12(hi >> 24)
		out[2] = f12(hi >> 12)
		out[3] = f12(hi)
		out[4] = f12(lo >> 36)
		out[5] = f12(lo >> 24)
		out[6] = f12(lo >> 12)
		out[7] = f12(lo)
		n += 8
	}
	return n
}

func f12(v uint64) float32 { return float32(int32(v&0xfff)-2048) * (1.0 / 2048) }

// level is the constant offset of the converter. Left in, it would be a strong
// false signal at the very edge of the window.
type level struct {
	mean  float32
	known bool
}

func (l *level) remove(x []float32) {
	if len(x) < 8 {
		return
	}
	var a, b, c, d float32
	for w := x; len(w) >= 4; w = w[4:] {
		a, b, c, d = a+w[0], b+w[1], c+w[2], d+w[3]
	}
	now := (a + b + c + d) / float32(len(x)&^3)
	if !l.known {
		l.mean, l.known = now, true
	}
	l.mean += (now - l.mean) * .05
	m := l.mean
	for w := x; len(w) >= 4; w = w[4:] {
		w[0], w[1], w[2], w[3] = w[0]-m, w[1]-m, w[2]-m, w[3]-m
	}
}

// realToIQ converts real samples centred on a quarter of their rate into
// complex baseband at half the rate.
//
// Multiplying by j^n moves the wanted band to zero, and because that
// sequence is 1, j, -1, -j the even samples only ever contribute to I and the
// odd ones to Q. A half-band low-pass then reduces to a plain delay on one
// branch and a short symmetric FIR on the other.
type realToIQ struct {
	taps      [16]float32 // one half of the symmetric odd-branch filter
	even, odd []float32   // sample history followed by new data
	negative  bool
}

func newRealToIQ() *realToIQ {
	const half = 16 // 63-tap half-band filter
	r := &realToIQ{}
	sum := 0.0
	w := make([]float64, half)
	for k := range w {
		x := float64(2*k + 1) // distance from the centre tap
		u := x / float64(2*half)
		win := 0.35875 + 0.48829*math.Cos(math.Pi*u) + 0.14128*math.Cos(2*math.Pi*u) + 0.01168*math.Cos(3*math.Pi*u)
		w[k] = math.Sin(math.Pi*x/2) / (math.Pi * x / 2) * win
		sum += 2 * w[k]
	}
	for k := range w {
		r.taps[k] = float32(w[k] / sum)
	}
	r.even = make([]float32, 2*half)
	r.odd = make([]float32, 2*half)
	return r
}

// process fills dst, which must hold half as many samples as x, and returns it.
func (r *realToIQ) process(dst []complex64, x []float32) []complex64 {
	const half = len(r.taps)
	const hist = 2 * half
	n := len(x) / 2
	if cap(r.even) < hist+n {
		r.even = append(make([]float32, 0, hist+n), r.even[:hist]...)
		r.odd = append(make([]float32, 0, hist+n), r.odd[:hist]...)
	}
	even, odd := r.even[:hist+n], r.odd[:hist+n]
	out := dst[:n]
	t := &r.taps
	if fast && !r.negative && n%8 == 0 && n > 0 {
		splitBlocks(&even[hist], &odd[hist], &x[0], n/8)
		halfBlocks(&out[0], &even[half], &odd[0], &t[0], n/8)
		copy(even[:hist], even[n:])
		copy(odd[:hist], odd[n:])
		return out
	}
	sign := float32(1)
	if r.negative {
		sign = -1
	}
	e, o := even[hist:], odd[hist:]
	for i := range e {
		e[i], o[i] = sign*x[2*i], sign*x[2*i+1]
		sign = -sign
	}
	r.negative = sign < 0
	for i := range out {
		// Centre of the FIR lies between odd[c-1] and odd[c], which is the
		// instant of even sample c. Written out, it runs more than twice as
		// fast as a loop over the taps.
		w := (*[hist]float32)(odd[i:])
		a := t[0]*(w[15]+w[16]) + t[1]*(w[14]+w[17]) + t[2]*(w[13]+w[18]) + t[3]*(w[12]+w[19])
		b := t[4]*(w[11]+w[20]) + t[5]*(w[10]+w[21]) + t[6]*(w[9]+w[22]) + t[7]*(w[8]+w[23])
		c := t[8]*(w[7]+w[24]) + t[9]*(w[6]+w[25]) + t[10]*(w[5]+w[26]) + t[11]*(w[4]+w[27])
		d := t[12]*(w[3]+w[28]) + t[13]*(w[2]+w[29]) + t[14]*(w[1]+w[30]) + t[15]*(w[0]+w[31])
		out[i] = complex(even[i+half], a+b+c+d)
	}
	copy(even[:hist], even[n:])
	copy(odd[:hist], odd[n:])
	return out
}

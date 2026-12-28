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

func (d *airspy) Caps() Caps {
	return Caps{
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
	conv := newRealToIQ()
	// 8 real samples occupy 12 bytes and become 4 complex ones: 3 bytes each.
	return pump(ctx, d.h, size, 12, 3, func(raw []byte, lost int, at time.Time) {
		n := unpack12(samples, raw)
		fn(conv.process(samples[:n]), lost, at)
	})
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

// realToIQ converts real samples centred on a quarter of their rate into
// complex baseband at half the rate.
//
// Multiplying by j^n moves the wanted band to zero, and because that
// sequence is 1, j, -1, -j the even samples only ever contribute to I and the
// odd ones to Q. A half-band low-pass then reduces to a plain delay on one
// branch and a short symmetric FIR on the other.
type realToIQ struct {
	taps      []float32 // one half of the symmetric odd-branch filter
	even, odd []float32 // sample history followed by new data
	out       []complex64
	negative  bool
}

func newRealToIQ() *realToIQ {
	const half = 16 // 63-tap half-band filter
	r := &realToIQ{taps: make([]float32, half)}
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

func (r *realToIQ) process(x []float32) []complex64 {
	half := len(r.taps)
	hist := 2 * half
	n := len(x) / 2
	if cap(r.out) < n {
		r.out = make([]complex64, n)
		r.even = append(make([]float32, 0, hist+n), r.even...)
		r.odd = append(make([]float32, 0, hist+n), r.odd...)
	}
	even, odd := r.even[:hist], r.odd[:hist]
	sign := float32(1)
	if r.negative {
		sign = -1
	}
	for i := 0; i < n; i++ {
		even = append(even, sign*x[2*i])
		odd = append(odd, sign*x[2*i+1])
		sign = -sign
	}
	r.negative = sign < 0
	out := r.out[:n]
	for i := range out {
		// Centre of the FIR lies between odd[c-1] and odd[c], which is the
		// instant of even sample c.
		c := i + half
		var q float32
		w := odd[c-half : c+half : c+half]
		for k, t := range r.taps {
			q += t * (w[half-1-k] + w[half+k])
		}
		out[i] = complex(even[c], q)
	}
	copy(r.even[:hist], even[n:])
	copy(r.odd[:hist], odd[n:])
	return out
}

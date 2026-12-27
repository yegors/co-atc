package sdr

// RTL2832U demodulator chip used as a raw sampler.
//
// The chip has no public documentation for this use. Register addresses and
// the order of the start-up steps were learned from osmocom rtl-sdr
// (https://osmocom.org/projects/rtl-sdr, GPL-2.0+). No code was copied: the
// start-up is a table here, and the decimation filter is computed.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/yegors/co-atc/internal/usb"
)

const (
	rtlXtal = 28800000

	rtlBlockUSB = 1
	rtlBlockSys = 2
	rtlBlockI2C = 6

	rtlUSBSysctl = 0x2000
	rtlEPACtl    = 0x2148
	rtlEPAMaxPkt = 0x2158
	rtlDemodCtl  = 0x3000
	rtlGPO       = 0x3001
	rtlGPOE      = 0x3003
	rtlGPD       = 0x3004
	rtlDemodCtl1 = 0x300b
)

var rtlsdrDriver = driver{
	name:  "rtlsdr",
	match: func(v, p uint16) bool { return v == 0x0bda && (p == 0x2832 || p == 0x2838) },
	open:  openRTLSDR,
}

type rtlsdr struct {
	info  Info
	h     *usb.Handle
	tuner *r820t
	freq  uint64
}

func openRTLSDR(info Info) (Device, error) {
	h, err := usb.Open(info.usb)
	if err != nil {
		return nil, err
	}
	d := &rtlsdr{info: info, h: h}
	if err := d.init(); err != nil {
		h.Close()
		return nil, err
	}
	return d, nil
}

func (d *rtlsdr) Info() Info { return d.info }

// blogV4 tells the RTL-SDR Blog V4 by its USB name. It needs its own handling:
// see r820t.go.
func (d *rtlsdr) blogV4() bool { return d.info.Name == "Blog V4" }

func (d *rtlsdr) Caps() Caps {
	low := uint64(24e6)
	if d.blogV4() {
		low = 500e3
	}
	return Caps{
		MinFreq: low, MaxFreq: 1766e6,
		Rates: []uint32{960000, 1200000, 1440000, 1600000, 1800000, 1920000, 2400000},
		Gains: []Gain{
			{Name: "lna", Min: 0, Max: 15, Step: 1, Default: 11},
			{Name: "mixer", Min: 0, Max: 15, Step: 1, Default: 10},
			{Name: "vga", Min: 0, Max: 15, Step: 1, Default: 8},
		},
		Bits: 8, BiasTee: true, Usable: 0.85,
	}
}

// Register access. Two-byte values travel most significant byte first.

func (d *rtlsdr) write(block, addr uint16, v uint16, n int) error {
	b := []byte{byte(v)}
	if n == 2 {
		b = []byte{byte(v >> 8), byte(v)}
	}
	_, err := d.h.Control(usb.VendorOut, 0, addr, block<<8|0x10, b)
	return err
}

func (d *rtlsdr) read8(block, addr uint16) (byte, error) {
	var b [1]byte
	_, err := d.h.Control(usb.VendorIn, 0, addr, block<<8, b[:])
	return b[0], err
}

func (d *rtlsdr) demod(page, addr, v uint16, n int) error {
	b := []byte{byte(v)}
	if n == 2 {
		b = []byte{byte(v >> 8), byte(v)}
	}
	if _, err := d.h.Control(usb.VendorOut, 0, addr<<8|0x20, page|0x10, b); err != nil {
		return err
	}
	// A dummy read makes the chip finish the write before the next one.
	var r [1]byte
	_, err := d.h.Control(usb.VendorIn, 0, 0x01<<8|0x20, 0x0a, r[:])
	return err
}

// i2c runs fn with the path from the USB bridge to the tuner enabled. It is
// kept closed otherwise, because the traffic adds noise to the samples.
func (d *rtlsdr) i2c(fn func() error) error {
	if err := d.demod(1, 0x01, 0x18, 1); err != nil {
		return err
	}
	err := fn()
	return errors.Join(err, d.demod(1, 0x01, 0x10, 1))
}

func (d *rtlsdr) i2cWrite(addr uint8, b []byte) error {
	_, err := d.h.Control(usb.VendorOut, 0, uint16(addr), rtlBlockI2C<<8|0x10, b)
	return err
}

func (d *rtlsdr) i2cRead(addr uint8, b []byte) error {
	_, err := d.h.Control(usb.VendorIn, 0, uint16(addr), rtlBlockI2C<<8, b)
	return err
}

func (d *rtlsdr) init() error {
	if err := d.write(rtlBlockUSB, rtlUSBSysctl, 0x09, 1); err != nil {
		if err := d.h.Reset(); err != nil {
			return err
		}
	}
	type reg struct {
		page, addr, val uint16
		n               int
	}
	const usbReg, sysReg = 0x100, 0x200 // pseudo-pages for non-demodulator blocks
	steps := []reg{
		{usbReg, rtlUSBSysctl, 0x09, 1},
		{usbReg, rtlEPAMaxPkt, 0x0002, 2},
		{usbReg, rtlEPACtl, 0x1002, 2},
		{sysReg, rtlDemodCtl1, 0x22, 1}, // power up the demodulator
		{sysReg, rtlDemodCtl, 0xe8, 1},
		{1, 0x01, 0x14, 1}, {1, 0x01, 0x10, 1}, // soft reset
		{1, 0x15, 0x00, 1}, // no spectrum inversion yet
		{1, 0x16, 0x0000, 2},
		{1, 0x16, 0, 1}, {1, 0x17, 0, 1}, {1, 0x18, 0, 1}, // frequency shifters off
		{1, 0x19, 0, 1}, {1, 0x1a, 0, 1}, {1, 0x1b, 0, 1},
	}
	for i, b := range rtlFilter() {
		steps = append(steps, reg{1, 0x1c + uint16(i), uint16(b), 1})
	}
	steps = append(steps,
		reg{0, 0x19, 0x05, 1},                        // raw sample mode, digital AGC off
		reg{1, 0x93, 0xf0, 1}, reg{1, 0x94, 0x0f, 1}, // state machine defaults
		reg{1, 0x11, 0x00, 1}, reg{1, 0x04, 0x00, 1}, // AGC loops off
		reg{0, 0x61, 0x60, 1}, // PID filter off
		reg{0, 0x06, 0x80, 1}, // normal ADC routing
		reg{1, 0xb1, 0x1a, 1}, // tuner delivers an IF, not baseband
		reg{0, 0x08, 0x4d, 1}, // one ADC only
		reg{0, 0x0d, 0x83, 1}, // test clock off
		reg{1, 0x15, 0x01, 1}, // the tuner mixes high-side: undo the inversion
	)
	for _, s := range steps {
		var err error
		switch s.page {
		case usbReg:
			err = d.write(rtlBlockUSB, s.addr, s.val, s.n)
		case sysReg:
			err = d.write(rtlBlockSys, s.addr, s.val, s.n)
		default:
			err = d.demod(s.page, s.addr, s.val, s.n)
		}
		if err != nil {
			return fmt.Errorf("rtl2832u start-up: %w", err)
		}
	}
	d.tuner = &r820t{bus: d, addr: r820tAddr}
	if d.blogV4() {
		d.tuner.addr, d.tuner.v4 = r828dAddr, true
	}
	if err := d.i2c(d.tuner.init); err != nil {
		return err
	}
	return d.SetBiasTee(false)
}

// rtlFilter designs the chip's 32-tap symmetric decimation filter: eight
// 8-bit and eight 12-bit coefficients covering the first half.
func rtlFilter() []byte {
	const cutoff, gain = 1.25e6 / rtlXtal, 4260.0
	var h [16]float64
	sum := 0.0
	for i := range h {
		x := float64(i) - 15.5
		h[i] = math.Sin(2*math.Pi*cutoff*x) / (math.Pi * x) * (0.54 + 0.46*math.Cos(math.Pi*x/16))
		sum += 2 * h[i]
	}
	var c [16]int
	for i := range h {
		c[i] = int(math.Round(h[i] / sum * gain))
		if i < 8 {
			c[i] = clamp(c[i], -128, 127)
		} else {
			c[i] = clamp(c[i], -2048, 2047)
		}
	}
	var out []byte
	for _, v := range c[:8] {
		out = append(out, byte(v))
	}
	for i := 8; i < 16; i += 2 {
		a, b := c[i]&0xfff, c[i+1]&0xfff
		out = append(out, byte(a>>4), byte(a<<4|b>>8), byte(b))
	}
	return out
}

func (d *rtlsdr) SetRate(sps uint32) error {
	// The resampler takes a fixed-point ratio with 22 fractional bits, of
	// which the lowest two are unused. Every rate in Caps is exact or within
	// a fraction of a hertz.
	ratio := uint32(uint64(rtlXtal)<<22/uint64(sps)) & 0x0ffffffc
	var ifHz uint32
	err := d.i2c(func() (err error) {
		ifHz, err = d.tuner.setBandwidth(sps)
		return err
	})
	if err != nil {
		return err
	}
	shift := uint32(-int32(uint64(ifHz) << 22 / rtlXtal))
	for _, r := range [][3]uint16{
		{0x19, uint16(shift >> 16 & 0x3f), 1}, {0x1a, uint16(shift >> 8 & 0xff), 1}, {0x1b, uint16(shift & 0xff), 1},
		{0x9f, uint16(ratio >> 16), 2}, {0xa1, uint16(ratio), 2},
		{0x3f, 0, 1}, {0x3e, 0, 1}, // no ppm correction
		{0x01, 0x14, 1}, {0x01, 0x10, 1},
	} {
		if err := d.demod(1, r[0], r[1], int(r[2])); err != nil {
			return err
		}
	}
	if d.freq != 0 {
		return d.SetFreq(d.freq) // the IF moved, so the tuner must follow
	}
	return nil
}

func (d *rtlsdr) SetFreq(hz uint64) error {
	d.freq = hz
	return d.i2c(func() error { return d.tuner.setFreq(hz) })
}

func (d *rtlsdr) SetGain(name string, v int) error {
	return d.i2c(func() error { return d.tuner.setGain(name, clamp(v, 0, 15)) })
}

func (d *rtlsdr) SetBiasTee(on bool) error {
	return d.gpio(0, on) // drives antenna power on dongles that have it
}

// gpio makes a pin of the chip an output and sets it.
func (d *rtlsdr) gpio(pin uint, on bool) error {
	bit := byte(1) << pin
	for _, r := range []struct {
		addr uint16
		set  bool
	}{{rtlGPD, false}, {rtlGPOE, true}, {rtlGPO, on}} {
		v, err := d.read8(rtlBlockSys, r.addr)
		if err != nil {
			return err
		}
		v &^= bit
		if r.set {
			v |= bit
		}
		if err := d.write(rtlBlockSys, r.addr, uint16(v), 1); err != nil {
			return err
		}
	}
	return nil
}

func (d *rtlsdr) Stream(ctx context.Context, fn func([]complex64, int, time.Time)) error {
	// Flush the chip's FIFO, then let it run.
	if err := d.write(rtlBlockUSB, rtlEPACtl, 0x1002, 2); err != nil {
		return err
	}
	if err := d.write(rtlBlockUSB, rtlEPACtl, 0x0000, 2); err != nil {
		return err
	}
	var lut [256]float32
	for i := range lut {
		lut[i] = (float32(i) - 127.5) / 128
	}
	const size = 32 << 10
	iq := make([]complex64, size/2)
	return pump(ctx, d.h, size, 24, 2, func(raw []byte, lost int, at time.Time) {
		out := iq[:len(raw)/2]
		raw = raw[:len(out)*2]
		for i := range out {
			out[i] = complex(lut[raw[2*i]], lut[raw[2*i+1]])
		}
		fn(out, lost, at)
	})
}

func (d *rtlsdr) Close() error {
	_ = d.i2c(d.tuner.standby)
	_ = d.write(rtlBlockSys, rtlDemodCtl, 0x20, 1) // power down
	return d.h.Close()
}

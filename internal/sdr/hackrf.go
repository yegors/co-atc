package sdr

// HackRF One, receive only. Transmit requests are deliberately not defined.
//
// The USB requests were learned from Great Scott Gadgets' libhackrf
// (https://github.com/greatscottgadgets/hackrf, BSD-3-Clause). The code is our own.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/yegors/co-atc/internal/usb"
)

const (
	hrfSetMode    = 1
	hrfSetRate    = 6
	hrfSetFilter  = 7
	hrfSetFreq    = 16
	hrfAmpEnable  = 17
	hrfLNAGain    = 19
	hrfVGAGain    = 20
	hrfAntennaPwr = 23
	hrfCounters   = 41

	hrfModeOff     = 0
	hrfModeReceive = 1
)

var hackrfDriver = driver{
	name:  "hackrf",
	match: func(v, p uint16) bool { return v == 0x1d50 && p == 0x6089 },
	open:  openHackRF,
}

// Bandwidths offered by the baseband filter chip.
var hrfFilters = []uint32{1750000, 2500000, 3500000, 5000000, 5500000, 6000000, 7000000, 8000000,
	9000000, 10000000, 12000000, 14000000, 15000000, 20000000, 24000000, 28000000}

type hackrf struct {
	info Info
	h    *usb.Handle
}

func openHackRF(info Info) (Device, error) {
	h, err := usb.Open(info.usb)
	if err != nil {
		return nil, err
	}
	d := &hackrf{info, h}
	// Known, safe state: idle, amplifier and antenna power off.
	for _, step := range []func() error{
		func() error { return d.out(hrfSetMode, hrfModeOff, 0, nil) },
		func() error { return d.out(hrfAmpEnable, 0, 0, nil) },
		func() error { return d.SetBiasTee(false) },
	} {
		if err := step(); err != nil {
			h.Close()
			return nil, err
		}
	}
	return d, nil
}

func (d *hackrf) Info() Info { return d.info }

func (d *hackrf) Caps() Caps {
	return Caps{
		MinFreq: 1e6, MaxFreq: 6e9,
		// Above AloneRate the 40 MB/s of a USB 2 bus become scarce. If another
		// radio shares it, the HackRF's buffer runs over, thousands of times a
		// second at 20 MS/s: 16 samples or more vanish each time, the phase of all
		// signals jumps, and the noise around strong ones rises by up to 29 dB.
		// Alone on its USB controller 20 MS/s is clean, though one controller here
		// lost 0.4%.
		Rates: []uint32{2e6, 4e6, 5e6, 8e6, 10e6, 12e6, 12.5e6, 15e6, 16e6, 16.2e6, 16.384e6, 18e6, 20e6},
		Gains: []Gain{
			{Name: "lna", Min: 0, Max: 40, Step: 8, Default: 16, Unit: "dB"},
			{Name: "vga", Min: 0, Max: 62, Step: 2, Default: 20, Unit: "dB"},
			{Name: "amp", Min: 0, Max: 1, Step: 1, Default: 0},
		},
		// At 20 MS/s a signal 9.45 MHz off centre has 2 dB less SNR than in the
		// middle; one 1.1 MHz further out folds back onto it only 5 dB weaker.
		Bits: 8, BiasTee: true, Usable: 0.95, AloneRate: 16.384e6,
	}
}

func (d *hackrf) out(req uint8, value, index uint16, data []byte) error {
	_, err := d.h.Control(usb.VendorOut, req, value, index, data)
	return err
}

// Overruns reads the firmware's own count of moments its buffer was full.
func (d *hackrf) Overruns() (uint32, error) {
	var b [40]byte
	n, err := d.h.Control(usb.VendorIn, hrfCounters, 0, 0, b[:])
	if err == nil && n < 20 {
		err = fmt.Errorf("the firmware does not count")
	}
	return binary.LittleEndian.Uint32(b[16:]), err
}

func (d *hackrf) SetFreq(hz uint64) error {
	var b [8]byte
	binary.LittleEndian.PutUint32(b[0:], uint32(hz/1e6))
	binary.LittleEndian.PutUint32(b[4:], uint32(hz%1e6))
	return d.out(hrfSetFreq, 0, 0, b[:])
}

func (d *hackrf) SetRate(sps uint32) error {
	var b [8]byte
	binary.LittleEndian.PutUint32(b[0:], sps)
	binary.LittleEndian.PutUint32(b[4:], 1) // divider
	if err := d.out(hrfSetRate, 0, 0, b[:]); err != nil {
		return err
	}
	// The widest filter that still rejects most aliasing.
	bw := hrfFilters[0]
	for _, f := range hrfFilters {
		if float64(f) <= 0.93*float64(sps) {
			bw = f
		}
	}
	return d.out(hrfSetFilter, uint16(bw), uint16(bw>>16), nil)
}

func (d *hackrf) SetGain(name string, v int) error {
	var req uint8
	switch name {
	case "amp":
		return d.out(hrfAmpEnable, uint16(clamp(v, 0, 1)), 0, nil)
	case "lna":
		req, v = hrfLNAGain, clamp(v, 0, 40)&^7
	case "vga":
		req, v = hrfVGAGain, clamp(v, 0, 62)&^1
	default:
		return fmt.Errorf("hackrf has no gain %q", name)
	}
	var ok [1]byte
	if _, err := d.h.Control(usb.VendorIn, req, 0, uint16(v), ok[:]); err != nil {
		return err
	}
	if ok[0] == 0 {
		return errors.New("hackrf rejected gain")
	}
	return nil
}

func (d *hackrf) SetBiasTee(on bool) error {
	var v uint16
	if on {
		v = 1
	}
	return d.out(hrfAntennaPwr, v, 0, nil)
}

func (d *hackrf) Stream(ctx context.Context, fn func([]complex64, int, time.Time)) error {
	if err := d.out(hrfSetMode, hrfModeReceive, 0, nil); err != nil {
		return err
	}
	defer d.out(hrfSetMode, hrfModeOff, 0, nil)

	const size = 128 << 10
	iq := make([]complex64, size/2)
	return pump(ctx, d.h, size, 12, 2, func(raw []byte, lost int, at time.Time) {
		out := iq[:len(raw)/2]
		fromBytes(out, raw)
		fn(out, lost, at)
	})
}

// fromBytes turns signed 8-bit samples into complex ones.
func fromBytes(out []complex64, raw []byte) {
	raw = raw[:2*len(out)]
	done := 0
	if k := len(out) / 8; fast && k > 0 {
		bytesBlocks(&out[0], &raw[0], k)
		done = 8 * k
	}
	for i := done; i < len(out); i++ {
		out[i] = complex(float32(int8(raw[2*i]))/128, float32(int8(raw[2*i+1]))/128)
	}
}

func (d *hackrf) Close() error {
	_ = d.out(hrfSetMode, hrfModeOff, 0, nil)
	return d.h.Close()
}

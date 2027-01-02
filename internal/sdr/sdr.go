// Package sdr contains receive-only drivers for the supported radios.
// Every driver delivers complex baseband samples scaled to about ±1.
package sdr

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/yegors/co-atc/internal/usb"
)

// Info identifies a radio.
type Info struct {
	ID     string `json:"id"` // driver and serial, stable across ports
	Driver string `json:"driver"`
	Name   string `json:"name"`
	Type   string `json:"-"` // maker and product for people, as far as USB tells
	Serial string `json:"serial"`
	Port   string `json:"port"`
	usb    usb.DeviceInfo
}

// Gain describes one adjustable stage. Steps are dB where the hardware
// defines them and plain indexes otherwise (Unit is then empty).
type Gain struct {
	Name    string `json:"name"`
	Min     int    `json:"min"`
	Max     int    `json:"max"`
	Step    int    `json:"step"`
	Default int    `json:"default"`
	Unit    string `json:"unit,omitempty"`
}

// Caps describes what a radio can do.
type Caps struct {
	Model   string   `json:"-"` // if only the opened device tells it
	MinFreq uint64   `json:"min_freq"`
	MaxFreq uint64   `json:"max_freq"`
	Rates   []uint32 `json:"rates"`
	Gains   []Gain   `json:"gains"`
	Bits    int      `json:"bits"`
	BiasTee bool     `json:"bias_tee"`
	// Usable is the fraction of the sample rate that is clean. Outside it,
	// toward the edges, signals still arrive, but the filters weaken them and
	// strong ones from just beyond the window may appear mirrored.
	Usable float64 `json:"usable"`
	// AloneRate is the highest rate that works while other devices use the
	// same USB bus. Zero if it does not matter.
	AloneRate uint32 `json:"alone_rate,omitempty"`
}

// Overruns is implemented by devices that count how often their buffer was
// full because USB did not fetch it in time. The count starts with the stream.
type Overruns interface{ Overruns() (uint32, error) }

// Device is an open radio. Setters may be called while streaming.
type Device interface {
	Info() Info
	Caps() Caps
	SetFreq(hz uint64) error
	SetRate(sps uint32) error // not while streaming
	SetGain(name string, value int) error
	SetBiasTee(on bool) error
	// Stream delivers sample blocks until ctx ends or the device fails.
	// fn owns nothing: the slice is reused after it returns. lost is the
	// number of samples known to be missing immediately before the block, at
	// is when the block arrived over USB.
	Stream(ctx context.Context, fn func(iq []complex64, lost int, at time.Time)) error
	Close() error
}

type driver struct {
	name  string
	match func(v, p uint16) bool
	open  func(Info) (Device, error)
}

var drivers = []driver{hackrfDriver, airspyDriver, rtlsdrDriver}

// List returns the connected radios.
func List() ([]Info, error) {
	var out []Info
	for _, d := range drivers {
		devs, err := usb.List(d.match)
		if err != nil {
			return nil, err
		}
		for _, u := range devs {
			serial := cleanSerial(u.Serial)
			if serial == "" {
				serial = u.Port
			}
			out = append(out, Info{ID: d.name + "-" + serial, Driver: d.name, Name: u.ProductName, Type: typeOf(u), Serial: serial, Port: u.Port, usb: u})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// typeOf names a device as its maker does.
func typeOf(u usb.DeviceInfo) string {
	switch u.Manufacturer {
	case "RTLSDRBlog":
		return "RTL-SDR " + u.ProductName
	case "Nooelec":
		return "Nooelec " + u.ProductName
	}
	if u.ProductName == "AIRSPY" { // all of them say so
		return "Airspy"
	}
	return u.ProductName
}

// Open opens a radio returned by List.
func Open(info Info) (Device, error) {
	for _, d := range drivers {
		if d.name == info.Driver {
			return d.open(info)
		}
	}
	return nil, fmt.Errorf("no driver %q", info.Driver)
}

func cleanSerial(s string) string {
	for i := len(s) - 1; i >= 0; i-- { // "AIRSPY SN:35AC..." -> "35AC..."
		if s[i] == ':' {
			s = s[i+1:]
			break
		}
	}
	for len(s) > 1 && s[0] == '0' {
		s = s[1:]
	}
	return s
}

func clamp(v, lo, hi int) int { return max(lo, min(hi, v)) }

// pump moves raw USB buffers from the reader, which must never block, to a
// worker that converts them. If the worker falls behind, whole buffers are
// dropped and reported as lost samples instead of stalling the USB queue.
func pump(ctx context.Context, h *usb.Handle, size, count, bytesPerSample int, convert func(raw []byte, lost int, at time.Time)) error {
	type buf struct {
		data []byte
		lost int
		at   time.Time
	}
	const depth = 32
	free := make(chan []byte, depth)
	full := make(chan buf, depth)
	for i := 0; i < depth; i++ {
		free <- make([]byte, size)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for b := range full {
			convert(b.data, b.lost, b.at)
			free <- b.data[:size]
		}
	}()
	lost := 0
	err := h.ReadBulk(ctx, 0x81, size, count, func(raw []byte) {
		at := time.Now()
		select {
		case b := <-free:
			full <- buf{b[:copy(b, raw)], lost, at}
			lost = 0
		default:
			lost += len(raw) / bytesPerSample
		}
	})
	close(full)
	<-done
	return err
}

package sdr

// Rafael Micro R820T/R820T2/R860 tuner, and the R828D of the RTL-SDR Blog V4.
//
// Register meanings come from the public R820T register description and from
// studying the tuner code in osmocom rtl-sdr (GPL-2.0+), which descends from
// Mauro Carvalho Chehab's Linux driver. Things learned there that the
// datasheet does not make obvious: the filter must be calibrated at start-up
// using the PLL at 56 MHz, reads come back bit-reversed, the PLL needs more
// VCO current if it does not lock, and the high-pass corner is what allows
// narrow, off-centre IF filters. No code was copied.
//
// The Blog V4 joins three filtered paths to the R828D's three inputs and lifts
// everything below 28.8 MHz by that much. How its inputs and traps are switched
// was learned from the maker's driver (github.com/rtlsdrblog/rtl-sdr-blog).

import (
	"errors"
	"fmt"
	"math/bits"
)

const (
	r820tAddr  = 0x34
	r828dAddr  = 0x74
	r820tFirst = 0x05 // first writable register
	r820tCount = 27
)

type i2cBus interface {
	i2cWrite(addr uint8, b []byte) error
	i2cRead(addr uint8, b []byte) error
	gpio(pin uint, on bool) error
}

type r820t struct {
	bus  i2cBus
	addr uint8
	v4   bool             // RTL-SDR Blog V4
	regs [r820tCount]byte // what the chip currently holds
	ifHz uint32
}

// Start-up contents of registers 0x05-0x1f for a receiver with manual gain.
var r820tStart = [r820tCount]byte{
	0x90, // 05 loop-through off, LNA manual gain
	0x92, // 06 detector off, filter gain +3 dB
	0x60, // 07 mixer on, manual gain
	0xc0, // 08 mixer buffer, image gain 0
	0x40, // 09 IF filter on, image phase 0
	0xd0, // 0a channel filter on, low Q (fine tune is calibrated)
	0x6b, // 0b filter bandwidth
	0x68, // 0c VGA on, gain set by register
	0x53, // 0d LNA AGC thresholds
	0x75, // 0e mixer AGC thresholds
	0x68, // 0f clocks
	0x6c, // 10 PLL divider, crystal capacitor
	0xbb, // 11 PLL charge pump, analogue regulator
	0x80, // 12 VCO current
	0x31, // 13
	0x0f, // 14 PLL integer part
	0x00, // 15 PLL fraction, low byte
	0xc0, // 16 PLL fraction, high byte
	0x30, // 17 PLL regulator, divider current
	0x48, // 18
	0xec, // 19 RF filter current
	0x60, // 1a tracking filter switch, AGC clock
	0x00, // 1b tracking filter
	0x24, // 1c mixer take-over point
	0xdd, // 1d LNA take-over point
	0x6e, // 1e filter extension, discharge current
	0x40, // 1f loop-through attenuation off
}

// Tracking filter in front of the mixer. mux selects the RF filter path.
var r820tBands = []struct {
	fromMHz uint32
	band    byte // register 1b
	mux     byte // register 1a, bits 7:6 and 1:0
	lowBand bool // open-drain output for the low bands
}{
	{0, 0xdf, 0x02, true}, {50, 0xbe, 0x02, true}, {55, 0x8b, 0x02, true}, {60, 0x7b, 0x02, true},
	{65, 0x69, 0x02, true}, {70, 0x58, 0x02, true}, {75, 0x44, 0x02, false}, {90, 0x34, 0x02, false},
	{110, 0x24, 0x02, false}, {140, 0x14, 0x02, false}, {180, 0x13, 0x02, false}, {250, 0x11, 0x02, false},
	{280, 0x00, 0x02, false}, {310, 0x00, 0x41, false}, {588, 0x00, 0x40, false},
}

func (t *r820t) init() error {
	id, err := t.status(1)
	if err != nil {
		return err
	}
	if id[0] != bits.Reverse8(0x69) {
		return fmt.Errorf("unsupported tuner (id %#02x); only the R820T family works", id[0])
	}
	// Write everything once, in messages the I2C bridge can carry.
	for i := 0; i < r820tCount; i += 7 {
		n := min(7, r820tCount-i)
		if err := t.bus.i2cWrite(t.addr, append([]byte{byte(r820tFirst + i)}, r820tStart[i:i+n]...)); err != nil {
			return fmt.Errorf("tuner start-up: %w", err)
		}
	}
	t.regs = r820tStart
	return t.calibrate()
}

// calibrate lets the chip trim its channel filter against a 56 MHz clock.
func (t *r820t) calibrate() error {
	code := byte(0)
	for try := 0; try < 2; try++ {
		if err := t.apply(
			field{0x0b, 0x60, 0x60},
			field{0x0f, 0x04, 0x04}, // calibration clock on
			field{0x10, 0x00, 0x03},
		); err != nil {
			return err
		}
		if err := t.setPLL(56000000); err != nil {
			return err
		}
		if err := t.apply(field{0x0b, 0x10, 0x10}, field{0x0b, 0x00, 0x10}, field{0x0f, 0x00, 0x04}); err != nil {
			return err
		}
		st, err := t.status(5)
		if err != nil {
			return err
		}
		code = st[4] & 0x0f
		if code != 0 && code != 0x0f {
			break
		}
	}
	if code == 0x0f {
		code = 0
	}
	return t.apply(field{0x0a, code, 0x0f})
}

type field struct{ reg, val, mask byte }

// apply changes register fields, skipping writes that would change nothing.
func (t *r820t) apply(fields ...field) error {
	for _, f := range fields {
		cur := &t.regs[f.reg-r820tFirst]
		v := *cur&^f.mask | f.val&f.mask
		if v == *cur {
			continue
		}
		if err := t.bus.i2cWrite(t.addr, []byte{f.reg, v}); err != nil {
			return fmt.Errorf("tuner register %#02x: %w", f.reg, err)
		}
		*cur = v
	}
	return nil
}

func (t *r820t) status(n int) ([]byte, error) {
	if err := t.bus.i2cWrite(t.addr, []byte{0}); err != nil {
		return nil, fmt.Errorf("tuner not responding: %w", err)
	}
	b := make([]byte, n)
	if err := t.bus.i2cRead(t.addr, b); err != nil {
		return nil, fmt.Errorf("tuner not responding: %w", err)
	}
	for i := range b {
		b[i] = bits.Reverse8(b[i])
	}
	return b, nil
}

func (t *r820t) setFreq(hz uint64) error {
	rf := uint32(hz)
	if t.v4 && rf < rtlXtal {
		rf += rtlXtal // the dongle's own converter
	}
	lo := rf + t.ifHz
	b := r820tBands[0]
	for _, c := range r820tBands {
		if lo/1000000 >= c.fromMHz {
			b = c
		}
	}
	drain := byte(0)
	if b.lowBand {
		drain = 0x08
	}
	if t.v4 {
		var err error
		if b.band, b.mux, drain, err = t.v4Path(uint32(hz), b.band, b.mux); err != nil {
			return err
		}
	}
	if err := t.apply(field{0x17, drain, 0x08}, field{0x1a, b.mux, 0xc3}, field{0x1b, b.band, 0xff}, field{0x10, 0, 0x0b}); err != nil {
		return err
	}
	return t.setPLL(lo)
}

// v4Path connects the V4's input for this frequency and returns the tracking
// filter and drain settings to use. The drain output works the broadcast
// traps there: on, except when listening inside one of the trapped bands.
func (t *r820t) v4Path(hz uint32, band, mux byte) (byte, byte, byte, error) {
	hf, uhf := hz < rtlXtal, hz >= 250e6
	in5, in6 := byte(0x60), byte(0) // cable 1: 28.8-250 MHz
	switch {
	case hf:
		in5, in6 = 0x20, 0x08 // cable 2, behind the converter
		band, mux = 0, 0x40   // the tracking filter would only cost signal
	case uhf:
		in5 = 0 // air input
	}
	traps := byte(0x08)
	if hz <= 2.2e6 || hz >= 85e6 && hz <= 112e6 || hz >= 172e6 && hz <= 242e6 {
		traps = 0
	}
	err := t.apply(field{0x05, in5, 0x60}, field{0x06, in6, 0x08})
	if err == nil {
		err = t.bus.gpio(5, !hf) // converter switch, on later batches
	}
	return band, mux, traps, err
}

// setPLL tunes the local oscillator. The VCO runs at 1.77-3.54 GHz and is
// divided by a power of two; the loop multiplies twice the reference by
// N + F/65536.
func (t *r820t) setPLL(lo uint32) error {
	div, exp := uint64(2), 0
	for uint64(lo)*div < 1770000000 {
		div *= 2
		exp++
	}
	if exp > 5 {
		return fmt.Errorf("%d Hz is below the tuner's range", lo)
	}
	st, err := t.status(5)
	if err != nil {
		return err
	}
	// The chip reports which half of its VCO range is active, and the
	// divider setting has to follow.
	mid := byte(2)
	if t.addr == r828dAddr {
		mid = 1
	}
	switch tune := st[4] >> 4 & 3; {
	case tune > mid:
		exp--
	case tune < mid:
		exp++
	}
	ratio := (uint64(lo)*div*65536 + rtlXtal) / (2 * rtlXtal)
	n, frac := int(ratio>>16), uint16(ratio)
	if n < 13 || n > 63 {
		return fmt.Errorf("%d Hz is outside the tuner's range", lo)
	}
	ni := (n - 13) / 4
	si := n - 13 - 4*ni
	sdmOff := byte(0)
	if frac == 0 {
		sdmOff = 0x08
	}
	if err := t.apply(
		field{0x1a, 0x00, 0x0c}, // fast lock
		field{0x12, 0x80 | sdmOff, 0xe8},
		field{0x10, byte(exp) << 5, 0xf0},
		field{0x14, byte(ni | si<<6), 0xff},
		field{0x15, byte(frac), 0xff},
		field{0x16, byte(frac >> 8), 0xff},
	); err != nil {
		return err
	}
	for try := 0; try < 3; try++ {
		st, err := t.status(3)
		if err != nil {
			return err
		}
		if st[2]&0x40 != 0 {
			return t.apply(field{0x1a, 0x08, 0x08}) // slow, quiet tracking
		}
		if err := t.apply(field{0x12, 0x60, 0xe0}); err != nil { // more VCO current
			return err
		}
	}
	return errors.New("tuner PLL did not lock")
}

// setBandwidth picks the narrowest IF filter that passes bw and returns the
// intermediate frequency at which that filter is centred.
func (t *r820t) setBandwidth(bw uint32) (uint32, error) {
	// The low-pass edge sits at 2.3 MHz. Moving the high-pass corner by one
	// or two notches both widens the passband and raises that edge.
	const edge = 2300000
	lowpass := []uint32{350000, 450000, 550000, 700000, 900000, 1200000, 1450000, 1550000, 1600000, 1700000}
	notches := []struct {
		shift uint32
		bits  byte
	}{{0, 0x60}, {350000, 0x20}, {730000, 0x00}}

	q, sel := byte(0x10), byte(0x6b) // 6 MHz filter if nothing narrower fits
	ifHz := uint32(3570000)
search:
	for _, n := range notches {
		for i, lp := range lowpass {
			if lp+n.shift >= bw {
				q, sel = 0, 0x80|n.bits|byte(15-(len(lowpass)-1-i))
				ifHz = edge + n.shift - (lp+n.shift)/2
				break search
			}
		}
	}
	t.ifHz = ifHz
	return ifHz, t.apply(field{0x0a, q, 0x10}, field{0x0b, sel, 0xef})
}

func (t *r820t) setGain(name string, v int) error {
	switch name {
	case "lna":
		return t.apply(field{0x05, 0x10 | byte(v), 0x1f})
	case "mixer":
		return t.apply(field{0x07, byte(v), 0x1f})
	case "vga":
		return t.apply(field{0x0c, byte(v), 0x9f})
	}
	return fmt.Errorf("rtlsdr has no gain %q", name)
}

func (t *r820t) standby() error {
	return t.apply(field{0x06, 0xb1, 0xff}, field{0x05, 0xa0, 0xff}, field{0x07, 0x3a, 0xff}, field{0x08, 0x40, 0xff},
		field{0x09, 0xc0, 0xff}, field{0x0a, 0x36, 0xff}, field{0x0c, 0x35, 0xff}, field{0x0f, 0x68, 0xff},
		field{0x11, 0x03, 0xff}, field{0x17, 0xf4, 0xff}, field{0x19, 0x0c, 0xff})
}

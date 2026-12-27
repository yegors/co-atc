package sdr

import (
	"math/bits"
	"testing"
)

// fakeTuner stands in for the chip: it keeps the registers and always locks.
type fakeTuner struct {
	t     *testing.T
	addr  uint8
	tune  byte // VCO range it reports
	regs  [32]byte
	pins  map[uint]bool
	alien int
}

func (f *fakeTuner) i2cWrite(addr uint8, b []byte) error {
	if addr != f.addr {
		f.alien++
	}
	copy(f.regs[b[0]:], b[1:])
	return nil
}

func (f *fakeTuner) i2cRead(addr uint8, b []byte) error {
	if addr != f.addr {
		f.alien++
	}
	st := []byte{0x69, 0, 0x40, 0, f.tune<<4 | 5}
	for i := range b {
		b[i] = bits.Reverse8(st[i])
	}
	if len(b) > 0 {
		b[0] = 0x69 // compared unreversed after status turns it round
	}
	return nil
}

func (f *fakeTuner) gpio(pin uint, on bool) error { f.pins[pin] = on; return nil }

// oscillator works out where the registers put the local oscillator.
func (f *fakeTuner) oscillator() float64 {
	n := 13 + int(f.regs[0x14]>>6) + 4*int(f.regs[0x14]&0x3f)
	frac := float64(uint(f.regs[0x16])<<8|uint(f.regs[0x15])) / 65536
	return 2 * rtlXtal * (float64(n) + frac) / float64(int(2)<<(f.regs[0x10]>>5))
}

func TestTunerInputs(t *testing.T) {
	for _, c := range []struct {
		v4               bool
		hz               uint64
		lift             float64
		in5, in6, traps  byte // registers 5 (bits 6:5), 6 (bit 3), 0x17 (bit 3)
		converter, wired bool
	}{
		{true, 8912e3, 28.8e6, 0x20, 0x08, 0x08, false, true},
		{true, 1e6, 28.8e6, 0x20, 0x08, 0, false, true},
		{true, 109e6, 0, 0x60, 0, 0, true, true},
		{true, 116.55e6, 0, 0x60, 0, 0x08, true, true},
		{true, 1090e6, 0, 0, 0, 0x08, true, true},
		{false, 116.55e6, 0, 0, 0, 0, false, false},
		{false, 1090e6, 0, 0, 0, 0, false, false},
	} {
		f := &fakeTuner{t: t, addr: r820tAddr, tune: 2, pins: map[uint]bool{}}
		if c.v4 {
			f.addr, f.tune = r828dAddr, 1
		}
		r := &r820t{bus: f, addr: f.addr, v4: c.v4}
		if err := r.init(); err != nil {
			t.Fatal(err)
		}
		ifHz, err := r.setBandwidth(2400000)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.setGain("lna", 9); err != nil {
			t.Fatal(err)
		}
		// Coming from another band must leave nothing behind.
		for _, hz := range []uint64{5e6, 600e6, c.hz} {
			if !c.v4 && hz < 24e6 {
				continue
			}
			if err := r.setFreq(hz); err != nil {
				t.Fatal(hz, err)
			}
		}
		if got, want := f.oscillator(), float64(c.hz)+c.lift+float64(ifHz); got-want > 1000 || want-got > 1000 {
			t.Errorf("v4 %v %d Hz: oscillator %.0f, want %.0f", c.v4, c.hz, got, want)
		}
		if a, b, d := f.regs[5]&0x60, f.regs[6]&8, f.regs[0x17]&8; a != c.in5 || b != c.in6 || d != c.traps {
			t.Errorf("v4 %v %d Hz: inputs %#x %#x traps %#x, want %#x %#x %#x", c.v4, c.hz, a, b, d, c.in5, c.in6, c.traps)
		}
		if on, ok := f.pins[5]; ok != c.wired || on != c.converter {
			t.Errorf("v4 %v %d Hz: converter pin %v %v", c.v4, c.hz, on, ok)
		}
		if f.regs[5]&0x1f != 0x19 || f.alien != 0 {
			t.Errorf("v4 %v %d Hz: gain register %#x, %d messages to a wrong address", c.v4, c.hz, f.regs[5], f.alien)
		}
	}
}

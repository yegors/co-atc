package vdl2

import (
	"encoding/binary"
	"os"
	"testing"
)

func TestFile(t *testing.T) {
	b, _ := os.ReadFile("/tmp/claude-1000/s/467490546878/scratchpad/dl/live-975.cf32")
	z := make([]complex64, len(b)/8)
	binary.Decode(b[:len(z)*8], binary.LittleEndian, z)
	NewDemod().Process(z, func(b Burst) {
		f, ok := b.Frames()
		n := length(b.Bits)
		if b.Error > .19 {
			return
		}
		hdr := ""
		for _, x := range b.Bits[:25] {
			hdr += string('0' + x)
		}
		t.Logf("at %.3f snr %.1f err %.3f points %d len %d octets %d rows %d ok %v frames %d hdr %s", float64(b.Sample)/Rate, b.Signal-b.Noise, b.Error, len(b.Points), n, (n+7)/8, ((n+7)/8+248)/249, ok, len(f), hdr)
	})
}

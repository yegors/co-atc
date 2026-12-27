package modes

import (
	"encoding/hex"
	"testing"
)

func TestExplain(t *testing.T) {
	for _, s := range []string{"8D4840D6202CC371C32CE0576098", "8D40621D58C382D690C8AC2863A7", "8D485020994409940838175B284F", "8DA05F219B06B6AF189400CBC33F", "8DA05629EA21485CBF3F8CADAEEB",
		"5D4840D6B1C2D3", "20000F1F684A6C", "2A00516D492B80", "A0001838CA3E51F0A8000047A36A", "02E197B00179C3", "80E1969058B5025B9850641D2974", "8D4840D6E1000000000000B1C2D3"} {
		d, _ := hex.DecodeString(s)
		f := Frame{Data: d, Addr: 0x4840d6}
		next := 0
		for _, p := range Explain(f) {
			if p.From != next || p.Bits <= 0 || p.Name == "" || p.Plain == "" {
				t.Errorf("%s: part %+v should start at %d", s, p, next)
			}
			next = p.From + p.Bits
		}
		if next != len(d)*8 {
			t.Errorf("%s: %d of %d bits explained", s, next, len(d)*8)
		}
		if Sentence(Decode(f)) == "" {
			t.Errorf("%s: no sentence", s)
		}
	}
	d, _ := hex.DecodeString("8D485020994409940838175B284F")
	if s := Sentence(Decode(Frame{Data: d})); s != "I move at 159 knots towards 183°. I descend 832 feet per minute." {
		t.Error(s)
	}
}

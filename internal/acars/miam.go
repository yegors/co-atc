package acars

import (
	"bytes"
	"compress/flate"
	"io"
	"strings"
)

// inflate opens a compressed message (MIAM, ARINC 841). It has a header and a
// body, divided by a bar, both written in base 85. The first two digits count
// the bytes to cut off each.
func inflate(s string) (string, bool) {
	if len(s) < 5 || s[0] != 'T' {
		return "", false
	}
	pad := s[1]
	_, body, ok := strings.Cut(s[3:], "|")
	if !ok || body == "" {
		return "", false
	}
	if pad == '-' {
		return body, true
	}
	if pad < '0' || pad > '3' {
		return "", false
	}
	raw := base85(body)
	raw = raw[:max(0, len(raw)-int(pad-'0'))]
	out, _ := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(raw)), 1<<16))
	// What came before a lost or damaged part is still good.
	clean := strings.Map(func(r rune) rune {
		if r == '\n' || r >= ' ' && r < 0x7f {
			return r
		}
		return -1
	}, string(out))
	return clean, len(clean) > 20 && len(clean) > len(out)*9/10
}

func base85(s string) (out []byte) {
	n, v := 0, uint32(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 'z' && n == 0 {
			out = append(out, 0, 0, 0, 0)
			continue
		}
		if c < '!' || c > 'u' {
			continue
		}
		v = v*85 + uint32(c-'!')
		if n++; n == 5 {
			out = append(out, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
			n, v = 0, 0
		}
	}
	return out
}

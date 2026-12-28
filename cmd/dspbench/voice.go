package main

import (
	"encoding/binary"
	"os"
	"slices"

	"github.com/yegors/co-atc/internal/comms"
)

func load(p string) []complex64 {
	b, err := os.ReadFile(p)
	if err != nil {
		panic(err)
	}
	z := make([]complex64, len(b)/8)
	_, _ = binary.Decode(b, binary.LittleEndian, z)
	return z
}

// quiet is the noise density: the level the quietest sixth of the file has.
func quiet(z []complex64) float64 {
	var p []float64
	for i := 0; i+320 <= len(z); i += 320 {
		s := 0.0
		for _, v := range z[i : i+320] {
			s += float64(real(v)*real(v) + imag(v)*imag(v))
		}
		p = append(p, s/320)
	}
	slices.Sort(p)
	return p[len(p)/6] / 14000
}

func save(p string, x []float32) {
	pcm := make([]int16, len(x))
	for i, v := range x {
		pcm[i] = int16(v * 32000)
	}
	_ = os.WriteFile(p, comms.WAV(pcm), 0o644)
}

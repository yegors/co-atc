package sdr

import "golang.org/x/sys/cpu"

// fast tells that the processor has the instructions used in simd_amd64.s.
var fast = cpu.X86.HasAVX2 && cpu.X86.HasFMA

//go:noescape
func unpackBlocks(dst *float32, raw *byte, blocks int)

//go:noescape
func bytesBlocks(dst *complex64, raw *byte, blocks int)

//go:noescape
func splitBlocks(even, odd, x *float32, blocks int)

//go:noescape
func halfBlocks(dst *complex64, even, odd, taps *float32, blocks int)

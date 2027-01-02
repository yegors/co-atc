package dsp

import "golang.org/x/sys/cpu"

// fast tells that the processor has the instructions used in simd_amd64.s:
// every Intel since 2013 and every AMD since 2015.
var fast = cpu.X86.HasAVX2 && cpu.X86.HasFMA

//go:noescape
func pass2(dst, src *complex64, groups, stride int, tw *complex64)

//go:noescape
func pass3(dst, src *complex64, groups, stride int, tw *complex64)

//go:noescape
func pass4(dst, src *complex64, groups, stride int, tw *complex64)

//go:noescape
func pass4first(dst, src *complex64, groups int, tw *complex64)

//go:noescape
func pass5(dst, src *complex64, groups, stride int, tw *complex64)

//go:noescape
func firBlocks(dst, src *complex64, blocks int, taps *float32, n int)

//go:noescape
func dotBlocks(src *complex64, taps *float32, blocks int) (re, im float32)

//go:noescape
func powerBlocks(acc *float32, x *complex64, blocks int)

//go:noescape
func hannBlocks(acc *float32, x *complex64, blocks int)

//go:noescape
func maxBlocks(x *float32, blocks int) float32

//go:noescape
func mulBlocks(dst, a, b *complex64, blocks int)

//go:noescape
func scaleBlocks(dst, x, w *complex64, blocks int)

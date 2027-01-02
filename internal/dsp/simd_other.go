//go:build !amd64

package dsp

// Other processors use the Go code beside each call.
const fast = false

func pass2(dst, src *complex64, groups, stride int, tw *complex64)         { panic("dsp") }
func pass3(dst, src *complex64, groups, stride int, tw *complex64)         { panic("dsp") }
func pass4(dst, src *complex64, groups, stride int, tw *complex64)         { panic("dsp") }
func pass4first(dst, src *complex64, groups int, tw *complex64)            { panic("dsp") }
func pass5(dst, src *complex64, groups, stride int, tw *complex64)         { panic("dsp") }
func firBlocks(dst, src *complex64, blocks int, taps *float32, n int)      { panic("dsp") }
func dotBlocks(src *complex64, taps *float32, blocks int) (re, im float32) { panic("dsp") }
func powerBlocks(acc *float32, x *complex64, blocks int)                   { panic("dsp") }
func hannBlocks(acc *float32, x *complex64, blocks int)                    { panic("dsp") }
func maxBlocks(x *float32, blocks int) float32                             { panic("dsp") }
func mulBlocks(dst, a, b *complex64, blocks int)                           { panic("dsp") }
func scaleBlocks(dst, x, w *complex64, blocks int)                         { panic("dsp") }

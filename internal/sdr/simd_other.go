//go:build !amd64

package sdr

// Other processors use the Go code beside each call.
const fast = false

func unpackBlocks(dst *float32, raw *byte, blocks int)                { panic("sdr") }
func bytesBlocks(dst *complex64, raw *byte, blocks int)               { panic("sdr") }
func splitBlocks(even, odd, x *float32, blocks int)                   { panic("sdr") }
func halfBlocks(dst *complex64, even, odd, taps *float32, blocks int) { panic("sdr") }

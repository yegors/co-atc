#include "textflag.h"

// Vector versions of the loops that turn a radio's numbers into samples. Each
// gives the same as the Go code of its caller; simd_amd64_test.go compares them.

#define FOUR(name, v) \
DATA name<>+0(SB)/4, v  \
DATA name<>+4(SB)/4, v  \
DATA name<>+8(SB)/4, v  \
DATA name<>+12(SB)/4, v \
DATA name<>+16(SB)/4, v \
DATA name<>+20(SB)/4, v \
DATA name<>+24(SB)/4, v \
DATA name<>+28(SB)/4, v \
GLOBL name<>(SB), RODATA|NOPTR, $32

FOUR(by128, $0.0078125)
FOUR(by2048, $0.00048828125)

// Signs of every second number.
DATA turns<>+0(SB)/8, $0x8000000000000000
DATA turns<>+8(SB)/8, $0x8000000000000000
DATA turns<>+16(SB)/8, $0x8000000000000000
DATA turns<>+24(SB)/8, $0x8000000000000000
GLOBL turns<>(SB), RODATA|NOPTR, $32

// Twelve bytes, in words of four with the last byte first, hold eight samples.
// This puts the two bytes of each sample side by side.
DATA pairs<>+0(SB)/8, $0x0706000702010302
DATA pairs<>+8(SB)/8, $0x09080A09040B0504
GLOBL pairs<>(SB), RODATA|NOPTR, $16
DATA low12<>+0(SB)/8, $0x0FFF0FFF0FFF0FFF
DATA low12<>+8(SB)/8, $0x0FFF0FFF0FFF0FFF
GLOBL low12<>(SB), RODATA|NOPTR, $16
DATA mid12<>+0(SB)/8, $0x0800080008000800
DATA mid12<>+8(SB)/8, $0x0800080008000800
GLOBL mid12<>(SB), RODATA|NOPTR, $16

// func unpackBlocks(dst *float32, raw *byte, blocks int)
TEXT ·unpackBlocks(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ raw+8(FP), SI
	MOVQ blocks+16(FP), CX
	VMOVDQU pairs<>(SB), X5
	VMOVDQU low12<>(SB), X6
	VMOVDQU mid12<>(SB), X7
	VMOVUPS by2048<>(SB), Y8
unpack:
	VMOVDQU (SI), X0
	VPSHUFB X5, X0, X0
	VPSRLW $4, X0, X1
	VPAND X6, X0, X0
	VPBLENDW $0xAA, X0, X1, X0
	VPSUBW X7, X0, X0
	VPMOVSXWD X0, Y0
	VCVTDQ2PS Y0, Y0
	VMULPS Y8, Y0, Y0
	VMOVUPS Y0, (DI)
	ADDQ $12, SI
	ADDQ $32, DI
	DECQ CX
	JNZ unpack
	VZEROUPPER
	RET

// func bytesBlocks(dst *complex64, raw *byte, blocks int)
TEXT ·bytesBlocks(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ raw+8(FP), SI
	MOVQ blocks+16(FP), CX
	VMOVUPS by128<>(SB), Y8
bytes:
	VPMOVSXBD (SI), Y0
	VPMOVSXBD 8(SI), Y1
	VCVTDQ2PS Y0, Y0
	VCVTDQ2PS Y1, Y1
	VMULPS Y8, Y0, Y0
	VMULPS Y8, Y1, Y1
	VMOVUPS Y0, (DI)
	VMOVUPS Y1, 32(DI)
	ADDQ $16, SI
	ADDQ $64, DI
	DECQ CX
	JNZ bytes
	VZEROUPPER
	RET

// func splitBlocks(even, odd, x *float32, blocks int)
TEXT ·splitBlocks(SB), NOSPLIT, $0-32
	MOVQ even+0(FP), DI
	MOVQ odd+8(FP), DX
	MOVQ x+16(FP), SI
	MOVQ blocks+24(FP), CX
	VMOVUPS turns<>(SB), Y8
split:
	VMOVUPS (SI), Y0
	VMOVUPS 32(SI), Y1
	VSHUFPS $0x88, Y1, Y0, Y2
	VSHUFPS $0xDD, Y1, Y0, Y3
	VPERMPD $0xD8, Y2, Y2
	VPERMPD $0xD8, Y3, Y3
	VXORPS Y8, Y2, Y2
	VXORPS Y8, Y3, Y3
	VMOVUPS Y2, (DI)
	VMOVUPS Y3, (DX)
	ADDQ $64, SI
	ADDQ $32, DI
	ADDQ $32, DX
	DECQ CX
	JNZ split
	VZEROUPPER
	RET

#define PAIR(k, sum) \
	VMOVUPS (4*(15-k))(SI), Y4    \
	VADDPS (4*(16+k))(SI), Y4, Y4 \
	VBROADCASTSS (4*k)(BX), Y5    \
	VFMADD231PS Y5, Y4, sum

// func halfBlocks(dst *complex64, even, odd, taps *float32, blocks int)
//
// even points at the first sample that comes out, odd at the first that the
// filter needs for it.
TEXT ·halfBlocks(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ even+8(FP), DX
	MOVQ odd+16(FP), SI
	MOVQ taps+24(FP), BX
	MOVQ blocks+32(FP), CX
halfband:
	VXORPS Y0, Y0, Y0
	VXORPS Y1, Y1, Y1
	VXORPS Y2, Y2, Y2
	VXORPS Y3, Y3, Y3
	PAIR(0, Y0)
	PAIR(1, Y1)
	PAIR(2, Y2)
	PAIR(3, Y3)
	PAIR(4, Y0)
	PAIR(5, Y1)
	PAIR(6, Y2)
	PAIR(7, Y3)
	PAIR(8, Y0)
	PAIR(9, Y1)
	PAIR(10, Y2)
	PAIR(11, Y3)
	PAIR(12, Y0)
	PAIR(13, Y1)
	PAIR(14, Y2)
	PAIR(15, Y3)
	VADDPS Y1, Y0, Y0
	VADDPS Y3, Y2, Y2
	VADDPS Y2, Y0, Y0
	VMOVUPS (DX), Y1
	VUNPCKLPS Y0, Y1, Y2
	VUNPCKHPS Y0, Y1, Y3
	VPERM2F128 $0x20, Y3, Y2, Y4
	VPERM2F128 $0x31, Y3, Y2, Y5
	VMOVUPS Y4, (DI)
	VMOVUPS Y5, 32(DI)
	ADDQ $32, SI
	ADDQ $32, DX
	ADDQ $64, DI
	DECQ CX
	JNZ halfband
	VZEROUPPER
	RET

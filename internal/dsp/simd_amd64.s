#include "textflag.h"

// Vector versions of the loops that take most of the time. Each does exactly
// what the Go code next to its caller does; simd_test.go compares them.

DATA half<>+0(SB)/4, $0.5
GLOBL half<>(SB), RODATA|NOPTR, $4
DATA quarter<>+0(SB)/4, $0.25
GLOBL quarter<>(SB), RODATA|NOPTR, $4
DATA one<>+0(SB)/4, $1.0
GLOBL one<>(SB), RODATA|NOPTR, $4
DATA sin3<>+0(SB)/4, $0.86602540378443864676
GLOBL sin3<>(SB), RODATA|NOPTR, $4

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

FOUR(ones, $1.0)
FOUR(c51, $0.30901699437494742410)
FOUR(c52, $-0.80901699437494742410)
FOUR(s51, $0.95105651629515357212)
FOUR(s52, $0.58778525229247312917)

// t *= w, where wr and wi hold the real and imaginary part twice. Destroys u.
#define CMUL(t, wr, wi, u) \
	VPERMILPS $0xB1, t, u \
	VMULPS wi, u, u       \
	VFMADDSUB213PS u, wr, t

// func pass2(dst, src *complex64, groups, stride int, tw *complex64)
TEXT ·pass2(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ groups+16(FP), CX
	MOVQ stride+24(FP), R10
	MOVQ tw+32(FP), R12
	SHLQ $3, R10
	MOVQ R10, R8
	IMULQ CX, R8 // from a to b
group2:
	VBROADCASTSS 0(R12), Y8
	VBROADCASTSS 4(R12), Y9
	ADDQ $8, R12
	MOVQ R10, DX
inner2:
	VMOVUPS (SI), Y0
	VMOVUPS (SI)(R8*1), Y1
	VADDPS Y1, Y0, Y2
	VSUBPS Y1, Y0, Y3
	CMUL(Y3, Y8, Y9, Y4)
	VMOVUPS Y2, (DI)
	VMOVUPS Y3, (DI)(R10*1)
	ADDQ $32, SI
	ADDQ $32, DI
	SUBQ $32, DX
	JNZ inner2
	ADDQ R10, DI
	DECQ CX
	JNZ group2
	VZEROUPPER
	RET

// func pass3(dst, src *complex64, groups, stride int, tw *complex64)
TEXT ·pass3(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ groups+16(FP), CX
	MOVQ stride+24(FP), R10
	MOVQ tw+32(FP), R12
	SHLQ $3, R10
	MOVQ R10, R8
	IMULQ CX, R8
	VBROADCASTSS half<>(SB), Y13
	VBROADCASTSS sin3<>(SB), Y14
	VBROADCASTSS one<>(SB), Y15
group3:
	VBROADCASTSS 0(R12), Y8
	VBROADCASTSS 4(R12), Y9
	VBROADCASTSS 8(R12), Y10
	VBROADCASTSS 12(R12), Y11
	ADDQ $16, R12
	MOVQ R10, DX
inner3:
	VMOVUPS (SI), Y0
	VMOVUPS (SI)(R8*1), Y1
	VMOVUPS (SI)(R8*2), Y2
	VADDPS Y2, Y1, Y3        // t
	VSUBPS Y2, Y1, Y4        // d
	VADDPS Y3, Y0, Y5
	VMOVUPS Y5, (DI)
	VFNMADD231PS Y13, Y3, Y0 // mid
	VMULPS Y14, Y4, Y4
	VPERMILPS $0xB1, Y4, Y4
	VMOVAPS Y0, Y6
	VFMSUBADD213PS Y4, Y15, Y6 // mid - j d
	VADDSUBPS Y4, Y0, Y7       // mid + j d
	CMUL(Y6, Y8, Y9, Y1)
	CMUL(Y7, Y10, Y11, Y2)
	VMOVUPS Y6, (DI)(R10*1)
	VMOVUPS Y7, (DI)(R10*2)
	ADDQ $32, SI
	ADDQ $32, DI
	SUBQ $32, DX
	JNZ inner3
	LEAQ (DI)(R10*2), DI
	DECQ CX
	JNZ group3
	VZEROUPPER
	RET

// The heart of radix 4: inputs Y0 to Y3, outputs Y4, Y5, Y6, Y7 not yet
// turned. Y14 holds ones.
#define BUTTERFLY4 \
	VADDPS Y2, Y0, Y4         \ // a+c
	VSUBPS Y2, Y0, Y5         \ // a-c
	VADDPS Y3, Y1, Y6         \ // b+d
	VSUBPS Y3, Y1, Y7         \ // b-d
	VPERMILPS $0xB1, Y7, Y7   \
	VADDPS Y6, Y4, Y0         \
	VSUBPS Y6, Y4, Y6         \
	VMOVAPS Y0, Y4            \
	VADDSUBPS Y7, Y5, Y3      \ // a-c + j(b-d)
	VFMSUBADD213PS Y7, Y14, Y5 \ // a-c - j(b-d)
	VMOVAPS Y3, Y7

// func pass4(dst, src *complex64, groups, stride int, tw *complex64)
TEXT ·pass4(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ groups+16(FP), CX
	MOVQ stride+24(FP), R10
	MOVQ tw+32(FP), R12
	SHLQ $3, R10
	MOVQ R10, R8
	IMULQ CX, R8
	LEAQ (R8)(R8*2), R9
	LEAQ (R10)(R10*2), R11
	VBROADCASTSS one<>(SB), Y14
group4:
	VBROADCASTSS 0(R12), Y8
	VBROADCASTSS 4(R12), Y9
	VBROADCASTSS 8(R12), Y10
	VBROADCASTSS 12(R12), Y11
	VBROADCASTSS 16(R12), Y12
	VBROADCASTSS 20(R12), Y13
	ADDQ $24, R12
	MOVQ R10, DX
inner4:
	VMOVUPS (SI), Y0
	VMOVUPS (SI)(R8*1), Y1
	VMOVUPS (SI)(R8*2), Y2
	VMOVUPS (SI)(R9*1), Y3
	BUTTERFLY4
	CMUL(Y5, Y8, Y9, Y0)
	CMUL(Y6, Y10, Y11, Y1)
	CMUL(Y7, Y12, Y13, Y2)
	VMOVUPS Y4, (DI)
	VMOVUPS Y5, (DI)(R10*1)
	VMOVUPS Y6, (DI)(R10*2)
	VMOVUPS Y7, (DI)(R11*1)
	ADDQ $32, SI
	ADDQ $32, DI
	SUBQ $32, DX
	JNZ inner4
	ADDQ R11, DI
	DECQ CX
	JNZ group4
	VZEROUPPER
	RET

// func pass4first(dst, src *complex64, groups int, tw *complex64)
//
// The first pass has groups of one sample, so it takes four groups at a time
// and sorts the results. tw holds four first factors, four second and four
// third ones, and so on.
TEXT ·pass4first(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ groups+16(FP), CX
	MOVQ tw+24(FP), R12
	MOVQ CX, R8
	SHLQ $3, R8
	LEAQ (R8)(R8*2), R9
	VBROADCASTSS one<>(SB), Y14
first4:
	VMOVUPS (SI), Y0
	VMOVUPS (SI)(R8*1), Y1
	VMOVUPS (SI)(R8*2), Y2
	VMOVUPS (SI)(R9*1), Y3
	BUTTERFLY4
	VMOVSLDUP 0(R12), Y8
	VMOVSHDUP 0(R12), Y9
	CMUL(Y5, Y8, Y9, Y0)
	VMOVSLDUP 32(R12), Y8
	VMOVSHDUP 32(R12), Y9
	CMUL(Y6, Y8, Y9, Y0)
	VMOVSLDUP 64(R12), Y8
	VMOVSHDUP 64(R12), Y9
	CMUL(Y7, Y8, Y9, Y0)
	VUNPCKLPD Y5, Y4, Y0
	VUNPCKHPD Y5, Y4, Y1
	VUNPCKLPD Y7, Y6, Y2
	VUNPCKHPD Y7, Y6, Y3
	VPERM2F128 $0x20, Y2, Y0, Y8
	VPERM2F128 $0x20, Y3, Y1, Y9
	VPERM2F128 $0x31, Y2, Y0, Y10
	VPERM2F128 $0x31, Y3, Y1, Y11
	VMOVUPS Y8, 0(DI)
	VMOVUPS Y9, 32(DI)
	VMOVUPS Y10, 64(DI)
	VMOVUPS Y11, 96(DI)
	ADDQ $32, SI
	ADDQ $128, DI
	ADDQ $96, R12
	SUBQ $4, CX
	JNZ first4
	VZEROUPPER
	RET

// The heart of radix 5: outputs Y4 (stored already), then first to fourth in
// Y1, Y2, Y3, Y0, not yet turned.
#define BUTTERFLY5 \
	VMOVUPS (SI), Y0                 \
	VMOVUPS (SI)(R8*1), Y1           \
	VMOVUPS (SI)(R8*2), Y2           \
	VMOVUPS (SI)(R9*1), Y3           \
	VMOVUPS (SI)(R8*4), Y4           \
	VADDPS Y4, Y1, Y5                \ // t1
	VSUBPS Y4, Y1, Y6                \ // d1
	VADDPS Y3, Y2, Y7                \ // t2
	VSUBPS Y3, Y2, Y4                \ // d2
	VADDPS Y5, Y0, Y1                \
	VADDPS Y7, Y1, Y1                \
	VMOVUPS Y1, (DI)                 \
	VMOVAPS Y0, Y1                   \
	VFMADD231PS c51<>(SB), Y5, Y1    \
	VFMADD231PS c52<>(SB), Y7, Y1    \ // m1
	VFMADD231PS c52<>(SB), Y5, Y0    \
	VFMADD231PS c51<>(SB), Y7, Y0    \ // m2
	VMULPS s51<>(SB), Y6, Y5         \
	VFMADD231PS s52<>(SB), Y4, Y5    \ // r1
	VMULPS s52<>(SB), Y6, Y7         \
	VFNMADD231PS s51<>(SB), Y4, Y7   \ // r2
	VPERMILPS $0xB1, Y5, Y5          \
	VPERMILPS $0xB1, Y7, Y7          \
	VADDSUBPS Y7, Y0, Y3             \ // m2 + j r2
	VMOVAPS Y0, Y2                   \
	VFMSUBADD132PS ones<>(SB), Y7, Y2 \ // m2 - j r2
	VADDSUBPS Y5, Y1, Y0             \ // m1 + j r1
	VFMSUBADD132PS ones<>(SB), Y5, Y1 // m1 - j r1

// func pass5(dst, src *complex64, groups, stride int, tw *complex64)
TEXT ·pass5(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ groups+16(FP), CX
	MOVQ stride+24(FP), R10
	MOVQ tw+32(FP), R12
	SHLQ $3, R10
	MOVQ R10, R8
	IMULQ CX, R8
	LEAQ (R8)(R8*2), R9
	LEAQ (R10)(R10*2), R11
	CMPQ CX, $1
	JEQ plain5 // the last pass, whose factors are all one
group5:
	VBROADCASTSS 0(R12), Y8
	VBROADCASTSS 4(R12), Y9
	VBROADCASTSS 8(R12), Y10
	VBROADCASTSS 12(R12), Y11
	VBROADCASTSS 16(R12), Y12
	VBROADCASTSS 20(R12), Y13
	VBROADCASTSS 24(R12), Y14
	VBROADCASTSS 28(R12), Y15
	ADDQ $32, R12
	MOVQ R10, DX
inner5:
	BUTTERFLY5
	CMUL(Y1, Y8, Y9, Y4)
	CMUL(Y2, Y10, Y11, Y5)
	CMUL(Y3, Y12, Y13, Y6)
	CMUL(Y0, Y14, Y15, Y7)
	VMOVUPS Y1, (DI)(R10*1)
	VMOVUPS Y2, (DI)(R10*2)
	VMOVUPS Y3, (DI)(R11*1)
	VMOVUPS Y0, (DI)(R10*4)
	ADDQ $32, SI
	ADDQ $32, DI
	SUBQ $32, DX
	JNZ inner5
	LEAQ (DI)(R10*4), DI
	DECQ CX
	JNZ group5
	VZEROUPPER
	RET
plain5:
	MOVQ R10, DX
last5:
	BUTTERFLY5
	VMOVUPS Y1, (DI)(R10*1)
	VMOVUPS Y2, (DI)(R10*2)
	VMOVUPS Y3, (DI)(R11*1)
	VMOVUPS Y0, (DI)(R10*4)
	ADDQ $32, SI
	ADDQ $32, DI
	SUBQ $32, DX
	JNZ last5
	VZEROUPPER
	RET

// func firBlocks(dst, src *complex64, blocks int, taps *float32, n int)
//
// Sixteen outputs at a time; output i is the sum of taps[j]*src[i+j].
TEXT ·firBlocks(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ blocks+16(FP), CX
	MOVQ taps+24(FP), R8
	MOVQ n+32(FP), R9
fir:
	VXORPS Y0, Y0, Y0
	VXORPS Y1, Y1, Y1
	VXORPS Y2, Y2, Y2
	VXORPS Y3, Y3, Y3
	MOVQ SI, AX
	MOVQ R8, BX
	MOVQ R9, DX
tap:
	VBROADCASTSS (BX), Y4
	VFMADD231PS 0(AX), Y4, Y0
	VFMADD231PS 32(AX), Y4, Y1
	VFMADD231PS 64(AX), Y4, Y2
	VFMADD231PS 96(AX), Y4, Y3
	ADDQ $8, AX
	ADDQ $4, BX
	DECQ DX
	JNZ tap
	VMOVUPS Y0, 0(DI)
	VMOVUPS Y1, 32(DI)
	VMOVUPS Y2, 64(DI)
	VMOVUPS Y3, 96(DI)
	ADDQ $128, SI
	ADDQ $128, DI
	DECQ CX
	JNZ fir
	VZEROUPPER
	RET

// func dotBlocks(src *complex64, taps *float32, blocks int) (re, im float32)
//
// One output of a long filter, sixteen taps at a time.
TEXT ·dotBlocks(SB), NOSPLIT, $0-32
	MOVQ src+0(FP), SI
	MOVQ taps+8(FP), BX
	MOVQ blocks+16(FP), CX
	VXORPS Y0, Y0, Y0
	VXORPS Y1, Y1, Y1
	VXORPS Y2, Y2, Y2
	VXORPS Y3, Y3, Y3
dot:
	// Every tap is needed twice, for both parts of its sample.
	VPMOVZXDQ 0(BX), Y4
	VPMOVZXDQ 16(BX), Y5
	VPMOVZXDQ 32(BX), Y6
	VPMOVZXDQ 48(BX), Y7
	VMOVSLDUP Y4, Y4
	VMOVSLDUP Y5, Y5
	VMOVSLDUP Y6, Y6
	VMOVSLDUP Y7, Y7
	VFMADD231PS 0(SI), Y4, Y0
	VFMADD231PS 32(SI), Y5, Y1
	VFMADD231PS 64(SI), Y6, Y2
	VFMADD231PS 96(SI), Y7, Y3
	ADDQ $128, SI
	ADDQ $64, BX
	DECQ CX
	JNZ dot
	VADDPS Y1, Y0, Y0
	VADDPS Y3, Y2, Y2
	VADDPS Y2, Y0, Y0
	VEXTRACTF128 $1, Y0, X1
	VADDPS X1, X0, X0
	VMOVHLPS X0, X0, X1
	VADDPS X1, X0, X0
	VMOVSS X0, re+24(FP)
	VMOVSHDUP X0, X0
	VMOVSS X0, im+28(FP)
	VZEROUPPER
	RET

// func powerBlocks(acc *float32, x *complex64, blocks int)
//
// acc[i] += |x[i]|^2, eight at a time.
TEXT ·powerBlocks(SB), NOSPLIT, $0-24
	MOVQ acc+0(FP), DI
	MOVQ x+8(FP), SI
	MOVQ blocks+16(FP), CX
power:
	VMOVUPS 0(SI), Y0
	VMOVUPS 32(SI), Y1
	VMULPS Y0, Y0, Y0
	VMULPS Y1, Y1, Y1
	VHADDPS Y1, Y0, Y0
	VPERMPD $0xD8, Y0, Y0
	VADDPS (DI), Y0, Y0
	VMOVUPS Y0, (DI)
	ADDQ $64, SI
	ADDQ $32, DI
	DECQ CX
	JNZ power
	VZEROUPPER
	RET

// func hannBlocks(acc *float32, x *complex64, blocks int)
//
// acc[i] += |x[i]/2 - (x[i-1]+x[i+1])/4|^2, eight at a time.
TEXT ·hannBlocks(SB), NOSPLIT, $0-24
	MOVQ acc+0(FP), DI
	MOVQ x+8(FP), SI
	MOVQ blocks+16(FP), CX
	VBROADCASTSS half<>(SB), Y6
	VBROADCASTSS quarter<>(SB), Y7
hann:
	VMOVUPS -8(SI), Y0
	VMOVUPS 24(SI), Y1
	VADDPS 8(SI), Y0, Y0
	VADDPS 40(SI), Y1, Y1
	VMULPS Y7, Y0, Y0
	VMULPS Y7, Y1, Y1
	VFMSUB231PS 0(SI), Y6, Y0
	VFMSUB231PS 32(SI), Y6, Y1
	VMULPS Y0, Y0, Y0
	VMULPS Y1, Y1, Y1
	VHADDPS Y1, Y0, Y0
	VPERMPD $0xD8, Y0, Y0
	VADDPS (DI), Y0, Y0
	VMOVUPS Y0, (DI)
	ADDQ $64, SI
	ADDQ $32, DI
	DECQ CX
	JNZ hann
	VZEROUPPER
	RET

// func maxBlocks(x *float32, blocks int) float32
//
// The largest of eight values at a time.
TEXT ·maxBlocks(SB), NOSPLIT, $0-20
	MOVQ x+0(FP), SI
	MOVQ blocks+8(FP), CX
	VXORPS Y0, Y0, Y0
most:
	VMAXPS (SI), Y0, Y0
	ADDQ $32, SI
	DECQ CX
	JNZ most
	VEXTRACTF128 $1, Y0, X1
	VMAXPS X1, X0, X0
	VPERMILPS $0x4E, X0, X1
	VMAXPS X1, X0, X0
	VPERMILPS $0xB1, X0, X1
	VMAXPS X1, X0, X0
	VMOVSS X0, ret+16(FP)
	VZEROUPPER
	RET

// func mulBlocks(dst, a, b *complex64, blocks int)
//
// dst[i] = a[i]*b[i], four at a time, with real and imaginary part exchanged.
TEXT ·mulBlocks(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ a+8(FP), SI
	MOVQ b+16(FP), BX
	MOVQ blocks+24(FP), CX
product:
	VMOVUPS (SI), Y0
	VMOVSLDUP (BX), Y1
	VMOVSHDUP (BX), Y2
	CMUL(Y0, Y1, Y2, Y3)
	VPERMILPS $0xB1, Y0, Y0
	VMOVUPS Y0, (DI)
	ADDQ $32, SI
	ADDQ $32, BX
	ADDQ $32, DI
	DECQ CX
	JNZ product
	VZEROUPPER
	RET

// func scaleBlocks(dst, x *complex64, w *complex64, blocks int)
//
// Real and imaginary part times those of w, each on its own, four at a time.
TEXT ·scaleBlocks(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ x+8(FP), SI
	MOVQ w+16(FP), BX
	MOVQ blocks+24(FP), CX
scale:
	VMOVUPS (SI), Y0
	VMULPS (BX), Y0, Y0
	VMOVUPS Y0, (DI)
	ADDQ $32, SI
	ADDQ $32, BX
	ADDQ $32, DI
	DECQ CX
	JNZ scale
	VZEROUPPER
	RET

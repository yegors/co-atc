// Package dsp holds the signal processing shared by all receivers.
package dsp

import (
	"fmt"
	"math"
	"sync"
)

// FFT is a complex transform of a fixed size whose only prime factors are 2,
// 3 and 5. That covers every whole-kilohertz sample rate divided into bins of
// a few hundred hertz, which is what makes exact resampling possible.
//
// It is the Stockham autosort algorithm: each pass reads one buffer and
// writes the other, so no bit-reversal step is needed.
type FFT struct {
	n      int
	passes []pass
	spare  sync.Pool // buffers of n samples
}

type pass struct {
	radix, groups, stride int
	tw                    []complex64 // (radix-1) factors per group
	rows                  []complex64 // the same for pass4first, if that can do it
}

// plans holds every transform in use. Hundreds of channels share a few sizes,
// and share the processor's cache if they share the tables.
var plans sync.Map // planKey: *FFT

type planKey struct {
	n    int
	fast bool
}

// NewFFT returns the transform of a size. It may be used by several goroutines
// at the same time.
func NewFFT(n int) (*FFT, error) {
	if f, ok := plans.Load(planKey{n, fast}); ok {
		return f.(*FFT), nil
	}
	f, err := plan(n)
	if err != nil {
		return nil, err
	}
	kept, _ := plans.LoadOrStore(planKey{n, fast}, f)
	return kept.(*FFT), nil
}

func plan(n int) (*FFT, error) {
	f := &FFT{n: n}
	f.spare.New = func() any { b := make([]complex64, n); return &b }
	rest, stride := n, 1
	for _, r := range []int{4, 2, 3, 5} {
		for rest%r == 0 && rest > 1 {
			p := pass{radix: r, groups: rest / r, stride: stride}
			for g := 0; g < p.groups; g++ {
				for k := 1; k < r; k++ {
					s, c := math.Sincos(-2 * math.Pi * float64(g*k) / float64(rest))
					p.tw = append(p.tw, complex(float32(c), float32(s)))
				}
			}
			if fast && r == 4 && stride == 1 && p.groups%4 == 0 {
				for g := 0; g < p.groups; g += 4 {
					for k := range 3 {
						for i := range 4 {
							p.rows = append(p.rows, p.tw[3*(g+i)+k])
						}
					}
				}
			}
			f.passes = append(f.passes, p)
			rest /= r
			stride *= r
		}
	}
	if rest != 1 || n < 1 {
		return nil, fmt.Errorf("fft size %d has a prime factor above 5", n)
	}
	return f, nil
}

// Size returns the transform length.
func (f *FFT) Size() int { return f.n }

// Forward transforms x in place, without scaling.
func (f *FFT) Forward(x []complex64) {
	tmp := f.spare.Get().(*[]complex64)
	src, dst := x[:f.n], *tmp
	for i := range f.passes {
		f.passes[i].run(dst, src)
		src, dst = dst, src
	}
	if len(f.passes)%2 == 1 {
		copy(x, *tmp)
	}
	f.spare.Put(tmp)
}

// From puts the transform of x into out, which must be other memory. It saves
// Forward's copying.
func (f *FFT) From(out, x []complex64) {
	out, x = out[:f.n], x[:f.n]
	if len(f.passes) == 0 {
		copy(out, x)
		return
	}
	tmp := f.spare.Get().(*[]complex64)
	dst, other := out, *tmp
	if len(f.passes)%2 == 0 {
		dst, other = other, dst
	}
	src := x
	for i := range f.passes {
		f.passes[i].run(dst, src)
		src, dst, other = dst, other, dst
	}
	f.spare.Put(tmp)
}

// Inverse computes the unscaled inverse transform of x in place.
func (f *FFT) Inverse(x []complex64) {
	x = x[:f.n]
	for i, v := range x {
		x[i] = complex(imag(v), real(v))
	}
	f.Forward(x)
	for i, v := range x {
		x[i] = complex(imag(v), real(v))
	}
}

func mul(a, b complex64) complex64 {
	return complex(real(a)*real(b)-imag(a)*imag(b), real(a)*imag(b)+imag(a)*real(b))
}

func (p *pass) run(dst, src []complex64) {
	m, s := p.groups, p.stride
	if p.rows != nil {
		pass4first(&dst[0], &src[0], m, &p.rows[0])
		return
	}
	if fast && s%4 == 0 {
		switch p.radix {
		case 2:
			pass2(&dst[0], &src[0], m, s, &p.tw[0])
		case 3:
			pass3(&dst[0], &src[0], m, s, &p.tw[0])
		case 4:
			pass4(&dst[0], &src[0], m, s, &p.tw[0])
		case 5:
			pass5(&dst[0], &src[0], m, s, &p.tw[0])
		}
		return
	}
	switch p.radix {
	case 2:
		for g := 0; g < m; g++ {
			w := p.tw[g]
			a, b := src[g*s:][:s], src[(g+m)*s:][:s]
			y0, y1 := dst[2*g*s:][:s], dst[(2*g+1)*s:][:s]
			for i, u := range a {
				v := b[i]
				y0[i] = u + v
				y1[i] = mul(u-v, w)
			}
		}
	case 3:
		const h = 0.86602540378443864676
		for g := 0; g < m; g++ {
			w1, w2 := p.tw[2*g], p.tw[2*g+1]
			a, b, c := src[g*s:][:s], src[(g+m)*s:][:s], src[(g+2*m)*s:][:s]
			y0, y1, y2 := dst[3*g*s:][:s], dst[(3*g+1)*s:][:s], dst[(3*g+2)*s:][:s]
			for i, u := range a {
				t, d := b[i]+c[i], b[i]-c[i]
				mid := complex(real(u)-0.5*real(t), imag(u)-0.5*imag(t))
				rot := complex(h*imag(d), -h*real(d))
				y0[i] = u + t
				y1[i] = mul(mid+rot, w1)
				y2[i] = mul(mid-rot, w2)
			}
		}
	case 4:
		for g := 0; g < m; g++ {
			w1, w2, w3 := p.tw[3*g], p.tw[3*g+1], p.tw[3*g+2]
			a, b, c, d := src[g*s:][:s], src[(g+m)*s:][:s], src[(g+2*m)*s:][:s], src[(g+3*m)*s:][:s]
			y0, y1, y2, y3 := dst[4*g*s:][:s], dst[(4*g+1)*s:][:s], dst[(4*g+2)*s:][:s], dst[(4*g+3)*s:][:s]
			for i, u := range a {
				ac, amc := u+c[i], u-c[i]
				bd, bmd := b[i]+d[i], b[i]-d[i]
				jb := complex(imag(bmd), -real(bmd))
				y0[i] = ac + bd
				y1[i] = mul(amc+jb, w1)
				y2[i] = mul(ac-bd, w2)
				y3[i] = mul(amc-jb, w3)
			}
		}
	case 5:
		const (
			c1 = 0.30901699437494742410
			c2 = -0.80901699437494742410
			s1 = 0.95105651629515357212
			s2 = 0.58778525229247312917
		)
		for g := 0; g < m; g++ {
			w := p.tw[4*g:][:4]
			a, b, c, d, e := src[g*s:][:s], src[(g+m)*s:][:s], src[(g+2*m)*s:][:s], src[(g+3*m)*s:][:s], src[(g+4*m)*s:][:s]
			y0, y1, y2, y3, y4 := dst[5*g*s:][:s], dst[(5*g+1)*s:][:s], dst[(5*g+2)*s:][:s], dst[(5*g+3)*s:][:s], dst[(5*g+4)*s:][:s]
			for i, u := range a {
				t1, t2 := b[i]+e[i], c[i]+d[i]
				d1, d2 := b[i]-e[i], c[i]-d[i]
				m1 := complex(real(u)+c1*real(t1)+c2*real(t2), imag(u)+c1*imag(t1)+c2*imag(t2))
				m2 := complex(real(u)+c2*real(t1)+c1*real(t2), imag(u)+c2*imag(t1)+c1*imag(t2))
				r1 := complex(s1*imag(d1)+s2*imag(d2), -s1*real(d1)-s2*real(d2))
				r2 := complex(s2*imag(d1)-s1*imag(d2), -s2*real(d1)+s1*real(d2))
				y0[i] = u + t1 + t2
				y1[i] = mul(m1+r1, w[0])
				y2[i] = mul(m2+r2, w[1])
				y3[i] = mul(m2-r2, w[2])
				y4[i] = mul(m1-r1, w[3])
			}
		}
	}
}

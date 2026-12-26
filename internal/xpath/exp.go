package xpath

import "math"

// The code below is Go's portable math.Exp (src/math/exp.go), with every
// product wrapped in float64() so that no compiler fuses it into an FMA. The
// standard library's math.Exp is not one function: on amd64 it is assembly
// whose result depends on whether the CPU has FMA (math:exp(math:pi()) is one
// ulp off without it, math-exp-006), and on arm64 the compiler fuses the
// portable code's multiply-adds. This version gives the same bits on every
// platform, which the conformance verdicts must not depend on.
//
// Copyright 2009 The Go Authors. All rights reserved. Use of this source code
// is governed by a BSD-style license that can be found at
// https://go.dev/LICENSE. The original C code, the long comment, and the
// constants are from FreeBSD's /usr/src/lib/msun/src/e_exp.c and came with
// this notice:
//
// ====================================================
// Copyright (C) 2004 by Sun Microsystems, Inc. All rights reserved.
//
// Permission to use, copy, modify, and distribute this
// software is freely granted, provided that this notice
// is preserved.
// ====================================================

// exactExp returns e**x, bit for bit the same on every platform.
func exactExp(x float64) float64 {
	const (
		Ln2Hi = 6.93147180369123816490e-01
		Ln2Lo = 1.90821492927058770002e-10
		Log2e = 1.44269504088896338700e+00

		Overflow  = 7.09782712893383973096e+02
		Underflow = -7.45133219101941108420e+02
		NearZero  = 1.0 / (1 << 28) // 2**-28
	)

	switch {
	case math.IsNaN(x):
		return x
	case x > Overflow: // handles +Inf
		return math.Inf(1)
	case x < Underflow: // handles -Inf
		return 0
	case -NearZero < x && x < NearZero:
		return 1 + x
	}

	// reduce; computed as r = hi - lo for extra precision.
	var k int
	switch {
	case x < 0:
		k = int(float64(Log2e*x) - 0.5)
	case x > 0:
		k = int(float64(Log2e*x) + 0.5)
	}
	hi := x - float64(float64(k)*Ln2Hi)
	lo := float64(float64(k) * Ln2Lo)
	return expmulti(hi, lo, k)
}

// expmulti returns e**r × 2**k where r = hi - lo and |r| ≤ ln(2)/2.
func expmulti(hi, lo float64, k int) float64 {
	const (
		P1 = 1.66666666666666657415e-01  /* 0x3FC55555; 0x55555555 */
		P2 = -2.77777777770155933842e-03 /* 0xBF66C16C; 0x16BEBD93 */
		P3 = 6.61375632143793436117e-05  /* 0x3F11566A; 0xAF25DE2C */
		P4 = -1.65339022054652515390e-06 /* 0xBEBBBD41; 0xC5D26BF1 */
		P5 = 4.13813679705723846039e-08  /* 0x3E663769; 0x72BEA4D0 */
	)

	r := hi - lo
	t := float64(r * r)
	p := P4 + float64(t*P5)
	p = P3 + float64(t*p)
	p = P2 + float64(t*p)
	p = P1 + float64(t*p)
	c := r - float64(t*p)
	y := 1 - ((lo - float64(r*c)/(2-c)) - hi)
	return math.Ldexp(y, k)
}

// log10 is the logarithm to base 10 as FreeBSD's e_log10.c takes it apart:
// x = 2^k * m, so that log10(10^n) is n and nothing is lost to a product with
// a rounded constant. math.Log10 gives -0.9999999999999999 for 0.1.
func log10(x float64) float64 {
	if !(x > 0) || math.IsInf(x, 1) {
		return math.Log10(x)
	}
	const (
		ivln10    = 4.34294481903251816668e-01
		log10of2h = 3.01029995663611771306e-01 // 41 bits
		log10of2l = 3.69423907715893078616e-13
	)
	m, k := math.Frexp(x) // m in [1/2, 1)
	if k > 0 {
		m, k = 2*m, k-1
	}
	y := float64(k)
	z := float64(y*log10of2l) + float64(ivln10*math.Log(m))
	return z + float64(y*log10of2h)
}

// pow is math.Pow, with the powers to a whole exponent worked out in twice the
// precision: math.Pow rounds after every step, 10^255 is off by three units.
// Halves, quarters, eighths and sixteenths go by way of the square root.
func pow(x, y float64) float64 {
	exp := math.Abs(y)
	if !(exp <= 2000) {
		return math.Pow(x, y)
	}
	bh, bl := x, 0.0
	if exp != math.Trunc(exp) && x > 1e-250 && x < 1e250 {
		// A half (quarter, …) of an exponent is a whole exponent of the square
		// root, which a double and its remainder hold to twice the precision:
		// 9^1.5 is 27.
		for i := 0; i < 4 && exp != math.Trunc(exp); i++ {
			root := math.Sqrt(bh)
			bl = (math.FMA(-root, root, bh) + bl) / float64(2*root)
			bh, exp = root, 2*exp
		}
	}
	n := int(exp)
	if float64(n) != exp || n < 2 && bl == 0 && bh == x || y == 2 {
		return math.Pow(x, y)
	}
	mul := func(ah, al, bh, bl float64) (float64, float64) {
		p := float64(ah * bh)
		e := math.FMA(ah, bh, -p) + float64(float64(ah*bl)+float64(al*bh))
		s := p + e
		return s, e - float64(s-p)
	}
	rh, rl := 1.0, 0.0
	for {
		if n&1 != 0 {
			rh, rl = mul(rh, rl, bh, bl)
		}
		if n >>= 1; n == 0 {
			break
		}
		bh, bl = mul(bh, bl, bh, bl)
	}
	// Below 1e-280 the errors of the products are lost.
	if a := math.Abs(rh); !(a > 1e-280 && a < math.MaxFloat64) || math.IsNaN(rl) {
		return math.Pow(x, y)
	}
	if y < 0 {
		k := 0
		if math.Abs(rh) > 0x1p900 { // keep the quotient away from the subnormal numbers
			k = -100
			rh, rl = float64(rh*0x1p-100), float64(rl*0x1p-100)
		}
		// 1/(rh+rl): one step of correction of the quotient.
		q := 1 / rh
		q += float64(q * (math.FMA(-q, rh, 1) - float64(q*rl)))
		rh = q
		if k != 0 {
			rh = math.Ldexp(q, k)
		}
	}
	return rh
}

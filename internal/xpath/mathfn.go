package xpath

import (
	"math"
	"math/big"
	"sync"
)

// The functions of F&O 3.1 §4.8 in twice the precision of an xs:double. The
// recommendation leaves the accuracy to IEEE 754 and the implementation; the
// ones of Go's math package are not enough for two reasons. They are not the
// same on every platform (math.Exp is assembly on amd64 and depends on the CPU,
// arm64 fuses products into sums), and some are far from the right digits where
// the result is small: math.Cos(π/2) is wrong from the fourteenth digit on,
// math.Acos near 1 loses half of them. Here every step is exact or keeps the
// rounding error of the one before, so that the result is the double nearest to
// the true value but for a case in a thousand or fewer, and the same everywhere.
//
// A product that is part of a sum is written float64(a*b): the conversion keeps
// the compiler from fusing the two. math.FMA is exact on every platform.

// dd is the number hi+lo; hi is that sum rounded to a double.
type dd struct{ hi, lo float64 }

// ddSum is a+b, exactly.
func ddSum(a, b float64) dd {
	s := a + b
	t := s - a
	return dd{s, (a - (s - t)) + (b - t)}
}

// ddNorm is a+b, exactly, for |a| >= |b|.
func ddNorm(a, b float64) dd {
	s := a + b
	return dd{s, b - (s - a)}
}

// ddProd is a*b, exactly.
func ddProd(a, b float64) dd {
	p := float64(a * b)
	return dd{p, math.FMA(a, b, -p)}
}

func (a dd) add(b dd) dd {
	s, t := ddSum(a.hi, b.hi), ddSum(a.lo, b.lo)
	s = ddNorm(s.hi, s.lo+t.hi)
	return ddNorm(s.hi, s.lo+t.lo)
}

func (a dd) neg() dd { return dd{-a.hi, -a.lo} }

func (a dd) mul(b dd) dd {
	p := ddProd(a.hi, b.hi)
	return ddNorm(p.hi, p.lo+(float64(a.hi*b.lo)+float64(a.lo*b.hi)))
}

func (a dd) div(b dd) dd {
	q := a.hi / b.hi
	r := a.add(b.mul(dd{q, 0}).neg())
	return ddNorm(q, r.hi/b.hi)
}

var (
	ddPi     = dd{0x1.921fb54442d18p+1, 0x1.1a62633145c07p-53}
	ddLn2    = dd{0x1.62e42fefa39efp-1, 0x1.abc9e3b39803fp-56}
	ddInvLn  = dd{0x1.bcb7b1526e50ep-2, 0x1.95355baaafad3p-57} // 1/ln 10
	ddThird  = dd{0x1.5555555555555p-2, 0x1.5555555555555p-56}
	ddFifth  = dd{0x1.999999999999ap-3, -0x1.999999999999ap-57}
	ddSevnth = dd{0x1.2492492492492p-3, 0x1.2492492492492p-57}
	dd3f     = dd{0x1.5555555555555p-3, 0x1.5555555555555p-57} // 1/3!
	dd4f     = dd{0x1.5555555555555p-5, 0x1.5555555555555p-59} // 1/4!
	dd5f     = dd{0x1.1111111111111p-7, 0x1.1111111111111p-63} // 1/5!
	ddOne    = dd{1, 0}
	ddHalf   = dd{0.5, 0}
)

// expOf is e**x.
func expOf(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case x > 710:
		return math.Inf(1)
	case x < -746:
		return 0
	}
	return ddExp(dd{x, 0})
}

// ddExp is e**x, rounded, for |x| < 1000: 2^k * e^r with |r| <= ln(2)/2.
func ddExp(x dd) float64 {
	k := math.RoundToEven(float64(x.hi * 0x1.71547652b82fep+0))
	r := x.add(ddLn2.mul(dd{-k, 0}))
	h := r.hi
	t := 1.0 / 1307674368000 // 1/15!
	t = 1.0/87178291200 + float64(h*t)
	t = 1.0/6227020800 + float64(h*t)
	t = 1.0/479001600 + float64(h*t)
	t = 1.0/39916800 + float64(h*t)
	t = 1.0/3628800 + float64(h*t)
	t = 1.0/362880 + float64(h*t)
	t = 1.0/40320 + float64(h*t)
	t = 1.0/5040 + float64(h*t)
	t = 1.0/720 + float64(h*t)
	t = 1.0/120 + float64(h*t)
	s := dd4f.add(ddProd(h, t))
	s = dd3f.add(r.mul(s))
	s = ddHalf.add(r.mul(s))
	s = r.add(r.mul(r).mul(s))
	s = ddOne.add(s)
	if k > -1000 && k < 1000 {
		return float64(s.hi * math.Float64frombits(uint64(int64(k)+1023)<<52))
	}
	return math.Ldexp(s.hi, int(k))
}

// ddLog is the natural logarithm of x, which is positive and finite: k*ln 2 +
// 2*atanh((m-1)/(m+1)) with m between the roots of 1/2 and 2.
func ddLog(x float64) dd {
	m, k := math.Frexp(x)
	if m < math.Sqrt2/2 {
		m, k = 2*m, k-1
	}
	s := ddSum(m, -1).div(ddSum(m, 1))
	zz := s.mul(s)
	z := zz.hi
	t := 1.0 / 25
	t = 1.0/23 + float64(z*t)
	t = 1.0/21 + float64(z*t)
	t = 1.0/19 + float64(z*t)
	t = 1.0/17 + float64(z*t)
	t = 1.0/15 + float64(z*t)
	t = 1.0/13 + float64(z*t)
	t = 1.0/11 + float64(z*t)
	t = 1.0/9 + float64(z*t)
	p := ddSevnth.add(ddProd(z, t))
	p = ddFifth.add(zz.mul(p))
	p = ddThird.add(zz.mul(p))
	s = s.add(s.mul(zz).mul(p))
	s = dd{2 * s.hi, 2 * s.lo}
	if k == 0 {
		return s
	}
	return ddLn2.mul(dd{float64(k), 0}).add(s)
}

func logOf(x float64) float64 {
	if !(x > 0) || x > math.MaxFloat64 {
		return math.Log(x) // NaN, or an infinity
	}
	return ddLog(x).hi
}

// log10 is the logarithm to base 10: log10(10^n) is n.
func log10(x float64) float64 {
	if !(x > 0) || x > math.MaxFloat64 {
		return math.Log10(x)
	}
	return ddLog(x).mul(ddInvLn).hi
}

// pow is x**y; math.Pow has the special cases.
func pow(x, y float64) float64 {
	whole := y == math.Trunc(y)
	if x == 0 || y == 0 || x == 1 || x == -1 || y == 1 || !whole && x < 0 ||
		!(math.Abs(x) <= math.MaxFloat64 && math.Abs(y) <= math.MaxFloat64) {
		return math.Pow(x, y)
	}
	if n := math.Abs(y); whole && n <= 64 {
		// Repeated squaring, which rounds nothing before the last step while the
		// power has no more digits than a dd holds: 10^23 lies between two doubles.
		b, r := dd{x, 0}, ddOne
		for i := int(n); ; {
			if i&1 != 0 {
				r = r.mul(b)
			}
			if i >>= 1; i == 0 {
				break
			}
			b = b.mul(b)
		}
		// Near the ends of the range the errors of the products are lost.
		if a := math.Abs(r.hi); a > 1e-250 && a < 1e250 {
			if y < 0 {
				r = ddOne.div(r)
			}
			return r.hi
		}
	}
	e := ddLog(math.Abs(x))
	if math.Abs(y) > 1e19 { // e.hi is not 0, and no less than 1e-16
		e = dd{math.Copysign(1000, e.hi) * math.Copysign(1, y), 0}
	} else {
		e = e.mul(dd{y, 0})
	}
	var r float64
	switch {
	case e.hi > 710:
		r = math.Inf(1)
	case e.hi < -746:
		r = 0
	default:
		r = ddExp(e)
	}
	if x < 0 && math.Mod(y, 2) != 0 {
		return -r
	}
	return r
}

// piOver2Digits is π/2 to 1,280 binary places.
const piOver2Digits = "1921fb54442d18469898cc51701b839a252049c1114cf98e804177d4c76273644a29410f31c6809bbdf2a33679a748636605614dbe4be286e9fc26adadaa3848bc90b6aecc4bcfd8de89885d34c6fdad617feb96de80d6fdbdc70d7f6b5133f4b5d3e4822f8963fcc9250cca3d9c8b67b8400f97142c77e0b31b4906c38aba734d22c7f51fa499ebf06caba47b9475b2c38c5e6ac410aa5773daa520ee12d2cda"

var piOver2Big = sync.OnceValue(func() *big.Float {
	f, _, _ := big.ParseFloat(piOver2Digits, 16, 1300, big.ToNearestEven)
	return f.SetMantExp(f, -1280)
})

// quadrant takes x apart into q*π/2 + r with |r| <= π/4 (or hardly more), and
// gives q modulo 4.
func quadrant(x float64) (q int, r dd) {
	a := math.Abs(x)
	switch {
	case a <= math.Pi/4:
		return 0, dd{x, 0}
	case a < 1e6:
		n := math.RoundToEven(float64(x * 0x1.45f306dc9c883p-1))
		p := ddProd(n, 0x1.921fb54442d18p+0)
		r = ddSum(x, -p.hi)
		r = r.add(dd{-p.lo, 0})
		r = r.add(ddProd(-n, 0x1.1a62633145c07p-54))
		r = r.add(ddProd(-n, -0x1.f1976b7ed8fbcp-110))
		return int(int64(n) & 3), r
	}
	// x has up to 1,024 binary digits before the point.
	bx := new(big.Float).SetPrec(1300).SetFloat64(x)
	bn, _ := new(big.Float).SetPrec(1300).Quo(bx, piOver2Big()).Int(nil)
	bx.Sub(bx, new(big.Float).SetPrec(2400).Mul(new(big.Float).SetInt(bn), piOver2Big()))
	r.hi, _ = bx.Float64()
	r.lo, _ = bx.Sub(bx, new(big.Float).SetFloat64(r.hi)).Float64()
	if math.Abs(r.hi) > math.Pi/4 { // the quotient was cut, not rounded
		d := int64(math.Copysign(1, r.hi))
		bn.Add(bn, big.NewInt(d))
		r = r.add(dd{-float64(d) * ddPi.hi / 2, -float64(d) * ddPi.lo / 2})
	}
	return int(new(big.Int).And(bn, big.NewInt(3)).Int64()), r
}

// kernelSin and kernelCos are the functions between -π/4 and π/4.
func kernelSin(r dd) dd {
	zz := r.mul(r)
	z := zz.hi
	t := -1.0 / 121645100408832000 // 1/19!
	t = 1.0/355687428096000 + float64(z*t)
	t = -1.0/1307674368000 + float64(z*t)
	t = 1.0/6227020800 + float64(z*t)
	t = -1.0/39916800 + float64(z*t)
	t = 1.0/362880 + float64(z*t)
	t = -1.0/5040 + float64(z*t)
	p := dd5f.add(ddProd(z, t))
	p = zz.mul(p).add(dd3f.neg())
	return r.add(r.mul(zz.mul(p)))
}

func kernelCos(r dd) dd {
	zz := r.mul(r)
	z := zz.hi
	t := 1.0 / 2432902008176640000 // 1/20!
	t = -1.0/6402373705728000 + float64(z*t)
	t = 1.0/20922789888000 + float64(z*t)
	t = -1.0/87178291200 + float64(z*t)
	t = 1.0/479001600 + float64(z*t)
	t = -1.0/3628800 + float64(z*t)
	t = 1.0/40320 + float64(z*t)
	t = -1.0/720 + float64(z*t)
	p := dd4f.add(ddProd(z, t))
	p = zz.mul(p).add(ddHalf.neg())
	return ddOne.add(zz.mul(p))
}

// sinCos gives both functions of a finite x.
func sinCos(x float64) (sin, cos dd) {
	q, r := quadrant(x)
	sin, cos = kernelSin(r), kernelCos(r)
	if q&1 != 0 {
		sin, cos = cos, sin.neg()
	}
	if q&2 != 0 {
		sin, cos = sin.neg(), cos.neg()
	}
	return sin, cos
}

// mathTiny is an argument for which x and sin(x) or tan(x) are the same double.
const mathTiny = 1e-8

func isFinite(x float64) bool { return math.Abs(x) <= math.MaxFloat64 }

func sinOf(x float64) float64 {
	if math.Abs(x) < mathTiny {
		return x
	} else if !isFinite(x) {
		return math.NaN()
	}
	q, r := quadrant(x)
	var s dd
	if q&1 == 0 {
		s = kernelSin(r)
	} else {
		s = kernelCos(r)
	}
	if q&2 != 0 {
		return -s.hi
	}
	return s.hi
}

func cosOf(x float64) float64 {
	if !isFinite(x) {
		return math.NaN()
	}
	q, r := quadrant(x)
	var s dd
	if q&1 == 0 {
		s = kernelCos(r)
	} else {
		s = kernelSin(r)
	}
	if q == 1 || q == 2 {
		return -s.hi
	}
	return s.hi
}

func tanOf(x float64) float64 {
	if math.Abs(x) < mathTiny {
		return x
	} else if !isFinite(x) {
		return math.NaN()
	}
	s, c := sinCos(x)
	return s.div(c).hi
}

// asinOf, acosOf and atan2Of take the value of Go's math package, which is right
// to fifteen digits, and correct it by one step of Newton's method.
func asinOf(x float64) float64 {
	a := math.Abs(x)
	switch {
	case !(a <= 1):
		return math.NaN()
	case a < mathTiny:
		return x
	case a == 1:
		return math.Copysign(math.Pi/2, x)
	}
	y := math.Atan2(x, math.Sqrt((1-x)*(1+x)))
	s, c := sinCos(y)
	return y + s.neg().add(dd{x, 0}).hi/c.hi
}

func acosOf(x float64) float64 {
	switch {
	case !(math.Abs(x) <= 1):
		return math.NaN()
	case x == 1:
		return 0
	case x == -1:
		return math.Pi
	case x < 0.5:
		y := 2 * math.Atan2(math.Sqrt(1-x), math.Sqrt(1+x))
		s, c := sinCos(y)
		return y + c.add(dd{-x, 0}).hi/s.hi
	}
	// Near 1 the half angle, whose sine squared is (1-x)/2, exactly.
	t := (1 - x) / 2
	y := math.Asin(math.Sqrt(t))
	s, c := sinCos(y)
	return 2 * (y - s.mul(s).add(dd{-t, 0}).hi/float64(2*float64(s.hi*c.hi)))
}

func atanOf(x float64) float64 {
	if math.Abs(x) < mathTiny {
		return x
	}
	return atan2Of(x, 1)
}

func atan2Of(y, x float64) float64 {
	if x == 0 || y == 0 || !isFinite(x) || !isFinite(y) {
		return math.Atan2(y, x)
	}
	fy, ey := math.Frexp(y)
	fx, ex := math.Frexp(x)
	switch d := ey - ex; {
	case d > 60:
		return math.Copysign(math.Pi/2, y)
	case d < -60 && x < 0:
		return math.Copysign(math.Pi, y)
	case d < -30 && x > 0:
		return y / x
	case d > 0:
		fx = math.Ldexp(fx, -d)
	default:
		fy = math.Ldexp(fy, d)
	}
	a := math.Atan2(fy, fx)
	s, c := sinCos(a)
	n := c.mul(dd{fy, 0}).add(s.mul(dd{-fx, 0}))
	return a + n.hi/(float64(fx*c.hi)+float64(fy*s.hi))
}

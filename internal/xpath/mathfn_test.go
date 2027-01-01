package xpath

import (
	"math"
	"math/big"
	"math/rand"
	"testing"
)

// References with 1,500 binary digits, by the plain series.
const refPrec = 1500

func bf(x float64) *big.Float { return new(big.Float).SetPrec(refPrec).SetFloat64(x) }
func bnew() *big.Float        { return new(big.Float).SetPrec(refPrec) }

func small(t, s *big.Float) bool {
	return t.Sign() == 0 || s.Sign() != 0 && t.MantExp(nil) < s.MantExp(nil)-300
}

func refExp(x *big.Float) *big.Float {
	n := 0
	r := bnew().Set(x)
	if r.Sign() != 0 && r.MantExp(nil) > -8 {
		n = r.MantExp(nil) + 8
		r.SetMantExp(r, -n)
	}
	s, t := bf(1), bf(1)
	for i := 1; ; i++ {
		t.Mul(t, r)
		t.Quo(t, bf(float64(i)))
		if small(t, s) {
			break
		}
		s.Add(s, t)
	}
	for ; n > 0; n-- {
		s.Mul(s, s)
	}
	return s
}

func refAtan(x *big.Float) *big.Float {
	r := bnew().Set(x)
	n := 0
	for r.Sign() != 0 && r.MantExp(nil) > -8 { // atan x = 2 atan(x/(1+sqrt(1+x²)))
		d := bnew().Mul(r, r)
		d.Add(d, bf(1)).Sqrt(d)
		r.Quo(r, d.Add(d, bf(1)))
		n++
	}
	z := bnew().Mul(r, r)
	s, p := bnew().Set(r), bnew().Set(r)
	for i := 3; ; i += 2 {
		p.Mul(p, z).Neg(p)
		t := bnew().Quo(p, bf(float64(i)))
		if small(t, s) {
			break
		}
		s.Add(s, t)
	}
	return s.SetMantExp(s, n)
}

func refLog(x *big.Float) *big.Float { // 2 atanh((x-1)/(x+1)), x scaled by roots
	r := bnew().Set(x)
	n := 0
	for {
		d := bnew().Sub(r, bf(1))
		if d.Sign() == 0 || d.MantExp(nil) < -8 {
			break
		}
		r.Sqrt(r)
		n++
	}
	s := bnew().Sub(r, bf(1))
	s.Quo(s, bnew().Add(r, bf(1)))
	z := bnew().Mul(s, s)
	p := bnew().Set(s)
	for i := 3; ; i += 2 {
		p.Mul(p, z)
		t := bnew().Quo(p, bf(float64(i)))
		if small(t, s) {
			break
		}
		s.Add(s, t)
	}
	return s.SetMantExp(s, n+1)
}

func refSinCos(x *big.Float) (sin, cos *big.Float) {
	pi2 := piOver2Big()
	q, _ := bnew().Quo(x, pi2).Int(nil)
	r := bnew().Sub(x, new(big.Float).SetPrec(3000).Mul(new(big.Float).SetInt(q), pi2))
	z := bnew().Mul(r, r)
	series := func(t *big.Float, i int) *big.Float {
		s := bnew().Set(t)
		for ; ; i += 2 {
			t = bnew().Mul(t, z)
			t.Quo(t, bf(float64(-i*(i+1))))
			if small(t, s) {
				return s
			}
			s.Add(s, t)
		}
	}
	sin, cos = series(bnew().Set(r), 2), series(bf(1), 1)
	m := new(big.Int).And(q, big.NewInt(3)).Int64()
	if m&1 != 0 {
		sin, cos = cos, sin.Neg(sin)
	}
	if m&2 != 0 {
		sin, cos = sin.Neg(sin), cos.Neg(cos)
	}
	return sin, cos
}

// ulpsOff is the distance of got from want in units of the last place.
func ulpsOff(got float64, want *big.Float) float64 {
	w, _ := want.Float64()
	if got == w {
		return 0
	}
	if math.IsInf(w, 0) || math.IsInf(got, 0) || math.IsNaN(got) {
		return math.Inf(1)
	}
	d, _ := bnew().Sub(bf(got), want).Float64()
	return math.Abs(d) / (math.Nextafter(math.Abs(w), math.Inf(1)) - math.Abs(w))
}

// TestMathFunctionsAreAccurate compares the functions of math: with values worked
// out in 1,500 binary digits: hardly ever is a result not the nearest double, and
// then it is the one on the other side of the true value.
func TestMathFunctionsAreAccurate(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	wide := func() float64 { return math.Ldexp(rnd.Float64()*2-1, rnd.Intn(80)-40) }
	unit := func() float64 {
		x := rnd.Float64()*2 - 1
		if rnd.Intn(3) == 0 {
			if y := math.Copysign(1, x) - math.Ldexp(x, -rnd.Intn(52)); math.Abs(y) < 1 {
				return y
			}
		}
		return x
	}
	one := func(f func(*big.Float) *big.Float) func(_, _ float64) *big.Float {
		return func(x, _ float64) *big.Float { return f(bf(x)) }
	}
	sqrt1 := func(x float64) *big.Float { // sqrt(1-x²)
		d := bnew().Mul(bnew().Sub(bf(1), bf(x)), bnew().Add(bf(1), bf(x)))
		return d.Sqrt(d)
	}
	f1 := func(f func(float64) float64) func(x, _ float64) float64 {
		return func(x, _ float64) float64 { return f(x) }
	}
	for _, c := range []struct {
		name string
		f    func(x, y float64) float64
		ref  func(x, y float64) *big.Float
		x, y func() float64
		more []float64
	}{
		{"exp", f1(expOf), one(refExp), func() float64 { return rnd.Float64()*1400 - 700 }, nil, []float64{1, -1, 1e-300, 709.7, math.Pi}},
		{"exp small", f1(expOf), one(refExp), func() float64 { return math.Ldexp(rnd.Float64()*2-1, -rnd.Intn(60)) }, nil, nil},
		{"log", f1(logOf), one(refLog), func() float64 { return math.Ldexp(1+rnd.Float64(), rnd.Intn(2040)-1022) }, nil, []float64{math.MaxFloat64, 5e-324, 2, 10}},
		{"log near 1", f1(logOf), one(refLog), func() float64 { return 1 + math.Ldexp(rnd.Float64()-0.5, -rnd.Intn(50)) }, nil, nil},
		{"log10", f1(log10), func(x, _ float64) *big.Float { return bnew().Quo(refLog(bf(x)), refLog(bf(10))) },
			func() float64 { return math.Ldexp(1+rnd.Float64(), rnd.Intn(200)-100) }, nil, nil},
		{"sin", f1(sinOf), func(x, _ float64) *big.Float { s, _ := refSinCos(bf(x)); return s }, wide, nil,
			[]float64{math.Pi, math.Pi / 2, 1e22, math.MaxFloat64, 6381956970095103 * math.Exp2(797), 1e6, 999999.9}},
		{"cos", f1(cosOf), func(x, _ float64) *big.Float { _, s := refSinCos(bf(x)); return s }, wide, nil,
			[]float64{math.Pi, math.Pi / 2, -math.Pi / 2, 1e22, math.MaxFloat64, 6381956970095103 * math.Exp2(797), 1e-300}},
		{"tan", f1(tanOf), func(x, _ float64) *big.Float { s, c := refSinCos(bf(x)); return s.Quo(s, c) }, wide, nil,
			[]float64{math.Pi, math.Pi / 2, math.Pi / 4, 1e22, 1.1e-8}},
		{"atan", f1(atanOf), one(refAtan), wide, nil, []float64{1, 1e300, -1e17, 1.1e-8, 1e-300, 2e18}},
		{"asin", f1(asinOf), func(x, _ float64) *big.Float { return refAtan(bnew().Quo(bf(x), sqrt1(x))) }, unit, nil, []float64{0.5, 1.1e-8}},
		{"acos", f1(acosOf), func(x, _ float64) *big.Float {
			a := refAtan(bnew().Quo(sqrt1(x), bnew().Add(bf(1), bf(x))))
			return a.SetMantExp(a, 1)
		}, unit, nil, []float64{0.5, 0, 1e-300, math.Nextafter(1, 0), math.Nextafter(-1, 0)}},
		{"atan2", atan2Of, func(y, x float64) *big.Float {
			a := refAtan(bnew().Quo(bf(y), bf(x)))
			if x < 0 {
				if y < 0 {
					return a.Sub(a, bnew().SetMantExp(piOver2Big(), 1))
				}
				return a.Add(a, bnew().SetMantExp(piOver2Big(), 1))
			}
			return a
		}, wide, wide, nil},
		{"pow", pow, func(x, y float64) *big.Float { return refExp(bnew().Mul(bf(y), refLog(bf(x)))) },
			func() float64 { return math.Ldexp(1+rnd.Float64(), rnd.Intn(20)-10) }, func() float64 { return rnd.Float64()*120 - 60 }, nil},
		{"pow, whole", pow, func(x, y float64) *big.Float { return refExp(bnew().Mul(bf(y), refLog(bf(x)))) },
			func() float64 { return math.Ldexp(1+rnd.Float64(), rnd.Intn(20)-10) }, func() float64 { return float64(rnd.Intn(160) - 80) }, nil},
	} {
		n, off, worst := 1500, 0, 0.0
		if testing.Short() {
			n = 100
		}
		for i := 0; i < n+len(c.more); i++ {
			var x, y float64
			if i < len(c.more) {
				x = c.more[i]
			} else {
				x = c.x()
				if c.y != nil {
					y = c.y()
				}
			}
			if x == 0 {
				continue
			}
			if u := ulpsOff(c.f(x, y), c.ref(x, y)); u > 0 {
				off++
				if u > worst {
					worst = u
				}
				if u > 0.6 {
					w, _ := c.ref(x, y).Float64()
					t.Errorf("%s(%v, %v) = %v, want %v", c.name, x, y, c.f(x, y), w)
				}
			}
		}
		if off > 5 {
			t.Errorf("%s: %d of %d results are not the nearest double (worst %.4f)", c.name, off, n, worst)
		}
		t.Logf("%s: %d of %d not nearest, worst %.4f", c.name, off, n, worst)
	}
}

// TestMathFunctionsSpecialCases checks F&O 3.1 §4.8's examples and IEEE 754's
// results for zeros, infinities and values that are none.
func TestMathFunctionsSpecialCases(t *testing.T) {
	inf, nan, nz := math.Inf(1), math.NaN(), math.Copysign(0, -1)
	for _, c := range []struct {
		name      string
		got, want float64
	}{
		{"exp(-0)", expOf(nz), 1}, {"exp(INF)", expOf(inf), inf}, {"exp(-INF)", expOf(-inf), 0}, {"exp(NaN)", expOf(nan), nan},
		{"exp(1000)", expOf(1000), inf}, {"exp(-1000)", expOf(-1000), 0}, {"exp(709.782712893384)", expOf(709.782712893384), 1.7976931348622732e+308},
		{"exp(-745)", expOf(-745), 5e-324}, {"exp(-745.2)", expOf(-745.2), 0}, {"exp(-710)", expOf(-710), 4.47628622567513e-309},
		{"log(0)", logOf(0), -inf}, {"log(-0)", logOf(nz), -inf}, {"log(-1)", logOf(-1), nan}, {"log(INF)", logOf(inf), inf}, {"log(1)", logOf(1), 0},
		{"log10(0)", log10(0), -inf}, {"log10(-1)", log10(-1), nan}, {"log10(INF)", log10(inf), inf}, {"log10(1000)", log10(1000), 3},
		{"sin(-0)", sinOf(nz), nz}, {"sin(INF)", sinOf(inf), nan}, {"sin(NaN)", sinOf(nan), nan}, {"sin(5e-324)", sinOf(5e-324), 5e-324},
		{"cos(-0)", cosOf(nz), 1}, {"cos(-INF)", cosOf(-inf), nan}, {"cos(NaN)", cosOf(nan), nan},
		{"tan(-0)", tanOf(nz), nz}, {"tan(INF)", tanOf(inf), nan}, {"tan(NaN)", tanOf(nan), nan},
		{"asin(-0)", asinOf(nz), nz}, {"asin(1)", asinOf(1), math.Pi / 2}, {"asin(-1)", asinOf(-1), -math.Pi / 2}, {"asin(2)", asinOf(2), nan}, {"asin(NaN)", asinOf(nan), nan},
		{"acos(1)", acosOf(1), 0}, {"acos(-1)", acosOf(-1), math.Pi}, {"acos(0)", acosOf(0), math.Pi / 2}, {"acos(2)", acosOf(2), nan}, {"acos(NaN)", acosOf(nan), nan},
		{"atan(-0)", atanOf(nz), nz}, {"atan(INF)", atanOf(inf), math.Pi / 2}, {"atan(-INF)", atanOf(-inf), -math.Pi / 2}, {"atan(NaN)", atanOf(nan), nan},
		{"atan2(0,0)", atan2Of(0, 0), 0}, {"atan2(-0,0)", atan2Of(nz, 0), nz}, {"atan2(0,-0)", atan2Of(0, nz), math.Pi}, {"atan2(-0,-0)", atan2Of(nz, nz), -math.Pi},
		{"atan2(-1,0)", atan2Of(-1, 0), -math.Pi / 2}, {"atan2(-0,-1)", atan2Of(nz, -1), -math.Pi}, {"atan2(0,1)", atan2Of(0, 1), 0},
		{"atan2(5e-324,1e300)", atan2Of(5e-324, 1e300), 0}, {"atan2(1e300,5e-324)", atan2Of(1e300, 5e-324), math.Pi / 2}, {"atan2(5e-324,-1)", atan2Of(5e-324, -1), math.Pi},
		{"atan2(-1e300,1e300)", atan2Of(-1e300, 1e300), -math.Pi / 4}, {"atan2(5e-324,5e-324)", atan2Of(5e-324, 5e-324), math.Pi / 4}, {"atan2(NaN,1)", atan2Of(nan, 1), nan},
		{"atan2(INF,-INF)", atan2Of(inf, -inf), 3 * math.Pi / 4},
		{"pow(NaN,0)", pow(nan, 0), 1}, {"pow(1,NaN)", pow(1, nan), 1}, {"pow(1,INF)", pow(1, inf), 1}, {"pow(-1,INF)", pow(-1, inf), 1},
		{"pow(-2,3)", pow(-2, 3), -8}, {"pow(0,3)", pow(0, 3), 0}, {"pow(-0,3)", pow(nz, 3), nz}, {"pow(-0,-3)", pow(nz, -3), -inf}, {"pow(0,-3.1)", pow(0, -3.1), inf},
		{"pow(16,0.5)", pow(16, 0.5), 4}, {"pow(16,0.25)", pow(16, 0.25), 2}, {"pow(0,-0.5)", pow(0, -0.5), inf}, {"pow(-2.5,2)", pow(-2.5, 2), 6.25}, {"pow(-2.5,2.00000001)", pow(-2.5, 2.00000001), nan},
		{"pow(10,23)", pow(10, 23), 1e23}, {"pow(9,1.5)", pow(9, 1.5), 27}, {"pow(10,308)", pow(10, 308), 1e308}, {"pow(10,-300)", pow(10, -300), 1e-300}, {"pow(10,309)", pow(10, 309), inf},
		{"pow(10,-400)", pow(10, -400), 0}, {"pow(-10,309)", pow(-10, 309), -inf}, {"pow(-10,-401)", pow(-10, -401), nz}, {"pow(1+2^-52,1e20)", pow(1+0x1p-52, 1e20), inf},
		{"pow(1-2^-53,1e300)", pow(1-0x1p-53, 1e300), 0}, {"pow(1-2^-53,-1e20)", pow(1-0x1p-53, -1e20), inf}, {"pow(2,-1074)", pow(2, -1074), 5e-324}, {"pow(2,1023)", pow(2, 1023), 0x1p1023},
		{"pow(3,34)", pow(3, 34), 16677181699666569}, {"pow(8,-1)", pow(8, -1), 0.125}, {"pow(-8,-1/3)", pow(-8, -1.0/3), nan}, {"pow(INF,-1)", pow(inf, -1), 0},
	} {
		if math.Float64bits(c.got) != math.Float64bits(c.want) && !(math.IsNaN(c.got) && math.IsNaN(c.want)) {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
}

func BenchmarkMath(b *testing.B) {
	for _, c := range []struct {
		n    string
		f, g func(float64) float64
	}{{"exp", expOf, math.Exp}, {"log", logOf, math.Log}, {"sin", sinOf, math.Sin}, {"tan", tanOf, math.Tan}, {"asin", asinOf, math.Asin}, {"atan", atanOf, math.Atan}} {
		b.Run(c.n, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				c.f(0.1 + float64(i&63)/100)
			}
		})
		b.Run(c.n+"/go", func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				c.g(0.1 + float64(i&63)/100)
			}
		})
	}
}

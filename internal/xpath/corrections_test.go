package xpath

import (
	"math"
	"math/big"
	"math/rand"
	"strconv"
	"testing"
)

// TestCastCorrections: F&O 3.1 §19.
func TestCastCorrections(t *testing.T) {
	tyCheck(t, []tyCase{
		// §19.3.4: every value that casts to xs:string casts to the types derived from it.
		{`12 cast as xs:token`, "12"},
		{`true() cast as xs:NMTOKEN`, "true"},
		{`1.5e0 cast as xs:Name`, "!FORG0001"},
		{`xs:date('2000-01-01') cast as xs:normalizedString`, "2000-01-01"},
		// §19.3.6: a list type takes strings and untyped values only.
		{`xs:NMTOKENS('a b')[2]`, "b"},
		{`xs:NMTOKENS(12)`, "!XPTY0004"},
		// §19.3.5: no member type of the union takes the value.
		{`xs:numeric('x')`, "!FORG0001"},
		{`xs:numeric(xs:date('2000-01-01'))`, "!FORG0001"},
		{`xs:numeric('1') instance of xs:double`, "true"},
		// Atomization (XPath 3.1 §2.4.2): an array gives its members, a map or a function none.
		{`xs:integer([12])`, "12"},
		{`count(xs:integer([]))`, "0"},
		{`xs:integer([1, 2])`, "!XPTY0004"},
		{`xs:integer(map{})`, "!FOTY0013"},
		{`string-length(abs#1)`, "!FOTY0013"},
		{`xs:string(map{})`, "!FOTY0013"},
		// Binary types: white space around the value only.
		{`xs:hexBinary(' 0b ')`, "0B"},
		{`xs:hexBinary('0 b')`, "!FORG0001"},
		{`xs:QName('a b')`, "!FORG0001"},
		{`xs:QName(12)`, "!XPTY0004"},
	})
}

// TestArithmeticCorrections: F&O 3.1 §8.4, §9.6, XPath 3.1 §3.5.
func TestArithmeticCorrections(t *testing.T) {
	tyCheck(t, []tyCase{
		{`count('' mod ())`, "0"},
		{`'' mod 1`, "!XPTY0004"},
		{`xs:dayTimeDuration('P1D') * xs:double('NaN')`, "!FOCA0005"},
		{`xs:dayTimeDuration('P1D') * 1e30`, "!FODT0002"},
		{`xs:yearMonthDuration('P1Y') * 1e30`, "!FODT0002"},
		{`xs:yearMonthDuration('P1Y') div 0`, "!FODT0002"},
		{`string(-1 div 3 * 0)`, "0"},
		{`string(round(-0.1))`, "0"},
	})
}

// TestPowMatchesExact compares pow for whole exponents with the exact product.
func TestPowMatchesExact(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 10000; i++ {
		x := r.Float64() * 20
		if i%2 == 0 {
			x = float64(r.Intn(2000)) / 100
		}
		n := 1 + r.Intn(40)
		e, p := new(big.Rat).SetInt64(1), new(big.Rat).SetFloat64(x)
		for k := 0; k < n; k++ {
			e.Mul(e, p)
		}
		want, _ := e.Float64()
		if got := pow(x, float64(n)); got != want {
			t.Fatalf("pow(%v, %d) = %v, want %v", x, n, got, want)
		}
		if e.Sign() == 0 {
			continue
		}
		want, _ = e.Inv(e).Float64()
		if got := pow(x, float64(-n)); got != want {
			t.Fatalf("pow(%v, -%d) = %v, want %v", x, n, got, want)
		}
	}
	for n := -323; n <= 308; n++ {
		x, _ := new(big.Rat).SetString("1e" + strconv.Itoa(n))
		f, _ := x.Float64()
		if n >= -307 && log10(f) != float64(n) {
			t.Errorf("log10(1e%d) = %v", n, log10(f))
		}
		if got := pow(10, float64(n)); got != f {
			t.Errorf("pow(10, %d) = %v, want %v", n, got, f)
		}
	}
	for i := 0; i < 20000; i++ {
		x := math.Exp(r.Float64()*1400 - 700)
		if g, w := log10(x), math.Log10(x); math.Abs(g-w) > 4e-16*math.Abs(w)+1e-17 {
			t.Fatalf("log10(%v) = %v, math.Log10 %v", x, g, w)
		}
	}
}

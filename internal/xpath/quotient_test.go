package xpath

import (
	"math"
	"math/big"
	"math/rand"
	"strings"
	"testing"
)

// Quotients in 64 bits are those of big.Rat: value, digits and rounding.
func TestQuotientsMatchRat(t *testing.T) {
	vals := []int64{0, 1, -1, 2, 3, -3, 5, 6, 7, 9, 10, 11, 25, 64, 99, 1000, 1e18, 1e18 - 1, 999999999999999999,
		math.MaxInt64, math.MaxInt64 - 1, math.MinInt64, math.MinInt64 + 1, 1 << 62, 3 << 61, 6148914691236517205}
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 60; i++ {
		vals = append(vals, r.Int63()>>uint(r.Intn(62))*int64(1-2*r.Intn(2)))
	}
	taken := 0
	for _, a := range vals {
		for _, b := range vals {
			for _, sc := range [][2]int{{0, 0}, {2, 0}, {0, 2}, {18, 0}, {0, 18}, {3, 7}, {18, 18}} {
				if b == 0 {
					continue
				}
				q := quoRat(a, sc[0], b, sc[1])
				want := new(big.Rat).Quo(ratFromDec(a, sc[0]), ratFromDec(b, sc[1]))
				if q == nil {
					q = want
				} else {
					taken++
					if q.Num().Cmp(want.Num()) != 0 || q.Denom().Cmp(want.Denom()) != 0 {
						t.Fatalf("%d/10^%d div %d/10^%d = %v, want %v", a, sc[0], b, sc[1], q, want)
					}
				}
				if s, ok := formatQuotient(q); ok {
					w := strings.TrimSuffix(strings.TrimRight(want.FloatString(decimalFractionDigits(want)), "0"), ".")
					if w == "-0" {
						w = "0"
					}
					if s != w {
						t.Fatalf("%v is written %q, want %q", want, s, w)
					}
				}
				for _, p := range []int{0, 1, 2, 5, 17, 18} {
					if k, ok := roundQuotient(q, p); ok {
						// floor(x·10^p + 1/2)
						x := new(big.Rat).Mul(want, new(big.Rat).SetInt(pow10big[p]))
						x.Add(x, big.NewRat(1, 2))
						w := new(big.Int).Div(x.Num(), x.Denom())
						if !w.IsInt64() || w.Int64() != k {
							t.Fatalf("round(%v, %d) = %d, want %v", want, p, k, w)
						}
					}
				}
			}
		}
	}
	if taken < 10000 {
		t.Fatalf("only %d quotients took 64 bits", taken)
	}
}

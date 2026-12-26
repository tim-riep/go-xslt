package xpath

import (
	"math"
	"math/big"
	"math/rand"
	"testing"
)

// TestRoundFloatPrecZero checks roundFloatPrec's precision-0 shortcut against
// the exact big.Rat rounding it replaces, on halves, their neighbours and
// random doubles of every magnitude.
func TestRoundFloatPrecZero(t *testing.T) {
	var vals []float64
	for _, h := range []float64{0.5, 1.5, 2.5, -0.5, -1.5, -2.5, 1e15 + 0.5, -1e15 - 0.5, 0.25, -0.25, 1e-300, -1e-300, 4503599627370495.5, -4503599627370495.5} {
		vals = append(vals, h, math.Nextafter(h, math.Inf(1)), math.Nextafter(h, math.Inf(-1)))
	}
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 200000; i++ {
		vals = append(vals, (r.Float64()-0.5)*math.Pow(10, float64(r.Intn(34)-16)))
	}
	for _, f := range vals {
		if f == math.Trunc(f) {
			continue
		}
		got, want := roundFloatPrec(f, 0), roundFloatPrecExact(f, 0)
		if math.Float64bits(got) != math.Float64bits(want) {
			t.Fatalf("round(%v): %v, want %v", f, got, want)
		}
	}
}

// Rounding to decimal places in floating point gives what the exact value gives.
func TestRoundFloatPlacesMatchesRat(t *testing.T) {
	var vals []float64
	r := rand.New(rand.NewSource(3))
	for _, h := range []float64{0.5, 0.05, 0.125, 0.375, 1.005, 2.675, 250.025, 13.65, 0.0625, 45.45, 1e15 + 0.5, 4503599627370495.5, 2251799813685247.75, 1e-300, 1e-200, 1e22} {
		vals = append(vals, h, -h, math.Nextafter(h, math.Inf(1)), math.Nextafter(h, 0))
	}
	for i := 0; i < 40000; i++ {
		v := (r.Float64() - 0.5) * math.Pow(10, float64(r.Intn(34)-16))
		switch i % 4 {
		case 0:
			v = float64(r.Intn(1<<20)-1<<19) / float64(int(1)<<r.Intn(12)) // ties
		case 1:
			v = float64(r.Intn(2000000)-1000000) / 1000
		}
		vals = append(vals, v)
	}
	short := 0
	for i, f := range vals {
		for p := i % 3; p < 24; p += 1 + i%3 {
			for _, even := range []bool{false, true} {
				got, ok := roundFloatPlaces(f, p, even)
				if !ok {
					continue
				}
				short++
				want := ratRoundScaled
				if even {
					want = numRoundRatToEven
				}
				if w, _ := want(new(big.Rat).SetFloat64(f), p).Float64(); got != w {
					t.Fatalf("round(%v, %d), even %v: %v, want %v", f, p, even, got, w)
				}
			}
		}
	}
	if short < 100000 {
		t.Errorf("only %d in floating point", short)
	}
	for i := 0; i < 40000; i++ {
		m, s, p := r.Int63()>>r.Intn(63), r.Intn(19), r.Intn(40)-19
		if i%2 == 0 {
			m = -m
		}
		if i%3 == 0 {
			m = m / 1000 * 1000 / 2
		}
		if got, ok := decRoundHalfEven(m, s, p); ok {
			if want := numRoundRatToEven(ratFromDec(m, s), p); got.rat().Cmp(want) != 0 {
				t.Fatalf("round-half-to-even(%d/10^%d, %d) = %v, want %v", m, s, p, got.rat(), want)
			}
		}
	}
}

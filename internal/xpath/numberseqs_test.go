package xpath

import (
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"testing"
)

// randomNumbers are n values out of a few, of one type in most lists.
func randomNumbers(rnd *rand.Rand, n int) []Item {
	third := NewDecimal(big.NewRat(1, 3))
	kinds := [][]Item{
		{NewInteger(0), NewInteger(3), NewInteger(-7), NewInteger(3), NewInteger(100), NewInteger(1 << 40), NewInteger(12)},
		{NewDouble(0), NewDouble(math.Copysign(0, -1)), NewDouble(2.5), NewDouble(-3), NewDouble(1e300), NewDouble(3)},
		{NewDouble(math.NaN()), NewDouble(1), NewDouble(math.Inf(1)), NewDouble(math.Inf(-1))},
		{NewInteger(math.MaxInt64), NewInteger(math.MinInt64), NewInteger(1), NewIntegerBig(new(big.Int).Lsh(big.NewInt(1), 70))},
		{NewDecimal(big.NewRat(5, 2)), third, NewDecimal(big.NewRat(333333333333333333, 1000000000000000000)), NewDecimal(big.NewRat(3333333333333333, 10000000000000000)), NewInteger(3)},
		{NewFloat(0.1), NewDouble(0.1), NewDecimal(big.NewRat(1, 10)), NewFloat(2.5), NewFloat(math.NaN())},
	}
	pool := kinds[rnd.IntN(len(kinds))]
	if rnd.IntN(4) == 0 {
		pool = append(append([]Item{}, pool...), kinds[rnd.IntN(len(kinds))]...)
	}
	if rnd.IntN(12) == 0 {
		pool = append(append([]Item{}, pool...), NewString("x"), NewUntyped("4"))
	}
	out := make([]Item, n)
	for i := range out {
		out[i] = pool[rnd.IntN(len(pool))]
		if a := out[i].(*Atomic); a.T == XSinteger && n > 20 && rnd.IntN(2) == 0 {
			out[i] = NewInteger(int64(rnd.IntN(n)))
		}
	}
	return out
}

func describeAll(v Object, err error) string {
	if err != nil {
		return "error " + err.Error()
	}
	s := ""
	for _, it := range Items(v) {
		a := it.(*Atomic)
		s += fmt.Sprintf("%s %s;", a.T, a.Lexical())
	}
	return s
}

// The short ways of the aggregates over numbers give what the general one does.
func TestAggregateNumbersMatchesGeneral(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	short := 0
	for range 20000 {
		seq := Sequence(randomNumbers(rnd, 2+rnd.IntN(6)))
		for _, op := range []string{"sum", "avg", "min", "max"} {
			got, ok := aggregateNumbers(seq, op)
			if !ok {
				continue
			}
			short++
			if g, w := describeAll(got, nil), describeAll(aggregateGeneral(seq, op, nil, nil)); g != w {
				t.Fatalf("%s of %s: %s, want %s", op, describeAll(seq, nil), g, w)
			}
		}
	}
	if short < 10000 {
		t.Errorf("only %d lists went the short way", short)
	}
}

// fn:distinct-values keeps the first of the values that are equal, however many there are.
func TestDistinctNumbersMatchPairs(t *testing.T) {
	rnd := rand.New(rand.NewPCG(3, 4))
	for range 3000 {
		seq := Sequence(randomNumbers(rnd, 2+rnd.IntN(200)))
		var want Sequence
	next:
		for _, it := range seq {
			for _, y := range want {
				if dvEqual(it.(*Atomic), y.(*Atomic), nil) {
					continue next
				}
			}
			want = append(want, it)
		}
		if g, w := describeAll(fnDistinctValues(&Context{}, []Object{seq})), describeAll(want, nil); g != w {
			t.Fatalf("distinct values of %s: %s, want %s", describeAll(seq, nil), g, w)
		}
	}
}

// max and min of two parts, written so, give what they give of a sequence.
func TestPickOfTwo(t *testing.T) {
	parts := []string{"1", "2", "-5", "2.5", "1e0", "xs:double('NaN')", "-0e0", "0e0", "()", "(3, 4)", "'a'", "xs:short(2)",
		"9223372036854775807", "9223372036854775808", "(1 to 60)", "xs:untypedAtomic('7')", "xs:date('2020-01-01')", "true()", "1 div 0"}
	for _, a := range parts {
		for _, b := range parts {
			for _, f := range []string{"max", "min"} {
				run := func(e string) string {
					p, err := Parse(e)
					if err != nil {
						t.Fatal(err)
					}
					return describeAll(p.Eval(&Context{ArgStack: &ArgStack{}, Pos: 1, Size: 1}))
				}
				short, long := fmt.Sprintf("%s((%s, %s))", f, a, b), fmt.Sprintf("%s((%s, %s, ()))", f, a, b)
				if g, w := run(short), run(long); g != w {
					t.Errorf("%s = %s, but %s = %s", short, g, long, w)
				}
			}
		}
	}
}

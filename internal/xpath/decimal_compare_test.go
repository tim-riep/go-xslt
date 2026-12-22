package xpath

import (
	"fmt"
	"math/big"
	"testing"
)

// TestDecimalsCompareExactly compares values of the decimal tower that are
// equal, or in the wrong order, as doubles: by every operator, on both sides
// of a general comparison and through the indexes made for long operands.
func TestDecimalsCompareExactly(t *testing.T) {
	texts := []string{
		"12345678901234567.1", "12345678901234567.2", "12345678901234567", "9007199254740993", "9007199254740992", "9007199254740992.5",
		"0.1", "0.10000000000000001", "0.100000000000000005", "-0.1", "0", "1", "1.0", "123456789012345678901234567890", "123456789012345678901234567891",
		"123456789012345678901234567890.5", "-9007199254740993", "0.3", "0.30000000000000004", "9223372036854775807", "9223372036854775808", "92233720368547758.07",
	}
	ops := []struct {
		general, value string
		holds          func(c int) bool
	}{
		{"=", "eq", func(c int) bool { return c == 0 }}, {"!=", "ne", func(c int) bool { return c != 0 }},
		{"<", "lt", func(c int) bool { return c < 0 }}, {"<=", "le", func(c int) bool { return c <= 0 }},
		{">", "gt", func(c int) bool { return c > 0 }}, {">=", "ge", func(c int) bool { return c >= 0 }},
	}
	stack := NewArgStack()
	eval := func(src string) string {
		p, err := Parse(src)
		if err != nil {
			t.Fatal(src, err)
		}
		v, err := p.Eval(&Context{Pos: 1, Size: 1, ArgStack: stack, NS: memoNS{}})
		if err != nil {
			t.Fatal(src, err)
		}
		return fmt.Sprint(ToBool(v))
	}
	for _, a := range texts {
		for _, b := range texts {
			ra, _ := new(big.Rat).SetString(a)
			rb, _ := new(big.Rat).SetString(b)
			c := ra.Cmp(rb)
			da, db := "xs:decimal('"+a+"')", "xs:decimal('"+b+"')"
			for _, op := range ops {
				want := fmt.Sprint(op.holds(c))
				for _, src := range []string{
					da + " " + op.value + " " + db,
					da + " " + op.general + " " + db,
					"(for $i in 1 to 130 return " + da + ") " + op.general + " (for $i in 1 to 130 return " + db + ")",
					"exists((for $i in 1 to 40 return " + da + ")[. " + op.general + " " + db + "])",
					"exists((for $i in 1 to 40 return " + da + ")[. " + op.value + " " + db + "])",
				} {
					if got := eval(src); got != want {
						t.Errorf("%s: %s, want %s", src, got, want)
					}
				}
			}
		}
	}
}

// TestQuotientsCompareAsWritten: a quotient without an end compares as the
// decimal it is written as, and one of two durations is exact.
func TestQuotientsCompareAsWritten(t *testing.T) {
	for _, src := range []string{
		"1 div 3 = xs:decimal(string(1 div 3))", "1 div 3 eq 0.333333333333333333", "(1 div 3) * 3 = 1", "2 div 3 gt 0.666666666666666666", "2 div 3 = 0.666666666666666667",
		"1 div 999999999999999999 = 0.000000000000000001", "10000000000 div 3 = 3333333333.333333333333333333", "not(10000000000 div 3 = 3333333333.33333333333333333)",
		"1 div 3 lt 1 div 2.9999999999999", "every $i in 1 to 200, $j in 1 to 40 satisfies ($i div $j) = xs:decimal(string($i div $j))",
		"every $i in 1 to 200 satisfies $i div 7 lt ($i + 1) div 7", "deep-equal(sort((3 to 40) ! (1 div .)), reverse((3 to 40) ! (1 div .)))",
		"xs:dayTimeDuration('PT0.3S') div xs:dayTimeDuration('PT0.1S') = 3", "xs:dayTimeDuration('PT1.1S') div xs:dayTimeDuration('PT0.01S') = 110",
	} {
		p, err := Parse(src)
		if err != nil {
			t.Fatal(src, err)
		}
		if v, err := p.Eval(&Context{Pos: 1, Size: 1, NS: memoNS{}}); err != nil || !ToBool(v) {
			t.Errorf("%s: %v %v", src, v, err)
		}
	}
}

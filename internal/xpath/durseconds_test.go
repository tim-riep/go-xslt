package xpath

import (
	"math/big"
	"math/rand"
	"testing"
)

// TestDurationSecondsAreDecimals adds, subtracts and writes durations of whole
// milliseconds, the precision F&O 3.1 §9.1.1 asks for, up to ten thousand
// years and compares every result with integer arithmetic.
func TestDurationSecondsAreDecimals(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	write := func(ms int64) string {
		if ms == 0 {
			return "PT0S"
		}
		neg := ""
		if ms < 0 {
			neg, ms = "-", -ms
		}
		return neg + "PT" + new(big.Rat).SetFrac64(ms, 1000).FloatString(3) + "S"
	}
	dur := func(ms int64) *Atomic {
		a, err := CastTo(NewString(write(ms)), XSdayTimeDuration)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	for i := 0; i < 60000; i++ {
		max := int64(1) << (10 + r.Intn(39)) // to 5.6e14 ms, 17,000 years
		x, y := r.Int63n(2*max)-max, r.Int63n(2*max)-max
		for _, c := range []struct {
			op   string
			want int64
		}{{"+", x + y}, {"-", x - y}} {
			v, err := dateDurationArith(c.op, dur(x), dur(y))
			if err != nil {
				t.Fatal(err)
			}
			got, want := v.(*Atomic), dur(c.want)
			if got.Lexical() != want.Lexical() || got.durv().Secs != want.durv().Secs {
				t.Fatalf("%s %s %s = %s (%v), want %s (%v)", write(x), c.op, write(y),
					got.Lexical(), got.durv().Secs, want.Lexical(), want.durv().Secs)
			}
		}
	}
}

func TestLongDurations(t *testing.T) {
	for _, c := range []struct{ expr, want string }{
		{`string(xs:dayTimeDuration('P400D') - xs:dayTimeDuration('P1DT0.001S'))`, "P398DT23H59M59.999S"},
		{`string(sum((1 to 1000) ! xs:dayTimeDuration('P1DT0.1S')))`, "P1000DT1M40S"},
		{`string(avg((xs:dayTimeDuration('P40000DT1.2S'), xs:dayTimeDuration('P40000DT1.4S'))))`, "P40000DT1.3S"},
		{`string(xs:dayTimeDuration('P1234567890DT1234567890H1234567890M1234567890.125S'))`, "P1286879846DT13H1M30.125S"},
		{`string(xs:dayTimeDuration('P40000DT1.234S'))`, "P40000DT1.234S"},
		{`string(xs:dayTimeDuration('-P400000DT23H59M59.999S'))`, "-P400000DT23H59M59.999S"},
		{`string(seconds-from-duration(xs:dayTimeDuration('P400DT1.234S')))`, "1.234"},
		{`string(seconds-from-duration(xs:dayTimeDuration('-P400000DT1.234S')))`, "-1.234"},
		{`string-join((days-from-duration#1, hours-from-duration#1, minutes-from-duration#1) ! string(.(xs:dayTimeDuration('P400DT23H59M59.999S'))), ' ')`, "400 23 59"},
		{`string(xs:dateTime('2024-01-01T00:00:00Z') + xs:dayTimeDuration('PT1.001S'))`, "2024-01-01T00:00:01.001Z"},
		{`string(xs:dateTime('2024-01-01T00:00:00Z') - xs:dayTimeDuration('PT0.001S'))`, "2023-12-31T23:59:59.999Z"},
		{`string(xs:dateTime('2024-01-01T00:00:00.001Z') - xs:dateTime('0001-01-01T00:00:00Z'))`, "P738885DT0.001S"},
		{`string(xs:dateTime('0001-01-01T00:00:00Z') - xs:dateTime('2024-01-01T00:00:00.001Z'))`, "-P738885DT0.001S"},
		{`string(xs:date('2000-01-01') + xs:dayTimeDuration('P200000D'))`, "2547-08-01"},
		{`string(xs:date('2547-08-01') - xs:dayTimeDuration('P200000D'))`, "2000-01-01"},
		{`string(xs:dateTime('0001-01-01T00:00:00Z') + xs:dayTimeDuration('P738885DT0.001S'))`, "2024-01-01T00:00:00.001Z"},
		{`string(xs:time('00:00:00') + xs:dayTimeDuration('P200000DT0.5S'))`, "00:00:00.5"},
		{`string(xs:time('01:00:00') + xs:dayTimeDuration('P900000000000DT1H'))`, "02:00:00"},
		{`string(xs:date('2000-01-01') + (xs:date('9999-12-31') - xs:date('2000-01-01')))`, "9999-12-31"},
	} {
		v, err := evalString(c.expr, true)
		if err != nil || v != c.want {
			t.Errorf("%s = %q, %v; want %q", c.expr, v, err, c.want)
		}
	}
	for _, e := range []string{
		`xs:date('2000-01-01') + xs:dayTimeDuration('P900000000000D')`,
		`xs:date('2000-01-01') + xs:yearMonthDuration('P1000000000Y')`,
		`xs:date('2000-01-01') - xs:yearMonthDuration('P900000000000000M')`,
	} {
		if _, err := evalString("string("+e+")", true); err == nil {
			t.Errorf("%s: no error", e)
		}
	}
}

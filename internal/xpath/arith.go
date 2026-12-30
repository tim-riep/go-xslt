package xpath

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
)

// unaryArith implements unary minus (negate) and unary plus (!negate),
// preserving the operand's numeric type (integer → integer, decimal → decimal,
// float → float, double → double) rather than collapsing everything to double.
// The operand follows the binary-arithmetic rules: empty → empty, untypedAtomic
// → double, and a typed non-numeric (string, boolean, date, duration …) is
// XPTY0004 (K-NumericUnaryMinus-1 / K-NumericUnaryPlus-1: -"a string").
func unaryArith(ctx *Context, o Object, negate bool) (Object, error) {
	a, err := arithOperand(ctx, o)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return noOperand(ctx), nil
	}
	if !a.IsNumeric() {
		return nil, fmt.Errorf("err:XPTY0004: %s is not a valid operand for a unary operator", a.T)
	}
	if !negate {
		return a, nil
	}
	switch {
	case isIntegerType(a.T):
		if n, ok := a.intFast(); ok && n != math.MinInt64 {
			return newIntFast(-n), nil
		}
		return NewIntegerBig(new(big.Int).Neg(a.bigInt())), nil
	case a.T == XSdecimal:
		if m, s, ok := a.decFast(); ok && m != math.MinInt64 {
			return newDecFast(-m, s), nil
		}
		return NewDecimal(new(big.Rat).Neg(a.rat())), nil
	case a.T == XSfloat:
		return NewFloat(-a.f), nil
	}
	return NewDouble(-a.Float()), nil
}

// noOperand is the result where an operand is the empty sequence: empty as well,
// NaN in 1.0 compatibility mode (XPath 3.1 §3.5).
func noOperand(ctx *Context) Object {
	if ctx != nil && ctx.BC10 {
		return NewDouble(math.NaN())
	}
	return emptySeq
}

// evalArith evaluates a binary arithmetic operator with XPath 2.0/3.1 typing:
// numeric type promotion (integer → decimal → double) and date/time/duration
// arithmetic. Empty operand → empty sequence.
func evalArith(ctx *Context, op string, l, r Object) (Object, error) {
	la, err := arithOperand(ctx, l)
	if err != nil {
		if besideNothing(err, r) {
			return emptySeq, nil
		}
		return nil, err
	}
	ra, err := arithOperand(ctx, r)
	if err != nil {
		if la == nil && besideNothing(err, l) {
			return emptySeq, nil
		}
		return nil, err
	}
	if la == nil || ra == nil {
		return noOperand(ctx), nil
	}

	if la.IsNumeric() && ra.IsNumeric() {
		return numericArith(op, la, ra)
	}

	// Only numeric, date/time and duration values take part in arithmetic
	// (XPath 3.1 §3.5 and B.2 Operator Mapping); anything else is a type
	// error — a typed string ("3" + "3", K-NumericAdd-43/44), a boolean
	// (1 + true(), issue #10), a QName, a binary value — unless the other
	// operand is empty, which makes the result empty first.
	for _, a := range [2]*Atomic{la, ra} {
		if !a.IsNumeric() && !isDateTimeType(a.T) && !isDurationType(a.T) {
			return nil, fmt.Errorf("err:XPTY0004: %s is no operand of %s: %s%s", a.T, op, ShortText(a.Lexical()), joinHint(op, a))
		}
	}
	return dateDurationArith(op, la, ra)
}

// besideNothing: err is a text that is no number, and the other operand is empty.
// The result is the empty sequence then, for the text need not be looked at
// (XPath 3.1 §3.5): `discount * price` without a discount is
// no error where the price is "n/a".
func besideNothing(err error, other Object) bool {
	if !strings.Contains(err.Error(), "FORG0001") {
		return false
	}
	_, n, e := atomizeOperand(other)
	return e == nil && n == 0
}

// arithOperand atomizes a value to a single atomic (untyped → double), or nil
// for the empty sequence. More than one item is a type error — XPath 2.0+
// dropped the 1.0 first-item rule ((1,2)+1 must raise XPTY0004) — UNLESS
// ctx.BC10 (XSLT's own [xsl:]version<2.0) is in effect, which restores it:
// see bc10ArithOperand.
func arithOperand(ctx *Context, o Object) (*Atomic, error) {
	if ctx != nil && ctx.BC10 {
		return bc10ArithOperand(o)
	}
	// An atomic value (a cast, an arithmetic result, a variable's value) is
	// its own atomization, without the one-item sequence Atomize builds.
	a, ok := o.(*Atomic)
	if !ok {
		it, n, err := atomizeOperand(o)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, nil
		}
		if n > 1 {
			return nil, fmt.Errorf("err:XPTY0004: arithmetic operand is a sequence of %d items", n)
		}
		a = it.(*Atomic)
	}
	if a.T == XSuntypedAtomic {
		return castToDouble(a, XSdouble)
	}
	// Only untypedAtomic coerces, above; evalArith and unaryArith reject what
	// is no arithmetic operand. XSLT values arrive coerced to their @as type
	// (evalVarDef), and XSLT 1.0 processing takes bc10ArithOperand instead.
	return a, nil
}

// bc10ArithOperand implements the conversion of an arithmetic operand in XPath
// 1.0 compatibility mode (XPath 3.1 §3.5): of several items the first takes
// part (backwards-024's "1 + (6 to 10)" takes 6), and a boolean, string,
// untyped or numeric value becomes an xs:double, NaN if it is no number
// (backwards-023/025/026/027). A date, time or duration stays what it is, so
// that arithmetic with them works as it always does. Nil is the empty sequence.
func bc10ArithOperand(o Object) (*Atomic, error) {
	// The usual operands, without the one-item slice Atomize builds: an
	// atomic value (position(), a literal, an arithmetic result) is its own
	// atomization; a node set of one node atomizes as Atomize's first item
	// does. Anything else takes the general way below.
	switch v := o.(type) {
	case *Atomic:
		return bc10Converted(v), nil
	case NodeSet:
		if a, n, err := atomizeOneNodes(v); err == nil && n < 2 {
			if n == 0 {
				return nil, nil
			}
			return bc10Converted(a), nil
		}
	}
	items, err := Atomize(o)
	if err != nil {
		// Atomization can still fail outright for a map/function item — BC10
		// only relaxes the NUMBER conversion, not that.
		return nil, err
	}
	if len(items) == 0 {
		return nil, nil
	}
	return bc10Converted(items[0]), nil
}

// bc10Converted is one atomized operand of bc10ArithOperand.
func bc10Converted(it Item) *Atomic {
	if a, ok := it.(*Atomic); ok && !a.IsNumeric() && a.T != XSuntypedAtomic && a.T != XSboolean && !isStringType(a.T) {
		return a
	}
	return NewDouble(ToNumber(it))
}

func numericArith(op string, a, b *Atomic) (Object, error) {
	// promote to a common numeric type: double wins over everything, float over
	// the decimal/integer tower (K-NumericAdd-17..21: decimal + float is float).
	switch {
	case a.T == XSdouble || b.T == XSdouble:
		return doubleArith(op, a.Float(), b.Float())
	case a.T == XSfloat || b.T == XSfloat:
		return floatArith(op, a.Float(), b.Float())
	case a.T == XSdecimal || b.T == XSdecimal:
		if r, ok := decimalArithFast(op, a, b); ok {
			return r, nil
		}
		if op == "div" {
			if ma, sa, ok := decOperand(a); ok {
				if mb, sb, ok := decOperand(b); ok {
					if r := quoRat(ma, sa, mb, sb); r != nil {
						return NewDecimal(r), nil
					}
				}
			}
		}
		return decimalArith(op, toRat(a), toRat(b))
	case isIntegerType(a.T) && isIntegerType(b.T):
		if x, ok := a.intFast(); ok {
			if y, ok := b.intFast(); ok {
				if v, ok, err := integerArithFast(op, x, y); ok {
					return v, err
				}
				if op == "div" {
					if r := quoRat(x, 0, y, 0); r != nil {
						return NewDecimal(r), nil
					}
				}
			}
		}
		return integerArith(op, a.bigInt(), b.bigInt())
	default:
		return doubleArith(op, a.Float(), b.Float())
	}
}

func toRat(a *Atomic) *big.Rat {
	if a.T == XSdecimal {
		return a.rat()
	}
	if isIntegerType(a.T) {
		if n, ok := a.intFast(); ok {
			return new(big.Rat).SetInt64(n)
		}
		return new(big.Rat).SetInt(a.i)
	}
	r := new(big.Rat).SetFloat64(a.Float())
	if r == nil {
		return new(big.Rat)
	}
	return r
}

func integerArith(op string, a, b *big.Int) (Object, error) {
	z := new(big.Int)
	switch op {
	case "+":
		return NewIntegerBig(z.Add(a, b)), nil
	case "-":
		return NewIntegerBig(z.Sub(a, b)), nil
	case "*":
		if a.BitLen()+b.BitLen() > maxNumberBits {
			return nil, errNumberTooLong
		}
		return NewIntegerBig(z.Mul(a, b)), nil
	case "idiv":
		if b.Sign() == 0 {
			return nil, fmt.Errorf("err:FOAR0001: integer division by zero")
		}
		return NewIntegerBig(z.Quo(a, b)), nil
	case "mod":
		if b.Sign() == 0 {
			return nil, fmt.Errorf("err:FOAR0001: integer division by zero")
		}
		return NewIntegerBig(z.Rem(a, b)), nil
	case "div":
		if b.Sign() == 0 {
			return nil, fmt.Errorf("err:FOAR0001: division by zero")
		}
		// integer div integer → decimal
		return NewDecimal(new(big.Rat).SetFrac(a, b)), nil
	}
	return nil, fmt.Errorf("bad operator %q", op)
}

// decimalArithFast applies op to two compact decimals (an integer operand
// in int64 counts as one of scale 0) in int64; ok is false for any other
// operand, on overflow, for a quotient that does not terminate and for a
// zero divisor, and decimalArith then does the same in big.Rat.
func decimalArithFast(op string, a, b *Atomic) (Object, bool) {
	ma, sa, ok := decOperand(a)
	if !ok {
		return nil, false
	}
	mb, sb, ok := decOperand(b)
	if !ok {
		return nil, false
	}
	switch op {
	case "+":
		return decAdd(ma, sa, mb, sb)
	case "-":
		if mb == math.MinInt64 {
			return nil, false
		}
		return decAdd(ma, sa, -mb, sb)
	case "*":
		return decMul(ma, sa, mb, sb)
	case "div":
		return decDiv(ma, sa, mb, sb)
	case "idiv":
		return decIdiv(ma, sa, mb, sb)
	case "mod":
		return decMod(ma, sa, mb, sb)
	}
	return nil, false
}

// decOperand reads a decimal or integer operand as a compact decimal.
func decOperand(a *Atomic) (m int64, s int, ok bool) {
	if a.T == XSdecimal {
		return a.decFast()
	}
	if n, ok := a.intFast(); ok {
		return n, 0, true
	}
	return 0, 0, false
}

func decimalArith(op string, a, b *big.Rat) (Object, error) {
	if ratBits(a)+ratBits(b) > maxNumberBits/16 {
		return nil, errNumberTooLong // (the sum or quotient of two fractions is as long as the product)
	}
	z := new(big.Rat)
	switch op {
	case "+":
		return NewDecimal(z.Add(a, b)), nil
	case "-":
		return NewDecimal(z.Sub(a, b)), nil
	case "*":
		return NewDecimal(z.Mul(a, b)), nil
	case "div":
		if b.Sign() == 0 {
			return nil, fmt.Errorf("err:FOAR0001: division by zero")
		}
		return NewDecimal(z.Quo(a, b)), nil
	case "idiv":
		if b.Sign() == 0 {
			return nil, fmt.Errorf("err:FOAR0001: integer division by zero")
		}
		q := new(big.Rat).Quo(a, b)
		return NewIntegerBig(new(big.Int).Quo(q.Num(), q.Denom())), nil
	case "mod":
		// Exact: a - b * trunc(a div b), so 4.5 mod 1.2 is precisely 0.9
		// rather than float64's 0.8999999999999999 (K-NumericMod-19).
		if b.Sign() == 0 {
			return nil, fmt.Errorf("err:FOAR0001: division by zero")
		}
		q := new(big.Rat).Quo(a, b)
		t := new(big.Rat).SetInt(new(big.Int).Quo(q.Num(), q.Denom()))
		return NewDecimal(z.Sub(a, t.Mul(t, b))), nil
	}
	return nil, fmt.Errorf("bad operator %q", op)
}

// floatArith promotes both operands to single precision, evaluates, and types
// the result xs:float — NewFloat rounds it back to binary32 (idiv stays
// integer, and the error cases are shared with doubleArith).
func floatArith(op string, a, b float64) (Object, error) {
	r, err := doubleArith(op, float64(float32(a)), float64(float32(b)))
	if err != nil {
		return nil, err
	}
	if at, ok := r.(*Atomic); ok && at.T == XSdouble {
		return NewFloat(at.f), nil
	}
	return r, nil
}

func doubleArith(op string, a, b float64) (Object, error) {
	switch op {
	case "+":
		return NewDouble(a + b), nil
	case "-":
		return NewDouble(a - b), nil
	case "*":
		return NewDouble(a * b), nil
	case "div":
		return NewDouble(a / b), nil
	case "idiv":
		if b == 0 {
			return nil, fmt.Errorf("err:FOAR0001: integer division by zero")
		}
		if math.IsNaN(a) || math.IsNaN(b) || math.IsInf(a, 0) {
			return nil, fmt.Errorf("err:FOAR0002: idiv with NaN or INF operand")
		}
		q := math.Trunc(a / b)
		if math.IsInf(q, 0) {
			return nil, fmt.Errorf("err:FOAR0002: idiv overflow")
		}
		if math.Abs(q) >= 1<<62 {
			// A quotient beyond int64 is still an xs:integer
			// (cbcl-numeric-idivide-008: 1e38 idiv 1e-37 has 75 digits).
			bi, _ := new(big.Float).SetFloat64(q).Int(nil)
			return NewIntegerBig(bi), nil
		}
		return NewInteger(int64(q)), nil
	case "mod":
		return NewDouble(math.Mod(a, b)), nil
	}
	return nil, fmt.Errorf("bad operator %q", op)
}

// dateDurationArith handles date/time ± duration and date − date etc.
func dateDurationArith(op string, a, b *Atomic) (Object, error) {
	switch {
	case isDateTimeType(a.T) && isDurationType(b.T):
		if (op != "+" && op != "-") || !dateDurationPairOK(a.T, b.T) {
			return nil, fmt.Errorf("err:XPTY0004: cannot %s %s and %s", op, a.T, b.T)
		}
		return addDurationToDate(a, b, op == "-")
	case isDurationType(a.T) && isDateTimeType(b.T) && op == "+":
		if !dateDurationPairOK(b.T, a.T) {
			return nil, fmt.Errorf("err:XPTY0004: cannot %s %s and %s", op, a.T, b.T)
		}
		return addDurationToDate(b, a, false)
	case isDateTimeType(a.T) && isDateTimeType(b.T) && op == "-":
		// difference → dayTimeDuration (seconds); only date−date,
		// dateTime−dateTime and time−time are defined.
		if pa := dtPrim(a.T); pa != dtPrim(b.T) || (pa != XSdate && pa != XSdateTime && pa != XStime) {
			return nil, fmt.Errorf("err:XPTY0004: cannot subtract %s from %s", b.T, a.T)
		}
		// Not time.Sub: a time.Duration saturates at ±292 years, which
		// truncates 0001-01-01 − 2005-07-06 (op-subtract-dates-yielding-DTD-8).
		secs := addSecs(float64(a.tmv().Unix()-b.tmv().Unix()), joinSecs(0, int64(a.tmv().Nanosecond()-b.tmv().Nanosecond())))
		return NewDuration(XSdayTimeDuration, Duration{Secs: secs}), nil
	case isDurationType(a.T) && isDurationType(b.T):
		// +/-/div require the SAME duration subtype: yearMonth with yearMonth
		// or dayTime with dayTime (never mixed, never plain xs:duration —
		// K-DayTimeDurationSubtract-4..6, K-YearMonthDurationSubtract-4..6,
		// K-DayTimeDurationDivide-11/13/16).
		ym := a.T == XSyearMonthDuration && b.T == XSyearMonthDuration
		dt := a.T == XSdayTimeDuration && b.T == XSdayTimeDuration
		if !ym && !dt {
			return nil, fmt.Errorf("err:XPTY0004: cannot %s %s and %s", op, a.T, b.T)
		}
		switch op {
		case "+":
			return durationResult(a.T, float64(a.durv().Months)+float64(b.durv().Months), addSecs(a.durv().Secs, b.durv().Secs))
		case "-":
			return durationResult(a.T, float64(a.durv().Months)-float64(b.durv().Months), addSecs(a.durv().Secs, -b.durv().Secs))
		case "div":
			// duration div duration → xs:decimal ratio (same duration subtype),
			// computed EXACTLY: a float64 quotient rounded back to a decimal
			// misses the 16th digit (op-divide-dayTimeDuration-by-dTD-1).
			ma, mb := float64(a.durv().Months), float64(b.durv().Months)
			if dt {
				ma, mb = a.durv().Secs, b.durv().Secs
			}
			if mb != 0 && math.Abs(ma) < 1<<53 && math.Abs(mb) < 1<<53 && ma == math.Trunc(ma) && mb == math.Trunc(mb) {
				if q, ok := intDivFast(int64(ma), int64(mb)); ok {
					return q, nil
				}
			}
			var num, den *big.Rat
			if ym {
				num, den = new(big.Rat).SetInt64(int64(a.durv().Months)), new(big.Rat).SetInt64(int64(b.durv().Months))
			} else {
				num, den = secondsRat(a.durv().Secs), secondsRat(b.durv().Secs)
			}
			if num == nil || den == nil {
				return nil, fmt.Errorf("err:FOAR0002: duration division overflow")
			}
			if den.Sign() == 0 {
				return nil, fmt.Errorf("err:FOAR0001: division by zero-length duration")
			}
			return NewDecimal(new(big.Rat).Quo(num, den)), nil
		}
	case a.T == XSduration || b.T == XSduration:
		// Plain xs:duration takes part in no arithmetic at all
		// (K-DayTimeDurationDivide-7: xs:duration("P1Y3M") div 3).
		return nil, fmt.Errorf("err:XPTY0004: xs:duration is not an arithmetic operand")
	case isDurationType(a.T) && b.IsNumeric() && (op == "*" || op == "div"):
		f := b.Float()
		if op == "div" {
			if f == 0 {
				return nil, fmt.Errorf("err:FODT0002: division of a duration by zero")
			}
			if math.IsNaN(f) {
				return nil, fmt.Errorf("err:FOCA0005: division of a duration by NaN")
			}
			if math.IsInf(f, 0) {
				// Division by ±INF is the zero duration
				// (K-DayTimeDurationDivide-2/3, K-YearMonthDurationDivide-2/3).
				return NewDuration(a.T, Duration{}), nil
			}
			return scaleDuration(a, f, true)
		}
		return scaleDuration(a, f, false)
	case a.IsNumeric() && isDurationType(b.T) && op == "*":
		// number * duration (multiplication is commutative).
		return scaleDuration(b, a.Float(), false)
	}
	return nil, fmt.Errorf("err:XPTY0004: there is no operation %s %s %s", a.T, op, b.T)
}

// scaleDuration multiplies a duration by a factor. A month count is rounded
// with fn:round semantics — half toward +∞: P1M * -3.5 = -P3M, P5M div 2 =
// P3M (op-multiply-yearMonthDuration-1/20, op-divide-yearMonthDuration-17) —
// and seconds are normalized to whole nanoseconds so 3.1 * 3 equals 9.3
// (K-DayTimeDurationMultiply-1/2). A NaN factor is FOCA0005
// (cbcl-multiply-yearMonthDuration-006).
//
// divide selects division by f instead of multiplication: dividing directly
// (rather than by the reciprocal) keeps P5M div 10 exactly 0.5 months. The
// scaled value is forced through an explicit float64 conversion before the
// +0.5 so the compiler cannot fuse it into an FMA — on arm64 the fused
// -0.1*5+0.5 is -2.8e-17, which floors to -1 instead of 0
// (op-divide-yearMonthDuration-17: P5M div -10 is P0M).
func scaleDuration(d *Atomic, f float64, divide bool) (Object, error) {
	if math.IsNaN(f) {
		return nil, fmt.Errorf("err:FOCA0005: duration multiplied by NaN")
	}
	if math.IsInf(f, 0) {
		return nil, fmt.Errorf("err:FODT0002: duration arithmetic overflow")
	}
	var mf, sf float64
	if divide {
		mf, sf = float64(d.durv().Months)/f, d.durv().Secs/f
	} else {
		mf, sf = float64(d.durv().Months)*f, d.durv().Secs*f
	}
	return durationResult(d.T, math.Floor(float64(mf)+0.5), sf)
}

// durationResult is the duration of so many months and seconds, or FODT0002
// when it is beyond what the engine can represent and write (F&O 3.1 §9.7.1).
func durationResult(t AtomType, months, secs float64) (Object, error) {
	if math.Abs(months) > min(1e15, math.MaxInt) || math.Abs(secs) >= 1<<63 {
		return nil, fmt.Errorf("err:FODT0002: duration arithmetic overflow")
	}
	if months == 0 {
		months = 0 // never -0
	}
	return NewDuration(t, Duration{Months: int(months), Secs: normSecs(secs)}), nil
}

// secondsRat is a number of seconds as the decimal it stands for: PT0.3S is
// three tenths, which its double is not. Nil when there are too many for a
// double to hold every whole second.
func secondsRat(s float64) *big.Rat {
	if math.Abs(s) > 1<<53 {
		return nil
	}
	r, _ := new(big.Rat).SetString(strconv.FormatFloat(s, 'f', -1, 64))
	return r
}

// dateDurationPairOK reports whether date/time type dt may be combined with
// duration type dur under the F&O operator table: xs:date and xs:dateTime take
// both subtypes, xs:time only xs:dayTimeDuration (K-TimeSubtractDTD-2/3/5),
// the Gregorian types and plain xs:duration take part in no arithmetic.
func dateDurationPairOK(dt, dur AtomType) bool {
	switch dtPrim(dt) {
	case XSdate, XSdateTime:
		return dur == XSyearMonthDuration || dur == XSdayTimeDuration
	case XStime:
		return dur == XSdayTimeDuration
	}
	return false
}

func addDurationToDate(d *Atomic, dur *Atomic, subtract bool) (Object, error) {
	months := dur.durv().Months
	secs := dur.durv().Secs
	if subtract {
		months, secs = -months, -secs
	}
	tm := d.tmv()
	// F&O 3.1 §9.1.1: FODT0001 for a result beyond the years the engine has
	// (the nine digits of buildTime). The bounds here keep the arithmetic
	// from wrapping before that is asked.
	if int64(months) > 1e11 || int64(months) < -1e11 || math.Abs(secs) > 1e17 {
		return nil, fmt.Errorf("err:FODT0001: date/time arithmetic overflow")
	}
	if months != 0 {
		// XML Schema Appendix E: the day is clamped to the length of the
		// target month rather than overflowing into the next one
		// (2000-02-29 − P1Y = 1999-02-28, op-subtract-yearMonthDuration-
		// from-date-2/3), which Go's AddDate would not do.
		y, m, day := tm.Date()
		total := int64(m) - 1 + int64(months)
		y += int(total / 12)
		mo := int(total % 12)
		if mo < 0 {
			mo += 12
			y--
		}
		if dim := daysInMonth(y, mo+1); day > dim {
			day = dim
		}
		tm = time.Date(y, time.Month(mo+1), day, tm.Hour(), tm.Minute(), tm.Second(), tm.Nanosecond(), tm.Location())
	}
	if secs != 0 {
		// Not one time.Add: a time.Duration ends at 292 years. The zones have
		// fixed offsets, so a day is 24 hours.
		whole, ns, _ := splitSecs(secs)
		if secs < 0 {
			whole, ns = -whole, -ns
		}
		if d.T == XStime { // only the clock counts
			whole %= 86400
		}
		if days := whole / 86400; days > 1e5 || days < -1e5 {
			tm, whole = time.Unix(tm.Unix()+whole, int64(tm.Nanosecond())).In(tm.Location()), 0
		}
		tm = tm.Add(time.Duration(whole)*time.Second + time.Duration(ns))
	}
	if y := tm.Year(); y > 999999999 || y < -999999999 {
		return nil, fmt.Errorf("err:FODT0001: date/time arithmetic overflow")
	}
	switch d.T {
	case XStime:
		// xs:time arithmetic wraps modulo 24h: only the clock survives, on
		// the fixed reference date every xs:time carries (so eq/lt work —
		// K-TimeSubtractDTD-1).
		tm = time.Date(1972, 12, 31, tm.Hour(), tm.Minute(), tm.Second(), tm.Nanosecond(), tm.Location())
	case XSdate:
		// xs:date + dayTimeDuration keeps only the date part.
		y, m, day := tm.Date()
		tm = time.Date(y, m, day, 0, 0, 0, 0, tm.Location())
	}
	// op:add-*-to-dateTime returns an xs:dateTime, also for an
	// xs:dateTimeStamp operand (such as fn:current-dateTime()).
	return NewDateTime(dtPrim(d.T), tm, d.hasTZ), nil
}

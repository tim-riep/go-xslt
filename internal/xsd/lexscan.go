package xsd

// Hand-written recognizers for the three lexical regexps an instance's
// values pass through most often (every integer, decimal and ID/IDREF value).
// Each accepts exactly the language of the regexp it stands for —
// lexscan_test.go checks them against it as the oracle — and costs a byte
// loop instead of a regexp machine run.

// isIntegerLex reports whether v matches reInteger, ^[+-]?[0-9]+$.
func isIntegerLex(v string) bool {
	_, ok, _ := integerLex(v)
	return ok
}

// integerLex is isIntegerLex (ok) plus, for a value of at most 18 digits
// (short), the value itself as strconv.ParseInt would parse it — such a
// value always fits int64, so the range check needs no call. n is
// meaningless when short is false.
func integerLex(v string) (n int64, ok, short bool) {
	i := 0
	neg := false
	if i < len(v) && (v[i] == '+' || v[i] == '-') {
		neg = v[i] == '-'
		i++
	}
	if i == len(v) {
		return 0, false, false
	}
	short = len(v)-i <= 18
	for ; i < len(v); i++ {
		c := v[i] - '0'
		if c > 9 {
			return 0, false, false
		}
		n = n*10 + int64(c)
	}
	if neg {
		n = -n
	}
	return n, true, short
}

// isDecimalLex reports whether v matches reDecimal,
// ^[+-]?([0-9]+\.?[0-9]*|\.[0-9]+)$: digits with an optional point and
// optional fraction digits, or a point followed by at least one digit.
func isDecimalLex(v string) bool {
	i := 0
	if i < len(v) && (v[i] == '+' || v[i] == '-') {
		i++
	}
	intDigits := 0
	for i < len(v) && v[i] >= '0' && v[i] <= '9' {
		i++
		intDigits++
	}
	fracDigits := 0
	if i < len(v) && v[i] == '.' {
		i++
		for i < len(v) && v[i] >= '0' && v[i] <= '9' {
			i++
			fracDigits++
		}
	}
	return i == len(v) && (intDigits > 0 || fracDigits > 0)
}

// isDoubleLex reports whether v, which is not one of INF, +INF, -INF and NaN, is
// in the lexical space of xs:double: a decimal, perhaps with an exponent.
func isDoubleLex(v string) bool {
	for i := 0; i < len(v); i++ {
		if v[i] == 'e' || v[i] == 'E' {
			return isDecimalLex(v[:i]) && isIntegerLex(v[i+1:])
		}
	}
	return isDecimalLex(v)
}

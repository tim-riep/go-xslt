package xsd

import (
	"math"
	"strconv"

	"github.com/tim-riep/go-xslt/internal/xpath"
)

// lexicalCompare compares two values of one primitive type from their lexical
// forms, for the shapes nearly every value has: decimals and integers of at
// most 18 digits, doubles, and dates and dateTimes with a four-digit year and
// both without a timezone or both in "Z". ok is false for everything else,
// and for a value that is not of the type: the caller then casts both. Where
// it answers, it is the answer of xpath.CompareAtomic for the two casts
// (TestLexicalCompareMatchesCast).
func lexicalCompare(a, b string, prim xpath.AtomType) (c int, ok bool) {
	switch prim {
	case xpath.XSdecimal:
	case xpath.XSdouble:
		x, ok1 := plainDouble(a)
		y, ok2 := plainDouble(b)
		if !ok1 || !ok2 {
			return 0, false
		}
		return order(x < y, x > y), true
	case xpath.XSdate, xpath.XSdateTime:
		// Fields of fixed width from the year down, so the order of the
		// characters is the order in time; 24:00:00 is the one time that has
		// two ways of being written.
		if len(a) != len(b) || !plainDate(a, prim) || !plainDate(b, prim) {
			return 0, false
		}
		return order(a < b, a > b), true
	default:
		if !isIntegerLike(prim) {
			return 0, false
		}
		x, ok1, short1 := integerLex(a)
		y, ok2, short2 := integerLex(b)
		if !ok1 || !ok2 || !short1 || !short2 {
			return 0, false
		}
		return order(x < y, x > y), true
	}
	x, sx, ok1 := shortDecimal(a)
	y, sy, ok2 := shortDecimal(b)
	if !ok1 || !ok2 {
		return 0, false
	}
	for ; sx < sy; sx++ {
		if x > math.MaxInt64/10 || x < math.MinInt64/10 {
			return 0, false
		}
		x *= 10
	}
	for ; sy < sx; sy++ {
		if y > math.MaxInt64/10 || y < math.MinInt64/10 {
			return 0, false
		}
		y *= 10
	}
	return order(x < y, x > y), true
}

func order(less, greater bool) int {
	switch {
	case less:
		return -1
	case greater:
		return 1
	}
	return 0
}

func plainDate(v string, prim xpath.AtomType) bool {
	handled, valid := dateLexicalFast(prim, v)
	return handled && valid && !(len(v) > 13 && v[11] == '2' && v[12] == '4')
}

// plainDouble is the value of a double written with digits; INF, NaN and what
// overflows are left to the cast.
func plainDouble(v string) (float64, bool) {
	for i := 0; i < len(v); i++ {
		switch c := v[i]; {
		case c >= '0' && c <= '9', c == '.', c == '-', c == '+', c == 'e', c == 'E':
		default:
			return 0, false
		}
	}
	f, err := strconv.ParseFloat(v, 64)
	return f, err == nil
}

// shortDecimal is the value of a decimal of at most 18 digits, m / 10^scale.
func shortDecimal(v string) (m int64, scale int, ok bool) {
	if len(v) > 20 || !isDecimalLex(v) {
		return 0, 0, false
	}
	digits, point := 0, -1
	for i := 0; i < len(v); i++ {
		switch c := v[i]; c {
		case '+', '-':
		case '.':
			point = digits
		default:
			m = m*10 + int64(c-'0')
			digits++
		}
	}
	if digits > 18 {
		return 0, 0, false
	}
	if v[0] == '-' {
		m = -m
	}
	if point >= 0 {
		scale = digits - point
	}
	return m, scale, true
}

// appendDecimal appends m / 10^scale in the canonical form of xs:decimal as
// XPath writes it: without a point for an integer, without needless zeros.
func appendDecimal(dst []byte, m int64, scale int) []byte {
	for scale > 0 && m%10 == 0 {
		m /= 10
		scale--
	}
	if m < 0 {
		dst = append(dst, '-')
		m = -m
	}
	at := len(dst)
	dst = strconv.AppendInt(dst, m, 10)
	if scale == 0 {
		return dst
	}
	for len(dst)-at <= scale {
		dst = append(dst, 0)
		copy(dst[at+1:], dst[at:])
		dst[at] = '0'
	}
	dst = append(dst, 0)
	point := len(dst) - 1 - scale
	copy(dst[point+1:], dst[point:])
	dst[point] = '.'
	return dst
}

// lexicallyOut reports, without making an error of it, that v is no value of
// an atomic type of primitive prim: true only where checkPrimitiveLexical
// refuses v (TestLexicallyOutIsRefused). A union asks it of each member.
func lexicallyOut(prim xpath.AtomType, v string) bool {
	switch {
	case prim == xpath.XSdecimal:
		return !isDecimalLex(v)
	case prim == xpath.XSboolean:
		return !isBooleanLex(v) && (len(v) == 0 || !isXMLSpace(v[0]) && !isXMLSpace(v[len(v)-1]))
	case isIntegerLike(prim):
		n, ok, short := integerLex(v)
		return !ok || short && !integerInRange(n, prim)
	case isDateLike(prim):
		// Every one begins with a digit or a hyphen.
		if len(v) == 0 || (v[0] < '0' || v[0] > '9') && v[0] != '-' && !isXMLSpace(v[0]) {
			return true
		}
		handled, valid := dateLexicalFast(prim, v)
		return handled && !valid
	}
	return false
}

func isBooleanLex(v string) bool { return v == "true" || v == "false" || v == "1" || v == "0" }

package xpath

import (
	"math"
	"strconv"
	"strings"
)

// A duration keeps its seconds as a float64. The decimal such a value stands
// for is the shortest one that reads back as it: 34559999.999, the seconds of
// P399DT23H59M59.999S, is no whole number of nanoseconds away from that, but
// multiplying the double by 1e9 gives …998999996. The functions here take the
// seconds apart and put them together without that noise.

// exactSecs is the bound below which neighboring doubles are less than a
// nanosecond apart, so rounding to nanoseconds finds the decimal by itself.
const exactSecs = 1 << 22

// splitSecs gives the whole seconds and the nanoseconds of |s|. A value beyond
// int64 is not taken apart (ok false).
func splitSecs(s float64) (whole, ns int64, ok bool) {
	s = math.Abs(s)
	if s >= 1<<62 {
		return 0, 0, false
	}
	whole = int64(s)
	if float64(whole) == s {
		return whole, 0, true
	}
	if s < exactSecs {
		n := int64(math.Round(s * 1e9))
		return n / 1e9, n % 1e9, true
	}
	if s >= 1<<43 {
		// Neighboring doubles are more than a millisecond apart: the shortest
		// decimal may leave out digits the value has (date-073: .125 as .12),
		// the nearest millisecond reads back as the value too.
		ms := int64(math.Round((s - float64(whole)) * 1000))
		return whole + ms/1000, ms % 1000 * 1e6, true
	}
	var buf [40]byte
	text := string(strconv.AppendFloat(buf[:0], s, 'f', -1, 64))
	frac := text[strings.IndexByte(text, '.')+1:]
	digit := func(i int) int64 {
		if i < len(frac) {
			return int64(frac[i] - '0')
		}
		return 0
	}
	for i := 0; i < 9; i++ {
		ns = ns*10 + digit(i)
	}
	if digit(9) >= 5 {
		ns++
	}
	if ns == 1e9 {
		whole, ns = whole+1, 0
	}
	return whole, ns, true
}

// joinSecs is the double nearest to so many seconds and nanoseconds, which
// have the same sign.
func joinSecs(whole, ns int64) float64 {
	if ns == 0 {
		return float64(whole)
	}
	if whole > -exactSecs && whole < exactSecs {
		return float64(whole*1e9+ns) / 1e9
	}
	return float64(whole) + float64(ns)/1e9
}

// normSecs rounds a number of seconds to whole nanoseconds: 3.1 * 3 is 9.3.
func normSecs(s float64) float64 {
	whole, ns, ok := splitSecs(s)
	if !ok || ns == 0 && float64(whole) == math.Abs(s) {
		return s
	}
	if s < 0 {
		return 0 - joinSecs(whole, ns) // never -0
	}
	return joinSecs(whole, ns)
}

// addSecs is the sum of two numbers of seconds, added as the decimals they
// stand for.
func addSecs(a, b float64) float64 {
	if a == math.Trunc(a) && b == math.Trunc(b) {
		return a + b
	}
	aw, an, okA := splitSecs(a)
	bw, bn, okB := splitSecs(b)
	if !okA || !okB {
		return a + b
	}
	if a < 0 {
		aw, an = -aw, -an
	}
	if b < 0 {
		bw, bn = -bw, -bn
	}
	w, n := aw+bw, an+bn // no overflow: both below 2^62
	w, n = w+n/1e9, n%1e9
	if w > 0 && n < 0 {
		w, n = w-1, n+1e9
	} else if w < 0 && n > 0 {
		w, n = w+1, n-1e9
	}
	return joinSecs(w, n)
}

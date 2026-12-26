package xpath

// CompareDurations is the order relation of xs:duration (XSD 1.1 Part 2
// §3.3.6.1, XSD 1.0 Part 2 §3.2.6.2): x < y only if it holds for the two added
// to each of 1696-09-01, 1697-02-01, 1903-03-01 and 1903-07-01 (T00:00:00Z),
// since a month is no fixed number of days. ok is false when they disagree:
// P1M and P30D are incomparable. XPath orders no such values (CompareAtomic);
// the bounds of a schema type do.
func CompareDurations(a, b *Atomic) (c int, ok bool) {
	x, y := a.durv(), b.durv()
	for i, from := range [4]int{1696*12 + 8, 1697*12 + 1, 1903*12 + 2, 1903*12 + 6} {
		// (Every one is the first of a month, so adding months moves to the
		// first of another.)
		secs := x.Secs - y.Secs
		if x.Months != y.Months {
			secs += float64(firstOfMonth(from+x.Months)-firstOfMonth(from+y.Months)) * 86400
		}
		now := 0
		switch {
		case secs < 0:
			now = -1
		case secs > 0:
			now = 1
		}
		if i > 0 && now != c {
			return 0, false
		}
		c = now
	}
	return c, true
}

// firstOfMonth numbers the first day of the month m months after January of
// the year 0 (proleptic Gregorian calendar).
func firstOfMonth(m int) int {
	y, mo := m/12, m%12
	if mo < 0 {
		y, mo = y-1, mo+12
	}
	// Years begin in March here, which puts the leap day at their end.
	mo -= 2
	if mo < 0 {
		y, mo = y-1, mo+12
	}
	return y*365 + floorDiv(y, 4) - floorDiv(y, 100) + floorDiv(y, 400) + (153*mo+2)/5
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b < 0 {
		q--
	}
	return q
}

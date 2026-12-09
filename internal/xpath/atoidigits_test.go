package xpath

import (
	"strconv"
	"testing"
)

// atoiDigits must give strconv.Atoi's value for every string the date/time
// matchers hand buildTime, and Atoi's value-or-zero for anything else.
func TestAtoiDigitsMatchesAtoi(t *testing.T) {
	for _, s := range []string{"", "0", "7", "00", "07", "59", "1972", "-0001", "+2024", "000000000", "999999999",
		"123456789012345678", "1234567890123456789", "-123456789012345678", "9223372036854775807", "9223372036854775808",
		"-", "+", "1a", "a1", " 1", "1 ", "٣", "1.5", "0x10", "00000000000000000001"} {
		want, _ := strconv.Atoi(s)
		if got := atoiDigits(s); got != want {
			t.Errorf("%q: %d, want %d", s, got, want)
		}
	}
	// parseSecFraction's nanoseconds: the first nine fraction digits.
	for _, c := range []struct {
		ss      string
		sec, ns int
	}{{"00", 0, 0}, {"59", 59, 0}, {"07.5", 7, 500000000}, {"07.110", 7, 110000000}, {"00.000000001", 0, 1},
		{"00.0000000019", 0, 1}, {"12.123456789123", 12, 123456789}, {"60", 60, 0}} {
		sec, ns := parseSecFraction(c.ss)
		if sec != c.sec || ns != c.ns {
			t.Errorf("%q: %d %d, want %d %d", c.ss, sec, ns, c.sec, c.ns)
		}
	}
}

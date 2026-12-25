package xsd

import (
	"strconv"
	"strings"
	"testing"
)

// TestIntegerLexMatchesParseInt checks integerLex against the isIntegerLex
// shape plus strconv.ParseInt it stands in for.
func TestIntegerLexMatchesParseInt(t *testing.T) {
	cases := []string{"", "+", "-", "0", "-0", "+0", "9", "-9", "+42", "007", "1.5", "1e3", " 1", "1 ", "a", "-a", "12a",
		"999999999999999999", "-999999999999999999", "1000000000000000000", "-1000000000000000000",
		"9223372036854775807", "9223372036854775808", "-9223372036854775808", "-9223372036854775809",
		"123456789012345678901234567890", "+000000000000000000000001", "٣"}
	for _, v := range cases {
		n, ok, short := integerLex(v)
		// The lexical verdict: an optional sign and at least one ASCII digit.
		wantOK := false
		if i := 0; len(v) > 0 {
			if v[0] == '+' || v[0] == '-' {
				i = 1
			}
			wantOK = i < len(v)
			for ; i < len(v) && wantOK; i++ {
				wantOK = v[i] >= '0' && v[i] <= '9'
			}
		}
		if ok != wantOK {
			t.Errorf("integerLex(%q) ok = %v, want %v", v, ok, wantOK)
		}
		if !ok {
			continue
		}
		digits := len(v)
		if v[0] == '+' || v[0] == '-' {
			digits--
		}
		if short != (digits <= 18) {
			t.Errorf("integerLex(%q) short = %v for %d digits", v, short, digits)
		}
		if short {
			want, err := strconv.ParseInt(v, 10, 64)
			if err != nil || want != n {
				t.Errorf("integerLex(%q) = %d, ParseInt %d, %v", v, n, want, err)
			}
		}
	}
}

func TestNonWSText(t *testing.T) {
	for _, s := range []string{"", " ", "\t\n\v\f\r ", "a", " a", "a ", " ", "\u0085", "x ", " x", "customer 1", "\t\t\tb"} {
		if got, want := nonWSText(s), strings.Trim(s, " \t\r\n") != ""; got != want {
			t.Errorf("nonWSText(%q) = %v, want %v", s, got, want)
		}
	}
}

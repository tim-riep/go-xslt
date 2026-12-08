package xpath

import (
	"strings"
	"testing"
	"unicode"
)

// The strings the three format fast paths are checked on: ASCII, every
// kind of space, non-ASCII letters, mixed case, separators, invalid UTF-8.
var formatFastInputs = []string{
	"", "M", "MNn,*-3", "D01", "Y0001", "H01:m01", " M N n ", "\tD01\n", "M N", "M\u0085N", "M　N", "Mé,2-2",
	"April", "april", "APRIL", "Ap-ril", "ap ril", "Ap Ril", "a-B c", "-a", " ", "é", "É", "été", "Été", "ÉTÉ", "straße", "Straße",
	"Décembre", "décembre", "ǅ", "ǆ", "123", "1st", "\xff", "a\xffb", "A\xffB", "�", "A�b", "Wednesday", "Wed", "x\xe2\x82",
}

// TestStripMarkerSpaceMatchesMap pins stripMarkerSpace to the strings.Map it
// stands in for.
func TestStripMarkerSpaceMatchesMap(t *testing.T) {
	for _, s := range formatFastInputs {
		want := strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) {
				return -1
			}
			return r
		}, s)
		if got := stripMarkerSpace(s); got != want {
			t.Errorf("stripMarkerSpace(%q) = %q, want %q", s, got, want)
		}
	}
}

// TestRunePrefixMatchesRunes pins runePrefix to string([]rune(s)[:n]) at
// every n.
func TestRunePrefixMatchesRunes(t *testing.T) {
	for _, s := range formatFastInputs {
		rs := []rune(s)
		for n := 0; n <= len(rs); n++ {
			if got, want := runePrefix(s, n), string(rs[:n]); got != want {
				t.Errorf("runePrefix(%q, %d) = %q, want %q", s, n, got, want)
			}
		}
	}
}

// titleCaseWordsBuilt is titleCaseWords without its fast path: the builder
// walk as it was.
func titleCaseWordsBuilt(s string) string {
	var b strings.Builder
	upNext := true
	for _, r := range s {
		switch {
		case r == ' ' || r == '-':
			upNext = true
			b.WriteRune(r)
		case upNext:
			r = unicode.ToUpper(r)
			b.WriteRune(r)
			upNext = false
		default:
			if r >= 'A' && r <= 'Z' {
				r += 32
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

// TestTitleCaseWordsMatchesBuilt pins titleCaseWords (with titleCaseAlready
// in front) to the builder walk, and titleCaseAlready to "the walk changes
// nothing".
func TestTitleCaseWordsMatchesBuilt(t *testing.T) {
	for _, s := range formatFastInputs {
		want := titleCaseWordsBuilt(s)
		if got := titleCaseWords(s); got != want {
			t.Errorf("titleCaseWords(%q) = %q, want %q", s, got, want)
		}
		if got := titleCaseAlready(s); got != (want == s) {
			t.Errorf("titleCaseAlready(%q) = %v, but the walk gives %q", s, got, want)
		}
	}
}

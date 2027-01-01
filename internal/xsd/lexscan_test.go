package xsd

import (
	"math/rand"
	"regexp"
	"testing"
	"unicode/utf8"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// The definitions of the lexical spaces the scanners read.
var (
	reLanguage = regexp.MustCompile(`^[A-Za-z]{1,8}(-[A-Za-z0-9]{1,8})*$`)
	reNCName   = regexp.MustCompile(`^[` + xpath.NCNameStartClass + `][` + xpath.NCNameCharClass + `]*$`)
	reName     = regexp.MustCompile(`^[` + xpath.NameStartClass + `][` + xpath.NameCharClass + `]*$`)
	reNmtoken  = regexp.MustCompile(`^[` + xpath.NameCharClass + `]+$`)
	reInteger  = regexp.MustCompile(`^[+-]?[0-9]+$`)
	reDecimal  = regexp.MustCompile(`^[+-]?([0-9]+\.?[0-9]*|\.[0-9]+)$`)
	reDouble   = regexp.MustCompile(`^[+-]?([0-9]+\.?[0-9]*|\.[0-9]+)([eE][+-]?[0-9]+)?$`)
)

// TestLexScannersMatchRegexps holds the hand-written recognizers in
// lexscan.go to the regexps they replace: every string over an alphabet that
// exercises each branch (signs, digits, points, name characters, a few
// non-ASCII and invalid bytes) up to length 4 exhaustively, then random longer
// ones.
func TestLexScannersMatchRegexps(t *testing.T) {
	alphabet := []string{"", "+", "-", "0", "7", "9", ".", "a", "Z", "_", ":", " ", "\n", "e", "·", "é", "̀", "\xff", "x1"}
	check := func(v string) {
		t.Helper()
		if got, want := isIntegerLex(v), reInteger.MatchString(v); got != want {
			t.Errorf("isIntegerLex(%q) = %v, regexp says %v", v, got, want)
		}
		if got, want := isDecimalLex(v), reDecimal.MatchString(v); got != want {
			t.Errorf("isDecimalLex(%q) = %v, regexp says %v", v, got, want)
		}
		if got, want := isDoubleLex(v), reDouble.MatchString(v); got != want {
			t.Errorf("isDoubleLex(%q) = %v, regexp says %v", v, got, want)
		}
		if got, want := xpath.IsLanguage(v), reLanguage.MatchString(v); got != want {
			t.Errorf("IsLanguage(%q) = %v, regexp says %v", v, got, want)
		}
		if !utf8.ValidString(v) {
			// (A regexp reads an octet that is no character as U+FFFD, which is
			// a name character.)
			if xmltree.IsNCName(v) || xmltree.IsName(v) || xmltree.IsNmtoken(v) {
				t.Errorf("%q is taken for a name", v)
			}
			return
		}
		if got, want := xmltree.IsNCName(v), reNCName.MatchString(v); got != want {
			t.Errorf("IsNCName(%q) = %v, regexp says %v", v, got, want)
		}
		if got, want := xmltree.IsName(v), reName.MatchString(v); got != want {
			t.Errorf("IsName(%q) = %v, regexp says %v", v, got, want)
		}
		if got, want := xmltree.IsNmtoken(v), reNmtoken.MatchString(v); got != want {
			t.Errorf("IsNmtoken(%q) = %v, regexp says %v", v, got, want)
		}
	}
	var gen func(prefix string, n int)
	gen = func(prefix string, n int) {
		check(prefix)
		if n == 0 {
			return
		}
		for _, a := range alphabet[1:] {
			gen(prefix+a, n-1)
		}
	}
	gen("", 4)
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 200000; i++ {
		n := rng.Intn(12)
		s := ""
		for j := 0; j < n; j++ {
			s += alphabet[1+rng.Intn(len(alphabet)-1)]
		}
		check(s)
	}
}

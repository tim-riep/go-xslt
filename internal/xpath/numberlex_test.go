package xpath

import (
	"fmt"
	"math"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestNumbersAreXSDs: a string is a number only in the notations of XSD (Part 2 §3.3.3,
// §3.3.5), not in those of Go: 0x1F, 1_000, 1/2, Infinity.
func TestNumbersAreXSDs(t *testing.T) {
	for _, s := range []string{"0x1F", "0X1p3", "0x1p3", "1_000", "1_0", "0b11", "0o7", "1/2", "Infinity", "inf", "Inf", "nan", "+NaN", "1e", "e1", ".", "+", "", "1 2", "1p3", "٣", "1.5.2", "--1", "1f"} {
		for _, x := range []string{"xs:double($s)", "xs:float($s)", "xs:decimal($s)", "xs:integer($s)", "xs:untypedAtomic($s) + 1", "sum((xs:untypedAtomic($s), 1))", "max((xs:untypedAtomic($s), 1))"} {
			if v, err := evalWithVar(t, x, s); err == nil {
				t.Errorf("%s with %q gives %v", x, s, ToString(v))
			}
		}
		if v, err := evalWithVar(t, "number($s)", s); err != nil || ToString(v) != "NaN" {
			t.Errorf("number(%q) gives %v, %v", s, v, err)
		}
	}
	for _, c := range []struct{ expr, s, want string }{
		{"xs:double($s)", " 1.5e3\n", "1500"},
		{"xs:double($s)", ".5E+1", "5"},
		{"xs:double($s)", "5.", "5"},
		{"xs:double($s)", "INF", "INF"},
		{"xs:double($s)", "+INF", "INF"},
		{"xs:double($s)", "-INF", "-INF"},
		{"xs:double($s)", "NaN", "NaN"},
		{"number($s)", "INF", "INF"},
		// Beyond the largest value it is an infinity (floatingPointRound).
		{"xs:double($s)", "1e999", "INF"},
		{"xs:double($s)", "-1e999", "-INF"},
		{"xs:float($s)", "1e999", "INF"},
		{"number($s)", "1e999", "INF"},
		{"xs:double($s)", "1e-999", "0"},
		{"xs:decimal($s)", "+.5", "0.5"},
		{"xs:decimal($s)", "5.", "5"},
		{"xs:decimal($s)", "00123456789012345678901.50", "123456789012345678901.5"},
		{"xs:decimal($s)", "-0.00", "0"},
	} {
		if v, err := evalWithVar(t, c.expr, c.s); err != nil || ToString(v) != c.want {
			t.Errorf("%s with %q gives %v, %v, want %s", c.expr, c.s, v, err, c.want)
		}
	}
}

// TestDurationTypesLexical: P0M is no xs:dayTimeDuration, PT0S no xs:yearMonthDuration
// (Part 2 §3.4.26, §3.4.27), whatever their values.
func TestDurationTypesLexical(t *testing.T) {
	for s, want := range map[string]string{
		"P0M": "true false true", "P0Y": "true false true", "P1Y0M": "true false true", "P0Y1D": "true false false",
		"PT0S": "true true false", "P0D": "true true false", "-P1DT0H": "true true false", "P1MT0S": "true false false", "P": "false false false",
	} {
		v, err := evalWithVar(t, "string-join(($s castable as xs:duration, $s castable as xs:dayTimeDuration, $s castable as xs:yearMonthDuration), ' ')", s)
		if err != nil || ToString(v) != want {
			t.Errorf("%s: %v, %v, want %s", s, v, err, want)
		}
	}
}

// TestParseNumberMatchesStrconv: the short way for a decimal gives the same double.
func TestParseNumberMatchesStrconv(t *testing.T) {
	rnd := rand.New(rand.NewSource(3))
	for i := range 200000 {
		b := []byte{"+-0123456789"[rnd.Intn(12)]}
		for range rnd.Intn(19) {
			b = append(b, '0'+byte(rnd.Intn(10)))
		}
		if i%3 > 0 {
			b = slices.Insert(b, 1+rnd.Intn(len(b)), '.')
		}
		want, err := strconv.ParseFloat(string(b), 64)
		if err != nil {
			want = math.NaN()
		}
		if got := parseNumber(string(b)); math.Float64bits(got) != math.Float64bits(want) {
			t.Fatalf("%s: %v, want %v", b, got, want)
		}
	}
}

// TestResolveURIBase: a base URI without a hierarchy is FORG0002 (F&O 3.1 §6.1), unless the
// reference needs no base.
func TestResolveURIBase(t *testing.T) {
	for _, c := range []struct{ rel, base, want string }{
		{"g", "urn:x:y", ""}, {"", "mailto:a@b", ""}, {"#f", "urn:x:y", ""}, {"g", "a/b", ""}, {"g", "http://a/b#f", ""},
		{"http://x/y", "urn:x:y", "http://x/y"}, {"g", "jar:file:/x.jar!/a/b", "jar:file:/x.jar!/a/g"}, {"../g", "http://a/b/c", "http://a/g"},
	} {
		v, err := evalWithVar(t, "resolve-uri('"+c.rel+"', $s)", c.base)
		if c.want == "" {
			if err == nil || !strings.Contains(err.Error(), "FORG0002") {
				t.Errorf("%q against %q: %v, %v, want FORG0002", c.rel, c.base, v, err)
			}
		} else if err != nil || ToString(v) != c.want {
			t.Errorf("%q against %q: %v, %v, want %s", c.rel, c.base, v, err, c.want)
		}
	}
}

func evalWithVar(t *testing.T, expr, s string) (Object, error) {
	t.Helper()
	p, err := Parse(expr)
	if err != nil {
		t.Fatal(err)
	}
	return p.Eval(&Context{Vars: oneStringVar(s), Pos: 1, Size: 1})
}

type oneStringVar string

func (v oneStringVar) ResolveVar(prefix, local string) (Object, bool) {
	return NewString(string(v)), true
}

// TestParseIETFGrammar follows the grammar of F&O 3.1 §9.9.1.
func TestParseIETFGrammar(t *testing.T) {
	for s, want := range map[string]string{
		"Wed, 06 Jun 1994 07:29:35 GMT": "1994-06-06T07:29:35Z",
		"  wEDNESDAY 6-JUN - 94\t7:29 ": "1994-06-06T07:29:00Z",
		"Jun 06 11:54:45 2013":          "2013-06-06T11:54:45Z",
		"Mon Jun-6 11:54:45EST 13":      "1913-06-06T11:54:45-05:00",
		"6 Jun 1994 7:29:05.25-5:30":    "1994-06-06T07:29:05.25-05:30",
		"6 Jun 1994 7:29 +500 ( EST )":  "1994-06-06T07:29:00+05:00",
		"6 Jun 1994 7:29 +5:":           "1994-06-06T07:29:00+05:00",
		"6 Jun 1994 7:29 -1130(PDT) ":   "1994-06-06T07:29:00-11:30",
		"31 Dec 1999 24:00:00 UT":       "2000-01-01T00:00:00Z",
		"1 May 0070 00:00":              "0070-05-01T00:00:00Z",
		"Wed, 0-6 Jun 1994 07:29":       "",
		"6 Jun 1994 7:29Z":              "", // no tzname of the grammar
		"6 Jun 1994 07:29:60":           "",
		"6 Jun 1994 7:9":                "",
		"6 Jun 994 7:09":                "",
		"6 Jun 1994 7:09.5":             "",
		"6 Jun 1994 7:09:01.":           "",
		"6 Jun-- 1994 7:09":             "",
		"6Jun 1994 7:09":                "",
		"Wed,6 Jun 1994 7:09":           "",
		"Wed , 6 Jun 1994 7:09":         "",
		"Wed. 6 Jun 1994 7:09":          "",
		"6 June 1994 7:09":              "",
		"6 Jun 1994 7:09 EST (EST)":     "",
		"6 Jun 1994 7:09 -05 ()":        "",
		"6 Jun 1994 7:09 -05:0":         "",
		"6 Jun 1994 7:09 -05:60":        "",
		"6 Jun 1994 7:09 -1401":         "",
		"29 Feb 2023 7:09":              "",
		"0 Jun 1994 7:09":               "",
		"6 Jun 1994":                    "",
		"":                              "",
		"6 Jun 1994 7:09 GMT x":         "",
		"6\u00a0Jun 1994 7:09":          "",
	} {
		v, err := evalWithVar(t, "string(parse-ietf-date($s))", s)
		if want == "" {
			if err == nil || !strings.Contains(err.Error(), "FORG0010") {
				t.Errorf("%q: %v, %v, want FORG0010", s, v, err)
			}
		} else if err != nil || ToString(v) != want {
			t.Errorf("%q: %v, %v, want %s", s, v, err, want)
		}
	}
}

// TestPictureBrackets: a marker ends before the next one begins (F&O 3.1 §9.8.4.1).
func TestPictureBrackets(t *testing.T) {
	for s, want := range map[string]string{"[D1]:[M [PN]": "", "[Y[]": "", "[Y": "", "Y]": "", "[[[Y]]]": "[2020]"} {
		v, err := evalWithVar(t, "format-date(xs:date('2020-01-02'), $s)", s)
		if want == "" && (err == nil || !strings.Contains(err.Error(), "FOFD1340")) || want != "" && (err != nil || ToString(v) != want) {
			t.Errorf("%q: %v, %v, want %q", s, v, err, want)
		}
	}
}

// TestArithmeticBesideNothing: an operand need not be looked at when the other
// one is empty (XPath 3.1 §3.5); a text that is no number is an error otherwise.
func TestArithmeticBesideNothing(t *testing.T) {
	for _, op := range []string{"+", "-", "*", "div", "idiv", "mod"} {
		for _, e := range []string{"() %s xs:untypedAtomic($s)", "xs:untypedAtomic($s) %s ()"} {
			v, err := evalWithVar(t, fmt.Sprintf(e, op), "n/a")
			if err != nil || len(Items(v)) != 0 {
				t.Errorf(e+": %v, %v", op, v, err)
			}
		}
		for _, e := range []string{"1 %s xs:untypedAtomic($s)", "xs:untypedAtomic($s) %s 1", "xs:untypedAtomic($s) %s xs:untypedAtomic($s)"} {
			if v, err := evalWithVar(t, fmt.Sprintf(e, op), "n/a"); err == nil || !strings.Contains(err.Error(), "FORG0001") {
				t.Errorf(e+": %v, %v", op, v, err)
			}
		}
	}
}

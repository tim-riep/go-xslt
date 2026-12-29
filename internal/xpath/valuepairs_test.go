package xpath

import (
	"strings"
	"testing"
)

// TestValuesOfDifferentTypes: what eq and lt do not compare is not deep-equal
// (F&O 3.1 §15.3.1) and cannot be sorted (§16.2.6), and a sum of negative zeros
// is one (§15.4.5: the sum by op:numeric-add).
func TestValuesOfDifferentTypes(t *testing.T) {
	for expr, want := range map[string]string{
		"deep-equal(xs:date('2001-01-01'), xs:dateTime('2001-01-01T00:00:00'))": "false",
		"deep-equal(xs:date('2001-01-01'), xs:date('2001-01-01Z'))":             "true",
		"deep-equal([xs:gYear('2001')], [xs:date('2001-01-01')])":               "false",
		"deep-equal(xs:yearMonthDuration('P0M'), xs:dayTimeDuration('PT0S'))":   "true",
		"sum((-0e0, -0e0))":            "-0",
		"sum((-0e0, 0e0))":             "0",
		"sum(-0e0)":                    "-0",
		"avg((-0e0, -0e0))":            "-0",
		"sum((0, -0e0))":               "0",
		"sum(xs:float('-0') ! (., .))": "-0",
	} {
		p, err := Parse(expr)
		if err != nil {
			t.Fatal(err)
		}
		v, err := p.Eval(&Context{})
		if err != nil || ToString(v) != want {
			t.Errorf("%s: %v %v, want %s", expr, ToString(v), err, want)
		}
	}
	for _, pair := range []string{"xs:date('2001-01-01'), xs:gYear('2001')", "true(), 'a'", "1, '1'", "xs:gYear('2001'), xs:gYear('2002')", "xs:duration('P1D'), xs:duration('P2D')", "xs:QName('a'), xs:QName('b')", "xs:hexBinary('61'), xs:base64Binary('YQ==')"} {
		p, err := Parse("sort((" + pair + "))")
		if err != nil {
			t.Fatal(err)
		}
		if v, err := p.Eval(&Context{}); err == nil {
			t.Errorf("sort((%s)) = %v, want XPTY0004", pair, v)
		}
	}
}

// TestStringArgumentsOfDerivedTypes: what is derived from xs:string is a string
// (XPath 3.1 §3.1.5.2), and names given as strings are EQNames whose prefix must
// be declared (F&O 3.1 §4.7.2, §9.8.4.7); a map of options may hold others (§1.5).
func TestStringArgumentsOfDerivedTypes(t *testing.T) {
	for expr, want := range map[string]string{
		"QName(xs:token('urn:a'), 'p:a')": "p:a",
		"QName('', xs:NCName('a'))":       "a",
		"serialize('a', map{'method':'xml', 'use-character-maps':map{xs:token('a'):xs:token('b')}})": "b",
		"serialize(1, map{'other': (1, 2), 5: 6})":                                                   "1",
		"format-number(1, '0', ())":                                                                  "1",
		"format-number(1, '0', '')":                                                                  "FODF1280",
		"format-number(1, '0', 'x:y')":                                                               "FODF1280",
		"format-date(xs:date('2001-01-01'), '[Y]', (), 'x:y', ())":                                   "FOFD1340",
		"format-date(xs:date('2001-01-01'), '[Y]', (), ' AD ', ())":                                  "2001",
		"format-date(xs:date('2001-01-01'), '[Y]', (), 'Q{urn:a}y', ())":                             "[Calendar: AD]2001",
		"format-date(xs:date('2001-01-01'), '[Y]', (), 'Q{}AD', ())":                                 "2001",
		"xs:double([1, 2])":              "XPTY0004",
		"xs:float([[1], [2]])":           "XPTY0004",
		"xs:double([[2]])":               "2",
		"xs:double(map{})":               "FOTY0013",
		"deep-equal(xs:token('a'), 'a')": "true",
		"(xs:token('a'), 'b') = 'b'":     "true",
		"parse-json('[1]', map{'liberal': xs:untypedAtomic('true'), 2: 3})?1": "1",
	} {
		p, err := Parse(expr)
		if err != nil {
			t.Fatal(expr, err)
		}
		v, err := p.Eval(&Context{})
		if got := ToString(v); err == nil && got != want || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %q %v, want %s", expr, got, err, want)
		}
	}
}

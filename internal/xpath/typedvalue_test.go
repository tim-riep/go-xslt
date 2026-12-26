package xpath

import (
	"fmt"
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"math"
	"math/big"
	"strings"
	"testing"
	"time"
)

// A date/time value taken as it is stored is what parsing its lexical form gives.
func TestAsParsedMatchesLexical(t *testing.T) {
	zones := []*time.Location{time.UTC, time.FixedZone("", 3600), time.FixedZone("", -5*3600-1800), time.FixedZone("", 14*3600),
		time.FixedZone("", 0), time.FixedZone("", 15*3600), time.FixedZone("", 3601), time.FixedZone("X", -60)}
	fast := 0
	for _, typ := range []AtomType{XSdateTime, XSdateTimeStamp, XSdate, XStime, XSgYear, XSgMonthDay} {
		for _, y := range []int{-1, 0, 1, 999, 2024, 9999, 10000, 12345678} {
			for _, clock := range [][4]int{{}, {23, 59, 59, 999999999}, {1, 2, 3, 0}, {0, 0, 0, 5}} {
				for _, z := range zones {
					for _, tz := range []bool{true, false} {
						tm := time.Date(y, 2, 28, clock[0], clock[1], clock[2], clock[3], z)
						if !asParsed(typ, tm, tz) {
							continue
						}
						fast++
						want, wtz, err := parseDateTimeValue(typ, NewDateTime(typ, tm, tz).Lexical())
						_, a := want.Zone()
						_, b := tm.Zone()
						if err != nil || wtz != tz || !want.Equal(tm) || a != b || (want.Location() == time.UTC) != (tm.Location() == time.UTC) {
							t.Errorf("%s %v tz=%v: parsed %v %v %v", typ, tm, tz, want, wtz, err)
						}
					}
				}
			}
		}
	}
	if fast < 100 {
		t.Fatalf("only %d values taken as stored", fast)
	}
}

// int64InRange must agree with the bounds of every integer type.
func TestInt64InRange(t *testing.T) {
	for typ := range integerRanges {
		for _, b := range []int64{0, 127, 128, 255, 32767, 65535, math.MaxInt32, math.MaxUint32, math.MaxInt64} {
			for _, n := range []int64{b - 1, b, b + 1, -b - 1, -b, -b + 1} {
				if got, want := int64InRange(n, typ), checkIntegerBounds(big.NewInt(n), typ) == nil; got != want {
					t.Errorf("%s %d: %v, want %v", typ, n, got, want)
				}
			}
		}
	}
}

// A parameter declared xs:string takes a node validated as a string like the
// node's typed value.
func TestStringNodeArguments(t *testing.T) {
	calls := []string{
		"analyze-string(%s,%s)", "codepoint-equal(%s,'a')", "compare(%s,%s)", "contains(%s,%s)", "contains-token((%s,%s),%s)", "deep-equal(1,1,%s)",
		"encode-for-uri(%s)", "ends-with(%s,%s)", "escape-html-uri(%s)", "format-integer(12,%s)", "format-number(1.5,%s)", "format-date(xs:date('2024-01-02'),%s)",
		"iri-to-uri(%s)", "json-to-xml(%s)", "parse-json(%s)", "lang(%s)", "lower-case(%s)", "matches(%s,%s)", "matches(%s,'A',%s)", "namespace-uri-for-prefix(%s,/*)",
		"normalize-space(%s)", "normalize-unicode(%s)", "normalize-unicode('a',%s)", "parse-ietf-date(%s)", "parse-xml(%s)", "parse-xml-fragment(%s)", "replace(%s,%s,%s)",
		"resolve-uri(%s,'http://x/')", "starts-with(%s,%s)", "string-length(%s)", "string-to-codepoints(%s)", "substring(%s,2)", "substring(%s,1,2)", "substring-after(%s,%s)",
		"substring-before(%s,'b')", "tokenize(%s)", "tokenize(%s,%s)", "translate(%s,%s,'xyz')", "upper-case(%s)", "string(%s)", "xs:integer(%s)", "xs:token(%s)", "string-join((%s,%s),%s)",
		"concat(%s,%s)", "%s => upper-case()", "for-each(%s, upper-case#1)", "for-each(%s, string-length#1)", "contains-token(%s, 'b')", "function-lookup(xs:QName('fn:upper-case'),1)(%s)",
		"upper-case(?)(%s)", "sort(('b','a'), %s)", "string-length(%s) = 3 and starts-with(%s, 'a')", "QName(%s,'a')", "resolve-QName(%s,/*)", "error(xs:QName('fn:x'),%s)",
		"environment-variable(%s)", "trace(1,%s)", "default-collation() = %s", "unparsed-text-available(%s)", "doc-available(%s)",
		// Parameters declared xs:anyAtomicType.
		"distinct-values((%s,%s))", "distinct-values(%s)", "index-of(%s,%s)", "index-of(('a','abc'),%s)", "min(%s)", "max((%s,'b'))", "number(%s)",
		"map:get(map{'a':1,'abc':2},%s)", "map:contains(map{'a':1},%s)", "map:keys(map:entry(%s,1))", "map:keys(map:put(map{'a':1},%s,2))", "map:size(map:remove(map{'a':1},%s))", "map:keys(map{%s:1})",
		"map{'a':1}(%s)", "map{'a':1}?(%s)", "map:find(map{'a':1},%s)", "round(%s)", "abs(%s)", "exists(%s)", "count(%s)", "codepoints-to-string(%s)", "xs:date(%s)", "%s || %s", "%s eq %s", "%s cast as xs:string", "%s castable as xs:integer",
	}
	vals := []string{"", "a", " a b ", "abc", "[1,2]", "1", "i", "#,##0.0", "[Y]", "&lt;x/&gt;", "\u00e9a", "NFD"}
	src := "<r>"
	for _, v := range vals {
		src += `<e s="` + v + `" u="` + v + `"><u>` + v + `</u><s>` + v + `</s><t>` + v + `</t></e>`
	}
	doc := typedTree(t, src+"</r>", map[string]AtomType{"s": XSstring, "t": XStoken})
	eval := func(expr string, nd *xmltree.Node) string {
		p, err := Parse(expr)
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		v, err := p.Eval(&Context{Node: nd, Pos: 1, Size: 1, ArgStack: &ArgStack{}, Funcs: nil, NS: mapNS{"xs": "http://www.w3.org/2001/XMLSchema", "fn": "http://www.w3.org/2005/xpath-functions", "math": "http://www.w3.org/2005/xpath-functions/math", "map": "http://www.w3.org/2005/xpath-functions/map"}})
		if err != nil {
			return "error " + strings.SplitN(err.Error(), " ", 2)[0] // the code
		}
		s := ""
		for _, it := range Items(v) {
			s += fmt.Sprintf("%T:%s;", it, itemString(it))
		}
		return s
	}
	for _, e := range doc.Children[0].Children {
		for _, c := range calls {
			for _, arg := range []string{"@s", "s", "t", "s/.", "(@s)", "@u", "u", "u/text()", "u/."} {
				got, want := eval(strings.ReplaceAll(c, "%s", arg), e), eval(strings.ReplaceAll(c, "%s", "data("+arg+")"), e)
				if got != want {
					t.Errorf("%s with %s of %q:\n got %s\nwant %s", c, arg, e.Attrs[0].Value, got, want)
				}
			}
		}
	}
}

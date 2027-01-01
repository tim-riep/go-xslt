package xpath

import (
	"testing"
	"time"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestInnerContextsKnowTheOuterOne: an expression evaluated for each item of a
// loop, a map, a predicate or a function sees the static and dynamic context of
// the whole expression; only the focus is another one.
func TestInnerContextsKnowTheOuterOne(t *testing.T) {
	wraps := []string{"(E)", "1 ! (E)", "(1 to 3)[1] ! (E)", "for $i in 1 return (E)", "let $i := 1 return (E)",
		"(1, 2)[string(E) = string($v)][1] ! $v", "(1 to 5)[position() = 2][string(E) = string($v)] ! $v",
		"for-each(1, function($x) {E})", "function() {E}()", "(//b)[1]/(E)", "//b[string(E) = string($v)][1]/$v", "/a/b[1] ! (1 ! (E))",
		"[1]?1 ! (E)", "(if (some $x in 1 to 2 satisfies string(E) = string($v)) then $v else ())"}
	doc, err := xmltree.Parse("<a><b/><b/></a>")
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{"current-dateTime()", "current-time()", "default-language()", "default-collation()", "static-base-uri()",
		"exists(function-lookup(QName('urn:h', 'h'), 0))", "format-number(1.5, '0,0')", "'a' = 'B'",
		"not('0000' castable as xs:gYear)", "'2' < 10"} {
		for _, now := range []time.Time{{}, time.Date(2020, 1, 2, 3, 4, 5, 6, time.UTC)} {
			ctx := &Context{Node: doc, Pos: 1, Size: 1, Now: now, DefaultLanguage: "fr", DefaultCollationURI: "urn:c", BaseURI: "http://x.y/", XSDVersion: "1.0", BC10: true,
				DecimalFormats: map[string]DecimalFormat{},
				ResolveNamedFunction: func(ns, local string, arity int) (*Function, bool) {
					return &Function{Arity: 0}, ns == "urn:h" && local == "h"
				}}
			ctx.ArgStack = new(ArgStack)
			want := ""
			for i, w := range wraps {
				expr := ""
				for _, r := range w {
					if r == 'E' {
						expr += src
					} else {
						expr += string(r)
					}
				}
				p, err := Parse("let $v := " + src + " return " + expr)
				if err != nil {
					t.Fatal(expr, err)
				}
				v, err := p.Eval(ctx)
				got := ToString(v)
				if err != nil {
					got = err.Error()
				}
				if i == 0 {
					want = got
					continue
				}
				if i == 7 || i == 8 { // 1.0 behavior is not for the body of a function item
					if src == "'2' < 10" || got == want {
						continue
					}
				}
				if got != want {
					t.Errorf("%s: %q, want %q", expr, got, want)
				}
			}
			if !now.IsZero() && src == "current-dateTime()" && want != "2020-01-02T03:04:05.000000006Z" {
				t.Error(want)
			}
		}
	}
}

func TestCurrentDateTimeIsStable(t *testing.T) {
	for _, src := range []string{
		"count(distinct-values((1 to 3000) ! current-dateTime()))",
		"count(distinct-values((1 to 3000)[current-dateTime() ne xs:dateTime('2000-01-01T00:00:00Z')] ! current-dateTime()))",
		"count(distinct-values((current-dateTime(), for $i in 1 to 3000 return (1 ! current-dateTime()))))",
	} {
		p, err := Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		v, err := p.Eval(&Context{Pos: 1, Size: 1})
		if err != nil || ToString(v) != "1" {
			t.Errorf("%s: %v %v", src, v, err)
		}
	}
}

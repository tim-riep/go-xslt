package xpath

import (
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestLogicalOperandsWithErrors: an and/or one of whose operands fails has the
// value the other one decides alone, in either order (XPath 3.1 §3.8), but not
// in 1.0 compatibility mode, not for a limit and not for an error raised on
// purpose.
func TestLogicalOperandsWithErrors(t *testing.T) {
	doc, err := xmltree.Parse(`<a><b n="x"/><b n="2"/><b n="3" ok=""/></a>`)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		expr string
		bc10 bool
		want string
	}{
		{`xs:decimal('x') = 1 or true()`, false, "true"},
		{`true() or xs:decimal('x') = 1`, false, "true"},
		{`xs:decimal('x') = 1 or false()`, false, "FORG0001"},
		{`false() or xs:decimal('x') = 1`, false, "FORG0001"},
		{`xs:decimal('x') = 1 and false()`, false, "false"},
		{`false() and xs:decimal('x') = 1`, false, "false"},
		{`xs:decimal('x') = 1 and true()`, false, "FORG0001"},
		{`(1, 2) or true()`, false, "true"},
		{`(1, 2) and ('a', 'b')`, false, "FORG0006"},
		{`string(//b/@n) = 'x' or exists(//b)`, false, "true"},
		{`(xs:decimal('x') = 1 or true()) and (xs:date('x') lt current-date() or true())`, false, "true"},
		{`error() or true()`, false, "FOER0000"},
		{`error(QName('u', 'e:E')) or true()`, false, "err"},
		{`(let $f := function($f) { $f($f) } return $f($f)) or true()`, false, "XPDY0130"},
		{`(1 to 10000000000000) = 3 or true()`, false, "true"},
		{`xs:decimal('x') = 1 or true()`, true, "FORG0001"},
		{`true() or xs:decimal('x') = 1`, true, "true"},
		{`count(//b[xs:decimal(@n) = 2 or not(@ok)]) = 2`, false, "true"},
		{`count(//b[xs:decimal(@n) = 2 and not(@n = 'x')]) = 1`, false, "true"},
		{`count(//b[xs:decimal(@n) = 2]) = 1`, false, "FORG0001"},
	} {
		p, err := Parse(c.expr)
		if err != nil {
			t.Fatalf("%s: %v", c.expr, err)
		}
		for _, stack := range []*ArgStack{nil, {}} {
			v, err := p.Eval(&Context{Node: doc, Pos: 1, Size: 1, BC10: c.bc10, ArgStack: stack})
			got := ""
			if err != nil {
				got = err.Error()
			} else {
				got = ToString(v)
			}
			if err == nil && got != c.want || err != nil && !strings.Contains(got, c.want) {
				t.Errorf("%s (1.0 %v, stack %v): %s, want %s", c.expr, c.bc10, stack != nil, got, c.want)
			}
		}
	}
}

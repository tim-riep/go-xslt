package xpath

import (
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// An attribute is no descendant of its element, so a step from both must not take
// the element's result for the attribute's as well (XPath 3.1 §3.3.2.1).
func TestAttributeContextBesideItsElement(t *testing.T) {
	doc, err := xmltree.Parse(`<r><a k="1" j="2">t<b k="2"/></a></r>`)
	if err != nil {
		t.Fatal(err)
	}
	for expr, want := range map[string]float64{
		"count((//a | //a/@k)/descendant-or-self::node())":           4,
		"count(//(. | @*)/descendant-or-self::node())":               8,
		"count((//a | //a/@k)//self::node())":                        4,
		"count((//a | //b | //@k)/descendant-or-self::node())":       5,
		"count((//a | //a/@k)/descendant::node())":                   2,
		"count((//a | //a/@k)/ancestor::node())":                     3,
		"count((//a | //a/namespace::*)/descendant-or-self::node())": 4,
	} {
		p, err := Parse(expr)
		if err != nil {
			t.Fatal(err)
		}
		v, err := p.Eval(&Context{Node: doc, CtxItem: doc, Pos: 1, Size: 1, ArgStack: &ArgStack{}})
		if err != nil {
			t.Fatal(err)
		}
		if got := ToNumber(v); got != want {
			t.Errorf("%s = %v, not %v", expr, got, want)
		}
	}
}

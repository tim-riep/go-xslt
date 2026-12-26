package xpath

import (
	"slices"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestStreamabilityRareForms: lookups, partial applications and paths from a
// parenthesized start, with a striding focus (XSLT 3.0 §19.8.8).
func TestStreamabilityRareForms(t *testing.T) {
	spRunStrm(t, StreamContext{ContextPosture: PostureStriding}, []spStrmCase{
		{"?k", spGM},
		{"?(b)", spGC},
		{"$f(?, 1)", spGM},
		{"$f(?, a)", spRF},
		{"$f(@k)", spRF},
		{"descendant::a[(1)[. = 1]]", spCC},
		{"descendant::a[position#0() = 1]", spRF},
		{"descendant::a[1 + 1]", spSC},
		{"descendant::a[@x]", spCC},
		{"(a except b)//c", spRF},
		{"($v|b)//c", spRF},
		{"(/a|b)//c", spRF},
		{"outermost(@a)", spSM},
		{"head(a)", spSC},
		{"a[last()]", spRF},
		{".[?k = 1]", spSM},
		{"ancestor::x/z", spRF},
	})
	// With the document node as the context item "/a" is a pattern like "a".
	spRunStrm(t, StreamContext{ContextPosture: PostureStriding, ContextIsDocument: true}, []spStrmCase{
		{"(/a|b)//c", spCC},
	})
}

// TestStaticTypingInEveryPlace: a step that can select nothing is a static
// error wherever it stands, by the kinds and names of nodes alone (XPath 3.1
// §2.3.1); one that may select something is none.
func TestStaticTypingInEveryPlace(t *testing.T) {
	for expr, empty := range map[string]bool{
		"a/self::text()":                            true,
		"@a/self::a":                                true,
		"self::attribute(a)/b":                      true,
		"self::document-node()/@a":                  true,
		"self::namespace-node()/a":                  true,
		"self::document-node()/..":                  true,
		"fn:parse-xml-fragment('x')/parent::node()": true,
		"a/(/..)":                       true,
		"(/..)(1)":                      true,
		"/.. castable as xs:string":     true,
		"function() { /.. }":            true,
		"map{1: /..}":                   true,
		"a[/..]":                        true,
		"some $x in 1 satisfies /..":    true,
		"1 to /..":                      true,
		"/.. || 'a'":                    true,
		"comment()/@x":                  true,
		"/self::node()":                 false,
		"a/ancestor::b/@c":              false,
		"a/namespace::b":                false,
		"self::element(a)/self::b":      false,
		"@a/descendant-or-self::node()": false,
		"@a/parent::b":                  false,
		"parse-xml-fragment('x')/a/..":  false,
		"a/following::b":                false,
	} {
		if got := spParseST(t, expr); got != empty {
			t.Errorf("%s: rejected %v, want %v", expr, got, empty)
		}
	}
}

// TestPatternsFromAValue: a pattern that starts with a variable or a function
// matches below its nodes only, and never a node without a parent (XSLT 3.0
// §5.5.3).
func TestPatternsFromAValue(t *testing.T) {
	doc, err := xmltree.Parse(`<r><a><b/></a><c><b/></c></r>`)
	if err != nil {
		t.Fatal(err)
	}
	r := doc.Children[0]
	a, c := r.Children[0], r.Children[1]
	ab, cb := a.Children[0], c.Children[0]
	alone := xmltree.NewElement(xmltree.Name{Local: "b"})
	for src, want := range map[string][]*xmltree.Node{
		`$v`: {a}, `$v/b`: {ab}, `$v//b`: {ab}, `$w//b`: {ab, cb}, `root($v)//b`: {ab, cb},
		`(b except $v/b)`: {cb, alone}, `(b intersect a/b)`: nil /* both from the same node, §5.5.3 */, `(b intersect $v/b)`: {ab}, `r//b`: {ab, cb}, `c/b`: {cb}, `//b`: {ab, cb},
		`((a | b))`: {a, ab, cb, alone}, `(a) | (c)`: {a, c}, `b[ancestor::c]`: {cb},
	} {
		p, err := ParsePattern(src)
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		for name, n := range map[string]*xmltree.Node{"doc": doc, "r": r, "a": a, "c": c, "a/b": ab, "c/b": cb, "alone": alone} {
			ctx := &Context{Node: n, Pos: 1, Size: 1, Vars: mapVars{"v": NodeSet{a}, "w": NodeSet{r}}, ArgStack: NewArgStack()}
			got, err := p.Match(n, ctx)
			if err != nil || got != slices.Contains(want, n) {
				t.Errorf("%s on %s: %v, %v", src, name, got, err)
			}
		}
	}
}

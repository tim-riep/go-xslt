package xpath

import (
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestElementNamesMatchLikeMatch checks that a pattern ElementNames
// recognizes matches exactly the nodes Match matches: an element of one of
// the names, in a tree or parentless, under the default element namespace
// or a braced one, and that the shapes it must decline are declined.
func TestElementNamesMatchLikeMatch(t *testing.T) {
	doc, err := xmltree.Parse(`<r xmlns:p="urn:p"><order a="1"><item>t<!--c--><?pi x?></item><p:item/><item xmlns="urn:d"/></order><other/></r>`)
	if err != nil {
		t.Fatal(err)
	}
	var nodes []*xmltree.Node
	var walk func(n *xmltree.Node)
	walk = func(n *xmltree.Node) {
		nodes = append(nodes, n)
		nodes = append(nodes, n.Attrs...)
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(doc)
	// Parentless elements too (the child-or-top rule).
	for _, name := range []xmltree.Name{{Local: "order"}, {Local: "item"}, {Space: "urn:d", Local: "item"}, {Local: "x"}} {
		nodes = append(nodes, &xmltree.Node{Kind: xmltree.KindElement, NameRef: &name})
	}
	plain := []string{"order", "item", "order|item", "item|order|other", "Q{urn:p}item", "Q{urn:d}item|order", "Q{}item"}
	declined := []string{"*", "node()", "@a", "order/item", "/order", "item[1]", "order|*", "p:item", "order|@a", "//item", ".", "text()", "order | item[@a]"}
	for _, dns := range []string{"", "urn:d"} {
		for _, src := range plain {
			p, err := ParsePattern(src)
			if err != nil {
				t.Fatal(err)
			}
			names, ok := p.ElementNames(nil, dns)
			if !ok {
				t.Fatalf("%s: not recognized", src)
			}
			ctx := &Context{DefaultElemNS: dns, NS: peNS{"p": "urn:p"}}
			for _, n := range nodes {
				want, err := p.Match(n, ctx)
				if err != nil {
					t.Fatal(err)
				}
				got := false
				if n.Kind == xmltree.KindElement {
					for _, nm := range names {
						if n.Local() == nm.Local && n.Space() == nm.Space {
							got = true
						}
					}
				}
				if got != want {
					t.Fatalf("%s (default namespace %q) on %v %v: names %v, Match %v", src, dns, n.Kind, n.QName(), got, want)
				}
			}
		}
		for _, src := range declined {
			p, err := ParsePattern(src)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := p.ElementNames(nil, dns); ok {
				t.Fatalf("%s: recognized as plain element names", src)
			}
		}
	}
}

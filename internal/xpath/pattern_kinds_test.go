package xpath

import (
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestKindOnlyPatternsMatchLikeTheSteps checks Pattern.classify against the
// step matcher: for every pattern below, the KindMask answer must agree with
// Match on a node of every kind, with a parent and parentless, in and out of
// a namespace, and the patterns that read nothing but the kind must be the
// ones recognized.
func TestKindOnlyPatternsMatchLikeTheSteps(t *testing.T) {
	kindOnly := []string{"node()", "@*", "*", "text()", "comment()", "processing-instruction()",
		"@*|node()", "node()|@*", "*|text()", "element()", "element(*)", "attribute()", "attribute(*)",
		"document-node()", ".", "child::node()", "attribute::node()", "attribute::text()",
		"namespace-node()", "child::document-node()", "comment()|processing-instruction()|text()", "self::*"}
	general := []string{
		"self::node()", // an attribute only without a parent (XSLT 3.0 §5.5.3)
		"order", "*:order", "Q{}order", "Q{urn:x}*", "x:*", "/", "/*", "//*", "a/b",
		"node()[1]", ".[@id]", "processing-instruction('pi')", "element(order)", "attribute(id)",
		"element(*, xs:string)", "document-node(element(*))", "text()|order", "@*|order",
		"descendant::*", "id('x')", "$v"}
	doc := &xmltree.Node{Kind: xmltree.KindDocument}
	el := &xmltree.Node{Kind: xmltree.KindElement, NameRef: &xmltree.Name{Local: "order"}}
	elNS := &xmltree.Node{Kind: xmltree.KindElement, NameRef: &xmltree.Name{Local: "order", Space: "urn:x"}}
	at := &xmltree.Node{Kind: xmltree.KindAttribute, NameRef: &xmltree.Name{Local: "id"}, Value: "x"}
	tx := &xmltree.Node{Kind: xmltree.KindText, Value: "t"}
	cm := &xmltree.Node{Kind: xmltree.KindComment, Value: "c"}
	pi := &xmltree.Node{Kind: xmltree.KindPI, NameRef: &xmltree.Name{Local: "pi"}, Value: "d"}
	nsn := &xmltree.Node{Kind: xmltree.KindNamespace, NameRef: &xmltree.Name{Local: "x"}, Value: "urn:x"}
	parented := []*xmltree.Node{el, elNS, at, tx, cm, pi, nsn}
	doc.Children = []*xmltree.Node{el}
	el.Parent, elNS.Parent, at.Parent, tx.Parent, cm.Parent, pi.Parent, nsn.Parent = doc, el, el, el, el, el, el
	el.Children = []*xmltree.Node{elNS, tx, cm, pi}
	el.Attrs = []*xmltree.Node{at}
	loose := []*xmltree.Node{
		{Kind: xmltree.KindDocument},
		{Kind: xmltree.KindElement, NameRef: &xmltree.Name{Local: "order"}},
		{Kind: xmltree.KindAttribute, NameRef: &xmltree.Name{Local: "id"}},
		{Kind: xmltree.KindText, Value: "t"},
		{Kind: xmltree.KindComment},
		{Kind: xmltree.KindPI, NameRef: &xmltree.Name{Local: "pi"}},
		{Kind: xmltree.KindNamespace, NameRef: &xmltree.Name{Local: "x"}, Value: "urn:x"},
	}
	nodes := append(append([]*xmltree.Node{doc}, parented...), loose...)
	ctxs := []*Context{{}, {DefaultElemNS: "urn:x"}, {DefaultElemNS: "urn:x", PatternTop: doc}}
	check := func(src string, wantKindOnly bool) {
		p, err := ParsePattern(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		if p.kindOnly != wantKindOnly {
			t.Errorf("%s: kindOnly = %v, want %v", src, p.kindOnly, wantKindOnly)
		}
		mask, ok := p.KindMask()
		if !ok {
			return
		}
		for _, ctx := range ctxs {
			for _, n := range nodes {
				got := mask&(1<<n.Kind) != 0
				want, err := p.Match(n, ctx)
				if got != want || err != nil {
					t.Errorf("%s on kind %d (parent %v): mask %v, Match %v %v", src, n.Kind, n.Parent != nil, got, want, err)
				}
			}
		}
	}
	for _, src := range kindOnly {
		check(src, true)
	}
	for _, src := range general {
		check(src, false)
	}
	// The usual identity rule, on every kind.
	p, _ := ParsePattern("@*|node()")
	mask, _ := p.KindMask()
	for _, n := range nodes {
		ok, _ := p.Match(n, &Context{})
		want := n.Kind != xmltree.KindDocument && n.Kind != xmltree.KindNamespace
		if ok != want || mask&(1<<n.Kind) != 0 != want {
			t.Errorf("@*|node() on kind %d: %v, want %v", n.Kind, ok, want)
		}
	}
}

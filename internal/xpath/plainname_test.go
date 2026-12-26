package xpath

import (
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

type plainNS map[string]string

func (m plainNS) ResolveNS(prefix string) (string, bool) { u, ok := m[prefix]; return u, ok }

// TestPlainNameMatchesGeneral checks that a plain name test decided once for
// a step (decidePlainName, the loops of appendMatches and
// collectDescendantsPlain) answers for every node what matchNameTestC
// answers, errors included, over every shape of name test and axis.
func TestPlainNameMatchesGeneral(t *testing.T) {
	const ns1, ns2 = "urn:one", "urn:two"
	nodes := []*xmltree.Node{
		{Kind: xmltree.KindElement, NameRef: &xmltree.Name{Local: "a"}},
		{Kind: xmltree.KindElement, NameRef: &xmltree.Name{Local: "b"}},
		{Kind: xmltree.KindElement, NameRef: &xmltree.Name{Space: ns1, Local: "a"}},
		{Kind: xmltree.KindElement, NameRef: &xmltree.Name{Space: ns2, Local: "a"}},
		{Kind: xmltree.KindElement, NameRef: &xmltree.Name{Space: ns2, Local: "b"}},
		{Kind: xmltree.KindAttribute, NameRef: &xmltree.Name{Local: "a"}},
		{Kind: xmltree.KindAttribute, NameRef: &xmltree.Name{Space: ns1, Local: "a"}},
		{Kind: xmltree.KindNamespace, NameRef: &xmltree.Name{Local: "a"}},
		{Kind: xmltree.KindNamespace, NameRef: &xmltree.Name{Local: "p"}},
		{Kind: xmltree.KindText},
		{Kind: xmltree.KindComment},
		{Kind: xmltree.KindPI, NameRef: &xmltree.Name{Local: "a"}},
		{Kind: xmltree.KindDocument},
	}
	tests := []NodeTest{
		{Kind: testName, AnyName: true},
		{Kind: testName, Local: "a"},
		{Kind: testName, Local: "b"},
		{Kind: testName, Local: "c"},
		{Kind: testName, WildNS: true, Local: "a"},
		{Kind: testName, WildNS: true, Local: "c"},
		{Kind: testName, Braced: true, URI: ns1, Local: "a"},
		{Kind: testName, Braced: true, URI: "", Local: "a"},
		{Kind: testName, Braced: true, URI: ns2, AnyName: true},
		{Kind: testName, Prefix: "p", Local: "a"},
		{Kind: testName, Prefix: "p", AnyName: true},
		{Kind: testName, Prefix: "q", Local: "a"},
		{Kind: testName, Prefix: "unbound", Local: "a"},
		{Kind: testName, Prefix: "xml", Local: "a"},
	}
	ctxs := []*Context{
		{NS: plainNS{"p": ns1, "q": ns2}},
		{NS: plainNS{"p": ns1, "q": ns2}, DefaultElemNS: ns2},
		{DefaultElemNS: ns1},
		{},
	}
	for ci, ctx := range ctxs {
		for _, axis := range []string{"child", "attribute", "namespace", "descendant", "descendant-or-self", "self"} {
			for ti := range tests {
				tt := &tests[ti]
				pn, perr := decidePlainName(tt, axis, ctx, nil)
				for ni, n := range nodes {
					want, werr := matchNameTestC(tt, axis, n, ctx, nil)
					if perr != nil {
						// The general matcher reports the error only for a
						// node of the axis's principal kind; the plain
						// decision reports it for the step. Where the
						// general one errs, the plain one must too.
						if werr != nil && perr.Error() != werr.Error() {
							t.Errorf("ctx %d axis %s test %+v node %d: error %v, plain %v", ci, axis, *tt, ni, werr, perr)
						}
						continue
					}
					if werr != nil {
						t.Errorf("ctx %d axis %s test %+v node %d: general errs %v, plain decided", ci, axis, *tt, ni, werr)
						continue
					}
					got := n.Kind == pn.kind && (!pn.noNS || len(n.Space()) == 0) && (!pn.cmpURI || n.Space() == pn.uri) && (!pn.cmpLocal || n.Local() == pn.local)
					if got != want {
						t.Errorf("ctx %d axis %s test %+v node %d: general %v, plain %v", ci, axis, *tt, ni, want, got)
					}
				}
			}
		}
	}
}

// TestCollectDescendantsPlainMatchesGeneral checks the plain descendant walk
// against the general one over a small tree and every test shape above.
func TestCollectDescendantsPlainMatchesGeneral(t *testing.T) {
	const ns1 = "urn:one"
	doc := &xmltree.Node{Kind: xmltree.KindDocument}
	add := func(p *xmltree.Node, c *xmltree.Node) *xmltree.Node {
		c.Parent = p
		p.Children = append(p.Children, c)
		return c
	}
	root := add(doc, &xmltree.Node{Kind: xmltree.KindElement, NameRef: &xmltree.Name{Local: "a"}})
	add(root, &xmltree.Node{Kind: xmltree.KindText, Value: "t"})
	b := add(root, &xmltree.Node{Kind: xmltree.KindElement, NameRef: &xmltree.Name{Space: ns1, Local: "b"}})
	add(b, &xmltree.Node{Kind: xmltree.KindElement, NameRef: &xmltree.Name{Local: "a"}})
	add(b, &xmltree.Node{Kind: xmltree.KindComment})
	add(root, &xmltree.Node{Kind: xmltree.KindElement, NameRef: &xmltree.Name{Space: ns1, Local: "a"}})
	add(root, &xmltree.Node{Kind: xmltree.KindPI, NameRef: &xmltree.Name{Local: "a"}})
	ctx := &Context{NS: plainNS{"p": ns1}}
	tests := []NodeTest{
		{Kind: testName, AnyName: true},
		{Kind: testName, Local: "a"},
		{Kind: testName, WildNS: true, Local: "a"},
		{Kind: testName, Braced: true, URI: ns1, Local: "b"},
		{Kind: testName, Prefix: "p", AnyName: true},
		{Kind: testName, Prefix: "unbound", Local: "a"},
		{Kind: testNode},
		{Kind: testText},
	}
	for _, start := range []*xmltree.Node{doc, root, b} {
		for ti := range tests {
			tt := &tests[ti]
			var want, got NodeSet
			werr := collectDescendantsGeneral(start, tt, "descendant", ctx, nil, &want)
			gerr := collectDescendantsFiltered(start, tt, "descendant", ctx, nil, &got)
			if (werr == nil) != (gerr == nil) || (werr != nil && werr.Error() != gerr.Error()) {
				t.Errorf("test %+v: general err %v, fused err %v", *tt, werr, gerr)
				continue
			}
			if len(want) != len(got) {
				t.Errorf("test %+v: general %d nodes, fused %d", *tt, len(want), len(got))
				continue
			}
			for i := range want {
				if want[i] != got[i] {
					t.Errorf("test %+v: node %d differs", *tt, i)
				}
			}
		}
	}
}

// TestStepPlainNameCacheFollowsTheDefaultNamespace checks that a step's
// cached plain name test (stepPlainName) answers for the default element
// namespace it was decided under and is decided afresh under another: the
// same step evaluated under two namespaces selects what each one selects.
func TestStepPlainNameCacheFollowsTheDefaultNamespace(t *testing.T) {
	doc, err := xmltree.Parse(`<r><a/><a xmlns="urn:d"/><a xmlns="urn:e"/></r>`)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Parse("a")
	if err != nil {
		t.Fatal(err)
	}
	root := doc.Children[0]
	for round := 0; round < 3; round++ {
		for _, dns := range []string{"", "urn:d", "urn:e", ""} {
			v, err := p.Eval(&Context{Node: root, DefaultElemNS: dns})
			if err != nil {
				t.Fatal(err)
			}
			ns := v.(NodeSet)
			if len(ns) != 1 || ns[0].Space() != dns {
				t.Fatalf("round %d, default namespace %q: selected %d nodes, first in %q", round, dns, len(ns), ns[0].Space())
			}
		}
	}
	st := p.root.(*PathExpr).Steps[0]
	if st.pnState.Load() != 1 || st.pnDNS != "" {
		t.Fatalf("cache state %d for namespace %q, want the first decision kept", st.pnState.Load(), st.pnDNS)
	}
}

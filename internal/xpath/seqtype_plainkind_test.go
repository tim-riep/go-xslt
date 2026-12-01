package xpath

import (
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// matchesSeqType tests the nodes of a set against a kind-and-name test
// (plainKind) by kind and expanded name alone; this checks that answer
// against matchesItemType's, node by node and for whole sets, over name
// forms, namespaces, the default element namespace and node kinds.
func TestPlainKindMatchesGeneral(t *testing.T) {
	doc, err := xmltree.Parse(`<r xmlns:p="u1"><a/><p:a/><b x="1" p:y="2"/><a xmlns="u2" x="3"/>text<!--c--><?pi x?></r>`)
	if err != nil {
		t.Fatal(err)
	}
	var all NodeSet
	var walk func(n *xmltree.Node)
	walk = func(n *xmltree.Node) {
		all = append(all, n)
		for _, a := range n.Attrs {
			all = append(all, a)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(doc)
	if len(all) < 10 {
		t.Fatalf("only %d nodes", len(all))
	}
	types := []string{
		"node()*", "element()*", "element(*)*", "element(a)*", "element(p:a)*", "element(Q{u1}a)*",
		"element(Q{}a)*", "element(Q{u2}a)*", "element(a, xs:untyped)*", "element(a, xs:string)*",
		"attribute()*", "attribute(*)*", "attribute(x)*", "attribute(p:y)*", "attribute(Q{u1}y)*",
		"attribute(Q{}x)*", "item()*", "text()*", "comment()*", "element(zz:a)*", "attribute(zz:y)*",
		"element(b)+", "element(a)?", "document-node()*", "element(*, xs:untyped)*",
	}
	ns := testNSMap{"p": "u1", "xs": nsXS}
	for _, dns := range []string{"", "u2", "u1"} {
		ctx := &Context{NS: ns, DefaultElemNS: dns}
		for _, src := range types {
			st, err := parseSeqTypeStringWithSchema(src, nil)
			if err != nil {
				t.Fatalf("%s: %v", src, err)
			}
			want := true
			for _, nd := range all {
				one := matchesItemType(st.Item, nd, ctx)
				want = want && one
				if got := matchesSeqType(st, NodeSet{nd}, ctx); got != one {
					t.Errorf("dns=%q %s on %v %s: set %v, item %v", dns, src, nd.Kind, nd.Name.Local, got, one)
				}
			}
			if got := matchesSeqType(st, all, ctx); got != want {
				t.Errorf("dns=%q %s on every node: %v, want %v", dns, src, got, want)
			}
			// The elements alone, where element tests can be true of all.
			var elems NodeSet
			wantE := true
			for _, nd := range all {
				if nd.Kind == xmltree.KindElement && nd.Name.Local == "a" {
					elems = append(elems, nd)
					wantE = wantE && matchesItemType(st.Item, nd, ctx)
				}
			}
			if got := matchesSeqType(st, elems, ctx); got != wantE {
				t.Errorf("dns=%q %s on the a elements: %v, want %v", dns, src, got, wantE)
			}
		}
	}
}

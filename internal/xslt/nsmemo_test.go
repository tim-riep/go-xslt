package xslt

import (
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestResolveNSMemoMatchesLookup pins evalEnv.ResolveNS with a memo (the
// evaluation scratch's nsMemo) to the element's LookupPrefix: prefixes bound
// and unbound, "xml", the empty prefix, a third prefix evicting, and the
// element changing under one memo.
func TestResolveNSMemoMatchesLookup(t *testing.T) {
	doc, err := xmltree.Parse(`<r xmlns:a="urn:a" xmlns:b="urn:b"><e xmlns:a="urn:a2" xmlns:c="urn:c"/><f xmlns:d="urn:d"/></r>`)
	if err != nil {
		t.Fatal(err)
	}
	r := doc.Children[0]
	els := []*xmltree.Node{r, r.Children[0], r.Children[1], nil}
	prefixes := []string{"a", "b", "c", "a", "d", "xml", "", "b", "a", "c", "c", "zz", "b"}
	var m nsMemo
	for round := 0; round < 3; round++ {
		for _, el := range els {
			env := &evalEnv{el: el, ns: &m}
			plain := &evalEnv{el: el}
			for _, p := range prefixes {
				gotURI, gotOK := env.ResolveNS(p)
				wantURI, wantOK := plain.ResolveNS(p)
				if gotURI != wantURI || gotOK != wantOK {
					t.Errorf("round %d el %v prefix %q: memo (%q, %v), lookup (%q, %v)", round, el, p, gotURI, gotOK, wantURI, wantOK)
				}
			}
		}
	}
}

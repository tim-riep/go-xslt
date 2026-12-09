package xslt

import (
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestWalkElementsNamedMatchesWalkElements pins the key index's named walk
// to walkElements with the name compared by the visitor: the same elements,
// in the same order, for a name in no namespace, in a default namespace and
// in a prefixed one, from the document and from an element.
func TestWalkElementsNamedMatchesWalkElements(t *testing.T) {
	doc, err := xmltree.Parse(`<r xmlns:p="urn:p"><a/><b><a x="1"><a/></a><p:a/><c><a/>t<!--c--><a><b/></a></c></b><d xmlns="urn:d"><a/><b><a/></b></d><a/></r>`)
	if err != nil {
		t.Fatal(err)
	}
	roots := []*xmltree.Node{doc, doc.Children[0], doc.Children[0].Children[1]}
	for _, root := range roots {
		for _, name := range []struct{ local, uri string }{{"a", ""}, {"a", "urn:p"}, {"a", "urn:d"}, {"b", ""}, {"r", ""}, {"zz", ""}} {
			var want, got []*xmltree.Node
			walkElements(root, func(n *xmltree.Node) {
				if n.Name.Local == name.local && n.Name.Space == name.uri {
					want = append(want, n)
				}
			})
			walkElementsNamed(root, name.local, name.uri, func(n *xmltree.Node) { got = append(got, n) })
			if len(got) != len(want) {
				t.Fatalf("root %s name {%s}%s: %d elements, want %d", root.Name.Local, name.uri, name.local, len(got), len(want))
			}
			for i := range got {
				if got[i] != want[i] {
					t.Errorf("root %s name {%s}%s: element %d differs", root.Name.Local, name.uri, name.local, i)
				}
			}
			if name.local == "a" && name.uri == "" && root == doc && len(want) != 6 {
				t.Errorf("corpus: %d plain a elements, want 6", len(want))
			}
		}
	}
}

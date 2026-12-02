package xmltree

import "testing"

// TestAppendAttrFrom checks AppendAttrFrom fills the node SetAttrFrom fills
// for an attribute the element does not have yet.
func TestAppendAttrFrom(t *testing.T) {
	var a NodeAlloc
	el := &Node{Kind: KindElement, Name: Name{Local: "e"}}
	x := el.AppendAttrFrom(&a, Name{Local: "x"}, "1")
	y := el.AppendAttrFrom(&a, Name{Local: "y", Space: "urn:n", Prefix: "p"}, "2")
	if len(el.Attrs) != 2 || el.Attrs[0] != x || el.Attrs[1] != y {
		t.Fatalf("attrs %v", el.Attrs)
	}
	if x.Parent != el || x.Kind != KindAttribute || x.Value != "1" || y.Name.Space != "urn:n" || y.Name.Prefix != "p" {
		t.Fatal("attribute node not filled")
	}
	el2 := &Node{Kind: KindElement, Name: Name{Local: "e"}}
	s := el2.SetAttrFrom(&a, Name{Local: "x"}, "1")
	if s.Name != x.Name || s.Value != x.Value || s.Kind != x.Kind || s.Parent != el2 {
		t.Fatal("differs from SetAttrFrom")
	}
}

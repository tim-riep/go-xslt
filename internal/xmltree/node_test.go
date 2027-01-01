package xmltree

import (
	"fmt"
	"strings"
	"testing"
)

func TestAttributesAreReplacedByName(t *testing.T) {
	k, pk := Name{Local: "k"}, Name{Space: "urn:p", Prefix: "p", Local: "k"}
	sets := map[string]func(*Node, *Name, string) *Node{
		"SetAttr":     func(n *Node, a *Name, v string) *Node { return n.SetAttr(*a, v) },
		"SetAttrRef":  (*Node).SetAttrRef,
		"SetAttrFrom": func(n *Node, a *Name, v string) *Node { return n.SetAttrFrom(&NodeAlloc{}, a, v) },
	}
	for name, set := range sets {
		n := NewElement(Name{Local: "e"})
		first := set(n, &k, "1")
		set(n, &pk, "2")
		other := k // equal, not the same
		if set(n, &other, "3") != first || set(n, &k, "4") != first {
			t.Errorf("%s: an attribute of the same name is another node", name)
		}
		if len(n.Attrs) != 2 || n.Attrs[0].Value != "4" || n.Attrs[1].Value != "2" || first.Parent != n {
			t.Errorf("%s: %d attributes", name, len(n.Attrs))
		}
	}
}

func TestChildIndex(t *testing.T) {
	doc, err := Parse("<a>" + strings.Repeat("<b/>", 20) + "</a>")
	if err != nil {
		t.Fatal(err)
	}
	numbered := doc.Children[0].Children
	var loose []*Node
	for range 20 {
		loose = append(loose, NewElement(Name{Local: "b"}))
	}
	for name, sibs := range map[string][]*Node{"numbered": numbered, "not numbered": loose, "few": numbered[:3]} {
		for i, n := range sibs {
			if got := ChildIndex(sibs, n); got != i {
				t.Errorf("%s: child %d is found at %d", name, i, got)
			}
		}
		if got := ChildIndex(sibs, doc.Children[0]); got != -1 {
			t.Errorf("%s: a stranger is found at %d", name, got)
		}
	}
}

func TestSearchInDocumentOrder(t *testing.T) {
	doc, _ := Parse("<a><b/><c/><d/></a>")
	kids := doc.Children[0].Children
	other, _ := Parse("<a/>")
	some := []*Node{kids[0], kids[2]}
	if !Ascending(some) || Ascending([]*Node{kids[2], kids[0]}) || Ascending([]*Node{kids[0], other}) || Ascending(nil) {
		t.Error("Ascending")
	}
	if !FindAscending(some, kids[2]) || FindAscending(some, kids[1]) || FindAscending(some, other) {
		t.Error("FindAscending")
	}
	if n, ok := CountBefore(some, kids[1]); n != 1 || !ok {
		t.Error("CountBefore: ", n, ok)
	}
	if _, ok := CountBefore(some, other); ok {
		t.Error("CountBefore knows a node of another tree")
	}
	if n, ok := CountBefore(nil, other); n != 0 || !ok {
		t.Error("CountBefore of no nodes: ", n, ok)
	}
	if !kids[0].Before(kids[1]) || kids[1].Before(kids[0]) {
		t.Error("Before")
	}
}

func TestInScopeNamespaces(t *testing.T) {
	doc, _ := Parse("<a xmlns='urn:d' xmlns:p='urn:p'><b xmlns:p='urn:q'><c/></b></a>")
	b := doc.Children[0].Children[0]
	c := b.Children[0]
	look := func(n *Node, p string) string {
		uri, ok := n.LookupPrefix(p)
		return fmt.Sprint(uri, " ", ok)
	}
	if look(c, "p") != "urn:q true" || look(c, "") != "urn:d true" || look(c, "x") != " false" ||
		look(c, "xml") != "http://www.w3.org/XML/1998/namespace true" {
		t.Error(look(c, "p"), look(c, ""), look(c, "x"), look(c, "xml"))
	}
	if ns := c.InScopeNamespaces(); len(ns) != 2 || ns["p"] != "urn:q" || ns[""] != "urn:d" {
		t.Error(ns)
	}
	// inherit-namespaces="no" keeps out the declarations of the parent.
	b.SetNSBarrier(true)
	if ns := c.InScopeNamespaces(); len(ns) != 2 || ns[""] != "" || ns["p"] != "urn:q" || look(c, "") != " false" || look(c, "p") != "urn:q true" {
		t.Error("below the barrier: ", ns)
	}
	// ... and not those of the ancestors above it, unless the parent hides them.
	doc, _ = Parse("<a xmlns:p='urn:p' xmlns:q='urn:q'><b xmlns:p='urn:p'><c/></b></a>")
	c = doc.Children[0].Children[0].Children[0]
	c.SetNSBarrier(true)
	if ns := c.InScopeNamespaces(); ns["p"] != "" || ns["q"] != "urn:q" || look(c, "p") != " false" || look(c, "q") != "urn:q true" {
		t.Error("two levels above the barrier: ", ns)
	}
}

// A copy of a node has the type information of its original, none included.
func TestCopyTypeInfo(t *testing.T) {
	typ := &SchemaTypeName{Local: "t"}
	set := func(n *Node) {
		n.SetTypeAnno(5)
		n.SetIDKind(IDKindID)
		n.SetSchemaType(typ)
		n.SetNilled(true)
		n.SetListTyped(true)
		n.SetListItemType(typ)
		n.SetValueType(typ)
	}
	info := func(n *Node) string {
		return fmt.Sprint(n.TypeAnno(), n.IDKind(), n.SchemaType() == typ, n.Nilled(), n.ListTyped(), n.ListItemType() == typ, n.ValueType() == typ)
	}
	typed, plain, dst := NewText("a"), NewText("b"), NewText("c")
	set(typed)
	CopyTypeInfo(dst, typed)
	if info(dst) != info(typed) || info(typed) != fmt.Sprint(5, IDKindID, true, true, true, true, true) {
		t.Error("copied: ", info(dst))
	}
	dst.SetRaw(true)
	CopyTypeInfo(dst, plain)
	if info(dst) != info(plain) || !dst.Raw() {
		t.Error("cleared: ", info(dst), dst.Raw())
	}
	CopyTypeInfo(plain, dst)
	CopyTypeInfo(nil, typed)
	CopyTypeInfo(plain, nil)
	if info(plain) != info(NewText("")) {
		t.Error("nothing to copy: ", info(plain))
	}
}

// What a TreeAlloc hands out is zeroed and separate, also beyond its slabs and
// when they are used again.
func TestTreeAlloc(t *testing.T) {
	var a TreeAlloc
	src := NewText("v")
	src.SetTypeAnno(3)
	for round := range 3 {
		a.Reset(2, 3, 2)
		for i := range 4 {
			n := a.Node()
			if n.Kind != 0 || n.Value != "" || n.Parent != nil || n.TypeAnno() != 0 {
				t.Fatalf("round %d: node %d is not empty", round, i)
			}
			kids := a.Ptrs(2)
			if len(kids) != 0 || cap(kids) != 2 {
				t.Fatalf("round %d: a list of %d/%d", round, len(kids), cap(kids))
			}
			n.Children = append(kids, src, src)
			if i%2 == 1 {
				n.CopyIdentity(src)
			}
			a.Ext(n)
			if want := int32(3 * (i % 2)); n.TypeAnno() != want {
				t.Errorf("round %d: node %d has type %d, want %d", round, i, n.TypeAnno(), want)
			}
			if n.SetTypeAnno(9); src.TypeAnno() != 3 {
				t.Fatalf("round %d: node %d shares its extension", round, i)
			}
		}
		if a.Ptrs(0) != nil {
			t.Error("a list for nothing")
		}
	}
}

// The simple properties of a node are what was set, and nothing on a node none
// was set on.
func TestNodeProperties(t *testing.T) {
	n := NewText("x")
	n.SetSeqIndex(0)
	empty := &Node{Kind: KindDocument}
	if empty.SeqIndex() != 0 || empty.ListItemType() != nil || empty.ValueType() != nil || empty.Unparsed() != nil ||
		empty.KeepDocItems() || empty.NoDocURI() || empty.NSBarrier() || empty.QName() != (Name{}) || RootElement(empty) != nil {
		t.Error("a new node has properties")
	}
	n.SetSeqIndex(4)
	n.SetSynthCtx(true)
	n.SetKeepDocItems(true)
	n.SetNoDocURI(true)
	n.SetNSBarrier(true)
	if n.SeqIndex() != 4 || !n.SynthCtx() || !n.KeepDocItems() || !n.NoDocURI() || !n.NSBarrier() {
		t.Error("a property is lost")
	}
	if a := NewAtomicText("v"); !a.Atomic() {
		t.Error("NewAtomicText")
	} else if a.SetAtomic(false); a.Atomic() {
		t.Error("SetAtomic(false)")
	} else if a.SetAtomic(true); !a.Atomic() {
		t.Error("SetAtomic(true)")
	}
	if r := NewRawText("v"); !r.Raw() || r.Value != "v" {
		t.Error("NewRawText")
	}
	if c := NewCarrier(7); c.RealItem() != 7 || !c.SynthCtx() || c.Kind != KindText {
		t.Error("NewCarrier")
	}
	pi, _ := Parse("<a><?t d?></a>")
	if RootElement(pi.Children[0]) != pi.Children[0] || pi.Children[0].Children[0].StringValue() != "d" {
		t.Error("the string value of a processing instruction is its content")
	}
	if (&Node{Kind: Kind(99)}).StringValue() != "" {
		t.Error("a node of no kind has a string value")
	}
}

// §5.7.1 of XSLT 3.0 joins adjacent text nodes; what disable-output-escaping
// said of the first stays.
func TestFinishContentKeepsRaw(t *testing.T) {
	p := NewElement(Name{Local: "p"})
	raw := NewRawText("<")
	raw.SetSynthCtx(true)
	raw.SetAtomic(true)
	for _, c := range []*Node{raw, NewElement(Name{Local: "e"}), NewText(""), NewText("a"), NewText("b")} {
		p.Append(c)
	}
	FinishContent(p)
	if len(p.Children) != 3 || !p.Children[0].Raw() || p.Children[0].Atomic() || p.Children[2].Value != "ab" || !p.Finished() {
		t.Errorf("%d children, raw %v, last %q", len(p.Children), p.Children[0].Raw(), p.Children[len(p.Children)-1].Value)
	}
}

// Names in more namespaces than the table of names keeps for one.
func TestOneNameManyNamespaces(t *testing.T) {
	var b strings.Builder
	b.WriteString("<r>")
	for round := range 2 {
		for i := range 40 {
			fmt.Fprintf(&b, "<e xmlns='urn:%d' n='%d'/>", i, i+round*0)
		}
	}
	b.WriteString("</r>")
	doc, err := Parse(b.String())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []*Node{doc, streamAll(t, b.String())} {
		for _, e := range n.Children[0].Children {
			if e.Local() != "e" || e.Space() != "urn:"+e.Attrs[0].Value {
				t.Fatalf("element %s has the namespace %s", e.Attrs[0].Value, e.Space())
			}
		}
	}
}

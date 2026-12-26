package xmltree

import "testing"

// TestNSList checks that an element with a shared list of declarations is, to
// whoever looks at it, one with namespace nodes of its own, and that nothing
// done to it reaches the list.
func TestNSList(t *testing.T) {
	list := NewNSList([]Name{{Local: "p", Space: "u1"}, {Local: "q", Space: "u2"}})
	build := func() (*Node, *Node) {
		doc, el := &Node{Kind: KindDocument}, NewElement(Name{Local: "e"})
		doc.Append(el)
		el.DeclareNS(list)
		el.SetAttr(Name{Local: "a"}, "1")
		AssignOrder(doc)
		return doc, el
	}
	intact := func(what string) {
		t.Helper()
		if len(list.e.NS) != 2 || !list.e.shared || list.e.NSBarrier || list.e.TypeAnno != 0 {
			t.Fatalf("%s changed the list", what)
		}
		for i, u := range []string{"u1", "u2"} {
			if ns := list.e.NS[i]; ns.Parent != nil || ns.order != 0 || ns.tree != 0 || ns.Value != u {
				t.Fatalf("%s changed node %d of the list: %+v", what, i, ns)
			}
		}
	}
	intact("numbering a tree")

	_, el := build()
	if el.Attrs[0].Order() != el.Order()+3 {
		t.Errorf("no room for the namespace nodes: element %d, attribute %d", el.Order(), el.Attrs[0].Order())
	}
	own := el.OwnNSDecls()
	for i, ns := range own {
		if ns.Parent != el || ns.Order() != el.Order()+1+i || ns.Tree() != el.Tree() {
			t.Errorf("node %d: parent %v, order %d", i, ns.Parent, ns.Order())
		}
	}
	if again := el.OwnNSDecls(); again[0] != own[0] || el.NSDecls()[1] != own[1] {
		t.Error("the nodes are not the same ones the second time")
	}
	own[0].Value = "x"
	intact("writing to an own node")

	for what, change := range map[string]func(*Node){
		"AddNS":        func(n *Node) { n.AddNS(&Node{Kind: KindNamespace, NameRef: &Name{Local: "r"}, Value: "u3", Parent: n}) },
		"SetNSBarrier": func(n *Node) { n.SetNSBarrier(true) },
		"SetTypeAnno":  func(n *Node) { n.SetTypeAnno(3) },
		"SetNSDecls":   func(n *Node) { n.SetNSDecls(nil) },
		"CopyTypeInfo": func(n *Node) { src := NewElement(Name{}); src.SetTypeAnno(4); CopyTypeInfo(n, src) },
		"no type info": func(n *Node) { CopyTypeInfo(n, NewElement(Name{})) },
		"OwnScope":     func(n *Node) { n.OwnScope(n) },
		"TreeAlloc": func(n *Node) {
			var a TreeAlloc
			a.Reset(1, 0, 1)
			cp := a.Node()
			cp.CopyIdentity(n)
			a.Ext(cp)
			cp.SetTypeAnno(5)
			cp.OwnNSDecls()[0].Value = "y"
			if n.TypeAnno() != 0 || !n.SharesNS() {
				t.Error("a copy changed its original")
			}
		},
		"CopyIdentity": func(n *Node) {
			cp := &Node{}
			cp.CopyIdentity(n)
			if cp.OwnNSDecls()[0].Parent != cp || !n.SharesNS() {
				t.Error("the copy's nodes are not its own")
			}
		},
	} {
		_, el := build()
		change(el)
		intact(what)
	}

	_, el = build()
	el.AddNS(&Node{Kind: KindNamespace, NameRef: &Name{Local: "r"}, Value: "u3", Parent: el})
	if got := el.InScopeNamespaces(); len(got) != 3 || got["p"] != "u1" || got["r"] != "u3" {
		t.Errorf("in scope after AddNS: %v", got)
	}
	cp := NewElement(Name{Local: "e"})
	if el.Declares(list) || cp.ShareNSOf(el) {
		t.Error("an element with nodes of its own passes for one with the list")
	}
	_, el = build()
	if !cp.ShareNSOf(el) || !cp.Declares(list) {
		t.Error("the copy does not have the list")
	}
}

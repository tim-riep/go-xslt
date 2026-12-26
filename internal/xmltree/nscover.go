package xmltree

// A copy of an element carries every namespace in scope for the original
// (XSLT 3.0 §11.9.1). When a whole document is copied element by element,
// each one would declare again what the copy of its parent declares: with
// eight namespaces on the root, nine nodes for every element. So the copy
// that got the list is marked as a cover, and a copy below it whose original
// has the same namespaces in scope declares none and is marked "above":
// it inherits them from the cover, through elements marked the same way.
// None of them is an inheritance barrier or changes its declarations once it
// has children, so what is in scope is what it was with a list for each.
// Whoever takes such an element out of its tree, or asks what it declares
// itself, reads ScopeDecls.

// MarkNSCover marks n, which declares every namespace in scope for its
// original.
func (n *Node) MarkNSCover() { n.flags |= nodeFlagNSCover }

// MarkNSAbove marks n, which has parent as its parent and gets the
// namespaces in scope for its original from parent's cover.
func (n *Node) MarkNSAbove(parent *Node) {
	n.flags |= nodeFlagNSAbove
	n.Parent = parent
}

// CopyNSMarks gives n, the copy of an element put into the copy of its
// parent, the marks of src.
func (n *Node) CopyNSMarks(src *Node) {
	n.flags |= src.flags & (nodeFlagNSCover | nodeFlagNSAbove)
}

// NSAbove reports whether n was marked by MarkNSAbove.
func (n *Node) NSAbove() bool { return n.flags&nodeFlagNSAbove != 0 }

// NSCover returns the cover a copy put into n would inherit from: n itself
// or the one n gets its namespaces from; nil when there is none.
func (n *Node) NSCover() *Node {
	for n != nil && n.flags&nodeFlagNSAbove != 0 {
		n = n.Parent
	}
	if n == nil || n.flags&nodeFlagNSCover == 0 {
		return nil
	}
	return n
}

// ScopeDecls returns the namespace nodes n declares, or would declare had it
// not been marked by MarkNSAbove. (Such an element has no declarations of
// its own: AddNS gives it its scope first.)
func (n *Node) ScopeDecls() []*Node {
	if c := n; n.flags&nodeFlagNSAbove != 0 {
		if c = n.NSCover(); c != nil {
			return c.NSDecls()
		}
	}
	return n.NSDecls()
}

// OwnScope makes n declare the ScopeDecls of src itself: src is n, or the
// element n is a copy of, outside src's tree.
func (n *Node) OwnScope(src *Node) {
	c := src
	if src.NSAbove() {
		if c = src.NSCover(); c == nil {
			c = src
		}
	}
	n.flags = n.flags&^nodeFlagNSAbove | nodeFlagNSCover
	if n.ShareNSOf(c) {
		return
	}
	from := c.NSDecls()
	nodes := make([]Node, len(from))
	out := make([]*Node, len(from))
	for i, ns := range from {
		nodes[i] = Node{Kind: KindNamespace, NameRef: ns.NameRef, Value: ns.Value, Parent: n}
		out[i] = &nodes[i]
	}
	n.SetNSDecls(out)
}

// foreignDefault reports whether uri cannot be the default namespace of n,
// whose own name has no prefix and is in another namespace or in none. (An
// element built under a parent with a default namespace may seem to inherit
// it.)
func (n *Node) foreignDefault(uri string) bool {
	return n.Prefix() == "" && n.Space() != uri
}

// An NSList is a list of namespace declarations that any number of elements
// share: the instances of a literal result element, the copies of the elements
// of one scope. It is immutable, and of use to concurrent runs. An element that
// is asked for its namespace NODES, or gets another one, takes a list of its own
// (OwnNSDecls); most never are.
type NSList struct{ e nodeExt }

// NewNSList returns the list of the given declarations, the prefix of each in
// Local and the URI in Space.
func NewNSList(decls []Name) *NSList {
	l := &NSList{e: nodeExt{shared: true, nsShared: true, NS: make([]*Node, len(decls))}}
	nodes, names := make([]Node, len(decls)), make([]Name, len(decls))
	for i, d := range decls {
		names[i].Local = d.Local
		nodes[i].Kind, nodes[i].NameRef, nodes[i].Value = KindNamespace, &names[i], d.Space
		l.e.NS[i] = &nodes[i]
	}
	return l
}

// DeclareNS makes n declare l and nothing else.
func (n *Node) DeclareNS(l *NSList) {
	if n.extPtr == nil || n.extPtr.shared {
		n.extPtr = &l.e
		return
	}
	n.extPtr.NS, n.extPtr.nsShared = l.e.NS, true
}

// Declares reports whether n declares l and nothing else.
func (n *Node) Declares(l *NSList) bool {
	decls := n.NSDecls()
	if len(decls) != len(l.e.NS) {
		return false
	}
	if n.SharesNS() && len(decls) > 0 && decls[0] == l.e.NS[0] {
		return true
	}
	for i, d := range l.e.NS {
		if decls[i].NameRef.Local != d.NameRef.Local || decls[i].Value != d.Value {
			return false
		}
	}
	return true
}

// SharesNS reports whether the declarations of n are those of an NSList.
func (n *Node) SharesNS() bool { return n.extPtr != nil && n.extPtr.nsShared }

// ShareNSOf makes n, which declares nothing, declare what src does, if that is
// an NSList: false says that n needs nodes of its own.
func (n *Node) ShareNSOf(src *Node) bool {
	if !src.SharesNS() {
		return false
	}
	if src.extPtr.shared && (n.extPtr == nil || n.extPtr.shared) {
		n.extPtr = src.extPtr
		return true
	}
	e := n.ext()
	e.NS, e.nsShared = src.extPtr.NS, true
	return true
}

// OwnNSDecls returns the namespace nodes n declares as nodes of its own, with
// their place in document order: they are the same ones from then on.
func (n *Node) OwnNSDecls() []*Node {
	if !n.SharesNS() {
		return n.NSDecls()
	}
	// The extension may be that of the element n is a copy of (CopyIdentity).
	n.CloneExt()
	e := n.extPtr
	nodes, own := make([]Node, len(e.NS)), make([]*Node, len(e.NS))
	for i, ns := range e.NS {
		nodes[i] = Node{Kind: KindNamespace, NameRef: ns.NameRef, Value: ns.Value, Parent: n}
		if n.tree != 0 {
			nodes[i].order, nodes[i].tree = n.order+1+int32(i), n.tree
		}
		own[i] = &nodes[i]
	}
	e.NS, e.nsShared = own, false
	return own
}

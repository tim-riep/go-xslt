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
	from := src.ScopeDecls()
	n.flags = n.flags&^nodeFlagNSAbove | nodeFlagNSCover
	nodes := make([]Node, len(from))
	out := make([]*Node, len(from))
	for i, ns := range from {
		nodes[i] = Node{Kind: KindNamespace, Name: ns.Name, Value: ns.Value, Parent: n}
		out[i] = &nodes[i]
	}
	n.SetNSDecls(out)
}

// foreignDefault reports whether uri cannot be the default namespace of n,
// whose own name has no prefix and is in another namespace or in none. (An
// element built under a parent with a default namespace may seem to inherit
// it.)
func (n *Node) foreignDefault(uri string) bool {
	return n.Name.Prefix == "" && n.Name.Space != uri
}

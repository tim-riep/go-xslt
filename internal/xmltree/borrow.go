package xmltree

// Borrow gives el, an element without content, the attributes and children of src:
// the nodes themselves, whose Parent stays src. A result tree that is only written
// out needs no copy of what it takes over from a source tree. Nobody may change
// anything below el, nor its lists, and nobody may go up from there.
func (n *Node) Borrow(src *Node) {
	n.Attrs, n.Children = src.Attrs[:len(src.Attrs):len(src.Attrs)], src.Children[:len(src.Children):len(src.Children)]
	n.flags |= nodeFlagBorrowed
}

// Borrowed reports whether n has the content of another element (Borrow).
func (n *Node) Borrowed() bool { return n.flags&nodeFlagBorrowed != 0 }

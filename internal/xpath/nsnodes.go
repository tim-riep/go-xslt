package xpath

import "github.com/tim-riep/go-xslt/internal/xmltree"

// The namespace nodes of an element (XDM 3.1 §6.4). Those an element inherits
// stand in no tree: they are made whenever the namespace axis asks for them, so
// there may be several *Node for one node. Which one it is, its element and its
// prefix say; whoever asks whether two nodes are identical uses sameNode or a
// nodeSet, never the pointers alone.

// inheritedNS reports whether n is a namespace node made for the axis. (Those
// declared on an element are part of its tree, and there is one of each.)
func inheritedNS(n *xmltree.Node) bool {
	return n.Kind == xmltree.KindNamespace && n.Tree() == 0 && n.Parent != nil
}

// sameNode reports whether a and b are the same node.
func sameNode(a, b *xmltree.Node) bool {
	return a == b || a.Kind == xmltree.KindNamespace && b.Kind == xmltree.KindNamespace &&
		a.Parent != nil && a.Parent == b.Parent && a.Local() == b.Local()
}

// nodeSet is a set of nodes by their identity.
type nodeSet struct {
	nodes map[*xmltree.Node]bool
	ns    map[nsID]bool // the inherited namespace nodes
}

type nsID struct {
	el     *xmltree.Node
	prefix string
}

// add puts n into the set and reports whether it was not there.
func (s *nodeSet) add(n *xmltree.Node) bool {
	if inheritedNS(n) {
		id := nsID{n.Parent, n.Local()}
		if s.ns[id] {
			return false
		}
		if s.ns == nil {
			s.ns = map[nsID]bool{}
		}
		s.ns[id] = true
		return true
	}
	if s.nodes[n] {
		return false
	}
	s.nodes[n] = true
	return true
}

func (s *nodeSet) has(n *xmltree.Node) bool {
	if inheritedNS(n) {
		return s.ns[nsID{n.Parent, n.Local()}]
	}
	return s.nodes[n]
}

func newNodeSet(n int) *nodeSet { return &nodeSet{nodes: make(map[*xmltree.Node]bool, n)} }

// NamespaceNodes returns the nodes on the namespace axis of n, for a host that
// must enumerate every node of a tree (the index of an xsl:key whose match
// pattern may be namespace-node(): key-087/090).
func NamespaceNodes(n *xmltree.Node) []*xmltree.Node { return namespaceNodes(n) }

// namespaceNodes returns the namespace axis of n (XDM 3.1 §6.4): one namespace
// node for every binding IN SCOPE (the innermost declaration of a prefix wins,
// an xmlns=""/xmlns:p="" undeclaration removes it) and one for the xml prefix —
// not merely the declarations on n (Axes118: 6 on the auction root,
// fn-innermost-017: 69 over the whole tree). A binding declared on n itself is
// n's own node; an inherited one gets a node whose parent is n, so the
// namespace nodes of two elements are distinct (Axes122).
func namespaceNodes(n *xmltree.Node) NodeSet {
	if n.Kind != xmltree.KindElement {
		return nil
	}
	var few [8]string
	seen := few[:0] // the prefixes decided, declared or undeclared
	decided := func(prefix string) bool {
		for _, p := range seen {
			if p == prefix {
				return true
			}
		}
		seen = append(seen, prefix)
		return false
	}
	var out NodeSet
	for cur, hidden := n, false; cur != nil && cur.Kind == xmltree.KindElement; cur, hidden = cur.Parent, cur.NSBarrier() {
		for _, ns := range axisDecls(n, cur, hidden) {
			if decided(ns.Local()) || ns.Value == "" || hidden {
				continue // (without a value: an undeclaration, no namespace node)
			}
			if cur == n {
				out = append(out, ns)
			} else {
				out = append(out, n.NewInheritedNamespace(ns.Local(), ns.Value))
			}
		}
		if cur.Space() == "" {
			decided("") // no default namespace, as InScopeNamespaces has it
		}
	}
	if !decided("xml") {
		out = append(out, n.NewInheritedNamespace("xml", xmlNamespaceURI))
	}
	return out
}

// axisDecls are the declarations of cur that count for the namespace axis of n,
// cur being n or above it.
func axisDecls(n, cur *xmltree.Node, hidden bool) []*xmltree.Node {
	switch {
	case cur == n:
		return n.OwnNSDecls()
	case hidden:
		return cur.ScopeDecls()
	}
	return cur.NSDecls()
}

// nsBefore reports whether a precedes b, two namespace nodes of one element, on
// its namespace axis: the order between them is for the implementation to choose
// (XDM 3.1 §2.4), but it must be one.
func nsBefore(a, b *xmltree.Node) bool {
	pa, pb := a.Local(), b.Local()
	if pa == pb {
		return false
	}
	n := a.Parent
	for cur, hidden := n, false; cur != nil && cur.Kind == xmltree.KindElement; cur, hidden = cur.Parent, cur.NSBarrier() {
		for _, ns := range axisDecls(n, cur, hidden) {
			switch ns.Local() {
			case pa:
				return true
			case pb:
				return false
			}
		}
	}
	return pa < pb // (not on the axis, or the xml prefix, which nothing declares)
}

package xpath

import (
	"cmp"
	"slices"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// fn:id, fn:element-with-id and fn:idref search the whole tree of their
// target node, so following every reference of a document (id(@linkend) for
// each cross reference) was quadratic. A run remembers the last few trees
// searched (on its ArgStack), and the second search of one indexes it: every
// ID with the element carrying it, every IDREF token with its attribute.
//
// The index is a function of the tree alone, and a tree does not change
// while an expression can reach it — but for a streamed document, which is
// never indexed. The first search stays the plain walk, which a single call
// is best served by.

// idHit is an element an ID leads to: one with an ID attribute, or one whose
// value is an ID (elem), for which fn:element-with-id answers its parent.
// seq numbers the hits in the order of the walk.
type idHit struct {
	n    *xmltree.Node
	seq  int32
	elem bool
}

type idIndex struct {
	root  *xmltree.Node
	built bool
	ids   map[string][]idHit
	refs  map[string][]idHit
}

// idIndexes are the trees searched last, replaced round-robin.
type idIndexes struct {
	ents [4]idIndex
	next int
}

// idIndexFor returns the index of root's tree when it has been searched
// before, building it the first time it is asked for again; nil otherwise.
func (s *ArgStack) idIndexFor(root *xmltree.Node) *idIndex {
	if s == nil || s.ids == nil || disableLazy {
		return nil
	}
	for i := range s.ids.ents {
		if e := &s.ids.ents[i]; e.root == root {
			if !e.built {
				e.build()
			}
			return e
		}
	}
	return nil
}

// idSearched records that root's tree has been searched by a walk.
func (s *ArgStack) idSearched(root *xmltree.Node) {
	if s == nil || s.treesReused || disableLazy || root.Streamed() || len(root.Children) == 0 {
		return
	}
	if s.ids == nil {
		s.ids = new(idIndexes)
	}
	s.ids.ents[s.ids.next] = idIndex{root: root}
	s.ids.next = (s.ids.next + 1) % len(s.ids.ents)
}

func (e *idIndex) build() {
	e.built = true
	e.ids, e.refs = map[string][]idHit{}, map[string][]idHit{}
	seq := int32(0)
	hit := func(m map[string][]idHit, id string, n *xmltree.Node, elem bool) {
		seq++
		m[id] = append(m[id], idHit{n: n, seq: seq, elem: elem})
	}
	var walk func(n *xmltree.Node)
	walk = func(n *xmltree.Node) {
		for _, at := range n.Attrs {
			if isIDAttr(at) {
				hit(e.ids, strings.TrimSpace(at.Value), n, false)
			}
			if k := at.IDKind(); k == xmltree.IDKindIDREF || k == xmltree.IDKindIDREFS {
				for _, tok := range strings.Fields(at.Value) {
					hit(e.refs, tok, at, false)
				}
			}
		}
		if n.Kind == xmltree.KindElement && isIDElem(n) {
			hit(e.ids, strings.TrimSpace(n.StringValue()), n, true)
		}
		for _, ch := range n.Children {
			walk(ch)
		}
	}
	walk(e.root)
}

// lookup is idLookup's answer for the wanted IDs, a set of its own.
func (e *idIndex) lookup(want map[string]bool, identified bool) NodeSet {
	var out NodeSet
	for _, h := range hitsOf(e.ids, want) {
		switch {
		case !h.elem || !identified:
			out = append(out, h.n)
		case h.n.Parent != nil && h.n.Parent.Kind == xmltree.KindElement:
			out = append(out, h.n.Parent)
		}
	}
	return out.normalize()
}

// lookupRefs is fnIdref's answer for the wanted values.
func (e *idIndex) lookupRefs(want map[string]bool) NodeSet {
	var out NodeSet
	for _, h := range hitsOf(e.refs, want) {
		out = append(out, h.n)
	}
	return out.normalize()
}

// hitsOf lists the hits of the wanted values in the order the walk found
// them (a tree built at run time has no numbers to sort its nodes by).
func hitsOf(m map[string][]idHit, want map[string]bool) []idHit {
	if len(want) == 1 {
		for id := range want {
			return m[id]
		}
	}
	var hits []idHit
	for id := range want {
		hits = append(hits, m[id]...)
	}
	slices.SortStableFunc(hits, func(a, b idHit) int { return cmp.Compare(a.seq, b.seq) })
	return hits
}

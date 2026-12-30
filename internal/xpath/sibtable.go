package xpath

import "github.com/tim-riep/go-xslt/internal/xmltree"

// tableMin (a constant but for the tests) is the number of children (or of selected ones to walk past) from
// which a table of them is made for a parent asked again.
var tableMin = 32

// childTable holds the children of one parent a child:: step's test selects:
// x[$i] in a loop over $i walked to the i-th from the first each time.
type childTable struct {
	step   *Step
	parent *xmltree.Node
	dns    string
	seen   int
	list   NodeSet // once made
}

// childAt answers the child step at positions lo to hi of cn from a table;
// ok is false when the children have to be walked.
func (s *ArgStack) childAt(step *Step, cn *xmltree.Node, ctx *Context, m *stepMatcher, lo, hi int) (part NodeSet, ok bool) {
	if s == nil || disableLazy || s.treesReused || ctx.PatternTop != nil {
		return nil, false
	}
	t := &s.child[0]
	if t.step != step {
		s.child[0], s.child[1] = s.child[1], s.child[0]
	}
	if t.step != step || t.parent != cn || t.dns != ctx.DefaultElemNS {
		*t = childTable{step: step, parent: cn, dns: ctx.DefaultElemNS}
	}
	if t.seen++; t.seen < 3 {
		return nil, false
	}
	if t.list == nil {
		if unfinishedTree(cn) {
			return nil, false
		}
		t.list = make(NodeSet, 0, len(cn.Children))
		for _, c := range cn.Children {
			if m.match(c) {
				t.list = append(t.list, c)
			}
		}
	}
	if hi = min(hi, len(t.list)); lo > hi {
		return nil, true
	}
	if hi-lo >= tableMin {
		ctx.noteNodeCut(t.list)
	}
	return t.list[lo-1 : hi : hi], true
}

// normalized is ns in document order. A part of a parent's children is.
func (s *ArgStack) normalized(ns NodeSet) NodeSet {
	if s != nil && len(ns) >= tableMin && (within(s.child[0].list, ns) || within(s.child[1].list, ns)) {
		return ns
	}
	return ns.normalize()
}

// pathSiblings holds, for the parents fn:path came through more than once,
// each child's position among those of its kind and name (ndSiblingPosition).
type pathSiblings struct {
	seen map[*xmltree.Node]bool
	pos  map[*xmltree.Node]int32
}

// pathPosition is ndSiblingPosition(n), remembered.
func (s *ArgStack) pathPosition(n *xmltree.Node) int {
	if s == nil || disableLazy || s.treesReused || n.Parent == nil || len(n.Parent.Children) < tableMin {
		return ndSiblingPosition(n)
	}
	t := &s.pathSibs
	if p, ok := t.pos[n]; ok {
		return int(p)
	}
	if !t.seen[n.Parent] {
		if t.seen == nil || len(t.seen) >= maxMemoExprs {
			t.seen = map[*xmltree.Node]bool{}
		}
		t.seen[n.Parent] = true
		return ndSiblingPosition(n)
	}
	if unfinishedTree(n) {
		return ndSiblingPosition(n)
	}
	if t.pos == nil || len(t.pos) >= maxMemoNodes {
		t.pos = make(map[*xmltree.Node]int32, len(n.Parent.Children))
	}
	type step struct {
		kind xmltree.Kind
		name xmltree.Name
	}
	counts := map[step]int32{}
	for _, c := range n.Parent.Children {
		k := step{kind: c.Kind}
		switch c.Kind {
		case xmltree.KindElement:
			k.name = xmltree.Name{Space: c.Space(), Local: c.Local()}
		case xmltree.KindPI:
			k.name.Local = c.Local()
		}
		counts[k]++
		t.pos[c] = counts[k]
	}
	if p, ok := t.pos[n]; ok {
		return int(p)
	}
	return ndSiblingPosition(n)
}

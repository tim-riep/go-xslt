package xpath

import "github.com/tim-riep/go-xslt/internal/xmltree"

// nameIndex lists the elements and the attributes of one document by their names,
// in document order. Rules for documents (Schematron) ask for //name with one name
// after the other, mostly of nodes that are not there, and each question is a walk
// over the whole tree; after nameIndexWalks of them the lists are made.
type nameIndex struct {
	root  *xmltree.Node
	walks int
	ids   map[indexName]int32 // the place of a name's list in lists
	lists []NodeSet
}

type indexName struct {
	kind       xmltree.Kind
	uri, local string
}

const nameIndexWalks = 12

// below returns the nodes below cn that pn selects, or ok false where they have to
// be looked for. The set is read only.
func (s *ArgStack) below(cn *xmltree.Node, pn *plainNameTest) (ns NodeSet, ok bool) {
	if s == nil || cn.Parent != nil || cn.Kind != xmltree.KindDocument || !pn.cmpLocal || !pn.cmpURI && !pn.noNS {
		return nil, false
	}
	x := &s.names
	if x.root != cn {
		*x = nameIndex{root: cn}
	}
	if x.ids == nil {
		if x.walks++; x.walks <= nameIndexWalks || disableLazy || s.treesReused || unfinishedTree(cn) {
			return nil, false
		}
		x.make()
	}
	name := indexName{pn.kind, pn.uri, pn.local}
	if pn.noNS {
		name.uri = ""
	}
	if id, ok := x.ids[name]; ok {
		return x.lists[id], true
	}
	return nil, true
}

func (x *nameIndex) make() {
	x.ids = map[indexName]int32{}
	// The nodes of one name mostly share it.
	known := map[*xmltree.Name]int32{}
	var counts []int
	total := 0
	idOf := func(n *xmltree.Node) int32 {
		nm := n.NameRef
		if nm == nil {
			nm = &unnamed
		}
		// (An element and an attribute may share a name as well.)
		id, ok := known[nm]
		if ok && x.kindOf(id) == n.Kind {
			return id
		}
		key := indexName{n.Kind, nm.Space, nm.Local}
		if id, ok = x.ids[key]; !ok {
			id = int32(len(counts))
			x.ids[key] = id
			counts = append(counts, 0)
			x.lists = append(x.lists, NodeSet{n})
		}
		if len(known) < 1024 {
			known[nm] = id
		}
		return id
	}
	eachNamed(x.root, func(n *xmltree.Node) {
		counts[idOf(n)]++
		total++
	})
	all := make(NodeSet, 0, total)
	for i, c := range counts {
		first := x.lists[i][0] // says the kind, for kindOf
		at := len(all)
		all = all[:at+c]
		all[at] = first
		x.lists[i] = all[at : at : at+c]
	}
	eachNamed(x.root, func(n *xmltree.Node) {
		id := idOf(n)
		x.lists[id] = append(x.lists[id], n)
	})
}

// kindOf is the kind of the nodes in list id, whose first place is filled at once.
func (x *nameIndex) kindOf(id int32) xmltree.Kind { return x.lists[id][:1][0].Kind }

// eachNamed calls f for the elements below n and their attributes, in document order.
func eachNamed(n *xmltree.Node, f func(*xmltree.Node)) {
	for _, c := range n.Children {
		if c.Kind != xmltree.KindElement {
			continue
		}
		f(c)
		for _, a := range c.Attrs {
			f(a)
		}
		if len(c.Children) > 0 {
			eachNamed(c, f)
		}
	}
}

// attrsBelow answers "//@name" from the node cn: the attributes that next, the
// step after descendant-or-self::node(), selects from cn and all nodes below it.
// They are appended to dst unless the index has them.
func (s *ArgStack) attrsBelow(dst NodeSet, next *Step, cn *xmltree.Node, ctx *Context) (ns NodeSet, own bool, err error) {
	var pc prefixCache
	pn, err := stepPlainName(next, ctx, &pc)
	if err != nil {
		return nil, false, err
	}
	if ns, ok := s.below(cn, &pn); ok {
		return ns, false, nil
	}
	return appendAttrsBelow(dst, cn, &pn), true, nil
}

func appendAttrsBelow(dst NodeSet, n *xmltree.Node, pn *plainNameTest) NodeSet {
	for _, a := range n.Attrs {
		nm := a.NameRef
		if nm == nil {
			nm = &unnamed
		}
		if nm == pn.hit || (!pn.cmpLocal || nm.Local == pn.local) && (!pn.noNS || len(nm.Space) == 0) && (!pn.cmpURI || nm.Space == pn.uri) {
			pn.hit = nm
			dst = append(dst, a)
		}
	}
	for _, c := range n.Children {
		if c.Kind == xmltree.KindElement {
			dst = appendAttrsBelow(dst, c, pn)
		}
	}
	return dst
}

// attrsStep reports whether step, on the descendant-or-self axis, selects every
// node, and next a plain name (or @*) of their attributes.
func attrsStep(step, next *Step, ctx *Context) bool {
	return next.Axis == "attribute" && next.Postfix == nil && len(next.Preds) == 0 && next.Test.Kind == testName && !next.Test.TypedElem &&
		step.Test.Kind == testNode && len(step.Preds) == 0 && step.Postfix == nil && ctx.PatternTop == nil && !disableLazy
}

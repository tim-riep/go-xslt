package xslt

import (
	"sync"
	"weak"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// staticScope is the part of the static context that the standard attributes of a
// stylesheet element and its ancestors decide: [xsl:]xpath-default-namespace,
// [xsl:]default-collation as written, and whether [xsl:]version asks for 1.0
// behavior (XSLT 3.0 §3.4, §3.9). It is never changed once made.
type staticScope struct {
	dns  string
	coll string
	bc10 bool
}

// moduleScopes are the scopes of a module: top for every element diff does not
// hold, which is all of them when only the module's outermost element has such
// attributes. Made once per stylesheet, at the first question, and read by
// concurrent runs.
type moduleScopes struct {
	root *xmltree.Node
	top  *staticScope
	diff map[*xmltree.Node]*staticScope
}

func (m *moduleScopes) of(el *xmltree.Node) *staticScope {
	if m.diff != nil {
		if s := m.diff[el]; s != nil {
			return s
		}
	}
	return m.top
}

// scopeOf reads the scope of el off its ancestors.
func scopeOf(el *xmltree.Node) *staticScope {
	return &staticScope{dns: xpathDefaultNSWalk(el), coll: defaultCollationWalk(el), bc10: inBackwardsCompatScope(el)}
}

func newModuleScopes(root *xmltree.Node) *moduleScopes {
	m := &moduleScopes{root: root}
	for _, c := range root.Children {
		if c.Kind == xmltree.KindElement {
			m.top = scopeOf(c)
			for _, k := range c.Children {
				m.add(k, m.top)
			}
			break // a document has one, and a module is one
		}
	}
	if m.top == nil {
		m.top = scopeOf(root)
	}
	return m
}

// add files what differs from top below in, the scope of n's parent.
func (m *moduleScopes) add(n *xmltree.Node, in *staticScope) {
	if n.Kind != xmltree.KindElement {
		return
	}
	for _, a := range n.Attrs {
		switch a.Local() {
		case "xpath-default-namespace", "default-collation", "version":
			if s := scopeOf(n); *s != *in {
				in = s
			}
		}
	}
	if in != m.top {
		if m.diff == nil {
			m.diff = map[*xmltree.Node]*staticScope{}
		}
		m.diff[n] = in
	}
	for _, c := range n.Children {
		m.add(c, in)
	}
}

// scoped reports whether the stylesheet has any of the attributes a staticScope is
// made of; without them nobody asks for one.
func (ss *Stylesheet) scoped() bool {
	return ss.hasXPathDefaultNS || ss.hasDefaultCollation || ss.hasBackwardsCompat && ss.feat.BackwardsCompatible
}

// scopeAt gives the scope of the stylesheet element el, whose tree has the root
// given. The scopes of a module are kept with the stylesheet, those of any other
// tree (one that xsl:evaluate was handed) are not kept at all.
func (eng *engine) scopeAt(el, root *xmltree.Node) *staticScope {
	if m := eng.modScopes; m != nil && m.root == root {
		return m.of(el)
	}
	v, ok := eng.sheet.scopes.Load(root)
	if !ok {
		if root == nil || !isModule(root) {
			return scopeOf(el)
		}
		v, _ = eng.sheet.scopes.LoadOrStore(root, newModuleScopes(root))
	}
	eng.modScopes = v.(*moduleScopes)
	return eng.modScopes.of(el)
}

// isModule reports whether root is the root of a stylesheet module.
func isModule(root *xmltree.Node) bool {
	_, ok := featureRegistry.Load(weak.Make(root))
	return ok
}

// collation is a comparison with the name of the collation it is; a run makes one
// for each value of default-collation.
type collation struct {
	compare func(a, b string) int
	uri     string
}

func (eng *engine) defaultCollation(names string) collation {
	if names == "" {
		return collation{}
	}
	st := eng.patState()
	c, ok := st.colls[names]
	if !ok {
		c.compare, c.uri = resolveDefaultCollation(names)
		if st.colls == nil {
			st.colls = map[string]collation{}
		}
		st.colls[names] = c
	}
	return c
}

type scopeStore = sync.Map // *xmltree.Node (the root of a module) -> *moduleScopes

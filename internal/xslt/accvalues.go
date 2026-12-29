package xslt

import (
	"math"
	"sort"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// The values accumulators have at the nodes of the trees they were asked for.

// accState is a run's accumulator state (engine.accs).
type accState struct {
	trees map[accKey]*accTree
	// last is the tree asked last, asked the names looked up last.
	last  accKey
	tree  *accTree
	asked [2]accName
	// scopes is the scope stack a rule is evaluated on, frames for $value.
	scopes []*scopeFrame
}

// accKey names one accumulator over one tree.
type accKey struct {
	def  *acc2Def
	root *xmltree.Node
}

// accName is a name as written in a call and what it means there.
type accName struct {
	el   *xmltree.Node
	name string
	def  *acc2Def
}

// accTree holds the values of an accumulator over one tree.
//
// A value changes at few nodes, as a rule, so the values are listed once and a
// node says which of them it has: spans is in the order of the walk, which is
// document order, and holds no pointers.
type accTree struct {
	walking, done bool

	spans  []accSpan
	values []xpath.Object
	hint   int // the span found last

	// byNode takes the place of spans for a tree being streamed, whose nodes
	// come and go, and for one whose nodes are not numbered.
	byNode map[*xmltree.Node]accPair
}

// accSpan is a node, by its order, with the numbers of its values in
// accTree.values, after being -1 while the walk is below it.
type accSpan struct{ order, before, after int32 }

type accPair struct {
	before, after xpath.Object
	left          bool // after is set
}

// accTreeOf is the accTree for k, made on first use.
func (eng *engine) accTreeOf(k accKey) *accTree {
	st := eng.accs
	if st == nil {
		st = &accState{trees: map[accKey]*accTree{}}
		eng.accs = st
	}
	if st.last == k && st.tree != nil {
		return st.tree
	}
	t := st.trees[k]
	if t == nil {
		t = &accTree{}
		st.trees[k] = t
	}
	st.last, st.tree = k, t
	return t
}

// accNumbered counts the nodes an accumulator visits below n, itself included,
// and says whether each has a higher order than the one before.
func accNumbered(n *xmltree.Node, last *int, count *int) bool {
	o := n.Order()
	if *count > 0 && o <= *last || o > math.MaxInt32 || o < 0 {
		return false
	}
	*last = o
	*count++
	for _, c := range n.Children {
		if !accNumbered(c, last, count) {
			return false
		}
	}
	return true
}

// at is the value at n, false where the walk has not determined it yet.
func (t *accTree) at(n *xmltree.Node, after bool) (xpath.Object, bool) {
	if t.byNode != nil {
		p, ok := t.byNode[n]
		if !after {
			return p.before, ok
		}
		return p.after, p.left
	}
	o := n.Order()
	i := t.hint
	if i >= len(t.spans) || int(t.spans[i].order) != o {
		if i++; i >= len(t.spans) || int(t.spans[i].order) != o {
			i = sort.Search(len(t.spans), func(i int) bool { return int(t.spans[i].order) >= o })
			if i == len(t.spans) || int(t.spans[i].order) != o {
				return nil, false
			}
		}
		t.hint = i
	}
	v := t.spans[i].before
	if after {
		if v = t.spans[i].after; v < 0 {
			return nil, false
		}
	}
	return t.values[v], true
}

// accWalk walks the tree below node in document order with the value cur (a
// number in t.values) and returns the one after it.
func (eng *engine) accWalk(def *acc2Def, t *accTree, node *xmltree.Node, cur int32) (int32, error) {
	cur, err := eng.accStep(def, t, node, cur, false)
	if err != nil {
		return cur, err
	}
	// The pre-descent value, which accumulator-before gives, is the one AFTER the
	// start-phase rule of the node (accumulator-001).
	at := len(t.spans)
	if t.byNode != nil {
		t.byNode[node] = accPair{before: t.values[cur]}
	} else {
		t.spans = append(t.spans, accSpan{int32(node.Order()), cur, -1})
	}
	// (Attributes are not visited: §18.2.2 speaks of the document, element, text,
	// comment and processing instruction nodes. accumulator-026.)
	for _, c := range node.Children {
		if cur, err = eng.accWalk(def, t, c, cur); err != nil {
			return cur, err
		}
	}
	if cur, err = eng.accStep(def, t, node, cur, true); err != nil {
		return cur, err
	}
	if t.byNode != nil {
		p := t.byNode[node]
		p.after, p.left = t.values[cur], true
		t.byNode[node] = p
	} else {
		t.spans[at].after = cur
	}
	return cur, nil
}

// accStep is acc2step over the numbers of the values.
func (eng *engine) accStep(def *acc2Def, t *accTree, node *xmltree.Node, cur int32, end bool) (int32, error) {
	rules := def.start
	if end {
		rules = def.end
	}
	if len(rules) == 0 {
		return cur, nil
	}
	v, changed, err := eng.acc2step(def, node, t.values[cur], end)
	if err != nil || !changed {
		return cur, err
	}
	t.values = append(t.values, v)
	return int32(len(t.values) - 1), nil
}

// accLast is a node test a rule's pattern makes at least (Pattern.LastNames).
type accLast struct {
	kind  xmltree.Kind
	local string
}

// prepare works out what mayMatch and acc2match need of the pattern.
func (r *acc2Rule) prepare() {
	r.named = r.match.LastNames(func(kind xmltree.Kind, local string) {
		r.last = append(r.last, accLast{kind, local})
	})
	r.ctxFree = r.match.NeedsOnlyDefaultNS()
	r.dns = xpathDefaultNS(r.el)
}

// mayMatch is false where the kind and the name of node rule the pattern out.
func (r *acc2Rule) mayMatch(node *xmltree.Node) bool {
	if !r.named {
		return true
	}
	if node.NameRef == nil {
		return false
	}
	for i := range r.last {
		if l := &r.last[i]; l.kind == node.Kind && l.local == node.NameRef.Local {
			return true
		}
	}
	return false
}

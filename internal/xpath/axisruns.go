package xpath

import (
	"encoding/binary"
	"math"
	"sort"
	"unsafe"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// The nodes preceding-sibling::x selects from one child are the ones it
// selects from the child before, and at most one more; the same holds for
// preceding-sibling::x[@paid]/@amount, whose nodes lie below those siblings,
// and with the document's order for preceding:: and following::. Asked from
// one child after the other — a running total sum(preceding-sibling::x/@n),
// a rank count(preceding-sibling::x), not(@k = preceding-sibling::x/@k) for
// the first of its kind — each evaluation listed all of them again.
//
// A run builds the list once for all children of a parent (for a document,
// with preceding:: and following::) and answers with a part of it: from its
// start for the preceding axes, to its end for the following ones. The part
// shares the list's array, read-only as a key's node list is. What is
// computed from such a part goes on the list too: the running sums of its
// values, and the first and the last place of each string.

// axisRun is the list of one path below one anchor.
type axisRun struct {
	used   uint32 // axisRuns.clock when asked for last
	path   *PathExpr
	anchor *xmltree.Node // the parent of the siblings, or the document
	dns    string        // the default element namespace
	seen   int           // evaluations before the list was built
	built  bool
	usable bool // false: the anchor's nodes do not qualify
	nested bool // some of the kept nodes hold others: a part of the list is not preceding::

	kept  NodeSet                 // the nodes of the first step, in document order
	index map[*xmltree.Node]int32 // for a tree without numbers: kept nodes before each child
	off   []int32                 // nodes[off[i]:] are those below kept[i:]; nil: nodes is kept
	nodes NodeSet

	sums        []float64 // sums[i] is the sum of the first i+1 nodes' doubles, as far as they are ones
	summed      bool
	first, last map[string]int32 // the first and last place of each string value
	indexed     bool
	class       byte // of the keys (oneKey)

	// runvalues.go
	vals      []*runValues
	folds     []runFold
	sep, text string  // string-join of the nodes with sep
	ends      []int32 // where text ends for the first i+1 nodes
	distincts []Item  // the distinct values, in the order they appear
	upTo      []int32 // how many of them the first i+1 nodes have
}

type axisRuns struct {
	clock uint32
	ents  [4]axisRun
}

const (
	// axisRunMin is the number of children from which a list is kept.
	axisRunMin = 16
	// axisRunLazy is how many evaluations a reader of part of the set makes
	// first: they end their walks early.
	axisRunLazy = 8
)

// isAxisRun reports whether path n can be answered from an axisRun: a first
// step on one of the four axes whose test cannot fail and whose predicates
// say yes or no from the node alone, and steps downward after it.
func (n *PathExpr) isAxisRun(ctx *Context) bool {
	st := n.Steps[0]
	switch st.Axis {
	case "preceding-sibling", "following-sibling", "preceding", "following":
	default:
		return false
	}
	if !lazyStep(st, ctx) {
		return false
	}
	for _, p := range st.Preds {
		if !yesNo(p) || !valueOnly(p, ctx) || exprPosUse(p)&(posReads|posLast) != 0 {
			return false
		}
	}
	for _, s := range n.Steps[1:] {
		if s.Postfix != nil {
			return false
		}
		switch s.Axis {
		case "child", "attribute", "self", "descendant", "descendant-or-self":
		default:
			return false
		}
		for _, p := range s.Preds {
			if _, lit := p.(*LiteralExpr); !lit && !valueOnly(p, ctx) {
				return false
			}
		}
	}
	return true
}

// YesNo reports whether p, as a predicate, is known to select by its effective
// boolean value, never by position.
func (p *Parsed) YesNo() bool { return yesNo(p.root) }

// yesNo reports whether e, as a predicate, is known to select by its
// effective boolean value: its value is never a number.
func yesNo(e Expr) bool {
	switch v := e.(type) {
	case *CompareExpr:
		return true
	case *PathExpr:
		return len(v.Steps) > 0 && v.Steps[len(v.Steps)-1].Postfix == nil
	case *BinaryExpr:
		return v.Op == "and" || v.Op == "or"
	case *FuncCall:
		if v.Prefix != "" {
			return false
		}
		switch v.Local {
		case "not", "exists", "empty", "boolean", "true", "false", "contains", "starts-with", "ends-with", "matches", "has-children":
			return true
		}
	}
	return false
}

// axisRunPart answers path n, for which isAxisRun holds, from the node cn.
func (s *ArgStack) axisRunPart(n *PathExpr, ctx *Context, cn *xmltree.Node, lim int) (NodeSet, bool) {
	r, k, ok := s.axisRunAt(n, ctx, cn, lim)
	if !ok {
		return nil, false
	}
	return r.part(k, n.Steps[0].Axis)
}

// axisRunSet is axisRunPart for a reader that asks for the nodes alone: they
// need not be a part of the list.
func (s *ArgStack) axisRunSet(n *PathExpr, ctx *Context, cn *xmltree.Node, lim int) (NodeSet, bool) {
	r, k, ok := s.axisRunAt(n, ctx, cn, lim)
	if !ok {
		return nil, false
	}
	if r.nested && n.Steps[0].Axis == "preceding" {
		return r.withoutAncestors(k, cn, lim), true
	}
	return r.part(k, n.Steps[0].Axis)
}

// part is the part of the list that begins or ends at the kept node k.
func (r *axisRun) part(k int, axis string) (NodeSet, bool) {
	at := r.place(k)
	switch axis {
	case "preceding":
		if r.nested {
			return nil, false
		}
		fallthrough
	case "preceding-sibling":
		return r.nodes[:at:at], true
	}
	return r.nodes[at:], true
}

// place is where the nodes below the first k kept ones end.
func (r *axisRun) place(k int) int {
	if r.off != nil {
		return int(r.off[k])
	}
	return k
}

// withoutAncestors is what the first k kept nodes give, less what those among
// them that are ancestors of cn do: preceding:: does not select them.
func (r *axisRun) withoutAncestors(k int, cn *xmltree.Node, lim int) NodeSet {
	var buf [16]int
	above := r.ancestors(k, cn, buf[:0])
	size := r.place(k)
	switch {
	case lim > 0:
		size = min(size, lim)
	case lim == pathExists:
		size = min(size, 1)
	}
	out := make(NodeSet, 0, size)
	from := 0
	for i := len(above); i >= 0 && len(out) < size; i-- {
		to := r.place(k)
		if i > 0 {
			to = r.place(above[i-1])
		}
		out = append(out, r.nodes[from:min(to, from+size-len(out))]...)
		if i > 0 {
			from = r.place(above[i-1] + 1)
		}
	}
	return out
}

// ancestors appends the places of the ancestors of cn among the first k kept
// nodes to above, the innermost first.
func (r *axisRun) ancestors(k int, cn *xmltree.Node, above []int) []int {
	for p := cn.Parent; p != nil && k > 0; p = p.Parent {
		o := p.Order()
		if j := sort.Search(k, func(j int) bool { return r.kept[j].Order() >= o }); j < k && r.kept[j] == p {
			above, k = append(above, j), j
		}
	}
	return above
}

// countPreceding is the number of nodes path n, an axisRun's, selects from the
// focus node, where its list holds nested nodes and has been made already.
func (s *ArgStack) countPreceding(n *PathExpr, ctx *Context) (int, bool) {
	cn := ctx.Node
	if n.Start != nil || n.Steps[0].Axis != "preceding" || s.runs == nil || cn == nil || disableLazy {
		return 0, false
	}
	for i := range s.runs.ents {
		if r := &s.runs.ents[i]; r.path == n && r.nested && r.usable && r.dns == ctx.DefaultElemNS && r.anchor == cn.Root() {
			r, k, ok := s.axisRunAt(n, ctx, cn, 0)
			if !ok {
				break
			}
			var buf [16]int
			size := r.place(k)
			for _, j := range r.ancestors(k, cn, buf[:0]) {
				size -= r.place(j+1) - r.place(j)
			}
			return size, true
		}
	}
	return 0, false
}

// axisRunAt returns the list for path n and how many of its kept nodes the
// part from cn begins or ends at.
func (s *ArgStack) axisRunAt(n *PathExpr, ctx *Context, cn *xmltree.Node, lim int) (*axisRun, int, bool) {
	if disableLazy || s.treesReused || ctx.PatternTop != nil || cn.Parent == nil || cn.Kind == xmltree.KindAttribute || cn.Kind == xmltree.KindNamespace {
		return nil, 0, false
	}
	axis := n.Steps[0].Axis
	siblings := axis == "preceding-sibling" || axis == "following-sibling"
	anchor := cn.Parent
	if siblings {
		if len(anchor.Children) < axisRunMin {
			return nil, 0, false
		}
	} else if anchor = cn.Root(); cn.Order() == 0 {
		return nil, 0, false
	}
	r := s.axisRun(n, anchor, ctx.DefaultElemNS)
	if !r.built {
		if r.seen++; r.seen < 2 || lim != 0 && r.seen < axisRunLazy {
			return nil, 0, false
		}
		// (Evaluating the parts may take the entry for another path: it is
		// filled in at the end.)
		b := axisRun{path: n, anchor: anchor, dns: ctx.DefaultElemNS, built: true}
		b.usable = b.build(ctx, siblings)
		r = s.axisRun(n, anchor, ctx.DefaultElemNS)
		b.used = r.used
		*r = b
	}
	if !r.usable {
		return nil, 0, false
	}
	k, ok := r.before(cn, siblings, axis)
	if !ok {
		return nil, 0, false
	}
	return r, k, true
}

// axisRun returns the entry for a path and an anchor, a new one in place of
// the one not used longest.
func (s *ArgStack) axisRun(n *PathExpr, anchor *xmltree.Node, dns string) *axisRun {
	if s.runs == nil {
		s.runs = new(axisRuns)
	}
	s.runs.clock++
	old := &s.runs.ents[0]
	for i := range s.runs.ents {
		r := &s.runs.ents[i]
		if r.path == n && r.anchor == anchor && r.dns == dns {
			r.used = s.runs.clock
			return r
		}
		if r.used < old.used {
			old = r
		}
	}
	*old = axisRun{path: n, anchor: anchor, dns: dns, used: s.runs.clock}
	return old
}

// build lists the path's nodes below the anchor; false when they cannot be
// (or when evaluating a part raises an error, which the ordinary evaluation
// raises if it reaches it).
func (r *axisRun) build(ctx *Context, siblings bool) bool {
	if unfinishedTree(r.anchor) {
		return false
	}
	st := r.path.Steps[0]
	all := &Step{Axis: "child", AxisExplicit: true, Test: st.Test, Preds: st.Preds}
	if !siblings {
		if r.anchor.Kind != xmltree.KindDocument {
			return false
		}
		all.Axis = "descendant"
	}
	sub := scratchCtx(ctx)
	sub.derive(ctx)
	sub.Node, sub.Pos, sub.Size, sub.CtxItem = r.anchor, 1, 1, r.anchor
	defer ctx.ArgStack.giveCtx(sub)
	kept, v, err := evalPathNodes(&PathExpr{Steps: []*Step{all}}, sub)
	if err != nil || v != nil || !ctx.ArgStack.noCarriers(kept) {
		return false
	}
	r.kept = kept
	numbered := xmltree.Ascending(kept)
	switch {
	case siblings && !numbered && len(kept) > 0:
		r.index = make(map[*xmltree.Node]int32, len(r.anchor.Children))
		k := 0
		for _, c := range r.anchor.Children {
			r.index[c] = int32(k)
			if k < len(kept) && kept[k] == c {
				k++
			}
		}
	case !siblings && len(kept) > 0: // (none in the whole tree: every part is empty)
		if !numbered || kept[0].Root() != r.anchor {
			return false
		}
		for i := 1; i < len(kept); i++ {
			if holdsBelow(kept[i-1], kept[i]) {
				r.nested = true
				break
			}
		}
	}
	r.nodes = kept[:len(kept):len(kept)]
	if len(r.path.Steps) == 1 {
		return true
	}
	return r.addBelow(r.path.Steps[1:], sub)
}

// addBelow sets nodes to what steps select from the kept nodes; sub is a
// context for the evaluation. false: they are not in document order, each once.
func (r *axisRun) addBelow(steps []*Step, sub *Context) bool {
	rest, kept := &PathExpr{Steps: steps}, r.kept
	rest.memo.use.Store(memoNever | memoPrefix)
	r.off = make([]int32, len(kept)+1)
	r.nodes = nil
	for i, c := range kept {
		sub.Node, sub.CtxItem = c, c
		ns, v, err := evalPathNodes(rest, sub)
		if err != nil || v != nil || sub.captured {
			return false
		}
		r.nodes = append(r.nodes, ns...)
		r.off[i+1] = int32(len(r.nodes))
	}
	r.nodes = r.nodes[:len(r.nodes):len(r.nodes)]
	// What lies below nested nodes is in document order, each once, for some
	// steps (@k) and not for others (b).
	return !r.nested || len(r.nodes) == 0 || xmltree.Ascending(r.nodes)
}

// nodeCut is the set parts were cut from last (cutMemo's for nodes): of
// $items[position() <= $i]/@amount every node's part is known after a few.
type nodeCut struct {
	n   int
	set NodeSet
}

// noteNodeCut notes that a part of all, which nothing writes to, may be cut.
func (ctx *Context) noteNodeCut(all NodeSet) {
	if len(all) < callMemoMin || ctx == nil || ctx.ArgStack == nil || disableLazy {
		return
	}
	m := &ctx.ArgStack.nodeCut
	if len(m.set) != len(all) || &m.set[0] != &all[0] {
		*m = nodeCut{set: all}
	}
	m.n++
}

// holdsNodes reports whether ns is held as the set parts are cut from, so that
// a small part of it need not be copied.
func (s *ArgStack) holdsNodes(ns NodeSet) bool {
	return s != nil && s.nodeCut.n >= cutMin && len(ns) == len(s.nodeCut.set) && &ns[0] == &s.nodeCut.set[0]
}

// belowCut is what the steps of n (stepsOnly) select from current, a part of
// the noted set: a part of what they select from all of it.
func (s *ArgStack) belowCut(n *PathExpr, ctx *Context, current NodeSet) (NodeSet, bool) {
	all := s.nodeCut.set
	if s.treesReused || ctx.PatternTop != nil {
		return nil, false
	}
	r := s.axisRun(n, all[0], ctx.DefaultElemNS)
	if r.built && (len(r.kept) != len(all) || &r.kept[0] != &all[0]) {
		*r = axisRun{path: n, anchor: all[0], dns: ctx.DefaultElemNS, used: r.used}
	}
	if !r.built {
		b := axisRun{path: n, anchor: all[0], dns: ctx.DefaultElemNS, built: true, kept: all}
		if xmltree.Ascending(all) && !unfinishedTree(all[0]) && s.noCarriers(all) {
			sub := scratchCtx(ctx)
			sub.copyOf(ctx)
			sub.captured = false
			sub.Pos, sub.Size = 1, 1
			b.nested = true // (perhaps: addBelow tests the order then)
			b.usable = b.addBelow(n.Steps, sub)
			s.giveCtx(sub)
		}
		r = s.axisRun(n, all[0], ctx.DefaultElemNS)
		b.used = r.used
		*r = b
	}
	if !r.usable {
		return nil, false
	}
	at := int((uintptr(unsafe.Pointer(&current[0])) - uintptr(unsafe.Pointer(&all[0]))) / unsafe.Sizeof(all[0]))
	lo, hi := r.off[at], r.off[at+len(current)]
	return r.nodes[lo:hi:hi], true
}

// holdsBelow reports whether a is an ancestor of n, a node after it in the
// same numbered tree.
func holdsBelow(a, n *xmltree.Node) bool {
	o := a.Order()
	p := n.Parent
	for p != nil && p.Order() > o {
		p = p.Parent
	}
	return p == a
}

// before returns the number of kept nodes the part from cn begins or ends
// at: those before cn for the preceding axes, those before the first one
// after cn for the following ones.
func (r *axisRun) before(cn *xmltree.Node, siblings bool, axis string) (int, bool) {
	if len(r.kept) == 0 {
		return 0, true
	}
	if r.index != nil {
		k, ok := r.index[cn]
		if ok && axis == "following-sibling" && int(k) < len(r.kept) && r.kept[k] == cn {
			k++
		}
		return int(k), ok
	}
	if cn.Tree() != r.kept[0].Tree() {
		return 0, false
	}
	at := cn
	if axis == "following" {
		// The last node of cn's subtree.
		for len(at.Children) > 0 {
			at = at.Children[len(at.Children)-1]
		}
	}
	o := at.Order()
	after := axis == "following" || axis == "following-sibling"
	k := sort.Search(len(r.kept), func(i int) bool {
		ko := r.kept[i].Order()
		return ko > o || !after && ko == o
	})
	if axis == "preceding" && k > 0 && holdsBelow(r.kept[k-1], cn) {
		k--
	}
	return k, true
}

// runOf returns the list ns is a part of, and where in it ns begins.
func (s *ArgStack) runOf(ns NodeSet) (r *axisRun, at int) {
	if s == nil || s.runs == nil || len(ns) == 0 {
		return nil, 0
	}
	for i := range s.runs.ents {
		if r := &s.runs.ents[i]; r.usable && within(r.nodes, ns) {
			return r, int((uintptr(unsafe.Pointer(&ns[0])) - uintptr(unsafe.Pointer(&r.nodes[0]))) / unsafe.Sizeof(ns[0]))
		}
	}
	return nil, 0
}

// oneKey is the value of nd as what its class compares by for =: 's' and the
// string, or 'n' and the double; ok is false for anything else, several
// values or none among them.
func oneKey(nd *xmltree.Node) (class byte, key string, ok bool) {
	if nd.Untyped() {
		return 's', nd.StringValue(), true
	}
	items, err := Atomize(nd)
	if err != nil || len(items) != 1 {
		return 0, "", false
	}
	a, isAtom := items[0].(*Atomic)
	switch {
	case !isAtom:
	case isComparableAsString(a):
		return 's', a.Lexical(), true
	default:
		if f, ok := exactDouble(a); ok && !math.IsNaN(f) {
			return 'n', doubleKey(f), true
		}
	}
	return 0, "", false
}

func doubleKey(f float64) string {
	if f == 0 {
		f = 0 // (-0 equals 0)
	}
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], math.Float64bits(f))
	return string(b[:])
}

// holds reports whether one of the nodes n from place at on compares equal to
// the value with class and key s; decided is false when the list does not say.
func (r *axisRun) holds(at, n int, class byte, s string) (hit, decided bool) {
	if !r.indexed {
		r.indexed = true
		r.first = make(map[string]int32, len(r.nodes))
		r.last = make(map[string]int32, len(r.nodes))
		for i, nd := range r.nodes {
			c, v, ok := oneKey(nd)
			if !ok || i > 0 && c != r.class {
				r.first = nil
				break
			}
			r.class = c
			if _, has := r.first[v]; !has {
				r.first[v] = int32(i)
			}
			r.last[v] = int32(i)
		}
	}
	if r.first == nil || class != r.class {
		return false, false
	}
	first, has := r.first[s]
	switch {
	case !has || int(first) >= at+n:
		return false, true
	case int(first) >= at:
		return true, true
	}
	last := int(r.last[s])
	if last < at {
		return false, true
	}
	return true, last < at+n // (else one in between may be or not)
}

// partEquals answers small = long, long being a part of a list, for values
// that compare as strings by their characters, or as doubles.
func (s *ArgStack) partEquals(small *operand, long NodeSet) (result, ok bool) {
	r, at := s.runOf(long)
	if r == nil {
		return false, false
	}
	one := func(class byte, v string) bool {
		hit, decided := r.holds(at, len(long), class, v)
		result = result || hit
		return decided
	}
	if ns, isNodes := small.nodeList(); isNodes {
		for _, nd := range ns {
			if nd == nil {
				return false, false
			}
			if c, v, ok := oneKey(nd); !ok || !one(c, v) {
				return false, false
			}
		}
		return result, true
	}
	if v, isStr := plainStringItem(small.object()); !isStr || !one('s', v) {
		return false, false
	}
	return result, true
}

// runningSum is the sum of the doubles ns, a part of a list from its start,
// stands for, as aggregatePlainNodes adds them up.
func (s *ArgStack) runningSum(ns NodeSet) (float64, bool) {
	if len(ns) < 2 {
		return 0, false
	}
	r, at := s.runOf(ns)
	if r == nil || at != 0 {
		return 0, false
	}
	if !r.summed {
		r.summed = true
		r.sums = make([]float64, 0, len(r.nodes))
		sum := negZero
		for _, nd := range r.nodes {
			if !NodeAtomizesUntyped(nd) {
				break
			}
			f, ok := doubleOfLexical(nd.StringValue())
			if !ok {
				break
			}
			sum += f
			r.sums = append(r.sums, sum)
		}
	}
	if len(ns) > len(r.sums) {
		return 0, false
	}
	return r.sums[len(ns)-1], true
}

// maxWider bounds the nodes widerPart compares.
const maxWider = 8

// widerPart is the union of a part of a run's list and the few nodes that come
// right before or behind it there, a wider part of the list:
// preceding-sibling::x | . and preceding-sibling::x/@n | @n, the running total
// up to and with the focus node.
func (s *ArgStack) widerPart(l, r NodeSet, ctx *Context) (NodeSet, bool) {
	if s == nil || s.runs == nil || disableLazy {
		return nil, false
	}
	if len(l) < len(r) {
		l, r = r, l
	}
	if len(r) == 0 || len(r) > maxWider {
		return nil, false
	}
	run, at := s.runOf(l)
	if run == nil {
		return nil, false
	}
	all := run.nodes
	from, to := at, at+len(l)
	switch {
	case to+len(r) <= len(all) && all[to] == r[0]:
		to += len(r)
		l = all[to-len(r) : to]
	case from >= len(r) && all[from-1] == r[len(r)-1]:
		from -= len(r)
		l = all[from : from+len(r)]
	default:
		return nil, false
	}
	for i, n := range r {
		if l[i] != n {
			return nil, false
		}
	}
	ctx.noteNodeCut(all)
	return all[from:to:to], true
}

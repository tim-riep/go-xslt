package xpath

import (
	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// A pattern step's predicates are evaluated with the focus an axis step from
// the node's parent would give them: position() is the node's place among its
// siblings that pass the node test. Building that list for every node matched
// made match="item[@type='a']" quadratic in the number of items, so
// stepMatches computes the position only for a predicate that asks for it,
// and remembers the last one per parent (sibMemo), from which the next
// sibling's is counted on.

// posUse says which parts of the focus's position a predicate may read.
type posUse uint8

const (
	posKnown posUse = 1 << iota // decided (Step.predUse holds an answer)
	posReads                    // position()
	posLast                     // last()
	posOnly                     // the predicates read the focus alone (focusOnly)

	posShape = 4 // the first predicate's predShape, from this bit on
)

// firstShape is predShapeOf the step's first predicate, remembered.
func (s *Step) firstShape(ctx *Context) predShape {
	u := posUse(s.predUse.Load())
	if u == 0 {
		u = s.predPosUse(ctx)
	}
	return predShape(u >> posShape)
}

// predPosUse is the union of what the step's one predicate reads, decided
// once: the answer is a function of the expression, which no host rewrites
// after its first evaluation.
func (s *Step) predPosUse(ctx *Context) posUse {
	if u := posUse(s.predUse.Load()); u != 0 {
		return u
	}
	u := posKnown
	pure := true
	for _, pr := range s.Preds {
		u |= exprPosUse(pr)
		pure = pure && focusOnly(pr)
	}
	if pure {
		u |= posOnly
	}
	u |= posUse(predShapeOf(s.Preds[0], ctx)) << posShape
	s.predUse.Store(uint32(u))
	return u
}

// exprPosUse reports what e may read of the position it is evaluated at. It
// errs on the side of reading: position() or last() anywhere in e counts,
// also within a nested predicate that has a focus of its own, and so does
// anything that could reach them indirectly.
func exprPosUse(e Expr) posUse {
	var u posUse
	walkFuncCalls(e, func(c *FuncCall) bool {
		switch c.Local {
		case "position":
			u |= posReads
		case "last":
			u |= posLast
		case "function-lookup", "apply", "evaluate", "transform":
			u |= posReads | posLast
		}
		return false
	})
	if holdsFuncItem(e) {
		u |= posReads | posLast
	}
	return u
}

// sibMemo remembers, for one pattern step and one parent, the place of the
// child looked at last: its index in the child list, its position among the
// children that pass the step's node test, and their number once asked for.
type sibMemo struct {
	used   uint32 // sibMemos.clock when asked for last
	step   *Step
	parent *xmltree.Node
	sib    *xmltree.Node
	nch    int
	at     int
	pos    int
	size   int // -1 until counted
	back   int // how often the count began anew for a child before sib
	// before, made for a parent asked for its children in no order, holds
	// the number of children up to each place that pass the test.
	before []int32
}

// sibMemos are the few memos of an ArgStack. The one not asked for longest
// makes room, so that the memo of a parent whose children's own children are
// matched in between stays.
type sibMemos struct {
	clock uint32
	ents  [4]sibMemo
	kept  [4]keptMemo

	start   startMemo
	anchors map[anchorKey]nodeLookup
}

// siblingPosition returns n's position among its parent's children that pass
// step's (lazyStep) node test, and their number when size is asked for (0
// otherwise). n is one of them. ok is false when n is not in the child list.
func siblingPosition(step *Step, n *xmltree.Node, ctx *Context, size bool) (pos, count int, ok bool, err error) {
	m, err := newStepMatcher(step, ctx, nil)
	if err != nil {
		return 0, 0, false, err
	}
	sibs := n.Parent.Children
	var e *sibMemo
	if ctx.ArgStack != nil && len(sibs) > 4 {
		e = ctx.ArgStack.sibMemo(step, n.Parent)
	} else {
		e = &sibMemo{size: -1}
	}
	// The entry holds only while its sibling is still where it was, in a
	// list of the same length (a tree does not change once a pattern can
	// see it; a streamed record's parent does).
	i := 0
	if e.before != nil && e.nch == len(sibs) {
		if at := xmltree.ChildIndex(sibs, n); at >= 0 {
			return int(e.before[at]), int(e.before[len(sibs)-1]), true, nil
		}
	}
	if e.sib != nil && e.nch == len(sibs) && e.at < len(sibs) && sibs[e.at] == e.sib {
		if e.sib == n {
			pos = e.pos
			i = -1
		} else if e.sib.Order() < n.Order() {
			i, pos = e.at+1, e.pos
		} else if e.back++; e.back > 2 && len(sibs) >= tableMin && n.Order() != 0 && !unfinishedTree(n) {
			// Children in reverse, or in a sorted order.
			e.before = make([]int32, len(sibs))
			k := int32(0)
			for j, c := range sibs {
				if m.match(c) {
					k++
				}
				e.before[j] = k
			}
			if at := xmltree.ChildIndex(sibs, n); at >= 0 {
				return int(e.before[at]), int(k), true, nil
			}
		}
	} else {
		e.size = -1
	}
	if i >= 0 {
		for ; i < len(sibs); i++ {
			if m.match(sibs[i]) {
				pos++
				if sibs[i] == n {
					break
				}
			}
		}
		if i == len(sibs) {
			return 0, 0, false, nil
		}
		e.sib, e.nch, e.at, e.pos = n, len(sibs), i, pos
	}
	if size {
		if e.size < 0 {
			e.size = e.pos
			for _, c := range sibs[e.at+1:] {
				if m.match(c) {
					e.size++
				}
			}
		}
		count = e.size
	}
	return pos, count, true, nil
}

func (s *ArgStack) sibMemo(step *Step, parent *xmltree.Node) *sibMemo {
	if s.sibs == nil {
		s.sibs = new(sibMemos)
	}
	s.sibs.clock++
	old := &s.sibs.ents[0]
	for i := range s.sibs.ents {
		e := &s.sibs.ents[i]
		if e.step == step && e.parent == parent {
			e.used = s.sibs.clock
			return e
		}
		if e.used < old.used {
			old = e
		}
	}
	*old = sibMemo{step: step, parent: parent, size: -1, used: s.sibs.clock}
	return old
}

// matchSinglePred decides the one predicate of a pattern step for node n,
// which has passed the step's node test, without the list of its siblings.
// done is false, and nothing has been evaluated that matters, when the
// general way has to be taken.
func matchSinglePred(step *Step, n *xmltree.Node, ctx *Context) (match, done bool, err error) {
	pred := step.Preds[0]
	if n.Parent == nil || step.Axis != "child" || !lazyStep(step, ctx) || n.Kind == xmltree.KindAttribute || n.Kind == xmltree.KindNamespace {
		return false, false, nil
	}
	if lit, ok := pred.(*LiteralExpr); ok {
		if num, ok := asPositionalInt(lit.Val); ok {
			if num < 1 {
				return false, true, nil
			}
			if num == 1 {
				m, err := newStepMatcher(step, ctx, nil)
				if err != nil {
					return false, false, err
				}
				for _, c := range n.Parent.Children {
					if m.match(c) {
						return c == n, true, nil
					}
				}
				return false, false, nil
			}
			pos, _, ok, err := siblingPosition(step, n, ctx, false)
			return pos == num, ok, err
		}
	}
	if isPlainCall(pred, "last") {
		m, err := newStepMatcher(step, ctx, nil)
		if err != nil {
			return false, false, err
		}
		ch := n.Parent.Children
		for i := len(ch) - 1; i >= 0; i-- {
			if m.match(ch[i]) {
				return ch[i] == n, true, nil
			}
		}
		return false, false, nil
	}
	use := step.predPosUse(ctx)
	pos, size := 1, 1
	if use&(posReads|posLast) != 0 {
		var ok bool
		if pos, size, ok, err = siblingPosition(step, n, ctx, use&posLast != 0); err != nil || !ok {
			return false, false, err
		}
	}
	sub := scratchCtx(ctx)
	*sub = Context{SchemaTypes: ctx.SchemaTypes, RootlessTree: true, Node: n, CtxItem: n.RealItem(), Pos: pos, Size: size, Vars: ctx.Vars, NS: ctx.NS, Funcs: ctx.Funcs, DefaultElemNS: ctx.DefaultElemNS, DefaultCollation: ctx.DefaultCollation, locals: ctx.locals, ArgStack: ctx.ArgStack}
	v, err := evalExpr(pred, sub)
	ctx.ArgStack.giveCtx(sub)
	if err != nil {
		return false, true, err
	}
	if num, isNum := asPositionalInt(v); isNum {
		if use&(posReads|posLast) == 0 {
			var ok bool
			if pos, _, ok, err = siblingPosition(step, n, ctx, false); err != nil || !ok {
				return false, false, err
			}
		}
		return num == pos, true, nil
	}
	return ToBool(v), true, nil
}

// walkExprs visits e and every expression in it, nested predicates, step
// postfixes and function bodies included, stopping at (and reporting) the
// first one visit returns true for. A kind of expression it does not know is
// reported as well: its callers all look for what must not be there.
func walkExprs(e Expr, visit func(Expr) bool) bool {
	if e == nil {
		return false
	}
	if visit(e) {
		return true
	}
	all := func(es ...Expr) bool {
		for _, x := range es {
			if walkExprs(x, visit) {
				return true
			}
		}
		return false
	}
	binds := func(bs []VarBind) bool {
		for _, b := range bs {
			if walkExprs(b.Seq, visit) {
				return true
			}
		}
		return false
	}
	switch v := e.(type) {
	case *LiteralExpr, *VarRef, *ContextItemExpr, *NamedFuncRef, *Placeholder:
		return false
	case *FuncCall:
		return all(v.Args...)
	case *BinaryExpr:
		return all(v.L, v.R)
	case *UnaryExpr:
		return all(v.X)
	case *UnionExpr:
		return all(v.L, v.R)
	case *CompareExpr:
		return all(v.L, v.R)
	case *IntersectExceptExpr:
		return all(v.L, v.R)
	case *StringConcatExpr:
		return all(v.Parts...)
	case *PathExpr:
		if all(v.Start) {
			return true
		}
		for _, s := range v.Steps {
			if all(s.Preds...) || all(s.Postfix) {
				return true
			}
		}
		return false
	case *FilterExpr:
		return all(v.Primary) || all(v.Preds...)
	case *SequenceExpr:
		return all(v.Items...)
	case *RangeExpr:
		return all(v.From, v.To)
	case *IfExpr:
		return all(v.Cond, v.Then, v.Else)
	case *ForExpr:
		return binds(v.Binds) || all(v.Body)
	case *LetExpr:
		return binds(v.Binds) || all(v.Body)
	case *QuantExpr:
		return binds(v.Binds) || all(v.Satisfies)
	case *InstanceOfExpr:
		return all(v.X)
	case *TreatExpr:
		return all(v.X)
	case *CastExpr:
		return all(v.X)
	case *SimpleMapExpr:
		return all(v.Steps...)
	case *LookupExpr:
		return all(v.Base, v.Key)
	}
	return true
}

// holdsFuncItem reports whether e holds a construct through which position()
// or last() could be called by another name than a plain function call: a
// function reference, an arrow call, an inline function, a dynamic call, or
// a constructor that may hold one.
func holdsFuncItem(e Expr) bool {
	return walkExprs(e, func(x Expr) bool {
		_, ref := x.(*NamedFuncRef)
		return ref
	})
}

// focusOnly reports whether e's value is a function of the context node (and
// its position) alone: no variables, no function outside a list of ones that
// read nothing else. The value of such an expression on a node of a finished
// tree never changes.
func focusOnly(e Expr) bool {
	return !walkExprs(e, notFocusOnly)
}

// notFocusOnly is the test of one expression node for focusOnly.
func notFocusOnly(x Expr) bool {
	switch v := x.(type) {
	case *VarRef, *NamedFuncRef, *ForExpr, *LetExpr, *QuantExpr, *Placeholder:
		return true
	case *FuncCall:
		return v.Prefix != "" || !focusOnlyFuncs[v.Local]
	}
	return false
}

// focusOnlyFuncs are the built-in functions focusOnly admits: each reads its
// arguments, the focus and the static context.
var focusOnlyFuncs = map[string]bool{
	"position": true, "last": true, "count": true, "not": true, "exists": true, "empty": true,
	"boolean": true, "true": true, "false": true, "string": true, "number": true, "data": true,
	"normalize-space": true, "string-length": true, "concat": true, "contains": true,
	"starts-with": true, "ends-with": true, "substring": true, "substring-before": true,
	"substring-after": true, "translate": true, "upper-case": true, "lower-case": true,
	"string-join": true, "matches": true, "local-name": true, "name": true,
	"namespace-uri": true, "node-name": true, "sum": true, "min": true, "max": true,
	"abs": true, "floor": true, "ceiling": true, "round": true, "has-children": true,
	"tokenize": true, "replace": true, "distinct-values": true, "avg": true, "reverse": true,
	"head": true, "tail": true, "subsequence": true, "compare": true, "codepoint-equal": true,
	"string-to-codepoints": true, "codepoints-to-string": true, "generate-id": true,
}

// keptMemo remembers the children of parent that a pattern step with
// focusOnly predicates selects, in document order.
type keptMemo struct {
	used   uint32 // sibMemos.clock when asked for last
	step   *Step
	parent *xmltree.Node
	last   *xmltree.Node // the parent's last child then, with nch the sign of the same list
	nch    int
	kept   nodeLookup
}

// holds reports whether n is one of e's nodes.
func (e *keptMemo) holds(n *xmltree.Node) bool { return e.kept.holds(n) }

// nodeLookup is a set of nodes asked many times whether it holds one: by
// binary search when it is in document order in one numbered tree.
type nodeLookup struct {
	ns        []*xmltree.Node
	ascending bool
}

func newNodeLookup(ns []*xmltree.Node) nodeLookup {
	return nodeLookup{ns: ns, ascending: xmltree.Ascending(ns)}
}

func (l nodeLookup) holds(n *xmltree.Node) bool {
	if l.ascending {
		return xmltree.FindAscending(l.ns, n)
	}
	for _, m := range l.ns {
		if sameNode(m, n) {
			return true
		}
	}
	return false
}

// startMemo remembers the set a pattern's leading expression (match="$v",
// match="key('k', 'x')/a") gave last: a variable's value or a key's list is
// handed out itself, the same array every time, and so is looked into, once
// seen twice, instead of read through for every node matched. The set is
// held here, so its array cannot be another set's while it is compared with.
type startMemo struct {
	expr Expr
	set  nodeLookup
	seen bool
}

func (s *ArgStack) startSet(ex Expr, ns NodeSet) nodeLookup {
	if s.sibs == nil {
		s.sibs = new(sibMemos)
	}
	m := &s.sibs.start
	if m.expr == ex && len(m.set.ns) == len(ns) && &m.set.ns[0] == &ns[0] {
		if !m.seen {
			m.seen = true
			m.set = newNodeLookup(ns)
		}
		return m.set
	}
	*m = startMemo{expr: ex, set: nodeLookup{ns: ns}}
	return m.set
}

// anchorKey is an expression pattern and a node it was evaluated from.
type anchorKey struct {
	ex     Expr
	anchor *xmltree.Node
	all    bool // from anchor and all nodes below it (matchFarPattern)
}

// maxAnchorSets bounds the sets remembered; past it they start afresh.
const maxAnchorSets = 64

// anchorSet returns what ex, which is focusOnly, selects from anchor, when
// it is remembered.
func (s *ArgStack) anchorSet(ex Expr, anchor *xmltree.Node, all bool) (nodeLookup, bool) {
	if s.sibs == nil {
		return nodeLookup{}, false
	}
	l, ok := s.sibs.anchors[anchorKey{ex, anchor, all}]
	return l, ok
}

func (s *ArgStack) keepAnchorSet(ex Expr, anchor *xmltree.Node, ns NodeSet, all bool) {
	if s.sibs == nil {
		s.sibs = new(sibMemos)
	}
	if s.sibs.anchors == nil || len(s.sibs.anchors) >= maxAnchorSets {
		s.sibs.anchors = map[anchorKey]nodeLookup{}
	}
	s.sibs.anchors[anchorKey{ex, anchor, all}] = newNodeLookup(ns)
}

// keptMemo returns the memo for step and parent, when its list still stands,
// or an empty slot to fill (kept is false).
func (s *ArgStack) keptMemo(step *Step, parent *xmltree.Node) (e *keptMemo, kept bool) {
	if s.sibs == nil {
		s.sibs = new(sibMemos)
	}
	ch := parent.Children
	s.sibs.clock++
	old := &s.sibs.kept[0]
	for i := range s.sibs.kept {
		e := &s.sibs.kept[i]
		if e.step == step && e.parent == parent {
			e.used = s.sibs.clock
			return e, e.nch == len(ch) && ch[len(ch)-1] == e.last
		}
		if e.used < old.used {
			old = e
		}
	}
	*old = keptMemo{used: s.sibs.clock}
	return old, false
}

// FocusOnly reports whether the pattern matches a node by the node alone: a
// location path in every alternative whose predicates read nothing of the
// dynamic context but their focus (focusOnly).
func (p *Pattern) FocusOnly() bool {
	if len(p.exprAlts) > 0 || len(p.alts) == 0 {
		return false
	}
	for _, pe := range p.alts {
		if pe.Start != nil {
			return false
		}
		for _, s := range pe.Steps {
			if s.Postfix != nil {
				return false
			}
			for _, pr := range s.Preds {
				if !focusOnly(pr) {
					return false
				}
			}
		}
	}
	return true
}

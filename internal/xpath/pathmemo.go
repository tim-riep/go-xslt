package xpath

import (
	"sync/atomic"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// A path whose value depends on the tree it starts in and on nothing else —
// //item/@ref in a predicate, count(//item) in a template, $config//rule —
// selects the same nodes every time it is evaluated from there, yet walked the
// document for each: //item[@id = //item/@ref] was quadratic. A run
// remembers, per path expression, the start it was evaluated from last; the
// second evaluation from the same start keeps the set it built, and the later
// ones hand it out.
//
// What a path selects is a function of the start alone when its predicates
// are focusOnly, and a tree does not change once an expression can reach it
// (a streamed document's does, and an XSD assertion tree's nodes are used
// again for the next: neither is remembered). The set is shared by all who
// get it, as a variable's value or a key's node list is: it is never written
// to, and its capacity is cut so that an append copies it.

// pathMemo is what an ArgStack remembers for one path expression.
type pathMemo struct {
	node  *xmltree.Node // the one node started from, or
	nodes NodeSet       // the set (a variable's value), compared by its array
	dns   string        // the default element namespace then
	lim   int           // evalPathInto's lim for set
	seen  bool          // evaluated from this start before
	kept  bool          // set, or v, holds the value
	set   NodeSet
	size  int
	v     Object // the value when it is no node set (evalPathNodes)
}

// maxMemoNodes bounds the items all of an ArgStack's kept values hold.
const maxMemoNodes = 1 << 21

// memoLargeSet is the size of a start set from which evaluating even a cheap
// path again (memoLargeSets) costs more than remembering it.
const memoLargeSet = 16

// memoChildrenMin is the number of children of the node an upPath goes up to
// from which the rest of it is remembered.
var memoChildrenMin = 32

// maxMemoExprs bounds the expressions an ArgStack remembers something for:
// xsl:evaluate and fn:transform parse new ones for as long as a run lasts.
const maxMemoExprs = 1024

// What pathMemoUse decides, once per PathExpr.
const (
	memoNever     = 1 // undecided is 0
	memoAlways    = 2
	memoLargeSets = 3 // worth it only from a start set of some size
	memoRuns      = 4 // a part of an axisRun from each single node
	memoLookup    = 5 // candidates picked by a compared value (lookupPlan)
	memoUp        = 6 // steps up to one node, then a path of one of these uses
	memoChildren  = 7 // worth it from a node of many children
	memoPicked    = 8 // $items[@k = $v]/@n: the rest is remembered with the kept set

	memoFocus = 9 // a relative path: worth it from the focus of a long loop (ArgStack.loopNode)

	memoSplit = 10 // following-sibling::x[1]/preceding-sibling::y: from one node, a part of an axisRun

	memoRunValues = 11 // preceding-sibling::x/number(@n): the values of a part of an axisRun

	memoCut = 12 // ../x[position() <= $n]/@k: a part of what all x have (belowCut)

	// memoPrefix is added when a step's name test is written with a prefix
	// or a namespace, whose checks evalPathInto makes on every evaluation.
	memoPrefix = 16
)

// memoSlot is embedded in PathExpr: its pathMemoUse, once decided.
type memoSlot struct {
	use  atomic.Uint32
	look atomic.Pointer[lookupPlan] // set before use says memoLookup
	up   atomic.Pointer[upPath]     // set before use says memoUp

	split atomic.Pointer[splitPath] // set before use says memoSplit
}

// splitPath is a path in two: the tail is an axisRun's.
type splitPath struct{ head, tail *PathExpr }

func (n *PathExpr) splitPathOf(ctx *Context) *splitPath {
	for i, s := range n.Steps {
		if s.Postfix != nil {
			return nil
		}
		if i == 0 {
			continue
		}
		tail := &PathExpr{Steps: n.Steps[i:]}
		if tail.isAxisRun(ctx) {
			tail.memo.use.Store(memoRuns)
			return &splitPath{head: &PathExpr{Steps: n.Steps[:i:i]}, tail: tail}
		}
	}
	return nil
}

// evalFrom evaluates a path without a start from the node cn.
func evalFrom(n *PathExpr, cn *xmltree.Node, ctx *Context) (NodeSet, Object, error) {
	sub := scratchCtx(ctx)
	sub.copyOf(ctx)
	sub.captured = false
	sub.Node, sub.CtxItem, sub.Pos, sub.Size = cn, cn, 1, 1
	ns, v, err := evalPathNodes(n, sub)
	ctx.ArgStack.giveCtx(sub)
	return ns, v, err
}

// upPath is a path that goes up first: ../item[@ref = $id], ancestor::r//x.
// From every child it goes the same way after that, so what is remembered is
// remembered for the rest of it, from the node it goes up to.
type upPath struct {
	other uint32 // the use from a start that does not lead to one node, if any
	steps int    // those up
	rest  *PathExpr
}

// upPathOf returns n's upPath, when there is something to remember for it.
func (n *PathExpr) upPathOf(ctx *Context) *upPath {
	ups := 0
	for ; ups < len(n.Steps); ups++ {
		s := n.Steps[ups]
		if isPlainCall(s.Postfix, "root") {
			continue
		}
		if s.Postfix != nil || s.Fuse != nil || len(s.Preds) > 0 || s.Test.TypedElem || s.Test.Kind != testNode && s.Test.Kind != testName ||
			s.Axis != "parent" && s.Axis != "ancestor" && s.Axis != "ancestor-or-self" {
			break
		}
	}
	if ups == 0 || ups == len(n.Steps) || n.Absolute {
		return nil
	}
	rest := &PathExpr{Steps: n.Steps[ups:]}
	first := rest.Steps[0]
	if first.Postfix != nil || !first.downward() {
		return nil
	}
	use := uint32(memoChildren)
	if p := lookupPlanOf(rest, ctx); p != nil {
		rest.memo.look.Store(p)
		use = memoLookup
	} else {
		if first.Axis == "attribute" {
			return nil
		}
		for _, s := range rest.Steps {
			if s.Postfix != nil && !valueOnly(s.Postfix, ctx) {
				return nil
			}
			for _, p := range s.Preds {
				if _, lit := p.(*LiteralExpr); !lit && !valueOnly(p, ctx) {
					return nil
				}
			}
		}
	}
	rest.memo.use.Store(use)
	return &upPath{steps: ups, rest: rest}
}

func (s *Step) downward() bool {
	switch s.Axis {
	case "child", "attribute", "descendant", "descendant-or-self":
		return true
	}
	return false
}

// climb returns the one node the steps up lead to from cn, or nil when there
// is none or several.
func (u *upPath) climb(n *PathExpr, cn *xmltree.Node, ctx *Context) *xmltree.Node {
	for _, s := range n.Steps[:u.steps] {
		if s.Postfix != nil { // root()
			cn = effectiveRoot(cn)
			continue
		}
		m, err := newStepMatcher(s, ctx, nil)
		if err != nil {
			return nil
		}
		c := cn
		if s.Axis != "ancestor-or-self" {
			c = baseURIParent(cn)
		}
		cn = nil
		for ; c != nil; c = baseURIParent(c) {
			if m.match(c) {
				if cn != nil {
					return nil
				}
				cn = c
			}
			if s.Axis == "parent" {
				break
			}
		}
		if cn == nil {
			return nil
		}
	}
	return cn
}

// pathMemoUse says whether the value of n may be remembered.
func (n *PathExpr) pathMemoUse(ctx *Context) uint32 {
	u := n.memoUseOf(ctx)
	for _, s := range n.Steps {
		if s.Test.Prefix != "" || s.Test.Braced && s.Test.URI == nsXMLNS {
			u |= memoPrefix
			break
		}
	}
	n.memo.use.Store(u)
	return u
}

func (n *PathExpr) memoUseOf(ctx *Context) uint32 {
	u := uint32(memoNever)
	costly := n.Absolute
	ok := len(n.Steps) > 0
	if ok && !n.Absolute && n.isAxisRun(ctx) {
		return memoRuns
	}
	if last := len(n.Steps) - 1; last > 0 && !n.Absolute && n.Steps[last].Postfix != nil {
		p := n.Steps[last].Postfix
		if head := (&PathExpr{Steps: n.Steps[:last:last]}); head.isAxisRun(ctx) && valueOnly(p, ctx) && exprPosUse(p)&(posReads|posLast) == 0 {
			head.memo.use.Store(memoRuns)
			n.memo.split.Store(&splitPath{head: head, tail: &PathExpr{Steps: n.Steps[last:]}})
			return memoRunValues
		}
	}
	switch st := n.Start.(type) {
	case nil:
		ok = ok && n.Absolute
	case *VarRef:
	case *UnionExpr:
		// (preceding-sibling::x | .)/@n: see widerPart.
		if ok && stepsOnly(n.Steps, ctx) {
			return memoPicked
		}
		ok = false
	case *FilterExpr:
		if ok && stepsOnly(n.Steps, ctx) && lookupPlanOf(n, ctx) == nil {
			return memoPicked
		}
		ok = false
	case *FuncCall:
		if ok && st.Prefix == "" && st.Local == "subsequence" && stepsOnly(n.Steps, ctx) {
			return memoPicked
		}
		ok = ok && st.Prefix == "" && (st.Local == "doc" || st.Local == "document" || st.Local == "root" || st.Local == "current-group")
	default:
		ok = false
	}
	for _, s := range n.Steps {
		if s.Postfix != nil {
			ok = ok && valueOnly(s.Postfix, ctx)
			continue
		}
		switch s.Axis {
		case "descendant", "descendant-or-self", "following", "preceding":
			costly = true
		}
		for _, p := range s.Preds {
			if _, lit := p.(*LiteralExpr); lit {
				continue
			}
			costly = true
			ok = ok && valueOnly(p, ctx)
		}
	}
	if ok {
		if u = memoLargeSets; costly {
			u = memoAlways
		}
		// $i/../item: what is below the one parent of many a $i.
		if _, isVar := n.Start.(*VarRef); isVar {
			if up := n.upPathOf(ctx); up != nil {
				up.other = u
				n.memo.up.Store(up)
				u = memoUp
			}
		}
	} else if up := n.upPathOf(ctx); up != nil {
		n.memo.up.Store(up)
		u = memoUp
	} else if p := lookupPlanOf(n, ctx); p != nil {
		n.memo.look.Store(p)
		u = memoLookup
	} else if n.Start == nil && !n.Absolute && n.focusPath(ctx) {
		u = memoFocus
	} else if sp := n.splitPathOf(ctx); sp != nil && u != memoAlways {
		n.memo.split.Store(sp)
		u = memoSplit
	} else if sp := n.cutPathOf(ctx); sp != nil && u != memoAlways {
		n.memo.split.Store(sp)
		u = memoCut
	}
	return u
}

// cutPathOf divides n behind a child step whose one predicate selects a range of positions.
func (n *PathExpr) cutPathOf(ctx *Context) *splitPath {
	for i, s := range n.Steps[:max(len(n.Steps)-1, 0)] {
		if s.Postfix != nil {
			return nil
		}
		if len(s.Preds) == 0 {
			continue
		}
		if len(s.Preds) > 1 || s.Axis != "child" || !lazyStep(s, ctx) || predShapeOf(s.Preds[0], ctx) != predPos || !stepsOnly(n.Steps[i+1:], ctx) {
			return nil
		}
		return &splitPath{head: &PathExpr{Steps: n.Steps[: i+1 : i+1]}, tail: &PathExpr{Steps: n.Steps[i+1:]}}
	}
	return nil
}

// focusPath reports whether n selects what it does from the focus node
// downwards, by its steps alone.
func (n *PathExpr) focusPath(ctx *Context) bool {
	return len(n.Steps) > 0 && n.Steps[0].Postfix == nil && n.Steps[0].downward() && (n.Steps[0].Axis != "attribute" || len(n.Steps) > 1) && stepsOnly(n.Steps, ctx)
}

// rememberedPath answers path n, evaluated from one or current, from what the
// run remembers (pathMemo, axisRunPart); done is false when it has to be
// evaluated.
func rememberedPath(n *PathExpr, use uint32, ctx *Context, one *xmltree.Node, current NodeSet, lim int) (ns NodeSet, v Object, done bool, err error) {
	if ctx == nil || ctx.ArgStack == nil {
		return nil, nil, false, nil
	}
	if one == nil && len(current) == 1 {
		one, current = current[0], nil
	}
	switch use &^ memoPrefix {
	case memoRuns:
		if one == nil && len(current) > 1 && !disableLazy {
			// The nodes beside a group of siblings are those beside its last (or first) one.
			// (The predicates of a run are of the node alone.)
			if ess := essentialContexts(n.Steps[0].Axis, current); len(ess) == 1 {
				one = ess[0]
			}
		}
		if one != nil {
			ns, done = ctx.ArgStack.axisRunSet(n, ctx, one, lim)
		}
		return ns, nil, done, nil
	case memoAlways:
		return ctx.ArgStack.pathMemo(n, ctx, one, current, lim)
	case memoChildren:
		if one != nil && len(one.Children) >= memoChildrenMin {
			return ctx.ArgStack.pathMemo(n, ctx, one, nil, lim)
		}
	case memoLargeSets:
		if len(current) >= memoLargeSet {
			return ctx.ArgStack.pathMemo(n, ctx, one, current, lim)
		}
	}
	return nil, nil, false, nil
}

// valueOnly is focusOnly admitting the constructors of the XML Schema types
// too, whose prefix the static context ctx resolves.
func valueOnly(e Expr, ctx *Context) bool {
	return !walkExprs(e, func(x Expr) bool {
		if v, call := x.(*FuncCall); call && v.Prefix != "" {
			return !valueCall(v, ctx)
		}
		return notFocusOnly(x)
	})
}

// valueCall reports whether v, written with a prefix, calls a function whose
// result is a function of its arguments alone.
func valueCall(v *FuncCall, ctx *Context) bool {
	if isSchemaConstructor(v, ctx) {
		return true
	}
	if ctx == nil || v.Prefix == "" {
		return false
	}
	uri, err := resolvePrefix(ctx, v.Prefix)
	if err != nil {
		return false
	}
	switch uri {
	case nsMath:
		return true
	case nsMap:
		return v.Local == "keys" || v.Local == "get" || v.Local == "contains" || v.Local == "size"
	case nsArray:
		return v.Local == "get" || v.Local == "size"
	}
	return false
}

// isSchemaConstructor reports whether v calls the constructor of an XML
// Schema type whose result is a function of the argument alone.
func isSchemaConstructor(v *FuncCall, ctx *Context) bool {
	if ctx == nil {
		return false
	}
	uri, err := resolvePrefix(ctx, v.Prefix)
	return err == nil && uri == nsXS && v.Local != "QName" && v.Local != "NOTATION"
}

// pathMemo answers path n from its memo: done reports that ns, v or err is
// the path's value, as evalPathInto's. one or current is the start it is evaluated from.
func (s *ArgStack) pathMemo(n *PathExpr, ctx *Context, one *xmltree.Node, current NodeSet, lim int) (ns NodeSet, v Object, done bool, err error) {
	if s.treesReused || s.memoBusy == n || disableLazy || ctx.PatternTop != nil {
		return nil, nil, false, nil
	}
	if one == nil {
		_, isVar := n.Start.(*VarRef)
		if f, isCall := n.Start.(*FuncCall); isCall {
			isVar = f.Local == "current-group"
		}
		if !isVar || len(current) < memoLargeSet {
			return nil, nil, false, nil
		}
	}
	m := s.paths[n]
	if m == nil {
		if s.paths == nil || len(s.paths) >= maxMemoExprs {
			s.paths, s.memoNodes = map[*PathExpr]*pathMemo{}, 0
		}
		m = new(pathMemo)
		s.paths[n] = m
	}
	same := m.seen && m.node == one && len(m.nodes) == len(current) && (one != nil || &m.nodes[0] == &current[0]) && m.dns == ctx.DefaultElemNS
	if !same {
		s.memoNodes -= m.size
		*m = pathMemo{node: one, nodes: current, dns: ctx.DefaultElemNS, seen: true}
		return nil, nil, false, nil
	}
	if m.kept {
		if m.lim == 0 || m.lim == lim {
			return m.set, m.v, true, nil
		}
		return nil, nil, false, nil
	}
	if s.memoNodes >= maxMemoNodes || (one != nil && changingTree(one)) || (one == nil && changingTree(current[0])) {
		return nil, nil, false, nil
	}
	from := ctx
	if one != nil && n.Start == nil && !n.Absolute {
		// The rest of an upPath: it starts at the node gone up to.
		from = scratchCtx(ctx)
		from.copyOf(ctx)
		from.captured = false
		from.Node, from.CtxItem, from.Pos, from.Size = one, one, 1, 1
	}
	busy := s.memoBusy
	s.memoBusy = n
	ns, v, _, err = evalPathInto(n, from, nil, lim)
	s.memoBusy = busy
	if from != ctx {
		s.giveCtx(from)
	}
	if err != nil {
		return nil, nil, true, err
	}
	m.kept, m.set, m.v, m.lim = true, ns[:len(ns):len(ns)], v, lim
	m.size = len(ns)
	if seq, isSeq := v.(Sequence); isSeq {
		m.size = len(seq)
	}
	s.memoNodes += m.size
	return m.set, v, true, nil
}

// unfinishedTree reports whether n's tree may still change: a streamed
// document, or the collector a sequence is gathered under.
func unfinishedTree(n *xmltree.Node) bool {
	root := n.Root()
	return root.Streamed() || root.NoAtomicMerge()
}

// changingTree is unfinishedTree for what depends on the nodes alone, not on where
// they are: the items of a typed variable, whose collector is no parent of theirs but
// holds them as if it were, are finished once the value was handed out.
func changingTree(n *xmltree.Node) bool {
	root := n.Root()
	return root.Streamed() || root.Collecting()
}

// holderMemo is the list of the nodes below one node (and it itself) that have
// children, in document order: what the step "//" before a child step with
// predicates (//item[$n], which is no descendant step) has to go through. For
// //a[$n], asked for with one $n after the other, it is made once.
type holderMemo struct {
	node *xmltree.Node
	set  NodeSet // not nil once made
}

// of returns the list for cn, or nil when it is asked for the first time or
// may not be kept.
func (m *holderMemo) of(cn *xmltree.Node, elems bool, s *ArgStack) NodeSet {
	if m.node != cn {
		*m = holderMemo{node: cn}
		return nil
	}
	if m.set == nil {
		if s.treesReused || unfinishedTree(cn) {
			return nil
		}
		m.set = appendHolders(make(NodeSet, 0, 16), cn, elems)
		m.set = m.set[:len(m.set):len(m.set)]
	}
	return m.set
}

// holdersStep reports whether step, on the descendant-or-self axis, selects
// every node, and next only looks at the children of each.
func holdersStep(step, next *Step, ctx *Context) bool {
	return step.Test.Kind == testNode && len(step.Preds) == 0 && step.Postfix == nil && next.Axis == "child" && next.Postfix == nil &&
		!step.Test.TypedElem && ctx.PatternTop == nil && !disableLazy
}

// appendHolders appends n and the nodes below it that have children; elems
// says that only element children count.
func appendHolders(dst NodeSet, n *xmltree.Node, elems bool) NodeSet {
	at := len(dst)
	if !elems && len(n.Children) > 0 {
		dst = append(dst, n)
	}
	for _, c := range n.Children {
		if elems && c.Kind == xmltree.KindElement && len(dst) == at {
			dst = append(dst, n)
		}
		if len(c.Children) > 0 {
			dst = appendHolders(dst, c, elems)
		}
	}
	return dst
}

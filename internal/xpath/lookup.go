package xpath

import (
	"math"
	"slices"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// //item[@id = $ref], $items[@sku = current()/@sku], preceding-sibling::x[@k =
// current()/@k]: a predicate that compares something of the node with a value
// from outside picks a few nodes out of many, and evaluated for one reference
// after the other it read all of them each time — the quadratic lookup
// xsl:key exists for. A run that evaluates such a path from the same start a
// second time files the candidates by the compared value and answers from
// that index, as key() does.
//
// The index answers only where a hash lookup is the comparison: values that
// compare as strings under the codepoint collation, or as doubles. Any other
// value on either side — a date, an xs:float, an untyped value that is no
// number beside a number, an integer beyond a double's exact range — leaves
// the path to the ordinary evaluation, errors included.

// lookupPlan says how a path (or a filter) is a lookup: decided once per
// expression.
type lookupPlan struct {
	at     int       // the step the predicate is on
	cands  *PathExpr // the path up to that step without its predicates, from the start node
	run    *PathExpr // the step alone, for one of axisRun's axes
	key    Expr      // the side of the comparison that reads the node
	other  Expr      // the side that does not read the focus
	value  bool      // eq rather than =
	exact  bool      // the first predicate is the comparison and nothing else
	preds  []Expr
	revers bool
	scan   []scanComp // instead of key and other: comparisons read off columns
	each   bool       // the predicates after the first are applied parent by parent
}

// lookupMin is the number of candidates from which an index is made.
const lookupMin = 32

// lookupLazy is how many evaluations a reader of part of the set makes first:
// each may end early.
const lookupLazy = 8

// lookupPlanOf returns path n's plan, or nil.
func lookupPlanOf(n *PathExpr, ctx *Context) *lookupPlan {
	for i := 0; i < len(n.Steps); i++ {
		s := n.Steps[i]
		if s.Postfix != nil {
			return nil
		}
		if s.Fuse != nil {
			s = s.Fuse
			i++
		}
		if len(s.Preds) == 0 {
			continue
		}
		p := comparisonPlan(s.Preds[0], ctx)
		if p == nil {
			p = scanPlan(s.Preds[0], ctx)
		}
		if p == nil {
			for _, pr := range s.Preds {
				if _, lit := pr.(*LiteralExpr); !lit && !valueOnly(pr, ctx) {
					return nil
				}
			}
			continue
		}
		if !lazyStep(s, ctx) {
			return nil
		}
		if i > 0 && s.Axis == "child" {
			// A position is one among the children of the same parent.
			p.each = len(s.Preds) > 1
		} else if i > 0 {
			// Several context nodes may have nodes among the candidates: a
			// position would be counted for each on its own.
			for _, pr := range s.Preds[1:] {
				if !yesNo(pr) || exprPosUse(pr)&(posReads|posLast) != 0 {
					return nil
				}
			}
		}
		p.at, p.preds = i, s.Preds
		bare := &Step{Axis: s.Axis, AxisExplicit: s.AxisExplicit, Test: s.Test}
		switch s.Axis {
		case "child", "descendant", "descendant-or-self":
		case "preceding-sibling", "following-sibling", "preceding", "following":
			if i > 0 {
				return nil
			}
			p.run = &PathExpr{Steps: []*Step{bare}}
			p.run.memo.use.Store(memoRuns)
			p.revers = isReverseAxis(s.Axis)
			return p
		default:
			return nil
		}
		var steps []*Step
		if n.Steps[i] != s { // fused with the step before
			steps = append(append(steps, n.Steps[:i-1]...), bare)
		} else {
			steps = append(append(steps, n.Steps[:i]...), bare)
		}
		p.cands = &PathExpr{Steps: steps}
		return p
	}
	return nil
}

// comparisonPlan returns the plan's comparison when pred is one, or a
// conjunction that begins with one.
func comparisonPlan(pred Expr, ctx *Context) *lookupPlan {
	p := &lookupPlan{exact: true}
	if b, ok := pred.(*BinaryExpr); ok && (b.Op != "and" || exprPosUse(pred)&(posReads|posLast) != 0) {
		return nil // (a position is one among all the candidates)
	}
	for {
		b, ok := pred.(*BinaryExpr)
		if !ok || b.Op != "and" {
			break
		}
		pred, p.exact = b.L, false
	}
	c, ok := pred.(*CompareExpr)
	if !ok || c.genID || !(c.Kind == compGeneral && c.Op == "=" || c.Kind == compValue && c.Op == "eq") {
		return nil
	}
	p.value = c.Kind == compValue
	switch {
	case readsNode(c.L, ctx) && focusFree(c.R, ctx):
		p.key, p.other = c.L, c.R
	case readsNode(c.R, ctx) && focusFree(c.L, ctx):
		p.key, p.other = c.R, c.L
	default:
		return nil
	}
	return p
}

// readsNode reports whether e's value is a function of the context node.
func readsNode(e Expr, ctx *Context) bool {
	return valueOnly(e, ctx) && exprPosUse(e)&(posReads|posLast) == 0 && !focusFree(e, ctx)
}

// focusFree reports whether e has the same value whatever the focus: it is
// made of literals, variables, current() and what is computed from them. It
// is conservative.
func focusFree(e Expr, ctx *Context) bool {
	all := func(es ...Expr) bool {
		for _, x := range es {
			if !focusFree(x, ctx) {
				return false
			}
		}
		return true
	}
	own := func(preds []Expr) bool { // evaluated with a focus of their own
		for _, p := range preds {
			if _, lit := p.(*LiteralExpr); !lit && !valueOnly(p, ctx) {
				return false
			}
		}
		return true
	}
	switch v := e.(type) {
	case *LiteralExpr, *VarRef:
		return true
	case *FuncCall:
		if v.Prefix != "" {
			return len(v.Args) > 0 && isSchemaConstructor(v, ctx) && all(v.Args...)
		}
		switch v.Local {
		case "current", "current-group", "current-grouping-key":
			return len(v.Args) == 0
		case "position", "last":
			return false
		case "true", "false":
			return true
		}
		return focusOnlyFuncs[v.Local] && len(v.Args) > 0 && all(v.Args...)
	case *PathExpr:
		if v.Start == nil || !focusFree(v.Start, ctx) {
			return false
		}
		for _, s := range v.Steps {
			if s.Postfix != nil && !valueOnly(s.Postfix, ctx) || !own(s.Preds) {
				return false
			}
		}
		return true
	case *FilterExpr:
		return focusFree(v.Primary, ctx) && own(v.Preds)
	case *BinaryExpr:
		return all(v.L, v.R)
	case *UnaryExpr:
		return focusFree(v.X, ctx)
	case *StringConcatExpr:
		return all(v.Parts...)
	case *SequenceExpr:
		return all(v.Items...)
	case *LookupExpr:
		return focusFree(v.Base, ctx) && (v.Wild || focusFree(v.Key, ctx))
	case *IfExpr:
		return all(v.Cond, v.Then, v.Else)
	case *CompareExpr:
		return all(v.L, v.R)
	}
	return false
}

// valueIndex files candidates by the values of a key expression.
type valueIndex struct {
	from  NodeSet          // the candidates, or
	items []Item           // those that are not all nodes
	strs  map[string]int32 // a value's first place in at; nil when the values are numbers
	nums  map[float64]int32
	at    []int32 // the candidate of each value
	next  []int32 // the next place of the same value, -1 at the end
	numed []int32 // next for nums, when strs is there too

	untyped bool // every value is untyped: they are numbers beside a number
	multi   bool // some candidate has more than one value
	tried   bool // nums was looked at
}

// newValueIndex evaluates key on every candidate; nil when the values are not
// all strings (or untyped) or all numbers.
func newValueIndex(from NodeSet, items []Item, key Expr, ctx *Context) *valueIndex {
	x, strs, nums, ok := gatherValues(from, items, key, ctx)
	switch {
	case !ok:
		return nil
	case len(nums) == 0:
		x.strs, x.next = chain(strs)
	case len(strs) == 0:
		x.tried = true
		x.nums, x.numed = chain(nums)
	default:
		return nil
	}
	return x
}

// gatherValues evaluates key on every candidate; ok is false when some value
// is neither a string (or untyped) nor a number.
func gatherValues(from NodeSet, items []Item, key Expr, ctx *Context) (x *valueIndex, strs []string, nums []float64, ok bool) {
	x = &valueIndex{from: from, items: items, untyped: true}
	sub := scratchCtx(ctx)
	*sub = Context{SchemaTypes: ctx.SchemaTypes, Pos: 1, Size: 1, Vars: ctx.Vars, NS: ctx.NS, Funcs: ctx.Funcs, Resolver: ctx.Resolver, BaseURI: ctx.BaseURI, BaseNode: ctx.BaseNode, DecimalFormats: ctx.DecimalFormats, DefaultElemNS: ctx.DefaultElemNS, DefaultCollation: ctx.DefaultCollation, RootlessTree: ctx.RootlessTree, nowCache: ctx.nowCache, Interrupt: ctx.Interrupt, locals: ctx.locals, BC10: ctx.BC10, ArgStack: ctx.ArgStack}
	defer ctx.ArgStack.giveCtx(sub)
	size := x.size()
	x.at = make([]int32, 0, size)
	for i := 0; i < size; i++ {
		if ctx.poll() != nil {
			return nil, nil, nil, false
		}
		sub.reuseFrom(ctx)
		sub.Pos, sub.Size = 1, 1
		if items == nil {
			sub.Node = from[i]
		} else if n, isNode := items[i].(*xmltree.Node); isNode {
			sub.Node = n
		} else {
			sub.CtxItem = items[i]
		}
		v, err := evalExpr(key, sub)
		if err != nil || sub.captured {
			return nil, nil, nil, false
		}
		before := len(x.at)
		ns, isNodes := v.(NodeSet)
		if typed, ok := typedSet(ns); !ok {
			return nil, nil, nil, false
		} else if typed != nil {
			v, isNodes = typed, false
		}
		if isNodes {
			for _, k := range ns {
				x.untyped = x.untyped && nodeAtomizesUntyped(k)
				strs = append(strs, k.StringValue())
				x.at = append(x.at, int32(i))
			}
		} else {
			for j, c := 0, itemCount(v); j < c; j++ {
				switch it := itemAt(v, j).(type) {
				case string:
					x.untyped = false
					strs = append(strs, it)
				case float64:
					nums = append(nums, it)
				case *Atomic:
					if isComparableAsString(it) {
						x.untyped = x.untyped && it.T == XSuntypedAtomic
						strs = append(strs, it.Lexical())
					} else if f, ok := exactDouble(it); ok {
						nums = append(nums, f)
					} else {
						return nil, nil, nil, false
					}
				case *xmltree.Node:
					if !it.Untyped() {
						return nil, nil, nil, false
					}
					x.untyped = x.untyped && nodeAtomizesUntyped(it)
					strs = append(strs, it.StringValue())
				default:
					return nil, nil, nil, false
				}
				x.at = append(x.at, int32(i))
			}
		}
		x.multi = x.multi || len(x.at) > before+1
	}
	return x, strs, nums, true
}

// size is the number of candidates.
func (x *valueIndex) size() int { return len(x.from) + len(x.items) }

// chain links the places of equal values, in order.
func chain[T comparable](vals []T) (map[T]int32, []int32) {
	first := make(map[T]int32, len(vals))
	next := make([]int32, len(vals))
	for i := len(vals) - 1; i >= 0; i-- {
		next[i] = -1
		if j, ok := first[vals[i]]; ok {
			next[i] = j
		}
		first[vals[i]] = int32(i)
	}
	return first, next
}

// exactDouble is a numeric atom's value as the double it compares as, when
// comparing the doubles is comparing the values.
func exactDouble(a *Atomic) (float64, bool) {
	if !a.IsNumeric() || a.T == XSfloat {
		return 0, false
	}
	if isIntegerType(a.T) {
		if v, ok := a.intFast(); !ok || v > maxExactInt || v < -maxExactInt {
			return 0, false
		}
	} else if a.T == XSdecimal && !exactAsDouble(a) {
		return 0, false
	}
	return a.Float(), true
}

// exactAsDouble reports whether decimal a has at most 15 significant digits:
// no two such decimals, nor one and an integer up to maxExactInt, are the same
// double.
func exactAsDouble(a *Atomic) bool {
	m, _, ok := a.decFast()
	return ok && m < 1e15 && m > -1e15
}

// numbers makes nums from untyped values, which are cast to xs:double beside
// a number; false when one does not cast.
func (x *valueIndex) numbers() bool {
	if !x.tried {
		x.tried = true
		if !x.untyped {
			return false
		}
		vals := make([]float64, len(x.at))
		for s, i := range x.strs {
			f, ok := doubleOfLexical(s)
			if !ok {
				return false
			}
			for ; i >= 0; i = x.next[i] {
				vals[i] = f
			}
		}
		x.nums, x.numed = chain(vals)
	}
	return x.nums != nil
}

// typedSet is a set with nodes that have a typed value as the sequence of the
// values, nil for a set of untyped nodes; ok is false when there is an error.
func typedSet(ns NodeSet) (seq Sequence, ok bool) {
	for _, n := range ns {
		if n == nil || n.Untyped() {
			continue
		}
		items, err := Atomize(ns)
		if err != nil {
			return nil, false
		}
		if items == nil {
			items = []Item{}
		}
		return Sequence(items), true
	}
	return nil, true
}

// find returns the places in from, in order, of the candidates one of whose
// values equals one of v's; ok is false when the ordinary comparison has to
// decide.
func (x *valueIndex) find(v Object, value bool) (places []int32, ok bool) {
	if ns, isNodes := v.(NodeSet); isNodes {
		if typed, ok := typedSet(ns); !ok {
			return nil, false
		} else if typed != nil {
			v = typed
		}
	}
	count := itemCount(v)
	if value && (count > 1 || x.multi) {
		return nil, false
	}
	for i := 0; i < count; i++ {
		var str string
		var num float64
		isNum := false
		untyped := false
		switch it := itemAt(v, i).(type) {
		case string:
			str = it
		case float64:
			num, isNum = it, true
		case *xmltree.Node:
			if it == nil || !it.Untyped() {
				return nil, false
			}
			str, untyped = it.StringValue(), nodeAtomizesUntyped(it)
		case *Atomic:
			if isComparableAsString(it) {
				str, untyped = it.Lexical(), it.T == XSuntypedAtomic
			} else if num, isNum = exactDouble(it); !isNum {
				return nil, false
			}
		default:
			return nil, false
		}
		if !isNum && x.strs == nil {
			// Numbers beside a string: an untyped one is cast.
			if !untyped || value {
				return nil, false
			}
			if num, isNum = doubleOfLexical(str); !isNum {
				return nil, false
			}
		}
		at, has := int32(-1), false
		next := x.next
		if isNum {
			if x.strs != nil && (value || !x.numbers()) {
				return nil, false
			}
			next = x.numed
			if !math.IsNaN(num) {
				at, has = x.nums[num]
			}
		} else {
			at, has = x.strs[str]
		}
		if has {
			for ; at >= 0; at = next[at] {
				places = append(places, x.at[at])
			}
		}
	}
	if count > 1 {
		slices.Sort(places)
	}
	return slices.Compact(places), true
}

// lookupEntry is what a run remembers for one lookup.
type lookupEntry struct {
	node  *xmltree.Node // the one node the path started from, or
	nodes NodeSet       // the candidates, compared by their array, or
	items []Item        // those that are not all nodes, compared alike
	dns   string
	seen  int
	built bool
	index *valueIndex // nil when built: no index can answer
	cols  []column    // instead of index, for a plan that scans
	from  NodeSet     // the candidates of cols
}

// lookupOf returns the entry of a lookup from node or among nodes, emptied
// when it was for others.
func (s *ArgStack) lookupOf(p *lookupPlan, node *xmltree.Node, nodes NodeSet, items []Item, dns string) *lookupEntry {
	e := s.lastLookup
	if s.lastPlan != p {
		if e = s.lookups[p]; e == nil {
			if s.lookups == nil || len(s.lookups) >= maxMemoExprs {
				s.lookups = map[*lookupPlan]*lookupEntry{}
			}
			e = new(lookupEntry)
			s.lookups[p] = e
		}
		s.lastPlan, s.lastLookup = p, e
	}
	if e.seen == 0 || e.node != node || e.dns != dns || len(e.nodes) != len(nodes) || len(nodes) > 0 && &e.nodes[0] != &nodes[0] ||
		len(e.items) != len(items) || len(items) > 0 && &e.items[0] != &items[0] {
		if e.index != nil {
			s.memoNodes -= e.index.size()
		}
		for _, c := range e.cols {
			s.memoNodes -= c.size
		}
		*e = lookupEntry{node: node, nodes: nodes, items: items, dns: dns}
	}
	e.seen++
	return e
}

// ready builds e's index over the candidates; false when there is none.
func (e *lookupEntry) ready(p *lookupPlan, cands NodeSet, ctx *Context) bool {
	if !e.built {
		// (Evaluating the key may use other entries, never this one.)
		e.built = true
		if s := ctx.ArgStack; len(cands) >= lookupMin && s.memoNodes < maxMemoNodes && s.noCarriers(cands) {
			e.build(p, cands, nil, ctx)
		}
	}
	return e.answers()
}

// answers reports whether there is something to answer from.
func (e *lookupEntry) answers() bool { return e.index != nil || e.cols != nil }

func (e *lookupEntry) build(p *lookupPlan, from NodeSet, items []Item, ctx *Context) {
	if p.scan != nil {
		e.from, e.cols = from, newColumns(p.scan, from, items, ctx)
		for _, c := range e.cols {
			ctx.ArgStack.memoNodes += c.size
		}
	} else if e.index = newValueIndex(from, items, p.key, ctx); e.index != nil {
		ctx.ArgStack.memoNodes += e.index.size()
	}
}

// lookupAllowed reports whether comparisons in ctx are the index's.
func lookupAllowed(ctx *Context) bool {
	return !disableLazy && !ctx.BC10 && ctx.DefaultCollation == nil && ctx.PatternTop == nil && ctx.ArgStack != nil && !ctx.ArgStack.treesReused
}

// lookupStep answers path n up to and with step p.at, from the node one; done
// is false when it has to be evaluated.
func lookupStep(n *PathExpr, p *lookupPlan, ctx *Context, one *xmltree.Node, lim int) (ns NodeSet, done bool, err error) {
	if !lookupAllowed(ctx) {
		return nil, false, nil
	}
	s := ctx.ArgStack
	lazy := lim != 0 && p.at == len(n.Steps)-1
	lo, hi := 0, math.MaxInt
	var e *lookupEntry
	if p.run != nil {
		part, ok := s.axisRunPart(p.run, ctx, one, lim)
		if !ok {
			return nil, false, nil
		}
		if len(part) == 0 {
			return nil, true, nil
		}
		r, at := s.runOf(part)
		if r == nil {
			return nil, false, nil
		}
		lo, hi = at, at+len(part)
		e = s.lookupOf(p, nil, r.nodes, nil, ctx.DefaultElemNS)
		if !e.ready(p, r.nodes, ctx) {
			return nil, false, nil
		}
	} else {
		if p.at == 0 && p.cands.Steps[0].Axis == "child" && len(one.Children) < lookupMin {
			return nil, false, nil
		}
		e = s.lookupOf(p, one, nil, nil, ctx.DefaultElemNS)
		if e.seen < 2 || lazy && e.seen < lookupLazy || e.built && !e.answers() {
			return nil, false, nil
		}
		if !e.built {
			if unfinishedTree(one) {
				e.built = true
				return nil, false, nil
			}
			sub := scratchCtx(ctx)
			*sub = *ctx
			sub.captured = false
			sub.Node, sub.CtxItem, sub.Pos, sub.Size = one, one, 1, 1
			cands, v, err := evalPathNodes(p.cands, sub)
			ctx.ArgStack.giveCtx(sub)
			if err != nil || v != nil {
				return nil, false, nil
			}
			e.ready(p, cands[:len(cands):len(cands)], ctx)
		}
		if !e.answers() {
			return nil, false, nil
		}
	}
	return p.pick(e, lo, hi, ctx)
}

// pick returns the candidates at the places lo to hi that the plan's
// predicates select.
func (p *lookupPlan) pick(e *lookupEntry, lo, hi int, ctx *Context) (ns NodeSet, done bool, err error) {
	if e.cols != nil {
		ok := scanColumns(p.scan, e.cols, lo, hi, ctx, func(i int) { ns = append(ns, e.from[i]) })
		if !ok {
			return nil, false, nil
		}
	} else {
		x := e.index
		v, err := evalExpr(p.other, ctx)
		if err != nil {
			return nil, false, nil // (raised by the ordinary evaluation if a node asks for it)
		}
		places, ok := x.find(v, p.value)
		if !ok {
			return nil, false, nil
		}
		for _, i := range places {
			if int(i) >= lo && int(i) < hi {
				ns = append(ns, x.from[i])
			}
		}
	}
	if p.revers {
		slices.Reverse(ns)
	}
	if p.each && len(ns) > 0 {
		return p.pickEach(ns, ctx)
	}
	if ns, err = p.apply(ns, ctx); err != nil {
		return nil, true, err
	}
	if p.revers {
		ns = append(NodeSet(nil), ns...)
		slices.Reverse(ns)
	}
	return ns, true, nil
}

// pickEach is pick's end for children of several parents.
func (p *lookupPlan) pickEach(ns NodeSet, ctx *Context) (NodeSet, bool, error) {
	of := make(map[*xmltree.Node]int, 8)
	var groups []NodeSet
	for _, n := range ns {
		g, ok := of[n.Parent]
		if !ok {
			g = len(groups)
			of[n.Parent] = g
			groups = append(groups, nil)
		}
		groups[g] = append(groups[g], n)
	}
	var out NodeSet
	for _, g := range groups {
		g, err := p.apply(g, ctx)
		if err != nil {
			return nil, true, err
		}
		out = append(out, g...)
	}
	return out.normalize(), true, nil
}

// apply applies the plan's predicates to the candidates with the value.
func (p *lookupPlan) apply(ns NodeSet, ctx *Context) (_ NodeSet, err error) {
	for i, pr := range p.preds {
		if len(ns) == 0 {
			break
		}
		switch {
		case i == 0 && p.exact:
		case i == 0:
			ns, err = applyPredicateEach(ns, pr, ctx)
		default:
			ns, err = applyPredicateOrdered(ns, pr, ctx, p.revers)
		}
		if err != nil {
			return nil, err
		}
	}
	return ns, nil
}

// lookupFilter answers the filter n over the nodes of its primary.
func lookupFilter(n *FilterExpr, nodes NodeSet, ctx *Context) (ns NodeSet, done bool, err error) {
	p := n.lookupPlan(ctx)
	if p == noLookup || !lookupAllowed(ctx) {
		return nil, false, nil
	}
	e := ctx.ArgStack.lookupOf(p, nil, nodes, nil, ctx.DefaultElemNS)
	if e.seen < 2 || e.built && !e.answers() {
		return nil, false, nil
	}
	if !e.built {
		for _, c := range nodes {
			if c == nil || unfinishedTree(c) {
				e.built = true
				return nil, false, nil
			}
		}
		if !e.ready(p, nodes, ctx) {
			return nil, false, nil
		}
	}
	return p.pick(e, 0, len(nodes), ctx)
}

func (n *FilterExpr) lookupPlan(ctx *Context) *lookupPlan {
	p := n.look.Load()
	if p == nil {
		if p = comparisonPlan(n.Preds[0], ctx); p == nil {
			p = scanPlan(n.Preds[0], ctx)
		}
		if p == nil {
			p = noLookup
		} else {
			p.preds = n.Preds
		}
		n.look.Store(p)
	}
	return p
}

// lookupItems is lookupFilter over items that are not all nodes: the maps of
// a JSON array ($orders?*[?id = $ref]), or values.
func lookupItems(n *FilterExpr, items []Item, ctx *Context) (picked []Item, done bool, err error) {
	p := n.lookupPlan(ctx)
	if p == noLookup || !lookupAllowed(ctx) {
		return nil, false, nil
	}
	s := ctx.ArgStack
	e := s.lookupOf(p, nil, nil, items, ctx.DefaultElemNS)
	if e.seen < 2 || e.built && !e.answers() {
		return nil, false, nil
	}
	if !e.built {
		e.built = true
		for _, it := range items {
			if nd, isNode := it.(*xmltree.Node); isNode && (nd == nil || isCarrier(nd) || unfinishedTree(nd)) {
				return nil, false, nil
			}
		}
		if s.memoNodes >= maxMemoNodes {
			return nil, false, nil
		}
		if e.build(p, nil, items, ctx); !e.answers() {
			return nil, false, nil
		}
	}
	if e.cols != nil {
		if !scanColumns(p.scan, e.cols, 0, len(items), ctx, func(i int) { picked = append(picked, items[i]) }) {
			return nil, false, nil
		}
	} else {
		v, err := evalExpr(p.other, ctx)
		if err != nil {
			return nil, false, nil // (raised by the ordinary evaluation)
		}
		places, ok := e.index.find(v, p.value)
		if !ok {
			return nil, false, nil
		}
		for _, i := range places {
			picked = append(picked, items[i])
		}
	}
	for i, pr := range p.preds {
		if len(picked) == 0 || i == 0 && p.exact {
			continue
		}
		if picked, err = applyPredicateToItems(picked, pr, ctx); err != nil {
			return nil, true, err
		}
	}
	return picked, true, nil
}

// wildMemo remembers what ?* gave for the last arrays and maps of some size:
// $j?* is written in a loop as if it were a variable, and as the same list
// every time it can be looked into like one (lookupItems).
type wildMemo struct {
	ents [2]struct {
		base Item // an *Array or a *Map, neither of which changes
		v    Object
	}
	next int
}

func (s *ArgStack) wildOf(base Item) (Object, bool) {
	if s != nil {
		for i := range s.wild.ents {
			if e := &s.wild.ents[i]; e.base == base && base != nil {
				return e.v, true
			}
		}
	}
	return nil, false
}

func (s *ArgStack) keepWild(base Item, v Object) {
	if s != nil {
		e := &s.wild.ents[s.wild.next]
		e.base, e.v = base, v
		s.wild.next ^= 1
	}
}

// noLookup marks an expression that is none.
var noLookup = new(lookupPlan)

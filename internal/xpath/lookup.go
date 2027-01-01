package xpath

import (
	"math"
	"slices"
	"sort"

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
	node   bool       // key is the node itself: [. is $x], [generate-id() = generate-id($x)]
	sole   bool       // written [not(@k != $x)]: @k = $x where both are one value
	union  bool       // node, written [count(. | $x) = 1]: true for every node when $x is empty
	before bool       // node, written [. << $x]
	after  bool       // node, written [. >> $x]
	ids    bool       // key and other are ids in place of the nodes compared with "is"
	unless Expr       // [empty($x) or . << $x]: every node when this is true
	scan   []scanComp // instead of key and other: comparisons read off columns
	each   bool       // the predicates after the first are applied parent by parent

	pos Expr // [position() < $n and @k = $x], [position() < $n][@k = $x]: the range (rangeFirst)

	any      []*lookupPlan // [@a = $x or @b = $x]: key, other and value of the others
	also     *lookupPlan   // key, other and value of a second comparison, or nil
	decided  int           // the leading predicates that the two decide
	restOnly bool          // the steps after at are a function of its nodes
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
		p, among := rangeFirst(s.Preds, ctx)
		if p != nil && (s.Axis != "child" || !lazyStep(s, ctx)) {
			p = nil
		}
		if p == nil {
			among = s.Preds
			p = comparisonPlan(s.Preds[0], ctx)
		}
		if p == nil {
			p = scanPlan(s.Preds[0], ctx)
		}
		lead := 0 // x[u][@id = $ref]: the candidates are x[u]
		for p == nil && lead+1 < len(s.Preds) && yesNo(s.Preds[lead]) && exprPosUse(s.Preds[lead])&(posReads|posLast) == 0 && valueOnly(s.Preds[lead], ctx) {
			lead++
			p = comparisonPlan(s.Preds[lead], ctx)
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
			p.each = len(among) > lead+1
		} else if i > 0 {
			// Several context nodes may have nodes among the candidates: a
			// position would be counted for each on its own.
			for _, pr := range s.Preds[lead+1:] {
				if !yesNo(pr) || exprPosUse(pr)&(posReads|posLast) != 0 {
					return nil
				}
			}
		}
		p.at, p.preds = i, among[lead:]
		p.addSecond(ctx)
		p.restOnly = stepsOnly(n.Steps[i+1:], ctx)
		bare := &Step{Axis: s.Axis, AxisExplicit: s.AxisExplicit, Test: s.Test, Preds: s.Preds[:lead:lead]}
		switch s.Axis {
		case "child", "descendant", "descendant-or-self":
		case "preceding-sibling", "following-sibling", "preceding", "following":
			if i > 0 || lead > 0 && !(&PathExpr{Steps: []*Step{bare}}).isAxisRun(ctx) {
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
		if i > 0 && p.pos == nil && p.cands.isAxisRun(ctx) { // preceding-sibling::x/y[. = $v]
			p.run = p.cands
			p.run.memo.use.Store(memoRuns)
		}
		return p
	}
	return nil
}

// rangeFirst is the plan of predicates that select a range of positions and, among them, by
// a comparison: [position() < $n and @k = $x], [position() < $n][@k = $x]. rest are the
// predicates without the range.
func rangeFirst(preds []Expr, ctx *Context) (p *lookupPlan, rest []Expr) {
	plain := func(e Expr) bool { return yesNo(e) && exprPosUse(e)&(posReads|posLast) == 0 }
	var pos, tests Expr
	if b, ok := preds[0].(*BinaryExpr); ok && b.Op == "and" {
		var add func(e Expr) bool
		add = func(e Expr) bool {
			if b, ok := e.(*BinaryExpr); ok && b.Op == "and" {
				return add(b.L) && add(b.R)
			}
			to := &tests
			if predShapeOf(e, ctx) == predPos {
				to = &pos
			} else if !plain(e) {
				return false
			}
			if *to == nil {
				*to = e
			} else {
				*to = &BinaryExpr{Op: "and", L: *to, R: e}
			}
			return true
		}
		if !add(b) || pos == nil || tests == nil {
			return nil, nil
		}
		rest = append([]Expr{tests}, preds[1:]...)
	} else if len(preds) > 1 && predShapeOf(preds[0], ctx) == predPos && plain(preds[1]) {
		pos, rest = preds[0], preds[1:]
	} else {
		return nil, nil
	}
	if p = comparisonPlan(rest[0], ctx); p == nil || p.key == nil || p.node || p.ids {
		return nil, nil
	}
	p.pos = pos
	return p, rest
}

// rangeOf narrows the candidates of e to those p.pos selects; ok is false when they are not
// the children of one node.
func (p *lookupPlan) rangeOf(e *lookupEntry, ctx *Context) (lo, hi int, ok bool) {
	from := e.index.from
	if p.cands != nil {
		if e.parents == 0 {
			e.parents = 1
			for _, n := range from {
				if n.Parent != from[0].Parent {
					e.parents = 2
					break
				}
			}
		}
		if e.parents > 1 {
			return 0, 0, false
		}
	}
	lo, hi, ok, err := predRange(p.pos, predPos, ctx)
	if err != nil || !ok {
		return 0, 0, false
	}
	lo, hi = max(lo-1, 0), min(hi, len(from))
	return min(lo, max(hi, 0)), max(hi, 0), true
}

// comparisonPlan returns the plan's comparison when pred is one, or a
// conjunction that begins with one.
func comparisonPlan(pred Expr, ctx *Context) *lookupPlan {
	p := &lookupPlan{exact: true}
	if b, ok := pred.(*BinaryExpr); ok && b.Op == "or" && focusFree(b.L, ctx) {
		if c, ok := b.R.(*CompareExpr); ok && p.sameNode(c, ctx) && !p.union {
			p.unless = b.L
			return p
		}
		return nil
	}
	if b, ok := pred.(*BinaryExpr); ok && b.Op == "or" {
		return p.eitherOf(b, ctx)
	}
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
	if !p.compare(pred, ctx) {
		return nil
	}
	return p
}

// maxAnyOf bounds the comparisons of a disjunction.
const maxAnyOf = 6

// eitherOf makes the comparisons joined by "or" the plan, nil when one of
// them is no lookup. Of a conjunction it is the first one: the candidates are
// then asked for the whole predicate.
func (p *lookupPlan) eitherOf(b *BinaryExpr, ctx *Context) *lookupPlan {
	var add func(e Expr) bool
	first := true
	add = func(e Expr) bool {
		if b, ok := e.(*BinaryExpr); ok && b.Op == "or" {
			return add(b.L) && add(b.R)
		}
		for {
			and, ok := e.(*BinaryExpr)
			if !ok || and.Op != "and" {
				break
			}
			if e = and.L; p.exact {
				if exprPosUse(b)&(posReads|posLast) != 0 {
					return false
				}
				p.exact = false
			}
		}
		q := p
		if !first {
			q = new(lookupPlan)
			p.any = append(p.any, q)
		}
		first = false
		return q.compare(e, ctx) && !q.sole && !q.node && !q.ids && len(p.any) < maxAnyOf
	}
	if !add(b) {
		return nil
	}
	return p
}

// addSecond looks for a second comparison beside p's: x[@a = $u and @b = $v],
// x[@a = $u][@b = $v].
func (p *lookupPlan) addSecond(ctx *Context) {
	if p.key == nil || p.any != nil {
		return
	}
	var second Expr
	if p.exact {
		if len(p.preds) < 2 {
			return
		}
		second, p.decided = p.preds[1], 2
	} else {
		b := p.preds[0].(*BinaryExpr)
		for {
			l, ok := b.L.(*BinaryExpr)
			if !ok || l.Op != "and" {
				break
			}
			b = l
		}
		second = b.R
		if b == p.preds[0] {
			p.decided = 1
		}
	}
	if q := new(lookupPlan); q.compare(second, ctx) && !q.sole && p.node == q.node && (!p.node || p.unless == nil && (p.before || p.after) && (q.before || q.after)) {
		p.also = q
	} else {
		p.decided = 0
	}
}

// compare makes pred p's comparison, when it is one with a value from outside.
func (p *lookupPlan) compare(pred Expr, ctx *Context) bool {
	if f, ok := pred.(*FuncCall); ok {
		if f.Prefix == "" && f.Local == "not" && len(f.Args) == 1 {
			if c, ok := f.Args[0].(*CompareExpr); ok && (c.Kind == compGeneral && c.Op == "!=" || c.Kind == compValue && c.Op == "ne") && !c.genID {
				p.sole = true
				op := "="
				if c.Kind == compValue {
					op = "eq"
				}
				return p.compare(&CompareExpr{Kind: c.Kind, Op: op, L: c.L, R: c.R}, ctx) && !p.node
			}
			return false
		}
		return p.token(f, ctx)
	}
	c, ok := pred.(*CompareExpr)
	if ok && p.sameNode(c, ctx) {
		return true
	}
	if ok && c.Kind == compNode && c.Op == "is" {
		// ancestor::x is $y: generate-id of both, $y being one node.
		p.other = c.R
		if p.key = c.L; focusFree(c.L, ctx) {
			p.key, p.other = c.R, c.L
		}
		if !readsNode(p.key, ctx) || !focusFree(p.other, ctx) {
			return false
		}
		p.ids = true
		p.key = newFuncCall("", "generate-id", []Expr{p.key})
		p.other = newFuncCall("", "generate-id", []Expr{newFuncCall("", "exactly-one", []Expr{p.other})})
		return true
	}
	if !ok || !(c.Kind == compGeneral && c.Op == "=" || c.Kind == compValue && c.Op == "eq") {
		return false
	}
	p.value = c.Kind == compValue
	switch {
	case readsNode(c.L, ctx) && focusFree(c.R, ctx):
		p.key, p.other = c.L, c.R
	case readsNode(c.R, ctx) && focusFree(c.L, ctx):
		p.key, p.other = c.R, c.L
	default:
		return false
	}
	return true
}

// token makes contains-token(@class, $token) a comparison: the tokens of
// one string with the trimmed token (one with a space inside equals none).
func (p *lookupPlan) token(f *FuncCall, ctx *Context) bool {
	if f.Prefix != "" || f.Local != "contains-token" || len(f.Args) != 2 || !focusFree(f.Args[1], ctx) {
		return false
	}
	path, ok := f.Args[0].(*PathExpr)
	if !ok || path.Start != nil || path.Absolute || len(path.Steps) != 1 || path.Steps[0].Axis != "attribute" || path.Steps[0].Postfix != nil || len(path.Steps[0].Preds) > 0 || path.Steps[0].Test.AnyName || path.Steps[0].Test.WildNS {
		return false
	}
	p.key = newFuncCall("", "tokenize", []Expr{path})
	p.other = newFuncCall("", "normalize-space", []Expr{newFuncCall("", "exactly-one", []Expr{f.Args[1]})})
	return true
}

// sameNode makes [. is $x] or [generate-id() = generate-id($x)] the plan's
// comparison.
func (p *lookupPlan) sameNode(c *CompareExpr, ctx *Context) bool {
	l, r := c.L, c.R
	switch {
	case c.Kind == compNode && c.Op == "is":
	case c.Kind == compNode:
		_, dotLeft := l.(*ContextItemExpr)
		_, dotRight := r.(*ContextItemExpr)
		if dotLeft == dotRight {
			return false
		}
		p.before = dotLeft == (c.Op == "<<")
		p.after = !p.before
	case c.genID && (c.Op == "=" || c.Op == "eq"):
		id := func(e Expr) Expr {
			if f := e.(*FuncCall); len(f.Args) == 1 {
				return f.Args[0]
			}
			return &ContextItemExpr{}
		}
		l, r = id(l), id(r)
	case c.Kind != compNode && (c.Op == "=" || c.Op == "eq"):
		lit, ok := r.(*LiteralExpr)
		if !ok || ToNumber(lit.Val) != 1 {
			return false
		}
		if _, isString := lit.Val.(string); isString {
			return false
		}
		f, ok := l.(*FuncCall)
		if !ok || f.Prefix != "" || f.Local != "count" || len(f.Args) != 1 {
			return false
		}
		u, ok := f.Args[0].(*UnionExpr)
		if !ok {
			return false
		}
		l, r, p.union = u.L, u.R, true
	default:
		return false
	}
	if _, isDot := l.(*ContextItemExpr); !isDot {
		l, r = r, l
	}
	if _, isDot := l.(*ContextItemExpr); !isDot || !focusFree(r, ctx) {
		p.union, p.before, p.after = false, false, false
		return false
	}
	p.key, p.other, p.node = l, r, true
	return true
}

// readsNode reports whether e's value is a function of the context node.
func readsNode(e Expr, ctx *Context) bool {
	return valueOnly(e, ctx) && exprPosUse(e)&(posReads|posLast) == 0 && !focusFree(e, ctx)
}

// ownFocus reports whether predicate e, evaluated with a focus of its own, reads nothing else
// but variables and what focusFree admits.
func ownFocus(e Expr, ctx *Context) bool {
	return !walkExprs(e, func(x Expr) bool {
		switch v := x.(type) {
		case *VarRef:
			return false
		case *FuncCall:
			if v.Prefix != "" {
				return !valueCall(v, ctx)
			}
			switch v.Local {
			case "position", "last", "current", "current-group", "current-grouping-key":
				return len(v.Args) > 0
			}
		}
		return notFocusOnly(x)
	})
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
			if _, lit := p.(*LiteralExpr); !lit && !ownFocus(p, ctx) {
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
			return len(v.Args) > 0 && valueCall(v, ctx) && all(v.Args...)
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

	// kind is the one type of the values when they are dates, times or
	// durations: strs is then of what they compare as (otherBucketKey).
	kind   AtomType
	kinded bool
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
	kinds := 0 // the values of type x.kind
	sub := scratchCtx(ctx)
	sub.derive(ctx)
	sub.Pos, sub.Size = 1, 1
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
					} else if key, ok := instantKey(it); ok && (!x.kinded || it.T == x.kind) {
						x.kind, x.kinded, x.untyped = it.T, true, false
						kinds++
						strs = append(strs, key)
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
	return x, strs, nums, !x.kinded || kinds == len(strs) && len(nums) == 0
}

// instantKey is the value a date, a time or a duration compares as.
func instantKey(a *Atomic) (string, bool) {
	if isDateTimeType(a.T) || isDurationType(a.T) {
		return otherBucketKey(a)
	}
	return "", false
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
	if v, ok = typedOf(v); !ok {
		return nil, false
	}
	count := itemCount(v)
	if value && (count > 1 || x.multi) {
		return nil, false
	}
	for i := 0; i < count; i++ {
		at, next, _, ok := x.locate(itemAt(v, i), value)
		if !ok {
			return nil, false
		}
		for ; at >= 0; at = next[at] {
			places = append(places, x.at[at])
		}
	}
	if count > 1 {
		slices.Sort(places)
	}
	return slices.Compact(places), true
}

// typedOf is v, or the typed values of its nodes; ok is false for an error.
func typedOf(v Object) (_ Object, ok bool) {
	if ns, isNodes := v.(NodeSet); isNodes {
		typed, ok := typedSet(ns)
		if typed != nil {
			v = typed
		}
		return v, ok
	}
	return v, true
}

// locate returns the first place of the values equal to it, -1 when there is
// none, with the list that links the others; numeric says which that is.
func (x *valueIndex) locate(it Item, value bool) (at int32, next []int32, numeric, ok bool) {
	var str string
	var num float64
	untyped := false
	if x.kinded {
		a, isAtom := it.(*Atomic)
		if !isAtom || a.T != x.kind {
			return -1, nil, false, false
		}
		key, _ := instantKey(a)
		at, has := x.strs[key]
		if !has {
			at = -1
		}
		return at, x.next, false, true
	}
	switch it := it.(type) {
	case string:
		str = it
	case float64:
		num, numeric = it, true
	case *xmltree.Node:
		if it == nil || !it.Untyped() {
			return -1, nil, false, false
		}
		str, untyped = it.StringValue(), nodeAtomizesUntyped(it)
	case *Atomic:
		if isComparableAsString(it) {
			str, untyped = it.Lexical(), it.T == XSuntypedAtomic
		} else if num, numeric = exactDouble(it); !numeric {
			return -1, nil, false, false
		}
	default:
		return -1, nil, false, false
	}
	if !numeric && x.strs == nil {
		// Numbers beside a string: an untyped one is cast.
		if !untyped || value {
			return -1, nil, false, false
		}
		if num, numeric = doubleOfLexical(str); !numeric {
			return -1, nil, false, false
		}
	}
	has := false
	if numeric {
		if x.strs != nil && (value || !x.numbers()) {
			return -1, nil, false, false
		}
		if !math.IsNaN(num) {
			at, has = x.nums[num]
		}
		next = x.numed
	} else {
		at, has = x.strs[str]
		next = x.next
	}
	if !has {
		at = -1
	}
	return at, next, numeric, true
}

// placeKey names the one value of v by where it is first: two values of one
// key select the same candidates. ok is false for no value, several, or one
// the index cannot tell.
func (x *valueIndex) placeKey(v Object, value bool) (key int64, ok bool) {
	if v, ok = typedOf(v); !ok || itemCount(v) != 1 || value && x.multi {
		return 0, false
	}
	at, _, numeric, ok := x.locate(itemAt(v, 0), value)
	if key = int64(at) << 1; numeric {
		key |= 1
	}
	return key, ok
}

// pickSet is what a lookup gave for one value (or two) that many candidates
// have, and what the rest of the path made of it: the next reference with
// that value gets the same.
type pickSet struct {
	of    *lookupEntry
	ns    NodeSet
	seen  bool // the rest was evaluated once
	kept  bool // rest or restV is there
	rest  NodeSet
	restV Object
}

// lookupEntry is what a run remembers for one lookup.
type lookupEntry struct {
	node    *xmltree.Node // the one node the path started from, or
	nodes   NodeSet       // the candidates, compared by their array, or
	items   []Item        // those that are not all nodes, compared alike
	dns     string
	seen    int
	parents int8 // of the candidates: one (1) or several (2), once counted
	used    int  // lookupRing.clock when it was asked for last
	built   bool
	order   bool        // instead of index, for a plan of a node: from is in document order
	index   *valueIndex // nil when built: no index can answer
	cols    []column    // instead of index, for a plan that scans
	from    NodeSet     // the candidates of cols and order

	lists map[int32]*valueList // of values looked up by a place in the list

	second *valueIndex   // of the plan's second comparison
	tried  bool          // second was looked at
	any    []*valueIndex // of the plan's any
	sets   map[[2]int64]*pickSet
	size   int // of second and sets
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
	if len(nodes) >= lookupMin && e.seen > 0 && (len(e.nodes) != len(nodes) || &e.nodes[0] != &nodes[0]) {
		e = s.otherLookup(p, nodes, dns)
	}
	if e.seen == 0 || e.node != node || e.dns != dns || len(e.nodes) != len(nodes) || len(nodes) > 0 && &e.nodes[0] != &nodes[0] ||
		len(e.items) != len(items) || len(items) > 0 && &e.items[0] != &items[0] {
		if e.index != nil {
			s.memoNodes -= e.index.size()
		}
		for _, c := range e.cols {
			s.memoNodes -= c.size
		}
		s.memoNodes -= e.size
		*e = lookupEntry{used: e.used, node: node, nodes: nodes, items: items, dns: dns}
	}
	e.seen++
	return e
}

// maxLookupSets is how many sets of candidates one plan has entries for, and
// maxLookupNodes how many nodes the sets have together, beside one.
const (
	maxLookupSets  = 16
	maxLookupNodes = 1 << 20
)

// otherLookup returns the entry of p for nodes in place of the last one's: a
// filter over the group of each item, key('k', @k)[@n > current()/@n], comes
// back to the few groups there are.
func (s *ArgStack) otherLookup(p *lookupPlan, nodes NodeSet, dns string) *lookupEntry {
	ring := s.lookupSets[p]
	if ring == nil {
		if s.lookupSets == nil || len(s.lookupSets) >= maxMemoExprs {
			s.lookupSets = map[*lookupPlan]*lookupRing{}
		}
		ring = new(lookupRing)
		ring.ents = append(ring.ents, s.lastLookup)
		s.lookupSets[p] = ring
	}
	ring.clock++
	var e *lookupEntry
	for _, o := range ring.ents {
		if len(o.nodes) == len(nodes) && &o.nodes[0] == &nodes[0] && o.dns == dns {
			e = o
			break
		}
		if e == nil || o.used < e.used {
			e = o
		}
	}
	total := len(nodes)
	for _, o := range ring.ents {
		total += len(o.nodes)
	}
	if len(ring.ents) < maxLookupSets && total <= maxLookupNodes && (len(e.nodes) != len(nodes) || &e.nodes[0] != &nodes[0]) {
		e = new(lookupEntry)
		ring.ents = append(ring.ents, e)
	}
	e.used = ring.clock
	s.lookups[p], s.lastLookup = e, e
	return e
}

type lookupRing struct {
	ents  []*lookupEntry
	clock int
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
func (e *lookupEntry) answers() bool { return e.index != nil || e.cols != nil || e.order }

func (e *lookupEntry) build(p *lookupPlan, from NodeSet, items []Item, ctx *Context) {
	if p.ids || p.also != nil && p.also.ids {
		// (The nodes of a tree not numbered yet have no ids of their own.)
		for _, n := range from {
			if n.Tree() == 0 {
				return
			}
		}
		if items != nil {
			return
		}
	}
	if p.node {
		e.from, e.order = from, items == nil && xmltree.Ascending(from)
	} else if p.scan != nil {
		e.from, e.cols = from, newColumns(p.scan, from, items, ctx)
		for _, c := range e.cols {
			ctx.ArgStack.memoNodes += c.size
		}
	} else if e.index = newValueIndex(from, items, p.key, ctx); e.index != nil {
		ctx.ArgStack.memoNodes += e.index.size()
		for _, q := range p.any {
			x := newValueIndex(from, items, q.key, ctx)
			if x == nil {
				ctx.ArgStack.memoNodes -= e.index.size()
				e.index = nil
				return
			}
			e.any = append(e.any, x)
			e.size += x.size()
			ctx.ArgStack.memoNodes += x.size()
		}
	}
}

// findAny returns the places of the candidates that one of the plan's
// comparisons joined by "or" selects.
func (e *lookupEntry) findAny(p *lookupPlan, ctx *Context) (places []int32, ok bool) {
	for i := -1; i < len(p.any); i++ {
		q, x := p, e.index
		if i >= 0 {
			q, x = p.any[i], e.any[i]
		}
		v, err := evalExpr(q.other, ctx)
		if err != nil {
			return nil, false
		}
		more, ok := x.find(v, q.value)
		if !ok {
			return nil, false
		}
		if places == nil {
			places = more
		} else {
			places = append(places, more...)
		}
	}
	slices.Sort(places)
	return slices.Compact(places), true
}

// allowed reports whether comparisons in ctx are the index's. (With 1.0 behavior
// generate-id takes the first of several nodes, which "is" refuses.)
func (p *lookupPlan) allowed(ctx *Context) bool {
	return !disableLazy && !(ctx.BC10 && (p.ids || p.also != nil && p.also.ids)) && ctx.DefaultCollation == nil && ctx.PatternTop == nil && ctx.ArgStack != nil && !ctx.ArgStack.treesReused
}

// lookupStep answers path n up to and with step p.at, from the node one; done
// is false when it has to be evaluated.
func lookupStep(n *PathExpr, p *lookupPlan, ctx *Context, one *xmltree.Node, lim int) (ns NodeSet, done bool, err error) {
	if !p.allowed(ctx) {
		return nil, false, nil
	}
	s := ctx.ArgStack
	lazy := lim != 0 && p.at == len(n.Steps)-1
	lo, hi := 0, math.MaxInt
	s.picked = nil
	var e *lookupEntry
	if p.run != nil {
		r, k, ok := s.axisRunAt(p.run, ctx, one, lim)
		if !ok {
			return nil, false, nil
		}
		axis := p.run.Steps[0].Axis
		if r.nested && axis == "preceding" {
			if !p.exact || len(p.preds) != 1 || len(p.run.Steps) != 1 {
				return nil, false, nil
			}
			return s.lookupNested(p, r, k, one, ctx)
		}
		part, ok := r.part(k, axis)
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
			if changingTree(one) {
				e.built = true
				return nil, false, nil
			}
			sub := scratchCtx(ctx)
			sub.copyOf(ctx)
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

// lookupNested answers preceding::*[@k = $k] from the first k nodes of r,
// which lie in one another: the ancestors of one do not precede it.
func (s *ArgStack) lookupNested(p *lookupPlan, r *axisRun, k int, one *xmltree.Node, ctx *Context) (ns NodeSet, done bool, err error) {
	nodes := r.nodes
	var buf [16]int
	above := r.ancestors(k, one, buf[:0])
	for i, at := range above {
		above[i] = int(nodes[at].Order()) // (r may serve another path meanwhile)
	}
	e := s.lookupOf(p, nil, nodes, nil, ctx.DefaultElemNS)
	if !e.ready(p, nodes, ctx) {
		return nil, false, nil
	}
	s.counting = nil
	if ns, done, err = p.pick(e, 0, k, ctx); !done || err != nil {
		return ns, done, err
	}
	s.picked = nil
	for _, o := range above {
		at := sort.Search(len(ns), func(i int) bool { return int(ns[i].Order()) >= o })
		if at < len(ns) && int(ns[at].Order()) == o {
			ns = append(append(make(NodeSet, 0, len(ns)-1), ns[:at]...), ns[at+1:]...)
		}
	}
	return ns, true, nil
}

// pick returns the candidates at the places lo to hi that the plan's
// predicates select.
func (p *lookupPlan) pick(e *lookupEntry, lo, hi int, ctx *Context) (ns NodeSet, done bool, err error) {
	decided := 0 // the leading predicates known to hold
	if p.exact {
		decided = 1
	}
	if p.pos != nil {
		if lo, hi, done = p.rangeOf(e, ctx); !done {
			return nil, false, nil
		}
		if lo >= hi {
			ctx.ArgStack.picked = nil
			return nil, true, nil
		}
	}
	if e.order && (p.before || p.after) {
		if ns, decided, done = p.pickRange(e.from[lo:min(hi, len(e.from))], ctx, decided); !done {
			return nil, false, nil
		}
		if decided == len(p.preds) {
			ctx.ArgStack.picked = nil
			return ns, true, nil
		}
		if p.revers {
			ns = append(NodeSet(nil), ns...) // (it is turned round below)
		}
	} else if e.order {
		if all, ok := p.always(ctx); all || !ok {
			return nil, false, nil
		}
		v, err := evalExpr(p.other, ctx)
		if err != nil || itemCount(v) > 1 || p.union && itemCount(v) == 0 {
			return nil, false, nil
		}
		if itemCount(v) == 1 {
			n, isNode := itemAt(v, 0).(*xmltree.Node)
			if !isNode || n == nil || n.Kind == xmltree.KindNamespace || isCarrier(n) {
				return nil, false, nil
			}
			if part := e.from[lo:min(hi, len(e.from))]; len(part) > 0 && xmltree.FindAscending(part, n) {
				ns = NodeSet{n}
			}
		}
	} else if e.cols != nil {
		if s := ctx.ArgStack; s.counting == p && lo == 0 && hi >= len(e.from) {
			s.counting = nil
			var tests [maxScanComps]scanTest
			none, ok := scanTests(p.scan, e.cols, ctx, &tests)
			if !ok || none {
				return nil, ok, nil
			}
			if n, ok := tests[0].count(s); ok {
				return e.from[:n:n], true, nil // (that many: it is only counted)
			}
		}
		first, last := p.firstOnly(decided), p.lastOnly(decided)
		one := first || last
		ok := scanColumns(p.scan, e.cols, lo, hi, one && p.revers == first, ctx, func(from, to int) {
			if ns = e.from[from:to:to]; p.revers {
				ns = append(NodeSet(nil), ns...) // (it is turned round below)
			} else {
				ctx.noteNodeCut(e.from)
			}
		}, func(i int) bool { ns = append(ns, e.from[i]); return !one })
		if !ok {
			return nil, false, nil
		}
	} else if p.any != nil {
		places, ok := e.findAny(p, ctx)
		if !ok {
			return nil, false, nil
		}
		for _, i := range places {
			if int(i) >= lo && int(i) < hi {
				ns = append(ns, e.index.from[i])
			}
		}
	} else {
		x := e.index
		v, err := evalExpr(p.other, ctx)
		if err != nil {
			return nil, false, nil // (raised by the ordinary evaluation if a node asks for it)
		}
		if p.sole && (x.multi || len(x.at) != x.size() || itemCount(v) != 1) {
			return nil, false, nil
		}
		if (p.run != nil || p.pos != nil) && p.also == nil && e.seen > 2 {
			if part, ok := e.partOf(v, p.value, lo, hi, ctx); ok {
				if n := len(part); n > 0 && p.firstOnly(decided) {
					if decided++; p.revers {
						part = part[n-1:]
					} else {
						part = part[:1:1]
					}
				}
				if decided == len(p.preds) || len(part) == 0 {
					ctx.ArgStack.picked = nil
					return part, true, nil
				}
				if ns = part; p.revers {
					ns = append(NodeSet(nil), part...)
				}
				return p.finish(ns, ctx, decided)
			}
		}
		var set *pickSet
		key, keyed := [2]int64{0, -2}, false
		if !p.revers && lo == 0 && hi >= len(x.from) && !p.each {
			key[0], keyed = x.placeKey(v, p.value)
		}
		var v2 Object
		if p.also != nil && !e.tried && e.seen > 2 {
			e.tried = true
			if s := ctx.ArgStack; s.memoNodes < maxMemoNodes {
				if e.second = newValueIndex(x.from, nil, p.also.key, ctx); e.second != nil {
					e.size += e.second.size()
					s.memoNodes += e.second.size()
				}
			}
		}
		both := false
		if e.second != nil {
			if v2, err = evalExpr(p.also.other, ctx); err == nil {
				both = true
				if keyed {
					key[1], keyed = e.second.placeKey(v2, p.also.value)
				}
			}
		}
		whole := p.exact && len(p.preds) == 1
		if both {
			whole = p.decided == len(p.preds)
		}
		if keyed = keyed && whole; keyed {
			if set = e.sets[key]; set != nil {
				ctx.ArgStack.picked, ctx.ArgStack.held = set, longID(set.ns)
				return set.ns, true, nil
			}
		}
		var places []int32
		shared := false // places is a list kept for the value, only to be read
		if both {
			if l, ok := e.listOf(v, p.value, ctx); ok && l != nil {
				places, shared = l.places, true
			}
		}
		if !shared {
			var ok bool
			if places, ok = x.find(v, p.value); !ok {
				return nil, false, nil
			}
		}
		if both && len(places) > 0 {
			if other, ok := e.second.find(v2, p.also.value); ok {
				places, decided = inBoth(places, other, other), p.decided
			} else {
				keyed = false
			}
		}
		for _, i := range places {
			if int(i) >= lo && int(i) < hi {
				ns = append(ns, x.from[i])
			}
		}
		if s := ctx.ArgStack; keyed && len(ns) >= callMemoMin && s.memoNodes < maxMemoNodes {
			if e.sets == nil {
				e.sets = map[[2]int64]*pickSet{}
			}
			set = &pickSet{of: e, ns: ns[:len(ns):len(ns)]}
			e.sets[key] = set
			e.size += len(ns)
			s.memoNodes += len(ns)
			s.picked, s.held = set, longID(set.ns)
			return set.ns, true, nil
		}
	}
	return p.finish(ns, ctx, decided)
}

// finish applies the predicates not decided yet to ns, which is in document
// order; it is pick's own for a reverse axis.
func (p *lookupPlan) finish(ns NodeSet, ctx *Context, decided int) (_ NodeSet, done bool, err error) {
	ctx.ArgStack.picked = nil // (evaluating other may have set it)
	if p.revers {
		slices.Reverse(ns)
	}
	if p.each && len(ns) > 0 {
		return p.pickEach(ns, ctx, decided)
	}
	if ns, err = p.apply(ns, ctx, decided); err != nil {
		return nil, true, err
	}
	if p.revers {
		ns = append(NodeSet(nil), ns...)
		slices.Reverse(ns)
	}
	return ns, true, nil
}

// valueList is the candidates with one value, in order.
type valueList struct {
	places []int32
	nodes  NodeSet
}

// partOf returns the candidates from place lo up to hi that have the value v,
// a part of a list kept for it: x[@k = $k] before or after each of many nodes
// takes two searches, however many have the value.
func (e *lookupEntry) partOf(v Object, value bool, lo, hi int, ctx *Context) (NodeSet, bool) {
	l, ok := e.listOf(v, value, ctx)
	if l == nil {
		return nil, ok
	}
	from, _ := slices.BinarySearch(l.places, int32(lo))
	to := len(l.places)
	if hi < len(e.index.from) {
		to, _ = slices.BinarySearch(l.places, int32(hi))
	}
	return l.nodes[from:to:to], true
}

// listOf returns the list kept for the one value v, nil for a value that none
// has; ok is false when there is no list to be had.
func (e *lookupEntry) listOf(v Object, value bool, ctx *Context) (_ *valueList, ok bool) {
	x := e.index
	v, ok = typedOf(v)
	if !ok || itemCount(v) != 1 || value && x.multi {
		return nil, false
	}
	first, next, numeric, ok := x.locate(itemAt(v, 0), value)
	if !ok || first < 0 {
		return nil, ok
	}
	key := first << 1
	if numeric {
		key |= 1
	}
	l := e.lists[key]
	if l == nil {
		s := ctx.ArgStack
		if s.memoNodes >= maxMemoNodes {
			return nil, false
		}
		l = new(valueList)
		for at := first; at >= 0; at = next[at] {
			i := x.at[at]
			if n := len(l.places); n == 0 || l.places[n-1] != i {
				l.places = append(l.places, i)
				l.nodes = append(l.nodes, x.from[i])
			}
		}
		if e.lists == nil {
			e.lists = map[int32]*valueList{}
		}
		e.lists[key] = l
		e.size += 2 * len(l.places)
		s.memoNodes += 2 * len(l.places)
	}
	return l, true
}

// firstOnly reports whether the predicate after the decided ones is [1].
func (p *lookupPlan) firstOnly(decided int) bool {
	if decided == 0 || decided >= len(p.preds) || p.each {
		return false
	}
	lit, ok := p.preds[decided].(*LiteralExpr)
	if !ok {
		return false
	}
	_, isStr := lit.Val.(string)
	return !isStr && ToNumber(lit.Val) == 1
}

// lastOnly reports whether the predicate after the decided ones is [last()].
func (p *lookupPlan) lastOnly(decided int) bool {
	return decided > 0 && decided < len(p.preds) && !p.each && isPlainCall(p.preds[decided], "last")
}

// always evaluates p.unless; ok is false when it raises an error.
func (p *lookupPlan) always(ctx *Context) (all, ok bool) {
	if p.unless == nil {
		return false, true
	}
	v, err := evalExpr(p.unless, ctx)
	if err == nil {
		all, err = EffectiveBoolErr(v)
	}
	return all, err == nil
}

// pickRange is the part of from, in document order, before or after the
// plan's node (and that of a second such comparison), and how many leading
// predicates that decides.
func (p *lookupPlan) pickRange(from NodeSet, ctx *Context, decided int) (_ NodeSet, _ int, ok bool) {
	all, ok := p.always(ctx)
	if !ok || all {
		return from[:len(from):len(from)], decided, ok
	}
	if from, ok = p.side(from, ctx); !ok {
		return nil, 0, false
	}
	if p.also != nil && len(from) > 0 {
		if part, ok := p.also.side(from, ctx); ok {
			from, decided = part, p.decided
		}
	} else if p.also != nil {
		decided = p.decided
	}
	return from[:len(from):len(from)], decided, true
}

func (p *lookupPlan) side(from NodeSet, ctx *Context) (_ NodeSet, ok bool) {
	v, err := evalExpr(p.other, ctx)
	if err != nil || itemCount(v) > 1 {
		return nil, false
	}
	if itemCount(v) == 0 {
		return nil, true
	}
	n, isNode := itemAt(v, 0).(*xmltree.Node)
	if !isNode || n == nil || n.Kind == xmltree.KindNamespace || isCarrier(n) {
		return nil, false
	}
	at, ok := xmltree.CountBefore(from, n)
	if !ok {
		return nil, false
	}
	if p.before {
		return from[:at], true
	}
	if at < len(from) && from[at] == n {
		at++
	}
	return from[at:], true
}

// pickEach is pick's end for children of several parents.
func (p *lookupPlan) pickEach(ns NodeSet, ctx *Context, decided int) (NodeSet, bool, error) {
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
		g, err := p.apply(g, ctx, decided)
		if err != nil {
			return nil, true, err
		}
		out = append(out, g...)
	}
	return out.normalize(), true, nil
}

// apply applies the plan's predicates to the candidates with the value.
func (p *lookupPlan) apply(ns NodeSet, ctx *Context, decided int) (_ NodeSet, err error) {
	for i, pr := range p.preds {
		if len(ns) == 0 {
			break
		}
		switch {
		case i < decided:
		case i == 0:
			ns, err = applyPredicateEach(ns, pr, ctx, wantedOf(p.preds, i, len(ns), ctx))
		default:
			ns, err = applyPredicateOrdered(ns, pr, ctx, wantedOf(p.preds, i, len(ns), ctx))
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
	if p == noLookup || !p.allowed(ctx) {
		return nil, false, nil
	}
	ctx.ArgStack.picked = nil
	e := ctx.ArgStack.lookupOf(p, nil, nodes, nil, ctx.DefaultElemNS)
	if e.seen < 2 || e.built && !e.answers() {
		return nil, false, nil
	}
	if !e.built {
		for _, c := range nodes {
			if c == nil || changingTree(c) {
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
		var among []Expr
		if p, among = rangeFirst(n.Preds, ctx); p == nil {
			among = n.Preds
			p = comparisonPlan(n.Preds[0], ctx)
		}
		if p == nil {
			p = scanPlan(n.Preds[0], ctx)
		}
		if p == nil {
			p = noLookup
		} else {
			p.preds = among
			p.addSecond(ctx)
		}
		n.look.Store(p)
	}
	return p
}

// lookupItems is lookupFilter over items that are not all nodes: the maps of
// a JSON array ($orders?*[?id = $ref]), or values.
func lookupItems(n *FilterExpr, items []Item, ctx *Context) (picked []Item, done bool, err error) {
	p := n.lookupPlan(ctx)
	if p == noLookup || p.pos != nil || !p.allowed(ctx) {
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
			if nd, isNode := it.(*xmltree.Node); isNode && (nd == nil || isCarrier(nd) || changingTree(nd)) {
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
		if !scanColumns(p.scan, e.cols, 0, len(items), false, ctx, func(from, to int) {
			ctx.noteCut(items)
			picked = items[from:to:to]
		}, func(i int) bool { picked = append(picked, items[i]); return true }) {
			return nil, false, nil
		}
	} else if p.any != nil {
		places, ok := e.findAny(p, ctx)
		if !ok {
			return nil, false, nil
		}
		for _, i := range places {
			picked = append(picked, items[i])
		}
	} else {
		v, err := evalExpr(p.other, ctx)
		if err != nil {
			return nil, false, nil // (raised by the ordinary evaluation)
		}
		places, ok := e.index.find(v, p.value)
		if !ok || p.sole {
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
		if picked, err = applyPredicateToItems(picked, pr, ctx, wantedOf(p.preds, i, len(picked), ctx)); err != nil {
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

// inBoth returns the places in both a and b, which are ascending, in the
// array of own, which is a or b.
func inBoth(a, b, own []int32) []int32 {
	if len(a) > len(b) {
		a, b = b, a
	}
	out := own[:0]
	if len(b) > 16*len(a) {
		// (What was written into b lies before the part still searched.)
		for _, i := range a {
			at, in := slices.BinarySearch(b, i)
			if in {
				out = append(out, i)
				at++
			}
			b = b[at:]
		}
		return out
	}
	k := 0
	for _, i := range a {
		for k < len(b) && b[k] < i {
			k++
		}
		if k < len(b) && b[k] == i {
			out = append(out, i)
		}
	}
	return out
}

// stepsOnly reports whether what steps select is a function of the nodes they
// start from.
func stepsOnly(steps []*Step, ctx *Context) bool {
	for _, s := range steps {
		if s.Postfix != nil && !valueOnly(s.Postfix, ctx) {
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

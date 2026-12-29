package xpath

import (
	"math"
	"slices"
	"strconv"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// This file evaluates an axis step without building its whole candidate
// list where only a part of it is read: a positional predicate stops the walk
// at the position it selects (following-sibling::*[1] reads one sibling, not
// all of them), an existence test at the first match, and a step applied to
// many context nodes skips the ones whose result another one's holds.

// disableLazy turns this file's shortcuts, the pattern memos and the ID index
// off; tests compare both ways with it.
var disableLazy bool

// siblingsOf returns the child list n is in and its position there, or -1
// for a node without a (real) parent, an attribute or a namespace node.
func siblingsOf(n *xmltree.Node) ([]*xmltree.Node, int) {
	p := baseURIParent(n)
	if p == nil || n.Kind == xmltree.KindAttribute || n.Kind == xmltree.KindNamespace {
		return nil, -1
	}
	return p.Children, xmltree.ChildIndex(p.Children, n)
}

// walkDescendants visits n's descendants in document order until visit
// reports true, and reports whether it did.
func walkDescendants(n *xmltree.Node, visit func(*xmltree.Node) bool) bool {
	for _, c := range n.Children {
		if visit(c) || (len(c.Children) > 0 && walkDescendants(c, visit)) {
			return true
		}
	}
	return false
}

// walkDescendantsBack is walkDescendants in reverse document order.
func walkDescendantsBack(n *xmltree.Node, visit func(*xmltree.Node) bool) bool {
	for i := len(n.Children) - 1; i >= 0; i-- {
		c := n.Children[i]
		if (len(c.Children) > 0 && walkDescendantsBack(c, visit)) || visit(c) {
			return true
		}
	}
	return false
}

// walkFollowing visits the nodes of n's following axis in document order:
// for n and each ancestor in turn, the siblings after it with their
// descendants. An attribute or namespace node is followed by its element's
// children first. The climb ends where effectiveRoot does, so it never
// crosses from one parentless item of a sequence into another
// (sequence-0113/0125), and positions are found by identity, so a tree
// without Order() indices works alike (copy-4305).
func walkFollowing(n *xmltree.Node, visit func(*xmltree.Node) bool) bool {
	if n.Kind == xmltree.KindAttribute || n.Kind == xmltree.KindNamespace {
		if n.Parent == nil {
			return false
		}
		n = n.Parent
		if walkDescendants(n, visit) {
			return true
		}
	}
	for ; n != nil; n = baseURIParent(n) {
		sibs, at := siblingsOf(n)
		if at < 0 {
			continue
		}
		for _, c := range sibs[at+1:] {
			if visit(c) || (len(c.Children) > 0 && walkDescendants(c, visit)) {
				return true
			}
		}
	}
	return false
}

// walkPreceding visits the nodes of n's preceding axis in reverse document
// order: for n and each ancestor in turn, the siblings before it, nearest
// first, each after its descendants. Ancestors are not on the axis.
func walkPreceding(n *xmltree.Node, visit func(*xmltree.Node) bool) bool {
	if n.Kind == xmltree.KindAttribute || n.Kind == xmltree.KindNamespace {
		if n.Parent == nil {
			return false
		}
		n = n.Parent
	}
	for ; n != nil; n = baseURIParent(n) {
		sibs, at := siblingsOf(n)
		for i := at - 1; i >= 0; i-- {
			c := sibs[i]
			if (len(c.Children) > 0 && walkDescendantsBack(c, visit)) || visit(c) {
				return true
			}
		}
	}
	return false
}

// lazyStep reports whether step can be evaluated by axisRange and axisLast:
// a name test or a test of a node kind alone, which cannot raise an error
// once the path has resolved the step's prefix (so the candidates never
// looked at change nothing), on an axis worth walking, with no pattern top.
func lazyStep(step *Step, ctx *Context) bool {
	if ctx == nil || ctx.PatternTop != nil || disableLazy {
		return false
	}
	switch step.Test.Kind {
	case testName:
		if step.Test.TypedElem {
			return false
		}
	case testNode, testText, testComment:
	default:
		return false
	}
	switch step.Axis {
	case "child", "attribute", "descendant", "descendant-or-self",
		"following-sibling", "preceding-sibling", "following", "preceding",
		"ancestor", "ancestor-or-self":
		return true
	}
	return false
}

// stepMatcher is a lazyStep's node test, decided once for the walk.
type stepMatcher struct {
	pn   plainNameTest
	kind testKind
}

func newStepMatcher(step *Step, ctx *Context, pc *prefixCache) (m stepMatcher, err error) {
	m.kind = step.Test.Kind
	if m.kind == testName {
		m.pn, err = stepPlainName(step, ctx, pc)
	}
	return m, err
}

// match is matchTestC's answer for the tests lazyStep admits.
func (m *stepMatcher) match(c *xmltree.Node) bool {
	switch m.kind {
	case testName:
		pn := &m.pn
		return c.Kind == pn.kind && (!pn.cmpLocal || c.Local() == pn.local) && (!pn.noNS || len(c.Space()) == 0) && (!pn.cmpURI || c.Space() == pn.uri)
	case testNode:
		return true
	case testText:
		return c.Kind == xmltree.KindText
	}
	return c.Kind == xmltree.KindComment
}

// axisRange appends the nodes lazyStep step selects from cn at the positions
// lo to hi (counted from 1 in axis order) to dst, in axis order, and stops
// the walk at the last of them.
func axisRange(dst NodeSet, step *Step, cn *xmltree.Node, ctx *Context, pc *prefixCache, lo, hi int) (NodeSet, error) {
	if lo < 1 {
		lo = 1
	}
	if hi < lo {
		return dst, nil
	}
	m, err := newStepMatcher(step, ctx, pc)
	if err != nil {
		return nil, err
	}
	pos := 0
	// list walks a list of candidates forward; the axes of one list are
	// written without a visitor, being the common ones.
	var list []*xmltree.Node
	switch step.Axis {
	case "child":
		list = cn.Children
		if lo >= tableMin && ctx != nil {
			if part, ok := ctx.ArgStack.childAt(step, cn, ctx, &m, lo, hi); ok {
				return append(dst, part...), nil
			}
		}
	case "attribute":
		list = cn.Attrs
	case "following-sibling":
		sibs, at := siblingsOf(cn)
		if at < 0 {
			return dst, nil
		}
		list = sibs[at+1:]
	case "preceding-sibling":
		sibs, at := siblingsOf(cn)
		for i := at - 1; i >= 0; i-- {
			if m.match(sibs[i]) {
				if pos++; pos >= lo {
					dst = append(dst, sibs[i])
					if pos == hi {
						break
					}
				}
			}
		}
		return dst, nil
	case "ancestor", "ancestor-or-self":
		c := cn
		if step.Axis == "ancestor" {
			c = baseURIParent(cn)
		}
		for ; c != nil; c = baseURIParent(c) {
			if m.match(c) {
				if pos++; pos >= lo {
					dst = append(dst, c)
					if pos == hi {
						break
					}
				}
			}
		}
		return dst, nil
	default:
		visit := func(c *xmltree.Node) bool {
			if m.match(c) {
				if pos++; pos >= lo {
					dst = append(dst, c)
					return pos == hi
				}
			}
			return false
		}
		switch step.Axis {
		case "descendant-or-self":
			if !visit(cn) {
				walkDescendants(cn, visit)
			}
		case "descendant":
			walkDescendants(cn, visit)
		case "following":
			walkFollowing(cn, visit)
		case "preceding":
			walkPreceding(cn, visit)
		}
		return dst, nil
	}
	for _, c := range list {
		if m.match(c) {
			if pos++; pos >= lo {
				dst = append(dst, c)
				if pos == hi {
					break
				}
			}
		}
	}
	return dst, nil
}

// walkAxis visits the nodes on axis (one lazyStep admits) from cn in axis
// order until visit reports true.
func walkAxis(axis string, cn *xmltree.Node, visit func(*xmltree.Node) bool) {
	var list []*xmltree.Node
	switch axis {
	case "child":
		list = cn.Children
	case "attribute":
		list = cn.Attrs
	case "following-sibling":
		sibs, at := siblingsOf(cn)
		if at < 0 {
			return
		}
		list = sibs[at+1:]
	case "preceding-sibling":
		sibs, at := siblingsOf(cn)
		for i := at - 1; i >= 0; i-- {
			if visit(sibs[i]) {
				return
			}
		}
	case "ancestor", "ancestor-or-self":
		c := cn
		if axis == "ancestor" {
			c = baseURIParent(cn)
		}
		for ; c != nil; c = baseURIParent(c) {
			if visit(c) {
				return
			}
		}
	case "descendant-or-self":
		if !visit(cn) {
			walkDescendants(cn, visit)
		}
	case "descendant":
		walkDescendants(cn, visit)
	case "following":
		walkFollowing(cn, visit)
	case "preceding":
		walkPreceding(cn, visit)
	}
	for _, c := range list {
		if visit(c) {
			return
		}
	}
}

// filterable reports whether filteredRange can evaluate step's first
// predicate as it walks the axis: one that selects by its own value (not by
// position alone, which axisRange does without evaluating it), and no
// predicate of the step reads the size of the list it is evaluated on.
func filterable(step *Step, ctx *Context) bool {
	return lazyStep(step, ctx) && step.firstShape(ctx) == predOther && step.predPosUse(ctx)&posLast == 0
}

// filteredRange appends to dst the nodes filterable step selects from cn
// after its first predicate, at the positions lo to hi among those, in axis
// order. The walk ends at the last of them: item[@type = 'a'][1], or
// whether there is an item[@type = 'a'] at all, reads no further than the
// first one there is. (An error the predicate would raise on a later node is
// then not raised, as XPath 3.1 §2.3.4 allows.)
func filteredRange(dst NodeSet, step *Step, cn *xmltree.Node, ctx *Context, pc *prefixCache, lo, hi int) (NodeSet, error) {
	m, err := newStepMatcher(step, ctx, pc)
	if err != nil {
		return nil, err
	}
	pred := step.Preds[0]
	pathPred, _ := pred.(*PathExpr)
	var sub *Context
	var test *loopTest
	pos, found := 0, 0
	walkAxis(step.Axis, cn, func(c *xmltree.Node) bool {
		if !m.match(c) {
			return false
		}
		if err = ctx.poll(); err != nil {
			return true
		}
		pos++
		if sub == nil || sub.captured {
			sub = scratchCtx(ctx)
			*sub = Context{SchemaTypes: ctx.SchemaTypes, Node: c, Pos: pos, Vars: ctx.Vars, NS: ctx.NS, Funcs: ctx.Funcs, Resolver: ctx.Resolver, BaseURI: ctx.BaseURI, BaseNode: ctx.BaseNode, DecimalFormats: ctx.DecimalFormats, DefaultElemNS: ctx.DefaultElemNS, DefaultCollation: ctx.DefaultCollation, RootlessTree: ctx.RootlessTree, nowCache: ctx.nowCache, Interrupt: ctx.Interrupt, locals: ctx.locals, BC10: ctx.BC10, ArgStack: ctx.ArgStack}
		} else if test != nil && !test.dirty {
			sub.Node, sub.Pos = c, pos
		} else {
			sub.reuseFrom(ctx)
			sub.Node, sub.Pos = c, pos
		}
		if pos == loopTestMin && pathPred == nil {
			test = newLoopTest(pred, ctx)
		}
		var keep bool
		if test != nil {
			test.dirty = isCarrier(c)
		}
		if test != nil && !test.dirty {
			keep, err = test.holds(sub)
		} else {
			keep, err = predHolds(pred, pathPred, sub)
		}
		if err != nil {
			return true
		}
		if keep {
			if found++; found >= lo {
				dst = append(dst, c)
				return found == hi
			}
		}
		return false
	})
	if err != nil {
		return nil, err
	}
	if sub != nil {
		ctx.ArgStack.giveLoop(test)
		ctx.ArgStack.giveCtx(sub)
	}
	return dst, nil
}

// predHolds decides predicate pred for the item sub is focused on, as
// applyPredicateOrdered's loop does. pathPred is pred when it is a path.
func predHolds(pred Expr, pathPred *PathExpr, sub *Context) (bool, error) {
	var v Object
	var err error
	if pathPred != nil {
		var ns NodeSet
		if ns, v, err = evalPathPredicate(pathPred, sub); err != nil {
			return false, err
		}
		if v == nil {
			return nodeSetEBV(ns)
		}
	} else if v, err = evalExpr(pred, sub); err != nil {
		return false, err
	}
	if num, ok := asPositionalInt(v); ok {
		return num == sub.Pos, nil
	}
	return EffectiveBoolErr(v)
}

// axisLast returns the last node (in axis order) lazyStep step selects from
// cn, found from the far end of the axis, or nil.
func axisLast(step *Step, cn *xmltree.Node, ctx *Context, pc *prefixCache) (*xmltree.Node, error) {
	m, err := newStepMatcher(step, ctx, pc)
	if err != nil {
		return nil, err
	}
	var found *xmltree.Node
	visit := func(c *xmltree.Node) bool {
		if m.match(c) {
			found = c
			return true
		}
		return false
	}
	var list []*xmltree.Node
	switch step.Axis {
	case "child":
		list = cn.Children
	case "attribute":
		list = cn.Attrs
	case "following-sibling":
		sibs, at := siblingsOf(cn)
		if at < 0 {
			return nil, nil
		}
		list = sibs[at+1:]
	case "preceding-sibling":
		sibs, at := siblingsOf(cn)
		if at < 0 {
			return nil, nil
		}
		for _, c := range sibs[:at] {
			if m.match(c) {
				return c, nil
			}
		}
		return nil, nil
	case "ancestor", "ancestor-or-self":
		c := cn
		if step.Axis == "ancestor" {
			c = baseURIParent(cn)
		}
		for ; c != nil; c = baseURIParent(c) {
			if m.match(c) {
				found = c
			}
		}
		return found, nil
	case "descendant", "descendant-or-self":
		if !walkDescendantsBack(cn, visit) && step.Axis == "descendant-or-self" {
			visit(cn)
		}
		return found, nil
	case "following":
		// The axis's last node is the last of the tree unless cn's own
		// subtree reaches there: the ancestors' following siblings from the
		// outermost in.
		var up []*xmltree.Node
		n := cn
		if n.Kind == xmltree.KindAttribute || n.Kind == xmltree.KindNamespace {
			if n = n.Parent; n == nil {
				return nil, nil
			}
		}
		anchor := n
		for ; n != nil; n = baseURIParent(n) {
			up = append(up, n)
		}
		for i := len(up) - 1; i >= 0; i-- {
			sibs, at := siblingsOf(up[i])
			for j := len(sibs) - 1; j > at && at >= 0; j-- {
				if walkDescendantsBack(sibs[j], visit) || visit(sibs[j]) {
					return found, nil
				}
			}
		}
		if anchor != cn {
			walkDescendantsBack(anchor, visit)
		}
		return found, nil
	case "preceding":
		n := cn
		if n.Kind == xmltree.KindAttribute || n.Kind == xmltree.KindNamespace {
			if n = n.Parent; n == nil {
				return nil, nil
			}
		}
		var up []*xmltree.Node
		for ; n != nil; n = baseURIParent(n) {
			up = append(up, n)
		}
		for i := len(up) - 1; i >= 0; i-- {
			sibs, at := siblingsOf(up[i])
			for j := 0; j < at; j++ {
				if visit(sibs[j]) || walkDescendants(sibs[j], visit) {
					return found, nil
				}
			}
		}
		return found, nil
	}
	for i := len(list) - 1; i >= 0; i-- {
		if m.match(list[i]) {
			return list[i], nil
		}
	}
	return nil, nil
}

// pathExists is evalPathInto's lim for a reader that only asks whether the
// path selects anything.
const pathExists = -1

// lastStepLimited evaluates a path's last step from the context nodes from,
// in document order, for a reader of only part of its set (evalPathInto's
// lim). The result is built in dst's array when dst is not nil (inBuf). done
// is false, and nothing has been evaluated, when the step has to be evaluated
// in full.
func lastStepLimited(step *Step, from NodeSet, ctx *Context, dst *NodeSet, lim int) (ns NodeSet, inBuf, done bool, err error) {
	if !lazyStep(step, ctx) {
		return nil, false, false, nil
	}
	var pc prefixCache
	if lim > 0 {
		// The first nodes of the step are the first of the path only from a
		// single context node, on a forward axis.
		if len(from) != 1 || len(step.Preds) > 1 || isReverseAxis(step.Axis) {
			return nil, false, false, nil
		}
		if len(step.Preds) == 1 {
			if !filterable(step, ctx) {
				return nil, false, false, nil
			}
			ns, err = filteredRange(nil, step, from[0], ctx, &pc, 1, lim)
			return ns, false, true, err
		}
	} else {
		if len(step.Preds) != 0 {
			first := len(step.Preds) == 1 && filterable(step, ctx)
			for _, cn := range from {
				if first {
					ns, err = filteredRange(nil, step, cn, ctx, &pc, 1, 1)
				} else {
					ns, err = evalStep(step, cn, ctx, &pc)
				}
				if err != nil || len(ns) > 0 {
					return ns, false, err != nil || !isCarrier(ns[0]), err
				}
			}
			return nil, false, true, nil
		}
		lim = 1
	}
	var buf NodeSet
	if dst != nil {
		buf = (*dst)[:0]
	}
	for _, cn := range from {
		if ns, err = axisRange(buf, step, cn, ctx, &pc, 1, lim); err != nil {
			return nil, false, true, err
		}
		if len(ns) > 0 {
			break
		}
	}
	if len(ns) > 0 && isCarrier(ns[0]) {
		return nil, false, false, nil
	}
	if dst != nil {
		ns, inBuf = intoDst(ns, dst)
	}
	return ns, inBuf, true, nil
}

// isCarrier reports whether n stands for an item that is not a node: the
// effective boolean value of a set of such is not known from its first.
func isCarrier(n *xmltree.Node) bool { return n.Kind == xmltree.KindText && n.RealItem() != nil }

// Positional predicates -------------------------------------------------------

// predShape classifies a predicate by what it reads of its focus.
type predShape uint8

const (
	predOther   predShape = iota
	predValue             // nothing: one value for every item ([3], [$n], [$n + 1])
	predLast              // the context size alone ([last()], [last() - 1])
	predPos               // position() compared with a predValue ([position() <= $n], [position() = ($i to $j)]), or two such
	predPosLast           // the same with a predLast ([position() < last()])
)

// predShapeOf classifies pred. Its answer is a function of the expression and
// of the prefixes in scope.
func predShapeOf(pred Expr, ctx *Context) predShape {
	switch n := pred.(type) {
	case *BinaryExpr:
		if n.Op == "or" {
			return predOther
		}
		if n.Op == "and" {
			// A range of positions: [position() > $a and position() <= $b].
			l := predShapeOf(n.L, ctx)
			if l != predPos && l != predPosLast {
				return predOther
			}
			r := predShapeOf(n.R, ctx)
			if r != predPos && r != predPosLast {
				return predOther
			}
			return max(l, r)
		}
	case *CompareExpr:
		if n.Kind != compGeneral && n.Kind != compValue {
			return predOther
		}
		other := n.R
		if !isPlainCall(n.L, "position") {
			if !isPlainCall(n.R, "position") {
				return predOther
			}
			other = n.L
		}
		shape := predOther
		if r, isRange := other.(*RangeExpr); isRange {
			if n.Kind != compGeneral || n.Op != "=" {
				return predOther
			}
			if shape = constShape(r.From, ctx); shape != predOther {
				if to := constShape(r.To, ctx); to == predOther {
					shape = predOther
				} else {
					shape = max(shape, to)
				}
			}
		} else {
			shape = constShape(other, ctx)
		}
		switch shape {
		case predValue:
			return predPos
		case predLast:
			return predPosLast
		}
		return predOther
	}
	return constShape(pred, ctx)
}

// constShape is predValue or predLast for an expression of last(),
// arithmetic and what does not read the focus, which has one value for every
// item a predicate is evaluated on; predOther for any other.
func constShape(e Expr, ctx *Context) predShape {
	switch n := e.(type) {
	case *LiteralExpr, *VarRef:
		return predValue
	case *FuncCall:
		if isPlainCall(n, "last") {
			return predLast
		}
	case *UnaryExpr:
		return constShape(n.X, ctx)
	case *BinaryExpr:
		switch n.Op {
		case "+", "-", "*", "div", "idiv", "mod":
			l := constShape(n.L, ctx)
			if l == predOther {
				return predOther
			}
			r := constShape(n.R, ctx)
			if r == predOther {
				return predOther
			}
			return max(l, r)
		}
		return predOther
	}
	if focusFree(e, ctx) {
		return predValue
	}
	return predOther
}

// isPlainCall reports whether e is the call name() written without a prefix.
func isPlainCall(e Expr, name string) bool {
	f, ok := e.(*FuncCall)
	return ok && f.Prefix == "" && f.Local == name && len(f.Args) == 0
}

// allPositions is predRange's upper bound for "no upper bound".
const allPositions = math.MaxInt

// farPosition is beyond every position there can be, and an int on every
// platform: 1<<52, or 1<<30 where an int has 32 bits.
const farPosition = 1 << (30 + 22*(strconv.IntSize/64))

// predRange evaluates pred, whose shape is not predOther, once — in sub, a
// context whose Size is the number of items when the shape reads it — and
// returns the positions it selects, lo to hi: what evaluating it on every
// item selects. ok is false when the value is one the caller must evaluate
// per item after all (a position() comparison with anything but one number or
// one range of integers).
func predRange(pred Expr, shape predShape, sub *Context) (lo, hi int, ok bool, err error) {
	if shape == predValue || shape == predLast {
		v, err := evalExpr(pred, sub)
		if err != nil {
			return 0, 0, false, err
		}
		if num, isNum := asPositionalInt(v); isNum {
			return num, num, true, nil
		}
		b, err := EffectiveBoolErr(v)
		if err != nil {
			return 0, 0, false, err
		}
		if b {
			return 1, allPositions, true, nil
		}
		return 1, 0, true, nil
	}
	if b, isAnd := pred.(*BinaryExpr); isAnd {
		if lo, hi, ok, err = predRange(b.L, shape, sub); err != nil || !ok || lo > hi {
			return lo, hi, ok, err
		}
		// (An error of the second comparison is raised only if an item
		// passes the first.)
		lo2, hi2, ok, err := predRange(b.R, shape, sub)
		if err != nil || !ok {
			return 0, 0, false, nil
		}
		return max(lo, lo2), min(hi, hi2), true, nil
	}
	n := pred.(*CompareExpr)
	op, other := n.Op, n.R
	if !isPlainCall(n.L, "position") {
		// "$n >= position()" is "position() <= $n".
		op, other = swapOp(n.Op), n.L
	}
	if r, isRange := other.(*RangeExpr); isRange {
		var ends [2]int
		for i, e := range [2]Expr{r.From, r.To} {
			v, err := evalExpr(e, sub)
			if err != nil {
				return 0, 0, false, err
			}
			a, isAtom := v.(*Atomic)
			if !isAtom || !isIntegerType(a.T) {
				return 0, 0, false, nil
			}
			at, compact := a.intFast()
			if !compact {
				return 0, 0, false, nil
			}
			ends[i] = int(min(max(at, 0), farPosition))
		}
		return max(ends[0], 1), ends[1], true, nil
	}
	v, err := evalExpr(other, sub)
	if err != nil {
		return 0, 0, false, err
	}
	if itemCount(v) != 1 {
		return 0, 0, false, nil
	}
	var f float64
	switch a := itemAt(v, 0).(type) {
	case float64:
		f = a
	case *Atomic:
		if i, isInt := a.intFast(); isInt && a.T != XSdecimal && a.IsNumeric() {
			if i > farPosition || i < -farPosition {
				return 0, 0, false, nil
			}
			f = float64(i)
		} else if a.T == XSdouble {
			f = a.Float()
		} else {
			return 0, 0, false, nil
		}
	case *xmltree.Node:
		// (An untyped value beside a number is cast to xs:double.)
		if a == nil || n.Kind != compGeneral || !a.Untyped() || !nodeAtomizesUntyped(a) {
			return 0, 0, false, nil
		}
		var isNum bool
		if f, isNum = doubleOfLexical(a.StringValue()); !isNum {
			return 0, 0, false, nil
		}
	default:
		return 0, 0, false, nil
	}
	if math.IsNaN(f) {
		if op == "!=" || op == "ne" {
			return 1, allPositions, true, nil
		}
		return 1, 0, true, nil
	}
	// A bound outside the positions there can be is as good as one at their
	// end, and converts to an int without overflow.
	f = min(max(f, -1), farPosition)
	switch op {
	case "=", "eq":
		if f != math.Trunc(f) {
			return 1, 0, true, nil
		}
		return int(f), int(f), true, nil
	case "<", "lt":
		return 1, int(math.Ceil(f)) - 1, true, nil
	case "<=", "le":
		return 1, int(math.Floor(f)), true, nil
	case ">", "gt":
		return int(math.Floor(f)) + 1, allPositions, true, nil
	case ">=", "ge":
		return int(math.Ceil(f)), allPositions, true, nil
	}
	return 0, 0, false, nil
}

// swapOp is the comparison operator with its operands exchanged.
func swapOp(op string) string {
	switch op {
	case "<":
		return ">"
	case "<=":
		return ">="
	case ">":
		return "<"
	case ">=":
		return "<="
	case "lt":
		return "gt"
	case "le":
		return "ge"
	case "gt":
		return "lt"
	case "ge":
		return "le"
	}
	return op
}

// lazyPreds evaluates step's first predicate together with the step itself
// when it selects by position — or its first two, when the second is a
// position among what the first one keeps — walking the axis no further than
// the last position selected. done is the number of predicates evaluated: 0,
// and nothing has been evaluated that matters, when the step must be
// evaluated the general way.
func lazyPreds(step *Step, cn *xmltree.Node, ctx *Context, pc *prefixCache) (matched NodeSet, done int, err error) {
	pred := step.Preds[0]
	shape := step.firstShape(ctx)
	if shape == predOther {
		if len(step.Preds) > 1 {
			if lit, ok := step.Preds[1].(*LiteralExpr); ok {
				if num, ok := asPositionalInt(lit.Val); ok && filterable(step, ctx) {
					if num < 1 {
						return nil, 0, nil
					}
					matched, err = filteredRange(nil, step, cn, ctx, pc, num, num)
					return matched, 2, err
				}
			}
		}
		return nil, 0, nil
	}
	if !lazyStep(step, ctx) {
		return nil, 0, nil
	}
	switch shape {
	case predLast:
		if _, bare := pred.(*FuncCall); !bare {
			return nil, 0, nil
		}
		n, err := axisLast(step, cn, ctx, pc)
		if err != nil || n == nil {
			return nil, 1, err
		}
		return NodeSet{n}, 1, nil
	case predPosLast:
		return nil, 0, nil
	}
	if lit, isLit := pred.(*LiteralExpr); isLit {
		if num, isNum := asPositionalInt(lit.Val); isNum {
			matched, err = axisRange(nil, step, cn, ctx, pc, num, num)
			return matched, 1, err
		}
		return nil, 0, nil
	}
	// The predicate is evaluated only if there is an item to evaluate it
	// on: a step that selects nothing raises none of its errors.
	first, err := axisRange(nil, step, cn, ctx, pc, 1, 1)
	if err != nil || len(first) == 0 {
		return nil, 1, err
	}
	lo, hi, ok, err := predRange(pred, shape, ctx)
	if err != nil {
		return nil, 1, err
	}
	if !ok {
		return nil, 0, nil
	}
	if lo <= 1 && hi == 1 {
		return first, 1, nil
	}
	matched, err = axisRange(nil, step, cn, ctx, pc, lo, hi)
	return matched, 1, err
}

// constPred reports whether pred compares or combines values that do not
// read the focus ([$mode = 'all'], [$n/@from + 1]): it is evaluated once.
func constPred(pred Expr, ctx *Context) bool {
	if c, ok := pred.(*CompareExpr); ok {
		return (c.Kind == compGeneral || c.Kind == compValue) && focusFree(c.L, ctx) && focusFree(c.R, ctx)
	}
	return focusFree(pred, ctx)
}

// selectRange is the part of a list of n items that predicate pred selects,
// when pred selects by position (predShapeOf): items lo to hi (1-based, lo >
// hi for none). ok is false when it must be evaluated per item. first is the
// focus the predicate would see on the first item; it is read by nothing
// predShapeOf admits but handed on so that an error is reported alike.
func selectRange(pred Expr, ctx *Context, n int, first Item) (lo, hi int, ok bool, err error) {
	shape := predShapeOf(pred, ctx)
	if shape == predOther && n >= 16 && constPred(pred, ctx) {
		shape = predValue
	}
	if disableLazy {
		shape = predOther
	}
	if shape == predOther && n >= 16 && !disableLazy {
		if c, isComp := pred.(*CompareExpr); isComp {
			if lo, hi, ok := pageRange(c, ctx, n); ok {
				return lo, hi, true, nil
			}
		}
	}
	if shape == predOther || n == 0 {
		return 1, 0, shape != predOther, nil
	}
	if shape == predValue || shape == predPos {
		lo, hi, ok, err = predRange(pred, shape, ctx)
	} else {
		if _, bare := pred.(*FuncCall); bare {
			return n, n, true, nil
		}
		sub := scratchCtx(ctx)
		*sub = Context{SchemaTypes: ctx.SchemaTypes, Pos: 1, Size: n, Vars: ctx.Vars, NS: ctx.NS, Funcs: ctx.Funcs, Resolver: ctx.Resolver, BaseURI: ctx.BaseURI, BaseNode: ctx.BaseNode, DecimalFormats: ctx.DecimalFormats, DefaultElemNS: ctx.DefaultElemNS, DefaultCollation: ctx.DefaultCollation, RootlessTree: ctx.RootlessTree, nowCache: ctx.nowCache, Interrupt: ctx.Interrupt, locals: ctx.locals, BC10: ctx.BC10, ArgStack: ctx.ArgStack}
		if nd, isNode := first.(*xmltree.Node); isNode {
			sub.Node = nd
		} else {
			sub.CtxItem = first
		}
		lo, hi, ok, err = predRange(pred, shape, sub)
		ctx.ArgStack.giveCtx(sub)
	}
	if err != nil || !ok {
		return 0, 0, ok, err
	}
	if lo < 1 {
		if lo == hi {
			return 1, 0, true, nil // "[0]", "[-1]", "[1.5]"
		}
		lo = 1
	}
	return lo, min(hi, n), true, nil
}

// wantedMin is the number of items from which on the next predicate is
// looked at before one is applied.
const wantedMin = 16

// wantedOf says which of the items that predicate i selects from n the one
// after it can select: 0 any, k > 0 the k-th only, -1 the last only. In
// $rates[@from le $day][last()] the last one that qualifies is looked for from
// the end. (An error that i would raise on an item that is not looked at is then
// not raised, as XPath 3.1 §2.3.4 allows.)
func wantedOf(preds []Expr, i, n int, ctx *Context) int {
	if i+1 >= len(preds) || n < wantedMin {
		return 0
	}
	return wantedBy(preds[i+1], ctx)
}

func wantedBy(next Expr, ctx *Context) int {
	if disableLazy || ctx == nil {
		return 0
	}
	switch p := next.(type) {
	case *LiteralExpr:
		if k, ok := asPositionalInt(p.Val); ok && k >= 1 {
			return k
		}
		return 0
	case *FuncCall:
		if isPlainCall(p, "last") {
			return -1
		}
	}
	if predShapeOf(next, ctx) != predValue {
		return 0
	}
	if v, err := evalExpr(next, ctx); err == nil {
		if k, ok := asPositionalInt(v); ok && k >= 1 {
			return k
		}
	}
	return 0
}

// keepWanted is the loop of applyPredicateEach and applyPredicateToItems for
// a next predicate that wants one of the survivors only (wantedOf): from the
// first item on until there are want of them, or from the last until there is
// one.
func keepWanted[T comparable, S ~[]T](items S, pred Expr, ctx *Context, want int) (out S, err error) {
	size := len(items)
	i, step := 0, 1
	if want < 0 {
		i, step, want = size-1, -1, 1
	}
	test := newLoopTest(pred, ctx)
	sub := scratchCtx(ctx)
	fresh := true
	for left := size; left > 0 && len(out) < want; left, i = left-1, i+step {
		if err := ctx.poll(); err != nil {
			return nil, err
		}
		if sub.captured {
			sub, fresh = scratchCtx(ctx), true
		}
		if fresh {
			*sub, fresh = Context{SchemaTypes: ctx.SchemaTypes, Vars: ctx.Vars, NS: ctx.NS, Funcs: ctx.Funcs, Resolver: ctx.Resolver, BaseURI: ctx.BaseURI, BaseNode: ctx.BaseNode, DecimalFormats: ctx.DecimalFormats, DefaultElemNS: ctx.DefaultElemNS, DefaultCollation: ctx.DefaultCollation, RootlessTree: ctx.RootlessTree, nowCache: ctx.nowCache, Interrupt: ctx.Interrupt, locals: ctx.locals, BC10: ctx.BC10, ArgStack: ctx.ArgStack}, false
		} else {
			sub.reuseFrom(ctx)
		}
		var it Item = items[i]
		sub.Node, sub.CtxItem, sub.Pos, sub.Size = nil, nil, i+1, size
		if nd, isNode := it.(*xmltree.Node); isNode {
			sub.Node = nd
		} else {
			sub.CtxItem = it
		}
		var keep bool
		if test != nil && !(sub.Node != nil && isCarrier(sub.Node)) {
			keep, err = test.holds(sub)
		} else {
			var v Object
			if v, err = evalExpr(pred, sub); err == nil {
				if num, ok := asPositionalInt(v); ok {
					keep = num == i+1
				} else {
					keep, err = EffectiveBoolErr(v)
				}
			}
		}
		if err != nil {
			return nil, err
		}
		if keep {
			out = append(out, items[i])
		}
	}
	ctx.ArgStack.giveLoop(test)
	ctx.ArgStack.giveCtx(sub)
	return out, nil
}

// Many context nodes ------------------------------------------------------------

// essentialContexts returns the context nodes a predicate-free step on axis
// needs to be evaluated from: ns less nodes whose result is contained in that
// of another one kept. The step's result is a set, put in document order
// afterwards, so leaving out such a context changes nothing but the work: the
// following siblings of every item of a list are those of its first. ns itself is returned when nothing can be
// left out; it is never written to.
func essentialContexts(axis string, ns NodeSet) NodeSet {
	if len(ns) < 2 || disableLazy {
		return ns
	}
	switch axis {
	case "ancestor", "parent":
		// Siblings have their ancestors in common.
		return dropContexts(ns, func(kept, c *xmltree.Node) bool { return kept.Parent != nil && kept.Parent == c.Parent })
	case "following-sibling":
		// The first of each run of siblings.
		return dropContexts(ns, siblingBefore)
	case "preceding-sibling":
		// The last of each run of siblings: only a run is looked at, so a
		// node followed by its own children keeps its place.
		var out NodeSet
		for i, c := range ns {
			if i+1 < len(ns) {
				if siblingBefore(c, ns[i+1]) {
					if out == nil {
						out = append(make(NodeSet, 0, i+1), ns[:i]...)
					}
					continue
				}
			}
			if out != nil {
				out = append(out, c)
			}
		}
		if out == nil {
			return ns
		}
		return out
	case "descendant", "descendant-or-self":
		// An attribute or namespace node is no descendant of its element: it is
		// its own result (…-or-self), or has none.
		self := axis == "descendant-or-self"
		return dropContexts(ns, func(kept, c *xmltree.Node) bool {
			return c.Parent != kept.Parent && !(self && (c.Kind == xmltree.KindAttribute || c.Kind == xmltree.KindNamespace)) && isAncestorOf(kept, c)
		})
	case "following", "preceding":
		// Within one tree the first context node that ends holds the
		// following axis of all, and the last one that starts the preceding
		// axis of all. Nodes of several trees are left as they are.
		root := effectiveRoot(ns[0])
		for i, c := range ns {
			if !isChildKind(c) || effectiveRoot(c) != root || i > 0 && ns[i-1].Order() >= c.Order() {
				return ns
			}
		}
		if axis == "preceding" {
			return ns[len(ns)-1:]
		}
		at := 0
		for i, c := range ns[1:] {
			if !isAncestorOf(ns[at], c) {
				break
			}
			at = i + 1
		}
		return ns[at : at+1]
	}
	return ns
}

// commonAncestors is an ancestor step from a set of nodes in document order,
// in that order: each node's chain is climbed only as far as the node before
// it has not been — an ancestor numbered before that node holds it as well.
func commonAncestors(step *Step, ns NodeSet, ctx *Context, pc *prefixCache) (NodeSet, error) {
	m, err := newStepMatcher(step, ctx, pc)
	if err != nil {
		return nil, err
	}
	var out NodeSet
	prev := -1 // the nodes numbered before it are done
	for _, n := range ns {
		c, at := n, len(out)
		if step.Axis == "ancestor" {
			c = baseURIParent(n)
		}
		for ; c != nil && c.Order() >= prev; c = baseURIParent(c) {
			if m.match(c) {
				out = append(out, c)
			}
		}
		slices.Reverse(out[at:])
		prev = n.Order()
		if step.Axis == "ancestor-or-self" {
			prev++
		}
	}
	return out, nil
}

// siblingBefore reports whether a and b are children of one parent, a
// numbered before b. (The set a path starts from is in no particular order;
// siblings in a tree without numbers are left alone.)
func siblingBefore(a, b *xmltree.Node) bool {
	return a.Parent == b.Parent && a.Parent != nil && a.Order() < b.Order() && isChildKind(a) && isChildKind(b)
}

func isChildKind(n *xmltree.Node) bool {
	return n.Kind != xmltree.KindAttribute && n.Kind != xmltree.KindNamespace
}

// dropContexts returns ns without the nodes covered by the last one kept
// before them; ns itself when there are none.
func dropContexts(ns NodeSet, covered func(kept, c *xmltree.Node) bool) NodeSet {
	kept := ns[0]
	for i := 1; i < len(ns); i++ {
		if !covered(kept, ns[i]) {
			kept = ns[i]
			continue
		}
		out := append(make(NodeSet, 0, i+1), ns[:i]...)
		for _, c := range ns[i+1:] {
			if !covered(kept, c) {
				out = append(out, c)
				kept = c
			}
		}
		return out
	}
	return ns
}

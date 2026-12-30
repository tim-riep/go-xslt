package xpath

import (
	"math"
	"sync/atomic"
	"unsafe"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// @n div sum(//item/@n), @price = max(../item/number(@price)), a report line
// that names distinct-values(//item/@group) — the same function of the same
// long sequence for every item of a loop — read the whole sequence each time.
// The sequences are values that never change, and pathmemo.go hands the same
// one out again: so a run remembers, for a call of one of memoCalls, the
// sequence it was made with last and what it gave, and for a loop over a long
// sequence (for, some, every, !) whose body reads nothing but its own items
// and variables, the same.
//
// A sequence is recognized by its array, which the memo keeps alive: no other
// value can have it. What is kept is kept at the second sight, when the trees
// the nodes are in are finished (unfinishedTree).

// callMemoMin is the number of items from which a sequence, callMemoMinStr
// that of bytes from which a string is worth remembering a result for.
var (
	callMemoMin    = 32
	callMemoMinStr = 256
)

// memoCalls are the functions of one long argument whose result is
// remembered; any other argument written is a literal. (Not upper-case and
// its like, which are called for short strings nearly always.)
var memoCalls = map[string]bool{
	"sum": true, "avg": true, "min": true, "max": true, "distinct-values": true, "string-join": true,
	"sort": true, "reverse": true, "data": true,
	"tokenize": true, "string-to-codepoints": true,
}

// valueID identifies a long value: its first item (or byte) and its length.
type valueID struct {
	at  unsafe.Pointer
	len int
}

// longID returns the identity of v, or the zero one when v is short.
func longID(v Object) valueID {
	switch v := v.(type) {
	case NodeSet:
		if len(v) >= callMemoMin {
			return valueID{unsafe.Pointer(&v[0]), len(v)}
		}
	case Sequence:
		if len(v) >= callMemoMin {
			return valueID{unsafe.Pointer(&v[0]), len(v)}
		}
	case string:
		if len(v) >= callMemoMinStr {
			return valueID{unsafe.Pointer(unsafe.StringData(v)), len(v)}
		}
	case *Atomic:
		if v != nil && isComparableAsString(v) && len(v.s) >= callMemoMinStr {
			return valueID{unsafe.Pointer(unsafe.StringData(v.s)), len(v.s)}
		}
	case *xmltree.Node:
		if v != nil && (v.Kind == xmltree.KindText || v.Kind == xmltree.KindAttribute) && v.Untyped() {
			return longID(v.Value)
		}
	}
	return valueID{}
}

// callMemo is what an ArgStack remembers for one call or loop: the value it
// was made with last and, once kept, its result.
type callMemo struct {
	id   valueID
	arg  Object   // keeps id's array alive
	vars []Object // a loop's: the values of its free variables
	kept bool
	v    Object
	size int
}

// callKey says what a callMemo is for: the last value of an expression, or one
// that is kept for other references to come (ArgStack.held).
type callKey struct {
	e  Expr
	at unsafe.Pointer
}

// maxCallMemos bounds the calls and loops an ArgStack remembers.
const maxCallMemos = 1 << 14

// callMemoOf returns the memo of e for the value id, made when there is none.
func (s *ArgStack) callMemoOf(e Expr, id valueID) *callMemo {
	k := callKey{e: e}
	if s.held == id {
		k.at = id.at
	}
	m := s.calls[k]
	if m == nil {
		if s.calls == nil || len(s.calls) >= maxCallMemos {
			for _, o := range s.calls {
				s.memoNodes -= o.size
			}
			s.calls = map[callKey]*callMemo{}
		}
		m = new(callMemo)
		s.calls[k] = m
	}
	return m
}

// keep notes v as the result for m's value, when there is room for it.
func (s *ArgStack) keep(m *callMemo, v Object) {
	size := 1
	switch r := v.(type) {
	case Sequence:
		v, size = r[:len(r):len(r)], len(r)
	case NodeSet:
		v, size = r[:len(r):len(r)], len(r)
	case string:
		size = len(r) / 16
	case *Atomic:
		if r != nil {
			size = len(r.s) / 16
		}
	}
	if s.memoNodes+size <= maxMemoNodes && !unfinishedValue(m.arg) {
		m.kept, m.v, m.size = true, v, size
		s.memoNodes += size
	}
}

// unfinishedValue reports whether v holds a node of a tree that may still
// change.
func unfinishedValue(v Object) bool {
	var parent *xmltree.Node
	unfinished := func(n *xmltree.Node) bool {
		if n == nil || n.Parent != nil && n.Parent == parent {
			return n == nil
		}
		parent = n.Parent
		return unfinishedTree(n)
	}
	switch v := v.(type) {
	case NodeSet:
		for _, n := range v {
			if unfinished(n) {
				return true
			}
		}
	case Sequence:
		for _, it := range v {
			if n, ok := it.(*xmltree.Node); ok && unfinished(n) {
				return true
			}
		}
	}
	return false
}

// remembers reports whether ctx is one a value may be remembered under.
func remembers(ctx *Context) bool {
	return ctx != nil && ctx.ArgStack != nil && !ctx.ArgStack.treesReused && !disableLazy && ctx.PatternTop == nil && !ctx.BC10 && ctx.DefaultCollation == nil
}

// memoCall reports whether n is a call evalMemoCall answers.
func (n *FuncCall) memoCall(ctx *Context) bool {
	if n.Prefix != "" || len(n.Args) == 0 {
		return false
	}
	switch a := n.Args[0].(type) {
	case *LiteralExpr:
		return false
	case *PathExpr:
		// One step from the focus, upper-case(name) or sum(item): the next
		// call is about another node.
		if a.Start == nil && !a.Absolute && len(a.Steps) == 1 && (a.Steps[0].Postfix != nil || a.Steps[0].downward()) {
			return false
		}
	}
	if n.Local == "index-of" {
		return len(n.Args) == 2
	}
	if !memoCalls[n.Local] {
		return false
	}
	for _, a := range n.Args[1:] {
		switch a := a.(type) {
		case *LiteralExpr:
		case *SequenceExpr:
			if len(a.Items) > 0 {
				return false
			}
		case *InlineFunc: // sort($items, (), function($i) {$i/@n})
			if w := (depWalk{ctx: ctx}); !w.closed(a.Body, a.Params, false) || len(w.vars) > 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func pathExpr(e Expr) bool {
	_, is := e.(*PathExpr)
	return is
}

// pickOfTwo is max((A, B)), or min, where both parts are one integer or one double;
// otherwise done is false and arg the value of the sequence.
func (n *SequenceExpr) pickOfTwo(greater bool, ctx *Context) (arg Object, done bool, err error) {
	v, err := evalExpr(n.Items[0], ctx)
	if err != nil {
		return nil, false, err
	}
	a, ok := v.(*Atomic)
	if !ok {
		arg, err = evalSequenceFrom(n, 0, nil, v, ctx)
		return arg, false, err
	}
	if v, err = evalExpr(n.Items[1], ctx); err != nil {
		return nil, false, err
	}
	b, ok := v.(*Atomic)
	if ok && a.T == b.T && a.st == nil && b.st == nil {
		switch a.T {
		case XSinteger:
			x, small := a.intFast()
			y, small2 := b.intFast()
			if small && small2 {
				if x != y && (y > x) == greater {
					return b, true, nil
				}
				return a, true, nil
			}
		case XSdouble:
			if a.f < b.f || a.f > b.f { // (neither is NaN, nor both zeros)
				if (b.f > a.f) == greater {
					return b, true, nil
				}
				return a, true, nil
			}
		}
	}
	return ctx.ArgStack.Join([]Item{a}, v, nil), false, nil
}

func isContextItem(e Expr) bool {
	_, is := e.(*ContextItemExpr)
	return is
}

// evalMemoCall is evalFunc for a memoCall: the first argument is evaluated as
// evalFusedArg does, and where it is a long value the result is looked up
// (unconverted) before the function is called. ok is false when nothing was evaluated.
func (n *FuncCall) evalMemoCall(ctx *Context, onStack, nested bool, slot *Atomic) (v Object, ok bool, err error) {
	if !remembers(ctx) {
		return nil, false, nil
	}
	s := ctx.ArgStack
	sig := n.sig.Load()
	f := sig.form(len(n.Args))
	var arg Object
	if path, isPath := n.Args[0].(*PathExpr); isPath {
		var ns NodeSet
		inBuf := false
		if p := f.spec(0); p != nil && p.kind == akAtomic {
			if ns, arg, inBuf, err = evalPathCountedInto(path, ctx, &s.nodes, 0); err != nil {
				return nil, true, err
			}
			if arg == nil && len(ns) < callMemoMin {
				if n.plan.Load()&planJoin != 0 {
					if v, ok := n.joinSet(ns, ctx, slot); ok {
						return v, true, nil
					}
				}
				if c, ok := p.convertNodes(ns, ctx); ok {
					arg = c
				} else if len(ns) == 1 && p.stringy && plainNode(ns[0]) && ns[0].RealItem() == nil {
					arg = ns[0]
				}
			}
		} else if ns, arg, _, err = evalNodes(path, ctx); err != nil {
			return nil, true, err
		}
		if arg == nil {
			if inBuf {
				ns = detachNodes(ns)
			}
			arg = ns
		}
	} else if p := f.spec(0); p != nil && p.kind == akAtomic && isContextItem(n.Args[0]) {
		if arg, err = p.fusedSelf(n.Args[0], ctx, false); err != nil {
			return nil, true, err
		}
	} else if seq, isSeq := n.Args[0].(*SequenceExpr); isSeq && (n.Local == "min" || n.Local == "max") && s.runs != nil {
		// max((0, preceding-sibling::x/@n)): what the run knows of the path
		// stands in for its nodes.
		var all Sequence
		for _, e := range seq.Items {
			if arg, err = evalExpr(e, ctx); err != nil {
				return nil, true, err
			}
			if longID(arg).at != nil {
				if v, ok := s.runResult(n.Local, arg, "", ctx); ok {
					arg = v
				}
			}
			all = appendItems(all, arg)
		}
		arg = all
	} else if isSeq && (n.Local == "min" || n.Local == "max") && len(seq.Items) == 2 && len(n.Args) == 1 && !pathExpr(seq.Items[0]) {
		var done bool
		if arg, done, err = seq.pickOfTwo(n.Local == "max", ctx); done || err != nil {
			return arg, true, err
		}
	} else if inner, isCall := n.Args[0].(*FuncCall); isCall && nested {
		if arg, err = inner.evalToSlot(ctx, s.textSlot(len(s.buf))); err != nil {
			return nil, true, err
		}
	} else if arg, err = evalExpr(n.Args[0], ctx); err != nil {
		return nil, true, err
	}
	var m *callMemo
	again := false
	var id valueID
	if ns, isNodes := arg.(NodeSet); !isNodes || len(ns) >= callMemoMin {
		id = longID(arg)
	}
	if id.at != nil && (s.runs != nil || s.cut.kept()) {
		sep, known := "", len(n.Args) == 1
		if !known && len(n.Args) == 2 && n.Local == "string-join" {
			if lit, isLit := n.Args[1].(*LiteralExpr); isLit {
				sep, known = lit.Val.(string)
			}
		}
		if known {
			if v, ok := s.runResult(n.Local, arg, sep, ctx); ok {
				return v, true, nil
			}
		}
	}
	if id.at != nil {
		m = s.callMemoOf(n, id)
		if again = m.id == id; again && m.kept && n.Local != "index-of" {
			return m.v, true, nil
		}
		if !again {
			s.memoNodes -= m.size
			*m = callMemo{id: id, arg: arg}
		}
	}
	if len(n.Args) == 2 && n.Local == "index-of" {
		v, err = n.evalIndexOf(sig, arg, m, again, ctx)
		return v, true, err
	}
	var args []Object
	if onStack {
		args = s.push(len(n.Args))
	} else {
		args = make([]Object, len(n.Args))
	}
	args[0] = arg
	for i, a := range n.Args[1:] {
		if lit, isLit := a.(*LiteralExpr); isLit {
			args[i+1] = lit.Val
		} else if err == nil {
			args[i+1], err = evalExpr(a, ctx)
		}
	}
	if err == nil && !(f.allSkip || f.argsPass(args, n.pass.Load())) {
		args, err = checkSig(sig, nsFn, n.Local, args, ctx)
	}
	if err == nil {
		if slot == nil || !sig.str || m != nil {
			v, err = sig.fn(ctx, args)
		} else {
			v, err = sig.callToSlot(ctx, args, slot)
		}
	}
	if onStack {
		s.pop(len(n.Args))
	}
	if err == nil && again {
		s.keep(m, v)
	}
	return v, true, err
}

// loopSlot is embedded in the loops (for, some, every, !): whether what they
// give is a function of the first sequence and free variables, once decided.
type loopSlot struct{ deps atomic.Pointer[loopDeps] }

// loopDeps says what a loop reads besides the items of its first sequence.
type loopDeps struct {
	closed bool // only vars
	vars   []*VarRef
}

// maxLoopVars bounds the free variables of a loop that is remembered.
const maxLoopVars = 4

// depsOf returns the loopDeps of a loop with the given bindings and body, or
// with the steps of a simple map.
func (l *loopSlot) depsOf(ctx *Context, binds []VarBind, body Expr, steps []Expr) *loopDeps {
	if d := l.deps.Load(); d != nil {
		return d
	}
	w := depWalk{ctx: ctx}
	ok := true
	if steps != nil {
		for _, e := range steps[1:] {
			ok = ok && w.closed(e, nil, true)
		}
	} else {
		bound := []VarBind{binds[0]}
		for _, b := range binds[1:] {
			ok = ok && w.closed(b.Seq, bound, false)
			bound = append(bound, b)
		}
		ok = ok && w.closed(body, bound, false)
	}
	d := &loopDeps{closed: ok && len(w.vars) <= maxLoopVars, vars: w.vars}
	l.deps.Store(d)
	return d
}

type depWalk struct {
	ctx  *Context
	vars []*VarRef
}

// closed reports whether e reads nothing but the variables bound, those it
// adds to w.vars and, with focus, a focus of the loop's own. It is
// conservative: a function not known to be one of its arguments is not.
func (w *depWalk) closed(e Expr, bound []VarBind, focus bool) bool {
	all := func(es ...Expr) bool {
		for _, x := range es {
			if !w.closed(x, bound, focus) {
				return false
			}
		}
		return true
	}
	own := func(es []Expr) bool {
		for _, x := range es {
			if !w.closed(x, bound, true) {
				return false
			}
		}
		return true
	}
	loop := func(binds []VarBind, body Expr) bool {
		in := bound[:len(bound):len(bound)]
		for _, b := range binds {
			if !w.closed(b.Seq, in, focus) {
				return false
			}
			in = append(in, b)
		}
		return w.closed(body, in, focus)
	}
	switch v := e.(type) {
	case *LiteralExpr:
		return true
	case *ContextItemExpr:
		return focus
	case *VarRef:
		for _, b := range bound {
			if b.Prefix == v.Prefix && b.Local == v.Local {
				return true
			}
		}
		for _, o := range w.vars {
			if o.Prefix == v.Prefix && o.Local == v.Local {
				return true
			}
		}
		w.vars = append(w.vars, v)
		return true
	case *FuncCall:
		if v.Prefix != "" {
			return len(v.Args) > 0 && valueCall(v, w.ctx) && all(v.Args...)
		}
		if !focusOnlyFuncs[v.Local] {
			return false
		}
		if len(v.Args) == 0 {
			return focus || v.Local == "true" || v.Local == "false"
		}
		return all(v.Args...)
	case *PathExpr:
		if v.Start != nil {
			if !w.closed(v.Start, bound, focus) {
				return false
			}
		} else if !focus {
			return false
		}
		for _, s := range v.Steps {
			if s.Postfix != nil && !w.closed(s.Postfix, bound, true) || !own(s.Preds) || s.Test.Kind != testName && s.Test.Kind != testNode && s.Test.Kind != testText {
				return false
			}
		}
		return true
	case *FilterExpr:
		return all(v.Primary) && own(v.Preds)
	case *SimpleMapExpr:
		return all(v.Steps[0]) && own(v.Steps[1:])
	case *BinaryExpr:
		return all(v.L, v.R)
	case *UnaryExpr:
		return all(v.X)
	case *CompareExpr:
		return all(v.L, v.R)
	case *UnionExpr:
		return all(v.L, v.R)
	case *IntersectExceptExpr:
		return all(v.L, v.R)
	case *StringConcatExpr:
		return all(v.Parts...)
	case *SequenceExpr:
		return all(v.Items...)
	case *RangeExpr:
		return all(v.From, v.To)
	case *IfExpr:
		return all(v.Cond, v.Then, v.Else)
	case *ForExpr:
		return loop(v.Binds, v.Body)
	case *LetExpr:
		return loop(v.Binds, v.Body)
	case *QuantExpr:
		return loop(v.Binds, v.Satisfies)
	}
	return false
}

// loopMemo looks up what the loop e over the sequence over gave the last time;
// done says that v is its value. Otherwise m, when it is not nil, is where a
// value just computed is to be kept (keep).
func loopMemo(e Expr, d *loopDeps, over Object, ctx *Context) (v Object, m *callMemo, done bool) {
	id := longID(over)
	if id.at == nil {
		return nil, nil, false
	}
	switch over.(type) {
	case NodeSet, Sequence:
	default:
		return nil, nil, false
	}
	var vals [maxLoopVars]Object
	for i, r := range d.vars {
		var err error
		if vals[i], err = evalExpr(r, ctx); err != nil {
			return nil, nil, false // (raised, or not, by the loop)
		}
	}
	m = ctx.ArgStack.callMemoOf(e, id)
	same := m.id == id && len(m.vars) == len(d.vars)
	for i := 0; same && i < len(m.vars); i++ {
		same = sameObject(m.vars[i], vals[i])
	}
	if same {
		return m.v, m, m.kept
	}
	ctx.ArgStack.memoNodes -= m.size
	*m = callMemo{id: id, arg: over, vars: append(m.vars[:0], vals[:len(d.vars)]...)}
	return nil, nil, false
}

// sameObject reports whether a and b are certain to be the same value.
func sameObject(a, b Object) bool {
	switch x := a.(type) {
	case NodeSet:
		y, ok := b.(NodeSet)
		return ok && sameItems(x, y)
	case Sequence:
		y, ok := b.(Sequence)
		if !ok || len(x) != len(y) {
			return false
		}
		return len(x) == 0 || &x[0] == &y[0]
	case string:
		y, ok := b.(string)
		return ok && len(x) == len(y) && (len(x) < callMemoMinStr || unsafe.StringData(x) == unsafe.StringData(y)) && x == y
	case float64:
		y, ok := b.(float64)
		return ok && x == y && x != 0 // (-0 is 0)
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case *Atomic:
		y, ok := b.(*Atomic)
		return ok && x == y
	case *Map:
		y, ok := b.(*Map)
		return ok && x == y
	case *Array:
		y, ok := b.(*Array)
		return ok && x == y
	case *xmltree.Node:
		y, ok := b.(*xmltree.Node)
		return ok && x == y
	}
	return false
}

func sameItems(x, y NodeSet) bool {
	if len(x) != len(y) {
		return false
	}
	if len(x) == 0 || &x[0] == &y[0] {
		return true
	}
	return len(x) == 1 && x[0] == y[0]
}

// evalForExpr is a for expression's value.
func evalForExpr(n *ForExpr, ctx *Context) (Object, error) {
	if !remembers(ctx) {
		return evalFor(n.Binds, 0, ctx, n.Body)
	}
	if alt := n.alternative(ctx); alt != nil {
		return n.evalJoin(alt, ctx)
	}
	d := n.depsOf(ctx, n.Binds, n.Body, nil)
	if !d.closed {
		return evalFor(n.Binds, 0, ctx, n.Body)
	}
	over, err := evalExpr(n.Binds[0].Seq, ctx)
	if err != nil {
		return nil, err
	}
	return n.evalOver(d, over, ctx)
}

// evalOver is evalForExpr of a closed loop over the value of its first sequence.
func (n *ForExpr) evalOver(d *loopDeps, over Object, ctx *Context) (Object, error) {
	v, m, done := loopMemo(n, d, over, ctx)
	if done {
		return v, nil
	}
	v, err := evalForOver(n.Binds, 0, over, ctx, n.Body)
	if err == nil && m != nil {
		ctx.ArgStack.keep(m, v)
	}
	return v, err
}

// evalQuantExpr is a quantified expression's value.
func evalQuantExpr(n *QuantExpr, ctx *Context) (bool, error) {
	if !remembers(ctx) {
		return evalQuant(n.Every, n.Binds, 0, ctx, n.Satisfies)
	}
	if alt := n.alternative(ctx); alt != nil {
		if v, err := evalExpr(alt, ctx); err == nil {
			if ok, err := EffectiveBoolErr(v); err == nil {
				return ok, nil
			}
		}
		// (An error is raised, or not, by the expression as written.)
		return evalQuant(n.Every, n.Binds, 0, ctx, n.Satisfies)
	}
	d := n.depsOf(ctx, n.Binds, n.Satisfies, nil)
	if !d.closed {
		return evalQuant(n.Every, n.Binds, 0, ctx, n.Satisfies)
	}
	over, err := evalExpr(n.Binds[0].Seq, ctx)
	if err != nil {
		return false, err
	}
	v, m, done := loopMemo(n, d, over, ctx)
	if done {
		return v.(bool), nil
	}
	ok, err := evalQuantOver(n.Every, n.Binds, 0, over, ctx, n.Satisfies)
	if err == nil && m != nil {
		ctx.ArgStack.keep(m, ok)
	}
	return ok, err
}

// restOf makes set.rest or set.restV what steps select from the set, at the
// second sight; done is false when they are not there.
func (set *pickSet) restOf(steps []*Step, ctx *Context) (done bool, err error) {
	s := ctx.ArgStack
	if !set.kept {
		if !set.seen || s.memoNodes >= maxMemoNodes {
			set.seen = true
			return false, nil
		}
		rest := &PathExpr{Start: &LiteralExpr{Val: set.ns}, Steps: steps}
		rest.memo.use.Store(memoNever)
		ns, v, err := evalPathNodes(rest, ctx)
		if err != nil {
			return false, err
		}
		set.kept, set.rest, set.restV = true, ns[:len(ns):len(ns)], v
		s.memoNodes += len(ns) + itemCount(v)
		set.of.size += len(ns) + itemCount(v)
	}
	if s.held = longID(set.rest); set.restV != nil {
		s.held = longID(set.restV)
	}
	return true, nil
}

// intRange is an integer range of which ranges asked for later are parts:
// (1 to $n)[$i], $i to $n, sum(1 to $i).
type intRange struct {
	from  int64
	items Sequence // in use up to its length, with room behind
}

// A range of rangeMemoMin to rangeMemoMax integers is remembered.
const (
	rangeMemoMin = 32
	rangeMemoMax = 1 << 16
)

// rangeOf is the sequence of the n integers from lo.
func (s *ArgStack) rangeOf(lo int64, n int) Sequence {
	r := &s.ints
	size := int64(len(r.items))
	if off := lo - r.from; size > 0 && lo >= r.from && off < size {
		if off+int64(n) <= size {
			return r.items[off : off+int64(n) : off+int64(n)]
		}
		if off == 0 {
			// The same range, longer: another one step on is likely.
			if n > cap(r.items) {
				r.items = append(make(Sequence, 0, min(n+n/2, rangeMemoMax)), r.items...)
			}
			r.items = appendIntegers(r.items, lo+size, n-int(size))
			return r.items[:n:n]
		}
	}
	items := Sequence(appendIntegers(make([]Item, 0, n), lo, n))
	r.from, r.items = lo, items
	return items[:n:n]
}

// primaryMemo is the value of the filter's primary expression when that is a
// relative path a run has selected from the same node before: ($r/a/b)[$i],
// (a/b)[@id = $x] in a loop that leaves the focus alone.
func (n *FilterExpr) primaryMemo(ctx *Context) (v Object, done bool, err error) {
	use := n.prim.Load()
	if use == 0 {
		use = 1
		if p, ok := n.Primary.(*PathExpr); ok && ctx != nil && p.pathMemoUse(ctx) == memoFocus {
			use = 2
		}
		n.prim.Store(use)
	}
	if use == 1 || !remembers(ctx) || ctx.Node == nil || ctx.Node.SynthCtx() || isCarrier(ctx.Node) || ctx.CtxItem != nil && ctx.CtxItem != Item(ctx.Node) {
		return nil, false, nil
	}
	p := n.Primary.(*PathExpr)
	ns, v, done, err := ctx.ArgStack.pathMemo(p, ctx, ctx.Node, nil, 0)
	if done && err == nil && v == nil {
		v = ns
	}
	return v, done, err
}

// posIndex answers index-of for a sequence of strings (untyped values and
// xs:anyURI among them), or one of numbers: the positions of each value.
type posIndex struct {
	class byte                // 's', 'n' as oneKey's, or 0: no index
	at    map[string]Sequence // xs:integers
}

// atomKey is oneKey for an atomic value.
func atomKey(it Item) (class byte, key string, ok bool) {
	a, isAtom := it.(*Atomic)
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

func buildPosIndex(v Object) *posIndex {
	items, err := Atomize(v)
	if err != nil {
		return &posIndex{}
	}
	x := &posIndex{at: make(map[string]Sequence, len(items))}
	for i, it := range items {
		class, key, ok := atomKey(it)
		if !ok || i > 0 && class != x.class {
			return &posIndex{}
		}
		x.class = class
		x.at[key] = append(x.at[key], NewInteger(int64(i+1)))
	}
	return x
}

// evalIndexOf is index-of($seq, $search) for the first argument evaluated: a
// loop that asks for the place of one value after another in one long
// sequence is answered from an index of it, made at the second sight.
func (n *FuncCall) evalIndexOf(sig *builtinSig, seq Object, m *callMemo, again bool, ctx *Context) (Object, error) {
	search, err := evalExpr(n.Args[1], ctx)
	if err != nil {
		return nil, err
	}
	if again {
		if !m.kept {
			ctx.ArgStack.keep(m, buildPosIndex(seq))
			if m.kept {
				m.size = m.id.len
				ctx.ArgStack.memoNodes += m.size - 1
			}
		}
		if x, ok := m.v.(*posIndex); ok && x.class != 0 {
			if items, err := Atomize(search); err == nil && len(items) == 1 {
				if class, key, ok := atomKey(items[0]); ok && class == x.class {
					at := x.at[key]
					return FromItems(at[:len(at):len(at)]), nil
				}
			}
		}
	}
	if ctxCollation(ctx) == nil {
		if v, ok := indexOfString(seq, search); ok {
			return v, nil
		}
	}
	args, err := checkSig(sig, nsFn, n.Local, []Object{seq, search}, ctx)
	if err != nil {
		return nil, err
	}
	return sig.fn(ctx, args)
}

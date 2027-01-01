package xpath

import (
	"sync/atomic"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// "some $y in //item satisfies $y/@key = $x/@ref" asks each item in turn; it
// is true exactly when "//item/@key = $x/@ref" is, or, for more than one
// comparison, when "(//item)[@key = $x/@ref and @kind = 'a']" is not empty —
// forms the indexes (compare_index.go, lookup.go) answer at once. A
// quantified expression of such a shape is evaluated in that form.

// quantForm is embedded in QuantExpr: the form, once looked for.
type quantForm struct {
	form atomic.Pointer[altForm] // (of a ForExpr too)
	long atomic.Bool             // (ForExpr.evalJoin)
}

type altForm struct{ e Expr } // nil: none

// alternative returns the form of n described above, or nil.
func (n *QuantExpr) alternative(ctx *Context) Expr {
	f := n.form.Load()
	if f == nil {
		f = &altForm{e: n.joinForm(ctx)}
		n.form.Store(f)
	}
	return f.e
}

func (n *QuantExpr) joinForm(ctx *Context) Expr {
	for _, b := range n.Binds {
		if callsOut(b.Seq) {
			return nil
		}
	}
	if callsOut(n.Satisfies) {
		return nil
	}
	if last := len(n.Binds) - 1; last > 0 {
		// "some $x in A, $y in B satisfies T" is "some $x in A satisfies (some $y in B
		// satisfies T)", and so with every.
		inner := &QuantExpr{Every: n.Every, Binds: n.Binds[last:], Satisfies: n.Satisfies}
		if e := inner.joinForm(ctx); e != nil {
			return &QuantExpr{Every: n.Every, Binds: n.Binds[:last:last], Satisfies: e}
		}
		return nil
	}
	b := n.Binds[0]
	y := varName{b.Prefix, b.Local}
	outer := false // whether the form reads outerFocus
	if n.Every {
		// "every $y in S satisfies not(T)" is "not(some $y in S satisfies T)".
		if f, ok := n.Satisfies.(*FuncCall); ok && f.Prefix == "" && f.Local == "not" && len(f.Args) == 1 {
			some := &QuantExpr{Binds: n.Binds, Satisfies: f.Args[0]}
			if e := some.joinForm(ctx); e != nil {
				return newFuncCall("", "not", []Expr{e})
			}
			return nil
		}
		if c, ok := n.Satisfies.(*CompareExpr); ok && (c.Kind == compGeneral && c.Op == "!=" || c.Kind == compValue && c.Op == "ne") {
			if test := focusForm(c, y, ctx, &outer); test != nil {
				not := newFuncCall("", "not", []Expr{test})
				return withFocus(newFuncCall("", "empty", []Expr{withTest(b.Seq, not)}), outer)
			}
		}
		if v, ok := n.Satisfies.(*BinaryExpr); ok && v.Op == "or" {
			if test := focusForm(v, y, ctx, &outer); test != nil {
				return withFocus(newFuncCall("", "empty", []Expr{withTest(b.Seq, negated(test))}), outer)
			}
		}
		return nil
	}
	if c, ok := n.Satisfies.(*CompareExpr); ok && c.Kind == compGeneral {
		if l := pathFrom(c.L, y, b.Seq); l != nil && !walkVarRefs(c.R, y, nil) {
			return &CompareExpr{Kind: c.Kind, Op: c.Op, L: l, R: c.R}
		}
		if r := pathFrom(c.R, y, b.Seq); r != nil && !walkVarRefs(c.L, y, nil) {
			return &CompareExpr{Kind: c.Kind, Op: c.Op, L: c.L, R: r}
		}
	}
	if test := focusForm(n.Satisfies, y, ctx, &outer); test != nil {
		return withFocus(newFuncCall("", "exists", []Expr{withTest(b.Seq, test)}), outer)
	}
	return nil
}

// negated is not(e) for the effective boolean value of e, an "or" as the conjunction of what
// its operands are negated.
func negated(e Expr) Expr {
	switch v := e.(type) {
	case *BinaryExpr:
		if v.Op == "or" {
			return both(negated(v.L), negated(v.R))
		}
	case *FuncCall:
		if v.Prefix == "" && v.Local == "not" && len(v.Args) == 1 {
			return v.Args[0]
		}
	}
	return newFuncCall("", "not", []Expr{e})
}

// both is "l and r", beginning with a comparison a lookup can answer (comparisonPlan) where
// one of them does.
func both(l, r Expr) Expr {
	if !beginsWithLookup(l) && beginsWithLookup(r) {
		l, r = r, l
	}
	return &BinaryExpr{Op: "and", L: l, R: r}
}

func beginsWithLookup(e Expr) bool {
	for {
		b, ok := e.(*BinaryExpr)
		if !ok || b.Op != "and" {
			break
		}
		e = b.L
	}
	same := "="
	if f, ok := e.(*FuncCall); ok && f.Prefix == "" && f.Local == "not" && len(f.Args) == 1 {
		e, same = f.Args[0], "!="
	}
	c, ok := e.(*CompareExpr)
	return ok && (c.Kind == compGeneral && c.Op == same || c.Kind == compValue && valueOpToSym(c.Op) == same)
}

// joinForm of "for $y in B return if (T) then E else ()" is B[T'], T' being T with $y as its
// focus: the items E is evaluated for. Of a loop over several variables it is the loop over
// all but the last with one over the last as its body.
func (n *ForExpr) joinForm(ctx *Context) Expr {
	if p := n.placesForm(ctx); p != nil {
		return p
	}
	last := len(n.Binds) - 1
	v, ok := n.Body.(*IfExpr)
	if !ok {
		return nil
	}
	if none, isSeq := v.Else.(*SequenceExpr); !isSeq || len(none.Items) != 0 {
		return nil
	}
	b := n.Binds[last]
	outer := false
	if callsOut(b.Seq) || callsOut(v.Cond) {
		return nil
	}
	test := focusForm(v.Cond, varName{b.Prefix, b.Local}, ctx, &outer)
	if test == nil {
		return nil
	}
	if last > 0 {
		return &ForExpr{Binds: n.Binds[:last:last], Body: &ForExpr{Binds: n.Binds[last:], Body: n.Body}}
	}
	return withFocus(withTest(b.Seq, test), outer)
}

// evalJoin is n in its other form e. A loop over few items is evaluated as it is written, until
// one was longer: the form pays where it is asked again.
func (n *ForExpr) evalJoin(e Expr, ctx *Context) (Object, error) {
	if p, ok := e.(*placesOf); ok {
		if v, ok := p.find(ctx); ok {
			return v, nil
		}
		return evalFor(n.Binds, 0, ctx, n.Body)
	}
	if len(n.Binds) > 1 {
		f := e.(*ForExpr)
		return evalFor(f.Binds, 0, ctx, f.Body)
	}
	if n.long.Load() {
		if v, err := evalExpr(e, ctx); err == nil {
			// (An error of the body is that of the loop: evaluated again, a recursion
			// would take twice as long at each of its levels.)
			return evalForOver(n.Binds, 0, v, ctx, n.Body.(*IfExpr).Then)
		}
	}
	over, err := evalExpr(n.Binds[0].Seq, ctx)
	if err != nil {
		return nil, err
	}
	if itemCount(over) >= callMemoMin && !n.long.Load() {
		n.long.Store(true)
	}
	return evalForOver(n.Binds, 0, over, ctx, n.Body)
}

func (n *ForExpr) alternative(ctx *Context) Expr {
	f := n.form.Load()
	if f == nil {
		f = &altForm{e: n.joinForm(ctx)}
		n.form.Store(f)
	}
	return f.e
}

// callsOut reports whether e may call a function of the host or a function item. What does is
// not evaluated in another form that is given up on an error: the call would be made twice,
// with its messages, and in a recursion twice at each level.
func callsOut(e Expr) bool {
	return walkExprs(e, func(x Expr) bool {
		c, ok := x.(*FuncCall)
		if !ok {
			return false
		}
		switch c.Local {
		case "apply", "for-each", "for-each-pair", "filter", "fold-left", "fold-right", "sort", "find", "transform", "load-xquery-module":
			return true
		}
		_, known := nsForKnownPrefix(c.Prefix)
		return !known
	})
}

// filterForm of "function($y) { T }" is "$seq[T']", T' being T with $y as its focus, for a T
// that gives one boolean whatever it reads (filterOver).
func (n *InlineFunc) filterForm(ctx *Context) Expr {
	if len(n.Params) != 1 || n.ParamTypes != nil && n.ParamTypes[0] != nil || n.RetType != nil || !givesBoolean(n.Body) {
		return nil
	}
	outer := false
	test := focusForm(n.Body, varName{n.Params[0].Prefix, n.Params[0].Local}, ctx, &outer)
	if test == nil || outer || callsOut(n.Body) { // (a function body has no focus: the error is its own)
		return nil
	}
	return &FilterExpr{Primary: &VarRef{Local: filteredSeq}, Preds: []Expr{test}}
}

const filteredSeq = "\x01seq"

// givesBoolean reports whether e, evaluated without an error, is one xs:boolean.
func givesBoolean(e Expr) bool {
	switch v := e.(type) {
	case *CompareExpr:
		return v.Kind == compGeneral
	case *BinaryExpr:
		return v.Op == "and" || v.Op == "or"
	case *FuncCall:
		return v.Prefix == "" && yesNo(v)
	}
	return false
}

// filterOver is fn:filter(in, f) in the form of a predicate, which the indexes answer; ok is
// false where it has none, or fails: then f is called for each item, and the error is its own.
func (f *inlineFunc) filterOver(in Object) (out Object, ok bool) {
	c := f.ctx
	if f.def.nesting > 0 && f.calls.nesting+int(f.def.nesting) > maxNesting || c.BC10 || c.ArgStack == nil || disableLazy {
		return nil, false
	}
	form := f.def.form.Load()
	if form == nil {
		form = &altForm{e: f.def.filterForm(c)}
		f.def.form.Store(form)
	}
	if form.e == nil {
		return nil, false
	}
	inner := new(Context)
	inner.copyOf(c)
	inner.captured = false
	inner.Node, inner.CtxItem, inner.Pos, inner.Size, inner.NoFocus, inner.HostAbsent = nil, nil, 0, 0, true, true
	inner.calls = f.calls
	inner.locals = &localScope{parent: c.locals, key: varKey(c, "", filteredSeq), val: in}
	out, err := evalExpr(form.e, inner)
	return out, err == nil
}

// withTest is seq[test], test being boolean and reading no position: a
// path's last step takes it in (not a step that Step.Fuse holds a copy of).
func withTest(seq, test Expr) Expr {
	if p, ok := seq.(*PathExpr); ok && len(p.Steps) > 0 {
		last := len(p.Steps) - 1
		if s := p.Steps[last]; s.Postfix == nil && s.Fuse == nil && (last == 0 || p.Steps[last-1].Fuse == nil) {
			steps := append(make([]*Step, 0, last+1), p.Steps[:last]...)
			preds := append(append(make([]Expr, 0, len(s.Preds)+1), s.Preds...), test)
			steps = append(steps, &Step{Axis: s.Axis, AxisExplicit: s.AxisExplicit, Test: s.Test, Preds: preds})
			return &PathExpr{Start: p.Start, Absolute: p.Absolute, Steps: steps}
		}
	}
	return &FilterExpr{Primary: seq, Preds: []Expr{test}}
}

// WithTest is sel[test], for a test that is no position; nil for any other.
func WithTest(sel, test *Parsed) *Parsed {
	if !yesNo(test.root) || exprPosUse(test.root) != 0 || callsOut(sel.root) || callsOut(test.root) {
		return nil
	}
	return &Parsed{root: withTest(sel.root, test.root), text: sel.text, nesting: sel.nesting + test.nesting + 1}
}

// WithEither is sel with a predicate that holds wherever one of tests does, for tests that
// begin with a comparison a lookup can answer: "sel[A or C]" for the tests "A and B" and C.
// nil for any others.
func WithEither(sel *Parsed, tests []*Parsed) *Parsed {
	if len(tests) == 0 || len(tests) > maxAnyOf || callsOut(sel.root) {
		return nil
	}
	var either Expr
	nesting := sel.nesting + 1
	for _, t := range tests {
		e := t.root
		for {
			b, ok := e.(*BinaryExpr)
			if !ok || b.Op != "and" {
				break
			}
			e = b.L
		}
		if !beginsWithLookup(e) || exprPosUse(e) != 0 || callsOut(e) {
			return nil
		}
		if nesting += t.nesting; either == nil {
			either = e
		} else {
			either = &BinaryExpr{Op: "or", L: either, R: e}
		}
	}
	return &Parsed{root: withTest(sel.root, either), text: sel.text, nesting: nesting + maxAnyOf}
}

// pathFrom is e, the variable y or a path from it, with seq in place of y;
// nil when e is anything else.
func pathFrom(e Expr, y varName, seq Expr) Expr {
	switch v := e.(type) {
	case *VarRef:
		if v.Prefix == y.prefix && v.Local == y.local {
			return seq
		}
	case *PathExpr:
		s, isVar := v.Start.(*VarRef)
		if !isVar || s.Prefix != y.prefix || s.Local != y.local || !stepsWithout(v.Steps, y) {
			return nil
		}
		switch p := seq.(type) {
		case *VarRef:
			return &PathExpr{Start: p, Steps: v.Steps}
		case *PathExpr:
			for _, st := range p.Steps {
				if st.Postfix != nil {
					return nil
				}
			}
			steps := append(append(make([]*Step, 0, len(p.Steps)+len(v.Steps)), p.Steps...), v.Steps...)
			return &PathExpr{Start: p.Start, Absolute: p.Absolute, Steps: steps}
		}
	}
	return nil
}

// stepsWithout reports whether the steps select nodes and do not mention y.
func stepsWithout(steps []*Step, y varName) bool {
	for _, st := range steps {
		if st.Postfix != nil {
			return false
		}
		for _, p := range st.Preds {
			if walkVarRefs(p, y, nil) {
				return false
			}
		}
	}
	return true
}

// outerFocus is the variable that stands for the context item of a quantified expression in
// the predicate made of its test: the name is none an expression can have.
const outerFocus = "\x01focus"

func withFocus(e Expr, outer bool) Expr {
	if !outer {
		return e
	}
	return &LetExpr{Binds: []VarBind{{Local: outerFocus, Seq: &ContextItemExpr{}}}, Body: e}
}

// focusForm is the test e of y as a predicate of y's node: y is the focus and
// nothing else reads one (outer: it reads outerFocus). It is nil for a test that is not made of
// comparisons, calls with a boolean result, and, or, and paths.
func focusForm(e Expr, y varName, ctx *Context, outer *bool) Expr {
	switch v := e.(type) {
	case *CompareExpr:
		l, r := focusOperand(v.L, y, ctx, outer), focusOperand(v.R, y, ctx, outer)
		if l == nil || r == nil {
			return nil
		}
		return &CompareExpr{Kind: v.Kind, Op: v.Op, L: l, R: r, genID: v.genID}
	case *BinaryExpr:
		if v.Op != "and" && v.Op != "or" {
			return nil
		}
		l, r := focusForm(v.L, y, ctx, outer), focusForm(v.R, y, ctx, outer)
		if l == nil || r == nil {
			return nil
		}
		if v.Op == "and" {
			return both(l, r)
		}
		return &BinaryExpr{Op: v.Op, L: l, R: r}
	case *FuncCall:
		if v.Prefix == "" && v.Local == "not" && len(v.Args) == 1 {
			if arg := focusForm(v.Args[0], y, ctx, outer); arg != nil {
				return newFuncCall("", "not", []Expr{arg})
			}
			return nil
		}
		if yesNo(v) {
			return focusOperand(v, y, ctx, outer)
		}
	case *PathExpr:
		if yesNo(v) {
			return focusOperand(v, y, ctx, outer)
		}
	}
	return nil
}

func focusOperand(e Expr, y varName, ctx *Context, outer *bool) Expr {
	if p, ok := e.(*PathExpr); ok {
		if s, isVar := p.Start.(*VarRef); isVar && s.Prefix == y.prefix && s.Local == y.local {
			if !stepsWithout(p.Steps, y) {
				return nil
			}
			return &PathExpr{Steps: p.Steps}
		}
	}
	if !walkVarRefs(e, y, nil) && focusFree(e, ctx) {
		return e
	}
	switch v := e.(type) {
	case *VarRef: // (y)
		return &ContextItemExpr{}
	case *LookupExpr: // $y?key
		if b, ok := v.Base.(*VarRef); ok && !v.Wild && b.Prefix == y.prefix && b.Local == y.local {
			if _, ok := v.Key.(*LiteralExpr); ok {
				return &LookupExpr{Base: &ContextItemExpr{}, Key: v.Key}
			}
		}
	case *ContextItemExpr:
		*outer = true
		return &VarRef{Local: outerFocus}
	case *PathExpr:
		if v.Start == nil && !v.Absolute && stepsWithout(v.Steps, y) {
			if p := (&PathExpr{Start: &VarRef{Local: outerFocus}, Steps: v.Steps}); focusFree(p, ctx) {
				*outer = true
				return p
			}
		}
	case *FuncCall:
		if v.Prefix != "" || !focusOnlyFuncs[v.Local] || len(v.Args) == 0 {
			return nil
		}
		args := make([]Expr, len(v.Args))
		for i, a := range v.Args {
			if args[i] = focusOperand(a, y, ctx, outer); args[i] == nil {
				return nil
			}
		}
		return newFuncCall("", v.Local, args)
	}
	return nil
}

// textMemo is the string value of the last large element or document asked
// for again: string(/), contains(string(..), $x) in a loop.
type textMemo struct {
	of   *xmltree.Node // text is its value
	text string
	seen [4]*xmltree.Node // asked for last
	next int
}

// textOf is n.StringValue(), longText(n) being true; the string is
// kept at the second sight, when it is long.
func (s *ArgStack) textOf(n *xmltree.Node) string {
	if s == nil || disableLazy || s.treesReused {
		return n.StringValue()
	}
	m := &s.lastText
	if m.of == n {
		return m.text
	}
	v := n.StringValue()
	for _, o := range m.seen {
		if o == n {
			if len(v) >= callMemoMinStr && !unfinishedTree(n) {
				m.of, m.text = n, v
			}
			return v
		}
	}
	m.seen[m.next] = n
	m.next = (m.next + 1) % len(m.seen)
	return v
}

// longText reports whether n is a node textOf may keep the value of.
func longText(n *xmltree.Node) bool {
	return len(n.Children) > 0 && (len(n.Children) > 1 || n.Children[0].Kind == xmltree.KindElement) && plainNode(n) && n.RealItem() == nil
}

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
type quantForm struct{ form atomic.Pointer[altForm] }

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
	if len(n.Binds) != 1 {
		return nil
	}
	b := n.Binds[0]
	y := varName{b.Prefix, b.Local}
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
			if test := focusForm(c, y, ctx); test != nil {
				not := newFuncCall("", "not", []Expr{test})
				return newFuncCall("", "empty", []Expr{withTest(b.Seq, not)})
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
	if test := focusForm(n.Satisfies, y, ctx); test != nil {
		return newFuncCall("", "exists", []Expr{withTest(b.Seq, test)})
	}
	return nil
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

// focusForm is the test e of y as a predicate of y's node: y is the focus and
// nothing else reads one. It is nil for a test that is not made of
// comparisons, and, or, and paths.
func focusForm(e Expr, y varName, ctx *Context) Expr {
	switch v := e.(type) {
	case *CompareExpr:
		if v.Kind == compNode {
			return nil
		}
		l, r := focusOperand(v.L, y, ctx), focusOperand(v.R, y, ctx)
		if l == nil || r == nil {
			return nil
		}
		return &CompareExpr{Kind: v.Kind, Op: v.Op, L: l, R: r}
	case *BinaryExpr:
		if v.Op != "and" && v.Op != "or" {
			return nil
		}
		l, r := focusForm(v.L, y, ctx), focusForm(v.R, y, ctx)
		if l == nil || r == nil {
			return nil
		}
		return &BinaryExpr{Op: v.Op, L: l, R: r}
	}
	return nil
}

func focusOperand(e Expr, y varName, ctx *Context) Expr {
	if p, ok := e.(*PathExpr); ok {
		if s, isVar := p.Start.(*VarRef); isVar && s.Prefix == y.prefix && s.Local == y.local {
			if !stepsWithout(p.Steps, y) {
				return nil
			}
			return &PathExpr{Steps: p.Steps}
		}
	}
	if walkVarRefs(e, y, nil) || !focusFree(e, ctx) {
		return nil
	}
	return e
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

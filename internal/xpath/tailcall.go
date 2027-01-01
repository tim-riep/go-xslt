package xpath

// Calls in tail position: the value of
//
//	if (empty($l)) then $sum else f:sum(tail($l), $sum + head($l))
//
// is, where the else branch is taken, that of the call, and nothing is left to
// do after it. A host that evaluates the call's arguments, leaves the function
// and enters it anew with them needs no deeper stack for the thousandth call
// than for the first.

// MarkTailCalls marks the calls in tail position for which is reports true
// and returns whether there are any. It must be called before the first
// evaluation.
func (p *Parsed) MarkTailCalls(is func(prefix, local string, arity int) bool) bool {
	var mark func(e Expr) bool
	mark = func(e Expr) bool {
		switch n := e.(type) {
		case *IfExpr:
			l, r := mark(n.Then), mark(n.Else)
			return l || r
		case *LetExpr:
			return mark(n.Body)
		case *FuncCall:
			n.tail = n.Prefix != "" && n.Holes == 0 && is(n.Prefix, n.Local, len(n.Args))
			return n.tail
		}
		return false
	}
	return mark(p.root)
}

// EvalTail is Eval, except that a marked call (MarkTailCalls) the evaluation
// comes to is not made: its arguments, which are never nil then, are appended
// to args and returned in place of the value.
func (p *Parsed) EvalTail(ctx *Context, args []Object) (v Object, call []Object, err error) {
	if err := p.checkPrefixedVarRefs(ctx); err != nil {
		return nil, nil, err
	}
	for e := p.root; ; {
		switch n := e.(type) {
		case *IfExpr:
			yes, err := evalBool(n.Cond, ctx)
			if err != nil {
				return nil, nil, err
			}
			if e = n.Else; yes {
				e = n.Then
			}
			continue
		case *LetExpr:
			for _, b := range n.Binds {
				v, err := evalExpr(b.Seq, ctx)
				if err != nil {
					return nil, nil, err
				}
				ctx = withLocal(ctx, varKey(ctx, b.Prefix, b.Local), v)
			}
			e = n.Body
			continue
		case *FuncCall:
			if n.tail {
				if args == nil {
					args = make([]Object, 0, max(1, len(n.Args)))
				}
				for _, a := range n.Args {
					v, err := evalExpr(a, ctx)
					if err != nil {
						return nil, nil, err
					}
					args = append(args, v)
				}
				return nil, args, nil
			}
		}
		v, err = evalExpr(e, ctx)
		return v, nil, err
	}
}

// SelectsFirst reports whether p is a path that ends in the first node of its
// last step, like following-sibling::*[1]: made to select one node, or none.
func (p *Parsed) SelectsFirst() bool {
	path, ok := p.root.(*PathExpr)
	if !ok || len(path.Steps) == 0 {
		return false
	}
	st := path.Steps[len(path.Steps)-1]
	if len(st.Preds) == 0 {
		return false
	}
	lit, ok := st.Preds[len(st.Preds)-1].(*LiteralExpr)
	if !ok {
		return false
	}
	n, ok := asPositionalInt(lit.Val)
	return ok && n == 1
}

// OnlyCalls reports whether every item of p's value is one of the result of a call for
// which is reports true, each once: a call, or a for, let, if, "!" or sequence of such.
func (p *Parsed) OnlyCalls(is func(prefix, local string, arity int) bool) bool {
	var only func(e Expr) bool
	only = func(e Expr) bool {
		switch n := e.(type) {
		case *FuncCall:
			return n.Prefix != "" && n.Holes == 0 && is(n.Prefix, n.Local, len(n.Args))
		case *IfExpr:
			return only(n.Then) && only(n.Else)
		case *LetExpr:
			return only(n.Body)
		case *ForExpr:
			return only(n.Body)
		case *SimpleMapExpr:
			return only(n.Steps[len(n.Steps)-1])
		case *SequenceExpr:
			for _, x := range n.Items {
				if !only(x) {
					return false
				}
			}
			return true
		}
		return false
	}
	return only(p.root)
}

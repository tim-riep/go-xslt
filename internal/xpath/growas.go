package xpath

// A loop that lengthens a list declared as="xs:string*" with a node each time
// round, <xsl:with-param name="seen" select="$seen, @id"/>, had all of the list
// copied and converted again on every turn: the new value holds a node, so it is not
// the list with something of its type behind it. The host says beforehand what the value is
// going to be converted to, and the items that are added are converted before they are
// put behind the list (growBufs).

// growAs is that request, for the expression evaluated next.
type growAs struct {
	seq *SequenceExpr
	st  *SeqType
	m   *MatchMemo
	ctx *Context // the type is matched in
}

// IsSequence reports whether p is a list of expressions, (a, b).
func (p *Parsed) IsSequence() bool {
	_, ok := p.root.(*SequenceExpr)
	return ok
}

// GrowAs asks for the value of p, evaluated next, converted to st where p is a sequence of
// a variable known (m) to match st, and more. It is a hint: whatever the answer is, the
// value is converted as if nothing had been asked for. The answer says whether a hint was
// left (which GrowAs(nil, …) takes back).
func (s *ArgStack) GrowAs(p *Parsed, st *SeqType, m *MatchMemo, ctx func() *Context) bool {
	if p == nil {
		s.grow = growAs{}
		return false
	}
	n, ok := p.root.(*SequenceExpr)
	if !ok || len(m.seq) == 0 || st.Empty || st.Occur != '*' && st.Occur != '+' || disableLazy {
		return false
	}
	if _, first := n.Items[0].(*VarRef); !first {
		if _, last := n.Items[len(n.Items)-1].(*VarRef); !last {
			return false
		}
	}
	s.grow = growAs{seq: n, st: st, m: m, ctx: ctx()}
	return true
}

// evalGrown evaluates n for the request g; ok is false when it is not the list and more.
func evalGrown(n *SequenceExpr, g growAs, ctx *Context) (v Object, ok bool, err error) {
	at := 0
	if _, first := n.Items[0].(*VarRef); !first {
		at = len(n.Items) - 1
	}
	list, err := evalExpr(n.Items[at], ctx)
	if err != nil {
		return nil, false, nil // (met again)
	}
	long, isSeq := list.(Sequence)
	if !isSeq || !g.m.Holds(g.st, long) {
		return nil, false, nil
	}
	var added []Item
	for i, it := range n.Items {
		if i != at {
			v, err := evalExpr(it, ctx)
			if err != nil {
				return nil, true, err
			}
			added = appendItems(added, v)
		}
	}
	if len(added) > 0 {
		if cv, _, fits := CoerceToSeqTypeSame(g.st, FromItems(added), g.ctx); fits {
			added = Items(cv)
		}
	}
	if at == 0 {
		return ctx.ArgStack.Join(nil, long, added), true, nil
	}
	return ctx.ArgStack.Join(added, long, nil), true, nil
}

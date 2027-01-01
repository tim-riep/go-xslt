package xpath

import "github.com/tim-riep/go-xslt/internal/xmltree"

// string-join((string(@a), upper-case(@b), f:x(.)), '|') and
// string-join(for $t in tokenize(@l, ',') return lower-case($t), '+') build a
// sequence whose items are read once, for their strings. planJoin marks such a
// call: the parts are evaluated one after the other as written, and only their
// strings are kept, on a stack of the ArgStack (parts), until they are joined.

// joinCall reports whether n is a call that evalJoin answers: string-join of a
// sequence, a loop or a condition written as the argument, with a literal
// separator or none.
func (n *FuncCall) joinCall() bool {
	if n.Prefix != "" || n.Local != "string-join" || n.Holes != 0 || len(n.Args) == 0 || len(n.Args) > 2 {
		return false
	}
	if len(n.Args) == 2 {
		lit, isLit := n.Args[1].(*LiteralExpr)
		if !isLit {
			return false
		}
		if _, isStr := lit.Val.(string); !isStr {
			return false
		}
	}
	switch a := n.Args[0].(type) {
	case *SequenceExpr, *ForExpr, *IfExpr, *PathExpr:
		return true
	case *SimpleMapExpr:
		return len(a.Steps) == 2
	}
	return false
}

// separator is the literal separator of a joinCall.
func (n *FuncCall) separator() string {
	if len(n.Args) == 1 {
		return ""
	}
	return n.Args[1].(*LiteralExpr).Val.(string)
}

// joinSet answers a joinCall of a path whose nodes are ns, if they are plain.
func (n *FuncCall) joinSet(ns NodeSet, ctx *Context, slot *Atomic) (Object, bool) {
	for _, nd := range ns {
		if !plainNode(nd) {
			return nil, false
		}
	}
	return textInto(ctx, joinNodeStrings(ns, n.separator()), slot), true
}

// textInto is strResult for a call that was not made through callToSlot.
func textInto(ctx *Context, t string, slot *Atomic) Object {
	s := ctx.ArgStack
	s.out = slot
	v := strResult(ctx, t)
	s.out = nil
	return v
}

// maxKeptParts bounds the stack of parts that is kept.
const maxKeptParts = 1 << 10

// evalJoin is evalFunc for a joinCall.
func (n *FuncCall) evalJoin(ctx *Context, slot *Atomic) (Object, error) {
	s := ctx.ArgStack
	base := len(s.parts)
	err := s.joinPart(n.Args[0], ctx)
	parts := s.parts[base:]
	joined := ""
	if err == nil {
		if len(parts) == 1 {
			joined = parts[0]
		} else {
			total := 0
			for _, p := range parts {
				total += len(p)
			}
			joined = joinParts(parts, total, n.separator())
		}
	}
	clear(parts)
	if s.parts = s.parts[:base]; base == 0 && cap(s.parts) > maxKeptParts {
		s.parts = nil
	}
	if err != nil {
		return nil, err
	}
	return textInto(ctx, joined, slot), nil
}

// joinPart adds the strings of the items of e.
func (s *ArgStack) joinPart(e Expr, ctx *Context) error {
	switch e := e.(type) {
	case *SequenceExpr:
		for _, part := range e.Items {
			if err := s.joinPart(part, ctx); err != nil {
				return err
			}
		}
		return nil
	case *IfExpr:
		yes, err := evalBool(e.Cond, ctx)
		if err != nil {
			return err
		}
		if yes {
			return s.joinPart(e.Then, ctx)
		}
		return s.joinPart(e.Else, ctx)
	case *ForExpr:
		return s.joinFor(e, ctx)
	case *SimpleMapExpr:
		if len(e.Steps) == 2 {
			return s.joinMap(e, ctx)
		}
	case *PathExpr:
		ns, v, err := evalPart(e, ctx)
		if err != nil {
			return err
		}
		if v == nil {
			return s.joinTexts(ns)
		}
		return s.joinValue(v)
	case *FuncCall:
		if e.Prefix == "" && e.Holes == 0 && strFuncs[e.Local] {
			// (The slot is read before anything is evaluated again.)
			v, err := e.evalToSlot(ctx, s.textSlot(len(s.buf)))
			if err != nil {
				return err
			}
			return s.joinValue(v)
		}
	}
	v, err := evalExpr(e, ctx)
	if err != nil {
		return err
	}
	return s.joinValue(v)
}

// joinValue adds the strings of the items of v, which is atomized as fn:string-join
// atomizes its argument.
func (s *ArgStack) joinValue(v Object) error {
	switch v := v.(type) {
	case string:
		s.parts = append(s.parts, v)
		return nil
	case *Atomic:
		if v != nil {
			s.parts = append(s.parts, v.Lexical())
			return nil
		}
	case *xmltree.Node:
		if plainNode(v) {
			s.parts = append(s.parts, v.StringValue())
			return nil
		}
	case NodeSet:
		return s.joinTexts(v)
	case Sequence:
		from := len(s.parts)
		for _, it := range v {
			switch it := it.(type) {
			case *Atomic:
				s.parts = append(s.parts, it.Lexical())
				continue
			case string:
				s.parts = append(s.parts, it)
				continue
			}
			s.parts = s.parts[:from]
			break
		}
		if len(s.parts) == from+len(v) {
			return nil
		}
	}
	items, err := Atomize(v)
	if err != nil {
		return err
	}
	for _, it := range items {
		s.parts = append(s.parts, itemString(it))
	}
	return nil
}

func (s *ArgStack) joinTexts(ns NodeSet) error {
	for _, n := range ns {
		if !plainNode(n) {
			items, err := Atomize(ns)
			if err != nil {
				return err
			}
			for _, it := range items {
				s.parts = append(s.parts, itemString(it))
			}
			return nil
		}
	}
	for _, n := range ns {
		s.parts = append(s.parts, n.StringValue())
	}
	return nil
}

// joinFor is joinPart of a for expression. A loop whose value a memo keeps is
// evaluated as a value.
func (s *ArgStack) joinFor(n *ForExpr, ctx *Context) error {
	over, err := evalExpr(n.Binds[0].Seq, ctx)
	if err != nil {
		return err
	}
	if longID(over).at != nil && remembers(ctx) {
		if d := n.depsOf(ctx, n.Binds, n.Body, nil); d.closed {
			v, err := n.evalOver(d, over, ctx)
			if err != nil {
				return err
			}
			return s.joinValue(v)
		}
	}
	return s.joinForOver(n.Binds, 0, over, ctx, n.Body)
}

// joinForOver is evalForOver, whose comments apply.
func (s *ArgStack) joinForOver(binds []VarBind, i int, over Object, ctx *Context, body Expr) error {
	key := varKey(ctx, binds[i].Prefix, binds[i].Local)
	n := itemCount(over)
	if n >= callMemoMin {
		s.loopNode = ctx.Node
	}
	var sub *Context
	var ls *localScope
	var gen uint32
	for idx := 0; idx < n; idx++ {
		it := itemAt(over, idx)
		if err := ctx.poll(); err != nil {
			return err
		}
		if sub == nil || sub.captured {
			sub = scratchCtx(ctx)
		}
		sub.copyOf(ctx)
		sub.captured = false
		if ls == nil || s.captures != gen {
			ls = s.takeScope()
			ls.parent, ls.key = ctx.locals, key
		}
		ls.val = singleItem(it)
		sub.locals = ls
		gen = s.captures
		if i+1 == len(binds) {
			if err := s.joinPart(body, sub); err != nil {
				return err
			}
			continue
		}
		next, err := evalExpr(binds[i+1].Seq, sub)
		if err == nil {
			err = s.joinForOver(binds, i+1, next, sub, body)
		}
		if err != nil {
			return err
		}
	}
	if sub != nil {
		s.giveBinding(sub, ls, gen)
	}
	return nil
}

// joinMap is joinPart of E1 ! E2 (evalSimpleMap).
func (s *ArgStack) joinMap(n *SimpleMapExpr, ctx *Context) error {
	in, err := evalExpr(n.Steps[0], ctx)
	if err != nil {
		return err
	}
	if longID(in).at != nil && remembers(ctx) {
		if d := n.depsOf(ctx, nil, nil, n.Steps); d.closed {
			v, err := evalSimpleMapOver(n, in, ctx)
			if err != nil {
				return err
			}
			return s.joinValue(v)
		}
	}
	size := itemCount(in)
	sub := scratchCtx(ctx)
	fresh := true
	for i := 0; i < size; i++ {
		it := itemAt(in, i)
		if err := ctx.poll(); err != nil {
			return err
		}
		if sub.captured {
			sub, fresh = scratchCtx(ctx), true
		}
		sub.mapFocus(ctx, it, i+1, size, fresh)
		fresh = false
		if err := s.joinPart(n.Steps[1], sub); err != nil {
			return err
		}
	}
	s.giveCtx(sub)
	return nil
}

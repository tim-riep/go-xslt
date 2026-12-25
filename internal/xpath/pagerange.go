package xpath

import "sort"

// $rows[(position() - 1) idiv 10 = $page]: the left side grows with the
// position, so the items whose value compares equal, less or greater are one
// range, found by halving instead of by evaluating every item.

// pageOp is one operation on the position, with an integer beside it.
type pageOp struct {
	op byte // + - * i (idiv)
	by int64
}

// maxPageArith bounds the integers taking part: no operation overflows.
const maxPageArith = 1 << 31

// pageRange returns the positions of 1 to n (1-based, lo > hi for none) that
// comparison c selects, when one side is such an expression of position() and
// the other an integer that does not read the focus.
func pageRange(c *CompareExpr, ctx *Context, n int) (lo, hi int, ok bool) {
	if c.Kind == compNode || c.genID || n > maxPageArith || ctx.BC10 {
		return 0, 0, false
	}
	l, r, op := c.L, c.R, c.Op
	if !readsPosition(l) {
		l, r = r, l
		switch op {
		case "<", "lt":
			op = ">"
		case "<=", "le":
			op = ">="
		case ">", "gt":
			op = "<"
		case ">=", "ge":
			op = "<="
		}
		if !readsPosition(l) {
			return 0, 0, false
		}
	}
	if !focusFree(r, ctx) {
		return 0, 0, false
	}
	switch op {
	case "=", "eq", "<", "lt", "<=", "le", ">", "gt", ">=", "ge":
	default:
		return 0, 0, false
	}
	var few [4]pageOp
	ops, ok := pageOps(l, ctx, few[:0])
	if !ok {
		return 0, 0, false
	}
	want, ok := pageInt(r, ctx)
	if !ok {
		return 0, 0, false
	}
	at := func(pos int) (int64, bool) {
		v := int64(pos)
		for _, o := range ops {
			switch o.op {
			case '+':
				v += o.by
			case '-':
				v -= o.by
			case '*':
				v *= o.by
			case 'i':
				v /= o.by // truncating, as idiv does
			}
			if v > maxPageArith || v < -maxPageArith {
				return 0, false
			}
		}
		return v, true
	}
	if _, ok := at(1); !ok {
		return 0, 0, false
	}
	if _, ok := at(n); !ok { // (and so for every position between)
		return 0, 0, false
	}
	// first is the first position whose value is at least v.
	first := func(v int64) int {
		return 1 + sort.Search(n, func(i int) bool { x, _ := at(i + 1); return x >= v })
	}
	lo, hi = 1, n
	switch op {
	case "=", "eq":
		lo, hi = first(want), first(want+1)-1
	case "<", "lt":
		hi = first(want) - 1
	case "<=", "le":
		hi = first(want+1) - 1
	case ">", "gt":
		lo = first(want + 1)
	default:
		lo = first(want)
	}
	return lo, hi, true
}

// readsPosition reports whether e is an expression pageOps may take apart.
func readsPosition(e Expr) bool {
	for {
		b, ok := e.(*BinaryExpr)
		if !ok {
			return isPlainCall(e, "position")
		}
		if isPlainCall(b.R, "position") {
			return b.Op == "+" || b.Op == "*"
		}
		e = b.L
	}
}

// pageOps lists the operations of e, the innermost first; ok is false when
// one is another than adding or subtracting an integer, multiplying by or
// dividing (idiv) by a positive one.
func pageOps(e Expr, ctx *Context, ops []pageOp) (_ []pageOp, ok bool) {
	if isPlainCall(e, "position") {
		return ops, true
	}
	b, isBinary := e.(*BinaryExpr)
	if !isBinary {
		return nil, false
	}
	l, r := b.L, b.R
	if isPlainCall(r, "position") {
		if b.Op != "+" && b.Op != "*" {
			return nil, false
		}
		l, r = r, l
	}
	if ops, ok = pageOps(l, ctx, ops); !ok || !focusFree(r, ctx) {
		return nil, false
	}
	v, ok := pageInt(r, ctx)
	if !ok {
		return nil, false
	}
	switch b.Op {
	case "+":
		return append(ops, pageOp{'+', v}), true
	case "-":
		return append(ops, pageOp{'-', v}), true
	case "*":
		return append(ops, pageOp{'*', v}), v > 0
	case "idiv":
		return append(ops, pageOp{'i', v}), v > 0
	}
	return nil, false
}

// pageInt is e's value when that is one xs:integer of moderate size.
func pageInt(e Expr, ctx *Context) (int64, bool) {
	v, err := evalExpr(e, ctx)
	if err != nil || itemCount(v) != 1 {
		return 0, false
	}
	a, isAtom := itemAt(v, 0).(*Atomic)
	if !isAtom || !isIntegerType(a.T) {
		return 0, false
	}
	i, ok := a.intFast()
	return i, ok && i <= maxPageArith && i >= -maxPageArith
}

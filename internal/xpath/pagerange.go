package xpath

import (
	"slices"
	"sort"
)

// $rows[(position() - 1) idiv 10 = $page]: the left side grows with the
// position, so the items whose value compares equal, less or greater are one
// range, found by halving instead of by evaluating every item.

// pageOp is one operation on the position, with an integer beside it.
type pageOp struct {
	op byte // + - * i (idiv)
	by int64
}

// maxPageArith bounds the integers taking part: no operation overflows.
const maxPageArith = 1<<31 - 1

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

// places are the positions a predicate selects that are not one range:
// those of list, or count of them from first on, step apart.
type places struct {
	list               []int
	first, step, count int
}

func (p *places) at(i int) int {
	if p.list != nil {
		return p.list[i]
	}
	return p.first + i*p.step
}

// span is the part of the places that the next predicate wants (wantedOf):
// their indexes from lo up to hi.
func (p *places) span(want int) (lo, hi int) {
	switch {
	case want > 0:
		return 0, min(want, p.count)
	case want < 0:
		return max(0, p.count-1), p.count
	}
	return 0, p.count
}

// pagePlaces returns the positions of 1 to n that position() = $set or
// position() mod $k = $i selects, where the integers do not read the focus.
func pagePlaces(c *CompareExpr, ctx *Context, n int) (p places, ok bool) {
	if c.Kind != compGeneral && c.Kind != compValue || c.Op != "=" && c.Op != "eq" || c.genID || n > maxPageArith || ctx.BC10 {
		return p, false
	}
	l, r := c.L, c.R
	if isPlainCall(r, "position") {
		l, r = r, l
	} else if b, isBinary := r.(*BinaryExpr); isBinary && b.Op == "mod" {
		l, r = r, l
	}
	if b, isBinary := l.(*BinaryExpr); isBinary && b.Op == "mod" && isPlainCall(b.L, "position") {
		if !focusFree(b.R, ctx) || !focusFree(r, ctx) {
			return p, false
		}
		k, ok1 := pageInt(b.R, ctx)
		rest, ok2 := pageInt(r, ctx)
		if !ok1 || !ok2 || k <= 0 {
			return p, false
		}
		if rest < 0 || rest >= k {
			return p, true
		}
		if p.first, p.step = int(rest), int(k); rest == 0 {
			p.first = int(k)
		}
		if p.first <= n {
			p.count = (n-p.first)/p.step + 1
		}
		return p, true
	}
	if !isPlainCall(l, "position") || c.Kind != compGeneral || !focusFree(r, ctx) {
		return p, false
	}
	v, err := evalExpr(r, ctx)
	if err != nil {
		return p, false
	}
	size := itemCount(v)
	if size > n {
		return p, false
	}
	p.list = make([]int, 0, size)
	for i := range size {
		a, isAtom := itemAt(v, i).(*Atomic)
		if !isAtom || !isIntegerType(a.T) {
			return p, false
		}
		if at, small := a.intFast(); small && at >= 1 && at <= int64(n) {
			p.list = append(p.list, int(at))
		}
	}
	slices.Sort(p.list)
	p.list = slices.Compact(p.list)
	p.count = len(p.list)
	return p, true
}

// placesMin is the number of items from which on positions are worked out.
const placesMin = 16

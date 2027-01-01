package xpath

import (
	"math"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// What an arithmetic operator gives to the next one, to a comparison, as the key of a
// map or as a position is read once and dropped, and so is the typed value of a node
// among its operands: an xs:integer of 64 bits, a compact xs:decimal or an xs:double needs no atom there
// ($y * 100 + $x + 1 made three, @price * @qty two more than the result).

// A number is the value of an operand: an integer in n, a decimal n / 10^scale, a double
// in f, or any value in v.
type number struct {
	kind  numKind
	scale uint8
	n     int64
	f     float64
	v     Object // of an operand that had it already, too; else nil
}

type numKind uint8

const (
	numOther numKind = iota
	numInt
	numDouble
	numDecimal
)

// object is the value.
func (x *number) object() Object {
	if x.v == nil {
		switch x.kind {
		case numInt:
			return newIntFast(x.n)
		case numDouble:
			return NewDouble(x.f)
		case numDecimal:
			return newDecFast(x.n, int(x.scale))
		}
	}
	return x.v
}

func (x *number) float() float64 {
	switch x.kind {
	case numInt:
		return float64(x.n)
	case numDecimal:
		if f, ok := decFloat(x.n, int(x.scale)); ok {
			return f
		}
		a := Atomic{T: XSdecimal, f: math.Float64frombits(uint64(x.n)), ds: x.scale}
		return a.Float()
	}
	return x.f
}

// decimal is the value of an operator between two integers or decimals, one of them a
// decimal or the operator div, where that is a compact decimal (decimalArithFast).
func (x *number) decimal(op string, y, out *number) (ok bool) {
	m, s := int64(0), 0
	switch op {
	case "+", "-":
		b := y.n
		if op == "-" {
			if b == math.MinInt64 {
				return false
			}
			b = -b
		}
		if m, s, ok = decAddRaw(x.n, int(x.scale), b, int(y.scale)); ok {
			m, s = decNormalize(m, s)
		}
	case "*":
		m, s, ok = decMulRaw(x.n, int(x.scale), y.n, int(y.scale))
	case "div":
		if m, s, ok = decDivRaw(x.n, int(x.scale), y.n, int(y.scale)); ok {
			m, s = decNormalize(m, s)
		}
	}
	if ok {
		out.kind, out.n, out.scale = numDecimal, m, uint8(s)
	}
	return ok
}

// isArith reports whether e is an arithmetic operator between two operands.
func isArith(e Expr) bool {
	b, ok := e.(*BinaryExpr)
	return ok && b.arith
}

// arithOp reports whether op is one, for BinaryExpr.arith.
func arithOp(op string) bool {
	switch op {
	case "+", "-", "*", "div", "mod", "idiv":
		return true
	}
	return false
}

// evalNumber evaluates e into x, which is zero; the value is a number of its own kind
// only outside 1.0 compatibility mode, where operators convert.
func evalNumber(e Expr, ctx *Context, x *number) error {
	b, ok := e.(*BinaryExpr)
	if !ok || !b.arith || ctx == nil || ctx.BC10 {
		v, err := evalExpr(e, ctx)
		if err != nil {
			return err
		}
		x.v = v
		if a, ok := v.(*Atomic); ok && a != nil {
			if a.T == XSinteger && a.i == nil {
				x.kind, x.n = numInt, int64(math.Float64bits(a.f))
			} else if a.T == XSdouble {
				x.kind, x.f = numDouble, a.f
			} else if a.T == XSdecimal && a.d == nil {
				x.kind, x.n, x.scale = numDecimal, int64(math.Float64bits(a.f)), a.ds
			} else if isIntegerType(a.T) {
				if n, ok := a.intFast(); ok {
					x.kind, x.n = numInt, n
				}
			}
		}
		return nil
	}
	if ctx.evalDepth++; ctx.evalDepth > maxEvalDepth {
		ctx.evalDepth--
		return errNesting()
	}
	err := b.number(ctx, x)
	ctx.evalDepth--
	return err
}

// numberOperand is evalNumber for the operand of an arithmetic operator: the untyped
// value of one node is an xs:double there (XPath 3.1 §3.5).
func numberOperand(e Expr, ctx *Context, x *number) error {
	p, isPath := e.(*PathExpr)
	if isPath && ctx.ArgStack != nil {
		if st := unionStep(p); st != nil {
			ns, ok, err := evalStepScratch(st, ctx, ctx.ArgStack.nodes)
			if err != nil {
				return err
			}
			if ok {
				keepScratch(ctx, ns)
				if len(ns) != 1 || !x.ofNode(ns[0]) {
					x.v = detached(ns)
				}
				return nil
			}
		}
	}
	if err := evalNumber(e, ctx, x); err != nil || x.kind != numOther {
		return err
	}
	switch v := x.v.(type) {
	case NodeSet:
		if len(v) == 1 {
			x.ofNode(v[0])
		}
	case *xmltree.Node:
		x.ofNode(v)
	}
	return nil
}

// ofNode makes x the double nd stands for, if it is one.
func (x *number) ofNode(nd *xmltree.Node) bool {
	if !NodeAtomizesUntyped(nd) {
		return false
	}
	f, ok := doubleOfLexical(nd.StringValue())
	if ok {
		x.kind, x.f, x.v = numDouble, f, nil
	}
	return ok
}

// number is evalNumber for an arithmetic operator outside 1.0 compatibility mode.
func (b *BinaryExpr) number(ctx *Context, out *number) error {
	var x, y number
	if err := numberOperand(b.L, ctx, &x); err != nil {
		return err
	}
	if err := numberOperand(b.R, ctx, &y); err != nil {
		return err
	}
	switch {
	case x.kind == numInt && y.kind == numInt:
		var n int64
		ok := false
		switch b.Op {
		case "+":
			n, ok = addInt64(x.n, y.n)
		case "-":
			n, ok = subInt64(x.n, y.n)
		case "*":
			n, ok = mulInt64(x.n, y.n)
		case "idiv":
			if ok = y.n != 0 && (x.n != math.MinInt64 || y.n != -1); ok {
				n = x.n / y.n
			}
		case "mod":
			if ok = y.n != 0 && y.n != -1; ok {
				n = x.n % y.n
			}
		case "div":
			if x.decimal(b.Op, &y, out) {
				return nil
			}
		}
		if ok {
			out.kind, out.n = numInt, n
			return nil
		}
	case x.kind != numDouble && y.kind != numDouble:
		if x.kind != numOther && y.kind != numOther && x.decimal(b.Op, &y, out) {
			return nil
		}
	case x.kind != numOther && y.kind != numOther && b.Op != "idiv" && b.Op != "mod":
		// (Each product a float64 of its own: no fused multiply-add.)
		f, g := x.float(), y.float()
		switch b.Op {
		case "+":
			f = float64(f + g)
		case "-":
			f = float64(f - g)
		case "*":
			f = float64(f * g)
		default:
			f = float64(f / g)
		}
		out.kind, out.f = numDouble, f
		return nil
	}
	v, err := evalArith(ctx, b.Op, x.object(), y.object())
	out.v = v
	return err
}

// spares reports whether b makes fewer atoms by way of number: an operand is an
// operator itself, or the nodes of a path.
func (b *BinaryExpr) spares() bool {
	_, l := b.L.(*PathExpr)
	_, r := b.R.(*PathExpr)
	return b.arith && (l || r || isArith(b.L) || isArith(b.R))
}

// compareNumbers is the comparison n where one side is an arithmetic operator and the
// other one, too, or a literal or variable: done if both gave integers or doubles;
// otherwise l and r are the operands' values.
func (n *CompareExpr) compareNumbers(ctx *Context) (res, done bool, l, r Object, err error) {
	var x, y number
	if err := evalNumber(n.L, ctx, &x); err != nil {
		return false, false, nil, nil, err
	}
	if err := evalNumber(n.R, ctx, &y); err != nil {
		return false, false, nil, nil, err
	}
	switch {
	case x.kind == numInt && y.kind == numInt:
		return compared(n.Op, x.n, y.n), true, nil, nil, nil
	case x.kind != numDouble && y.kind != numDouble:
		if x.kind != numOther && y.kind != numOther {
			if a, b, _, ok := decAlign(x.n, int(x.scale), y.n, int(y.scale)); ok {
				return compared(n.Op, a, b), true, nil, nil, nil
			}
		}
	case x.kind != numOther && y.kind != numOther:
		return compared(n.Op, x.float(), y.float()), true, nil, nil, nil
	}
	return false, false, x.object(), y.object(), nil
}

func compared[T int64 | float64](op string, x, y T) bool {
	switch op {
	case "=", "eq":
		return x == y
	case "!=", "ne":
		return x != y
	case "<", "lt":
		return x < y
	case "<=", "le":
		return x <= y
	case ">", "gt":
		return x > y
	}
	return x >= y
}

// ofNumbers reports whether compareNumbers is worth asking (CompareExpr.numbers).
func (n *CompareExpr) ofNumbers() bool {
	if n.Kind == compNode {
		return false
	}
	simple := func(e Expr) bool {
		switch e.(type) {
		case *LiteralExpr, *VarRef:
			return true
		}
		return isArith(e)
	}
	return isArith(n.L) && simple(n.R) || isArith(n.R) && simple(n.L)
}

// callAt is $m(e) or $a(e) for an arithmetic e that gives an integer; done is false for
// anything else, and v then the value of e.
func callAt(base Item, e Expr, ctx *Context) (res Object, done bool, v Object, err error) {
	var x number
	if err := evalNumber(e, ctx, &x); err != nil {
		return nil, false, nil, err
	}
	if x.kind == numInt {
		if m, ok := base.(*Map); ok {
			return m.getInt(x.n), true, nil, nil
		}
		if a, ok := base.(*Array); ok && x.n >= 1 && x.n <= int64(a.Size()) {
			return a.Get(int(x.n)), true, nil, nil
		}
	}
	return nil, false, x.object(), nil
}

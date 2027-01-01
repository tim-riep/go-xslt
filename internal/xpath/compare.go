package xpath

import (
	"bytes"
	"cmp"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// evalCompareExpr evaluates a CompareExpr (value/general/node comparison).
func evalCompareExpr(n *CompareExpr, ctx *Context) (Object, error) {
	if n.genID {
		if v, ok := generateIDComparison(n, ctx); ok {
			return v, nil
		}
	}
	if n.Kind == compGeneral {
		// "$c = (32 to 55295)": a general comparison against a range is a
		// bounds test, not a walk over every integer the range denotes —
		// materializing it per call is what made normalize-unicode-008's
		// f:valid-character allocate 68GB of integers.
		if v, ok, err := rangeComparison(n, ctx); ok || err != nil {
			return v, err
		}
	}
	var l, r operand
	var err error
	var scratch, lScratch bool
	if n.numbers && ctx != nil && !ctx.BC10 {
		var res, done bool
		if res, done, l.v, r.v, err = n.compareNumbers(ctx); err != nil {
			return nil, err
		} else if done {
			return res, nil
		}
		goto compare
	}
	// Each operand that is a path keeps its node set unboxed (operand.isNodes);
	// written out for both sides rather than through a helper, since this is
	// the hottest expression after the path itself.
	// An operand that is one predicate-free child or attribute step is
	// built in the stack's scratch array (evalStepScratch): both operands
	// are read within this call and nothing below keeps them (fastGeneralEq
	// indexes no operand marked scratch). The left operand
	// takes the array only when the right is a literal, which evaluates
	// nothing while the left set is live; the right takes it when the left
	// did not.
	scratch = ctx != nil && ctx.ArgStack != nil
	if p, ok := n.L.(*PathExpr); ok {
		if _, lit := n.R.(*LiteralExpr); lit && scratch {
			if st := unionStep(p); st != nil {
				l.nodes, lScratch, err = evalStepScratch(st, ctx, ctx.ArgStack.nodes)
				if lScratch && err == nil {
					keepScratch(ctx, l.nodes)
					l.isNodes, l.scratch = true, true
				}
			} else if scratchPath(p) != nil {
				// A path of several steps: its last step's set in the
				// scratch array (evalPathInto); lScratch stands for the
				// evaluation having been done.
				l.nodes, l.v, l.scratch, err = evalPathCountedInto(p, ctx, &ctx.ArgStack.nodes, 0)
				l.isNodes = l.v == nil
				lScratch = true
			}
		}
		if !lScratch {
			l.nodes, l.v, err = evalPathCounted(p, ctx)
			l.isNodes = l.v == nil
		}
	} else if _, self := n.L.(*ContextItemExpr); self && scratch {
		if _, lit := n.R.(*LiteralExpr); lit {
			l.nodes = selfScratch(ctx)
		}
		if l.nodes != nil {
			l.isNodes, l.scratch = true, true
		} else {
			l.v, err = evalExpr(n.L, ctx)
		}
	} else if f := textCall(n.L); f != nil && scratch && isStringLiteral(n.R) && strFuncs[f.Local] {
		// normalize-space(@a) = 'x': the string is read here and dropped.
		l.v, err = f.evalToSlot(ctx, ctx.ArgStack.textSlot(len(ctx.ArgStack.buf)))
	} else {
		l.v, err = evalExpr(n.L, ctx)
	}
	if err != nil {
		return nil, err
	}
	if p, ok := n.R.(*PathExpr); ok {
		rScratch := false
		if scratch && !lScratch {
			if st := unionStep(p); st != nil {
				r.nodes, rScratch, err = evalStepScratch(st, ctx, ctx.ArgStack.nodes)
				if rScratch && err == nil {
					keepScratch(ctx, r.nodes)
					r.isNodes, r.scratch = true, true
				}
			} else if scratchPath(p) != nil {
				r.nodes, r.v, r.scratch, err = evalPathCountedInto(p, ctx, &ctx.ArgStack.nodes, 0)
				r.isNodes = r.v == nil
				rScratch = true
			}
		}
		if !rScratch {
			r.nodes, r.v, err = evalPathCounted(p, ctx)
			r.isNodes = r.v == nil
		}
	} else if lit, ok := n.R.(*LiteralExpr); ok {
		r.v = lit.Val
	} else {
		r.v, err = evalExpr(n.R, ctx)
	}
	if err != nil {
		return nil, err
	}
compare:
	switch n.Kind {
	case compNode:
		return nodeComparison(n.Op, l.object(), r.object())
	case compValue:
		if n.Op == "eq" || n.Op == "ne" {
			// @k eq 'x': one plain node and a string, or two strings.
			if l.count() == 1 && r.count() == 1 {
				if v, ok := plainStringGeneral(valueOpToSym(n.Op), &l, &r, ctx); ok {
					return v, nil
				}
			}
		}
		if v, ok := typedNumbers(n.Op, &l, &r); ok {
			return v, nil
		}
		n.literalAtoms(&l, &r)
		var la, ra Item
		var ln, rn int
		if l.isNodes {
			la, ln, err = atomizeOperandNodes(l.nodes)
		} else {
			la, ln, err = atomizeOperand(l.v)
		}
		if err != nil {
			return nil, err
		}
		if r.isNodes {
			ra, rn, err = atomizeOperandNodes(r.nodes)
		} else {
			ra, rn, err = atomizeOperand(r.v)
		}
		if err != nil {
			return nil, err
		}
		return valueComparisonAtoms(n.Op, la, ln, ra, rn, ctx)
	default:
		if l.longLen() > 0 || r.longLen() > 0 {
			if v, ok := n.fastGeneralEq(&l, &r, ctx); ok {
				return v, nil
			}
		}
		if ctx != nil && ctx.BC10 {
			return generalComparisonBC10Op(n.Op, &l, &r, ctx)
		}
		if v, ok := plainStringGeneral(n.Op, &l, &r, ctx); ok {
			return v, nil
		}
		if l.isNodes != r.isNodes {
			if v, ok := plainNumberGeneral(n.Op, &l, &r); ok {
				return v, nil
			}
			if v, ok := plainBoolGeneral(n.Op, &l, &r); ok {
				return v, nil
			}
		}
		n.literalAtoms(&l, &r)
		if l.count() == 1 && r.count() == 1 {
			if v, ok := typedNumbers(n.Op, &l, &r); ok {
				return v, nil
			}
			// One item on either side: no lists of them.
			var la, ra [1]Item
			var ln, rn int
			if la[0], ln, err = l.atom(); err == nil && ln < 2 {
				ra[0], rn, err = r.atom()
			}
			if err != nil {
				return nil, err
			}
			if ln == 1 && rn == 1 {
				return generalComparisonItems(n.Op, la[:], ra[:], ctx)
			}
		}
		var la, ra []Item
		if l.isNodes {
			la, err = atomizeNodes(l.nodes)
		} else {
			la, err = atomsOf(l.v)
		}
		if err != nil {
			return nil, err
		}
		if r.isNodes {
			ra, err = atomizeNodes(r.nodes)
		} else {
			ra, err = atomsOf(r.v)
		}
		if err != nil {
			return nil, err
		}
		return generalComparisonItems(n.Op, la, ra, ctx)
	}
}

// plainStringGeneral answers a general = or != between a set of plain nodes
// (Node.Untyped: no annotation, no carried item, not nilled) and one string
// — @key = 'items', the predicate shape — from the nodes' string values,
// without the atoms the general path builds: an xs:untypedAtomic per node,
// its cast to xs:string, and the slices around them. It gives exactly what
// generalComparisonItems gives for those operands: a plain node atomizes to
// the xs:untypedAtomic of its string value (a comment, PI or namespace node
// to the xs:string of it), which facing an xs:string is cast to xs:string —
// the same characters — and compared under the default collation, the
// codepoint one being a plain comparison of the strings; an empty set makes
// either operator false. The other operand is a string literal (a plain
// string), an xs:string or xs:untypedAtomic atom (two untyped operands also
// compare as strings), alone or as a sequence of one. Two such strings are
// compared here as well. ok is false for any
// other operands, which the general path then answers, errors included;
// nothing here can raise one (TestPlainStringGeneralMatchesGeneral).
func plainStringGeneral(op string, l, r *operand, ctx *Context) (Object, bool) {
	if op != "=" && op != "!=" {
		return nil, false
	}
	nodes, lNodes := l.nodes, l.isNodes
	if !lNodes { // a variable's nodes, a temporary tree above all
		nodes, lNodes = l.v.(NodeSet)
	}
	rs, rNodes := r.nodes, r.isNodes
	if !rNodes {
		rs, rNodes = r.v.(NodeSet)
	}
	var s string
	var ok bool
	switch {
	case lNodes && !rNodes:
		s, ok = plainStringItem(r.v)
	case rNodes && !lNodes:
		nodes = rs
		s, ok = plainStringItem(l.v)
	case lNodes:
		// Two untyped values are compared as strings: one node is its string.
		if len(nodes) == 1 {
			nodes, rs = rs, nodes
		}
		if ok = len(rs) == 1 && rs[0] != nil && rs[0].Untyped(); ok {
			s = rs[0].StringValue()
		}
	default:
		// Two strings: name() = 'a'.
		a, ok := plainStringItem(l.v)
		if !ok {
			return nil, false
		}
		b, ok := plainStringItem(r.v)
		if !ok {
			return plainStringList(op, nil, a, r.v, ctx)
		}
		same := a == b
		if coll := ctxCollation(ctx); coll != nil {
			same = coll(a, b) == 0
		}
		return same == (op == "="), true
	}
	if !ok {
		if lNodes && !rNodes && len(nodes) > 0 {
			return plainStringList(op, nodes, "", r.v, ctx)
		}
		return nil, false
	}
	for _, nd := range nodes {
		if nd == nil || !nd.Untyped() {
			return nil, false
		}
	}
	coll := ctxCollation(ctx)
	eq := op == "="
	for _, nd := range nodes {
		v := nd.StringValue()
		same := v == s
		if coll != nil {
			same = coll(v, s) == 0
		}
		if same == eq {
			return true, true
		}
	}
	return false, true
}

// plainStringList is plainStringGeneral for the nodes, or without any the string s,
// and a list of strings: @code = ('a', 'b', 'c'). The pairs are taken in the order
// of generalComparisonItems, up to the first that answers.
func plainStringList(op string, nodes NodeSet, s string, list Object, ctx *Context) (Object, bool) {
	seq, ok := list.(Sequence)
	if !ok || len(seq) < 2 {
		return nil, false
	}
	coll := ctxCollation(ctx)
	eq := op == "="
	for i := 0; i == 0 || i < len(nodes); i++ {
		if len(nodes) > 0 {
			nd := nodes[i]
			if nd == nil || !nd.Untyped() {
				return nil, false
			}
			s = nd.StringValue()
		}
		for _, it := range seq {
			v, ok := plainStringItem(it)
			if !ok {
				return nil, false
			}
			same := v == s
			if coll != nil {
				same = coll(s, v) == 0
			}
			if same == eq {
				return true, true
			}
		}
	}
	return false, true
}

// plainNumberGeneral answers a general comparison between a set of nodes that
// atomize to untyped values and one number (@qty > 5) from their strings: each is
// cast to xs:double (XPath 3.1 §3.7.2) and compared, up to the first that answers.
// ok is false for other operands and once a string is no number, which the general
// path then reports (TestPlainNumberGeneralMatchesGeneral).
func plainNumberGeneral(op string, l, r *operand) (Object, bool) {
	var nodes NodeSet
	var f float64
	var ok bool
	swapped := false
	switch {
	case l.isNodes && !r.isNodes:
		nodes = l.nodes
		f, ok = plainNumber(r.v)
	case r.isNodes && !l.isNodes:
		nodes, swapped = r.nodes, true
		f, ok = plainNumber(l.v)
	}
	if !ok {
		return nil, false
	}
	for _, nd := range nodes {
		if !NodeAtomizesUntyped(nd) {
			return nil, false
		}
		a, ok := doubleOfLexical(nd.StringValue())
		if !ok {
			return nil, false
		}
		b := f
		if swapped {
			a, b = b, a
		}
		var yes bool
		switch op {
		case "=":
			yes = a == b
		case "!=":
			yes = a != b
		case "<":
			yes = a < b
		case "<=":
			yes = a <= b
		case ">":
			yes = a > b
		case ">=":
			yes = a >= b
		default:
			return nil, false
		}
		if yes {
			return true, true
		}
	}
	return false, true
}

// plainBoolGeneral is plainNumberGeneral for a boolean and = or !=
// (@charge = true()): the strings are cast to xs:boolean.
func plainBoolGeneral(op string, l, r *operand) (Object, bool) {
	nodes := l.nodes
	b, ok := r.v.(bool)
	if r.isNodes {
		nodes = r.nodes
		b, ok = l.v.(bool)
	}
	if !ok || l.isNodes == r.isNodes || op != "=" && op != "!=" {
		return nil, false
	}
	for _, nd := range nodes {
		if !NodeAtomizesUntyped(nd) {
			return nil, false
		}
		var is bool
		switch xmltree.TrimSpace(nd.StringValue()) {
		case "true", "1":
			is = true
		case "false", "0":
		default:
			return nil, false
		}
		if (is == b) == (op == "=") {
			return true, true
		}
	}
	return false, true
}

func isStringLiteral(e Expr) bool {
	lit, ok := e.(*LiteralExpr)
	if ok {
		_, ok = lit.Val.(string)
	}
	return ok
}

// plainNumber is the double v, one number, is compared as with an untyped value.
func plainNumber(v Object) (float64, bool) {
	switch v := v.(type) {
	case float64:
		return v, true
	case *Atomic:
		if v.IsNumeric() {
			return v.Float(), true
		}
	}
	return 0, false
}

// literalAtoms puts the atom of a string literal in the place of the string,
// which would be atomized anew by every comparison.
func (n *CompareExpr) literalAtoms(l, r *operand) {
	if lit, ok := n.R.(*LiteralExpr); ok {
		r.v = lit.stringAtom()
	}
	if lit, ok := n.L.(*LiteralExpr); ok {
		l.v = lit.stringAtom()
	}
}

// stringAtom is the literal's value, of a string literal the atom it
// atomizes to: made when a comparison first asks and kept.
func (l *LiteralExpr) stringAtom() Object {
	s, ok := l.Val.(string)
	if !ok {
		return l.Val
	}
	a := l.atom.Load()
	if a == nil {
		a = NewString(s)
		l.atom.Store(a)
	}
	return a
}

// atomsOf is Atomize for one who only reads the atoms: those of a sequence of atoms
// are the sequence itself.
func atomsOf(v Object) ([]Item, error) {
	if seq, ok := v.(Sequence); ok {
		for _, it := range seq {
			if _, ok := it.(*Atomic); !ok {
				return Atomize(v)
			}
		}
		return seq, nil
	}
	return Atomize(v)
}

// atom is atomizeOperand of an operand.
func (o *operand) atom() (Item, int, error) {
	if o.isNodes {
		return atomizeOperandNodes(o.nodes)
	}
	return atomizeOperand(o.v)
}

// plainStringItem is the one string a general comparison's operand compares
// as, for plainStringGeneral: a plain string, an xs:string or
// xs:untypedAtomic atom, or a sequence of one of those.
func plainStringItem(o Object) (string, bool) {
	switch v := o.(type) {
	case string:
		return v, true
	case *Atomic:
		if isStringType(v.T) || v.T == XSuntypedAtomic {
			return v.Lexical(), true
		}
	case Sequence:
		if len(v) == 1 {
			return plainStringItem(v[0])
		}
	}
	return "", false
}

// operand is an evaluated comparison operand: a path's node set kept as it
// is (nodes, isNodes), or any other value (v). Boxing the set into an Object
// was one allocation per node-set operand of every comparison, so the
// comparisons read their operands through the methods here instead.
type operand struct {
	v       Object
	nodes   NodeSet
	isNodes bool
	scratch bool // nodes lives in a scratch array, whose address says nothing of its content
}

// object is the operand as an Object (boxing a node set).
func (o *operand) object() Object {
	if o.isNodes {
		return o.nodes
	}
	return o.v
}

// count is itemCount of the operand.
func (o *operand) count() int {
	if o.isNodes {
		return len(o.nodes)
	}
	return itemCount(o.v)
}

// at is itemAt of the operand.
func (o *operand) at(i int) Item {
	if o.isNodes {
		if n := o.nodes[i]; n != nil && n.RealItem() != nil {
			return n.RealItem()
		}
		return o.nodes[i]
	}
	return itemAt(o.v, i)
}

// rangeComparison evaluates a general comparison one of whose operands is a
// RangeExpr without materializing the range: ok is false (and nothing has
// been evaluated except the range's own bounds) when the OTHER operand holds
// anything but numeric or untypedAtomic-as-double items, in which case the
// caller takes the ordinary path. The existential semantics are exact: for a
// numeric v and the integers from..to, "v = range" holds iff v is an integer
// in [from, to]; "v != range" iff some range member differs from v; the
// orderings compare v against the nearest bound. An empty range (from > to)
// makes every comparison false, as an empty sequence operand does.
func rangeComparison(n *CompareExpr, ctx *Context) (Object, bool, error) {
	if ctx != nil && ctx.BC10 {
		// This fast path's existential semantics assume XPath 2.0+ typing
		// throughout; BC10's own general-comparison rules (generalComparisonBC10Op)
		// and its first-item range-operand relaxation (rangeOperand) are
		// enough of a behavioral difference that it is simplest, and safe —
		// a BC10-scoped stylesheet's ranges are never the huge ones this
		// optimization exists for — to just decline it and materialize.
		return nil, false, nil
	}
	var rng *RangeExpr
	var other Expr
	rangeLeft := false
	if re, isRange := n.L.(*RangeExpr); isRange {
		rng, other, rangeLeft = re, n.R, true
	} else if re, isRange := n.R.(*RangeExpr); isRange {
		rng, other = re, n.L
	} else {
		return nil, false, nil
	}
	ov, err := evalExpr(other, ctx)
	if err != nil {
		return nil, false, err
	}
	items, err := Atomize(ov)
	if err != nil {
		return nil, false, err
	}
	vals := make([]*Atomic, 0, len(items))
	for _, it := range items {
		a, isAtomic := it.(*Atomic)
		if !isAtomic {
			return nil, false, nil
		}
		switch {
		case a.IsNumeric():
			vals = append(vals, a)
		case a.T == XSuntypedAtomic:
			c, cerr := CastTo(a, XSdouble)
			if cerr != nil {
				return nil, false, castFailed(cerr)
			}
			vals = append(vals, c)
		default:
			return nil, false, nil
		}
	}
	fromV, err := evalExpr(rng.From, ctx)
	if err != nil {
		return nil, false, err
	}
	toV, err := evalExpr(rng.To, ctx)
	if err != nil {
		return nil, false, err
	}
	from, fromOK, err := rangeOperand(ctx, fromV)
	if err != nil {
		return nil, false, err
	}
	to, toOK, err := rangeOperand(ctx, toV)
	if err != nil {
		return nil, false, err
	}
	if !fromOK || !toOK || from.Cmp(to) > 0 || len(vals) == 0 {
		return false, true, nil
	}
	// Orient the operator so v is always the left operand.
	op := n.Op
	if rangeLeft {
		switch op {
		case "<":
			op = ">"
		case ">":
			op = "<"
		case "<=":
			op = ">="
		case ">=":
			op = "<="
		}
	}
	switch op {
	case "=", "!=", "<", "<=", ">", ">=":
	default:
		return nil, false, nil
	}
	for _, v := range vals {
		var hit bool
		if isIntegerType(v.T) || v.T == XSdecimal {
			hit = rangeHitExact(op, v, from, to)
		} else {
			hit = rangeHitFloat(op, v, from, to)
		}
		if hit {
			return true, true, nil
		}
	}
	return false, true, nil
}

// rangeHitExact reports whether an xs:integer or xs:decimal v compares true
// under op with some integer of from..to. Both are compared as decimals,
// exactly, at any magnitude (RangeExpr-409c: 10^21+20001 = 10^21 to ...).
func rangeHitExact(op string, v *Atomic, from, to *big.Int) bool {
	var r *big.Rat
	if isIntegerType(v.T) {
		r = new(big.Rat).SetInt(v.bigInt())
	} else {
		r = v.rat()
	}
	lo, hi := new(big.Rat).SetInt(from), new(big.Rat).SetInt(to)
	switch op {
	case "=":
		return r.IsInt() && r.Cmp(lo) >= 0 && r.Cmp(hi) <= 0
	case "!=":
		return from.Cmp(to) != 0 || r.Cmp(lo) != 0
	case "<":
		return r.Cmp(hi) < 0
	case "<=":
		return r.Cmp(hi) <= 0
	case ">":
		return r.Cmp(lo) > 0
	}
	return r.Cmp(lo) >= 0 // ">="
}

// rangeHitFloat is rangeHitExact for an xs:double or xs:float v, against
// which every range member is first promoted to v's type. Promotion is
// monotonic, so the promoted bounds settle each operator; for "!=" some
// member differs from v unless both promoted bounds (and so every member
// between them) equal it.
func rangeHitFloat(op string, v *Atomic, from, to *big.Int) bool {
	f := v.Float()
	if math.IsNaN(f) {
		return op == "!="
	}
	promote := func(b *big.Int) float64 {
		bf := new(big.Float).SetInt(b)
		if v.T == XSfloat {
			x, _ := bf.Float32()
			return float64(x)
		}
		x, _ := bf.Float64()
		return x
	}
	lo, hi := promote(from), promote(to)
	switch op {
	case "=":
		return f >= lo && f <= hi && f == math.Trunc(f)
	case "!=":
		return lo != f || hi != f
	case "<":
		return f < hi
	case "<=":
		return f <= hi
	case ">":
		return f > lo
	}
	return f >= lo // ">="
}

// ctxCollation returns the in-scope default collation comparator, or nil for
// the codepoint collation (ctx == nil, or no default-collation established).
func ctxCollation(ctx *Context) func(a, b string) int {
	if ctx == nil {
		return nil
	}
	return ctx.DefaultCollation
}

// nodeComparison implements is, <<, >>. Operands must be () or a SINGLE node
// (XPTY0004 otherwise — K2-NodeTest: `1 is 1` and multi-node operands fail).
func nodeComparison(op string, l, r Object) (Object, error) {
	ln, lok := ToNodeSet(l)
	rn, rok := ToNodeSet(r)
	if (!lok && len(Items(l)) > 0) || (!rok && len(Items(r)) > 0) {
		return nil, fmt.Errorf("err:XPTY0004: node comparison %s requires node operands", op)
	}
	if len(ln) == 0 || len(rn) == 0 {
		return emptySeq, nil
	}
	if len(ln) > 1 || len(rn) > 1 {
		return nil, fmt.Errorf("err:XPTY0004: node comparison %s requires singleton operands", op)
	}
	a, b := ln[0], rn[0]
	// Nodes of DIFFERENT trees have an implementation-dependent but stable
	// relative order (nodeexpression31/47: every pair across the same two
	// documents must agree): order whole trees by root identity, then nodes
	// within a tree by document order.
	before := func(x, y *xmltree.Node) bool {
		if rx, ry := x.Root(), y.Root(); rx != ry {
			// Numbered trees order by creation, like every other
			// document-order comparison (docOrderBefore); a never-numbered
			// tree keeps the identity-based tie-break.
			if tx, ty := rx.Tree(), ry.Tree(); tx != 0 && ty != 0 {
				return tx < ty
			}
			return reflect.ValueOf(rx).Pointer() < reflect.ValueOf(ry).Pointer()
		}
		return docOrderBefore(x, y)
	}
	switch op {
	case "is":
		return sameNode(a, b), nil
	case "<<":
		return before(a, b), nil
	case ">>":
		return before(b, a), nil
	}
	return false, fmt.Errorf("bad node comparison %q", op)
}

// valueComparisonAtoms implements eq, ne, lt, le, gt, ge on the atomized operands: la with
// ln items (0, 1, or more than one), ra with rn.
func valueComparisonAtoms(op string, la Item, ln int, ra Item, rn int, ctx *Context) (Object, error) {
	if ln == 0 || rn == 0 {
		return emptySeq, nil
	}
	if ln > 1 || rn > 1 {
		return nil, fmt.Errorf("err:XPTY0004: an operand of %q is a sequence of %d items", op, max(ln, rn))
	}
	a0, b0 := la.(*Atomic), ra.(*Atomic)
	if err := cmpTypeError(valueOpToSym(op), a0, b0); err != nil {
		return nil, fmt.Errorf("err:XPTY0004: %s and %s are not comparable with %s", a0.T, b0.T, op) // (as it is written)
	}
	cmp, ok := atomicCompareColl(a0, b0, ctxCollation(ctx))
	if !ok {
		// NaN operands are not a type error: every comparison is false except
		// "ne", which is true (NaN ne x for all x).
		if a0.IsNumeric() && b0.IsNumeric() {
			return op == "ne", nil
		}
		return nil, fmt.Errorf("err:XPTY0004: incomparable types in value comparison")
	}
	return applyCmpOp(valueOpToSym(op), cmp), nil
}

// cmpTypeError reports the XPTY0004 an operator/type-pair combination
// deserves under the XPath 2.0+ operator mapping (op in symbol form). The
// engine's 1.0-era leniency silently compared or ignored these:
//   - cross-family pairs: string-vs-numeric ("1" = 1), boolean-vs-numeric …
//   - date/time values of DIFFERENT primitives (dateTime eq date)
//   - ORDER on plain xs:duration or mixed duration subtypes (only
//     yearMonth↔yearMonth and dayTime↔dayTime are ordered)
//   - ORDER on gregorians and QNames (eq/ne only)
//
// Binaries stay fully ordered (XPath 3.1 added their order relations).
func cmpTypeError(op string, a, b *Atomic) error {
	order := op == "<" || op == "<=" || op == ">" || op == ">="
	bad := func() error {
		return fmt.Errorf("err:XPTY0004: %s and %s are not comparable with %s", a.T, b.T, op)
	}
	an, bn := a.IsNumeric(), b.IsNumeric()
	if an || bn {
		if an != bn {
			return bad()
		}
		return nil
	}
	as, bs := isComparableAsString(a), isComparableAsString(b)
	if as || bs {
		if as != bs {
			return bad()
		}
		return nil
	}
	if a.T == XSboolean || b.T == XSboolean {
		if a.T != b.T {
			return bad()
		}
		return nil
	}
	if isDateTimeType(a.T) || isDateTimeType(b.T) {
		if !isDateTimeType(a.T) || !isDateTimeType(b.T) {
			return bad()
		}
		pa, pb := dtPrim(a.T), dtPrim(b.T)
		if pa != pb {
			return bad()
		}
		if order && pa != XSdateTime && pa != XSdate && pa != XStime {
			return bad() // gregorians: equality only
		}
		return nil
	}
	if isDurationType(a.T) || isDurationType(b.T) {
		if !isDurationType(a.T) || !isDurationType(b.T) {
			return bad()
		}
		if order &&
			!(a.T == XSyearMonthDuration && b.T == XSyearMonthDuration) &&
			!(a.T == XSdayTimeDuration && b.T == XSdayTimeDuration) {
			return bad()
		}
		return nil
	}
	if a.T == XSqname || b.T == XSqname || a.T == XSnotation || b.T == XSnotation {
		if a.T != b.T || order {
			return bad()
		}
		return nil
	}
	if a.T == XShexBinary || a.T == XSbase64Binary || b.T == XShexBinary || b.T == XSbase64Binary {
		if a.T != b.T {
			return bad()
		}
		return nil
	}
	return nil
}

// dtPrim maps a date/time type to its primitive (dateTimeStamp → dateTime).
func dtPrim(t AtomType) AtomType {
	if t == XSdateTimeStamp {
		return XSdateTime
	}
	return t
}

func valueOpToSym(op string) string {
	switch op {
	case "eq":
		return "="
	case "ne":
		return "!="
	case "lt":
		return "<"
	case "le":
		return "<="
	case "gt":
		return ">"
	case "ge":
		return ">="
	}
	return op
}

// generalComparisonItems implements =, !=, <, <=, >, >= with existential semantics
// and untypedAtomic coercion, on the atomized operands.
func generalComparisonItems(op string, la, ra []Item, ctx *Context) (Object, error) {
	coll := ctxCollation(ctx)
	for _, ai := range la {
		for _, bi := range ra {
			a := ai.(*Atomic)
			b := bi.(*Atomic)
			cc, cerr := coerceGeneralErr(a, b, ctx)
			if cerr != nil {
				return nil, cerr // an untyped operand that will not cast (FORG0001)
			}
			ca, cb := cc[0], cc[1]
			if err := cmpTypeError(op, ca, cb); err != nil {
				return nil, err // a typed incomparable pair is an error, not a no-match
			}
			cmp, ok := atomicCompareColl(ca, cb, coll)
			if !ok {
				// NaN is unequal to everything: a "!=" pair involving NaN is true.
				if op == "!=" && ca.IsNumeric() && cb.IsNumeric() {
					return true, nil
				}
				continue
			}
			if ToBool(applyCmpOp(op, cmp)) {
				return true, nil
			}
		}
	}
	return false, nil
}

// coerceGeneralErr applies general-comparison untypedAtomic coercion
// (XPath 3.1 §3.7.3): an untyped operand facing a NUMERIC operand casts to
// xs:double, facing any other type casts to THAT type, and two untyped
// operands compare as strings. A cast failure is returned as FORG0001 so the
// comparison raises it (xs:untypedAtomic("three") = 3).
func coerceGeneralErr(a, b *Atomic, ctx *Context) ([2]*Atomic, error) {
	au := a.T == XSuntypedAtomic
	bu := b.T == XSuntypedAtomic
	castTarget := func(other *Atomic) AtomType {
		switch {
		case other.IsNumeric():
			return XSdouble // numeric family: compare in the double space
		case isComparableAsString(other):
			return XSstring // string family compares in the string space
			// (untyped("1") = NCName("string") -> "1" vs "string" -> false)
		default:
			return other.T
		}
	}
	// An untyped operand facing an xs:QName casts through the expression's
	// own namespace context, so a prefixed lexical value resolves as it would
	// in a literal xs:QName("p:x") constructor (choose-0106: the same
	// comparison under three different xmlns:my bindings).
	castUntyped := func(u, other *Atomic) (*Atomic, error) {
		if other.T == XSqname && ctx != nil && ctx.NS != nil {
			v, err := constructQName(ctx, NewString(u.s))
			if err != nil {
				return nil, err
			}
			if q, ok := v.(*Atomic); ok {
				return q, nil
			}
		}
		return CastTo(u, castTarget(other))
	}
	switch {
	case au && bu:
		return [2]*Atomic{NewString(a.s), NewString(b.s)}, nil
	case au:
		c, err := castUntyped(a, b)
		if err != nil {
			return [2]*Atomic{a, b}, castFailed(err)
		}
		return [2]*Atomic{c, b}, nil
	case bu:
		c, err := castUntyped(b, a)
		if err != nil {
			return [2]*Atomic{a, b}, castFailed(err)
		}
		return [2]*Atomic{a, c}, nil
	}
	return [2]*Atomic{a, b}, nil
}

// atomicCompare returns -1/0/1 comparing two atomics, and ok=false if they are
// not comparable.
// ratValue returns the exact rational value of an integer- or decimal-typed
// atomic, avoiding the precision loss of Float() for large magnitudes.
func (a *Atomic) ratValue() (*big.Rat, bool) {
	switch {
	case isIntegerType(a.T):
		if n, ok := a.intFast(); ok {
			return new(big.Rat).SetInt64(n), true
		}
		return new(big.Rat).SetInt(a.i), true
	case a.T == XSdecimal:
		return a.rat(), true
	}
	return nil, false
}

// CompareAtomic orders two atomic values, returning (sign, comparable). It is
// exact for the integer/decimal tower (used by XSD facet bounds where float64
// rounding would corrupt 18-digit comparisons); otherwise it defers to the
// regular value comparison.
func CompareAtomic(a, b *Atomic) (int, bool) {
	if isDecimalTower(a.T) && isDecimalTower(b.T) {
		return compareExact(a, b), true
	}
	return atomicCompare(a, b)
}

// compareExact compares two values of the decimal tower, integers included,
// by value: as doubles only where those are exact enough. A quotient whose
// digits never end (1 div 3) is kept as a ratio, but takes part as the decimal
// it is written as, so that a value compares equal to its own string cast back,
// as for any xs:decimal.
func compareExact(a, b *Atomic) int {
	if fa, ok := exactDouble(a); ok {
		if fb, ok := exactDouble(b); ok {
			return cmp.Compare(fa, fb)
		}
	}
	if ma, sa, ok := a.decFast(); ok {
		if mb, sb, ok := b.decFast(); ok && sa == sb {
			return cmp.Compare(ma, mb)
		}
	}
	// Doubles this far apart are those of numbers in the same order, rounded
	// to the digits written or not.
	fa, fb := a.Float(), b.Float()
	if d := math.Abs(fa - fb); d > 1e-17 && d > 1e-12*math.Max(math.Abs(fa), math.Abs(fb)) && !math.IsInf(d, 0) {
		return cmp.Compare(fa, fb)
	}
	ra, _ := a.ratValue()
	rb, _ := b.ratValue()
	return asPrinted(ra).Cmp(asPrinted(rb))
}

// asPrinted is r as the decimal it is written as.
func asPrinted(r *big.Rat) *big.Rat {
	if _, exact := r.FloatPrec(); exact {
		return r
	}
	p, _ := new(big.Rat).SetString(r.FloatString(repeatingDigits))
	return p
}

// written is a, or for a quotient whose digits never end the decimal it is
// written as: the value the indexes and keys file it under, so that values
// compareExact finds equal are one key.
func (a *Atomic) written() *Atomic {
	if a.T != XSdecimal || a.d == nil {
		return a
	}
	if r := asPrinted(a.d); r != a.d {
		return NewDecimal(r)
	}
	return a
}

// DecimalKey reports whether a is an xs:decimal or xs:integer, and whether
// comparing it as a double compares its value (exactDouble): a host that
// orders numbers by their doubles has to ask CompareAtomic about two that are
// the same double when one is not exact.
func DecimalKey(a *Atomic) (decimal, exact bool) {
	if !isDecimalTower(a.T) {
		return false, false
	}
	_, exact = exactDouble(a)
	return true, exact
}

// isDecimalTower reports whether t is xs:decimal or derived from it.
func isDecimalTower(t AtomType) bool { return t == XSdecimal || isIntegerType(t) }

func atomicCompare(a, b *Atomic) (int, bool) {
	switch {
	case isIntegerType(a.T) && isIntegerType(b.T):
		// Two integers compare exactly, with no float conversion to allocate.
		if x, ok := a.intFast(); ok {
			if y, ok := b.intFast(); ok {
				switch {
				case x < y:
					return -1, true
				case x > y:
					return 1, true
				}
				return 0, true
			}
		}
		return a.bigInt().Cmp(b.bigInt()), true
	case isDecimalTower(a.T) && isDecimalTower(b.T):
		return compareExact(a, b), true
	case a.IsNumeric() && b.IsNumeric():
		fa, fb := a.Float(), b.Float()
		// Numeric promotion: a decimal/integer facing an xs:float is promoted
		// to xs:float, i.e. rounded to single precision, so xs:float(1.01) eq
		// 1.01 holds (a double operand keeps both sides in double).
		if a.T == XSfloat && b.T != XSfloat && b.T != XSdouble {
			fb = float64(float32(fb))
		}
		if b.T == XSfloat && a.T != XSfloat && a.T != XSdouble {
			fa = float64(float32(fa))
		}
		if math.IsNaN(fa) || math.IsNaN(fb) {
			// NaN is unordered: not equal to anything (incl. itself) and has no
			// ordering. Report "not comparable" so callers apply NaN semantics.
			return 0, false
		}
		switch {
		case fa < fb:
			return -1, true
		case fa > fb:
			return 1, true
		default:
			return 0, true
		}
	case a.T == XSboolean && b.T == XSboolean:
		if a.b == b.b {
			return 0, true
		}
		if !a.b {
			return -1, true
		}
		return 1, true
	case isDateTimeType(a.T) && isDateTimeType(b.T):
		switch {
		case a.tmv().Before(b.tmv()):
			return -1, true
		case a.tmv().After(b.tmv()):
			return 1, true
		default:
			return 0, true
		}
	case isDurationType(a.T) && isDurationType(b.T):
		av := float64(a.durv().Months)*2629746 + a.durv().Secs
		bv := float64(b.durv().Months)*2629746 + b.durv().Secs
		switch {
		case av < bv:
			return -1, true
		case av > bv:
			return 1, true
		}
		// op:duration-equal compares the months and the seconds components
		// separately (F&O 3.1 §8.2.5): P1M ne PT2629746S although the folded
		// values coincide. Only eq/ne can see this — an ordering of two
		// durations exists only within one subtype, where one component is 0.
		if am, bm := a.durv().Months, b.durv().Months; am != bm {
			if am < bm {
				return -1, true
			}
			return 1, true
		}
		if as, bs := a.durv().Secs, b.durv().Secs; as != bs {
			if as < bs {
				return -1, true
			}
			return 1, true
		}
		return 0, true
	case (a.T == XSqname || a.T == XSnotation) && a.T == b.T:
		// QNames — and xs:NOTATION, which shares their value space — support
		// only eq/ne: equal iff namespace+local match. The prefix is not part
		// of the value.
		if a.qnv().Space == b.qnv().Space && a.qnv().Local == b.qnv().Local {
			return 0, true
		}
		return 1, true
	case (a.T == XShexBinary || a.T == XSbase64Binary) && a.T == b.T:
		return bytes.Compare(a.binv(), b.binv()), true
	case isComparableAsString(a) && isComparableAsString(b):
		return strings.Compare(a.Lexical(), b.Lexical()), true
	}
	return 0, false
}

// atomicCompareColl is atomicCompare with an optional default-collation
// override for the string-family branch (eq/ne/general comparison honor the
// in-scope default collation, collations-0108/0121..0124); a nil coll keeps
// the plain codepoint comparison for every other type pair.
func atomicCompareColl(a, b *Atomic, coll func(x, y string) int) (int, bool) {
	if coll != nil && isComparableAsString(a) && isComparableAsString(b) {
		return coll(a.Lexical(), b.Lexical()), true
	}
	return atomicCompare(a, b)
}

func isComparableAsString(a *Atomic) bool {
	return isStringType(a.T) || a.T == XSuntypedAtomic || a.T == XSanyURI
}

func applyCmpOp(op string, cmp int) Object {
	switch op {
	case "=":
		return cmp == 0
	case "!=":
		return cmp != 0
	case "<":
		return cmp < 0
	case "<=":
		return cmp <= 0
	case ">":
		return cmp > 0
	case ">=":
		return cmp >= 0
	}
	return false
}

// --- legacy node-set comparison helpers (used by general comparison fast path
// for node operands; kept for the XPath-1.0-style call sites) -----------------

var _ = xmltree.KindElement

// --- general comparison in XPath 1.0 compatibility mode (XPath 3.1 §3.7.2) --

// generalComparisonBC10Op is a general comparison under ctx.BC10 (an
// [xsl:]version below 2.0, see internal/xslt's inBackwardsCompatScope), by the
// rules of XPath 3.1 §3.7.2 in their order: a single xs:boolean makes the other
// operand its effective boolean value; then both are atomized; <, <=, > and >=
// compare every item as an xs:double (fn:number); and so do = and != where one
// item of a pair is numeric. A string is compared with anything else as a
// string, any other pair as without the mode.
//
// This is not quite XPath 1.0, and is not meant to be: true() > number('0.5')
// is false (H.3.1).
func generalComparisonBC10Op(op string, l, r *operand, ctx *Context) (Object, error) {
	// One number against one item (below, without their atoms).
	if x, ok := bc10Num(l); ok {
		if y, ok := bc10One(r); ok {
			return bc10NumCompare(op, x, y), nil
		}
	} else if y, ok := bc10Num(r); ok {
		if x, ok := bc10One(l); ok {
			return bc10NumCompare(op, x, y), nil
		}
	}
	lb, lIsBool := bc10Boolean(l)
	rb, rIsBool := bc10Boolean(r)
	if lIsBool || rIsBool {
		var err error
		if !lIsBool {
			lb, err = EffectiveBoolErr(l.object())
		} else if !rIsBool {
			rb, err = EffectiveBoolErr(r.object())
		}
		if err != nil {
			return nil, err
		}
		return bc10BoolCompare(op, lb, rb), nil
	}
	if v, ok := plainStringGeneral(op, l, r, ctx); ok {
		return v, nil
	}
	equality := op == "=" || op == "!="
	if (!equality || l.count() == 1 && bc10IsNumber(l.at(0)) || r.count() == 1 && bc10IsNumber(r.at(0))) && bc10Plain(l) && bc10Plain(r) {
		return bc10AnyNumbers(op, l, r), nil // the usual operands, without their atoms
	}
	la, err := Atomize(l.object())
	if err != nil {
		return nil, err
	}
	ra, err := Atomize(r.object())
	if err != nil {
		return nil, err
	}
	for i := range la {
		for j := range ra {
			a, b := la[i:i+1], ra[j:j+1]
			var hit bool
			if !equality || a[0].(*Atomic).IsNumeric() || b[0].(*Atomic).IsNumeric() {
				hit = bc10NumCompare(op, bc10Number(a[0]), bc10Number(b[0]))
			} else {
				// A string against anything else is a comparison of strings.
				x, y := a[0].(*Atomic), b[0].(*Atomic)
				if isStringType(x.T) && !isStringType(y.T) && y.T != XSuntypedAtomic {
					b = Sequence{NewString(y.Lexical())}
				} else if isStringType(y.T) && !isStringType(x.T) && x.T != XSuntypedAtomic {
					a = Sequence{NewString(x.Lexical())}
				}
				var v Object
				if v, err = generalComparisonItems(op, a, b, ctx); err == nil {
					hit = v.(bool)
				}
			}
			if err != nil || hit {
				return hit, err
			}
		}
	}
	return false, nil
}

// bc10Num returns the value of an operand that is one number.
func bc10Num(o *operand) (float64, bool) {
	switch v := o.v.(type) {
	case float64:
		return v, true
	case *Atomic:
		if v.IsNumeric() {
			return v.Float(), true
		}
	}
	return 0, false
}

// bc10One is bc10Number of an operand that is one number or one plain node.
func bc10One(o *operand) (float64, bool) {
	if !o.isNodes {
		return bc10Num(o)
	}
	if len(o.nodes) != 1 || o.nodes[0] == nil || o.nodes[0].RealItem() != nil || !o.nodes[0].Untyped() {
		return 0, false
	}
	return doubleOrNaN(o.nodes[0].StringValue()), true
}

// bc10Boolean returns the value of an operand that is a single xs:boolean.
func bc10Boolean(o *operand) (value, ok bool) {
	if o.isNodes || o.count() != 1 {
		return false, false
	}
	switch v := o.at(0).(type) {
	case bool:
		return v, true
	case *Atomic:
		if v.T == XSboolean {
			return ToBool(v), true
		}
	}
	return false, false
}

// bc10Number is fn:number of an atomic item or an untyped node.
func bc10Number(it Item) float64 {
	switch v := it.(type) {
	case float64, bool:
		return ToNumber(v)
	case string:
		return doubleOrNaN(v)
	case *xmltree.Node:
		return doubleOrNaN(v.StringValue())
	case *Atomic:
		switch {
		case v.IsNumeric():
			return v.Float()
		case v.T == XSboolean:
			return ToNumber(ToBool(v))
		case v.T == XSuntypedAtomic, isStringType(v.T):
			return doubleOrNaN(v.Lexical())
		}
	}
	return math.NaN()
}

func doubleOrNaN(s string) float64 {
	if f, ok := doubleOfLexical(s); ok {
		return f
	}
	return math.NaN()
}

// bc10Plain reports whether bc10Number reads o's items as they are: atomic
// items and nodes without a type.
func bc10Plain(o *operand) bool {
	for i, n := 0, o.count(); i < n; i++ {
		switch v := o.at(i).(type) {
		case *xmltree.Node:
			if v == nil || !v.Untyped() {
				return false
			}
		case *Atomic, string, float64, bool:
		default:
			return false
		}
	}
	return true
}

// bc10AnyNumbers compares as numbers every item of l with every item of r.
func bc10AnyNumbers(op string, l, r *operand) bool {
	nr := r.count()
	for i, nl := 0, l.count(); i < nl && nr > 0; i++ {
		x := bc10Number(l.at(i))
		for j := 0; j < nr; j++ {
			if bc10NumCompare(op, x, bc10Number(r.at(j))) {
				return true
			}
		}
	}
	return false
}

func bc10IsNumber(it Item) bool {
	switch v := it.(type) {
	case float64:
		return true
	case *Atomic:
		return v.IsNumeric()
	}
	return false
}

// bc10NumCompare compares two float64s per IEEE 754 — Go's own NaN semantics
// (every comparison false except !=, which is true) already match what
// XPath 1.0 requires, with no extra casing needed.
func bc10NumCompare(op string, a, b float64) bool {
	switch op {
	case "=":
		return a == b
	case "!=":
		return a != b
	case "<":
		return a < b
	case "<=":
		return a <= b
	case ">":
		return a > b
	case ">=":
		return a >= b
	}
	return false
}

// bc10BoolCompare compares two bools via the numeric encoding (false=0,
// true=1), which gives = and != their obvious meaning and a well-defined
// (if rarely-exercised) ordering for the relational operators.
func bc10BoolCompare(op string, a, b bool) bool {
	af, bf := 0.0, 0.0
	if a {
		af = 1
	}
	if b {
		bf = 1
	}
	return bc10NumCompare(op, af, bf)
}

// generateIDComparison answers generate-id(A) = generate-id(B) (and !=, eq,
// ne) without the two id strings: an id is built from a node's tree root,
// document order and, for a namespace node, its prefix, so two ids are
// equal exactly when those are (sameGenerateID), and the id of an empty
// argument, "", equals only another empty one. ok is false, and the
// comparison then runs as written, whenever anything is out of the
// ordinary — a default collation, an argument that fails to evaluate or
// is not a node, several nodes outside 1.0 compatibility mode, no context
// node — so every error and every other case stays the functions' own.
// Muenchian grouping, generate-id(.) = generate-id(key('k', x)[1]), is
// written this way in nearly every XSLT 1.0 stylesheet that groups.
func generateIDComparison(n *CompareExpr, ctx *Context) (Object, bool) {
	if ctx == nil || ctx.DefaultCollation != nil {
		return nil, false
	}
	a, aEmpty, ok := generateIDNode(n.L.(*FuncCall), ctx)
	if !ok {
		return nil, false
	}
	b, bEmpty, ok := generateIDNode(n.R.(*FuncCall), ctx)
	if !ok {
		return nil, false
	}
	var eq bool
	switch {
	case aEmpty || bEmpty:
		eq = aEmpty && bEmpty
	default:
		eq = sameGenerateID(a, b)
	}
	if n.Op == "!=" || n.Op == "ne" {
		return !eq, true
	}
	return eq, true
}

// generateIDNode is the node a generate-id call's argument denotes (empty
// for the empty sequence), as fnGenerateID reads it; ok is false where that
// function would do anything else.
func generateIDNode(fc *FuncCall, ctx *Context) (n *xmltree.Node, empty, ok bool) {
	if len(fc.Args) == 0 {
		if ctx.Node == nil || ctx.Node.SynthCtx() { // no node: the function's error
			return nil, false, false
		}
		return ctx.Node, false, true
	}
	ns, v, isPath, err := evalNodes(fc.Args[0], ctx)
	if !isPath {
		v, err = evalExpr(fc.Args[0], ctx)
	}
	if err != nil {
		return nil, false, false
	}
	if isPath && v == nil {
		if len(ns) == 0 {
			return nil, true, true
		}
		if len(ns) > 1 && !ctx.BC10 {
			return nil, false, false
		}
		return ns[0], false, true
	}
	count := itemCount(v)
	if count == 0 {
		return nil, true, true
	}
	nd, isNode := itemAt(v, 0).(*xmltree.Node)
	if !isNode || (count > 1 && !ctx.BC10) {
		return nil, false, false
	}
	return nd, false, true
}

// sameGenerateID reports whether two nodes have the same generate-id: the
// same node, or (a constructed tree numbers every node 0) the same order,
// root and namespace-node prefix. The order is compared first: it differs
// for any two nodes of a parsed tree, and the root is a walk to the top.
func sameGenerateID(a, b *xmltree.Node) bool {
	if a == b {
		return true
	}
	if a.Order() != b.Order() || a.Root() != b.Root() {
		return false
	}
	aNS, bNS := a.Kind == xmltree.KindNamespace, b.Kind == xmltree.KindNamespace
	if aNS != bNS {
		return false
	}
	return !aNS || a.Local() == b.Local()
}

// typedNumbers answers a value or general comparison of one node that is annotated
// as an xs:integer or xs:decimal with another such node or a number of these types,
// @qty le 9 in a schema's assertion, from what is written: no atom is made. ok is
// false for anything else, for errors too (TestTypedNumbersMatchAtoms).
func typedNumbers(op string, l, r *operand) (Object, bool) {
	if !l.isNodes && !r.isNodes {
		return nil, false
	}
	lm, ls, ok := l.decimal()
	if !ok {
		return nil, false
	}
	rm, rs, ok := r.decimal()
	if !ok {
		return nil, false
	}
	if max(ls, rs) >= len(pow10i64) {
		return nil, false
	}
	if ls < rs {
		lm, ok = mulInt64(lm, pow10i64[rs-ls])
	} else if rs < ls {
		rm, ok = mulInt64(rm, pow10i64[ls-rs])
	}
	if !ok {
		return nil, false
	}
	return compared(op, lm, rm), true
}

// decimal is the operand's one value, m / 10^s, if it is an integer or decimal.
func (o *operand) decimal() (m int64, s int, ok bool) {
	if !o.isNodes {
		a, _ := o.v.(*Atomic)
		if a == nil {
			return 0, 0, false
		}
		if a.T == XSdecimal {
			return a.decFast()
		}
		if a.T != XSinteger {
			return 0, 0, false
		}
		m, ok = a.intFast()
		return m, 0, ok
	}
	if len(o.nodes) != 1 {
		return 0, 0, false
	}
	n := o.nodes[0]
	if n == nil || n.TypeAnno() == 0 || n.RealItem() != nil || n.Nilled() || n.ListTyped() {
		return 0, 0, false
	}
	t := AtomType(n.TypeAnno())
	if t != XSdecimal && !isIntegerType(t) {
		return 0, 0, false
	}
	m, s, ok = plainDecimal(xmltree.TrimSpace(n.StringValue()))
	if ok && t != XSdecimal {
		ok = s == 0 && (t == XSinteger || int64InRange(m, t))
	}
	return m, s, ok
}

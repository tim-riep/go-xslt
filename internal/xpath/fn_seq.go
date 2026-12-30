package xpath

import (
	"fmt"
	"math"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

func init() {
	coreFuncs["insert-before"] = sqInsertBefore
	coreFuncs["remove"] = sqRemove
	coreFuncs["unordered"] = sqUnordered
	coreFuncs["zero-or-one"] = sqZeroOrOne
	coreFuncs["one-or-more"] = sqOneOrMore
	coreFuncs["exactly-one"] = sqExactlyOne
	coreFuncs["deep-equal"] = sqDeepEqual
}

// sqToInt converts an Object to an int (truncating toward zero). A number that
// is no int, or no place in anything, becomes one farther than every place: the
// conversion of a float64 out of range is a different one on every platform.
func sqToInt(o Object) int {
	f := ToNumber(o)
	if math.IsNaN(f) {
		return 0
	}
	return int(min(max(f, -farPosition), farPosition))
}

// sqIntegerArg reads a $position as xs:integer argument under the function
// conversion rules: integer-family atomics pass, nodes and xs:untypedAtomic
// cast to xs:integer, and any other atomic type — a decimal, double or string
// — is XPTY0004 (K-SeqRemoveFunc-25..27: remove(1 to 10, 1.0) / "1").
func sqIntegerArg(fn string, o Object) (int, error) {
	it, n, err := atomizeOperand(o)
	if err != nil {
		return 0, err
	}
	if n != 1 {
		return 0, fmt.Errorf("err:XPTY0004: %s: position must be a single xs:integer, got %d items", fn, n)
	}
	return arrayPosition(fn, it)
}

// arrayPosition is sqIntegerArg for one atomized item, or for the number that a
// lookup's key specifier ?N is parsed into, a plain float64.
func arrayPosition(fn string, it Item) (int, error) {
	switch v := it.(type) {
	case *Atomic:
		if isIntegerType(v.T) {
			return sqToInt(v), nil
		}
		if v.T != XSuntypedAtomic {
			return 0, fmt.Errorf("err:XPTY0004: %s: position must be xs:integer, got %s", fn, v.T)
		}
		iv, err := CastTo(v, XSinteger)
		if err != nil {
			return 0, err
		}
		return sqToInt(iv), nil
	case string:
		return 0, fmt.Errorf("err:XPTY0004: %s: position must be xs:integer, got xs:string", fn)
	case bool:
		return 0, fmt.Errorf("err:XPTY0004: %s: position must be xs:integer, got xs:boolean", fn)
	}
	return sqToInt(it), nil
}

// fn:insert-before($target, $position as xs:integer, $inserts)
// Inserts the items of $inserts into $target before the item at $position
// (1-based). Positions <= 1 insert at the start; positions > length append.
func sqInsertBefore(ctx *Context, args []Object) (Object, error) {
	target := arg(args, 0)
	n := itemCount(target)
	// $position is exactly one xs:integer (K-SeqInsertBeforeFunc-4: () is
	// XPTY0004).
	pos, err := sqIntegerArg("insert-before", arg(args, 1))
	if err != nil {
		return nil, err
	}
	inserts := Items(arg(args, 2))

	if pos < 1 {
		pos = 1
	}
	if pos > n+1 {
		pos = n + 1
	}
	// 1-based -> 0-based index of the item to insert before.
	idx := pos - 1

	if n >= growMin && len(inserts) <= n && ctx != nil && ctx.ArgStack != nil && (idx == 0 || idx == n) {
		front, back := inserts, []Item(nil)
		if idx == n {
			front, back = back, front
		}
		if v, ok := ctx.ArgStack.joinSequence(front, target, back); ok {
			return v, nil
		}
	}
	items := Items(target)
	out := make([]Item, 0, n+len(inserts))
	out = append(out, items[:idx]...)
	out = append(out, inserts...)
	out = append(out, items[idx:]...)
	return FromItems(out), nil
}

// fn:remove($target, $position as xs:integer)
// Removes the item at $position (1-based). Out-of-range positions are no-ops.
func sqRemove(ctx *Context, args []Object) (Object, error) {
	src := arg(args, 0)
	pos, err := sqIntegerArg("remove", arg(args, 1))
	if err != nil {
		return nil, err
	}

	if n := itemCount(src); n > 1 && (pos == 1 || pos == n) {
		if pos == 1 {
			return itemRange(ctx, src, 1, n), nil
		}
		return itemRange(ctx, src, 0, n-1), nil
	}
	target := Items(src)
	if pos < 1 || pos > len(target) {
		return FromItems(append([]Item(nil), target...)), nil
	}
	idx := pos - 1
	out := make([]Item, 0, len(target)-1)
	out = append(out, target[:idx]...)
	out = append(out, target[idx+1:]...)
	return FromItems(out), nil
}

// fn:unordered($seq) returns the sequence as-is.
func sqUnordered(ctx *Context, args []Object) (Object, error) {
	return FromItems(Items(arg(args, 0))), nil
}

// fn:zero-or-one($seq) returns the sequence if it has 0 or 1 items,
// otherwise raises err:FORG0003.
func sqZeroOrOne(ctx *Context, args []Object) (Object, error) {
	items := Items(arg(args, 0))
	if len(items) > 1 {
		return nil, fmt.Errorf("err:FORG0003: fn:zero-or-one called with a sequence containing more than one item")
	}
	return FromItems(items), nil
}

// fn:one-or-more($seq) returns the sequence if it has at least 1 item,
// otherwise raises err:FORG0004.
func sqOneOrMore(ctx *Context, args []Object) (Object, error) {
	items := Items(arg(args, 0))
	if len(items) == 0 {
		return nil, fmt.Errorf("err:FORG0004: fn:one-or-more called with a sequence containing no items")
	}
	return FromItems(items), nil
}

// fn:exactly-one($seq) returns the sequence if it has exactly 1 item,
// otherwise raises err:FORG0005.
func sqExactlyOne(ctx *Context, args []Object) (Object, error) {
	items := Items(arg(args, 0))
	if len(items) != 1 {
		return nil, fmt.Errorf("err:FORG0005: fn:exactly-one called with a sequence not containing exactly one item")
	}
	return FromItems(items), nil
}

// deepEq carries the collation of one fn:deep-equal call, applied to every
// string comparison it makes (atomic values, text/comment/PI content and
// attribute values). A nil coll is the default codepoint collation.
type deepEq struct {
	depth int   // of the arrays and maps around the items compared
	deep  *bool // set where that is more than maxValueDepth
	coll  func(a, b string) int
}

// strEq compares two strings under the call's collation.
func (d deepEq) strEq(a, b string) bool {
	if d.coll == nil {
		return a == b
	}
	return d.coll(a, b) == 0
}

// fn:deep-equal($a, $b, $collation?) compares two sequences item-by-item.
func sqDeepEqual(ctx *Context, args []Object) (Object, error) {
	deep := false
	d := deepEq{deep: &deep}
	if len(args) >= 3 {
		coll, err := collationArg(ctx, args[2])
		if err != nil {
			return nil, err
		}
		d.coll = coll
	} else {
		d.coll = ctxCollation(ctx)
	}
	a := Items(arg(args, 0))
	b := Items(arg(args, 1))
	// Function items have no equality: FOTY0015 (inline-fn-029).
	if has := sqHasFunctionItem(a, 1) || sqHasFunctionItem(b, 1); has {
		return nil, fmt.Errorf("err:FOTY0015: fn:deep-equal cannot compare function items")
	}
	eq := d.items(a, b)
	if deep {
		return nil, errValueDepth()
	}
	return NewBool(eq), nil
}

// sqHasFunctionItem reports whether a function item occurs anywhere in the
// items, including inside array members and map values.
func sqHasFunctionItem(items []Item, depth int) bool {
	if depth > maxValueDepth {
		return false // (the comparison reports it)
	}
	for _, it := range items {
		switch v := it.(type) {
		case *Function:
			return true
		case *Array:
			for _, m := range v.Members() {
				if sqHasFunctionItem(Items(m), depth+1) {
					return true
				}
			}
		case *Map:
			found := false
			v.Range(func(_ Item, val Object) bool {
				found = sqHasFunctionItem(Items(val), depth+1)
				return !found
			})
			if found {
				return true
			}
		}
	}
	return false
}

// items reports whether two item sequences are deep-equal.
func (d deepEq) items(a, b []Item) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !d.item(a[i], b[i]) {
			return false
		}
	}
	return true
}

// item reports whether two items are deep-equal.
func (d deepEq) item(a, b Item) bool {
	an, aIsNode := a.(*xmltree.Node)
	bn, bIsNode := b.(*xmltree.Node)
	if aIsNode != bIsNode {
		return false
	}
	if aIsNode {
		return d.node(an, bn)
	}
	// Maps: same keys (order-insensitive) with deep-equal values. Arrays:
	// deep-equal members in order.
	if d.depth++; d.depth > maxValueDepth {
		*d.deep = true
		return false
	}
	if am, ok := a.(*Map); ok {
		bm, ok := b.(*Map)
		if !ok || am.Size() != bm.Size() {
			return false
		}
		eq := true
		am.Range(func(k Item, av Object) bool {
			eq = bm.Contains(k) && d.items(Items(av), Items(bm.Get(k)))
			return eq
		})
		return eq
	}
	if aar, ok := a.(*Array); ok {
		bar, ok := b.(*Array)
		if !ok || aar.Size() != bar.Size() {
			return false
		}
		am, bm := aar.Members(), bar.Members()
		for i := range am {
			if !d.items(Items(am[i]), Items(bm[i])) {
				return false
			}
		}
		return true
	}
	if _, ok := b.(*Map); ok {
		return false
	}
	if _, ok := b.(*Array); ok {
		return false
	}
	// Atomic comparison via typed value. Unlike eq, NaN is deep-equal to NaN
	// (K-SeqDeepEqualFunc-8..11), and strings compare under the collation
	// (K-SeqDeepEqualFunc-64).
	aa, errA := sqAtomicOf(a)
	bb, errB := sqAtomicOf(b)
	if errA != nil || errB != nil || aa == nil || bb == nil {
		return false
	}
	if atomIsNaN(aa) && atomIsNaN(bb) {
		return true
	}
	if d.coll != nil && isComparableAsString(aa) && isComparableAsString(bb) {
		return d.strEq(aa.Lexical(), bb.Lexical())
	}
	if cmpTypeError("=", aa, bb) != nil {
		return false // a date is no dateTime, whatever instant it starts at
	}
	cmp, ok := atomicCompare(aa, bb)
	return ok && cmp == 0
}

// atomIsNaN reports whether an atomic is a float/double NaN.
func atomIsNaN(a *Atomic) bool {
	return (a.T == XSdouble || a.T == XSfloat) && math.IsNaN(a.f)
}

// sqAtomicOf coerces an item to a single *Atomic via fn:data semantics.
func sqAtomicOf(it Item) (*Atomic, error) {
	if a, ok := it.(*Atomic); ok {
		return a, nil
	}
	atoms, err := Atomize(it)
	if err != nil {
		return nil, err
	}
	if len(atoms) != 1 {
		return nil, fmt.Errorf("err:FORG0001: expected a single atomic value")
	}
	a, ok := atoms[0].(*Atomic)
	if !ok {
		return nil, fmt.Errorf("err:FORG0001: expected a single atomic value")
	}
	return a, nil
}

// node compares two nodes by kind, name and string value, recursing into
// element children.
func (d deepEq) node(a, b *xmltree.Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Kind != b.Kind {
		return false
	}
	if a.Local() != b.Local() || a.Space() != b.Space() {
		return false
	}
	switch a.Kind {
	case xmltree.KindDocument, xmltree.KindElement:
		if !d.attrs(a, b) {
			return false
		}
		ac := sqContentChildren(a)
		bc := sqContentChildren(b)
		if len(ac) != len(bc) {
			return false
		}
		for i := range ac {
			if !d.node(ac[i], bc[i]) {
				return false
			}
		}
		return true
	default:
		return d.strEq(a.StringValue(), b.StringValue())
	}
}

// sqContentChildren returns the child nodes that participate in deep-equal
// content comparison: $n/(*|text()) (F&O 3.1 §14.2.3) — comments and
// processing instructions among the children are not compared.
func sqContentChildren(n *xmltree.Node) []*xmltree.Node {
	out := make([]*xmltree.Node, 0, len(n.Children))
	for _, c := range n.Children {
		switch c.Kind {
		case xmltree.KindElement, xmltree.KindText:
			out = append(out, c)
		}
	}
	return out
}

// attrs compares the attribute sets of two element nodes, ignoring order.
func (d deepEq) attrs(a, b *xmltree.Node) bool {
	if len(a.Attrs) != len(b.Attrs) {
		return false
	}
	for _, aa := range a.Attrs {
		found := false
		for _, ba := range b.Attrs {
			if aa.Local() == ba.Local() && aa.Space() == ba.Space() {
				if !d.strEq(aa.Value, ba.Value) {
					return false
				}
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

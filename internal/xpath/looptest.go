package xpath

import (
	"cmp"
	"math"
	"strings"
	"sync/atomic"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// $rows[@k = max($rows/@k)], i[@type = $t and not(@old = 'yes')], $s[. lt
// $pivot], *[count(. | $set) = count($set)]: most predicates compare something
// of the item with a value that is the same for every item. A loopTest is what
// a loop over items makes of its predicate: such a value is evaluated once,
// for the first item that asks for it, and where the item's side is an
// attribute, a child element, the item itself or its name, the comparison is
// made on the strings or numbers without evaluating an expression at all.
//
// Only a comparison whose answer is certain is made this way. Whatever could
// be an error, or compares by a rule of its own — a date, an xs:float, a typed
// node, an untyped value that is no number beside a number — is evaluated as
// written, for that item.

// loopTestMin is the number of items from which a loop prepares its predicate.
const loopTestMin = 4

// maxLoopNodes bounds the size of a prepared predicate.
const maxLoopNodes = 12

// loopTest is a predicate prepared for one loop. nodes[0] is the whole of it.
type loopTest struct {
	nodes [maxLoopNodes]loopNode
	n     int
	dirty bool     // the last item's context has been evaluated with
	ctx   *Context // the loop's own: what the namespaces and variables are
}

// loopKind says how a loopNode is decided.
type loopKind uint8

const (
	loopExpr   loopKind = iota // e's effective boolean value
	loopAnd                    // of nodes l and r
	loopOr                     // of nodes l and r
	loopNot                    // of node l
	loopExists                 // whether the item has the key
	loopIn                     // whether the item is one of other's nodes
	loopComp                   // key op other
	loopText                   // contains, starts-with or ends-with
)

// loopKey is what a loopNode reads of the item.
type loopKey uint8

const (
	keyExpr  loopKey = iota // the value of the expression key
	keySelf                 // .
	keyAttr                 // @a
	keyChild                // a
	keyName                 // name()
	keyLocal                // local-name()
	keyMap                  // ?a
	keyUnion                // count(. | X), X in set
)

type loopNode struct {
	kind  loopKind
	l, r  int8
	key   loopKey
	num   bool // the key's fn:number
	right bool // the operand that does not read the focus is the right one
	value bool // a value comparison
	one   bool // of loopIn: ". is X", for which X is one node at most
	done  bool // val and what is made of it are there
	bool1 bool // val is one xs:boolean under 1.0 behavior: evaluated as written
	class byte // of val: 's' strings, 'n' numbers, 0 anything else
	cast  bool // val is untyped, and nums its values as doubles too
	order bool // an ordering under 1.0 behavior: of the numbers both sides are

	op    string // a general comparison's symbol, or the function's name
	name  Item   // of ?name
	e     Expr   // the whole, as written
	keyE  Expr
	other Expr
	set   Expr // X of keyUnion
	m     stepMatcher

	val      Object
	strs     []string
	nums     []float64
	strSet   map[string]struct{}
	members  nodeLookup
	setDone  bool
	setCount int
}

// loopForm is embedded in the expressions that may compare the item with a
// value that does not read it: which operand that is, once decided.
type loopForm struct{ form atomic.Uint32 }

const (
	loopNone  = 1 + iota // undecided is 0
	loopRight            // the right operand does not read the focus
	loopLeft             // the left one
)

// disableLoopTest turns prepared predicates off, for the differential test.
var disableLoopTest bool

// newLoopTest prepares pred for a loop; nil when that would gain nothing.
func newLoopTest(pred Expr, ctx *Context) *loopTest {
	s := ctx.ArgStack
	if s == nil || disableLoopTest || ctx.PatternTop != nil || ctx.DefaultCollation != nil {
		return nil
	}
	switch v := pred.(type) {
	case *CompareExpr:
		if v.Kind == compNode && v.Op != "is" || v.genID || v.form.Load() == loopNone {
			return nil
		}
	case *BinaryExpr:
		if v.Op != "and" && v.Op != "or" {
			return nil
		}
	case *IntersectExceptExpr:
	case *FuncCall:
		if v.Prefix != "" || !loopCall(v.Local) {
			return nil
		}
	default:
		return nil
	}
	var t *loopTest
	if l := len(s.loops); l > 0 {
		t = s.loops[l-1]
		s.loops = s.loops[:l-1]
	} else {
		t = new(loopTest)
	}
	t.ctx = ctx
	if _, worth, ok := t.prepare(pred); !ok || !worth {
		s.giveLoop(t)
		return nil
	}
	return t
}

func loopCall(local string) bool {
	switch local {
	case "not", "exists", "boolean", "empty", "contains", "starts-with", "ends-with":
		return true
	}
	return false
}

// giveLoop takes a loop's test back, cleared so that it keeps nothing alive.
func (s *ArgStack) giveLoop(t *loopTest) {
	if t != nil {
		for i := range t.nodes[:t.n] {
			n := &t.nodes[i]
			strs, nums := n.strs, n.nums
			clear(strs)
			*n = loopNode{strs: strs[:0], nums: nums[:0]}
		}
		t.n, t.ctx, t.dirty = 0, nil, false
		s.loops = append(s.loops, t)
	}
}

// prepare makes the nodes of e and returns the place of its first; worth is
// whether something of e is decided better than by evaluating it, ok false
// when e is too large.
func (t *loopTest) prepare(e Expr) (at int8, worth, ok bool) {
	if t.n == maxLoopNodes {
		return 0, false, false
	}
	at = int8(t.n)
	n := &t.nodes[at]
	t.n++
	n.e = e
	switch v := e.(type) {
	case *BinaryExpr:
		if v.Op == "and" || v.Op == "or" {
			l, lw, ok := t.prepare(v.L)
			if !ok {
				return 0, false, false
			}
			r, rw, ok := t.prepare(v.R)
			if n.kind = loopAnd; v.Op == "or" {
				n.kind = loopOr
			}
			n.l, n.r = l, r
			return at, lw || rw, ok
		}
	case *CompareExpr:
		if v.Kind != compNode && !v.genID {
			return at, t.compare(n, v), true
		}
		if v.Kind == compNode && v.Op == "is" {
			form := v.form.Load()
			if form == 0 {
				if form = loopNone; isSelf(v.L) || isSelf(v.R) {
					form = t.formOf(v.L, v.R)
				}
				v.form.Store(form)
			}
			if form == loopNone {
				return at, false, true
			}
			n.kind, n.set, n.one = loopIn, v.R, true
			if form == loopLeft {
				n.set = v.L
			}
			return at, true, true
		}
	case *IntersectExceptExpr:
		if v.Op == "intersect" && isSelf(v.L) && focusFree(v.R, t.ctx) {
			n.kind, n.set = loopIn, v.R
			return at, true, true
		}
	case *FuncCall:
		if v.Prefix != "" || !loopCall(v.Local) {
			break
		}
		switch v.Local {
		case "contains", "starts-with", "ends-with":
			if len(v.Args) != 2 {
				break
			}
			form := v.loop.Load()
			if form == 0 {
				form = t.formOf(v.Args[0], v.Args[1])
				v.loop.Store(form)
			}
			if form == loopNone {
				break
			}
			n.kind, n.op = loopText, v.Local
			return at, t.operands(n, form, v.Args[0], v.Args[1]), true
		default:
			if len(v.Args) != 1 {
				break
			}
			// An argument that is a sequence of anything but nodes is given
			// to exists() and empty() as it is.
			arg := v.Args[0]
			if v.Local == "exists" || v.Local == "empty" {
				if _, isSet := arg.(*IntersectExceptExpr); !isSet && !t.has(arg) {
					break
				}
			}
			if v.Local == "exists" || v.Local == "boolean" {
				t.n-- // the argument's own node says it
				return t.prepare(arg)
			}
			l, worth, ok := t.prepare(arg)
			n.kind, n.l = loopNot, l
			return at, worth, ok
		}
	case *PathExpr:
		if t.keyOf(n, e) && !n.num && (n.key == keyAttr || n.key == keyChild) {
			n.kind = loopExists
			return at, true, true
		}
		n.key, n.num = keyExpr, false
	}
	return at, false, true
}

// has reports whether e is a key an item has or has not.
func (t *loopTest) has(e Expr) bool {
	var n loopNode
	return t.keyOf(&n, e) && !n.num && (n.key == keyAttr || n.key == keyChild)
}

func isSelf(e Expr) bool {
	switch v := e.(type) {
	case *ContextItemExpr:
		return true
	case *PathExpr:
		if v.Start != nil || v.Absolute || len(v.Steps) != 1 {
			return false
		}
		s := v.Steps[0]
		return s.Postfix == nil && s.Axis == "self" && s.Test.Kind == testNode && !s.Test.TypedElem && len(s.Preds) == 0
	}
	return false
}

// formOf decides which of two operands does not read the focus.
func (t *loopTest) formOf(l, r Expr) uint32 {
	switch {
	case focusFree(r, t.ctx):
		if focusFree(l, t.ctx) {
			return loopNone // (constPred's)
		}
		return loopRight
	case focusFree(l, t.ctx):
		return loopLeft
	}
	return loopNone
}

// compare makes n the comparison v and reports whether that gains anything.
func (t *loopTest) compare(n *loopNode, v *CompareExpr) bool {
	form := v.form.Load()
	if form == 0 {
		form = t.formOf(v.L, v.R)
		v.form.Store(form)
	}
	if form == loopNone {
		return false
	}
	n.kind, n.op, n.value = loopComp, v.Op, v.Kind == compValue
	if n.value {
		n.op = valueOpToSym(v.Op)
	}
	if form == loopLeft {
		n.op = swapOp(n.op)
	}
	n.order = t.ctx.BC10 && !n.value && n.op != "=" && n.op != "!="
	return t.operands(n, form, v.L, v.R)
}

func (t *loopTest) operands(n *loopNode, form uint32, l, r Expr) bool {
	n.keyE, n.other, n.right = l, r, true
	if form == loopLeft {
		n.keyE, n.other, n.right = r, l, false
	}
	if t.keyOf(n, n.keyE) {
		return true
	}
	// The operand is evaluated for every item: what is gained is the other
	// one, when that is more than looking a variable up.
	switch o := n.other.(type) {
	case *LiteralExpr, *VarRef:
		return false
	case *FuncCall:
		return len(o.Args) > 0
	}
	return true
}

// keyOf notes in n what e reads of the item, when it is one of the loopKeys.
func (t *loopTest) keyOf(n *loopNode, e Expr) bool {
	switch v := e.(type) {
	case *ContextItemExpr:
		n.key = keySelf
		return true
	case *PathExpr:
		if isSelf(v) {
			n.key = keySelf
			return true
		}
		if v.Start != nil || v.Absolute || len(v.Steps) != 1 {
			return false
		}
		s := v.Steps[0]
		if s.Postfix != nil || s.Fuse != nil || len(s.Preds) > 0 || s.Test.Kind != testName || !lazyStep(s, t.ctx) {
			return false
		}
		switch s.Axis {
		case "attribute":
			n.key = keyAttr
		case "child":
			n.key = keyChild
		default:
			return false
		}
		var err error
		if n.m, err = newStepMatcher(s, t.ctx, nil); err != nil {
			n.key = keyExpr // (the evaluation raises it)
		}
		return err == nil
	case *LookupExpr:
		lit, ok := v.Key.(*LiteralExpr)
		if v.Wild || !ok || !isSelf(v.Base) {
			return false
		}
		if _, ok = lit.Val.(string); ok {
			n.key, n.name = keyMap, lit.Val
		}
		return ok
	case *FuncCall:
		if v.Prefix != "" {
			return false
		}
		switch {
		case v.Local == "name" && len(v.Args) == 0:
			n.key = keyName
		case v.Local == "local-name" && len(v.Args) == 0:
			n.key = keyLocal
		case v.Local == "number" && len(v.Args) <= 1:
			if len(v.Args) == 0 {
				n.key = keySelf
			} else if !t.keyOf(n, v.Args[0]) || n.num || n.key == keyUnion {
				n.key, n.num = keyExpr, false
				return false
			}
			n.num = true
		case v.Local == "count" && len(v.Args) == 1:
			u, ok := v.Args[0].(*UnionExpr)
			if !ok {
				return false
			}
			switch {
			case isSelf(u.L) && focusFree(u.R, t.ctx):
				n.set = u.R
			case isSelf(u.R) && focusFree(u.L, t.ctx):
				n.set = u.L
			default:
				return false
			}
			n.key = keyUnion
		default:
			return false
		}
		return true
	}
	return false
}

// nan is xs:double NaN: number() of what is no number.
var nan = math.NaN()

// holds decides the predicate for the item sub is focused on, which is no
// carrier (isCarrier): that is told apart by the loops, whose predicate may
// then be a position.
func (t *loopTest) holds(sub *Context) (bool, error) { return t.eval(0, sub) }

func (t *loopTest) value(e Expr, sub *Context) (Object, error) {
	t.dirty = true
	return evalExpr(e, sub)
}

func (t *loopTest) eval(at int8, sub *Context) (bool, error) {
	n := &t.nodes[at]
	switch n.kind {
	case loopAnd, loopOr:
		l, err := t.eval(n.l, sub)
		if err != nil {
			if !sub.BC10 && ValueError(err) { // as decidedByRight
				if r, rerr := t.eval(n.r, sub); rerr == nil && r == (n.kind == loopOr) {
					return r, nil
				}
			}
			return false, err
		}
		if l == (n.kind == loopOr) {
			return l, nil
		}
		return t.eval(n.r, sub)
	case loopNot:
		v, err := t.eval(n.l, sub)
		return !v, err
	case loopExists:
		if nd := sub.Node; nd != nil {
			list := nd.Children
			if n.key == keyAttr {
				list = nd.Attrs
			}
			for _, c := range list {
				if n.m.match(c) {
					return true, nil
				}
			}
			return false, nil
		}
	case loopIn:
		if sub.Node != nil {
			ok, err := t.members(n, sub)
			if err != nil {
				return false, err
			}
			if ok && !(n.one && n.setCount > 1) {
				return n.members.holds(sub.Node), nil
			}
		}
	case loopComp, loopText:
		if !n.done {
			v, err := t.value(n.other, sub)
			if err != nil {
				return false, err
			}
			n.setValue(v)
			n.keepLong(v)
			if sub.BC10 && itemCount(v) == 1 {
				_, n.bool1 = bc10Boolean(&operand{v: v})
			}
		}
		if n.bool1 { // it makes the item's side a boolean, also where that is empty
			break
		}
		if hit, ok, err := t.decide(n, sub); ok || err != nil {
			return hit, err
		}
	}
	t.dirty = true
	return evalBool(n.e, sub)
}

// theOne gives the nodes of ns that are X, for a whole predicate ". is X" that one item has
// been asked: the comparison is one of addresses. ok is false where it might not be.
func (t *loopTest) theOne(ns NodeSet, ctx *Context) (found NodeSet, ok bool, err error) {
	n := &t.nodes[0]
	if n.kind != loopIn || n.setCount != 1 || n.members.ns[0].Kind == xmltree.KindNamespace {
		return nil, false, nil // (a namespace node may be there twice, sameNode)
	}
	x := n.members.ns[0]
	for i, nd := range ns {
		if i&1023 == 0 {
			if err := ctx.poll(); err != nil {
				return nil, false, err
			}
		}
		if nd == x {
			found = append(found, nd)
		} else if nd.Kind == xmltree.KindText && isCarrier(nd) {
			return nil, false, nil // (no node)
		}
	}
	return found, true, nil
}

// members evaluates the set of n; ok is false when it is not one of nodes.
func (t *loopTest) members(n *loopNode, sub *Context) (ok bool, err error) {
	if !n.setDone {
		v, err := t.value(n.set, sub)
		if err != nil {
			return false, err
		}
		ns, isNodes := v.(NodeSet)
		if nd, isNode := v.(*xmltree.Node); isNode {
			ns, isNodes = NodeSet{nd}, true
		}
		if seq, isSeq := v.(Sequence); isSeq && len(seq) == 0 {
			isNodes = true
		}
		n.setDone, n.setCount = true, -1
		if isNodes && sub.ArgStack.noCarriers(ns) {
			n.members = newNodeLookup(ns)
			if len(ns) < 2 || n.members.ascending {
				n.setCount = len(ns)
			}
		}
	}
	return n.setCount >= 0, nil
}

// keepLong puts v, the long value of an operand that is more than a variable, into the
// comparison: evaluated for every item, it would be another list each time, and the index of
// the comparison belongs to one list (compare_index.go).
func (n *loopNode) keepLong(v Object) {
	c, isComp := n.e.(*CompareExpr)
	if _, isVar := n.other.(*VarRef); isVar || !isComp || itemCount(v) < eqIndexMin {
		return
	}
	kept := &CompareExpr{Kind: c.Kind, Op: c.Op, L: c.L, R: &LiteralExpr{Val: v}}
	if !n.right {
		kept.L, kept.R = kept.R, c.R
	}
	n.e = kept
}

// setValue takes the value of the operand that does not read the focus.
func (n *loopNode) setValue(v Object) {
	n.done, n.val = true, v
	count := itemCount(v)
	if count >= eqIndexMin {
		return // the comparison as written has an index for these (compare_index.go)
	}
	if count == 0 || n.kind == loopText && count > 1 || n.value && count > 1 {
		return
	}
	untyped, str, num := true, true, true
	n.strs, n.nums = n.strs[:0], n.nums[:0]
	for i := 0; i < count && (str || num); i++ {
		switch it := itemAt(v, i).(type) {
		case string:
			n.strs = append(n.strs, it)
			untyped, num = false, false
		case float64:
			n.nums = append(n.nums, it)
			str = false
		case *xmltree.Node:
			if it == nil || !it.Untyped() {
				return
			}
			n.strs = append(n.strs, it.StringValue())
			untyped, num = untyped && nodeAtomizesUntyped(it), false
		case *Atomic:
			if isComparableAsString(it) {
				n.strs = append(n.strs, it.Lexical())
				untyped, num = untyped && it.T == XSuntypedAtomic, false
			} else if f, ok := exactDouble(it); ok {
				n.nums = append(n.nums, f)
				str = false
			} else {
				return
			}
		default:
			return
		}
	}
	switch {
	case n.order && (str || num):
		// XPath 3.1 §3.7.2, 1.0 compatibility mode: fn:number of both sides.
		for _, s := range n.strs {
			n.nums = append(n.nums, doubleOrNaN(s))
		}
		n.class = 'n'
	case str:
		n.class = 's'
		if untyped && !n.value && n.kind == loopComp {
			n.cast = true
			for _, s := range n.strs {
				f, ok := doubleOfLexical(s)
				if !ok {
					n.cast = false
					break
				}
				n.nums = append(n.nums, f)
			}
		}
		if n.op == "=" && len(n.strs) >= 8 {
			n.strSet = make(map[string]struct{}, len(n.strs))
			for _, s := range n.strs {
				n.strSet[s] = struct{}{}
			}
		}
	case num:
		n.class = 'n'
	}
}

// decide decides the comparison or call n for the item sub is focused on; ok
// is false when it must be evaluated as it is written.
func (t *loopTest) decide(n *loopNode, sub *Context) (hit, ok bool, err error) {
	nd := sub.Node
	switch n.key {
	case keyExpr:
		var v Object
		if v, err = t.value(n.keyE, sub); err != nil {
			return false, false, err
		}
		if itemCount(v) == 1 {
			if hit, ok = n.item(itemAt(v, 0)); ok {
				return hit, true, nil
			}
		}
		if n.kind == loopText {
			return false, false, nil
		}
		return n.general(v, sub)
	case keySelf:
		if nd != nil {
			hit, ok = n.item(nd)
		} else if sub.CtxItem != nil {
			hit, ok = n.item(sub.CtxItem)
		}
		return hit, ok, nil
	case keyMap:
		m, isMap := sub.CtxItem.(*Map)
		if !isMap {
			return false, false, nil
		}
		v := m.Get(n.name)
		switch itemCount(v) {
		case 0:
			ok = n.kind == loopComp && !n.num
		case 1:
			hit, ok = n.item(itemAt(v, 0))
		}
		return hit, ok, nil
	}
	if nd == nil {
		return false, false, nil
	}
	switch n.key {
	case keyName, keyLocal:
		if nd.Kind != xmltree.KindElement && nd.Kind != xmltree.KindAttribute || n.key == keyName && nd.Space() != "" || n.num {
			return false, false, nil
		}
		hit, ok = n.str(nd.Local(), false)
	case keyUnion:
		if ok, err = t.members(n, sub); !ok || err != nil {
			return false, false, err
		}
		count := n.setCount
		if !n.members.holds(nd) {
			count++
		}
		hit, ok = n.number(float64(count))
	case keyAttr, keyChild:
		list := nd.Children
		if n.key == keyAttr {
			list = nd.Attrs
		}
		single := n.num || n.value || n.kind == loopText // no more than one value
		var one *xmltree.Node
		for _, c := range list {
			if !n.m.match(c) {
				continue
			}
			if single {
				if one != nil {
					return false, false, nil
				}
				one = c
				continue
			}
			if hit, ok = n.item(c); !ok || hit {
				return hit, ok, nil
			}
		}
		switch {
		case one != nil:
			hit, ok = n.item(one)
		case n.num:
			hit, ok = n.number(nan)
		case n.kind == loopText:
			hit, ok = n.str("", false)
		default:
			ok = true // nothing to compare
		}
	}
	return hit, ok, nil
}

// item decides n for one value of the item's side.
func (n *loopNode) item(it Item) (hit, ok bool) {
	switch v := it.(type) {
	case *xmltree.Node:
		if v == nil || !v.Untyped() {
			return false, false
		}
		if n.num {
			f, ok := doubleOfLexical(v.StringValue())
			if !ok {
				f = nan
			}
			return n.number(f)
		}
		return n.str(v.StringValue(), nodeAtomizesUntyped(v))
	case string:
		if n.num {
			return false, false
		}
		return n.str(v, false)
	case float64:
		return n.number(v)
	case *Atomic:
		if f, ok := exactDouble(v); ok {
			return n.number(f)
		}
		if isComparableAsString(v) && !n.num {
			return n.str(v.Lexical(), v.T == XSuntypedAtomic)
		}
	}
	return false, false
}

// str decides n for a string on the item's side.
func (n *loopNode) str(s string, untyped bool) (hit, ok bool) {
	if n.kind == loopText {
		in, what := s, ""
		if n.class == 's' {
			what = n.strs[0]
		} else if itemCount(n.val) > 0 {
			return false, false
		}
		if !n.right {
			in, what = what, in
		}
		switch n.op {
		case "contains":
			return strings.Contains(in, what), true
		case "starts-with":
			return strings.HasPrefix(in, what), true
		}
		return strings.HasSuffix(in, what), true
	}
	if n.order {
		return n.number(doubleOrNaN(s))
	}
	switch n.class {
	case 's':
		if n.strSet != nil {
			_, hit = n.strSet[s]
			return hit, true
		}
		if n.op == "=" {
			for _, o := range n.strs {
				if s == o {
					return true, true
				}
			}
			return false, true
		}
		for _, o := range n.strs {
			if opHolds(n.op, cmp.Compare(s, o)) {
				return true, true
			}
		}
		return false, true
	case 'n':
		if !untyped || n.value {
			return false, false
		}
		f, isNum := doubleOfLexical(s)
		if !isNum {
			return false, false
		}
		return n.number(f)
	}
	return false, itemCount(n.val) == 0
}

// number decides n for a number on the item's side.
func (n *loopNode) number(f float64) (hit, ok bool) {
	if n.kind == loopText || n.class != 'n' && !n.cast {
		return false, n.kind == loopComp && itemCount(n.val) == 0
	}
	for _, o := range n.nums {
		if numHolds(n.op, f, o) {
			return true, true
		}
	}
	return false, true
}

func numHolds(op string, a, b float64) bool {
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

func opHolds(op string, c int) bool {
	switch op {
	case "!=":
		return c != 0
	case "<":
		return c < 0
	case "<=":
		return c <= 0
	case ">":
		return c > 0
	case ">=":
		return c >= 0
	}
	return c == 0
}

// general is evalCompareExpr's comparison with the operand evaluated before.
func (n *loopNode) general(key Object, sub *Context) (hit, ok bool, err error) {
	c := n.e.(*CompareExpr)
	l, r := operand{v: key}, operand{v: n.val}
	if !n.right {
		l, r = r, l
	}
	if c.Kind == compValue {
		la, ln, err := atomizeOperand(l.v)
		if err != nil {
			return false, false, err
		}
		ra, rn, err := atomizeOperand(r.v)
		if err != nil {
			return false, false, err
		}
		v, err := valueComparisonAtoms(c.Op, la, ln, ra, rn, sub)
		if err != nil {
			return false, false, err
		}
		return ToBool(v), true, nil
	}
	if sub.BC10 {
		v, err := generalComparisonBC10Op(c.Op, &l, &r, sub)
		if err != nil {
			return false, false, err
		}
		return ToBool(v), true, nil
	}
	if l.longLen() > 0 || r.longLen() > 0 {
		if v, ok := c.fastGeneralEq(&l, &r, sub); ok {
			return v, true, nil
		}
	}
	la, err := Atomize(l.v)
	if err != nil {
		return false, false, err
	}
	ra, err := Atomize(r.v)
	if err != nil {
		return false, false, err
	}
	v, err := generalComparisonItems(c.Op, la, ra, sub)
	if err != nil {
		return false, false, err
	}
	return ToBool(v), true, nil
}

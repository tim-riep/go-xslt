package xpath

import (
	"math"
	"sync/atomic"
	"time"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// A general comparison "x = $seq" against a long sequence is existential: it
// compares x with every item. Inside a predicate that runs once per item of
// another long sequence ($all[not(. = $seen)], //item[@id = //order/@item])
// that is quadratic — 10^11 comparisons for the unicode-90 test set's code
// point lists. Where the long operand is a sequence of values of one family
// (numbers, strings, dates, untyped nodes), the same answer comes from a hash
// lookup, or for an ordering from the family's least and greatest value.
//
// The index belongs to one array of items: a variable's value, or a path's
// set a run remembers (pathMemo), are the same array at every evaluation. It
// is built when that array is seen the second time — a comparison evaluated
// once is best answered item by item — and kept with the run (ArgStack), or
// on the comparison node for a context without one.
//
// Only cases where the lookup is provably the same as the item-by-item
// comparison take this path; anything else — a collation, a type mismatch
// that must raise XPTY0004, an untyped value that does not cast, a float —
// goes the ordinary way.

// eqIndexMin is the length from which an index pays for itself.
const eqIndexMin = 64

// disableEqIndex turns the index off; tests compare both paths with it.
var disableEqIndex bool

// eqCache remembers the index of the last long operand a comparison node saw.
// It holds the items themselves, so the backing array cannot be freed and its
// address reused for a different sequence while the cache entry exists:
// identity (first element's address and length) then means the same items.
type eqCache struct {
	seq     Sequence
	nodes   NodeSet
	decided bool     // idx has been built or refused
	idx     *eqIndex // nil: the sequence does not qualify
}

// eqIndex is the index of a sequence of one family of values: strs for
// strings and untyped ones, nums for numbers (compared as doubles, and
// integers also exactly in ints), or times for one date/time type.
type eqIndex struct {
	strs            map[string]struct{}
	minStr, maxStr  string
	untyped         bool // every value is xs:untypedAtomic: they compare with numbers and dates too
	asNums, asTimes *eqIndex
	triedNums       bool
	triedTimes      AtomType

	nums           map[float64]struct{}
	ints           map[int64]struct{} // integers beyond a double's exact range among the items
	allInts, nan   bool
	minNum, maxNum float64
	minInt, maxInt int64

	times            map[timeKey]struct{}
	timeType         AtomType
	minTime, maxTime time.Time
}

type timeKey struct {
	sec  int64
	nsec int
}

func timeKeyOf(t time.Time) timeKey { return timeKey{t.Unix(), t.Nanosecond()} }

// maxExactInt is the largest integer magnitude up to which no other integer
// rounds to the same double (2^53 is also what 2^53+1 rounds to).
const maxExactInt = 1<<53 - 1

// fastGeneralEq answers a general comparison through an index when one
// operand is a long sequence that qualifies; ok is false when the ordinary
// comparison must run. An operand whose set lives in a scratch array
// (operand.scratch) has no identity and is never the long one.
func (n *CompareExpr) fastGeneralEq(l, r *operand, ctx *Context) (result, ok bool) {
	if disableEqIndex || ctx != nil && ctx.DefaultCollation != nil {
		return false, false
	}
	if ctx != nil && ctx.BC10 {
		// = and != of what an index holds are the same under 1.0 behavior; an
		// ordering is one of numbers there, and one xs:boolean makes the other
		// side one (XPath 3.1 §3.7.2).
		_, lb := bc10Boolean(l)
		if _, rb := bc10Boolean(r); lb || rb || n.Op != "=" && n.Op != "!=" {
			return false, false
		}
	}
	ll, rl := l.longLen(), r.longLen()
	small, long, op := l, r, n.Op
	switch {
	case rl > 0 && (ll == 0 || ll < rl):
	case ll > 0:
		small, long, op = r, l, swapOp(n.Op)
	default:
		return false, false
	}
	if ns, isNodes := long.nodeList(); isNodes && ctx != nil && op == "=" {
		// A part of a longer list: its index answers for every part.
		if hit, ok := ctx.ArgStack.partEquals(small, ns); ok {
			return hit, true
		}
	}
	idx := n.indexFor(long, ctx, small.count())
	if idx == nil {
		return false, false
	}
	found := false
	if ns, isNodes := small.nodeList(); isNodes {
		typed, ok := typedSet(ns)
		if !ok {
			return false, false
		}
		for _, it := range typed {
			hit, decided := idx.compare(op, it.(*Atomic))
			if !decided {
				return false, false
			}
			found = found || hit
		}
		if typed != nil {
			return found, true
		}
		for _, nd := range ns {
			if nd == nil {
				return false, false
			}
			hit, decided := idx.compareString(op, nd.StringValue(), nodeAtomizesUntyped(nd))
			if !decided {
				return false, false
			}
			found = found || hit
		}
		return found, true
	}
	items, err := Atomize(small.object())
	if err != nil {
		return false, false
	}
	for _, it := range items {
		hit, decided := idx.compare(op, it.(*Atomic))
		if !decided {
			return false, false
		}
		found = found || hit
	}
	return found, true
}

// nodeAtomizesUntyped reports whether a plain node (Untyped) atomizes to
// xs:untypedAtomic rather than, for a comment, a PI or a namespace node,
// xs:string.
func nodeAtomizesUntyped(n *xmltree.Node) bool {
	return n.Kind != xmltree.KindComment && n.Kind != xmltree.KindPI && n.Kind != xmltree.KindNamespace
}

// longLen is the operand's number of items when it may be a comparison's
// indexed one, else 0.
func (o *operand) longLen() int {
	if o.isNodes {
		if o.scratch || len(o.nodes) < eqIndexMin {
			return 0
		}
		return len(o.nodes)
	}
	switch v := o.v.(type) {
	case Sequence:
		if len(v) >= eqIndexMin {
			return len(v)
		}
	case NodeSet:
		if len(v) >= eqIndexMin {
			return len(v)
		}
	}
	return 0
}

// nodeList is the operand as a node set when it is held as one.
func (o *operand) nodeList() (NodeSet, bool) {
	if o.isNodes {
		return o.nodes, true
	}
	ns, ok := o.v.(NodeSet)
	return ns, ok
}

// eqIndexNow is the number of pairs from which a sequence is indexed the first
// time it is seen: //i/@k = //i/@id compared each value with each.
const eqIndexNow = 1 << 14

func (n *CompareExpr) indexFor(long *operand, ctx *Context, others int) *eqIndex {
	nodes, isNodes := long.nodeList()
	var seq Sequence
	if !isNodes {
		seq = long.v.(Sequence)
	}
	var c *eqCache
	if ctx != nil && ctx.ArgStack != nil {
		if ctx.ArgStack.eqs == nil || len(ctx.ArgStack.eqs) >= maxMemoExprs {
			ctx.ArgStack.eqs = map[*CompareExpr]*eqCache{}
		}
		if c = ctx.ArgStack.eqs[n]; c == nil {
			c = new(eqCache)
			ctx.ArgStack.eqs[n] = c
		}
	} else if !isNodes {
		// Shared by every evaluation of the expression: an entry is never
		// changed once stored.
		if c = n.eq.Load(); c == nil || !c.holds(seq, nodes) {
			c = &eqCache{seq: seq, decided: true, idx: buildEqIndex(seq, nil)}
			n.eq.Store(c)
		}
		return c.idx
	} else {
		return nil
	}
	if !c.holds(seq, nodes) {
		*c = eqCache{seq: seq, nodes: nodes}
		if n.Op == "!=" || others*max(len(seq), len(nodes)) < eqIndexNow {
			return nil
		}
	}
	if !c.decided {
		c.decided, c.idx = true, buildEqIndex(seq, nodes)
	}
	return c.idx
}

func (c *eqCache) holds(seq Sequence, nodes NodeSet) bool {
	if len(nodes) > 0 {
		return len(c.nodes) == len(nodes) && &c.nodes[0] == &nodes[0]
	}
	return len(c.seq) == len(seq) && &c.seq[0] == &seq[0]
}

// buildEqIndex indexes a sequence (or a node set), or returns nil when its
// values are not all of one family.
func buildEqIndex(seq Sequence, nodes NodeSet) *eqIndex {
	if typed, ok := typedSet(nodes); !ok || typed != nil && len(typed) == 0 {
		return nil
	} else if typed != nil {
		seq, nodes = typed, nil
	}
	if len(nodes) > 0 {
		idx := &eqIndex{strs: make(map[string]struct{}, len(nodes)), untyped: true}
		for _, n := range nodes {
			if n == nil {
				return nil
			}
			idx.untyped = idx.untyped && nodeAtomizesUntyped(n)
			idx.addString(n.StringValue())
		}
		return idx
	}
	// The value model keeps some strings and doubles as plain Go values.
	var idx *eqIndex
	switch first := seq[0].(type) {
	case string:
		idx = &eqIndex{strs: make(map[string]struct{}, len(seq))}
	case float64:
		idx = newNumIndex(len(seq))
	case *Atomic:
		switch {
		case isComparableAsString(first):
			idx = &eqIndex{strs: make(map[string]struct{}, len(seq)), untyped: true}
		case first.IsNumeric():
			idx = newNumIndex(len(seq))
		case isDateTimeType(first.T):
			idx = &eqIndex{times: make(map[timeKey]struct{}, len(seq)), timeType: dtPrim(first.T)}
		default:
			return nil
		}
	default:
		return nil
	}
	for _, it := range seq {
		if s, plain := it.(string); plain {
			if idx.strs == nil {
				return nil
			}
			idx.untyped = false
			idx.addString(s)
			continue
		}
		if f, plain := it.(float64); plain {
			if idx.nums == nil {
				return nil
			}
			idx.allInts = false
			idx.addDouble(f)
			continue
		}
		a, ok := it.(*Atomic)
		if !ok {
			return nil
		}
		switch {
		case idx.strs != nil:
			if !isComparableAsString(a) {
				return nil
			}
			idx.untyped = idx.untyped && a.T == XSuntypedAtomic
			idx.addString(a.s)
		case idx.nums != nil:
			if !idx.addNumber(a) {
				return nil
			}
		default:
			if !isDateTimeType(a.T) || dtPrim(a.T) != idx.timeType {
				return nil
			}
			idx.addTime(a.tmv())
		}
	}
	return idx
}

func newNumIndex(n int) *eqIndex {
	return &eqIndex{nums: make(map[float64]struct{}, n), allInts: true}
}

func (idx *eqIndex) addString(s string) {
	if len(idx.strs) == 0 {
		idx.minStr, idx.maxStr = s, s
	} else {
		idx.minStr, idx.maxStr = min(idx.minStr, s), max(idx.maxStr, s)
	}
	idx.strs[s] = struct{}{}
}

// addNumber adds a number, but no xs:float, which compares in single
// precision with some types.
func (idx *eqIndex) addNumber(a *Atomic) bool {
	if a.T == XSfloat || !a.IsNumeric() {
		return false
	}
	if isIntegerType(a.T) {
		v, ok := a.intFast()
		if !ok {
			return false
		}
		if len(idx.nums) == 0 {
			idx.minInt, idx.maxInt = v, v
		} else {
			idx.minInt, idx.maxInt = min(idx.minInt, v), max(idx.maxInt, v)
		}
		if v > maxExactInt || v < -maxExactInt {
			if idx.ints == nil {
				idx.ints = map[int64]struct{}{}
			}
			idx.ints[v] = struct{}{}
		}
	} else {
		if a.T == XSdecimal && !exactAsDouble(a) {
			return false
		}
		idx.allInts = false
	}
	idx.addDouble(a.Float())
	return true
}

func (idx *eqIndex) addDouble(f float64) {
	if math.IsNaN(f) {
		idx.nan = true
		return
	}
	if len(idx.nums) == 0 {
		idx.minNum, idx.maxNum = f, f
	} else {
		idx.minNum, idx.maxNum = min(idx.minNum, f), max(idx.maxNum, f)
	}
	idx.nums[f] = struct{}{}
}

func (idx *eqIndex) addTime(t time.Time) {
	if len(idx.times) == 0 {
		idx.minTime, idx.maxTime = t, t
	} else {
		if t.Before(idx.minTime) {
			idx.minTime = t
		}
		if t.After(idx.maxTime) {
			idx.maxTime = t
		}
	}
	idx.times[timeKeyOf(t)] = struct{}{}
}

// compare reports whether "a op item" holds for some item of the index under
// general comparison; decided is false when this cannot be answered from it.
func (idx *eqIndex) compare(op string, a *Atomic) (hit, decided bool) {
	switch {
	case isComparableAsString(a):
		return idx.compareString(op, a.s, a.T == XSuntypedAtomic)
	case a.IsNumeric():
		if a.T == XSfloat {
			return false, false
		}
		if idx.strs != nil {
			if idx = idx.numbers(); idx == nil {
				return false, false
			}
		}
		if idx.nums == nil {
			return false, false // XPTY0004: the ordinary path raises it
		}
		if isIntegerType(a.T) {
			v, ok := a.intFast()
			switch {
			case !ok:
				return false, false
			case v <= maxExactInt && v >= -maxExactInt:
				// (An integer item beyond the exact range is no double of
				// v's either, and lies on the same side of it.)
				return idx.compareDouble(op, float64(v))
			case !idx.allInts || len(idx.nums) == 0:
				return false, false
			}
			return idx.compareInt(op, v)
		}
		if a.T == XSdecimal && !exactAsDouble(a) {
			return false, false
		}
		return idx.compareDouble(op, a.Float())
	case isDateTimeType(a.T):
		if idx.strs != nil {
			if idx = idx.timesOf(a.T); idx == nil {
				return false, false
			}
		}
		if idx.times == nil || dtPrim(a.T) != idx.timeType {
			return false, false
		}
		return idx.compareTime(op, a.tmv())
	}
	return false, false
}

// numbers is the index of untyped values as the doubles they are cast to
// beside a number, nil when one does not cast.
func (idx *eqIndex) numbers() *eqIndex {
	if !idx.triedNums {
		idx.triedNums = true
		if idx.untyped {
			nums := newNumIndex(len(idx.strs))
			nums.allInts = false
			for s := range idx.strs {
				f, ok := doubleOfLexical(s)
				if !ok {
					return nil
				}
				nums.addDouble(f)
			}
			idx.asNums = nums
		}
	}
	return idx.asNums
}

// timesOf is the index of untyped values cast to the date/time type t.
func (idx *eqIndex) timesOf(t AtomType) *eqIndex {
	if !idx.untyped {
		return nil
	}
	if idx.triedTimes != t {
		idx.triedTimes, idx.asTimes = t, nil
		times := &eqIndex{times: make(map[timeKey]struct{}, len(idx.strs)), timeType: dtPrim(t)}
		for s := range idx.strs {
			a, err := CastTo(NewUntyped(s), t)
			if err != nil {
				return nil
			}
			times.addTime(a.tmv())
		}
		idx.asTimes = times
	}
	return idx.asTimes
}

// compareString is compare for a string, or an untyped value.
func (idx *eqIndex) compareString(op, s string, untyped bool) (hit, decided bool) {
	switch {
	case idx.strs != nil:
		_, has := idx.strs[s]
		switch op {
		case "=":
			return has, true
		case "!=":
			return len(idx.strs) > 1 || !has, true
		case "<":
			return s < idx.maxStr, true
		case "<=":
			return s <= idx.maxStr, true
		case ">":
			return s > idx.minStr, true
		case ">=":
			return s >= idx.minStr, true
		}
	case idx.nums != nil && untyped:
		// An untyped value is cast to xs:double beside a number.
		if f, ok := doubleOfLexical(s); ok { // else FORG0001: the ordinary path raises it
			return idx.compareDouble(op, f)
		}
	}
	return false, false
}

func (idx *eqIndex) compareDouble(op string, f float64) (hit, decided bool) {
	if math.IsNaN(f) {
		return op == "!=", true
	}
	if len(idx.nums) == 0 { // NaN throughout
		return op == "!=", true
	}
	switch op {
	case "=":
		_, hit = idx.nums[f]
		return hit, true
	case "!=":
		_, has := idx.nums[f]
		return idx.nan || len(idx.nums) > 1 || !has, true
	case "<":
		return f < idx.maxNum, true
	case "<=":
		return f <= idx.maxNum, true
	case ">":
		return f > idx.minNum, true
	case ">=":
		return f >= idx.minNum, true
	}
	return false, false
}

// compareInt compares an integer beyond a double's exact range with integers.
func (idx *eqIndex) compareInt(op string, v int64) (hit, decided bool) {
	switch op {
	case "=":
		_, hit = idx.ints[v]
		return hit, true
	case "!=":
		return idx.minInt != v || idx.maxInt != v, true
	case "<":
		return v < idx.maxInt, true
	case "<=":
		return v <= idx.maxInt, true
	case ">":
		return v > idx.minInt, true
	case ">=":
		return v >= idx.minInt, true
	}
	return false, false
}

func (idx *eqIndex) compareTime(op string, t time.Time) (hit, decided bool) {
	switch op {
	case "=":
		_, hit = idx.times[timeKeyOf(t)]
		return hit, true
	case "!=":
		_, has := idx.times[timeKeyOf(t)]
		return len(idx.times) > 1 || !has, true
	}
	switch idx.timeType {
	case XSdate, XSdateTime, XStime:
	default:
		return false, false // XPTY0004: the others have no order
	}
	switch op {
	case "<":
		return t.Before(idx.maxTime), true
	case "<=":
		return !t.After(idx.maxTime), true
	case ">":
		return t.After(idx.minTime), true
	case ">=":
		return !t.Before(idx.minTime), true
	}
	return false, false
}

// eqSlot is embedded in CompareExpr: the comparison's index cache for
// contexts without an ArgStack.
type eqSlot struct{ eq atomic.Pointer[eqCache] }

package xpath

import (
	"cmp"
	"fmt"
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// stringsToSeq wraps a []string as a Sequence Object.
func stringsToSeq(ss []string) Object {
	items := make([]Item, len(ss))
	var atoms stringAtoms
	for i, s := range ss {
		items[i] = atoms.of(s, len(ss)-i)
	}
	return stringItems(items)
}

// stringItems is FromItems for items that are all plain strings: no node
// among them, so the only question is the count.
func stringItems(items []Item) Object {
	switch len(items) {
	case 0:
		return emptySeq
	case 1:
		return items[0]
	}
	return Sequence(items)
}

// stringAtoms makes the atoms of a list of strings in blocks (atomBlock).
type stringAtoms []Atomic

// of is the atom of s, one of the left ones that are still to come.
func (b *stringAtoms) of(s string, left int) *Atomic {
	if len(*b) == 0 {
		*b = make([]Atomic, min(left, atomBlock))
	}
	a := &(*b)[0]
	*b = (*b)[1:]
	a.T, a.s = XSstring, s
	return a
}

// splitToSeq is stringsToSeq(strings.Split(s, sep)) for a non-empty sep,
// the tokens written straight into the item slice instead of into a string
// slice copied once more.
func splitToSeq(s, sep string) Object {
	n := strings.Count(s, sep) + 1
	items := make([]Item, n)
	var atoms stringAtoms
	for i := 0; i < n-1; i++ {
		j := strings.Index(s, sep)
		items[i] = atoms.of(s[:j], n-i)
		s = s[j+len(sep):]
	}
	items[n-1] = atoms.of(s, 1)
	return stringItems(items)
}

// fieldsToSeq is stringsToSeq(strings.FieldsFunc(s, isXMLSpaceRune)): the
// maximal runs of characters other than the four XML white-space
// characters, written straight into the item slice.
func fieldsToSeq(s string) Object {
	n := 0
	inField := false
	for i := 0; i < len(s); i++ {
		if isXMLSpaceByte(s[i]) {
			inField = false
		} else if !inField {
			inField = true
			n++
		}
	}
	if n == 0 {
		return emptySeq
	}
	items := make([]Item, 0, n)
	var atoms stringAtoms
	start := -1
	for i := 0; i < len(s); i++ {
		if isXMLSpaceByte(s[i]) {
			if start >= 0 {
				items = append(items, atoms.of(s[start:i], n-len(items)))
				start = -1
			}
		} else if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		items = append(items, atoms.of(s[start:], 1))
	}
	return stringItems(items)
}

// isXMLSpaceByte is isXMLSpaceRune on a byte of UTF-8 text: the four
// characters are ASCII, so no byte of a multi-byte sequence is one.
func isXMLSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// distinctFew is the number of values up to which fn:distinct-values compares
// each with every one kept.
const distinctFew = 8

// fnDistinctValues implements fn:distinct-values under eq semantics: values
// are atomized, two values are duplicates when they compare equal with eq
// (NaN equals NaN, a numeric and a string never compare equal —
// fn-distinct-values-mixed-args-014: (xs:float('NaN'), 'NaN') keeps both),
// durations of either subtype compare by value (distinct-duration-equal-1),
// and string-family values compare under the optional collation, whose URI
// must be supported (K2-SeqDistinctValuesFunc-1, FOCH0002).
func fnDistinctValues(c *Context, a []Object) (Object, error) {
	if ns, ok := arg(a, 0).(NodeSet); ok && len(a) < 2 && len(ns) > distinctFew && ctxCollation(c) == nil {
		if v := distinctPlainNodes(ns); v != nil {
			return v, nil
		}
	}
	atoms, err := Atomize(arg(a, 0))
	if err != nil {
		return nil, err
	}
	var coll func(x, y string) int
	if len(a) >= 2 && !numIsEmpty(arg(a, 1)) {
		if coll, err = collationArg(c, a[1]); err != nil {
			return nil, err
		}
	} else {
		coll = ctxCollation(c)
	}
	if len(atoms) <= distinctFew {
		out := make([]Item, 0, len(atoms))
	next:
		for _, it := range atoms {
			for _, y := range out {
				if dvEqual(it.(*Atomic), y.(*Atomic), coll) {
					continue next
				}
			}
			out = append(out, it)
		}
		return FromItems(out), nil
	}
	if v := distinctIntegers(atoms); v != nil {
		return v, nil
	}
	// The kept values are BUCKETED so the pairwise eq scan only ever visits
	// candidates that could actually match. Without it a large input with many
	// distinct values is quadratic — 50,000 distinct dates cost 1.2 billion
	// dvEqual calls (strm/sf-distinct-values-001, a 5 MB document).
	//
	// A bucket is sound exactly when two eq-equal values always land in the
	// same one, and the type matrix dvEqual applies (cmpTypeError) makes that
	// provable for the classes of dvBucketClass; collisions merely make a
	// bucket bigger and change nothing. Strings under a real collation, where
	// two different strings CAN be equal, are searched in its order instead
	// (CollatedIndex).
	//
	// A comparison involving an xs:float happens in FLOAT space, so xs:decimal
	// 1.2 and xs:float 1.2 are eq while their xs:double values differ
	// (fn-distinct-values-mixed-args-012). One xs:float anywhere in the input is
	// therefore enough to make the whole numeric class key on the narrower
	// value; without one, no comparison can ever narrow and the full double
	// precision keeps the buckets as fine as possible.
	narrow := false
	for _, it := range atoms {
		if x, ok := it.(*Atomic); ok && x.T == XSfloat {
			narrow = true
			break
		}
	}
	buckets := map[string][]*Atomic{}
	strs := map[string]struct{}{} // of the string family, where the key is the value
	var nums map[uint64]*Atomic   // of the numeric class, the first one of its key
	var same map[uint64][]*Atomic // and the others: decimals that are one xs:double
	var other []*Atomic           // the classes with no sound bucket key
	var collated *CollatedIndex[struct{}]
	if coll != nil {
		collated = NewCollatedIndex[struct{}](coll)
	}
	var out []Item
	for _, it := range atoms {
		x := it.(*Atomic)
		if collated != nil && GroupedAsString(x) {
			s := x.Lexical()
			if _, at, has := collated.Find(s); !has {
				collated.Add(s, at, struct{}{})
				out = append(out, x)
			}
			continue
		}
		if x.IsNumeric() {
			// (By the bits of the value compared, where dvBucketClass has text.)
			f, isNaN := numericKey(x, narrow)
			key := math.Float64bits(f)
			if isNaN {
				key = math.Float64bits(math.NaN())
			}
			if nums == nil {
				nums = map[uint64]*Atomic{}
			}
			y := nums[key]
			if y == nil {
				nums[key] = x
			} else if dvEqual(x, y, coll) || slices.ContainsFunc(same[key], func(y *Atomic) bool { return dvEqual(x, y, coll) }) {
				continue
			} else {
				if same == nil {
					same = map[uint64][]*Atomic{}
				}
				same[key] = append(same[key], x)
			}
			out = append(out, x)
			continue
		}
		class, key, bucketed := dvBucketClass(x, coll, narrow)
		if class == 's' {
			if _, has := strs[key]; !has {
				strs[key] = struct{}{}
				out = append(out, x)
			}
			continue
		}
		if bucketed {
			key = string(class) + "|" + key
		}
		cands := other
		if bucketed {
			cands = buckets[key]
		}
		dup := false
		for _, y := range cands {
			if dvEqual(x, y, coll) {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		if bucketed {
			buckets[key] = append(cands, x)
		} else {
			other = append(other, x)
		}
		out = append(out, x)
	}
	return FromItems(out), nil
}

// distinctPlainNodes is distinct-values under the codepoint collation of nodes
// without a type, whose values are equal where their strings are; nil if one of
// them is something else.
func distinctPlainNodes(ns NodeSet) Object {
	seen := make(map[string]struct{}, min(len(ns), 64))
	var out []Item
	var atoms []Atomic // room for the next ones
	for _, n := range ns {
		if !NodeAtomizesUntyped(n) {
			return nil
		}
		s := n.StringValue()
		if _, has := seen[s]; !has {
			seen[s] = struct{}{}
			if len(atoms) == 0 {
				atoms = make([]Atomic, min(max(len(out), 1), atomBlock))
			}
			atoms[0].T, atoms[0].s = XSuntypedAtomic, s
			out = append(out, &atoms[0])
			atoms = atoms[1:]
		}
	}
	return FromItems(out)
}

// dvBucketClass returns a key with the property that two values dvEqual reports
// EQUAL always share it, or ok=false when no such key is available for the value's
// class. It comes in two parts: the class of the key ('n' for a numeric value,
// 's' for a string-family one) and the key within it, which for a string is its
// lexical form as it is.
func dvBucketClass(x *Atomic, coll func(a, b string) int, narrow bool) (class byte, key string, ok bool) {
	switch {
	case x.IsNumeric():
		// eq over numerics is value equality across every numeric type, so two
		// eq-equal numerics necessarily share the value they are compared AT —
		// xs:float's precision when the input holds one, xs:double's otherwise.
		// Narrowing only makes buckets coarser, never splits an equal pair; the
		// collation never enters the numeric branch of dvEqual, so this holds
		// with one set too.
		f, isNaN := numericKey(x, narrow)
		if isNaN {
			return 'n', "NaN", true // NaN is eq only to NaN here, and never a key
		}
		return 'n', strconv.FormatFloat(f, 'b', -1, 64), true
	case coll == nil && isComparableAsString(x):
		// Under the codepoint collation two string-family values are eq iff
		// their lexical forms are identical. With a real collation they need
		// not be, so that case is left unbucketed (CollatedIndex).
		return 's', x.Lexical(), true
	}
	if key, ok := otherBucketKey(x); ok {
		return 'o', key, true
	}
	return 0, "", false
}

// numericKey is the number under which dvBucketClass files x.
func numericKey(x *Atomic, narrow bool) (f float64, isNaN bool) {
	f = x.written().Float()
	if narrow {
		f = float64(float32(f))
	}
	if f == 0 {
		f = 0 // -0.0 eq 0.0, but their bit patterns differ
	}
	return f, math.IsNaN(f)
}

// distinctIntegers is distinct-values of integers in their compact form; nil if one of
// them is something else.
func distinctIntegers(atoms []Item) Object {
	size := 64
	for size < 2*len(atoms) {
		size *= 2
	}
	// An open hash table of the places in out, counted from 1.
	var room [128]int32
	table := room[:]
	if size <= len(room) {
		table = table[:size]
	} else {
		table = make([]int32, size)
	}
	var out []Item
next:
	for _, it := range atoms {
		n, ok := it.(*Atomic).intFast()
		if !ok {
			return nil
		}
		at := int(uint64(n) * 0x9E3779B97F4A7C15 >> 32 & uint64(size-1))
		for ; table[at] != 0; at = (at + 1) & (size - 1) {
			if m, _ := out[table[at]-1].(*Atomic).intFast(); m == n {
				continue next
			}
		}
		out = append(out, it)
		table[at] = int32(len(out))
	}
	return FromItems(out)
}

// GroupingBucketClass exposes dvBucketClass to hosts that group by
// SameGroupingKey (xsl:for-each-group group-by): two values SameGroupingKey
// reports equal always share the class and key, so a candidate scan may be
// confined to one bucket — and under the codepoint collation every
// string-family value of one bucket is the same grouping key as every other
// (they compare as strings, equal by lexical form), so the first candidate
// of a string's bucket is its group. narrow must be true as soon as any
// compared value is an xs:float (see fnDistinctValues).
func GroupingBucketClass(x *Atomic, coll func(a, b string) int, narrow bool) (class byte, key string, ok bool) {
	return dvBucketClass(x, coll, narrow)
}

// NumericGroupingKey is GroupingBucketClass for a number, without its text: the key of
// two numbers is the same exactly when their bucket is.
func NumericGroupingKey(x *Atomic, narrow bool) uint64 {
	f, isNaN := numericKey(x, narrow)
	if isNaN {
		return math.Float64bits(math.NaN())
	}
	return math.Float64bits(f)
}

// SameGroupingKey reports whether two atomic values count as "the same" for
// xsl:for-each-group grouping purposes: comparable via eq (dateTime/date/time
// compare by normalized instant, not lexical form), NaN equal to NaN, and a
// pair the eq operator cannot compare (e.g. xs:dateTime vs xs:integer) simply
// unequal rather than a dynamic error — exactly fn:distinct-values' semantics,
// which the grouping-key comparison rules are defined to match. An optional
// collation (nil = codepoint) governs string-family comparisons.
func SameGroupingKey(a, b *Atomic, coll func(x, y string) int) bool {
	return dvEqual(a, b, coll)
}

// dvEqual reports whether two atomic values are the same for distinct-values.
func dvEqual(a, b *Atomic, coll func(x, y string) int) bool {
	if a.IsNumeric() && b.IsNumeric() {
		an, bn := math.IsNaN(a.Float()), math.IsNaN(b.Float())
		if an || bn {
			return an && bn
		}
		cmp, ok := CompareAtomic(a.written(), b.written())
		return ok && cmp == 0
	}
	if cmpTypeError("=", a, b) != nil {
		return false
	}
	if coll != nil && isComparableAsString(a) && isComparableAsString(b) {
		return coll(a.Lexical(), b.Lexical()) == 0
	}
	cmp, ok := atomicCompare(a, b)
	return ok && cmp == 0
}

func fnReverse(c *Context, a []Object) (Object, error) {
	items := Items(arg(a, 0))
	out := make([]Item, len(items))
	for i, it := range items {
		out[len(items)-1-i] = it
	}
	return FromItems(out), nil
}

// fnSubsequence selects the items at positions p with round($start) <= p <
// round($start) + round($length). The bounds stay in the double space so a NaN
// bound selects nothing and an INF length runs to the end (cbcl-subsequence-
// 003/005/017/024) — only the final slice indices are integers.
func fnSubsequence(c *Context, a []Object) (Object, error) {
	src := arg(a, 0)
	n := itemCount(src)
	lo := roundHalfUp(ToNumber(arg(a, 1)))
	hi := math.Inf(1)
	if len(a) >= 3 {
		hi = lo + roundHalfUp(ToNumber(arg(a, 2)))
	}
	if math.IsNaN(lo) || math.IsNaN(hi) {
		return emptySeq, nil
	}
	first := math.Max(lo, 1)
	last := math.Min(hi-1, float64(n))
	if first > last {
		return emptySeq, nil
	}
	return itemRange(c, src, int(first)-1, int(last)), nil
}

// itemRange is the items lo to hi (exclusive) of src as a value; there is at
// least one.
func itemRange(c *Context, src Object, lo, hi int) Object {
	switch v := src.(type) {
	case NodeSet:
		// A node set is cut without boxing every node into an item and
		// unboxing the kept ones again (Items/FromItems), unless a carrier
		// node is among the kept ones: those unwrap to the items they stand
		// for, which is what the general path below does.
		part := v[lo:hi]
		var s *ArgStack
		if c != nil {
			s = c.ArgStack
		}
		if !s.noCarriers(part) {
			return FromItems(Items(part))
		}
		c.noteNodeCut(v)
		if 2*len(part) >= len(v) || s.holdsNodes(v) {
			// The kept part is handed out as a cut of the argument's own
			// array, its capacity cut so that an append copies: a node set
			// is never written in place once handed out (key()'s lookup
			// shares its index list the same way), and the argument is
			// never a scratch array (an argument passed as a set is
			// detached first). A recursion that walks a list one node per
			// call (subsequence($nodes, 2)) copied the rest of the list on
			// every call, the bulk of what it allocated. A small cut of a
			// large set is copied, so it does not keep the set alive.
			return part[:len(part):len(part)]
		}
		out := make(NodeSet, len(part))
		copy(out, part)
		return out
	case Sequence:
		c.noteCut(v)
		return FromItems(v[lo:hi:hi])
	}
	return FromItems(Items(src)[lo:hi])
}

// fnIndexOf implements fn:index-of under eq semantics: untypedAtomic compares
// as a string, a pair the eq operator cannot compare (4 vs "4", or a NaN
// operand) is simply unequal rather than an error, and string comparison
// honours the optional collation (K-SeqIndexOfFunc-3/4/7..11).
func fnIndexOf(c *Context, a []Object) (Object, error) {
	if len(a) == 2 && ctxCollation(c) == nil {
		if v, ok := indexOfString(a[0], a[1]); ok {
			return v, nil
		}
	}
	seq, err := atomsOf(arg(a, 0))
	if err != nil {
		return nil, err
	}
	search, err := atomsOf(arg(a, 1))
	if err != nil {
		return nil, err
	}
	if len(search) != 1 {
		return nil, fmt.Errorf("err:XPTY0004: index-of search value must be a single atomic value")
	}
	var coll func(a, b string) int
	if len(a) >= 3 {
		if coll, err = collationArg(c, a[2]); err != nil {
			return nil, err
		}
	} else {
		coll = ctxCollation(c)
	}
	target := search[0].(*Atomic)
	var out []Item
	for i, it := range seq {
		x := it.(*Atomic)
		if cmpTypeError("=", x, target) != nil {
			continue
		}
		var equal bool
		if coll != nil && isComparableAsString(x) && isComparableAsString(target) {
			equal = coll(x.Lexical(), target.Lexical()) == 0
		} else {
			// CompareAtomic is exact for the decimal/integer tower
			// (fn-indexof-mix-args-013: decimals differing in the 27th digit).
			cmp, ok := CompareAtomic(x, target)
			equal = ok && cmp == 0
		}
		if equal {
			out = append(out, NewInteger(int64(i+1)))
		}
	}
	return FromItems(out), nil
}

// indexOfString is fnIndexOf for one string in a list of strings under the codepoint
// collation, or one integer in a list of integers; ok is false for anything else.
func indexOfString(list, search Object) (Object, bool) {
	seq, isSeq := list.(Sequence)
	if !isSeq {
		return nil, false
	}
	if a, ok := search.(*Atomic); ok && a != nil && isIntegerType(a.T) {
		return indexOfInteger(seq, a)
	}
	s, ok := plainStringItem(search)
	if !ok {
		return nil, false
	}
	var first *Atomic
	var out Sequence // where there are several
	for i, it := range seq {
		v, ok := plainStringItem(it)
		if !ok {
			return nil, false
		}
		if v != s {
			continue
		}
		at := newIntFast(int64(i + 1))
		switch {
		case first == nil:
			first = at
		case out == nil:
			out = append(out, first, at)
		default:
			out = append(out, at)
		}
	}
	switch {
	case first == nil:
		return emptySeq, true
	case out == nil:
		return first, true
	}
	return out, true
}

func indexOfInteger(seq Sequence, target *Atomic) (Object, bool) {
	n, ok := target.intFast()
	if !ok {
		return nil, false
	}
	first := 0
	var out Sequence // where there are several
	for i, it := range seq {
		a, ok := it.(*Atomic)
		if !ok || !isIntegerType(a.T) {
			return nil, false
		}
		if v, ok := a.intFast(); !ok {
			return nil, false
		} else if v != n {
			continue
		}
		if first == 0 {
			first = i + 1
			continue
		}
		if out == nil {
			out = append(out, newIntFast(int64(first)))
		}
		out = append(out, newIntFast(int64(i+1)))
	}
	switch {
	case first == 0:
		return emptySeq, true
	case out == nil:
		return newIntFast(int64(first)), true
	}
	return out, true
}

// numRank orders numeric types for promotion: integer < decimal < float < double.
func numRank(t AtomType) int {
	switch {
	case t == XSdouble || t == XSuntypedAtomic:
		return 4
	case t == XSfloat:
		return 3
	case t == XSdecimal:
		return 2
	default:
		return 1 // integer family
	}
}

func rankType(r int) AtomType {
	switch r {
	case 4:
		return XSdouble
	case 3:
		return XSfloat
	case 2:
		return XSdecimal
	default:
		return XSinteger
	}
}

func castNumeric(a *Atomic, kind AtomType) *Atomic {
	switch kind {
	case XSinteger:
		return NewIntegerBig(a.intCopy())
	case XSdecimal:
		return NewDecimal(toRat(a))
	case XSfloat:
		return NewFloat(a.Float())
	default:
		return NewDouble(a.Float())
	}
}

func sumNumeric(atoms []*Atomic, kind AtomType) *Atomic {
	switch kind {
	case XSinteger:
		// In int64 while every operand is compact and no sum overflows.
		var s int64
		ok := true
		for _, a := range atoms {
			n, fast := a.intFast()
			if !fast {
				ok = false
				break
			}
			if s, ok = addInt64(s, n); !ok {
				break
			}
		}
		if ok {
			return newIntFast(s)
		}
		z := new(big.Int)
		for _, a := range atoms {
			z.Add(z, a.bigInt())
		}
		return NewIntegerBig(z)
	case XSdecimal:
		// In int64 while every operand is compact and no sum overflows.
		var m int64
		s := 0
		ok := true
		for _, a := range atoms {
			mb, sb, fast := decOperand(a)
			if !fast {
				ok = false
				break
			}
			if m, s, ok = decAddRaw(m, s, mb, sb); !ok {
				break
			}
		}
		if ok {
			return newDecFast(m, s)
		}
		r := new(big.Rat)
		for _, a := range atoms {
			r.Add(r, toRat(a))
		}
		return NewDecimal(r)
	default:
		s := negZero // which is the sum of nothing but itself
		for _, a := range atoms {
			s += a.Float()
		}
		if kind == XSfloat {
			return NewFloat(s)
		}
		return NewDouble(s)
	}
}

// aggregate computes min/max/avg/sum with XPath numeric type promotion (the
// result carries the least-common numeric type), and min/max also work over any
// single comparable family (strings, dates, durations). zero is sum()'s optional
// default for the empty sequence.
// uniformDurationType returns the duration type shared by every atom, or
// ok=false if they are not all durations of a single family.
func uniformDurationType(atoms []*Atomic) (AtomType, bool) {
	t := atoms[0].T
	// Only the two concrete duration subtypes support sum/avg; the abstract
	// base xs:duration (with both month and second parts) does not (fn-sum-9).
	if t != XSdayTimeDuration && t != XSyearMonthDuration {
		return 0, false
	}
	for _, a := range atoms[1:] {
		if a.T != t {
			return 0, false
		}
	}
	return t, true
}

var negZero = math.Copysign(0, -1)

func aggregate(o Object, op string, zero Object, coll func(a, b string) int) (Object, error) {
	switch v := o.(type) {
	case NodeSet:
		if r, ok := aggregatePlainNodes(v, op); ok {
			return r, nil
		}
	case *xmltree.Node:
		if r, ok := aggregatePlainNodes(NodeSet{v}, op); ok {
			return r, nil
		}
	case Sequence:
		if r, ok := aggregateNumbers(v, op); ok {
			return r, nil
		}
	}
	return aggregateGeneral(o, op, zero, coll)
}

// aggregatePlainNodes is aggregate over a set of plain nodes (each atomizes
// to the xs:untypedAtomic of its string value, which rule 1 casts to
// xs:double): the doubles are read from the strings and summed, averaged or
// compared as aggregateGeneral's double branch does, without an untyped
// atom and a double atom per node — a sum over a group of records built
// two atoms per record only to add two doubles. ok is false, and the
// general path answers (with its errors), for an empty set, a node that is
// not plain or a string that is not a double.
func aggregatePlainNodes(ns NodeSet, op string) (Object, bool) {
	if len(ns) == 0 {
		return nil, false
	}
	s, best := negZero, 0.0
	hasNaN := false
	for i, nd := range ns {
		if !NodeAtomizesUntyped(nd) {
			return nil, false
		}
		f, ok := doubleOfLexical(nd.StringValue())
		if !ok {
			return nil, false
		}
		s += f
		if math.IsNaN(f) {
			hasNaN = true
		}
		switch {
		case i == 0:
			best = f
		case op == "min" && f < best, op == "max" && f > best:
			best = f
		}
	}
	switch op {
	case "sum":
		return NewDouble(s), true
	case "avg":
		return NewDouble(s / float64(len(ns))), true
	case "min", "max":
		if hasNaN {
			return NewDouble(math.NaN()), true
		}
		return NewDouble(best), true
	}
	return nil, false
}

// aggregateNumbers is aggregate over values that are all xs:integer (of the compact form)
// or all xs:double, as aggregateGeneral has it, without a list of them; ok is
// false for all else.
func aggregateNumbers(seq Sequence, op string) (Object, bool) {
	if len(seq) < 2 {
		return nil, false
	}
	first, ok := seq[0].(*Atomic)
	if !ok || first.T != XSinteger && first.T != XSdouble {
		return nil, false
	}
	best, sum, sumF, hasNaN := first, int64(0), negZero, false
	for _, it := range seq {
		a, ok := it.(*Atomic)
		if !ok || a.T != first.T || a.st != nil {
			return nil, false
		}
		if a.T == XSdouble {
			hasNaN = hasNaN || math.IsNaN(a.f)
			sumF += a.f
			if op == "min" && a.f < best.f || op == "max" && a.f > best.f {
				best = a
			}
			continue
		}
		n, ok := a.intFast()
		if !ok {
			return nil, false
		}
		if op == "min" || op == "max" {
			if b, _ := best.intFast(); n != b && (n > b) == (op == "max") {
				best = a
			}
		} else if sum, ok = addInt64(sum, n); !ok {
			return nil, false
		}
	}
	if op == "min" || op == "max" {
		if hasNaN {
			best = NewDouble(math.NaN())
		}
		return best, true
	}
	var total *Atomic
	if first.T == XSinteger {
		total = NewInteger(sum)
	} else {
		total = NewDouble(sumF)
	}
	if op == "avg" {
		return averageOf(total, int64(len(seq))), true
	}
	return total, true
}

// aggregateGeneral is aggregate on atomized items.
func aggregateGeneral(o Object, op string, zero Object, coll func(a, b string) int) (Object, error) {
	items := Items(o)
	atoms := make([]*Atomic, 0, len(items))
	for _, it := range items {
		var one [1]Item
		as := one[:]
		x, n, err := atomizeOne(it)
		if err == nil && n == 1 {
			as[0] = x
		} else if as, err = Atomize(it); err != nil {
			return nil, err
		}
		for _, x := range as {
			if a, ok := x.(*Atomic); ok {
				// Rule 1 of every aggregate: untypedAtomic is cast to xs:double
				// — FORG0001 if it will not cast, and a double thereafter
				// (K-SeqMINFunc-36/37: min((untypedAtomic("3"), "a string"))).
				if a.T == XSuntypedAtomic {
					if a, err = CastTo(a, XSdouble); err != nil {
						return nil, err
					}
				}
				atoms = append(atoms, a)
			}
		}
	}
	if len(atoms) == 0 {
		if op == "sum" {
			if zero != nil {
				return zero, nil
			}
			return NewInteger(0), nil
		}
		return emptySeq, nil
	}

	allNum := true
	for _, a := range atoms {
		if !a.IsNumeric() {
			allNum = false
			break
		}
	}
	if !allNum {
		if op == "sum" || op == "avg" {
			// sum/avg over a uniform duration family (all xs:dayTimeDuration or
			// all xs:yearMonthDuration): add componentwise, then divide by the
			// count for avg (fn-sum-1/3/4, fn-avg-mix-args-002).
			if dt, ok := uniformDurationType(atoms); ok {
				tot := Duration{}
				for _, a := range atoms {
					// Guard the month accumulator against int overflow — a huge
					// yearMonthDuration total is FODT0002 (cbcl-avg-003).
					if (a.durv().Months > 0 && tot.Months > math.MaxInt-a.durv().Months) ||
						(a.durv().Months < 0 && tot.Months < math.MinInt-a.durv().Months) {
						return nil, fmt.Errorf("err:FODT0002: duration overflow in %s", op)
					}
					tot.Months += a.durv().Months
					tot.Secs = addSecs(tot.Secs, a.durv().Secs)
				}
				if op == "avg" {
					n := float64(len(atoms))
					tot.Months = int(math.Floor(float64(float64(tot.Months)/n) + 0.5))
					tot.Secs = normSecs(tot.Secs / n)
				}
				return NewDuration(dt, tot), nil
			}
			for _, a := range atoms {
				if !a.IsNumeric() {
					return nil, fmt.Errorf("err:FORG0006: %s of values that are not all numbers, or durations of one type: %s", op, describeItem(a))
				}
			}
		}
		// min/max need an ORDERED type — the matrix the lt operator applies:
		// plain xs:duration, QName and the gregorians are not ordered, and the
		// two concrete duration subtypes only order within their own family
		// (fn-min/max-8/9, K-SeqMINFunc-38).
		best, hasString := atoms[0], false
		for _, a := range atoms {
			if cmpTypeError("<", a, a) != nil {
				return nil, fmt.Errorf("err:FORG0006: %s of unordered type %s", op, a.T)
			}
			hasString = hasString || isStringType(a.T)
		}
		for _, a := range atoms[1:] {
			if cmpTypeError("<", best, a) != nil {
				return nil, fmt.Errorf("err:FORG0006: %s of incomparable values %s and %s", op, best.T, a.T)
			}
			var cmp int
			var ok bool
			if coll != nil && isComparableAsString(best) && isComparableAsString(a) {
				cmp, ok = coll(best.Lexical(), a.Lexical()), true
			} else {
				cmp, ok = atomicCompare(best, a)
			}
			if !ok {
				return nil, fmt.Errorf("err:FORG0006: %s of incomparable values", op)
			}
			if (op == "min" && cmp > 0) || (op == "max" && cmp < 0) {
				best = a
			}
		}
		// An xs:anyURI among xs:string values is promoted to xs:string (fn-min/max-16).
		if best.T == XSanyURI && hasString {
			return NewString(best.s), nil
		}
		return best, nil
	}

	// numeric: promote to the common type.
	rank := 1
	hasNaN := false
	for _, a := range atoms {
		if r := numRank(a.T); r > rank {
			rank = r
		}
		if (a.T == XSdouble || a.T == XSfloat) && math.IsNaN(a.f) {
			hasNaN = true
		}
	}
	kind := rankType(rank)

	switch op {
	case "min", "max":
		if hasNaN {
			if kind == XSfloat {
				return NewFloat(math.NaN()), nil
			}
			return NewDouble(math.NaN()), nil
		}
		// Decimals and integers alone compare by value; with an xs:float or
		// xs:double among them every value is one (F&O 3.1 §14.4.3).
		best := atoms[0]
		for _, a := range atoms[1:] {
			var c int
			if kind == XSfloat || kind == XSdouble {
				c = cmp.Compare(a.Float(), best.Float())
			} else {
				c = compareExact(a, best)
			}
			if op == "min" && c < 0 || op == "max" && c > 0 {
				best = a
			}
		}
		// Float/double promotion converts the winner; within the decimal/
		// integer tower subtype substitution keeps the item's own type
		// (fn-min/max-14/15: max((xs:positiveInteger, xs:unsignedShort)) is
		// the xs:unsignedShort item, which is also an xs:nonNegativeInteger).
		if kind == XSfloat || kind == XSdouble {
			return castNumeric(best, kind), nil
		}
		return best, nil
	case "sum":
		if len(atoms) == 1 {
			// A single value is its own sum, type included
			// (K2-SeqSUMFunc-4: sum(xs:unsignedShort) is an xs:unsignedShort).
			return atoms[0], nil
		}
		return sumNumeric(atoms, kind), nil
	default: // avg
		return averageOf(sumNumeric(atoms, kind), int64(len(atoms))), nil
	}
}

// averageOf is the sum s of n numbers divided by n.
func averageOf(s *Atomic, n int64) *Atomic {
	switch {
	case isIntegerType(s.T):
		if m, ok := s.intFast(); ok {
			if d, ok := intDivFast(m, n); ok {
				return d
			}
		}
		return NewDecimal(new(big.Rat).SetFrac(s.bigInt(), big.NewInt(n)))
	case s.T == XSdecimal:
		if m, sc, ok := s.decFast(); ok {
			if d, ok := decDiv(m, sc, n, 0); ok {
				return d
			}
		}
		return NewDecimal(new(big.Rat).Quo(s.rat(), new(big.Rat).SetInt64(n)))
	case s.T == XSfloat:
		return NewFloat(s.f / float64(n))
	default:
		return NewDouble(s.f / float64(n))
	}
}

// fnMinMax implements fn:min / fn:max with the optional $collation argument
// (an unsupported URI is FOCH0002 — K2-SeqMINFunc-4), falling back to the
// in-scope default collation when the argument is absent.
func fnMinMax(c *Context, op string, a []Object) (Object, error) {
	var coll func(a, b string) int
	if len(a) >= 2 {
		var err error
		if coll, err = collationArg(c, a[1]); err != nil {
			return nil, err
		}
	} else {
		coll = ctxCollation(c)
	}
	return aggregate(arg(a, 0), op, nil, coll)
}

// --- higher-order functions -------------------------------------------------

func asFunc(o Object) (*Function, bool) {
	switch v := firstItem(o).(type) {
	case *Function:
		return v, true
	case *Map, *Array:
		// Maps and arrays ARE function items of arity 1 (key lookup / index):
		// fn:for-each(("we","th"), $map) applies the map (map-get-100).
		item := v
		return &Function{Arity: 1, Call: func(args []Object) (Object, error) {
			return callItemAsFunction(item, args)
		}}, true
	}
	return nil, false
}

// hofFuncArg returns the function argument of a higher-order function: it
// is one callable item (a function, or a map/array applied as one), and its
// arity must be the one the parameter type declares: a mismatch (fold-left-010,
// for-each-pair-901: deep-equal#3 where function(item(), item()) is required)
// is XPTY0004.
func hofFuncArg(fn string, o Object, arity int) (*Function, error) {
	f, _ := asFunc(o) // (one function: checkSig)
	if f.Arity != arity {
		return nil, fmt.Errorf("err:XPTY0004: %s expects a function of arity %d, got arity %d", fn, arity, f.Arity)
	}
	return f, nil
}

func fnForEach(c *Context, a []Object) (Object, error) {
	fn, err := hofFuncArg("fn:for-each", arg(a, 1), 1)
	if err != nil {
		return nil, err
	}
	var out []Item
	in, call := arg(a, 0), callArgs{fn: fn}
	for i, n := 0, itemCount(in); i < n; i++ {
		r, err := call.call(singleItem(itemAt(in, i)))
		if err != nil {
			return nil, err
		}
		if out == nil {
			out = make([]Item, 0, min(n-i, 8)) // most give an item each
		}
		out = appendItems(out, r)
	}
	return FromItems(out), nil
}

func fnFilter(c *Context, a []Object) (Object, error) {
	pred, err := hofFuncArg("fn:filter", arg(a, 1), 1)
	if err != nil {
		return nil, err
	}
	var out []Item
	in, call := arg(a, 0), callArgs{fn: pred}
	if pred.inline != nil && itemCount(in) >= callMemoMin {
		if v, ok := pred.inline.filterOver(in); ok {
			return v, nil
		}
	}
	for i, n := 0, itemCount(in); i < n; i++ {
		it := itemAt(in, i)
		r, err := call.call(singleItem(it))
		if err != nil {
			return nil, err
		}
		// The predicate is declared function(item()) as xs:boolean, so its
		// result must be exactly one xs:boolean — a non-boolean result (e.g.
		// normalize-space#1's string) is a type error, not an EBV coercion
		// (filter-901); a map/array predicate returns the stored value.
		b, ok := singleBoolean(r)
		if !ok {
			if b, err = convertedBoolean(r, "fn:filter"); err != nil {
				return nil, err
			}
		}
		if b {
			out = append(out, it)
		}
	}
	return FromItems(out), nil
}

// singleBoolean returns the boolean value of an object that is exactly one
// xs:boolean item, and ok=false otherwise.
func singleBoolean(o Object) (val, ok bool) {
	if itemCount(o) != 1 {
		return false, false
	}
	switch v := itemAt(o, 0).(type) {
	case bool:
		return v, true
	case *Atomic:
		if v.T == XSboolean {
			return v.Bool(), true
		}
	}
	return false, false
}

// convertedBoolean brings the result of a predicate to the xs:boolean its type
// declares, by the function conversion rules (function coercion, XPath 3.1
// §3.1.5.3): it is atomized and an xs:untypedAtomic value is cast.
func convertedBoolean(o Object, fn string) (bool, error) {
	atoms, err := Atomize(o)
	if err != nil {
		return false, err
	}
	if len(atoms) == 1 {
		if at, ok := atoms[0].(*Atomic); ok && at.T == XSuntypedAtomic {
			c, err := CastTo(at, XSboolean)
			if err != nil {
				return false, err
			}
			return c.Bool(), nil
		}
		if b, ok := singleBoolean(singleItem(atoms[0])); ok {
			return b, nil
		}
	}
	return false, fmt.Errorf("err:XPTY0004: the predicate of %s must return one xs:boolean", fn)
}

func fnFoldLeft(c *Context, a []Object) (Object, error) {
	fn, err := hofFuncArg("fn:fold-left", arg(a, 2), 2)
	if err != nil {
		return nil, err
	}
	acc := arg(a, 1)
	in, call := arg(a, 0), callArgs{fn: fn}
	for i, n := 0, itemCount(in); i < n; i++ {
		r, err := call.call2(acc, singleItem(itemAt(in, i)))
		if err != nil {
			return nil, err
		}
		acc = r
	}
	return acc, nil
}

func fnFoldRight(c *Context, a []Object) (Object, error) {
	fn, err := hofFuncArg("fn:fold-right", arg(a, 2), 2)
	if err != nil {
		return nil, err
	}
	acc := arg(a, 1)
	in, call := arg(a, 0), callArgs{fn: fn}
	for i := itemCount(in) - 1; i >= 0; i-- {
		r, err := call.call2(singleItem(itemAt(in, i)), acc)
		if err != nil {
			return nil, err
		}
		acc = r
	}
	return acc, nil
}

func fnForEachPair(c *Context, a []Object) (Object, error) {
	fn, err := hofFuncArg("fn:for-each-pair", arg(a, 2), 2)
	if err != nil {
		return nil, err
	}
	xs, ys, call := arg(a, 0), arg(a, 1), callArgs{fn: fn}
	n := min(itemCount(xs), itemCount(ys))
	var out []Item
	for i := 0; i < n; i++ {
		r, err := call.call2(singleItem(itemAt(xs, i)), singleItem(itemAt(ys, i)))
		if err != nil {
			return nil, err
		}
		out = appendItems(out, r)
	}
	return FromItems(out), nil
}

// fnSort implements fn:sort($input [, $collation [, $key]]) with the F&O 3.1
// rules array:sort already applies (maKeySeqCompareColl): every item's key is
// the ATOMIZED result of $key (or the item itself), keys are compared as
// sequences with lt semantics — NaN sorts least and equals NaN, a shorter key
// is a prefix-less (fn-sort-17/18/19), untypedAtomic is a string — under the
// collation for string-family keys (fn-sort-collation-4/5), and an
// incomparable pair such as (1, "a") is XPTY0004 (fn-sort-error-1/2/3). The
// sort is stable.
func fnSort(c *Context, a []Object) (Object, error) {
	items := Items(arg(a, 0))
	var uri Object
	if len(a) >= 2 {
		uri = arg(a, 1)
	}
	coll, collKeys, err := sortCollation(c, uri)
	if err != nil {
		return nil, err
	}
	var keyFn *Function
	if len(a) >= 3 {
		fn, err := hofFuncArg("fn:sort", arg(a, 2), 1)
		if err != nil {
			return nil, err
		}
		keyFn = fn
	}
	keys := make([][]Item, len(items))
	call := callArgs{fn: keyFn}
	for i, it := range items {
		k := singleItem(it)
		if keyFn != nil {
			r, err := call.call(k)
			if err != nil {
				return nil, err
			}
			k = r
		}
		atoms, err := Atomize(k)
		if err != nil {
			return nil, err
		}
		keys[i] = atoms
	}
	idx, err := sortedPlaces(keys, coll, collKeys)
	if err != nil {
		return nil, err
	}
	out := make([]Item, len(items))
	for i, k := range idx {
		out[i] = items[k]
	}
	return FromItems(out), nil
}

// --- math: functions --------------------------------------------------------

// math1 wraps a single-argument math function: an empty first argument yields
// the empty sequence (the F&O math: functions take xs:double?), otherwise the
// double result (NaN/±Inf propagate naturally).
func math1(f func(float64) float64) coreFunc {
	return func(c *Context, a []Object) (Object, error) {
		if numIsEmpty(arg(a, 0)) {
			return emptySeq, nil
		}
		return NewDouble(f(ToNumber(arg(a, 0)))), nil
	}
}

var mathFuncs = map[string]coreFunc{
	"pi":    func(c *Context, a []Object) (Object, error) { return NewDouble(math.Pi), nil },
	"sqrt":  math1(math.Sqrt),
	"sin":   math1(sinOf),
	"cos":   math1(cosOf),
	"exp":   math1(expOf),
	"log":   math1(logOf),
	"log10": math1(log10),
	"pow": func(c *Context, a []Object) (Object, error) {
		if numIsEmpty(arg(a, 0)) {
			return emptySeq, nil
		}
		return NewDouble(pow(ToNumber(arg(a, 0)), ToNumber(arg(a, 1)))), nil
	},
}

// --- map: functions ---------------------------------------------------------

// mapParam is argument i of a parameter declared map(*): one map, or the
// argument check (checkSig) would have refused the call.
func mapParam(a []Object, i int) *Map {
	o := arg(a, i)
	if m, ok := o.(*Map); ok {
		return m
	}
	m, _ := firstItem(o).(*Map)
	return m
}

// mapKeyArg returns the single atomic key an argument must hold ($key as
// xs:anyAtomicType): nodes atomize; an empty or plural result is XPTY0004
// (map-get-901/902, map-contains-901/902).
func mapKeyArg(fn string, a []Object, i int) (Item, error) {
	switch v := arg(a, i).(type) {
	case *Atomic:
		return v, nil // its own atomization
	case string:
		return NewString(v), nil // what Atomize builds for it, without the slice
	}
	items, err := Atomize(arg(a, i))
	if err != nil {
		return nil, err
	}
	if len(items) != 1 {
		return nil, fmt.Errorf("err:XPTY0004: map:%s requires exactly one atomic key, got %d items", fn, len(items))
	}
	return items[0], nil
}

var mapFuncs = map[string]coreFunc{
	"get": func(c *Context, a []Object) (Object, error) {
		m := mapParam(a, 0)
		if s, ok := arg(a, 1).(string); ok {
			return m.Get(s), nil // a plain string's key is the string's own
		}
		k, err := mapKeyArg("get", a, 1)
		if err != nil {
			return nil, err
		}
		return m.Get(k), nil
	},
	"contains": func(c *Context, a []Object) (Object, error) {
		m := mapParam(a, 0)
		k, err := mapKeyArg("contains", a, 1)
		if err != nil {
			return nil, err
		}
		return m.Contains(k), nil
	},
	"size": func(c *Context, a []Object) (Object, error) {
		return NewInteger(int64(mapParam(a, 0).Size())), nil
	},
	"keys": func(c *Context, a []Object) (Object, error) {
		m := mapParam(a, 0)
		if c != nil && c.ArgStack != nil && m.Size() >= callMemoMin && !disableLazy {
			// A map never changes, so its keys are one sequence, in which
			// a loop's comparisons find what they look for (eqIndex).
			if k := &c.ArgStack.keys; k.of != m {
				k.of, k.v = m, FromItems(m.Keys())
			}
			return c.ArgStack.keys.v, nil
		}
		return FromItems(m.Keys()), nil
	},
	"put": func(c *Context, a []Object) (Object, error) {
		m := mapParam(a, 0)
		k, err := mapKeyArg("put", a, 1)
		if err != nil {
			return nil, err
		}
		return m.With(k, arg(a, 2)), nil
	},
	"remove": func(c *Context, a []Object) (Object, error) {
		m := mapParam(a, 0)
		// $keys as xs:anyAtomicType*: every listed key is removed; absent
		// keys are ignored (map-remove-017/019).
		keys, err := Atomize(arg(a, 1))
		if err != nil {
			return nil, err
		}
		if len(keys) <= 8 {
			// Without looks through the list per entry.
			drop := make([]mkey, len(keys))
			for i, k := range keys {
				drop[i] = mapKey(k)
			}
			return m.Without(drop), nil
		}
		drop := map[mkey]bool{}
		for _, k := range keys {
			drop[mapKey(k)] = true
		}
		nm := NewMap()
		for _, k := range m.Keys() {
			if !drop[mapKey(k)] {
				nm.Put(k, m.Get(k))
			}
		}
		return nm, nil
	},
	"entry": func(c *Context, a []Object) (Object, error) {
		k, err := mapKeyArg("entry", a, 0)
		if err != nil {
			return nil, err
		}
		return MapEntry(k, arg(a, 1)), nil
	},
	"merge": func(c *Context, a []Object) (Object, error) {
		// The optional $options map carries "duplicates":
		// use-first (default) | use-last | use-any | reject | combine.
		dup := "use-first"
		if len(a) >= 2 {
			// $options as map(*) — when supplied it must be exactly one map
			// (map-merge-026: an empty second argument is XPTY0004).
			d, present, err := stringOption(mapParam(a, 1), "duplicates")
			if err != nil {
				return nil, err
			}
			if present {
				dup = d
				switch dup {
				case "use-first", "use-last", "use-any", "reject", "combine":
				default:
					return nil, fmt.Errorf("err:FOJS0005: invalid duplicates value %q", dup)
				}
			}
		}
		var out *Map
		// The values combined under a key are gathered and stored once, at
		// the end, with the last key item (as Put replaces it).
		type combined struct {
			key   Item
			first Object // what the first map has, and
			items []Item // what the others add
		}
		var byKey map[mkey]*combined
		var gathered []*combined
		maps := Items(arg(a, 0))
		if len(maps) > 1 {
			// map:merge(($map, map{...})): what follows is put into a map
			// that shares all of the first (as map:put's result does).
			if m, ok := maps[0].(*Map); ok && m.Size() >= callMemoMin && !disableLazy {
				out, maps = m.share(), maps[1:]
			} else if last, isMap := maps[1].(*Map); ok && isMap && len(maps) == 2 && (dup == "use-first" || dup == "use-last") && last.Size() >= max(callMemoMin, 4*m.Size()) && !disableLazy {
				// map:merge((map{...}, $map))
				return last.behind(m, dup == "use-last"), nil
			}
		}
		var room []hentry
		if out == nil {
			// A few entries: one allocation holds the map (newMapBlock).
			n := 0
			for _, it := range maps {
				if m, ok := it.(*Map); ok {
					n += m.Size()
				}
				if n > 8 {
					n = 0
					break
				}
			}
			out, room = newMapBlock(n)
		}
		for _, it := range maps {
			m, ok := it.(*Map)
			if !ok {
				continue
			}
			for _, slot := range m.order {
				from := m.root.find(slot.h, slot.k)
				has := out.root.find(slot.h, slot.k)
				if has == nil || dup == "use-last" || dup == "use-any" {
					var e *hentry
					if len(room) > 0 {
						e, room = &room[0], room[1:]
					} else {
						e = new(hentry)
					}
					*e = *from
					out.place(e)
					continue
				}
				switch dup {
				case "reject":
					return nil, fmt.Errorf("err:FOJS0003: duplicate key on map:merge with duplicates=reject")
				case "combine":
					g := byKey[slot.k]
					if g == nil {
						if byKey == nil {
							byKey = map[mkey]*combined{}
						}
						g = &combined{first: has.val}
						byKey[slot.k] = g
						gathered = append(gathered, g)
					}
					g.key, g.items = from.key, appendItems(g.items, from.val)
				}
				// use-first: keep the existing entry.
			}
		}
		for _, g := range gathered {
			if n := itemCount(g.first); n >= growMin && n >= len(g.items) && c != nil {
				out.Put(g.key, c.ArgStack.Join(nil, g.first, g.items))
				continue
			}
			out.Put(g.key, FromItems(append(appendItems(make([]Item, 0, 1+len(g.items)), g.first), g.items...)))
		}
		return out, nil
	},
	"for-each": func(c *Context, a []Object) (Object, error) {
		m := mapParam(a, 0)
		fn, err := hofFuncArg("map:for-each", arg(a, 1), 2)
		if err != nil {
			return nil, err
		}
		var out []Item
		call := callArgs{fn: fn}
		for _, k := range m.Keys() {
			r, err := call.call2(singleItem(k), m.Get(k))
			if err != nil {
				return nil, err
			}
			out = appendItems(out, r)
		}
		return FromItems(out), nil
	},
}

// --- array: functions -------------------------------------------------------

var arrayFuncs = map[string]coreFunc{
	"size": func(c *Context, a []Object) (Object, error) {
		return NewInteger(int64(arrayParam(a, 0).Size())), nil
	},
	"get": func(c *Context, a []Object) (Object, error) {
		ar := arrayParam(a, 0)
		// $position is exactly one xs:integer (array-get-007: a plural
		// position is XPTY0004).
		i, err := sqIntegerArg("array:get", arg(a, 1))
		if err != nil {
			return nil, err
		}
		if i < 1 || i > ar.Size() {
			return nil, fmt.Errorf("err:FOAY0001: array index %d out of bounds [1,%d]", i, ar.Size())
		}
		return ar.Get(i), nil
	},
	"append": func(c *Context, a []Object) (Object, error) {
		ar := arrayParam(a, 0)
		return ar.Append(arg(a, 1)), nil
	},
	"flatten": func(c *Context, a []Object) (Object, error) {
		var out []Item
		var flat func(o Object)
		flat = func(o Object) {
			for _, it := range Items(o) {
				if ar, ok := it.(*Array); ok {
					for _, m := range ar.Members() {
						flat(m)
					}
				} else {
					out = append(out, it)
				}
			}
		}
		flat(arg(a, 0))
		return FromItems(out), nil
	},
	"join": func(c *Context, a []Object) (Object, error) {
		arrays := Items(arg(a, 0))
		if len(arrays) > 0 {
			// A long array lengthened by short ones shares its members, as
			// array:append's result does.
			if ar, ok := arrays[0].(*Array); ok && ar.Size() >= growMin {
				rest := 0
				for _, it := range arrays[1:] {
					if more, ok := it.(*Array); ok {
						rest += more.Size()
					}
				}
				if 4*rest <= ar.Size() {
					for _, it := range arrays[1:] {
						if more, ok := it.(*Array); ok {
							for _, m := range more.Members() {
								ar = ar.Append(m)
							}
						}
					}
					return ar, nil
				}
			}
		}
		var members []Object
		for _, it := range arrays {
			if ar, ok := it.(*Array); ok {
				checkJoined(len(members) + ar.Size())
				members = append(members, ar.Members()...)
			}
		}
		return NewArray(members), nil
	},
	"for-each": func(c *Context, a []Object) (Object, error) {
		ar := arrayParam(a, 0)
		fn, err := hofFuncArg("array:for-each", arg(a, 1), 1)
		if err != nil {
			return nil, err
		}
		members := make([]Object, ar.Size())
		call := callArgs{fn: fn}
		for i, m := range ar.Members() {
			r, err := call.call(m)
			if err != nil {
				return nil, err
			}
			members[i] = r
		}
		return NewArray(members), nil
	},
}

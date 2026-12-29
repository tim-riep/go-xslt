package xpath

import (
	"cmp"
	"slices"
	"sort"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// $rows[@price > $limit], $all[number(@from) le $d and number(@to) ge $d],
// //item[starts-with(@code, $prefix)]: an ordering picks no candidates from a
// hash table, but which value each of them has need not be found out again
// for every reference. The second evaluation over the same candidates writes
// the values down in a column, and that one and the later ones read it.
//
// As with the index, a column answers only for one string or one number (or
// nothing) of each candidate, beside one value of the same sort.

// scanComp is one of the comparisons, all of which a candidate has to pass.
type scanComp struct {
	key   Expr // reads the candidate
	other Expr // does not read the focus
	op    string
	value bool // a value comparison
	text  bool // op is contains, starts-with or ends-with
}

// maxScanComps bounds the comparisons of a plan.
const maxScanComps = 4

// scanPlan returns a plan for pred when it is an ordering, != or one of the
// three functions, or a conjunction with such.
func scanPlan(pred Expr, ctx *Context) *lookupPlan {
	if exprPosUse(pred)&(posReads|posLast) != 0 {
		return nil
	}
	p := &lookupPlan{exact: true}
	var add func(e Expr)
	add = func(e Expr) {
		if b, ok := e.(*BinaryExpr); ok && b.Op == "and" {
			add(b.L)
			add(b.R)
			return
		}
		// (Only the comparisons before anything else: an error of what comes
		// first is not passed over.)
		if c, ok := scanCompOf(e, ctx); ok && p.exact && len(p.scan) < maxScanComps {
			p.scan = append(p.scan, c)
		} else {
			p.exact = false
		}
	}
	add(pred)
	if len(p.scan) == 0 {
		return nil
	}
	return p
}

func scanCompOf(e Expr, ctx *Context) (c scanComp, ok bool) {
	switch v := e.(type) {
	case *CompareExpr:
		if v.genID || v.Kind == compNode {
			return c, false
		}
		c.value = v.Kind == compValue
		c.op = v.Op
		if c.value {
			c.op = valueOpToSym(v.Op)
		}
		switch {
		case readsNode(v.L, ctx) && focusFree(v.R, ctx):
			c.key, c.other = v.L, v.R
		case readsNode(v.R, ctx) && focusFree(v.L, ctx):
			c.key, c.other, c.op = v.R, v.L, swapOp(c.op)
		default:
			return c, false
		}
		return c, true
	case *FuncCall:
		if v.Prefix != "" || len(v.Args) != 2 || !readsNode(v.Args[0], ctx) || !focusFree(v.Args[1], ctx) {
			return c, false
		}
		switch v.Local {
		case "contains", "starts-with", "ends-with":
			return scanComp{key: v.Args[0], other: v.Args[1], op: v.Local, text: true}, true
		}
	}
	return c, false
}

// column holds the value of each candidate: in strs or in nums.
type column struct {
	size    int
	strs    []string
	nums    []float64
	missing []bool // nil: every candidate has a value
	untyped bool   // strs are untyped: nums holds them too, once tried
	tried   bool

	// The values in ascending order, once the candidates that pass were
	// counted a few times: count(//x[@n < $n]) is a search in it.
	counted    int
	sortedNums []float64
	sortedStrs []string

	// Whether nums and strs rise from candidate to candidate, each having a
	// value: 1 yes, -1 no, 0 not looked at. Dates and numbers often do.
	numsRise, strsRise int8
}

// rises reports whether vals rise, which *known remembers.
func rises[T cmp.Ordered](c *column, vals []T, known *int8) bool {
	if *known == 0 {
		*known = 1
		for i, v := range vals {
			if c.missing != nil && c.missing[i] || v != v || i > 0 && v < vals[i-1] {
				*known = -1
				break
			}
		}
	}
	return *known > 0
}

// narrow returns the part of the candidates lo to hi that pass t, when the
// column's values rise, and whether it did.
func (t *scanTest) narrow(lo, hi int) (int, int, bool) {
	switch t.op {
	case "<", "<=", ">", ">=":
	default:
		return lo, hi, false
	}
	var from, to int
	if t.strs != nil {
		if !rises(t.col, t.strs, &t.col.strsRise) {
			return lo, hi, false
		}
		from, to = orderedPart(t.strs, t.op, t.str)
	} else {
		if !rises(t.col, t.nums, &t.col.numsRise) {
			return lo, hi, false
		}
		from, to = orderedPart(t.nums, t.op, t.num)
	}
	lo, hi = max(lo, from), min(hi, to)
	return lo, max(lo, hi), true
}

// orderedPart is the part of the rising vals that are op v.
func orderedPart[T cmp.Ordered](vals []T, op string, v T) (from, to int) {
	if v != v {
		return 0, 0
	}
	above := op == "<=" || op == ">" // the border is behind the equal ones
	at := sort.Search(len(vals), func(i int) bool { return vals[i] > v || !above && vals[i] == v })
	if op == ">" || op == ">=" {
		return at, len(vals)
	}
	return 0, at
}

// columnCounts is how often the candidates are counted one by one.
const columnCounts = 4

// countable reports whether p's candidates that pass are counted by order.
func (p *lookupPlan) countable() bool {
	if p.scan == nil || !p.exact || len(p.scan) != 1 || len(p.preds) != 1 || p.each {
		return false
	}
	switch p.scan[0].op {
	case "<", "<=", ">", ">=":
		return true
	}
	return false
}

// count returns how many candidates have a value that passes t; ok is false
// when they are to be counted one by one.
func (t *scanTest) count(s *ArgStack) (n int, ok bool) {
	c := t.col
	if c.counted++; c.counted <= columnCounts {
		return 0, false
	}
	if t.strs != nil {
		if c.sortedStrs == nil {
			c.sortedStrs = sortedValues(c, t.strs)
			s.memoNodes += len(c.sortedStrs)
		}
		return countOrdered(c.sortedStrs, t.op, t.str), true
	}
	if c.sortedNums == nil {
		c.sortedNums = sortedValues(c, t.nums)
		s.memoNodes += len(c.sortedNums)
	}
	return countOrdered(c.sortedNums, t.op, t.num), true
}

// sortedValues are the values of c that are there and no NaN, which nothing
// is less or greater than.
func sortedValues[T cmp.Ordered](c *column, vals []T) []T {
	out := make([]T, 0, len(vals))
	for i, v := range vals {
		if (c.missing == nil || !c.missing[i]) && v == v {
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return out
}

func countOrdered[T cmp.Ordered](vals []T, op string, v T) int {
	from, to := orderedPart(vals, op, v)
	return to - from
}

// newColumns makes the columns of comps, nil when one cannot be made.
func newColumns(comps []scanComp, from NodeSet, items []Item, ctx *Context) []column {
	cols := make([]column, len(comps))
	for i, c := range comps {
		x, strs, nums, ok := gatherValues(from, items, c.key, ctx)
		ok = ok && !x.kinded
		if !ok || x.multi || len(strs) > 0 && len(nums) > 0 {
			return nil
		}
		col := &cols[i]
		col.size = x.size()
		col.untyped = len(nums) == 0 && x.untyped
		if len(x.at) < col.size {
			col.missing = make([]bool, col.size)
			for j := range col.missing {
				col.missing[j] = true
			}
			for _, at := range x.at {
				col.missing[at] = false
			}
			if len(nums) > 0 {
				nums = spread(nums, x.at, col.size)
			} else {
				strs = spread(strs, x.at, col.size)
			}
		}
		col.strs, col.nums = strs, nums
	}
	return cols
}

// spread puts the values of the candidates that have one in their places.
func spread[T any](vals []T, at []int32, size int) []T {
	out := make([]T, size)
	for i, p := range at {
		out[p] = vals[i]
	}
	return out
}

// numbers returns the column as doubles; ok is false when a value is no
// number, which the comparison must report.
func (c *column) numbers() ([]float64, bool) {
	if c.strs != nil && !c.tried {
		c.tried = true
		if !c.untyped {
			return nil, false
		}
		nums := make([]float64, len(c.strs))
		for i, s := range c.strs {
			if c.missing != nil && c.missing[i] {
				continue
			}
			f, ok := doubleOfLexical(s)
			if !ok {
				return nil, false
			}
			nums[i] = f
		}
		c.nums = nums
	}
	return c.nums, c.nums != nil
}

// numbers10 is the column as fn:number gives it, for the orderings of 1.0
// compatibility mode, the only ones an expression with that behavior makes.
func (c *column) numbers10() []float64 {
	if c.nums == nil {
		c.nums = make([]float64, len(c.strs))
		for i, s := range c.strs {
			c.nums[i] = doubleOrNaN(s)
		}
	}
	return c.nums
}

// scanTest is a comparison with its value.
type scanTest struct {
	op   string
	col  *column
	nums []float64
	strs []string
	str  string
	num  float64
}

// scanColumns calls hit with the places from lo up to hi of the candidates
// that pass every comparison, from the last with back, until hit returns
// false; ok is false, and hit has not been called, when
// the ordinary evaluation has to decide. Where the candidates from one place
// to another are known to pass it calls whole with the two instead.
func scanColumns(comps []scanComp, cols []column, lo, hi int, back bool, ctx *Context, whole func(from, to int), hit func(i int) bool) (ok bool) {
	var tests [maxScanComps]scanTest
	none, ok := scanTests(comps, cols, ctx, &tests)
	if none || !ok {
		return ok
	}
	hi = min(hi, cols[0].size)
	left := tests[:0]
	for i := range comps {
		var narrowed bool
		if lo, hi, narrowed = tests[i].narrow(lo, hi); !narrowed {
			left = append(left, tests[i])
		}
	}
	if len(left) == 0 {
		whole(lo, hi)
		return true
	}
	tail := left[1:]
	first := &left[0]
	for n := hi - lo; n > 0; n-- {
		i := hi - n
		if back {
			i = lo + n - 1
		}
		if !first.holds(i) {
			continue
		}
		all := true
		for j := range tail {
			if !tail[j].holds(i) {
				all = false
				break
			}
		}
		if all && !hit(i) {
			break
		}
	}
	return true
}

// scanTests evaluates the values comps compare with. none: nothing passes.
func scanTests(comps []scanComp, cols []column, ctx *Context, tests *[maxScanComps]scanTest) (none, ok bool) {
	for i, c := range comps {
		t := &tests[i]
		t.op, t.col = c.op, &cols[i]
		v, err := evalExpr(c.other, ctx)
		if err != nil {
			return false, false
		}
		var s string
		untyped, isStr := false, true
		switch count := itemCount(v); {
		case count > 1:
			return false, false
		case count == 0:
			if !c.text {
				none = true
				continue
			}
		default:
			s, untyped, t.num, isStr, ok = scanValue(itemAt(v, 0))
			if !ok {
				return false, false
			}
		}
		if c.text {
			if !isStr || t.col.strs == nil {
				return false, false
			}
			t.str, t.strs = s, t.col.strs
			continue
		}
		if ctx.BC10 && !c.value && c.op != "=" && c.op != "!=" {
			// XPath 3.1 §3.7.2, 1.0 compatibility mode: fn:number of both sides.
			if isStr {
				t.num = doubleOrNaN(s)
			}
			t.nums = t.col.numbers10()
			continue
		}
		if isStr && t.col.strs != nil {
			t.str, t.strs = s, t.col.strs
			continue
		}
		// A number on one side at least.
		if c.value && (isStr || t.col.strs != nil) {
			return false, false
		}
		if isStr {
			if !untyped {
				return false, false
			}
			if t.num, ok = doubleOfLexical(s); !ok {
				return false, false
			}
		}
		if t.nums, ok = t.col.numbers(); !ok {
			return false, false
		}
	}
	return none, true
}

// scanValue is an item as the string or the number it compares as.
func scanValue(it Item) (s string, untyped bool, f float64, isStr, ok bool) {
	switch v := it.(type) {
	case string:
		return v, false, 0, true, true
	case float64:
		return "", false, v, false, true
	case *Atomic:
		if isComparableAsString(v) {
			return v.Lexical(), v.T == XSuntypedAtomic, 0, true, true
		}
		f, ok = exactDouble(v)
		return "", false, f, false, ok
	case *xmltree.Node:
		if v != nil && v.Untyped() {
			return v.StringValue(), nodeAtomizesUntyped(v), 0, true, true
		}
	}
	return "", false, 0, false, false
}

func (t *scanTest) holds(i int) bool {
	if t.col.missing != nil && t.col.missing[i] {
		// (contains and its kin take nothing for "".)
		if t.strs == nil || len(t.op) <= 2 {
			return false
		}
	}
	if t.strs != nil {
		s := t.strs[i]
		switch t.op {
		case "contains":
			return strings.Contains(s, t.str)
		case "starts-with":
			return strings.HasPrefix(s, t.str)
		case "ends-with":
			return strings.HasSuffix(s, t.str)
		case "=":
			return s == t.str
		}
		return opHolds(t.op, cmp.Compare(s, t.str))
	}
	return numHolds(t.op, t.nums[i], t.num)
}

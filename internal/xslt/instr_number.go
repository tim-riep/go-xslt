package xslt

import (
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// num2Number implements xsl:number. It produces a formatted number (or list of
// numbers) and appends it to the result tree as a text node.
//
// Two modes are supported:
//   - @value present: the expression is evaluated, rounded and each resulting
//     number is formatted directly using @format.
//   - @value absent: the node's position(s) in the source tree are computed
//     according to @level (single|multiple|any), optionally constrained by
//     @count and @from patterns, then formatted.
//
// Formatting: @format (default "1") is a sequence of alphanumeric "tokens"
// separated by punctuation. Each computed number consumes the next token in
// turn; the punctuation between tokens is used to join multi-level numbers.
// Supported token kinds: "1" (decimal), "01" (zero-padded decimal), "a"/"A"
// (alphabetic), "i"/"I" (roman). @grouping-separator + @grouping-size insert
// digit grouping into decimal tokens. @ordinal/@start-at are accepted but only
// best-effort / ignored, per the task spec.
type num2Number struct {
	el *xmltree.Node

	value *xpath.Parsed // @value
	sel   *xpath.Parsed // @select (XSLT 3.0): the node to number, in place of the context node
	count *xpath.Pattern
	from  *xpath.Pattern
	level string // single | multiple | any

	format   *avt
	groupSep *avt
	groupSz  *avt
	ordinal  *avt
	startAt  *avt // @start-at (XSLT 3.0)
	lang     *avt // @lang (used only to select a word-spelling language for "w"/"W" tokens)

	// fmtStatic is @format parsed once at compile time when it embeds no
	// expression (nearly every xsl:number); nil when it is evaluated and
	// parsed per execution. startStatic is a constant, valid @start-at
	// parsed the same way, and startDefault says it shifts nothing (every
	// value 1, the default), so the shift loop is skipped.
	fmtStatic    *num2fmt
	startStatic  []int64
	startDefault bool

	// countPure and fromPure say that whether a node matches @count or @from
	// is a function of the node alone (Pattern.FocusOnly; true for an absent
	// one), so that a count can go on from the node numbered last.
	countPure, fromPure bool
}

func (*num2Number) instr() {}

func init() {
	instrRegistry["number"] = num2Compile
}

func num2Compile(c *compiler, el *xmltree.Node) (instruction, error) {
	n := &num2Number{el: el, level: "single"}

	if v, ok := el.AttrLocal("value"); ok {
		p, err := c.parseXPathFor(el, v)
		if err != nil {
			return nil, errAt(el, "bad value %q: %v", v, err)
		}
		n.value = p
	}
	if v, ok := el.AttrLocal("select"); ok {
		p, err := c.parseXPathFor(el, v)
		if err != nil {
			return nil, errAt(el, "bad select %q: %v", v, err)
		}
		n.sel = p
	}
	if v, ok := el.AttrLocal("count"); ok {
		p, err := c.parsePatternFor(el, v)
		if err != nil {
			return nil, errAt(el, "bad count pattern %q: %v", v, err)
		}
		if err := checkPatternGroupingFuncs(el, p); err != nil {
			return nil, err
		}
		n.count = p
	}
	if v, ok := el.AttrLocal("from"); ok {
		p, err := c.parsePatternFor(el, v)
		if err != nil {
			return nil, errAt(el, "bad from pattern %q: %v", v, err)
		}
		if err := checkPatternGroupingFuncs(el, p); err != nil {
			return nil, err
		}
		n.from = p
	}
	n.countPure = n.count == nil || n.count.FocusOnly()
	n.fromPure = n.from == nil || n.from.FocusOnly()
	if v, ok := el.AttrLocal("level"); ok {
		switch v {
		case "single", "multiple", "any":
			n.level = v
		default:
			return nil, errAt(el, "err:XTSE0020: bad level %q", v)
		}
	}

	fmtStr := "1"
	if v, ok := el.AttrLocal("format"); ok {
		fmtStr = v
	}
	a, err := c.parseAVTFor(el, fmtStr)
	if err != nil {
		return nil, errAt(el, "bad format %q: %v", fmtStr, err)
	}
	n.format = a
	if lit, ok := a.isConstant(); ok {
		if lit == "" {
			lit = "1"
		}
		f := num2parseFormat(lit)
		n.fmtStatic = &f
	}

	if v, ok := el.AttrLocal("grouping-separator"); ok {
		if n.groupSep, err = c.parseAVTFor(el, v); err != nil {
			return nil, errAt(el, "bad grouping-separator: %v", err)
		}
	}
	if v, ok := el.AttrLocal("grouping-size"); ok {
		if n.groupSz, err = c.parseAVTFor(el, v); err != nil {
			return nil, errAt(el, "bad grouping-size: %v", err)
		}
	}
	if v, ok := el.AttrLocal("ordinal"); ok {
		if n.ordinal, err = c.parseAVTFor(el, v); err != nil {
			return nil, errAt(el, "bad ordinal: %v", err)
		}
	}
	startAtStr := "1"
	if v, ok := el.AttrLocal("start-at"); ok {
		startAtStr = v
	}
	if n.startAt, err = c.parseAVTFor(el, startAtStr); err != nil {
		return nil, errAt(el, "bad start-at %q: %v", startAtStr, err)
	}
	if lit, ok := n.startAt.isConstant(); ok {
		starts, err := num2ParseStartAt(lit)
		if err != nil {
			return nil, errAt(el, "err:XTSE0020: invalid start-at %q: %v", lit, err)
		}
		n.startStatic = starts
		n.startDefault = true
		for _, v := range starts {
			if v != 1 {
				n.startDefault = false
			}
		}
	}
	if v, ok := el.AttrLocal("lang"); ok {
		if n.lang, err = c.parseAVTFor(el, v); err != nil {
			return nil, errAt(el, "bad lang: %v", err)
		}
	}
	return n, nil
}

func (n *num2Number) exec(eng *engine, r rt, out *xmltree.Node) error {
	// The one to three numbers of the usual xsl:number live in this array.
	var numBuf [4]num2Val
	nums, nan, err := n.compute(eng, r, numBuf[:0])
	if err != nil {
		return err
	}
	if len(nums) > 0 && !n.startDefault {
		starts := n.startStatic
		if starts == nil {
			startAtStr, err := eng.evalAVT(n.startAt, n.el, r)
			if err != nil {
				return err
			}
			if starts, err = num2ParseStartAt(startAtStr); err != nil {
				return errAt(n.el, "err:XTDE0030: invalid start-at %q: %v", startAtStr, err)
			}
		}
		// Each computed number's (1-based, per-level or per-value) position i
		// is shifted by (start-at value for that position - 1); when fewer
		// start-at values are given than numbers, the last one is repeated,
		// mirroring how a short @format is extended (XSLT 3.0 §12.3).
		for i := range nums {
			k := i
			if k > len(starts)-1 {
				k = len(starts) - 1
			}
			nums[i] = nums[i].addDelta(starts[k] - 1)
		}
	}

	f := n.fmtStatic
	if f == nil {
		formatStr, err := eng.evalAVT(n.format, n.el, r)
		if err != nil {
			return err
		}
		if formatStr == "" {
			formatStr = "1"
		}
		pf := num2parseFormat(formatStr)
		f = &pf
	}
	if nan {
		// With 1.0 behavior a @value that is no number is the string "NaN" in
		// its place within the format (XSLT 3.0 §12.2).
		out.Append(xmltree.NewText(f.prefix + "NaN" + f.suffix))
		return nil
	}
	sep := ""
	if n.groupSep != nil {
		if sep, err = eng.evalAVT(n.groupSep, n.el, r); err != nil {
			return err
		}
	}
	size := 0
	if n.groupSz != nil {
		s, err := eng.evalAVT(n.groupSz, n.el, r)
		if err != nil {
			return err
		}
		v, e := strconv.Atoi(xmltree.TrimSpace(s))
		if e != nil && xmltree.TrimSpace(s) != "" {
			return errAt(n.el, "err:XTDE0030: xsl:number/@grouping-size %q is not an integer", s)
		}
		size = v
	}
	lang := ""
	if n.lang != nil {
		if lang, err = eng.evalAVT(n.lang, n.el, r); err != nil {
			return err
		}
		if lang != "" && !num2isLangTag(lang) {
			return errAt(n.el, "err:XTDE0030: xsl:number/@lang %q is not a valid language code", lang)
		}
	}
	ordinal := ""
	if n.ordinal != nil {
		if ordinal, err = eng.evalAVT(n.ordinal, n.el, r); err != nil {
			return err
		}
	}

	text := num2Format(nums, f, sep, size, lang, ordinal)
	// Also when it is empty: a node of the sequence (XSLT 3.0 §12.3), which
	// goes with the content it is put into.
	out.Append(eng.textNode(text, false))
	return nil
}

// num2ParseStartAt parses a @start-at value: a whitespace-separated sequence
// of signed integers, one per counted level (or per @value sequence item).
func num2ParseStartAt(s string) ([]int64, error) {
	fields := xmltree.Fields(s)
	if len(fields) == 0 {
		return []int64{1}, nil
	}
	out := make([]int64, 0, len(fields))
	for _, f := range fields {
		v, err := strconv.ParseInt(f, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("not an integer: %q", f)
		}
		out = append(out, v)
	}
	return out, nil
}

// compute determines the number sequence to format. With @value the expression
// drives the output; otherwise the source-tree position(s) are counted. The
// bool result is true only for the BC10 "render the literal string NaN
// instead of formatting anything" case (see exec).
//
// buf is the caller's array for the result, appended to.
func (n *num2Number) compute(eng *engine, r rt, buf []num2Val) ([]num2Val, bool, error) {
	if n.value != nil {
		v, err := eng.eval(n.value, n.el, r)
		if err != nil {
			return nil, false, err
		}
		if a, ok := v.(*xpath.Atomic); ok {
			if i, ok := a.Int64(); ok && i >= 0 {
				return append(buf, num2Val{small: i}), false, nil
			}
		}
		items := xpath.Flatten(xpath.Items(v)) // (an array counts by its members)
		if eng.bc10At(n.el) {
			// XSLT 1.0 backwards-compatible processing: @value takes only
			// the FIRST item of a multi-item sequence (the function
			// conversion rules' cardinality relaxation — backwards-011's
			// <one xsl:version="1.0"> numbers just "1" from "1 to 5" where
			// the <two xsl:version="2.0"> sibling numbers every item), and
			// a value that does not convert to a non-negative integer is
			// never a dynamic error (XTDE0980) — it renders as the literal
			// string "NaN" (backwards-015's empty sequence, backwards-016's
			// non-numeric string).
			var f float64
			if len(items) == 0 {
				f = xpath.ToNumber(v)
			} else {
				f = xpath.ToNumber(xpath.FromItems(items[:1]))
			}
			if math.IsNaN(f) || math.IsInf(f, 0) || f < -0.5 {
				return nil, true, nil
			}
			return append(buf, num2Round(f)), false, nil
		}
		// bigs[i] holds an item's EXACT value when it is already an
		// integer-family atomic: routing such a value through float64 would
		// silently round it (number-0111 numbers with 1234567890^3, whose
		// nearest double differs in its last nine digits).
		var fs []float64
		bigs := make([]*big.Int, 0, len(items))
		for _, it := range items {
			bi, _ := xpath.IntegerBig(it)
			bigs = append(bigs, bi)
			fs = append(fs, xpath.ToNumber(xpath.FromItems([]xpath.Item{it})))
		}
		// A genuinely EMPTY @value selection (e.g. a node-selecting expression
		// that matches nothing, number-2402) is treated leniently as "no
		// number" — the W3C suite itself documents this as a discretionary
		// gray area, "number-NaN-handling=pass-through". That's distinct from
		// a present item that cannot be converted to a number at all (e.g. a
		// plain xs:string like 'fizz', which — unlike xs:untypedAtomic — is
		// never automatically promoted to xs:double): outside backward-
		// compatible mode that is a genuine dynamic error, XTDE0980
		// (number-0827).
		emptySelection := len(items) == 0
		if emptySelection {
			fs = append(fs, xpath.ToNumber(v))
		}
		nums := buf
		for i, f := range fs {
			if i < len(bigs) && bigs[i] != nil {
				if bigs[i].Sign() < 0 {
					return nil, false, errAt(n.el, "err:XTDE0980: xsl:number/@value %v is not a non-negative integer", bigs[i])
				}
				// Only a value OUTSIDE int64 needs the arbitrary-precision
				// path: the int64 form is what the full formatter
				// (letter-value, ordinals, Unicode digit families) works on.
				if bigs[i].IsInt64() {
					nums = append(nums, num2Val{small: bigs[i].Int64()})
					continue
				}
				nums = append(nums, num2Val{big: bigs[i]})
				continue
			}
			if math.IsNaN(f) || math.IsInf(f, 0) {
				if emptySelection {
					continue
				}
				return nil, false, errAt(n.el, "err:XTDE0980: xsl:number/@value is not convertible to a number")
			}
			// A genuinely negative @value is a dynamic error too (XTDE0980,
			// number-0604) — the value is a number, just not a valid
			// non-negative integer. -0.5 is rounded to zero (fn:round).
			if f < -0.5 {
				return nil, false, errAt(n.el, "err:XTDE0980: xsl:number/@value %v is not a non-negative integer", f)
			}
			nums = append(nums, num2Round(f))
		}
		return nums, false, nil
	}

	node := r.node
	if n.sel != nil {
		v, err := eng.eval(n.sel, n.el, r)
		if err != nil {
			return nil, false, err
		}
		items := xpath.Items(v)
		// xsl:number/@select must identify exactly one node (XTTE1000).
		if len(items) != 1 {
			return nil, false, errAt(n.el, "err:XTTE1000: xsl:number/@select must select exactly one node (got %d)", len(items))
		}
		nd, ok := items[0].(*xmltree.Node)
		if !ok {
			return nil, false, errAt(n.el, "err:XTTE1000: xsl:number/@select did not select a node")
		}
		node = nd
	} else if node == nil || node.SynthCtx() || node.RealItem() != nil {
		// No @select and no @value: xsl:number numbers the context item,
		// which must be a node. A missing context item, or an atomic context
		// item (itemText), is XTTE0990 (number-0823/0824/1004).
		return nil, false, errAt(n.el, "err:XTTE0990: xsl:number: the context item is absent or is not a node")
	}
	var m num2matcher
	m.init(eng, n)

	switch n.level {
	case "any":
		c, err := n.countAny(&m, node)
		if err != nil {
			return nil, false, err
		}
		if c == 0 {
			// No node up to and including this one (since the last @from
			// boundary, if any) matched @count: xsl:number produces the
			// empty sequence, same as level="single" with no match.
			return nil, false, nil
		}
		return append(buf, num2Val{small: c}), false, nil
	case "multiple":
		nums, err := n.countMultiple(&m, node, buf)
		return nums, false, err
	default: // single
		c, err := n.countSingle(&m, node)
		if err != nil {
			return nil, false, err
		}
		if c == 0 {
			return nil, false, nil
		}
		return append(buf, num2Val{small: c}), false, nil
	}
}

// num2matcher tests candidate nodes against @count and @from. As with
// template-rule matching, current() while testing a candidate node against
// the pattern is that candidate itself, not the node being numbered
// (number-1701/1702/1901: current() in a compound step predicate, or as a
// self-reference in a from/count test, must vary with the node under test).
type num2matcher struct {
	eng *engine
	el  *xmltree.Node
	dns string
	// countStatic and fromStatic are @count's and @from's
	// Pattern.NeedsOnlyDefaultNS, decided once per xsl:number evaluation:
	// that walk over the pattern's steps was repeated for every candidate,
	// which for level="single" is every preceding sibling of the node.
	countStatic, fromStatic bool
	// countNames[:countN] are @count's alternatives when each is one plain
	// element name (Pattern.ElementNames, with the default element
	// namespace applied; countN is 0 for any other @count): a candidate
	// is then compared by kind and name in matchesCount, where Match took
	// five calls per candidate to compare one name — level="single" tests
	// every preceding sibling, level="multiple" the siblings of every
	// ancestor.
	countNames [4]xmltree.Name
	// isCount and notCount are the names tested last that are among them and
	// that are not: a document's elements of one name share it.
	isCount, notCount *xmltree.Name
	countN            int
}

// init readies m, a value on the caller's stack, for one evaluation of n.
func (m *num2matcher) init(eng *engine, n *num2Number) {
	*m = num2matcher{eng: eng, el: n.el, dns: xpathDefaultNS(n.el)}
	if n.count != nil {
		m.countStatic = n.count.NeedsOnlyDefaultNS()
		if m.countStatic {
			var buf [len(m.countNames)]xmltree.Name
			if names, ok := n.count.ElementNames(buf[:0], m.dns); ok && len(names) <= len(m.countNames) {
				m.countN = copy(m.countNames[:], names)
			}
		}
	}
	if n.from != nil {
		m.fromStatic = n.from.NeedsOnlyDefaultNS()
	}
}

// match reports whether node matches p, which reads no more of a Context
// than its default element namespace when static is set.
func (m *num2matcher) match(p *xpath.Pattern, static bool, node *xmltree.Node) (bool, error) {
	eng := m.eng
	if static {
		// A pattern that reads no more of a context than its default
		// element namespace is matched against just that (staticMatchCtx).
		return patternAnswer(p.Match(node, eng.staticMatchCtx(m.dns)))
	}
	sc := eng.takePattern()
	ok, err := eng.matchPattern(&sc, p, node, realItemOf(node), m.el)
	eng.givePattern(sc)
	return patternAnswer(ok, err)
}

// matchesCount reports whether node satisfies @count. When @count is absent the
// default is "same node kind and name as the node being numbered".
func (n *num2Number) matchesCount(m *num2matcher, node, target *xmltree.Node) (bool, error) {
	if n.count == nil {
		return num2SameName(node, target), nil
	}
	if m.countN > 0 {
		// Plain element names: Match's answer, compared in place.
		if node.Kind != xmltree.KindElement {
			return false, nil
		}
		name := node.NameRef
		if name == m.isCount && name != nil {
			return true, nil
		}
		if name == m.notCount || name == nil {
			return false, nil
		}
		for i := range m.countNames[:m.countN] {
			if nm := &m.countNames[i]; name.Local == nm.Local && name.Space == nm.Space {
				m.isCount = name
				return true, nil
			}
		}
		m.notCount = name
		return false, nil
	}
	return m.match(n.count, m.countStatic, node)
}

// matchesFrom reports whether node satisfies @from (false when @from absent).
func (n *num2Number) matchesFrom(m *num2matcher, node *xmltree.Node) (bool, error) {
	if n.from == nil {
		return false, nil
	}
	return m.match(n.from, m.fromStatic, node)
}

// countSingle counts preceding siblings of node (plus self) that match @count,
// walking up to the nearest ancestor-or-self that does match if the node itself
// does not. Returns 0 when no matching node is found.
func (n *num2Number) countSingle(m *num2matcher, node *xmltree.Node) (int64, error) {
	// Find the nearest ancestor-or-self matching @count. @count is tested
	// BEFORE @from at each node: a node that matches both (e.g. count="a",
	// from="a" — number-3227/3229) is still a valid target, it just also
	// happens to sit exactly on the @from boundary. Only once a node fails
	// @count do we check whether it's a @from boundary that should stop the
	// walk from going any further up without ever finding a match.
	target := node
	cur := node
	for cur != nil {
		ok, err := n.matchesCount(m, cur, target)
		if err != nil {
			return 0, err
		}
		if ok {
			return n.siblingIndex(m, cur, target)
		}
		if from, err := n.matchesFrom(m, cur); err != nil {
			return 0, err
		} else if from {
			return 0, nil
		}
		cur = cur.Parent
	}
	return 0, nil
}

// siblingIndex returns 1 + the number of preceding siblings of node that match
// @count relative to target.
//
// The walk over the preceding siblings is quadratic over a long sibling
// list numbered one node after the other (every order of a document, every
// item's order ancestor under level="multiple"), so the run remembers, per
// instruction and parent, the last sibling it numbered and its index
// (numSibCache), and counts on from the sibling after it when the next node
// follows it — whenever the match is a function of the node alone: no
// @count (the numbered node's kind and name, part of the entry), or a
// @count that reads nothing of the dynamic context (countPure). The
// entry's sibling must still be the child at its position (a tree being
// built only appends), else the walk starts over.
func (n *num2Number) siblingIndex(m *num2matcher, node, target *xmltree.Node) (int64, error) {
	if node.Parent == nil || node.Kind == xmltree.KindAttribute || node.Kind == xmltree.KindNamespace {
		// An attribute or namespace node is not among its parent's children:
		// its preceding-sibling axis is empty, so it is number 1 (§12.2).
		return 1, nil
	}
	ch := node.Parent.Children
	var e *numSibEntry
	if n.countPure && !disableNumMemo {
		e = m.eng.numSibEntry(n, node.Parent, target)
		if len(e.upTo) == len(ch) {
			if at := xmltree.ChildIndex(ch, node); at >= 0 {
				return int64(e.upTo[at]), nil
			}
		}
		if e.sib != nil && e.pos < len(ch) && ch[e.pos] == e.sib {
			if node == e.sib {
				return e.idx, nil // the same node again (every item's order ancestor)
			}
			idx := e.idx
			for i := e.pos + 1; i < len(ch); i++ {
				sib := ch[i]
				ok, err := n.matchesCount(m, sib, target)
				if err != nil {
					return 0, err
				}
				if ok {
					idx++
				}
				if sib == node {
					e.sib, e.pos, e.idx = node, i, idx
					return idx, nil
				}
			}
			// node precedes the remembered sibling: counted from the start —
			// or, when the siblings come in reverse or sorted, for all of
			// them at once (in a finished tree, whose child lists stay).
			if e.back++; e.back > 2 && len(ch) >= numTableMin && node.Order() != 0 && !node.Root().Streamed() {
				upTo := make([]int32, len(ch))
				var idx int32
				at := -1
				for i, sib := range ch {
					ok, err := n.matchesCount(m, sib, target)
					if err != nil {
						return 0, err
					}
					if ok {
						idx++
					}
					if upTo[i] = idx; sib == node {
						at = i
					}
				}
				if e.upTo = upTo; at >= 0 {
					return int64(upTo[at]), nil
				}
			}
		}
	}
	var idx int64
	for i, sib := range ch {
		ok, err := n.matchesCount(m, sib, target)
		if err != nil {
			return 0, err
		}
		if ok {
			idx++
		}
		if sib == node {
			if e != nil {
				e.sib, e.pos, e.idx = node, i, idx
			}
			return idx, nil
		}
	}
	return idx, nil
}

// numSibEntry is one remembered sibling index (siblingIndex): the last
// sibling numbered under parent by instruction n — for an instruction with
// no @count, among the nodes of the numbered node's kind and name — its
// position among the parent's children and its index.
type numSibEntry struct {
	used   uint32 // numSibCache.clock when asked for last
	n      *num2Number
	parent *xmltree.Node
	kind   xmltree.Kind
	name   xmltree.Name
	sib    *xmltree.Node
	pos    int
	idx    int64
	back   int // how often a sibling before sib was asked for
	// upTo, made for siblings numbered in no order, holds the index each
	// child would get: the number of matching children up to it.
	upTo []int32
}

// numTableMin is the number of children from which numSibEntry.upTo is made.
const numTableMin = 32

// numSibCache holds a few entries (level="multiple" numbers a node and its
// ancestors in turn, one parent each). The one not asked for longest makes
// room: the items of one order after the other must not push out the entry of
// the orders' own parent, which every one of them counts in too.
type numSibCache struct {
	ents  [8]numSibEntry
	clock uint32
}

const numSibKey = "number.siblings" // the cache's slot in engine.scratch

// numSibEntry returns the cache entry for n, parent and target's kind and
// name (read only when n has no @count): the one remembered, else the
// slot not used longest, cleared.
func (eng *engine) numSibEntry(n *num2Number, parent, target *xmltree.Node) *numSibEntry {
	if eng.scratch == nil {
		eng.scratch = map[string]any{}
	}
	c, ok := eng.scratch[numSibKey].(*numSibCache)
	if !ok {
		c = new(numSibCache)
		eng.scratch[numSibKey] = c
	}
	var kind xmltree.Kind
	var name xmltree.Name
	if n.count == nil {
		kind, name = target.Kind, target.QName()
	}
	c.clock++
	old := &c.ents[0]
	for i := range c.ents {
		e := &c.ents[i]
		if e.n == n && e.parent == parent && e.kind == kind && e.name == name {
			e.used = c.clock
			return e
		}
		if e.used < old.used {
			old = e
		}
	}
	*old = numSibEntry{n: n, parent: parent, kind: kind, name: name, used: c.clock}
	return old
}

// countMultiple builds the ancestor-or-self chain (root-first) of nodes matching
// @count, each numbered by its sibling index, stopping at any @from boundary.
func (n *num2Number) countMultiple(m *num2matcher, node *xmltree.Node, buf []num2Val) ([]num2Val, error) {
	// The chain of a document of ordinary depth fits the array.
	var chainBuf [16]*xmltree.Node
	chain := chainBuf[:0]
	// The walk includes the document node as a candidate (e.g. count="."
	// matches it too — number-0110); num2SameName and any real name/kind
	// test naturally never match a document node, so this only matters for
	// patterns that are kind-agnostic.
	for cur := node; cur != nil; cur = cur.Parent {
		// As in countSingle, @count is tested before @from: a node matching
		// both still joins the chain (number-3229's from="doc|b" with
		// count="a|b|c|d|e" needs the matching "b" ancestor counted), and the
		// walk only stops going further up once a @from boundary is crossed.
		ok, err := n.matchesCount(m, cur, node)
		if err != nil {
			return nil, err
		}
		if ok {
			chain = append(chain, cur)
		}
		if from, err := n.matchesFrom(m, cur); err != nil {
			return nil, err
		} else if from {
			break
		}
	}
	// chain is leaf-first; reverse to root-first.
	nums := buf
	for i := len(chain) - 1; i >= 0; i-- {
		idx, err := n.siblingIndex(m, chain[i], node)
		if err != nil {
			return nil, err
		}
		nums = append(nums, num2Val{small: idx})
	}
	return nums, nil
}

// countAny counts, in document order, every node up to and including node that
// matches @count, restarting the count after the most recent @from match.
//
// Numbering one node after the other in document order — the usual shape:
// figures, footnotes, table rows — walked the document from its start for
// each. When the match is a function of the node alone (countPure, fromPure)
// the run remembers the last node numbered in the tree and its count
// (num2AnyEntry) and goes on from there for a node after it.
func (n *num2Number) countAny(m *num2matcher, node *xmltree.Node) (int64, error) {
	root := node.Root()
	w := num2AnyWalk{n: n, m: m, node: node}
	var e *num2AnyEntry
	// An attribute is counted for itself alone, so it leaves nothing to go
	// on from.
	if n.countPure && n.fromPure && !disableNumMemo && !root.Streamed() && node.Kind != xmltree.KindAttribute && node.Kind != xmltree.KindNamespace {
		e = m.eng.num2AnyEntry(n, root, node)
		if e.last == node {
			return e.count, nil
		}
		if e.all != nil && e.tree == node.Tree() {
			return e.at(node), nil
		}
		if e.last != nil && e.last.Tree() == node.Tree() && e.last.Order() < node.Order() {
			w.count = e.count
			if done, err := w.after(e.last); err != nil {
				return 0, err
			} else if done {
				e.last, e.count = node, w.count
				return w.count, nil
			}
			w.count = 0
		} else if e.last != nil {
			if e.back++; e.back == 3 && node.Tree() != 0 {
				_, ok, err := e.fill(n, m, node, root, -1)
				if err != nil {
					return 0, err
				}
				if ok && len(e.all) > 0 {
					e.tree = node.Tree()
					return e.at(node), nil
				}
				e.all, e.starts = nil, nil
			}
		}
	}
	if _, err := w.tree(root); err != nil {
		return 0, err
	}
	if node.Kind == xmltree.KindNamespace {
		if _, err := w.visit(node); err != nil {
			return 0, err
		}
	}
	if e != nil {
		e.last, e.count = node, w.count
	}
	return w.count, nil
}

// disableNumMemo makes every xsl:number count from scratch; tests compare
// both ways with it.
var disableNumMemo bool

// num2AnyEntry is one remembered count of level="any": the node instruction
// n numbered last in the tree of root — for an instruction with no @count,
// among the nodes of its kind and name — and its number.
type num2AnyEntry struct {
	used  uint32 // num2AnyCache.clock when asked for last
	n     *num2Number
	root  *xmltree.Node
	kind  xmltree.Kind
	name  xmltree.Name
	last  *xmltree.Node
	count int64
	back  int // how often a node before last was numbered
	// all, made for nodes numbered in no order, holds the document orders
	// of every counted node of the tree, and the count begins anew at the
	// starts; tree is the numbering they were made from.
	all, starts []int
	tree        uint64
}

// at is the number of node, from the lists.
func (e *num2AnyEntry) at(node *xmltree.Node) int64 {
	n := sort.SearchInts(e.all, node.Order()+1)
	if i := sort.SearchInts(e.starts, node.Order()+1); i > 0 {
		n -= sort.SearchInts(e.all, e.starts[i-1])
	}
	return int64(n)
}

// fill lists nd's subtree; last is the order of the node before nd. ok is
// false for a tree not numbered throughout.
func (e *num2AnyEntry) fill(n *num2Number, m *num2matcher, node, nd *xmltree.Node, last int) (at int, ok bool, err error) {
	if nd.Order() <= last || nd.Tree() != node.Tree() {
		return 0, false, nil
	}
	last = nd.Order()
	if n.from != nil {
		if from, err := n.matchesFrom(m, nd); err != nil {
			return 0, false, err
		} else if from {
			e.starts = append(e.starts, last)
		}
	}
	if ok, err := n.matchesCount(m, nd, node); err != nil {
		return 0, false, err
	} else if ok {
		e.all = append(e.all, last)
	}
	for _, c := range nd.Children {
		if last, ok, err = e.fill(n, m, node, c, last); !ok || err != nil {
			return 0, false, err
		}
	}
	return last, true, nil
}

// num2AnyCache holds a few entries; the one not asked for longest makes room.
type num2AnyCache struct {
	ents  [4]num2AnyEntry
	clock uint32
}

const num2AnyKey = "number.any" // the cache's slot in engine.scratch

// num2AnyEntry returns the entry for n, root and node's kind and name (read
// only when n has no @count), or the slot not used longest,
// cleared.
func (eng *engine) num2AnyEntry(n *num2Number, root, node *xmltree.Node) *num2AnyEntry {
	if eng.scratch == nil {
		eng.scratch = map[string]any{}
	}
	c, ok := eng.scratch[num2AnyKey].(*num2AnyCache)
	if !ok {
		c = new(num2AnyCache)
		eng.scratch[num2AnyKey] = c
	}
	var kind xmltree.Kind
	var name xmltree.Name
	if n.count == nil {
		kind, name = node.Kind, node.QName()
	}
	c.clock++
	old := &c.ents[0]
	for i := range c.ents {
		e := &c.ents[i]
		if e.n == n && e.root == root && e.kind == kind && e.name == name {
			e.used = c.clock
			return e
		}
		if e.used < old.used {
			old = e
		}
	}
	*old = num2AnyEntry{n: n, root: root, kind: kind, name: name, used: c.clock}
	return old
}

// num2AnyWalk counts the nodes that match @count in document order up to
// node, from 0 again at each node that matches @from. Its walks report
// whether they reached node.
//
// The counted population is preceding::node() | ancestor-or-self::node():
// another node's attributes are on neither axis, so an attribute contributes
// only when it is the numbered node itself (number-1501). Every other kind of
// node does, the document node too (count="node() | / | @*", number-1502).
type num2AnyWalk struct {
	n     *num2Number
	m     *num2matcher
	node  *xmltree.Node
	count int64
}

func (w *num2AnyWalk) visit(nd *xmltree.Node) (bool, error) {
	if w.n.from != nil {
		if from, err := w.n.matchesFrom(w.m, nd); err != nil {
			return false, err
		} else if from {
			w.count = 0
		}
	}
	ok, err := w.n.matchesCount(w.m, nd, w.node)
	if err != nil {
		return false, err
	}
	if ok {
		w.count++
	}
	return nd == w.node, nil
}

// tree visits nd and its descendants: a node, then its attributes, then its
// children, xmltree's document order (assignOrder).
func (w *num2AnyWalk) tree(nd *xmltree.Node) (bool, error) {
	if done, err := w.visit(nd); done || err != nil {
		return done, err
	}
	if w.node.Kind == xmltree.KindNamespace && w.node.Parent == nd {
		return true, nil // the caller visits it (w.node here puts w.m on the heap)
	}
	if w.node.Kind == xmltree.KindAttribute && w.node.Parent == nd {
		for _, a := range nd.Attrs {
			if a == w.node {
				return w.visit(a)
			}
		}
	}
	for _, c := range nd.Children {
		if done, err := w.tree(c); done || err != nil {
			return done, err
		}
	}
	return false, nil
}

// after visits what follows nd in document order.
func (w *num2AnyWalk) after(nd *xmltree.Node) (bool, error) {
	for _, c := range nd.Children {
		if done, err := w.tree(c); done || err != nil {
			return done, err
		}
	}
	for ; nd.Parent != nil; nd = nd.Parent {
		sibs := nd.Parent.Children
		at := xmltree.ChildIndex(sibs, nd)
		if at < 0 {
			return false, nil
		}
		for _, c := range sibs[at+1:] {
			if done, err := w.tree(c); done || err != nil {
				return done, err
			}
		}
	}
	return false, nil
}

// num2SameName is xsl:number's default @count (XSLT 3.0 §12.2): the same
// node kind as b and, if b has an expanded QName (element, attribute,
// processing instruction, namespace node), the same expanded QName.
func num2SameName(a, b *xmltree.Node) bool {
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case xmltree.KindElement, xmltree.KindAttribute, xmltree.KindPI, xmltree.KindNamespace:
		return a.NameRef == b.NameRef || a.Local() == b.Local() && a.Space() == b.Space()
	}
	return true
}

// num2Val is one number in xsl:number's computed sequence: normally a plain
// int64 (the overwhelmingly common case, zero behavior/perf change), but
// occasionally — an @value like 1e100 whose XSLT-mandated cast-to-integer
// exceeds int64 range (number-0807) — an arbitrary-precision fallback.
type num2Val struct {
	small int64
	big   *big.Int // nil except for the rare out-of-int64-range case
}

func (v num2Val) isNeg() bool {
	if v.big != nil {
		return v.big.Sign() < 0
	}
	return v.small < 0
}

// addDelta applies a @start-at shift (almost always 0, the default "1").
func (v num2Val) addDelta(d int64) num2Val {
	if d == 0 {
		return v
	}
	if v.big != nil {
		return num2Val{big: new(big.Int).Add(v.big, big.NewInt(d))}
	}
	return num2Val{small: v.small + d}
}

// decimalDigits returns the unsigned decimal digit string.
func (v num2Val) decimalDigits() string {
	if v.big != nil {
		s := v.big.String()
		return strings.TrimPrefix(s, "-")
	}
	return strconv.FormatInt(num2abs(v.small), 10)
}

// num2Round rounds a float to the nearest integer (round half up), or —
// beyond int64's safe range — casts it to the EXACT arbitrary-precision
// integer equal to its IEEE754 binary value (a double this large has no
// fractional part at all, so no rounding question arises; this is the
// standard XPath/XSLT numeric-cast-to-xs:integer rule for xs:double).
func num2Round(f float64) num2Val {
	r := math.Floor(f)
	if f-r >= 0.5 { // exact, where f+0.5 need not be
		r++
	}
	if r > -(1<<63) && r < 1<<63 {
		return num2Val{small: int64(r)}
	}
	bi, _ := new(big.Float).SetPrec(200).SetFloat64(f).Int(nil)
	return num2Val{big: bi}
}

// --- formatting -------------------------------------------------------------

// num2fmt is the analysis of an xsl:number @format string per XSLT §12.3: an
// optional prefix (leading non-alphanumeric run), the alphanumeric format
// tokens F_1..F_m, the non-alphanumeric separators that sit *between* adjacent
// format tokens (len == m-1), and an optional suffix (trailing non-alphanumeric
// run after the last format token).
type num2fmt struct {
	prefix string
	tokens []string
	seps   []string // between consecutive tokens; seps[j] joins tokens[j] and tokens[j+1]
	suffix string
}

// num2parseFormat analyses a format string into the prefix / tokens / seps /
// suffix model. An empty (or all-separator) format yields the single token "1".
func num2parseFormat(format string) num2fmt {
	rs := []rune(format)
	var f num2fmt
	i := 0
	for i < len(rs) && !num2isAlnum(rs[i]) {
		i++
	}
	f.prefix = string(rs[:i])
	for i < len(rs) {
		start := i
		for i < len(rs) && num2isAlnum(rs[i]) {
			i++
		}
		f.tokens = append(f.tokens, string(rs[start:i]))
		sepStart := i
		for i < len(rs) && !num2isAlnum(rs[i]) {
			i++
		}
		sep := string(rs[sepStart:i])
		if i < len(rs) {
			// A separator between this token and the next.
			f.seps = append(f.seps, sep)
		} else {
			// Trailing separator after the last token: the suffix.
			f.suffix = sep
		}
	}
	if len(f.tokens) == 0 {
		// A format string with no alphanumeric character at all (e.g. "*",
		// number-0810) has no real prefix/suffix split — instead the whole
		// string wraps the (implied "1") default token on BOTH sides, so
		// format="*" renders as "*1*", not just "*1".
		f.tokens = []string{"1"}
		f.suffix = f.prefix
	}
	return f
}

// num2isAlnum reports whether r is "alphanumeric" for format-token purposes:
// any Unicode letter or number (categories L* and N*), not only ASCII — some
// format tokens use non-Latin digit families or letters.
func num2isAlnum(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}

// num2Format formats the number sequence according to the format string. The
// last format token is reused for surplus numbers; the separator placed before
// each number (from the second on) is the one preceding the format token that
// number uses, defaulting to "." when there is only a single format token.
//
// An empty nums (no matching node found for level="single"/"any", or an empty
// ancestor-or-self chain for level="multiple") still yields the format's
// prefix and suffix with nothing in between — confirmed by the W3C
// xslt30-test suite (e.g. number-3205, format="A." with a zero-length
// ancestor chain still emits the "." suffix). It only looks fully empty when
// the format has no prefix/suffix to begin with (the common case).
func num2Format(nums []num2Val, f *num2fmt, groupSep string, groupSize int, lang, ordinal string) string {
	m := len(f.tokens)
	var room [64]byte
	b := append(room[:0], f.prefix...)
	for i, num := range nums {
		if i > 0 {
			// Format token used by number i (0-based) is tokens[min(i, m-1)];
			// the separator before it is seps[k-1] where k = min(i, m-1). When
			// only one token exists (or the pair index underflows) use ".".
			k := i
			if k > m-1 {
				k = m - 1
			}
			if k >= 1 && k-1 < len(f.seps) {
				b = append(b, f.seps[k-1]...)
			} else {
				b = append(b, '.')
			}
		}
		tokIdx := i
		if tokIdx > m-1 {
			tokIdx = m - 1
		}
		tok := f.tokens[tokIdx]
		if num.big == nil {
			// The common tokens, written in place; what they give is
			// num2FormatOne's.
			switch n := num.small; {
			case (tok == "1" || tok == "") && n >= 0 && ordinal == "" && (groupSep == "" || groupSize <= 0):
				b = strconv.AppendInt(b, n, 10)
				continue
			case tok == "i" || tok == "I":
				b = num2AppendRoman(b, n, tok == "I")
				continue
			}
		}
		b = append(b, num2FormatOne(num, tok, groupSep, groupSize, lang, ordinal)...)
	}
	return string(append(b, f.suffix...))
}

// num2FormatOne formats a single number per a token body. A non-empty
// ordinal (@ordinal, e.g. "yes") requests an ORDINAL rather than a cardinal
// rendering — only English is implemented: word tokens ("w"/"W"/"Ww") spell
// out the ordinal word ("first", "TWENTY-FIRST", ...), and decimal tokens get
// the numeric English suffix appended ("1st", "22nd", ...). Other languages'
// @ordinal hints (e.g. German "-e"/"-er") are out of scope and ignored, same
// as unsupported word-spelling.
func num2FormatOne(v num2Val, token, groupSep string, groupSize int, lang, ordinal string) string {
	if token == "" {
		token = "1"
	}
	if v.big != nil {
		// Beyond int64 range (number-0807): none of the non-decimal token
		// families (alphabetic/roman/word-spelling/Unicode digit families)
		// have a defined or tested meaning at this magnitude, so every token
		// falls back to plain decimal, same as an unrecognised token below.
		return num2FormatBigDecimal(v, token, groupSep, groupSize)
	}
	num := v.small
	if token == "1" && num >= 0 && ordinal == "" && (groupSep == "" || groupSize <= 0) {
		// The default token on an ordinary number: what the decimal path
		// below gives (the Latin digit family, no padding to width one, no
		// grouping, no suffix) without classifying the token.
		return strconv.FormatInt(num, 10)
	}
	switch token {
	case "a":
		return num2Alpha(num, false)
	case "A":
		return num2Alpha(num, true)
	case "i":
		return num2Roman(num, false)
	case "I":
		return num2Roman(num, true)
	}
	english := num2langIsEnglish(lang)
	// "w"/"W"/"Ww" (and similar all-w-letter tokens): spell the number out in
	// words — in English, or in the language asked for (the
	// @ordinal value is then the variant: "-er", "%spellout-ordinal-feminine";
	// "yes" asks for the default form). A language without words falls through
	// to the decimal fallback below, same as an unrecognised token.
	if num2isWordToken(token) {
		if english {
			words := num2SpellEnglish(num)
			if ordinal != "" {
				words = num2OrdinalEnglish(num)
			}
			return num2caseWords(words, token)
		}
		variant := ordinal
		if variant == "yes" {
			variant = ""
		}
		if w, ok := xpath.SpellNumber(num, token, ordinal != "", lang, variant); ok {
			return w
		}
	}
	// Decimal forms: an all-digit token controls zero-padding width, and the
	// DIGIT FAMILY those digits are written in selects the output digits
	// (number-0111's third token is the Arabic-Indic zero U+0660).
	if zero, width, ok := num2DigitFamily(token); ok {
		s := strconv.FormatInt(num2abs(num), 10)
		if width > len(s) {
			s = strings.Repeat("0", width-len(s)) + s
		}
		if groupSep != "" && groupSize > 0 {
			s = num2group(s, groupSep, groupSize)
		}
		if num < 0 {
			s = "-" + s
		}
		if ordinal != "" && english {
			s += num2OrdinalSuffix(num)
		}
		s = num2ToDigitFamily(s, zero)
		if ordinal != "" && !english {
			s = xpath.MarkOrdinal(s, num, lang, strings.TrimPrefix(ordinal, "yes"))
		}
		return s
	}
	// A single non-Latin alphanumeric character selects a Unicode "numbering
	// sequence" family (circled digits, dingbats, other-script digit-one
	// glyphs, ...). Numbers within the family's supported range are rendered
	// as the corresponding code point; out-of-range numbers fall back to
	// plain decimal below, per the W3C xslt30-test "overflowing range" cases.
	if tr := []rune(token); len(tr) == 1 {
		if fam := num2FamilyOf(tr[0]); fam != nil {
			if idx := num - fam.start; idx >= 0 && idx < int64(len(fam.glyphs)) {
				return string(fam.glyphs[idx])
			}
		}
		// A single letter from a non-Latin alphabet (e.g. Greek) selects
		// bijective base-N "alphabetic" numbering with that alphabet, the
		// same algorithm as num2Alpha for a/A — XSLT's letter-value
		//="traditional" (a locale-specific acrophonic/Milesian numbering)
		// is deliberately not implemented; falling back to plain alphabetic
		// numbering matches the common documented behavior for it
		// (number-0901/0902's stylesheet comment notes this explicitly).
		if alpha := num2AlphabetOf(tr[0]); alpha != nil {
			return num2AlphaIn(num, alpha)
		}
		if v, ok := xpath.NumberInSequence(num, token); ok {
			return v
		}
	}
	// Unknown token: fall back to plain decimal.
	return strconv.FormatInt(num, 10)
}

// num2FormatBigDecimal renders a number beyond int64 range (number-0807) as a
// plain decimal string — the fallback for every token family once a value no
// longer fits int64, matching the "unknown token" decimal fallback below and
// still honoring a decimal token's zero-pad width plus grouping.
func num2FormatBigDecimal(v num2Val, token, groupSep string, groupSize int) string {
	s := v.decimalDigits()
	zero, width, isDigits := num2DigitFamily(token)
	if isDigits && width > len(s) {
		s = strings.Repeat("0", width-len(s)) + s
	}
	if groupSep != "" && groupSize > 0 {
		s = num2group(s, groupSep, groupSize)
	}
	if v.isNeg() {
		s = "-" + s
	}
	if isDigits {
		return num2ToDigitFamily(s, zero)
	}
	return s
}

// num2DigitFamily analyses a decimal format token: every character must be a
// Unicode DECIMAL digit (general category Nd) and all of them must belong to
// the same family (the ten consecutive code points starting at that family's
// zero). It returns that zero and the token's length (the minimum number of
// digits to emit). ASCII tokens simply report '0'.
func num2DigitFamily(token string) (zero rune, width int, ok bool) {
	rs := []rune(token)
	if len(rs) == 0 {
		return 0, 0, false
	}
	zero = -1
	for _, r := range rs {
		if !unicode.IsDigit(r) {
			return 0, 0, false
		}
		z := num2FamilyZero(r)
		if zero < 0 {
			zero = z
		} else if z != zero {
			return 0, 0, false // digits from two different families
		}
	}
	return zero, len(rs), true
}

// num2FamilyZero returns the zero code point of the decimal-digit family r
// belongs to. Every Nd family occupies ten consecutive code points, so walking
// back at most nine positions while the predecessor is still a digit lands on
// the family's zero.
func num2FamilyZero(r rune) rune {
	z := r
	for i := 0; i < 9 && z > 0 && unicode.IsDigit(z-1); i++ {
		z--
	}
	return z
}

// num2ToDigitFamily re-renders the ASCII digits of s in the digit family whose
// zero is the given code point; everything else (grouping separators, a minus
// sign, an ordinal suffix) is left alone.
func num2ToDigitFamily(s string, zero rune) string {
	if zero == '0' {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(zero + (r - '0'))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func num2abs(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

// num2group inserts groupSep every groupSize digits from the right.
func num2group(s, sep string, size int) string {
	if size <= 0 || len(s) <= size {
		return s
	}
	var parts []string
	for len(s) > size {
		parts = append([]string{s[len(s)-size:]}, parts...)
		s = s[:len(s)-size]
	}
	parts = append([]string{s}, parts...)
	return strings.Join(parts, sep)
}

// num2Alpha renders n as a bijective base-26 alphabetic sequence:
// 1->a, 26->z, 27->aa, ... Non-positive values fall back to decimal.
func num2Alpha(n int64, upper bool) string {
	if n <= 0 {
		return strconv.FormatInt(n, 10)
	}
	base := byte('a')
	if upper {
		base = 'A'
	}
	var buf []byte
	for n > 0 {
		n--
		buf = append([]byte{base + byte(n%26)}, buf...)
		n /= 26
	}
	return string(buf)
}

// num2Alphabets lists non-Latin alphabets usable for bijective "alphabetic"
// xsl:number formatting (one @format token drawn from the alphabet selects
// it). The Greek sequence includes final sigma "ς" as its own 18th letter —
// purely a numbering convention, not the linguistic rule for its use — since
// that is what the W3C xslt30-test suite's expected output uses.
var num2Alphabets = [][]rune{
	[]rune("αβγδεζηθικλμνξοπρςστυφχψω"), // Greek lowercase
	[]rune("ΑΒΓΔΕΖΗΘΙΚΛΜΝΞΟΠΡΣΤΥΦΧΨΩ"),  // Greek uppercase (no final-sigma form)
}

// num2alphabetIndex maps each letter to its owning alphabet.
var num2alphabetIndex = sync.OnceValue(func() map[rune][]rune {
	idx := make(map[rune][]rune)
	for _, alpha := range num2Alphabets {
		for _, r := range alpha {
			idx[r] = alpha
		}
	}
	return idx
})

// num2AlphabetOf returns the alphabet containing r, or nil.
func num2AlphabetOf(r rune) []rune {
	return num2alphabetIndex()[r]
}

// num2AlphaIn renders n as a bijective base-len(alphabet) sequence over
// alphabet, generalizing num2Alpha (which does the same over a-z/A-Z).
func num2AlphaIn(n int64, alphabet []rune) string {
	if n <= 0 {
		return strconv.FormatInt(n, 10)
	}
	base := int64(len(alphabet))
	var buf []rune
	for n > 0 {
		n--
		buf = append([]rune{alphabet[n%base]}, buf...)
		n /= base
	}
	return string(buf)
}

// num2Roman renders n as a Roman numeral (1..3999 reliably). Values outside the
// classic range fall back to decimal.
func num2Roman(n int64, upper bool) string {
	var room [24]byte
	return string(num2AppendRoman(room[:0], n, upper))
}

var (
	romanValues  = [...]int64{1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1}
	romanSymbols = [...]string{"m", "cm", "d", "cd", "c", "xc", "l", "xl", "x", "ix", "v", "iv", "i"}
	romanUpper   = [...]string{"M", "CM", "D", "CD", "C", "XC", "L", "XL", "X", "IX", "V", "IV", "I"}
)

func num2AppendRoman(b []byte, n int64, upper bool) []byte {
	if n <= 0 || n >= 4000 {
		return strconv.AppendInt(b, n, 10)
	}
	syms := &romanSymbols
	if upper {
		syms = &romanUpper
	}
	for i, v := range romanValues {
		for n >= v {
			b = append(b, syms[i]...)
			n -= v
		}
	}
	return b
}

// --- Unicode numbering-sequence families ------------------------------------

// num2Family is a contiguous run of Unicode code points used as a "numbering
// sequence" (XSLT 3.0 §12.3): glyphs[i] renders the integer start+i.
type num2Family struct {
	start  int64
	glyphs []rune
}

// num2Families lists Unicode "numbering sequence" character families used by
// xsl:number when a @format token is a single non-Latin alphanumeric character
// (XSLT 3.0 numbering sequences, e.g. circled digits, parenthesized digits,
// dingbats, and other-script digit-one glyphs). Each family's glyphs are the
// exact Unicode code points for consecutive integer values starting at start;
// values outside [start, start+len(glyphs)) fall back to plain decimal, which
// matches the W3C xslt30-test "overflowing range" expectations.
var num2Families = []num2Family{
	{start: 1, glyphs: []rune("𐄇𐄈𐄉𐄊𐄋𐄌𐄍𐄎𐄏𐄐")}, // AEGEAN NUMBER ONE
	{start: 1, glyphs: []rune("𑁒𑁓𑁔𑁕𑁖𑁗𑁘𑁙𑁚𑁛")}, // BRAHMI NUMBER ONE
	{start: 0, glyphs: []rune("⓪①②③④⑤⑥⑦⑧⑨⑩⑪⑫⑬⑭⑮⑯⑰⑱⑲⑳㉑㉒㉓㉔㉕㉖㉗㉘㉙㉚㉛㉜㉝㉞㉟㊱㊲㊳㊴㊵㊶㊷㊸㊹㊺㊻㊼㊽㊾㊿")}, // CIRCLED DIGIT ONE
	{start: 1, glyphs: []rune("㊀㊁㊂㊃㊄㊅㊆㊇㊈㊉")},            // CIRCLED IDEOGRAPH ONE
	{start: 1, glyphs: []rune("𐋡𐋢𐋣𐋤𐋥𐋦𐋧𐋨𐋩𐋪")},            // COPTIC EPACT DIGIT ONE
	{start: 1, glyphs: []rune("𝍠𝍡𝍢𝍣𝍤𝍥𝍦𝍧𝍨")},             // COUNTING ROD UNIT DIGIT ONE
	{start: 0, glyphs: []rune("🄀⒈⒉⒊⒋⒌⒍⒎⒏⒐⒑⒒⒓⒔⒕⒖⒗⒘⒙⒚⒛")}, // DIGIT ONE FULL STOP (0 is the unrelated DIGIT ZERO FULL STOP glyph)
	{start: 0, glyphs: []rune("🄁🄂🄃🄄🄅🄆🄇🄈🄉🄊")},            // DIGIT ONE COMMA
	{start: 0, glyphs: []rune("🄋➀➁➂➃➄➅➆➇➈➉")},           // DINGBAT CIRCLED SANS-SERIF DIGIT ONE
	{start: 0, glyphs: []rune("⓿❶❷❸❹❺❻❼❽❾❿⓫⓬⓭⓮⓯⓰⓱⓲⓳⓴")}, // DINGBAT NEGATIVE CIRCLED DIGIT ONE
	{start: 0, glyphs: []rune("🄌➊➋➌➍➎➏➐➑➒➓")},           // DINGBAT NEGATIVE CIRCLED SANS-SERIF DIGIT ONE
	{start: 1, glyphs: []rune("⓵⓶⓷⓸⓹⓺⓻⓼⓽⓾")},            // DOUBLE CIRCLED DIGIT ONE
	{start: 1, glyphs: []rune("𞣇𞣈𞣉𞣊𞣋𞣌𞣍𞣎𞣏")},             // MENDE KIKAKUI DIGIT ONE
	{start: 1, glyphs: []rune("⑴⑵⑶⑷⑸⑹⑺⑻⑼⑽⑾⑿⒀⒁⒂⒃⒄⒅⒆⒇")},  // PARENTHESIZED DIGIT ONE
	{start: 1, glyphs: []rune("㈠㈡㈢㈣㈤㈥㈦㈧㈨㈩")},            // PARENTHESIZED IDEOGRAPH ONE
	{start: 1, glyphs: []rune("𐹠𐹡𐹢𐹣𐹤𐹥𐹦𐹧𐹨𐹩")},            // RUMI DIGIT ONE
	{start: 1, glyphs: []rune("𑇡𑇢𑇣𑇤𑇥𑇦𑇧𑇨𑇩𑇪")},            // SINHALA ARCHAIC DIGIT ONE
}

// num2familyIndex maps every code point that appears in any num2Families entry
// to its owning family, so a token consisting of any single glyph from a
// family (not just its "one" or "zero" member) resolves correctly.
var num2familyIndex = sync.OnceValue(func() map[rune]*num2Family {
	idx := make(map[rune]*num2Family)
	for i := range num2Families {
		f := &num2Families[i]
		for _, r := range f.glyphs {
			idx[r] = f
		}
	}
	return idx
})

// num2FamilyOf returns the numbering-sequence family containing r, or nil.
func num2FamilyOf(r rune) *num2Family {
	return num2familyIndex()[r]
}

// --- word-spelling (@format "w"/"W"/"Ww") ------------------------------------

// num2isWordToken reports whether token is made up entirely of the letter "w"
// (in either case) — the implementation-defined convention (shared with
// processors) for "spell the number out in words".
func num2isWordToken(token string) bool {
	if token == "" {
		return false
	}
	for _, r := range token {
		if r != 'w' && r != 'W' {
			return false
		}
	}
	return true
}

// num2langIsEnglish reports whether lang names English (or is unspecified,
// which defaults to English here). Only English word-spelling is
// implemented; other languages need full CLDR locale data and are
// deliberately out of scope.
func num2langIsEnglish(lang string) bool {
	lang = strings.ToLower(xmltree.TrimSpace(lang))
	return lang == "" || lang == "en" || strings.HasPrefix(lang, "en-")
}

// num2isLangTag reports whether s has the coarse shape of a BCP 47 language
// tag: one or more '-'-separated subtags, each 1-8 ASCII letters or digits,
// the first of which must start with a letter (so e.g. "42" is rejected —
// number-0826 expects a dynamic error for a numeric @lang value). This is not
// a full BCP 47 validator, just enough to catch clearly-not-a-language input.
func num2isLangTag(s string) bool {
	for i, part := range strings.Split(s, "-") {
		if part == "" || len(part) > 8 {
			return false
		}
		for j, r := range part {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			case r >= '0' && r <= '9' && (i > 0 || j > 0):
			default:
				return false
			}
		}
	}
	return true
}

// num2caseWords applies the casing implied by a word-format token to already
// lower-cased, space-separated words: "w" leaves them lower-case, "W" upper-
// cases everything, and any other combination (e.g. "Ww") title-cases each
// word.
func num2caseWords(words, token string) string {
	switch token {
	case "w":
		return words
	case "W":
		return strings.ToUpper(words)
	default:
		parts := strings.Split(words, " ")
		for i, p := range parts {
			if p == "" {
				continue
			}
			r := []rune(p)
			r[0] = unicode.ToUpper(r[0])
			parts[i] = string(r)
		}
		return strings.Join(parts, " ")
	}
}

var num2Ones = []string{
	"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine",
	"ten", "eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen",
	"seventeen", "eighteen", "nineteen",
}

var num2Tens = []string{
	"", "", "twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety",
}

var num2Scales = []string{"", "thousand", "million", "billion", "trillion", "quadrillion", "quintillion"}

// num2SpellEnglish renders n as lower-case English words, e.g. 21 ->
// "twenty one", 1005 -> "one thousand five". Supports the full int64 range.
func num2SpellEnglish(n int64) string {
	if n == 0 {
		return "zero"
	}
	neg := n < 0
	u := uint64(n)
	if neg {
		u = uint64(-n)
	}
	var groups []uint64
	for u > 0 {
		groups = append(groups, u%1000)
		u /= 1000
	}
	var parts []string
	for i := len(groups) - 1; i >= 0; i-- {
		g := groups[i]
		if g == 0 {
			continue
		}
		s := num2SpellHundreds(g)
		if i < len(num2Scales) && num2Scales[i] != "" {
			s += " " + num2Scales[i]
		}
		parts = append(parts, s)
	}
	out := strings.Join(parts, " ")
	if neg {
		out = "minus " + out
	}
	return out
}

// num2SpellHundreds spells a number in [1, 999].
func num2SpellHundreds(g uint64) string {
	var parts []string
	if g >= 100 {
		parts = append(parts, num2Ones[g/100]+" hundred")
		g %= 100
	}
	if g > 0 {
		if g < 20 {
			parts = append(parts, num2Ones[g])
		} else {
			tens := num2Tens[g/10]
			if g%10 == 0 {
				parts = append(parts, tens)
			} else {
				parts = append(parts, tens+" "+num2Ones[g%10])
			}
		}
	}
	return strings.Join(parts, " ")
}

// num2OrdinalWord holds the irregular English ordinal forms of the words
// num2SpellEnglish can produce as its LAST word (the ones 0-19 plus the
// tens): every other last word (a scale word like "hundred"/"thousand", or a
// bare "thousand"/"million"/...) is regular and just takes a "th" suffix.
var num2OrdinalWord = map[string]string{
	"zero": "zeroth", "one": "first", "two": "second", "three": "third",
	"four": "fourth", "five": "fifth", "six": "sixth", "seven": "seventh",
	"eight": "eighth", "nine": "ninth", "ten": "tenth", "eleven": "eleventh",
	"twelve": "twelfth", "thirteen": "thirteenth", "fourteen": "fourteenth",
	"fifteen": "fifteenth", "sixteen": "sixteenth", "seventeen": "seventeenth",
	"eighteen": "eighteenth", "nineteen": "nineteenth", "twenty": "twentieth",
	"thirty": "thirtieth", "forty": "fortieth", "fifty": "fiftieth",
	"sixty": "sixtieth", "seventy": "seventieth", "eighty": "eightieth",
	"ninety": "ninetieth",
}

// num2OrdinalEnglish spells n out as an English ORDINAL: the cardinal
// spelling (num2SpellEnglish) with only its last word turned into the
// ordinal form, e.g. 21 -> "twenty first", 115 -> "one hundred fifteenth".
func num2OrdinalEnglish(n int64) string {
	words := xmltree.Fields(num2SpellEnglish(n))
	if len(words) == 0 {
		return ""
	}
	last := words[len(words)-1]
	if ord, ok := num2OrdinalWord[last]; ok {
		words[len(words)-1] = ord
	} else {
		words[len(words)-1] = last + "th"
	}
	return strings.Join(words, " ")
}

// num2OrdinalSuffix returns the English ordinal suffix for n's numeral form
// (1st, 2nd, 3rd, 4th, ..., 11th, 12th, 13th, 21st, ...).
func num2OrdinalSuffix(n int64) string {
	a := n % 100
	if a < 0 {
		a = -a
	}
	if a >= 11 && a <= 13 {
		return "th"
	}
	switch a % 10 {
	case 1:
		return "st"
	case 2:
		return "nd"
	case 3:
		return "rd"
	}
	return "th"
}

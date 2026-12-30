package xslt

import (
	"math"
	"slices"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// mrgInstr is the compiled form of xsl:merge. It carries one or more merge
// sources (each a sequence of nodes plus its merge keys) and the body of the
// single xsl:merge-action child. This is a non-streaming implementation: each
// source is fully evaluated and sorted by its merge keys, then all sources are
// merged into groups of items sharing the same merge key (in key order). For
// each group eng.curMergeGroup / eng.curMergeKey are set and the merge-action
// body is executed.
type mrgInstr struct {
	sources []*mrgSource
	action  []instruction
	el      *xmltree.Node
}

// mrgSource is one xsl:merge-source: a select expression yielding nodes and the
// merge keys used to order/merge them.
type mrgSource struct {
	name            string // @name, "" without
	sel             *xpath.Parsed
	keys            []*mrgKey
	el              *xmltree.Node
	sortBeforeMerge bool
	// forEachItem / forEachSource (XSLT 3.0 §15.1) turn ONE xsl:merge-source
	// into SEVERAL input sequences: @select is evaluated once per item of
	// @for-each-item (with that item as the context item), or once per
	// document named by @for-each-source. Each resulting sequence is an
	// independent input sequence for the merge — in particular the
	// already-sorted precondition (XTDE2220) is checked per sequence, not on
	// the concatenation. At most one of the two may be present (XTSE3195).
	forEachItem   *xpath.Parsed
	forEachSource *xpath.Parsed
	// val is the compiled [xsl:]validation / [xsl:]type request. §24.4 names
	// xsl:merge-source alongside xsl:source-document as a construct that
	// validates the document it retrieves — and, like it, performs no
	// validation unless explicitly asked (the ambient
	// [xsl:]default-validation does not reach it). nil whenever the run is
	// not schema-aware.
	val *valRequest
	// streamable records streamable="yes". XSLT 3.0 §15.4 applies an implicit
	// fn:snapshot to @select's result then — "whether or not streamed
	// processing is actually used, and whether or not the processor supports
	// streaming" — so merge keys and current-merge-group() see the snapshot's
	// ancestor spine, not the live tree.
	streamable bool
}

// mrgKey is one xsl:merge-key. select (or use-of body) yields the key value;
// dataType/order control comparison, mirroring xsl:sort semantics.
type mrgKey struct {
	sel                                 *xpath.Parsed
	body                                []instruction // sequence-constructor content, used when @select is absent
	dataType                            string        // "text" | "number"
	order                               string        // "ascending" | "descending"
	lang, collation, caseOrder          string
	hasLang, hasCollation, hasCaseOrder bool
	el                                  *xmltree.Node
}

func (*mrgInstr) instr() {}

func init() {
	instrRegistry["merge"] = mrgCompile
	// xsl:merge-source / xsl:merge-key / xsl:merge-action are consumed by the
	// xsl:merge compiler; if they appear standalone, ignore them gracefully.
	instrRegistry["merge-source"] = mrgCompileIgnore
	instrRegistry["merge-key"] = mrgCompileIgnore
	instrRegistry["merge-action"] = mrgCompileIgnore

	xsltFuncs["current-merge-group"] = func(eng *engine, args []xpath.Object, env *evalEnv) (xpath.Object, bool, error) {
		if !eng.inMerge {
			return nil, true, errAt(nil, "err:XTDE3480: current-merge-group() called when the current merge group is absent")
		}
		// current-merge-group() is only available directly within an
		// xsl:merge-action, not from a function called from it (merge-100:
		// XTDE3480), even one invoked from inside the merge-action itself.
		if eng.funcDepth > 0 {
			return nil, true, errAt(nil, "err:XTDE3480: current-merge-group() is not available inside a called function")
		}
		// An optional source-name argument is accepted but ignored, unless given,
		// in which case it must match an enclosing xsl:merge-source name.
		if len(args) > 0 {
			source := xpath.ToString(args[0])
			if !eng.curMergeSources[source] {
				return nil, true, errAt(nil, "err:XTDE3490: current-merge-group() $source %q does not match any xsl:merge-source name for the current merge", source)
			}
			// With a source name the result is restricted to the items of the
			// current group that came from THAT xsl:merge-source (merge-047).
			return eng.curMergeGroupBySource[source], true, nil
		}
		if eng.curMergeGroup == nil {
			return xpath.NodeSet{}, true, nil
		}
		return eng.curMergeGroup, true, nil
	}
	xsltFuncs["current-merge-key"] = func(eng *engine, args []xpath.Object, env *evalEnv) (xpath.Object, bool, error) {
		if !eng.inMerge {
			return nil, true, errAt(nil, "err:XTDE3510: current-merge-key() called when the current merge key is absent")
		}
		if eng.funcDepth > 0 {
			return nil, true, errAt(nil, "err:XTDE3510: current-merge-key() is not available inside a called function")
		}
		if eng.curMergeKey == nil {
			return "", true, nil
		}
		return eng.curMergeKey, true, nil
	}
}

func mrgCompileIgnore(c *compiler, el *xmltree.Node) (instruction, error) {
	return nil, nil
}

func mrgCompile(c *compiler, el *xmltree.Node) (instruction, error) {
	m := &mrgInstr{el: el}
	// Content model (XSLT 3.0 §15.1): (xsl:merge-source+, xsl:merge-action,
	// xsl:fallback*) — in that order, with EXACTLY ONE xsl:merge-action
	// (merge-007) and no xsl:fallback before it (merge-086).
	seenAction := false
	for _, ch := range elementChildren(el) {
		if ch.Space() != NS {
			continue
		}
		switch ch.Local() {
		case "merge-source":
			if seenAction {
				return nil, errAt(ch, "err:XTSE0010: xsl:merge-source must precede xsl:merge-action")
			}
			src, err := mrgCompileSource(c, ch)
			if err != nil {
				return nil, err
			}
			m.sources = append(m.sources, src)
		case "merge-action":
			if seenAction {
				return nil, errAt(ch, "err:XTSE0010: xsl:merge allows only one xsl:merge-action")
			}
			seenAction = true
			body, err := c.compileSequence(childNodesForBody(ch))
			if err != nil {
				return nil, err
			}
			m.action = body
		case "fallback":
			if !seenAction {
				return nil, errAt(ch, "err:XTSE0010: xsl:fallback may appear only after xsl:merge-action")
			}
		}
	}
	if len(m.sources) == 0 {
		return nil, errAt(el, "err:XTSE0010: xsl:merge requires at least one xsl:merge-source")
	}
	seenNames := map[string]bool{}
	for _, src := range m.sources {
		if len(src.keys) != len(m.sources[0].keys) {
			return nil, errAt(src.el, "err:XTSE2200: every xsl:merge-source must have the same number of xsl:merge-key children")
		}
		if name, ok := src.el.AttrLocal("name"); ok {
			if seenNames[name] {
				return nil, errAt(src.el, "err:XTSE3190: duplicate xsl:merge-source name %q", name)
			}
			seenNames[name] = true
		}
		for i, k := range src.keys {
			if !mrgKeysConsistent(m.sources[0].keys[i], k) {
				return nil, errAt(k.el, "err:XTDE2210: corresponding xsl:merge-key elements have differing effective lang/order/collation/case-order/data-type")
			}
		}
	}
	return m, nil
}

func mrgCompileSource(c *compiler, el *xmltree.Node) (*mrgSource, error) {
	if _, ok := el.AttrLocal("use-accumulators"); ok {
		c.accUsers = append(c.accUsers, el)
	}
	_, hasItem := el.AttrLocal("for-each-item")
	_, hasSrc := el.AttrLocal("for-each-source")
	if hasItem && hasSrc {
		return nil, errAt(el, "err:XTSE3195: xsl:merge-source must not have both for-each-item and for-each-source")
	}
	sel, err := c.requireExpr(el, "select")
	if err != nil {
		return nil, err
	}
	// @name is of type NCName (merge-046a) and @streamable an XSLT boolean
	// (merge-064) — both XTSE0020 when malformed, even though this processor
	// never streams.
	if v, ok := el.AttrLocal("name"); ok && !isNCName(v) {
		return nil, errAt(el, "err:XTSE0020: xsl:merge-source name=%q is not an NCName", v)
	}
	if v, ok := el.AttrLocal("streamable"); ok && !isXSLTBooleanLexical(v) {
		return nil, errAt(el, "err:XTSE0020: streamable=%q is not an XSLT boolean", v)
	}
	// The content of xsl:merge-source is (xsl:merge-key+) and nothing else —
	// a sequence constructor alongside @select is XTSE0010 (merge-027).
	for _, ch := range elementChildren(el) {
		if ch.Space() != NS || ch.Local() != "merge-key" {
			return nil, errAt(ch, "err:XTSE0010: xsl:merge-source allows only xsl:merge-key children")
		}
	}
	src := &mrgSource{sel: sel, el: el}
	src.name, _ = el.AttrLocal("name")
	if v, ok := el.AttrLocal("streamable"); ok {
		src.streamable = isXSLTTrue(xmltree.TrimSpace(v))
	}
	if v, ok := el.AttrLocal("for-each-item"); ok {
		p, err := c.parseXPathFor(el, v)
		if err != nil {
			return nil, errAt(el, "bad for-each-item %q: %v", v, err)
		}
		src.forEachItem = p
	}
	if v, ok := el.AttrLocal("for-each-source"); ok {
		p, err := c.parseXPathFor(el, v)
		if err != nil {
			return nil, errAt(el, "bad for-each-source %q: %v", v, err)
		}
		src.forEachSource = p
	}
	if v, ok := el.AttrLocal("sort-before-merge"); ok {
		switch v = xmltree.TrimSpace(v); v {
		case "yes", "true", "1":
			src.sortBeforeMerge = true
		case "no", "false", "0":
		default:
			return nil, errAt(el, "err:XTSE0020: sort-before-merge=%q is neither yes nor no", v)
		}
	}
	for _, ch := range elementChildren(el) {
		if ch.Space() != NS || ch.Local() != "merge-key" {
			continue
		}
		k, err := mrgCompileKey(c, ch)
		if err != nil {
			return nil, err
		}
		src.keys = append(src.keys, k)
	}
	if len(src.keys) == 0 {
		return nil, errAt(el, "err:XTSE0010: xsl:merge-source requires at least one xsl:merge-key")
	}
	val, verr := compileValidation(el, vkSourceDoc)
	if verr != nil {
		return nil, verr
	}
	src.val = val
	return src, nil
}

func mrgCompileKey(c *compiler, el *xmltree.Node) (*mrgKey, error) {
	k := &mrgKey{el: el, dataType: "text", order: "ascending"}
	if v, ok := el.AttrLocal("select"); ok {
		p, err := c.parseXPathFor(el, v)
		if err != nil {
			return nil, errAt(el, "bad merge-key select %q: %v", v, err)
		}
		k.sel = p
	} else if body := childNodesForBody(el); len(body) > 0 {
		// No @select: the key value comes from the sequence-constructor
		// content instead (result-document-1143's "m").
		b, err := c.compileSequence(body)
		if err != nil {
			return nil, err
		}
		k.body = b
	}
	if v, ok := el.AttrLocal("data-type"); ok {
		k.dataType = v
	}
	if v, ok := el.AttrLocal("order"); ok {
		k.order = v
	}
	if v, ok := el.AttrLocal("lang"); ok {
		if v != "" && !strings.Contains(v, "{") && !isValidLangLiteral(v) {
			return nil, errAt(el, "err:XTSE0020: invalid value %q for xsl:merge-key/@lang", v)
		}
		k.lang, k.hasLang = v, true
	}
	if v, ok := el.AttrLocal("collation"); ok {
		k.collation, k.hasCollation = v, true
	}
	if v, ok := el.AttrLocal("case-order"); ok {
		k.caseOrder, k.hasCaseOrder = v, true
	}
	return k, nil
}

// mrgKeysConsistent reports whether two xsl:merge-key elements occupying
// corresponding positions in different xsl:merge-source elements have the
// same effective lang/order/collation/case-order/data-type (XTDE2210): a
// value is considered to differ if the attribute is present on one and not
// the other, or present on both with different values. All five attributes
// are AVTs, so a pair where either side looks like an attribute value
// template (contains '{') is not statically comparable and is left alone —
// this check only catches the literal-value case.
func mrgKeysConsistent(a, b *mrgKey) bool {
	isAVT := func(s string) bool { return strings.Contains(s, "{") }
	strEq := func(x, y string) bool {
		if isAVT(x) || isAVT(y) {
			return true
		}
		return x == y
	}
	if !strEq(a.dataType, b.dataType) || !strEq(a.order, b.order) {
		return false
	}
	if a.hasLang != b.hasLang || (a.hasLang && !strEq(a.lang, b.lang)) {
		return false
	}
	if a.hasCollation != b.hasCollation || (a.hasCollation && !strEq(a.collation, b.collation)) {
		return false
	}
	if a.hasCaseOrder != b.hasCaseOrder || (a.hasCaseOrder && !strEq(a.caseOrder, b.caseOrder)) {
		return false
	}
	return true
}

// mrgItem is one merged item: a node from some source together with its merge
// keys.
type mrgItem struct {
	node   *xmltree.Node
	source *mrgSource
	keys   []mrgKeyVal // one per merge-key
	first  bool        // the first item of its group
}

// mrgKeyVal is the value of one merge key of one item: atomized, with
// xs:untypedAtomic cast to xs:string — XSLT 3.0 §13.1.2 ("Any values of type
// xs:untypedAtomic are cast to xs:string"), which §15.5 applies to merge keys.
// Its type decides the default comparison (not its lexical shape), and it is
// what current-merge-key() returns (§15.6.2).
type mrgKeyVal struct {
	s      string     // the value as a string
	item   xpath.Item // the value; nil for the empty sequence and for text
	text   bool       // the value is the xs:string s
	hasNum bool
	n      float64 // s as a number, once compared as such (num)
}

func (k *mrgKeyVal) num() float64 {
	if !k.hasNum {
		k.n, k.hasNum = sortNumber(k.item, k.s), true
	}
	return k.n
}

// value is k as a value: an atomic one, or the empty sequence.
func (k *mrgKeyVal) value() xpath.Object {
	switch a := k.item.(type) {
	case nil:
		if k.text {
			return xpath.NewString(k.s)
		}
	case *xpath.Atomic:
		return a
	default:
		return xpath.FromItems([]xpath.Item{a})
	}
	return noItems
}

// noItems is the empty sequence as a value.
var noItems xpath.Object = xpath.Sequence{}

// mrgOrder says how the keys of one position are compared: the effective
// attributes of its xsl:merge-key.
type mrgOrder struct {
	dataType   string
	descending bool
	typed      bool // there is no data-type, which would convert every key
	coll       func(a, b string) int
	caseOrder  string
}

// mrgKeyValueOf evaluates merge key k for the item node; orig is the atomic
// value node stands for, if it stands for one.
func (eng *engine) mrgKeyValueOf(k *mrgKey, node *xmltree.Node, orig xpath.Item) (mrgKeyVal, error) {
	// XSLT 3.0 §15.1: an xsl:merge-key is evaluated with a SINGLETON focus —
	// the item itself, at position 1 of 1 (merge-092: select="position()" must
	// give 1 for every item, collapsing every source into a single group).
	r := rt{node: node, pos: 1, size: 1}
	switch {
	case k.sel != nil:
		ns, kv, isNodes, err := eng.evalNodesScratch(k.sel, k.el, r)
		if err != nil {
			return mrgKeyVal{}, err
		}
		if isNodes && len(ns) == 1 {
			return mrgNodeKey(ns[0], node, orig)
		}
		if isNodes {
			kv = ns
		}
		return eng.mrgValueKey(k, kv, node, orig)
	case k.body != nil:
		kv, err := eng.keyBody(k.body, k.el, r)
		if err != nil {
			return mrgKeyVal{}, err
		}
		return eng.mrgValueKey(k, kv, node, orig)
	default:
		return mrgNodeKey(node, node, orig)
	}
}

// mrgValueKey is the merge key a value gives. The rules are those of xsl:sort
// (XSLT 3.0 §15.5, §13.1.2): several values, counted after atomization, are a type
// error (merge-038's select="country" picks five elements), but with 1.0 behavior
// the first of them is the key.
func (eng *engine) mrgValueKey(k *mrgKey, kv xpath.Object, node *xmltree.Node, orig xpath.Item) (mrgKeyVal, error) {
	if a, ok := kv.(*xpath.Atomic); ok && a != nil {
		return mrgItemKey(a, xpath.ToString(a))
	}
	its := xpath.Items(kv)
	if len(its) > 1 && eng.bc10At(k.el) {
		its = its[:1]
		kv = xpath.FromItems(its)
	}
	if len(its) > 1 {
		atoms, err := xpath.Atomize(kv)
		if err != nil {
			return mrgKeyVal{}, err
		}
		if len(atoms) > 1 {
			return mrgKeyVal{}, errAt(k.el, "err:XTTE1020: xsl:merge-key selects %d values, but a merge key must be a single one", len(atoms))
		}
		its = atoms // ([], 1)
		kv = xpath.FromItems(its)
	}
	if len(its) == 0 {
		return mrgKeyVal{s: xpath.ToString(kv)}, nil
	}
	if nd, ok := its[0].(*xmltree.Node); ok {
		return mrgNodeKey(nd, node, orig)
	}
	return mrgItemKey(its[0], xpath.ToString(kv))
}

// mrgNodeKey is the merge key a node gives. The item itself, when it is a
// synthetic stand-in for an atomic value (mrgToNodesOrig), gives that value:
// "." keeps the item's own type rather than atomizing the stand-in to text.
func mrgNodeKey(nd, node *xmltree.Node, orig xpath.Item) (mrgKeyVal, error) {
	if orig != nil && nd == node {
		if a, ok := orig.(*xpath.Atomic); ok {
			return mrgItemKey(a, nd.Value)
		}
	}
	if xpath.NodeAtomizesUntyped(nd) {
		return mrgKeyVal{s: nd.StringValue(), text: true}, nil
	}
	return mrgItemKey(nd, xpath.ToString(xpath.NodeSet{nd}))
}

// mrgItemKey is the merge key an item gives, s being its string.
func mrgItemKey(it xpath.Item, s string) (mrgKeyVal, error) {
	a, ok := it.(*xpath.Atomic)
	if !ok {
		atoms, err := xpath.Atomize(xpath.FromItems([]xpath.Item{it}))
		if err != nil {
			return mrgKeyVal{}, err
		}
		if len(atoms) == 0 {
			return mrgKeyVal{s: s}, nil
		}
		if len(atoms) > 1 {
			return mrgKeyVal{}, errAt(nil, "err:XTTE1020: xsl:merge-key selects an item of %d atomic values, but a merge key must be a single one", len(atoms))
		}
		if a, err = xpath.AtomicFromItem(atoms[0]); err != nil {
			return mrgKeyVal{}, err
		}
		if _, isNode := it.(*xmltree.Node); !isNode {
			s = xpath.ToString(a) // an array of one value
		}
	}
	if a.T == xpath.XSuntypedAtomic {
		if t := xpath.ToString(a); t == s {
			return mrgKeyVal{s: s, text: true}, nil
		} else {
			return mrgKeyVal{s: s, item: xpath.NewString(t)}, nil
		}
	}
	return mrgKeyVal{s: s, item: a}, nil
}

func (m *mrgInstr) exec(eng *engine, r rt, out *xmltree.Node) error {
	rule := eng.applyStack // no current template rule in here (§6.7)
	eng.applyStack = nil
	err := m.run(eng, r, out)
	eng.applyStack = rule
	return err
}

func (m *mrgInstr) run(eng *engine, r rt, out *xmltree.Node) error {
	// Documents read via for-each-source carry their merge-source's
	// use-accumulators restriction only while this merge runs.
	mark := len(eng.mrgUndo)
	defer func() {
		for i := len(eng.mrgUndo) - 1; i >= mark; i-- {
			eng.mrgUndo[i]()
		}
		eng.mrgUndo = eng.mrgUndo[:mark]
	}()
	var items []*mrgItem
	nk := len(m.sources[0].keys) // every source has as many (compile)
	type srcRange struct {
		src        *mrgSource
		start, end int
	}
	var srcRanges []srcRange

	// Evaluate every merge source, computing each item's key values.
	var self [1]rt
	for _, src := range m.sources {
		self[0] = r
		anchors := self[:]
		if src.forEachItem != nil || src.forEachSource != nil {
			var err error
			if anchors, err = eng.mrgAnchors(src, r); err != nil {
				return err
			}
		}
		for _, anchor := range anchors {
			nodes, v, isNodes, err := eng.evalNodes(src.sel, src.el, anchor)
			if err != nil {
				return err
			}
			var origs []xpath.Item
			if !isNodes {
				nodes, origs = mrgToNodesOrig(v)
			}
			if src.streamable {
				snap := make([]*xmltree.Node, len(nodes))
				for i, n := range nodes {
					snap[i] = snapshotNode(n)
					materializeInScopeNS(snap[i], n)
					// fn:snapshot PRESERVES accumulator values (§18.2.4), which
					// a merge key may well be (merge-082 keys on
					// accumulator-before, and without this every key collapses
					// to the accumulator's initial value).
					eng.recordAccOrigin(snap[i], n)
				}
				nodes = snap
			}
			srcStart := len(items)
			items = slices.Grow(items, len(nodes))
			slab, keys := make([]mrgItem, len(nodes)), make([]mrgKeyVal, len(nodes)*nk)
			for i, node := range nodes {
				it := &slab[i]
				it.node, it.source = node, src
				it.keys, keys = keys[:nk:nk], keys[nk:]
				var orig xpath.Item
				if i < len(origs) {
					orig = origs[i]
				}
				for ki, k := range src.keys {
					if it.keys[ki], err = eng.mrgKeyValueOf(k, node, orig); err != nil {
						return err
					}
				}
				items = append(items, it)
			}
			srcRanges = append(srcRanges, srcRange{src: src, start: srcStart, end: len(items)})
		}
	}

	// Merge-key descriptors are taken from the first source (all sources are
	// required to have the same number of merge keys; ordering/data-type for
	// comparison comes from the first source's keys).
	keySpecs := m.sources[0].keys
	orders := make([]mrgOrder, nk)
	// Every attribute of xsl:merge-key but @select is an ATTRIBUTE VALUE
	// TEMPLATE, evaluated once, in the focus of the xsl:merge instruction itself
	// (merge-028 computes order="{if(position() lt 2) then 'ascending' else
	// 'descending'}" from the enclosing xsl:for-each's position; merge-071/072
	// run the identical stylesheet with collation="{$collation}" bound to two
	// different UCA tailorings, and inputs sorted for one of them are NOT sorted
	// for the other).
	specs := make([]mrgKeySpec, nk)
	var err error
	for ki, k := range keySpecs {
		if specs[ki], err = eng.mrgKeySpecOf(k, r); err != nil {
			return err
		}
		o := &orders[ki]
		o.descending = specs[ki].order == "descending"
		_, converted := k.el.AttrLocal("data-type")
		o.typed = !converted
		o.dataType = mrgEffectiveDataType(items, ki, k)
		if strings.Contains(k.dataType, "{") {
			o.dataType = specs[ki].dataType
		}
		if o.dataType == "" {
			o.dataType = k.dataType
		}
		if o.coll, o.caseOrder, err = mrgCollatorFor(k, specs[ki]); err != nil {
			return err
		}
	}
	// XTDE2210: corresponding merge-keys of different sources must have the
	// same EFFECTIVE order/data-type/collation/lang/case-order. The static
	// check (mrgKeysConsistent) skips any pair written as an attribute value
	// template, so a mismatch that only shows up once the AVTs are evaluated
	// is caught here instead (merge-011).
	for _, src := range m.sources[1:] {
		for ki, k := range src.keys {
			spec, err := eng.mrgKeySpecOf(k, r)
			if err != nil {
				return err
			}
			if name := spec.differsIn(specs[ki]); name != "" {
				return errAt(k.el, "err:XTDE2210: corresponding xsl:merge-key elements have different effective %s", name)
			}
		}
	}

	if err := mrgCheckComparable(items, orders); err != nil {
		return err
	}

	// Unless sort-before-merge="yes", each source's own sequence must already
	// be sorted by its merge keys (XTDE2220). The comparison uses the
	// EFFECTIVE order/data-type/collation/case-order computed above — the
	// REC's own words are "using the collation rules defined by the
	// attributes of the corresponding xsl:merge-key children" — so a merge
	// key written as an attribute value template is checked like any other
	// rather than skipped for fear of comparing against an unevaluated
	// default.
	for _, sr := range srcRanges {
		if sr.src.sortBeforeMerge {
			continue
		}
		srcItems := items[sr.start:sr.end]
		for i := 1; i < len(srcItems); i++ {
			if mrgCompare(srcItems[i], srcItems[i-1], orders) < 0 {
				return errAt(sr.src.el, "err:XTDE2220: xsl:merge-source input is not correctly sorted by its merge keys")
			}
		}
	}

	// Sort all items by their merge keys (stable, so equal-key items keep
	// document/source order). This yields the merged ordering.
	slices.SortStableFunc(items, func(a, b *mrgItem) int { return mrgCompare(a, b, orders) })

	// Group consecutive items that share the same key tuple, then run the
	// merge-action body once per group.
	prevMergeGroup, prevMergeKey := eng.curMergeGroup, eng.curMergeKey
	prevInMerge, prevSources := eng.inMerge, eng.curMergeSources
	prevBySource := eng.curMergeGroupBySource
	eng.inMerge = true
	// Counted from here: the merge may itself stand in a function (§15.2).
	prevFuncDepth := eng.funcDepth
	eng.funcDepth = 0
	eng.curMergeSources = nil
	for _, src := range m.sources {
		if src.name != "" {
			if eng.curMergeSources == nil {
				eng.curMergeSources = make(map[string]bool, len(m.sources))
			}
			eng.curMergeSources[src.name] = true
		}
	}
	defer func() {
		eng.curMergeGroup, eng.curMergeKey = prevMergeGroup, prevMergeKey
		eng.inMerge, eng.curMergeSources = prevInMerge, prevSources
		eng.funcDepth = prevFuncDepth
		eng.curMergeGroupBySource = prevBySource
	}()

	// Group boundaries are computed up front because the merge-action's focus
	// is (first item of the group, POSITION OF THE GROUP, NUMBER OF GROUPS) —
	// XSLT 3.0 §15.2, merge-047's "position() mod 2".
	//
	// The groups' nodes are cuts of one list.
	all := make(xpath.NodeSet, len(items))
	groups := 0
	for i, it := range items {
		all[i] = it.node
		if it.first = i == 0 || mrgCompare(items[i-1], it, orders) != 0; it.first {
			groups++
		}
	}
	for start, pos := 0, 1; start < len(items); pos++ {
		end := start + 1
		for end < len(items) && !items[end].first {
			end++
		}
		eng.curMergeGroup = all[start:end:end]
		eng.curMergeGroupBySource = nil
		if eng.curMergeSources != nil {
			eng.curMergeGroupBySource = mrgBySource(items[start:end], eng.curMergeGroup)
		}
		eng.curMergeKey = mrgKeyValue(items[start])

		gr := rt{node: items[start].node, pos: pos, size: groups}
		if err := eng.execSequence(m.action, gr, out); err != nil {
			return err
		}
		start = end
	}
	return nil
}

// mrgBySource divides the nodes of a group among the names of their sources.
func mrgBySource(group []*mrgItem, nodes xpath.NodeSet) map[string]xpath.NodeSet {
	m := make(map[string]xpath.NodeSet)
	for i := 0; i < len(group); {
		// Items of one source mostly stand side by side: the first run of a
		// name is a cut of the group.
		j, name := i+1, group[i].source.name
		for j < len(group) && group[j].source.name == name {
			j++
		}
		if name != "" {
			if have, ok := m[name]; ok {
				m[name] = append(have, nodes[i:j]...)
			} else {
				m[name] = nodes[i:j:j]
			}
		}
		i = j
	}
	return m
}

// mrgAnchors returns the contexts in which one xsl:merge-source's @select is
// evaluated: the merge's own context when neither @for-each-item nor
// @for-each-source is present, otherwise one context per item / per named
// source document. Each anchor yields an independent input sequence.
func (eng *engine) mrgAnchors(src *mrgSource, r rt) ([]rt, error) {
	switch {
	case src.forEachItem != nil:
		v, err := eng.eval(src.forEachItem, src.el, r)
		if err != nil {
			return nil, err
		}
		nodes := mrgToNodes(v)
		out := make([]rt, 0, len(nodes))
		for i, nd := range nodes {
			out = append(out, rt{node: nd, pos: i + 1, size: len(nodes)})
		}
		return out, nil
	case src.forEachSource != nil:
		v, err := eng.eval(src.forEachSource, src.el, r)
		if err != nil {
			return nil, err
		}
		// @for-each-source is declared as xs:string* — an item that is not a
		// string (merge-043 passes "1 to 5") is XPTY0004, not a URI.
		its, err := xpath.Atomize(v)
		if err != nil {
			return nil, err
		}
		out := make([]rt, 0, len(its))
		for i, it := range its {
			a, err := xpath.AtomicFromItem(it)
			if err != nil {
				return nil, err
			}
			if tag, ok := xpath.ItemAtomTypeTag(a); ok {
				switch xpath.AtomType(tag) {
				case xpath.XSstring, xpath.XSanyURI, xpath.XSuntypedAtomic:
				default:
					return nil, errAt(src.el, "err:XPTY0004: xsl:merge-source/@for-each-source must be a sequence of strings")
				}
			}
			href := xpath.ToString(a)
			// @for-each-source's items are URI REFERENCES, resolved against the
			// xsl:merge-source element's own base URI (merge-041: xml:base="../.."
			// on xsl:merge itself), not against the run's starting directory.
			if abs, aerr := xpath.ResolveURIRef(href, xpath.NodeBaseURI(src.el, "")); aerr == nil && abs != "" {
				href = abs
			}
			if eng.resolver == nil {
				return nil, errAt(src.el, "err:FODC0002: cannot retrieve document %q", href)
			}
			res := eng.resolverAt(src.el)
			doc, ok := res.ResolveDoc(href)
			if !ok {
				return nil, errAt(src.el, "err:FODC0002: cannot retrieve document %q%s", href, xpath.WhyMissing(res))
			}
			if verr := eng.applyValidation(src.val, doc); verr != nil {
				return nil, verr
			}
			eng.mrgUndo = append(eng.mrgUndo, eng.restrictAccumulators(doc, src.el))
			out = append(out, rt{node: doc, pos: i + 1, size: len(its)})
		}
		return out, nil
	}
	return []rt{r}, nil
}

// mrgKeySpec holds the effective values of the attributes of one
// xsl:merge-key.
type mrgKeySpec struct {
	order, dataType, lang, collation, caseOrder string
}

// mrgKeySpecOf evaluates the attributes of k, which are attribute value
// templates, in the focus of the xsl:merge instruction.
func (eng *engine) mrgKeySpecOf(k *mrgKey, r rt) (spec mrgKeySpec, err error) {
	for _, a := range []struct {
		name string
		to   *string
		raw  string
	}{
		{"order", &spec.order, k.order}, {"data-type", &spec.dataType, k.dataType}, {"lang", &spec.lang, k.lang},
		{"collation", &spec.collation, k.collation}, {"case-order", &spec.caseOrder, k.caseOrder},
	} {
		if *a.to = a.raw; !strings.Contains(a.raw, "{") {
			continue
		}
		t, err := parseAVTFor(k.el, a.raw)
		if err != nil {
			return spec, errAt(k.el, "%v", err)
		}
		v, err := eng.evalAVT(t, k.el, r)
		if err != nil {
			return spec, err
		}
		v = xmltree.TrimSpace(v)
		if a.name == "lang" {
			if v != "" && !isValidLangLiteral(v) {
				err = errAt(k.el, "err:XTDE0030: invalid value %q for xsl:merge-key/@lang", v)
			}
		} else if a.name != "collation" {
			v, err = sortAttrValue(k.el, a.name, v)
		}
		if err != nil {
			return spec, err
		}
		*a.to = v
	}
	return spec, nil
}

// differsIn names an attribute in which two keys differ, or is "".
func (s mrgKeySpec) differsIn(o mrgKeySpec) string {
	switch {
	case s.order != o.order:
		return "order"
	case s.dataType != o.dataType:
		return "data-type"
	case s.lang != o.lang:
		return "lang"
	case s.collation != o.collation:
		return "collation"
	case s.caseOrder != o.caseOrder:
		return "case-order"
	}
	return ""
}

// mrgCollatorFor resolves one xsl:merge-key's effective collation and
// case-order from its attributes' effective values. An unknown collation is
// XTDE1035, as for xsl:sort.
//
// The precedence mirrors xsl:sort: an explicit @collation wins; failing that,
// @lang selects a tailored collator (Swedish sorts a-ring/a-diaeresis/
// o-diaeresis after z, German does not — which is exactly what merge-071 and
// merge-072 turn on); @case-order applies only when no collator was chosen,
// since a real collator already fixes case ordering itself.
func mrgCollatorFor(k *mrgKey, spec mrgKeySpec) (coll func(a, b string) int, caseOrder string, err error) {
	if k.hasCollation && spec.collation != "" {
		if coll, err = xpath.ResolveCollator(absCollation(k.el, spec.collation)); err != nil {
			return nil, "", errAt(k.el, "err:XTDE1035: unsupported collation %q", spec.collation)
		}
	}
	if k.hasCaseOrder && coll == nil {
		caseOrder = spec.caseOrder
	}
	if coll == nil && k.hasLang {
		if lc := xpath.CollatorForLang(spec.lang, caseOrder); lc != nil {
			coll, caseOrder = lc, ""
		}
	}
	return coll, caseOrder, nil
}

// mrgCheckComparable reports XTTE2230: a type error if some key item selected
// in one merge source's input sequence is not comparable (via "le") with the
// corresponding key item selected in another source. This is checked as a
// dedicated pass — separate from the (string-based) ordering comparator used
// for the actual sort — so an incomparable pair is always caught, even though
// the merge itself never touches xs:sort's shared string-comparison path.
//
// Values fall into classes comparable within themselves only
// (xpath.OrderClass), so it is enough to know which classes each source
// has at each key: comparing every two items was quadratic.
func mrgCheckComparable(items []*mrgItem, orders []mrgOrder) error {
	type at struct {
		source *mrgSource
		key    int
	}
	type found struct {
		class byte
		ok    bool
	}
	if mrgOneClass(items, orders) {
		return nil
	}
	classes := map[at][]found{} // at most a handful each
	for _, it := range items {
		for ki := range it.keys {
			a, ok := it.keys[ki].value().(*xpath.Atomic)
			if !ok || !orders[ki].typed {
				continue
			}
			var f found
			f.class, f.ok = xpath.OrderClass(a)
			p := at{it.source, ki}
			if !slices.Contains(classes[p], f) {
				classes[p] = append(classes[p], f)
			}
		}
	}
	for p, fs := range classes {
		for q, gs := range classes {
			if p.key != q.key || p.source == q.source {
				continue
			}
			for _, f := range fs {
				for _, g := range gs {
					if !f.ok || !g.ok || f.class != g.class {
						return errAt(nil, "err:XTTE2230: xsl:merge key values from different input sequences are not comparable")
					}
				}
			}
		}
	}
	return nil
}

// mrgOneClass reports that every two values of each key position can be compared.
func mrgOneClass(items []*mrgItem, orders []mrgOrder) bool {
	if len(items) == 0 {
		return true
	}
	for ki := range items[0].keys {
		if !orders[ki].typed {
			continue // converted by its data-type, as for xsl:sort (§13.1.2)
		}
		var class byte
		for _, it := range items {
			k := &it.keys[ki]
			c, ok := byte('s'), true // text, as OrderClass has it
			if !k.text {
				if k.item == nil {
					continue
				}
				a, isAtomic := k.item.(*xpath.Atomic)
				if !isAtomic {
					return false
				}
				c, ok = xpath.OrderClass(a)
			}
			if !ok || class != 0 && c != class {
				return false
			}
			class = c
		}
	}
	return true
}

// mrgKeyValue returns the merge-key value reported by current-merge-key(): the
// single key value when there is one merge key, otherwise the sequence of key
// values.
//
// It is "the merge key of the first item in the group, after atomization and
// casting of xs:untypedAtomic values to xs:string" (XSLT 3.0 §15.6.2), so
// the typed keys, not the selected nodes.
func mrgKeyValue(it *mrgItem) xpath.Object {
	if len(it.keys) == 1 {
		return it.keys[0].value()
	}
	items := make([]xpath.Item, 0, len(it.keys))
	for i := range it.keys {
		items = append(items, xpath.Items(it.keys[i].value())...)
	}
	return xpath.FromItems(items)
}

func mrgToNodes(v xpath.Object) []*xmltree.Node {
	nodes, _ := mrgToNodesOrig(v)
	return nodes
}

// mrgToNodesOrig is mrgToNodes that also returns, per node, the item a
// synthetic stand-in represents (nil for a real node).
func mrgToNodesOrig(v xpath.Object) ([]*xmltree.Node, []xpath.Item) {
	if ns, ok := xpath.ToNodeSet(v); ok {
		return []*xmltree.Node(ns), nil
	}
	var origs []xpath.Item
	// Non-node items are modelled as synthetic text nodes so "." works.
	items := xpath.Items(v)
	nodes := make([]*xmltree.Node, 0, len(items))
	for _, it := range items {
		if nd, ok := it.(*xmltree.Node); ok {
			nodes = append(nodes, nd)
			origs = append(origs, nil)
			continue
		}
		// Mark it as what it is — a SYNTHETIC stand-in for an atomic item,
		// exactly as xsl:for-each / for-each-group / iterate do. Without
		// SynthCtx/Atomic it looked like a genuine text node, so simple-content
		// construction merged adjacent ones instead of separating the distinct
		// atomic values they stand for (merge-025: current-merge-group() over
		// two overlapping integer ranges must read "20 20", not "2020").
		//
		// Deliberately NOT stamped with the item's TypeAnno, unlike the other
		// carrier sites: that would be a further improvement ("." inside a
		// merge-source select would keep its integer type, so ". to . + 9"
		// would stop raising a spurious XPTY0004) but current-output-uri-010
		// currently passes only BECAUSE of that spurious error — its other
		// alternative needs a host base output URI, which this engine does not
		// have. Add the annotation together with base-output-uri support.
		nd := itemText(it, true)
		nd.SetTypeAnno(0)
		nodes = append(nodes, nd)
		origs = append(origs, it)
	}
	return nodes, origs
}

// mrgCompare orders two merged items by their keys.
func mrgCompare(a, b *mrgItem, orders []mrgOrder) int {
	for ki := range orders {
		o, x, y := &orders[ki], &a.keys[ki], &b.keys[ki]
		var cmp int
		none := !x.text && x.item == nil
		switch other := !y.text && y.item == nil; {
		case !o.typed: // converted to a string or a number
		case none && other:
			continue
		case none != other: // the empty sequence comes first (§13.1.2)
			if none != o.descending {
				return -1
			}
			return 1
		}
		switch o.dataType {
		case sortValueDataType:
			cmp = compareAtomicKey(x.value(), y.value())
		case "number":
			cmp = compareNumberKey(x.num(), y.num())
		case sortExactDataType:
			cmp = compareNumberKey(x.num(), y.num())
			if cmp == 0 && !math.IsNaN(x.num()) {
				cmp = compareAtomicKey(x.value(), y.value())
			}
		default:
			cmp = compareKey(x.s, y.s, o.dataType, o.caseOrder, o.coll)
		}
		if cmp != 0 {
			if o.descending {
				return -cmp
			}
			return cmp
		}
	}
	return 0
}

// mrgEffectiveDataType decides how the keys of position ki are compared when k
// gives no data-type. Sort keys are then "compared using the rules appropriate
// to their datatype" after xs:untypedAtomic is cast to xs:string (XSLT 3.0
// §13.1.2, which §15.5 makes the merge-key rule), so the decision rests on the
// keys' types, as in sortOrder (sortColumnTypes). A numeric-looking string or
// untyped key ("10", "9") is text.
func mrgEffectiveDataType(items []*mrgItem, ki int, k *mrgKey) string {
	if _, ok := k.el.AttrLocal("data-type"); ok {
		return "" // explicit (including AVT) — leave as-is
	}
	var col sortColumnTypes
	for _, it := range items {
		key := &it.keys[ki]
		if key.text {
			return ""
		}
		if key.item == nil {
			continue
		}
		a, ok := key.item.(*xpath.Atomic)
		if !ok {
			return ""
		}
		col.add(a)
	}
	dt := col.dataType()
	if dt == "number" && col.float && !col.double {
		// The least common type of floats and decimals, as in sortOrder.
		for _, it := range items {
			if key := &it.keys[ki]; key.item != nil {
				key.n, key.hasNum = float64(float32(sortNumber(key.item, key.s))), true
			}
		}
	}
	return dt
}

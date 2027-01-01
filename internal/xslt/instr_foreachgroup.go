package xslt

import (
	"slices"
	"strconv"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// fegMode is the kind of grouping requested by xsl:for-each-group.
type fegMode int

const (
	fegGroupBy fegMode = iota
	fegGroupAdjacent
	fegGroupStartingWith
	fegGroupEndingWith
)

// fegInstr is a compiled xsl:for-each-group instruction.
type fegInstr struct {
	sel       *xpath.Parsed  // @select population
	mode      fegMode        // which grouping attribute was used
	key       *xpath.Parsed  // group-by / group-adjacent expression (nil otherwise)
	pat       *xpath.Pattern // group-starting-with / group-ending-with pattern (nil otherwise)
	collation *avt           // group-by / group-adjacent collation (nil = default)
	// composite is xsl:for-each-group/@composite="yes" (XSLT 3.0): the key
	// expression's WHOLE atomized sequence is ONE composite grouping key
	// (compared component-by-component) instead of each atomic value being a
	// separate key that the item joins a group for.
	composite bool
	sorts     []sortKey
	body      []instruction
	shape     listShape // of body
	el        *xmltree.Node
}

func (*fegInstr) instr() {}

func init() {
	instrRegistry["for-each-group"] = func(c *compiler, el *xmltree.Node) (instruction, error) {
		sel, err := c.requireExpr(el, "select")
		if err != nil {
			return nil, err
		}
		n := &fegInstr{sel: sel, el: el}

		switch {
		case fegHasAttr(el, "group-by"):
			n.mode = fegGroupBy
			p, err := c.requireExpr(el, "group-by")
			if err != nil {
				return nil, err
			}
			n.key = p
		case fegHasAttr(el, "group-adjacent"):
			n.mode = fegGroupAdjacent
			p, err := c.requireExpr(el, "group-adjacent")
			if err != nil {
				return nil, err
			}
			n.key = p
		case fegHasAttr(el, "group-starting-with"):
			n.mode = fegGroupStartingWith
			v, _ := el.AttrLocal("group-starting-with")
			pat, err := c.parsePatternFor(el, v)
			if err != nil {
				return nil, errAt(el, "bad group-starting-with pattern %q: %v", v, err)
			}
			if err := checkPatternGroupingFuncs(el, pat); err != nil {
				return nil, err
			}
			n.pat = pat
		case fegHasAttr(el, "group-ending-with"):
			n.mode = fegGroupEndingWith
			v, _ := el.AttrLocal("group-ending-with")
			pat, err := c.parsePatternFor(el, v)
			if err != nil {
				return nil, errAt(el, "bad group-ending-with pattern %q: %v", v, err)
			}
			if err := checkPatternGroupingFuncs(el, pat); err != nil {
				return nil, err
			}
			n.pat = pat
		default:
			return nil, errAt(el, "err:XTSE1080: xsl:for-each-group requires one of group-by, group-adjacent, group-starting-with, group-ending-with")
		}

		if v, ok := el.AttrLocal("composite"); ok {
			n.composite = xsltBool(v)
		}
		if v, ok := el.AttrLocal("collation"); ok {
			// XTSE1090: collation is only meaningful (and only allowed) with
			// group-by/group-adjacent, which compare atomic key values.
			if n.mode != fegGroupBy && n.mode != fegGroupAdjacent {
				return nil, errAt(el, "err:XTSE1090: xsl:for-each-group/@collation requires group-by or group-adjacent")
			}
			a, err := c.parseAVTFor(el, v)
			if err != nil {
				return nil, errAt(el, "bad collation %q: %v", v, err)
			}
			n.collation = a
		}

		sorts, _, err := c.compileSortsAndParams(el)
		if err != nil {
			return nil, err
		}
		n.sorts = sorts
		body, err := c.compileSequence(childNodesForBody(el))
		if err != nil {
			return nil, err
		}
		n.body, n.shape = body, shapeOf(body)
		return n, nil
	}

	// current-group() yields the nodes of the group being processed; calling it
	// with no current group is XTDE1061.
	xsltFuncs["current-group"] = func(eng *engine, args []xpath.Object, env *evalEnv) (xpath.Object, bool, error) {
		if !eng.curGroupOK {
			return nil, true, errAt(nil, "err:XTDE1061: current-group() called outside xsl:for-each-group")
		}
		return eng.curGroup, true, nil
	}
	// current-grouping-key() yields the key for the current group (empty for
	// starting-with/ending-with grouping); no current group is XTDE1071.
	xsltFuncs["current-grouping-key"] = func(eng *engine, args []xpath.Object, env *evalEnv) (xpath.Object, bool, error) {
		if !eng.curGroupOK {
			return nil, true, errAt(nil, "err:XTDE1071: current-grouping-key() called outside xsl:for-each-group")
		}
		if !eng.curKeyOK {
			return nil, true, errAt(nil, "err:XTDE1071: current-grouping-key() called when the current grouping key is absent (group-starting-with/group-ending-with)")
		}
		if eng.curKey == nil {
			return xpath.EmptySequence, true, nil
		}
		return eng.curKey, true, nil
	}
}

func fegHasAttr(el *xmltree.Node, name string) bool {
	_, ok := el.AttrLocal(name)
	return ok
}

// fegGroup is one formed group: its member nodes and (for by/adjacent) its key.
type fegGroup struct {
	nodes []*xmltree.Node
	value xpath.Object // the nodes as a value, once asked for (enterGroup)
	key   xpath.Object // nil for starting/ending-with
	// atoms are a composite key's component atomic values, the whole
	// (possibly empty) sequence. The key of any other group is one atomic.
	atoms  []*xpath.Atomic
	hasKey bool
	ord    int32     // its place among the groups as they were made
	size   int32     // members counted while group-by groups are formed (fegGroups)
	next   *fegGroup // the next group of the same bucket, in creation order (fegIndex)
}

// fegGroups gathers the groups of one xsl:for-each-group. The groups are
// carved from slabs. A group-by group's nodes are laid out at the end, all in
// one array: a list per group grown by append made up to twice its size in
// garbage.
type fegGroups struct {
	list  []*fegGroup
	slab  []fegGroup
	joins []fegJoin // which item joined which group, in population order
}

type fegJoin struct{ item, group int32 }

func (b *fegGroups) add() *fegGroup {
	if len(b.slab) == 0 {
		b.slab = make([]fegGroup, min(max(4, len(b.list)), 64))
	}
	g := &b.slab[0]
	b.slab = b.slab[1:]
	g.ord = int32(len(b.list))
	b.list = append(b.list, g)
	return g
}

// layOut gives every group of b its nodes.
func (b *fegGroups) layOut(pop []*xmltree.Node) []*fegGroup {
	all := make([]*xmltree.Node, len(b.joins))
	for _, g := range b.list {
		g.nodes, all = all[:0:g.size], all[g.size:]
	}
	for _, j := range b.joins {
		g := b.list[j.group]
		g.nodes = append(g.nodes, pop[j.item])
	}
	return b.list
}

// sameFegKey compares two (possibly composite) grouping keys: same length and
// every component pair equal under the fn:distinct-values rules.
func sameFegKey(a, b []*xpath.Atomic, coll func(x, y string) int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !xpath.SameGroupingKey(a[i], b[i], coll) {
			return false
		}
	}
	return true
}

// fegKeyObject packages a key's component atomics as the value
// current-grouping-key() returns: the single atomic itself for a simple key,
// the whole sequence for a composite one.
func fegKeyObject(atoms []*xpath.Atomic, composite bool) xpath.Object {
	if !composite && len(atoms) == 1 {
		return atoms[0]
	}
	items := make([]xpath.Item, len(atoms))
	for i, a := range atoms {
		items[i] = a
	}
	return xpath.FromItems(items)
}

// population is the selected sequence, a synthetic text node standing for each
// atomic item so that "." inside the body yields its value. The list is only
// read: it may be the evaluator's own.
// carriers says that there may be such nodes in it.
func (n *fegInstr) population(eng *engine, r rt) (pop []*xmltree.Node, carriers bool, err error) {
	ns, v, isNodes, err := eng.evalNodes(n.sel, n.el, r)
	if err != nil {
		return nil, false, err
	}
	if isNodes {
		if !hasCarrier(ns) {
			return ns, false, nil
		}
		v = ns
	}
	items := xpath.Items(v)
	pop = make([]*xmltree.Node, len(items))
	texts := xmltree.NewItemTexts(len(items))
	var digits loopNode
	for i, it := range items {
		if nd, ok := it.(*xmltree.Node); ok {
			pop[i] = nd
		} else {
			// SynthCtx so a pattern like group-starting-with=".[. mod 3 = 0]"
			// sees the ATOMIC value through "." (match-134/135). Atomic so
			// two adjacent grouped values keep their space separator when
			// current-group() is copied out (for-each-group-041/042) — same
			// "adjacent atomics join with a single space, never silently
			// discarded when empty" treatment simpleContentJoin's own doc
			// comment documents as the intended behavior for this kind of
			// wrapper (the same fix xsl:for-each's identical wrapper needed
			// in execForEach).
			tag, _ := xpath.ItemAtomTypeTag(it)
			pop[i] = texts.New(digits.textOf(it), tag, it)
		}
	}
	return pop, true, nil
}

func (n *fegInstr) exec(eng *engine, r rt, out *xmltree.Node) error {
	return n.carryOut(eng, r, out, nil)
}

// carryOut writes the result to out or, if it is given, adds it to value (listShape).
func (n *fegInstr) carryOut(eng *engine, r rt, out *xmltree.Node, value *valueList) error {
	rule := eng.applyStack // no current template rule in here (§6.7)
	eng.applyStack = nil
	err := n.run(eng, r, out, value)
	eng.applyStack = rule
	return err
}

func (n *fegInstr) run(eng *engine, r rt, out *xmltree.Node, value *valueList) error {
	pop, carriers, err := n.population(eng, r)
	if err != nil {
		return err
	}

	// The @collation AVT (group-by/group-adjacent only, XTSE1090) is resolved
	// once against the instruction's own context, not per grouping item.
	var coll func(a, b string) int
	if n.collation != nil {
		s, err := eng.evalAVT(n.collation, n.el, r)
		if err != nil {
			return err
		}
		if coll, err = xpath.ResolveCollator(absCollation(n.el, s)); err != nil {
			return errAt(n.el, "err:XTDE1110: unsupported collation %q", s)
		}
	} else {
		coll = eng.ambientDefaultCollation(n.el)
	}

	var groups []*fegGroup
	switch n.mode {
	case fegGroupBy:
		groups, err = n.fegFormBy(eng, pop, coll)
	case fegGroupAdjacent:
		groups, err = n.fegFormAdjacent(eng, pop, coll)
	case fegGroupStartingWith:
		groups, err = n.fegFormStartingWith(eng, pop)
	case fegGroupEndingWith:
		groups, err = n.fegFormEndingWith(eng, pop)
	}
	if err != nil {
		return err
	}

	if carriers {
		// current-group() gives the items, not the nodes that stand for them: those
		// are nothing the evaluator could remember anything about.
		for _, g := range groups {
			g.value = xpath.FromItems(xpath.Items(xpath.NodeSet(g.nodes)))
		}
	}
	if len(n.sorts) > 0 {
		groups, err = n.fegSortGroups(eng, groups, r)
		if err != nil {
			return err
		}
	}

	// Save/restore grouping context so nested groupings work correctly.
	prevGroup, prevOK, prevKey, prevKeyOK := eng.curGroup, eng.curGroupOK, eng.curKey, eng.curKeyOK
	defer func() {
		eng.curGroup, eng.curGroupOK, eng.curKey, eng.curKeyOK = prevGroup, prevOK, prevKey, prevKeyOK
	}()

	total := len(groups)
	for i, g := range groups {
		eng.enterGroup(g)
		var first *xmltree.Node
		if len(g.nodes) > 0 {
			first = g.nodes[0]
		}
		// Each group's body is its own sequence constructor and gets its own
		// variable scope — see execForEach's note on closure capture.
		if err := eng.forEachIteration(n.body, rt{node: first, pos: i + 1, size: total}, out, value); err != nil {
			return err
		}
	}
	return nil
}

// fegKeyAtoms evaluates the grouping expression for a single item, atomized
// to a sequence of atomic values. An item whose key atomizes to the empty
// sequence joins no group at all (XSLT 2.0/3.0 §14.3).
func (n *fegInstr) fegKeyAtoms(eng *engine, node *xmltree.Node, pos, size int) ([]*xpath.Atomic, error) {
	v, err := eng.eval(n.key, n.el, rt{node: node, pos: pos, size: size})
	if err != nil {
		return nil, err
	}
	return atomsOf(v)
}

// atomsOf atomizes a grouping key's value.
func atomsOf(v xpath.Object) ([]*xpath.Atomic, error) {
	items, err := xpath.Atomize(v)
	if err != nil {
		return nil, err
	}
	atoms := make([]*xpath.Atomic, len(items))
	for i, it := range items {
		atoms[i] = it.(*xpath.Atomic)
	}
	return atoms, nil
}

// fegFormBy implements group-by. The key expression may return a SEQUENCE of
// atomic values for a single item, in which case the item joins one group per
// DISTINCT value in that sequence (for-each-group-033/063: an item can belong
// to more than one group, or to none if its key sequence is empty). Two key
// values are "the same" under the fn:distinct-values equality rules (SameGroupingKey):
// eq-comparable values compare by value (a timezoned xs:dateTime groups by
// instant, not lexical form — for-each-group-061/064), and a pair eq cannot
// compare (e.g. dateTime vs integer) is simply unequal rather than an error
// (for-each-group-064/065). Groups are ordered by first appearance of their key.
//
// The groups are indexed by xpath.GroupingBucketKey, so finding an item's
// group scans only the groups that could match, not all of them (200,000
// items in 5,000 groups made 500 million comparisons). A bucket holds its
// groups in creation order and every group SameGroupingKey could match is in
// the probed bucket (or, for a class with no bucket key, on the unbucketed
// list), so the first match found is the one the full scan found.
func (n *fegInstr) fegFormBy(eng *engine, pop []*xmltree.Node, coll func(a, b string) int) ([]*fegGroup, error) {
	idx := fegIndex{coll: coll}
	idx.joins = make([]fegJoin, 0, len(pop))
	size := len(pop)
	var one [1]*xpath.Atomic
	for i, node := range pop {
		if n.composite {
			atoms, err := n.fegKeyAtoms(eng, node, i+1, size)
			if err != nil {
				return nil, err
			}
			idx.join(i, idx.composite(atoms))
			continue
		}
		// The key is read as a node set when it is one, in the
		// evaluation's scratch array: one plain node under the
		// codepoint collation — group-by="customer" — is the lexical
		// form it atomizes to, and its group is the first in that
		// string's bucket (GroupingBucketClass); no atomic value, key
		// string or candidate scan is needed to find it. Anything else
		// is atomized.
		ns, v, isNodes, err := eng.evalNodesScratch(n.key, n.el, rt{node: node, pos: i + 1, size: size})
		if err != nil {
			return nil, err
		}
		if isNodes && coll == nil && len(ns) == 1 && xpath.NodeAtomizesUntyped(ns[0]) {
			s := ns[0].StringValue()
			target := idx.buckets[0][s]
			if target == nil {
				target = idx.newGroup(xpath.NewUntyped(s))
			}
			idx.join(i, target)
			continue
		}
		if isNodes {
			v = ns
		}
		if s, ok := v.(string); ok { // the result of a function, not yet an atom
			if target := idx.buckets[0][s]; target != nil && coll == nil {
				idx.join(i, target)
				continue
			}
			v = xpath.NewString(s)
		}
		var atoms []*xpath.Atomic
		if a, ok := v.(*xpath.Atomic); ok {
			one[0] = a
			atoms = one[:]
		} else if atoms, err = atomsOf(v); err != nil {
			return nil, err
		}
		var joined []*fegGroup // groups this item already joined
	valueLoop:
		for _, a := range atoms {
			for _, g := range joined {
				if xpath.SameGroupingKey(a, g.key.(*xpath.Atomic), coll) {
					continue valueLoop // already added to this group for this item
				}
			}
			if a.T == xpath.XSfloat && !idx.narrow {
				idx.rebuild() // a float compares in float space: coarser buckets
			}
			target := idx.find(a)
			if target == nil {
				target = idx.newGroup(a)
			}
			idx.join(i, target)
			if len(atoms) > 1 {
				joined = append(joined, target)
			}
		}
	}
	return idx.layOut(pop), nil
}

// fegIndex makes the group-by groups and files them by the bucket class and
// key of their (single, atomic) grouping key; see fegFormBy. A bucket is a
// chain of groups in creation order.
type fegIndex struct {
	fegGroups
	coll    func(a, b string) int
	narrow  bool
	numbers map[uint64]*fegGroup    // numeric keys, by NumericGroupingKey
	buckets [2]map[string]*fegGroup // string-family keys, others
	other   *fegGroup               // keys of a class with no bucket key
	tuples  map[string]*fegGroup    // composite keys, by tupleKey
	// collated files the string-family keys under a collation.
	collated *xpath.CollatedIndex[*fegGroup]
}

// bucketOf is the index of class's map in buckets.
func bucketOf(class byte) int {
	if class == 's' {
		return 0
	}
	return 1
}

func (x *fegIndex) join(item int, g *fegGroup) {
	g.size++
	x.joins = append(x.joins, fegJoin{int32(item), g.ord})
}

// newGroup makes the group of the key a.
func (x *fegIndex) newGroup(a *xpath.Atomic) *fegGroup {
	g := x.add()
	g.key, g.hasKey = a, true
	x.file(g)
	return g
}

// composite is the group of the composite key atoms: an item joins exactly
// one, even when its key sequence is empty or of varying length.
func (x *fegIndex) composite(atoms []*xpath.Atomic) *fegGroup {
	if !x.narrow && slices.ContainsFunc(atoms, func(a *xpath.Atomic) bool { return a.T == xpath.XSfloat }) {
		x.narrow, x.tuples = true, nil // as rebuild
		for _, g := range x.list {
			x.fileTuple(g)
		}
	}
	for g := x.tuples[x.tupleKey(atoms)]; g != nil; g = g.next {
		if sameFegKey(atoms, g.atoms, x.coll) {
			return g
		}
	}
	g := x.add()
	g.atoms, g.key, g.hasKey = atoms, fegKeyObject(atoms, true), true
	x.fileTuple(g)
	return g
}

// fileIn puts g at the end of the chain of the bucket k.
func fileIn[K comparable](m *map[K]*fegGroup, k K, g *fegGroup) {
	g.next = nil
	if *m == nil {
		*m = map[K]*fegGroup{}
	}
	if at := (*m)[k]; at != nil {
		at.append(g)
		return
	}
	(*m)[k] = g
}

func (g *fegGroup) append(h *fegGroup) {
	for g.next != nil {
		g = g.next
	}
	g.next = h
}

func (x *fegIndex) find(a *xpath.Atomic) *fegGroup {
	if x.coll != nil && xpath.GroupedAsString(a) {
		if x.collated == nil {
			return nil
		}
		g, _, _ := x.collated.Find(a.Lexical())
		return g
	}
	g := x.other
	if a.IsNumeric() {
		g = x.numbers[xpath.NumericGroupingKey(a, x.narrow)]
	} else if class, k, ok := xpath.GroupingBucketClass(a, x.coll, x.narrow); ok {
		g = x.buckets[bucketOf(class)][k]
	}
	for ; g != nil; g = g.next {
		if xpath.SameGroupingKey(a, g.key.(*xpath.Atomic), x.coll) {
			return g
		}
	}
	return nil
}

// tupleKey is a key two tuples of atomic values share whenever sameFegKey
// finds them the same: their members' bucket keys, a member without one (a
// string under a collation) standing for every such member.
func (x *fegIndex) tupleKey(atoms []*xpath.Atomic) string {
	var buf [64]byte
	b := buf[:0]
	for _, a := range atoms {
		class, k, ok := xpath.GroupingBucketClass(a, x.coll, x.narrow)
		if !ok {
			b = append(b, '?')
			continue
		}
		b = append(b, class)
		b = strconv.AppendInt(b, int64(len(k)), 10)
		b = append(b, ':')
		b = append(b, k...)
	}
	return string(b)
}

func (x *fegIndex) fileTuple(g *fegGroup) { fileIn(&x.tuples, x.tupleKey(g.atoms), g) }

// file puts g into the bucket of its key. Under the codepoint collation every
// string-family key of one bucket is the same grouping key, so such a bucket
// holds one group.
func (x *fegIndex) file(g *fegGroup) {
	a := g.key.(*xpath.Atomic)
	if x.coll != nil && xpath.GroupedAsString(a) {
		if x.collated == nil {
			x.collated = xpath.NewCollatedIndex[*fegGroup](x.coll)
		}
		if _, at, has := x.collated.Find(a.Lexical()); !has {
			x.collated.Add(a.Lexical(), at, g)
		}
		return
	}
	if a.IsNumeric() {
		fileIn(&x.numbers, xpath.NumericGroupingKey(a, x.narrow), g)
		return
	}
	class, k, ok := xpath.GroupingBucketClass(a, x.coll, x.narrow)
	switch {
	case ok:
		fileIn(&x.buckets[bucketOf(class)], k, g)
	case x.other == nil:
		g.next, x.other = nil, g
	default:
		g.next = nil
		x.other.append(g)
	}
}

// rebuild switches to float-precision buckets and refiles the groups made so
// far, in their creation order.
func (x *fegIndex) rebuild() {
	x.narrow = true
	x.numbers, x.buckets, x.other = nil, [2]map[string]*fegGroup{}, nil
	for _, g := range x.list {
		x.file(g)
	}
}

// The groups of the other three modes are runs of the population: each is a
// part of its list, cut so that an append to it copies.
func (b *fegGroups) run(pop []*xmltree.Node, from int) *fegGroup {
	b.end(pop, from)
	g := b.add()
	g.nodes = pop[from:]
	return g
}

// end closes the group being formed before item to.
func (b *fegGroups) end(pop []*xmltree.Node, to int) {
	if len(b.list) > 0 {
		g := b.list[len(b.list)-1]
		n := len(g.nodes) - (len(pop) - to)
		g.nodes = g.nodes[:n:n]
	}
}

func (n *fegInstr) fegFormAdjacent(eng *engine, pop []*xmltree.Node, coll func(a, b string) int) ([]*fegGroup, error) {
	var gs fegGroups
	var curKey []*xpath.Atomic
	var last *xpath.Atomic // the one of curKey, if there is only one
	var one [1]*xpath.Atomic
	size := len(pop)
	for i, node := range pop {
		v, err := eng.eval(n.key, n.el, rt{node: node, pos: i + 1, size: size})
		if err != nil {
			return nil, err
		}
		if s, ok := v.(string); ok {
			if last != nil && coll == nil && last.T == xpath.XSstring && last.Lexical() == s {
				continue
			}
			v = xpath.NewString(s)
		}
		if a, ok := v.(*xpath.Atomic); ok && !n.composite {
			if last == nil || !xpath.SameGroupingKey(a, last, coll) {
				cur := gs.run(pop, i)
				cur.key, cur.hasKey = a, true
				one[0] = a
				last, curKey = a, one[:]
			}
			continue
		}
		atoms, err := atomsOf(v)
		if err != nil {
			return nil, err
		}
		// group-adjacent requires exactly one grouping-key item (XTTE1100) —
		// unless composite="yes", where the whole sequence is one key.
		if !n.composite && len(atoms) != 1 {
			return nil, errAt(n.el, "err:XTTE1100: group-adjacent key must be a single item (got %d)", len(atoms))
		}
		if i == 0 || !sameFegKey(atoms, curKey, coll) {
			cur := gs.run(pop, i)
			cur.key, cur.hasKey = fegKeyObject(atoms, n.composite), true
			curKey, last = atoms, nil
			if !n.composite {
				last = atoms[0]
			}
		}
	}
	gs.end(pop, size)
	return gs.list, nil
}

func (n *fegInstr) fegMatches(eng *engine, node *xmltree.Node) (bool, error) {
	sc := eng.takePattern()
	ok, err := eng.matchPattern(&sc, n.pat, node, realItemOf(node), n.el)
	eng.givePattern(sc)
	return patternAnswer(ok, err)
}

func (n *fegInstr) fegFormStartingWith(eng *engine, pop []*xmltree.Node) ([]*fegGroup, error) {
	var gs fegGroups
	for i, node := range pop {
		match, err := n.fegMatches(eng, node)
		if err != nil {
			return nil, err
		}
		if i == 0 || match {
			gs.run(pop, i)
		}
	}
	gs.end(pop, len(pop))
	return gs.list, nil
}

func (n *fegInstr) fegFormEndingWith(eng *engine, pop []*xmltree.Node) ([]*fegGroup, error) {
	var gs fegGroups
	match := true // the next item starts a group
	for i, node := range pop {
		if match {
			gs.run(pop, i)
		}
		var err error
		if match, err = n.fegMatches(eng, node); err != nil {
			return nil, err
		}
	}
	gs.end(pop, len(pop))
	return gs.list, nil
}

// fegSortGroups orders the groups by the xsl:sort keys, evaluated in the
// group context (current node = first item, current-group/key available) and
// compared as those of any other sorted instruction (XSLT 3.0 §13.1.2: by their
// typed values, unless @data-type says otherwise).
func (n *fegInstr) fegSortGroups(eng *engine, groups []*fegGroup, ctx rt) ([]*fegGroup, error) {
	prevGroup, prevOK, prevKey, prevKeyOK := eng.curGroup, eng.curGroupOK, eng.curKey, eng.curKeyOK
	firsts := make([]*xmltree.Node, len(groups))
	for i, g := range groups {
		if len(g.nodes) > 0 {
			firsts[i] = g.nodes[0]
		}
	}
	order, err := eng.sortOrder(firsts, groups, n.sorts, n.el, ctx)
	eng.curGroup, eng.curGroupOK, eng.curKey, eng.curKeyOK = prevGroup, prevOK, prevKey, prevKeyOK
	if err != nil {
		return nil, err
	}
	out := make([]*fegGroup, len(order))
	for i, ix := range order {
		out[i] = groups[ix]
	}
	return out, nil
}

// enterGroup makes g the current group, with its key the current grouping key.
func (eng *engine) enterGroup(g *fegGroup) {
	if g.value == nil {
		g.value = xpath.NodeSet(g.nodes)
	}
	eng.curGroup, eng.curGroupOK = g.value, true
	eng.curKey, eng.curKeyOK = nil, g.hasKey
	if g.hasKey {
		eng.curKey = g.key
	}
}

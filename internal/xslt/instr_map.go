package xslt

import (
	"fmt"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// This file implements the XSLT 3.0 map-construction instructions xsl:map and
// xsl:map-entry.
//
// xsl:map runs its body into a collector of its own. An xsl:map-entry that
// writes to that very collector puts its entry straight into the map being
// built; one that writes anywhere else (the body of a variable, of a function
// called on the way, of another entry) contributes a map of one entry, as
// §21.5 says, like every other map the body gives: those are items of the
// collector, and xsl:map combines them at the end.
//
// current-map() and last-map(), the map being built and the one finished last,
// are engine-internal helpers from before a map could be a variable's value.

func init() {
	instrRegistry["map"] = func(c *compiler, el *xmltree.Node) (instruction, error) {
		return mpCompileMap(c, el)
	}
	instrRegistry["map-entry"] = func(c *compiler, el *xmltree.Node) (instruction, error) {
		return mpCompileEntry(c, el)
	}

	xsltFuncs["current-map"] = func(eng *engine, args []xpath.Object, env *evalEnv) (xpath.Object, bool, error) {
		if st := mpStateOf(eng); len(st.stack) > 0 {
			return st.stack[len(st.stack)-1].b.M, true, nil
		}
		return xpath.NewMap(), true, nil
	}
	xsltFuncs["last-map"] = func(eng *engine, args []xpath.Object, env *evalEnv) (xpath.Object, bool, error) {
		if st := mpStateOf(eng); st.last != nil {
			return st.last, true, nil
		}
		return xpath.NewMap(), true, nil
	}
}

// mpStateKey is the engine's scratch key of the mpState (package-unique).
const mpStateKey = "mp:state"

// mpState is what a run knows of its maps.
type mpState struct {
	stack []*mpBuild    // the xsl:map instructions being executed
	last  *xpath.Map    // the map finished last
	none  *xmltree.Node // the collector of an xsl:map of entries only: nothing is written to it
}

// mpBuild is a map being built, and the collector its body writes to.
type mpBuild struct {
	b   xpath.MapBuilder
	out *xmltree.Node
}

func mpStateOf(eng *engine) *mpState {
	if st, ok := eng.scratch[mpStateKey].(*mpState); ok {
		return st
	}
	if eng.scratch == nil {
		eng.scratch = map[string]any{}
	}
	st := &mpState{none: newValueFrag()}
	eng.scratch[mpStateKey] = st
	return st
}

// mpMap is the compiled xsl:map instruction.
type mpMap struct {
	el      *xmltree.Node
	body    []instruction
	entries int  // the xsl:map-entry instructions directly in body
	only    bool // there is nothing else in it
}

func (*mpMap) instr() {}

// mpEntry is the compiled xsl:map-entry instruction.
type mpEntry struct {
	el  *xmltree.Node
	key *xpath.Parsed
	// Exactly one of sel / body carries the entry value.
	sel  *xpath.Parsed
	body []instruction
	// shape is that of a body whose value needs no tree to be collected in
	// (bodyValue), valued says so of one that is evaluated as a whole.
	shape  listShape
	valued bool
}

func (*mpEntry) instr() {}

func mpCompileMap(c *compiler, el *xmltree.Node) (instruction, error) {
	body, err := c.compileSequence(childNodesForBody(el))
	if err != nil {
		return nil, err
	}
	n := &mpMap{el: el, body: body}
	for _, in := range body {
		if _, ok := in.(*mpEntry); ok {
			n.entries++
		}
	}
	n.only = n.entries == len(body)
	return n, nil
}

func mpCompileEntry(c *compiler, el *xmltree.Node) (instruction, error) {
	key, err := c.requireExpr(el, "key")
	if err != nil {
		return nil, err
	}
	e := &mpEntry{el: el, key: key}
	if sel, ok := el.AttrLocal("select"); ok {
		// @select and non-empty content are mutually exclusive (XTSE3280 —
		// maps-008), the same rule xsl:variable/xsl:param enforce for
		// themselves under XTSE0620/XTSE0760.
		for _, ch := range el.Children {
			bad := ch.Kind == xmltree.KindElement && !(ch.Local() == "fallback" && ch.Space() == NS) ||
				(ch.Kind == xmltree.KindText && xmltree.TrimSpace(ch.Value) != "")
			if bad {
				return nil, errAt(el, "err:XTSE3280: xsl:map-entry has both a select attribute and content")
			}
		}
		p, perr := c.parseXPathFor(el, sel)
		if perr != nil {
			return nil, errAt(el, "bad select %q: %v", sel, perr)
		}
		e.sel = p
	} else {
		body, berr := c.compileSequence(childNodesForBody(el))
		if berr != nil {
			return nil, berr
		}
		e.body = body
		e.valued, e.shape = valueShaped(body, true), shapeOf(body)
	}
	return e, nil
}

func (n *mpMap) exec(eng *engine, r rt, out *xmltree.Node) error {
	st := mpStateOf(eng)
	build := mpBuild{b: xpath.NewMapBuilder(n.entries), out: st.none}
	if !n.only {
		build.out = newValueFrag()
	}
	frag := build.out
	st.stack = append(st.stack, &build)
	// §14.3: "the result of evaluating the sequence constructor must be a
	// sequence of maps", which xsl:map then combines into one. A contained
	// xsl:map-entry writes straight into the map (see mpBuild) and
	// contributes no item, but that is only ONE of the ways the body can
	// deliver a map: <xsl:sequence select="$m"/>, a nested xsl:map, or an
	// xsl:apply-templates/xsl:call-template whose result is a map all arrive
	// as ITEMS instead. Those were previously left in the output tree
	// untouched, so xsl:map returned its own (possibly empty) map ALONGSIDE
	// them and an as="map(*)" variable saw a two-item sequence — XTTE0570.
	// So the body runs into a discrete-sequence collector, exactly as
	// mpEntry.value does, and every map among the items it produced is merged
	// in here.
	err := eng.execSequence(n.body, r, frag)
	st.stack[len(st.stack)-1] = nil
	st.stack = st.stack[:len(st.stack)-1]
	if err != nil {
		return err
	}
	m := build.b.M
	for _, it := range xpath.RawResultItems(xpath.Items(fragAsSequence(frag))) {
		sub, ok := it.(*xpath.Map)
		if !ok {
			return errAt(n.el, "err:XTTE3375: the content of xsl:map must be maps, not %s", xpath.ItemKind(it))
		}
		for _, k := range sub.Keys() {
			// Same "duplicates: reject" rule the xsl:map-entry path applies
			// (XTDE3365) — xsl:map does not silently overwrite.
			if !build.b.Add(k, sub.Get(k)) {
				return errAt(n.el, "err:XTDE3365: xsl:map: duplicate key in the constructed map")
			}
		}
	}
	// Record the completed map as the last-built result so it is reachable
	// from XPath via last-map() (a legacy access path some existing tests
	// depend on).
	st.last = m
	// Contribute the map itself as this instruction's result ITEM —
	// appendAtomicItem carries a non-node item like this through via
	// RealItem (see its doc comment on xmltree.Node) so a variable/function
	// body, xsl:sequence, or "." can recover the real map, and raises
	// XTDE0450 if xsl:map is used directly inside literal element content
	// (maps-006).
	// NOTE: a map reaching a json/adaptive result root used to be rejected here
	// (SENR0001) because the engine had no JSON serializer and so could not
	// detect a duplicate-name violation the way a conformant one must. It now
	// has one (xpath.SerializeJSON), which raises the real SERE0022 itself
	// (output-0705, result-document-1405), so the stand-in check is gone. A map
	// reaching a result tree that genuinely CANNOT represent one (the xml/html/
	// text methods) is still rejected — by checkSerializableItems, which is
	// where that rule always belonged.
	return appendAtomicItem(out, m)
}

func (n *mpEntry) exec(eng *engine, r rt, out *xmltree.Node) error {
	keyObj, err := eng.eval(n.key, n.el, r)
	if err != nil {
		return err
	}
	keyItem, err := mpSingleKey(keyObj)
	if err != nil {
		return errAt(n.el, "xsl:map-entry @key: %v", err)
	}
	val, err := n.value(eng, r)
	if err != nil {
		return err
	}
	st := mpStateOf(eng)
	if k := len(st.stack); k > 0 && st.stack[k-1].out == out {
		// XTDE3365: xsl:map combines the maps its body gives and rejects a
		// second entry of a key (compared by op:same-key; error-3365a).
		if !st.stack[k-1].b.Add(keyItem, val) {
			return errAt(n.el, "err:XTDE3365: xsl:map: duplicate key in the constructed map")
		}
		return nil
	}
	m := xpath.MapEntry(keyItem, val)
	st.last = m
	return appendAtomicItem(out, m)
}

// value computes the entry value from @select or the sequence-constructor body
// (captured as a result-tree fragment).
func (n *mpEntry) value(eng *engine, r rt) (xpath.Object, error) {
	if n.sel != nil {
		return eng.eval(n.sel, n.el, r)
	}
	if (n.valued || n.shape != listNone) && !disableValueBody {
		return eng.bodyValue(n.body, r, false, n.shape)
	}
	// The value of an xsl:map-entry is the SEQUENCE its sequence constructor
	// produces, not a temporary tree wrapping that sequence: an xs:integer
	// contributed by xsl:sequence has to stay an xs:integer, because that is
	// what the map entry's value IS (output-0701 serializes such values as JSON
	// numbers — a result-tree text node would make them JSON strings). So the
	// body runs into a discrete-sequence collector, exactly like an @as-typed
	// variable's, and fragAsSequence recovers the items (unwrapping any
	// map/array/function carrier among them).
	frag := newValueFrag()
	if err := eng.execSequence(n.body, r, frag); err != nil {
		return nil, err
	}
	// RawResultItems undoes the two ways a non-node item rides through the node
	// tree: the RealItem carrier (maps/arrays/functions) and the Atomic-marked,
	// TypeAnno-stamped text node every atomic value becomes. Without the latter
	// the entry's value would be a text NODE reading "3" rather than the
	// xs:integer 3 — indistinguishable under atomization, but not when the value
	// is serialized (output-0701) or type-tested.
	return constructedValue(frag), nil
}

// mpSingleKey atomizes obj and requires exactly one resulting atomic item,
// which becomes the map key.
func mpSingleKey(obj xpath.Object) (xpath.Item, error) {
	key, n, err := xpath.AtomizeOperand(obj)
	if err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, fmt.Errorf("err:XPTY0004: key must atomize to a single item, got %d", n)
	}
	if a, ok := key.(*xpath.Atomic); ok && a.T == xpath.XSuntypedAtomic {
		return xpath.NewString(a.Lexical()), nil // §21.3
	}
	return key, nil
}

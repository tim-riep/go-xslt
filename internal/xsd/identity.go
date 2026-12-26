package xsd

import (
	"strings"
	"unsafe"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// --- parsing ----------------------------------------------------------------

// parseIdentityConstraints reads the xs:key/xs:keyref/xs:unique children of an
// element declaration node.
func (c *compiler) parseIdentityConstraints(node *xmltree.Node) ([]*identityConstraint, error) {
	var out []*identityConstraint
	for _, ch := range node.Children {
		if ch.Kind != xmltree.KindElement || ch.Space() != xsNS {
			continue
		}
		var kind string
		switch ch.Local() {
		case "key", "keyref", "unique":
			kind = ch.Local()
		default:
			continue
		}
		if refv, hasRef := ch.AttrLocal("ref"); hasRef {
			// XSD 1.1 §3.11.2: an identity constraint may REFERENCE another
			// definition of the same kind instead of declaring one. Only an
			// annotation child is admitted, @name must be absent, and forward
			// references are legal (resolved in checkKeyrefs).
			if c.sch.version == Version10 {
				return nil, invalidf("src-identity-constraint", "identity-constraint @ref is an XSD 1.1 feature")
			}
			if _, hasName := ch.AttrLocal("name"); hasName {
				return nil, invalidf("src-identity-constraint", "@name and @ref are mutually exclusive on xs:%s", kind)
			}
			if _, hasRefer := ch.AttrLocal("refer"); hasRefer {
				return nil, invalidf("src-identity-constraint", "@refer is not allowed together with @ref (s2_2_4si07)")
			}
			for _, sub := range ch.Children {
				if sub.Kind == xmltree.KindElement && !isXS(sub, "annotation") {
					return nil, invalidf("src-identity-constraint", "an xs:%s with @ref admits only an annotation child", kind)
				}
			}
			ic := &identityConstraint{kind: kind, refName: resolveQName(ch, refv), refPending: true}
			out = append(out, ic)
			c.icRefs = append(c.icRefs, ic)
			continue
		}
		ic := &identityConstraint{kind: kind, ns: ch.InScopeNamespaces()}
		name := declName(ch)
		if !isNCName(name) {
			return nil, invalidf("", "invalid identity-constraint name %q", name)
		}
		ic.name = xname{c.tns, name}
		if kind == "keyref" {
			if r, ok := ch.AttrLocal("refer"); ok {
				ic.refer = resolveQName(ch, r)
				// src-resolve: @refer may only reach a namespace this document
				// imports (idC019).
				if !c.reachableNS(ic.refer.Space) {
					return nil, invalidf("src-resolve", "keyref @refer %s is in a namespace this schema does not import", ic.refer)
				}
			}
		}
		sel := firstXSChild(ch, "selector")
		if sel == nil {
			return nil, invalidf("", "identity constraint without a selector")
		}
		sx, _ := sel.AttrLocal("xpath")
		if err := validateIdentityXPath(sx, false, sel); err != nil {
			return nil, err
		}
		sp, err := xpath.Parse(sx)
		if err != nil {
			return nil, ErrUnsupported // a selector our XPath parser can't render
		}
		ic.selector = sp
		ic.selNS = c.resolveXPathDefaultNS(sel)
		for _, fch := range ch.Children {
			if !isXS(fch, "field") {
				continue
			}
			fx, _ := fch.AttrLocal("xpath")
			if err := validateIdentityXPath(fx, true, fch); err != nil {
				return nil, err
			}
			fp, err := xpath.Parse(fx)
			if err != nil {
				return nil, ErrUnsupported
			}
			ic.fields = append(ic.fields, fp)
			ic.fieldRaw = append(ic.fieldRaw, xmltree.TrimSpace(fx))
			ic.fieldSrc = append(ic.fieldSrc, fx)
			ic.fieldNS = append(ic.fieldNS, c.resolveXPathDefaultNS(fch))
		}
		if len(ic.fields) == 0 {
			return nil, invalidf("", "identity constraint without a field")
		}
		out = append(out, ic)
		c.allICs = append(c.allICs, ic)
	}
	return out, nil
}

// checkKeyrefs cross-checks the identity constraints of the whole schema: names
// are unique, a keyref's @refer names a key or unique, and it carries exactly as
// many fields as the constraint it refers to.
func (c *compiler) checkKeyrefs() error {
	byName := map[xname]*identityConstraint{}
	for _, ic := range c.allICs {
		if prev, dup := byName[ic.name]; dup && prev != ic {
			return invalidf("c-props-correct.1", "duplicate identity constraint %s", ic.name)
		}
		byName[ic.name] = ic
	}
	// Resolve 1.1 @ref uses: the referenced definition (same kind) is copied
	// into the placeholder, so the SAME constraint is enforced independently
	// at every element it is attached to (id040.n01 vs .n02).
	for _, ic := range c.icRefs {
		if !ic.refPending {
			continue
		}
		ref, ok := byName[ic.refName]
		if !ok {
			return invalidf("src-resolve", "identity constraint %s does not resolve", ic.refName)
		}
		if ref.kind != ic.kind {
			return invalidf("c-props-correct", "xs:%s @ref must name a %s (got %s)", ic.kind, ic.kind, ref.kind)
		}
		*ic = *ref
	}
	for _, ic := range c.allICs {
		if ic.kind != "keyref" || ic.refer.zero() {
			continue
		}
		ref, ok := byName[ic.refer]
		if !ok || ref.kind == "keyref" {
			return invalidf("c-props-correct.2", "keyref %s refers to %s, which is not a key or unique", ic.name, ic.refer)
		}
		if len(ref.fields) != len(ic.fields) {
			return invalidf("c-props-correct.2", "keyref %s has %d fields but %s has %d", ic.name, len(ic.fields), ic.refer, len(ref.fields))
		}
	}
	return nil
}

// --- evaluation -------------------------------------------------------------

// keyTable is the set of key tuples gathered for one key/unique constraint at one
// scope element.
type keyTable struct {
	tuples map[string]bool
	// arena holds the bytes of the keys of tuples: a key is a piece of one
	// of the chunks appended here (intern), not a string of its own, so a
	// table of many tuples costs a few allocations instead of one per
	// tuple. A chunk is only ever appended to beyond the pieces handed
	// out, and a full one is left to the strings that point into it.
	arena []byte
	room  int
}

// keyArenaChunk is the size of an arena chunk; a tuple longer than that
// gets a chunk of its own size, and a table of few targets (room) a chunk
// for as many tuples as the first.
const keyArenaChunk = 4096

// intern returns tuple as a string kept in the table's arena.
func (t *keyTable) intern(tuple []byte) string {
	n := len(tuple)
	if n == 0 {
		return ""
	}
	if cap(t.arena)-len(t.arena) < n {
		size := keyArenaChunk
		if t.room > 0 {
			size = min(size, t.room*(n+2))
			t.room = 0
		}
		t.arena = make([]byte, 0, max(size, n))
	}
	off := len(t.arena)
	t.arena = append(t.arena, tuple...)
	return unsafe.String(&t.arena[off], n)
}

type xsdNS map[string]string

func (m xsdNS) ResolveNS(prefix string) (string, bool) { u, ok := m[prefix]; return u, ok }

// validateIdentityXPath checks a selector (isField=false) or field (isField=true)
// against the restricted XPath subset of XSD identity constraints (Part 1 §3.11.6):
// a '|'-separated set of paths, each an optional leading './/' then '/'-separated
// steps ('.' | NameTest), with '@'NameTest permitted only as a field's last step.
// Absolute paths, embedded '//', chained './/', and undefined prefixes are invalid.
func validateIdentityXPath(expr string, isField bool, node *xmltree.Node) error {
	// A QName admits no internal whitespace: a single ':' (not the '::' axis
	// separator) directly adjacent to whitespace splits a QName across tokens,
	// which the grammar has no production for ("xpns: *", idJ016). Checked on
	// the raw text, because the collapse below repairs exactly this.
	for i := 0; i < len(expr); i++ {
		if expr[i] != ':' {
			continue
		}
		if (i > 0 && expr[i-1] == ':') || (i+1 < len(expr) && expr[i+1] == ':') {
			continue // '::' axis separator
		}
		if (i > 0 && isXPWS(expr[i-1])) || (i+1 < len(expr) && isXPWS(expr[i+1])) {
			return invalidf("", "invalid xpath %q: whitespace inside a QName", expr)
		}
	}
	// No token in this grammar contains internal whitespace, so collapsing all
	// whitespace lets the structural checks ignore inter-token spacing.
	expr = strings.Join(xmlFields(expr), "")
	for _, path := range strings.Split(expr, "|") {
		if !validIdentityPath(path, isField, node) {
			kind := "selector"
			if isField {
				kind = "field"
			}
			return invalidf("", "invalid %s xpath %q", kind, expr)
		}
	}
	return nil
}

func isXPWS(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

func validIdentityPath(p string, isField bool, node *xmltree.Node) bool {
	if p == "" {
		return false
	}
	p = strings.TrimPrefix(p, ".//")
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "//") {
		return false // absolute, empty, or a second descendant operator
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		if !validIdentityStep(xmltree.TrimSpace(s), isField, i == len(segs)-1, node) {
			return false
		}
	}
	return true
}

// validIdentityStep validates one step: '.', a NameTest (optionally with a
// 'child::' axis), or — only as a field's final step — an attribute step
// ('@NameTest' or 'attribute::NameTest'). Whitespace around '::' is tolerated.
func validIdentityStep(s string, isField, last bool, node *xmltree.Node) bool {
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, "@") {
		return isField && last && validIdentityNameTest(xmltree.TrimSpace(s[1:]), node)
	}
	if idx := strings.Index(s, "::"); idx >= 0 {
		axis := xmltree.TrimSpace(s[:idx])
		rest := xmltree.TrimSpace(s[idx+2:])
		switch axis {
		case "child":
			return validIdentityNameTest(rest, node)
		case "attribute":
			return isField && last && validIdentityNameTest(rest, node)
		}
		return false
	}
	if s == "." {
		return true
	}
	return validIdentityNameTest(s, node)
}

func validIdentityNameTest(s string, node *xmltree.Node) bool {
	if s == "*" {
		return true
	}
	if strings.ContainsAny(s, " \t\r\n") {
		return false // whitespace inside a name test ("xpns: *", idJ016)
	}
	if i := strings.IndexByte(s, ':'); i >= 0 {
		prefix, local := s[:i], s[i+1:]
		if !reNCName.MatchString(prefix) {
			return false
		}
		if _, ok := node.LookupPrefix(prefix); !ok {
			return false // undefined namespace prefix
		}
		return local == "*" || reNCName.MatchString(local)
	}
	return reNCName.MatchString(s)
}

// evalNodes evaluates a selector or field path p of ic from node, returning
// the nodes it selects. The result is READ-ONLY for every caller: it may be
// the evaluator's own node set, which can alias a node's children or
// attributes (see xpath's axisNodes).
//
// The nodes of a field are read before the next evaluation: field says so, and
// they are then found in the scratch space's own array.
func (s *Schema) evalNodes(ic *identityConstraint, p *xpath.Parsed, node *xmltree.Node, defNS string, field bool) ([]*xmltree.Node, error) {
	// One context serves every evaluation of a call, until a function item
	// captures it (xpath.Context.Captured); a Schema not copied for a call
	// has no scratch space and allocates one.
	var ctx *xpath.Context
	if sc := s.scratchSpace(); sc != nil {
		ctx = sc.icCtx
		if ctx == nil || ctx.Captured() {
			ctx = &xpath.Context{}
			sc.icCtx = ctx
		}
	} else {
		ctx = &xpath.Context{}
	}
	*ctx = xpath.Context{
		Node: node, Pos: 1, Size: 1,
		NS:            xsdNS(ic.ns),
		DefaultElemNS: defNS,
		ArgStack:      s.argStack(),
	}
	// A path's node set is taken unboxed (EvalNodes): Eval would box it
	// into an interface value, one allocation per field of every target.
	var ns xpath.NodeSet
	var obj xpath.Object
	var isNodes bool
	var err error
	if sc := s.scratchSpace(); field && sc != nil {
		if sc.field == nil {
			sc.field = make(xpath.NodeSet, 0, 4)
		}
		var inBuf bool
		if ns, obj, isNodes, inBuf, err = p.EvalNodesInto(ctx, sc.field[:0]); inBuf {
			sc.field = ns
		}
	} else {
		ns, obj, isNodes, err = p.EvalNodes(ctx)
	}
	if err != nil {
		return nil, err
	}
	if !isNodes {
		ns, isNodes = obj.(xpath.NodeSet)
	}
	if isNodes {
		// The usual result of a selector or field path, taken as it is:
		// Items would copy it into a []Item first. A carrier node unwraps to
		// the item it stands for, exactly as Items does, and only a node
		// counts; a set without carriers — the rule — is returned as it is.
		carriers := false
		for _, n := range ns {
			if n != nil && n.RealItem() != nil {
				carriers = true
				break
			}
		}
		if !carriers {
			return []*xmltree.Node(ns), nil
		}
		nodes := make([]*xmltree.Node, 0, len(ns))
		for _, n := range ns {
			if n != nil && n.RealItem() != nil {
				if nd, ok := n.RealItem().(*xmltree.Node); ok {
					nodes = append(nodes, nd)
				}
				continue
			}
			nodes = append(nodes, n)
		}
		return nodes, nil
	}
	var nodes []*xmltree.Node
	for _, it := range xpath.Items(obj) {
		if n, ok := it.(*xmltree.Node); ok {
			nodes = append(nodes, n)
		}
	}
	return nodes, nil
}

const tupleSep = "\x00"

// tupleState says what became of a target node's key-sequence.
type tupleState uint8

const (
	// tupleMissing: a field gives no value, so the target is not in the
	// qualified node set.
	tupleMissing tupleState = iota
	// tupleComplete: every field has a value.
	tupleComplete
	// tupleNilled (XSD 1.0 only): every field selects a node, so the target IS
	// in the qualified node set, but a selected element is nilled. Its [schema
	// normalized value] is absent, which equals no value, nor another absent
	// one. That is an inference: the text does not say how an absent value
	// compares, and no case of the W3C suite decides it. It matters for a
	// keyref, which clause 4.3 then rejects.
	tupleNilled
)

// tupleFor evaluates the fields against a target node, returning the serialized
// key tuple, which is meaningful only when the state is tupleComplete.
//
// A field that selects a nilled element has no value in either version, but the
// qualified node set is defined differently (Part 1 §3.11.4 clause 4): in XSD 1.1
// by the length of the key-sequence, which the nilled element shortens
// (tupleMissing); in 1.0 by each field selecting one node of simple type
// (tupleNilled).
//
// The tuple is built in the call's scratch buffer, which the next call
// overwrites: the caller looks it up or copies it (keyTable.intern) before
// evaluating another, and builds no string for it.
func (s *Schema) tupleFor(ic *identityConstraint, target *xmltree.Node) ([]byte, tupleState, error) {
	var buf []byte
	sc := s.scratchSpace()
	if sc != nil {
		buf = sc.tuple[:0]
	}
	state := tupleComplete
	var nillable *xmltree.Node // a key's first field on a nillable element
	for fi, f := range ic.fields {
		if fi > 0 {
			buf = append(buf, tupleSep...)
		}
		nodes, err := s.evalNodes(ic, f, target, ic.fieldNS[fi], true)
		if err != nil {
			return nil, tupleMissing, ErrUnsupported
		}
		if len(nodes) == 0 {
			// An absent attribute with a default/fixed value still contributes
			// to a KEY/UNIQUE key-sequence (idF016/017, idG011/012, idZ011_a) —
			// but a keyref must not resolve through a supplied default
			// (idH015/016, idK004: the M24 revert's counter-tests).
			if ic.kind != "keyref" && fi < len(ic.fieldRaw) {
				if v, st, ok := s.absentAttrDefault(ic.fieldRaw[fi], target); ok {
					// The supplied value must take the SAME canonical key form
					// as an explicit one (appendFieldKey), or "test" and the
					// defaulted "test" would never collide.
					if st != nil && st.variety == vAtomic {
						if out, cok := appendCanonAtomic(buf, st, target, applyWhiteSpace(st.effectiveWhiteSpace(), v)); cok {
							buf = out
							continue
						}
					}
					buf = append(buf, v...)
					continue
				}
			}
			return nil, tupleMissing, s.checkFieldNodes(ic, target, fi+1)
		}
		if len(nodes) > 1 {
			return nil, tupleMissing, invalidf("cvc-identity-constraint.3", "field selects more than one node")
		}
		st, err := s.fieldKeyType(nodes[0])
		if err != nil {
			return nil, tupleMissing, err
		}
		if s.fieldNilled(nodes[0]) {
			// The remaining fields are still evaluated: clause 3 holds for
			// each of them, and one that selects nothing decides in 1.0.
			state = tupleNilled
			continue
		}
		if ic.kind == "key" && nillable == nil && s.fieldOnNillable(nodes[0]) {
			nillable = nodes[0]
		}
		if v, scope, ok := s.defaultedContent(nodes[0], st); ok {
			buf = s.appendFieldKey(buf, scope, st, v)
			continue
		}
		buf = s.appendFieldKey(buf, nodes[0], st, nodeStringValue(nodes[0]))
	}
	if sc != nil {
		sc.tuple = buf
	}
	if state == tupleNilled && s.version == Version11 {
		state = tupleMissing
	}
	// Reported only for a complete tuple: the clause is about the members of
	// the qualified node set, and a target with a field missing is none
	// (4.2.1 is what it violates).
	if nillable != nil && state == tupleComplete {
		return nil, tupleMissing, invalidf("cvc-identity-constraint.4.2.3", "key %s: a field selects element %s, which is declared nillable", ic.name, nameOf(nillable))
	}
	return buf, state, nil
}

// checkFieldNodes applies clause 3 to the fields from number from on, which are
// not needed for a key any more: each still selects at most one node, of simple
// type. What breaks the clause is an element (fieldKeyType), so a field that can
// only select an attribute of the target is left out.
func (s *Schema) checkFieldNodes(ic *identityConstraint, target *xmltree.Node, from int) error {
	for fi := from; fi < len(ic.fields); fi++ {
		if fi < len(ic.fieldRaw) && strings.HasPrefix(ic.fieldRaw[fi], "@") && !strings.ContainsAny(ic.fieldRaw[fi], "|*") {
			continue
		}
		nodes, err := s.evalNodes(ic, ic.fields[fi], target, ic.fieldNS[fi], true)
		if err != nil {
			return ErrUnsupported
		}
		if len(nodes) > 1 {
			return invalidf("cvc-identity-constraint.3", "field selects more than one node")
		}
		if len(nodes) == 1 {
			if _, err := s.fieldKeyType(nodes[0]); err != nil {
				return err
			}
		}
	}
	return nil
}

// fieldNilled reports whether a field's node is a nilled element: xsi:nil is
// true and the governing declaration is nillable (cvc-elt.3.2).
func (s *Schema) fieldNilled(n *xmltree.Node) bool {
	if s.noXSI || n.Kind != xmltree.KindElement || !isNilled(n) {
		return false
	}
	decl := s.elementDeclOf(n)
	return decl != nil && decl.nillable
}

// absentAttrDefault resolves a field of the simple form "@name" against the
// target element's declared type: an absent attribute whose use carries a
// default or fixed value contributes that value to the key sequence.
func (s *Schema) absentAttrDefault(raw string, target *xmltree.Node) (string, *SimpleType, bool) {
	if !strings.HasPrefix(raw, "@") {
		return "", nil, false
	}
	name := xmltree.TrimSpace(raw[1:])
	if name == "" || strings.ContainsAny(name, "/|[]:*") {
		return "", nil, false // only the plain unprefixed @NCName form
	}
	typ := s.elementTypeOf(target)
	ct, ok := typ.(*ComplexType)
	if !ok {
		return "", nil, false
	}
	uses, _ := s.effectiveAttrs(ct)
	for _, u := range uses {
		if u.decl.name.Local != name || u.decl.name.Space != "" {
			continue
		}
		switch {
		case u.hasDefault:
			return u.def, u.decl.typ, true
		case u.hasFixed:
			return u.fixed, u.decl.typ, true
		}
	}
	return "", nil, false
}

// fieldKeyType enforces cvc-identity-constraint.3 — a field must select a
// node with a SIMPLE type: a simple-typed element, an element whose complex
// type has simple content, or a declared attribute; an untyped (anyType)
// element, an element-only/mixed complex type, or an attribute known only
// through a skip wildcard has no key value (idF018, idG006, idK012, idZ015)
// — and returns the simple type the field's value is compared in (see
// appendFieldKey), nil when it cannot be determined: an undeclared element,
// an attribute matched by a wildcard. Key comparison happens in the type's
// VALUE space, so the type has to be known even when the instance carries
// no xsi:type: a field on two xs:decimal elements must see "1.0" and "1.00"
// as the same key. The type is found by walking from the document element
// down to the node (elementTypeOf), rather than being recorded during
// validation — identity constraints are evaluated at a scope element
// before its subtree has been walked, so nothing is recorded yet.
func (s *Schema) fieldKeyType(n *xmltree.Node) (*SimpleType, error) {
	owner, attr := n, (*xmltree.Node)(nil)
	if n.Kind == xmltree.KindAttribute {
		owner, attr = n.Parent, n
	}
	if owner == nil || owner.Kind != xmltree.KindElement {
		return nil, nil
	}
	typ := s.elementTypeOf(owner)
	if attr != nil {
		ct, ok := typ.(*ComplexType)
		if !ok {
			return nil, nil // conservative: owner's type unknown or simple
		}
		an := nameOf(attr)
		uses, _ := s.effectiveAttrs(ct)
		for _, u := range uses {
			if u.decl.name == an {
				return u.decl.typ, nil // declared attribute — always simple-typed
			}
		}
		if _, ok := s.attributes[an]; ok {
			return nil, nil // matched via a wildcard, assessed against its global decl
		}
		if an.Space == xsiNS || an.Space == xmlNS {
			return nil, nil
		}
		return nil, invalidf("cvc-identity-constraint.3", "field selects attribute %s, which has no declaration", an)
	}
	switch t := typ.(type) {
	case nil:
		return nil, nil // undeclared element: no verdict, stay conservative
	case *SimpleType:
		return t, nil
	case *ComplexType:
		if st := simpleContentType(t); st != nil {
			return st, nil
		}
		return nil, invalidf("cvc-identity-constraint.3", "field selects element %s, whose type has no simple content", nameOf(owner))
	}
	return nil, nil
}

// defaultedContent returns the default or fixed value that the element n, of
// simple type (or simple content type) st, takes for its key, and the node
// whose in-scope namespaces a QName in it is read with. A key-sequence holds
// the field's [schema actual value] (XSD 1.1 Part 1 §3.11.4; 1.0: the values
// of its [schema normalized value]), "default or fixed value constraints may
// play a part in key sequences", and that is the declaration's value for an
// element with "neither element nor character [children]" that is not nilled
// (cvc-elt.5.1). White space is character content: the element keeps it as
// its value. Unlike an absent attribute's default (tupleFor), this one counts
// for a keyref too: the field did select a node, so the target is in the
// qualified node set, and the definition of its value makes no difference
// between the three categories.
func (s *Schema) defaultedContent(n *xmltree.Node, st *SimpleType) (string, *xmltree.Node, bool) {
	if n.Kind != xmltree.KindElement || st == nil || elementHasContent(n) || isNilled(n) {
		return "", nil, false
	}
	decl := s.elementDeclOf(n)
	switch {
	case decl == nil:
		return "", nil, false
	case decl.hasFixed:
		return decl.fixed, decl.vcScope, true
	case decl.hasDefault:
		return decl.def, decl.vcScope, true
	}
	return "", nil, false
}

// appendFieldKey appends the comparison key for one identity-constraint field
// value v, of simple type st (fieldKeyType); node gives the namespaces a QName
// in it is resolved with. Values are compared in their
// type's VALUE space, so the value is canonicalised and prefixed with the
// type: boolean "1" and decimal "1" are distinct keys, while decimal "1.0"
// and "1.00" are the same one. Without a determinable type (st nil) it
// falls back to the collapsed lexical string.
func (s *Schema) appendFieldKey(dst []byte, node *xmltree.Node, st *SimpleType, v string) []byte {
	if st == nil {
		return append(dst, applyWhiteSpace("collapse", v)...)
	}
	// The comparison value is the field's value AFTER the type's own whiteSpace
	// processing — xs:string preserves, so "  test  " and " test " are distinct
	// keys (idK003).
	raw := applyWhiteSpace(st.effectiveWhiteSpace(), v)
	switch st.variety {
	case vAtomic:
		if out, ok := appendCanonAtomic(dst, st, node, raw); ok {
			return out
		}
	case vList:
		// A list's key is its items' canonical forms joined — which makes a
		// singleton list equal to the same value held atomically, as XSD requires.
		if st.item == nil || st.item.variety != vAtomic {
			break
		}
		prim := xsdPrimitiveOf(st.item.resolvePrim())
		mark := len(dst)
		dst = append(append(dst, atomName(prim)...), ':')
		for i, it := range xmlFields(raw) {
			if i > 0 {
				dst = append(dst, ' ')
			}
			var ok bool
			if dst, ok = appendCanonLexical(dst, prim, node, it); !ok {
				return append(dst[:mark], raw...)
			}
		}
		return dst
	}
	return append(dst, raw...)
}

// xsdPrimitiveOf maps a built-in type to the XSD primitive at the root of its
// branch. Identity constraints compare values, and a value lives in its
// PRIMITIVE's value space: xs:decimal 1 and xs:unsignedByte 1 are the same key,
// as are xs:string "x" and xs:token "x".
func xsdPrimitiveOf(t xpath.AtomType) xpath.AtomType {
	switch t {
	case xpath.XSinteger, xpath.XSnonNegativeInteger, xpath.XSpositiveInteger,
		xpath.XSnonPositiveInteger, xpath.XSnegativeInteger, xpath.XSlong,
		xpath.XSint, xpath.XSshort, xpath.XSbyte, xpath.XSunsignedLong,
		xpath.XSunsignedInt, xpath.XSunsignedShort, xpath.XSunsignedByte:
		return xpath.XSdecimal
	case xpath.XSnormalizedString, xpath.XStoken, xpath.XSlanguage, xpath.XSname,
		xpath.XSncname, xpath.XSid, xpath.XSidref, xpath.XSentity, xpath.XSnmtoken:
		return xpath.XSstring
	case xpath.XSdateTimeStamp:
		return xpath.XSdateTime
	}
	return t
}

// appendCanonAtomic appends one atomic value in its type's value space,
// prefixed with the type so values of different types cannot collide.
func appendCanonAtomic(dst []byte, st *SimpleType, node *xmltree.Node, raw string) ([]byte, bool) {
	prim := xsdPrimitiveOf(st.resolvePrim())
	mark := len(dst)
	dst = append(append(dst, atomName(prim)...), ':')
	out, ok := appendCanonLexical(dst, prim, node, raw)
	if !ok {
		return dst[:mark], false
	}
	return out, true
}

// appendCanonLexical appends the value-space rendering of raw as prim (the
// part of appendCanonAtomic after the type prefix).
func appendCanonLexical(dst []byte, prim xpath.AtomType, node *xmltree.Node, raw string) ([]byte, bool) {
	switch prim {
	case xpath.XSqname, xpath.XSnotation:
		// QName values are equal when their namespace and local part match; the
		// prefix carries no identity of its own.
		return append(dst, resolveQName(node, raw).String()...), true
	case xpath.XSstring:
		// A string's lexical form is its value: the cast below would hand it
		// back unchanged.
		return append(dst, raw...), true
	case xpath.XStime:
		// §3.3.8: the time value space maps 24:00:00 to 00:00:00 of the SAME
		// (arbitrary) reference date — normalize before casting so the dummy
		// date does not roll over (zone206.v02 vs .n02: 02:00+14:00 anchors a
		// day earlier than 12:00Z and must stay UNEQUAL).
		if t := xmltree.TrimSpace(raw); strings.HasPrefix(t, "24:") {
			raw = "00:" + t[3:]
		}
	}
	// The common forms of a decimal and of a date, without a value being made:
	// what is written is what comes below (TestCanonLexicalShortForms).
	if prim == xpath.XSdecimal {
		if m, scale, ok := shortDecimal(raw); ok {
			return appendDecimal(dst, m, scale), true
		}
	} else if plainDate(raw, prim) {
		if n := len(raw) - 1; raw[n] == 'Z' {
			return append(append(dst, "Z:"...), raw[:n]...), true
		}
		return append(append(dst, "-:"...), raw...), true
	}
	a, err := xpath.CastTo(xpath.NewString(raw), prim)
	if err != nil {
		return dst, false
	}
	if dateTimePrim(prim) {
		// Key identity is on the TIMELINE for timezoned values (02:00:00-05:00
		// equals 07:00:00Z — zone206); values without a timezone live in their
		// own partition and never collide with timezoned ones.
		if tm, hasTZ := a.TimeValue(); hasTZ {
			return tm.UTC().AppendFormat(append(dst, "Z:"...), "2006-01-02T15:04:05.999999999"), true
		}
		return append(append(dst, "-:"...), a.Lexical()...), true
	}
	return append(dst, a.Lexical()...), true
}

// buildKeyTable evaluates a key/unique constraint at scope element el, checking
// uniqueness (and, for key, that every selected target has all fields, none of
// them an element declared nillable: tupleFor).
func (s *Schema) buildKeyTable(ic *identityConstraint, el *xmltree.Node) (*keyTable, error) {
	targets, err := s.evalNodes(ic, ic.selector, el, ic.selNS, false)
	if err != nil {
		return nil, ErrUnsupported
	}
	targets = s.icFilter(targets)
	// Sized for one tuple per target, what a key has and a unique usually
	// has: the map then grows no further, instead of through every size
	// on the way.
	tbl := &keyTable{tuples: make(map[string]bool, len(targets)), room: len(targets)}
	for _, t := range targets {
		tuple, state, err := s.tupleFor(ic, t)
		if err != nil {
			return nil, err
		}
		if state != tupleComplete {
			if ic.kind == "key" {
				if state == tupleNilled {
					return nil, invalidf("cvc-identity-constraint.4.2.3", "key %s: a field selects a nilled element", ic.name)
				}
				return nil, invalidf("cvc-identity-constraint.4.2.1", "key %s: a field is missing or nilled", ic.name)
			}
			continue // unique: a tuple without all its values equals no other
		}
		if tbl.tuples[string(tuple)] { // a lookup: no string is built
			return nil, invalidf("cvc-identity-constraint.4.1", "duplicate key/unique value for %s", ic.name)
		}
		tbl.tuples[tbl.intern(tuple)] = true
	}
	return tbl, nil
}

// checkKeyref verifies that each complete keyref tuple exists in the referenced
// key/unique table.
func (s *Schema) checkKeyref(ic *identityConstraint, el *xmltree.Node, scopes map[xname]*keyTable) error {
	ref := scopes[ic.refer]
	targets, err := s.evalNodes(ic, ic.selector, el, ic.selNS, false)
	if err != nil {
		return ErrUnsupported
	}
	targets = s.icFilter(targets)
	for _, t := range targets {
		tuple, state, err := s.tupleFor(ic, t)
		if err != nil {
			return err
		}
		if state == tupleMissing {
			continue
		}
		// A nilled field (1.0) leaves the target in the qualified node set
		// with a key-sequence that no entry of the table equals.
		if state == tupleNilled || ref == nil || !ref.tuples[string(tuple)] {
			return invalidf("cvc-identity-constraint.4.3", "keyref %s has no matching key", ic.name)
		}
	}
	return nil
}

func nodeStringValue(n *xmltree.Node) string {
	if n.Kind == xmltree.KindAttribute {
		return n.Value
	}
	switch len(n.Children) {
	case 0:
		return ""
	case 1:
		if c := n.Children[0]; c.Kind == xmltree.KindText {
			return c.Value // the common leaf element: no copy needed
		}
	}
	var b strings.Builder
	var walk func(*xmltree.Node)
	walk = func(x *xmltree.Node) {
		if x.Kind == xmltree.KindText {
			b.WriteString(x.Value)
		}
		for _, ch := range x.Children {
			walk(ch)
		}
	}
	walk(n)
	return b.String()
}

// elementTypeOf resolves the type governing an element node, walking the
// ancestor chain down from the document element. Results are memoised on
// the per-call Schema copy (typeCache).
func (s *Schema) elementTypeOf(el *xmltree.Node) Type {
	// The two elements resolved last first (see Schema.typeMemo); a hit
	// moves to the front, so the parent every sibling asks for stays.
	if m := &s.typeMemo; el == m[0].el {
		return m[0].t
	} else if el == m[1].el {
		m[0], m[1] = m[1], m[0]
		return m[0].t
	}
	// Only an element with element children is ever recorded (below), so a
	// leaf — a simple-typed field, mostly — is not looked for.
	cached := hasElementChild(el)
	if cached || s.version == Version11 {
		if t, ok := s.typeCache[el]; ok {
			s.typeMemo[1] = s.typeMemo[0]
			s.typeMemo[0] = typeMemoEntry{el, t}
			return t
		}
	}
	var typ Type
	decl, _ := s.declByName(el)
	if decl != nil {
		typ = decl.typ
	}
	if q, ok := el.Attr(xsiNS, "type"); ok {
		// An xsi:type on the instance overrides the declared type and the
		// type alternatives …
		if t, err := s.resolveInstanceType(el, q); err == nil {
			typ = t
		}
	} else if decl != nil && len(decl.alternatives) > 0 {
		// … of which one may select another than the declared type: the
		// "selected type definition" governs (Structures 1.1 §3.3.4.4).
		if alt, err := s.selectAlternativeType(decl, el); err == nil && alt != nil {
			typ = alt
		}
		cached = true // the tests are not evaluated again
	}
	// Memoised for the elements a later lookup may walk through — those
	// with element children. A leaf (a simple-typed field of a key, mostly)
	// is asked for once or twice; recording it would cost a map entry per
	// leaf of the instance for a lookup its parent's entry answers anyway.
	if s.typeCache != nil && cached {
		s.typeCache[el] = typ
	}
	s.typeMemo[1] = s.typeMemo[0]
	s.typeMemo[0] = typeMemoEntry{el, typ}
	return typ
}

// declByName finds the declaration of an element node by its name in the
// content model of its parent's type (elementTypeOf), whose child model is
// returned with a declaration found there.
func (s *Schema) declByName(el *xmltree.Node) (*ElementDecl, *childModel) {
	nn := nameOf(el)
	if parent := el.Parent; parent != nil && parent.Kind == xmltree.KindElement {
		if pt, ok := s.elementTypeOf(parent).(*ComplexType); ok {
			cm := s.childModelOf(pt)
			if decl, ok := cm.declAgain(nn); ok {
				return decl, cm
			}
		}
	}
	// The document element, a substitution-group member, or a child admitted
	// by a lax wildcard (whose own global declaration governs, as in
	// validateChildren) — and the same fallback keeps the walk going when an
	// ancestor is itself unresolvable.
	return s.elements[nn], nil
}

// elementDeclOf resolves the declaration of an element node before its
// parent's content has been validated. Particles of one name in a content
// model share their type (cos-element-consistent), which is all elementTypeOf
// needs, but not {nillable} or their value constraints: where the model has several
// declarations of a name, the one el matched is found by its position.
func (s *Schema) elementDeclOf(el *xmltree.Node) *ElementDecl {
	decl, cm := s.declByName(el)
	if cm == nil || !cm.split[decl.name] {
		return decl
	}
	if d := s.matchedDecls(el.Parent, cm)[el]; d != nil {
		return d
	}
	return decl
}

// matchedDecls maps the children of parent, whose child model is cm, to the
// declarations governing them, as validateChildrenRec will find them
// (attributeDecls); a child whose particle cannot be told is left out, and the
// caller takes the declaration found by name. The last parent's map is kept
// for its other children.
func (s *Schema) matchedDecls(parent *xmltree.Node, cm *childModel) map[*xmltree.Node]*ElementDecl {
	sc := s.scratchSpace()
	if sc != nil && sc.posParent == parent {
		return sc.posDecls
	}
	kids := childElements(parent)
	decls := make([]*ElementDecl, len(kids))
	if cm.oc == nil && s.particleDeterministic(cm.p) {
		r := &bigRun{s: s, kids: kids, decls: decls}
		if pos, ok := r.particle(cm.p, 0); !ok || pos != len(kids) {
			clear(decls)
		}
	}
	s.attributeDecls(cm, kids, decls)
	out := make(map[*xmltree.Node]*ElementDecl, len(kids))
	for i, d := range decls {
		if d != nil {
			out[kids[i]] = d
		}
	}
	if sc != nil {
		sc.posParent, sc.posDecls = parent, out
	}
	return out
}

// fieldOnNillable reports whether a key's field node is an element assessed
// against a nillable declaration, which cvc-identity-constraint.4.2.3
// forbids whether or not the element is nilled. Key tables are built before
// the subtree is validated, so the declaration comes from elementDeclOf; where
// it is open which one governs, the answer is yes only if every candidate is
// nillable — a valid document must not be rejected on a guess.
func (s *Schema) fieldOnNillable(n *xmltree.Node) bool {
	if n.Kind != xmltree.KindElement {
		return false
	}
	decl := s.elementDeclOf(n)
	if decl == nil || !decl.nillable || !s.icNodeVisible(n) {
		return false // the last: not assessed at all, inside a skip wildcard
	}
	parent := n.Parent
	if parent == nil || parent.Kind != xmltree.KindElement {
		return true
	}
	if pt, ok := s.elementTypeOf(parent).(*ComplexType); ok {
		nn := nameOf(n)
		cm := s.childModelOf(pt)
		if _, declared := cm.declAgain(nn); declared {
			// Particles of one name need the same type, not the same
			// {nillable} (cos-element-consistent): the child's position
			// decides (elementDeclOf), unless its particle cannot be told.
			if cm.split[nn] && s.matchedDecls(parent, cm)[n] == nil && !allNillable(cm.p, nn) {
				return false
			}
			// A wildcard of the model may be what admits this child.
			if matchesAnyWildcard(cm.skipWc, nn) {
				return false
			}
			if matchesAnyWildcard(cm.laxWc, nn) || matchesAnyWildcard(cm.strictWc, nn) {
				if g := s.elements[nn]; g == nil || !g.nillable {
					return false
				}
			}
		}
	}
	return true
}

// allNillable reports whether every element particle named nn under p is
// declared nillable.
func allNillable(p *particle, nn xname) bool {
	if p == nil {
		return true
	}
	switch t := p.term.(type) {
	case *ElementDecl:
		return t.name != nn || t.nillable
	case *modelGroup:
		for _, sub := range t.particles {
			if !allNillable(sub, nn) {
				return false
			}
		}
	}
	return true
}

func hasElementChild(el *xmltree.Node) bool {
	for _, c := range el.Children {
		if c.Kind == xmltree.KindElement {
			return true
		}
	}
	return false
}

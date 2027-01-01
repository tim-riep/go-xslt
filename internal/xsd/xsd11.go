package xsd

import (
	"maps"
	"slices"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// XSD 1.1: assertions (xs:assert) and conditional type assignment
// (xs:alternative). Both compile an XPath test with the engine and evaluate it
// against the element being validated. They are enforced only in 1.1 mode.

// parseAsserts reads the xs:assert children of node (a complexType body,
// extension, or restriction).
func (c *compiler) parseAsserts(node *xmltree.Node) ([]*assertion, error) {
	var out []*assertion
	for _, ch := range node.Children {
		if !isXS(ch, "assert") {
			continue
		}
		a, err := c.parseAssert(ch)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if len(out) > 0 {
		c.sch.hasAsserts = true // see Schema.hasAsserts
	}
	return out, nil
}

func (c *compiler) parseAssert(ch *xmltree.Node) (_ *assertion, err error) {
	defer locate(&err, ch)
	test, _ := ch.AttrLocal("test")
	p, err := parseSchemaXPath(test, ch, "value", c.resolveXPathDefaultNS(ch))
	if err != nil {
		// A STATIC XPath error in @test is a schema error (s3_12si04-06's
		// deliberately malformed expressions); no valid suite schema carries
		// XPath our parser cannot handle.
		return nil, invalidf("as-props-correct.2", "invalid XPath in @test: %v", err)
	}
	a := &assertion{test: p, ns: ch.InScopeNamespaces()}
	a.defaultNS = c.resolveXPathDefaultNS(ch)
	a.msgs = assertMessages(ch)
	return a, nil
}

// parseSchemaXPath parses the test of an assertion or a type alternative at
// node. It "does not produce any static error" (Structures §3.13.6.2, XPath
// Valid): the variables in scope are none but variable, the namespaces those of
// node, the types and functions those the language itself defines, not those of
// the schema.
func parseSchemaXPath(test string, node *xmltree.Node, variable, defaultNS string) (*xpath.Parsed, error) {
	var names xpath.NameUses
	p, err := xpath.ParseNames(test, nil, &names)
	if err != nil {
		return nil, err
	}
	for _, u := range names.List {
		if err := checkXPathName(u, node, variable, defaultNS); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// checkXPathName reports a name in a test that means nothing in the static
// context of XPath Valid (Structures 1.1 §3.13.6.2 clause 2.2, §3.13.6.1 clause
// 2.2 for the functions).
func checkXPathName(u xpath.NameUse, node *xmltree.Node, variable, defaultNS string) error {
	if u.Kind == xpath.UseVar {
		if u.Prefix != "" || u.Local != variable {
			return invalidf("XPST0008", "the variable $%s is not declared", u)
		}
		return nil
	}
	uri := ""
	switch {
	case strings.HasPrefix(u.Prefix, "Q{"):
		uri = u.Prefix[2 : len(u.Prefix)-1]
	case u.Prefix != "":
		var bound bool
		if uri, bound = node.LookupPrefix(u.Prefix); !bound {
			return invalidf("XPST0081", "the prefix %q has no namespace binding", u.Prefix)
		}
	case u.Kind == xpath.UseFunc:
		uri = fnNS
	default:
		uri = defaultNS
	}
	switch u.Kind {
	case xpath.UseType:
		if uri != xsNS {
			return invalidf("XPST0051", "there is no type %s", u)
		}
	case xpath.UseNodeType:
		return xpath.NodeTypeError(u, uri)
	case xpath.UseFunc:
		u.Rebind(uri)
		if _, known, arityOK := xpath.StandardFunction(uri, u.Local, u.Arity); !known {
			return invalidf("XPST0017", "there is no function %s()", u)
		} else if !arityOK {
			return invalidf("XPST0017", "%s() does not accept %d arguments", u, u.Arity)
		}
	}
	return nil
}

// resolveXPathDefaultNS resolves the effective xpathDefaultNamespace for an
// XPath-carrying schema element: the nearest xpathDefaultNamespace attribute on
// the element or an ancestor (xs:schema supplies a document-wide default) wins,
// and the three ## tokens expand per §3.13.2 — ##targetNamespace to the schema
// document's (possibly chameleon-adopted) target namespace, ##defaultNamespace
// to the default namespace in scope at the carrying element, ##local (and an
// absent attribute) to the absent namespace.
func (c *compiler) resolveXPathDefaultNS(node *xmltree.Node) string {
	var raw string
	var carrier *xmltree.Node
	for n := node; n != nil && n.Kind == xmltree.KindElement; n = n.Parent {
		if v, ok := n.AttrLocal("xpathDefaultNamespace"); ok {
			raw, carrier = v, n
			break
		}
		if isXS(n, "schema") {
			break
		}
	}
	if carrier == nil {
		return ""
	}
	switch xmltree.TrimSpace(raw) {
	case "##local":
		return ""
	case "##targetNamespace":
		return c.tns
	case "##defaultNamespace":
		ns, _ := carrier.LookupPrefix("")
		return ns
	default:
		return xmltree.TrimSpace(raw)
	}
}

// parseAlternatives reads the xs:alternative children of an element node.
func (c *compiler) parseAlternatives(node *xmltree.Node) ([]*typeAlternative, error) {
	var out []*typeAlternative
	var last *xmltree.Node
	for _, ch := range node.Children {
		if isXS(ch, "alternative") {
			last = ch
		}
	}
	for _, ch := range node.Children {
		if !isXS(ch, "alternative") {
			continue
		}
		// Only the LAST alternative (the default) may omit @test
		// (§3.3.3 element sanity, cta9001err).
		if _, hasTest := ch.AttrLocal("test"); !hasTest && ch != last {
			return nil, invalidf("src-element.5", "only the last xs:alternative may omit @test")
		}
		alt := &typeAlternative{ns: ch.InScopeNamespaces()}
		alt.defaultNS = c.resolveXPathDefaultNS(ch)
		if test, ok := ch.AttrLocal("test"); ok {
			p, err := parseSchemaXPath(test, ch, "", alt.defaultNS)
			if err != nil {
				return nil, invalidf("tac-props-correct.2", "invalid XPath in xs:alternative/@test: %v", err)
			}
			alt.test = p
			alt.rawTest = test
			alt.apart = looksAround(test)
		}
		if typeRef, ok := ch.AttrLocal("type"); ok {
			t, err := c.resolveType(ch, typeRef)
			if err != nil {
				return nil, err
			}
			alt.typ = t
		} else if inline := firstXSChild(ch, "complexType"); inline != nil {
			t := &ComplexType{}
			if err := c.parseComplexTypeInto(t, inline); err != nil {
				return nil, err
			}
			alt.typ = t
		} else if st := firstXSChild(ch, "simpleType"); st != nil {
			t := &SimpleType{}
			if err := c.parseSimpleTypeInto(t, st); err != nil {
				return nil, err
			}
			alt.typ = t
		}
		out = append(out, alt)
	}
	return out, nil
}

// inheritedAttrs collects the nearest-ancestor values of {inheritable}
// attributes not overridden on el itself (§3.3.4.3).
func (s *Schema) inheritedAttrs(el *xmltree.Node) []*xmltree.Node {
	if !s.hasInheritable {
		return nil
	}
	// §3.3.5.6: an attribute of an ancestor, "explicitly specified … or defaulted",
	// whose use is inheritable or that has no use but an inheritable declaration.
	var out []*xmltree.Node
	have := map[xname]bool{}
	for _, a := range el.Attrs {
		have[xname{a.Space(), a.Local()}] = true
	}
	for anc := el.Parent; anc != nil && anc.Kind == xmltree.KindElement; anc = anc.Parent {
		ct, ok := s.elementTypeOf(anc).(*ComplexType)
		if !ok {
			continue
		}
		uses, wc := s.effectiveAttrs(ct)
		for _, u := range uses {
			if !u.inheritable || u.prohibited || have[u.decl.name] {
				continue
			}
			var from *xmltree.Node
			for _, a := range anc.Attrs {
				if nameOf(a) == u.decl.name {
					from = a
					break
				}
			}
			if from == nil && (u.hasDefault || u.hasFixed) {
				from = xmltree.NewAttribute(xmltree.Name{Space: u.decl.name.Space, Local: u.decl.name.Local}, u.value())
				from.Parent = anc
			}
			if from != nil {
				out = append(out, from)
				have[u.decl.name] = true
			}
		}
		if wc == nil || wc.process == "skip" {
			continue
		}
		for _, a := range anc.Attrs {
			an := nameOf(a)
			if ad := s.attributes[an]; ad != nil && ad.inheritable && !have[an] && !usesName(uses, an) {
				out = append(out, a)
				have[an] = true
			}
		}
	}
	return out
}

// usesName reports whether an attribute use that is not prohibited has the name.
func usesName(uses []*attrUse, name xname) bool {
	for _, u := range uses {
		if !u.prohibited && u.decl.name == name {
			return true
		}
	}
	return false
}

// looksAround reports whether a test of an xs:alternative may see more than the
// attributes of its element and what they are: another axis or step, or a function
// not known to look at its arguments only.
func looksAround(test string) bool {
	var quote byte
	word := 0 // where the name before the byte looked at begins
	for i := 0; i < len(test); i++ {
		c := test[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
			word = i + 1
		case c == '"' || c == '\'':
			quote = c
		case c == '/' || c == '.' && i+1 < len(test) && test[i+1] == '.' || c == ':' && i+1 < len(test) && test[i+1] == ':':
			return true
		case c == '(':
			name := strings.TrimPrefix(xmltree.TrimSpace(test[word:i]), "fn:")
			if _, _, prefixed := strings.Cut(name, ":"); !prefixed && !argumentsOnly[name] {
				return true
			}
			word = i + 1
		case c == '-' || c == ':' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80:
		case xmltree.IsSpace(c):
			// (a space between a name and its parenthesis)
			if rest := xmltree.TrimSpace(test[i:]); rest == "" || rest[0] != '(' {
				word = i + 1
			}
		default:
			word = i + 1
		}
	}
	return false
}

// argumentsOnly holds the functions, and the words that stand before a
// parenthesis, that tell nothing of the tree around the context node.
var argumentsOnly = map[string]bool{"": true, "and": true, "or": true, "not": true, "eq": true, "ne": true, "lt": true, "le": true, "gt": true, "ge": true,
	"if": true, "then": true, "else": true, "in": true, "return": true, "satisfies": true, "div": true, "mod": true, "idiv": true, "to": true,
	"true": true, "false": true, "boolean": true, "string": true, "number": true, "data": true, "count": true, "exists": true, "empty": true, "position": true, "last": true,
	"concat": true, "contains": true, "starts-with": true, "ends-with": true, "matches": true, "substring": true, "substring-before": true, "substring-after": true,
	"string-length": true, "normalize-space": true, "upper-case": true, "lower-case": true, "translate": true, "tokenize": true, "abs": true, "sum": true, "min": true, "max": true}

// valueVar binds $value for simple-type assertion facets.
type valueVar struct {
	v xpath.Object
	// captured is set when a function item retained a context resolving
	// through this resolver (xpath.CaptureListener): the pair is then not
	// reused for the next element.
	captured bool
}

func (b *valueVar) ResolveVar(prefix, local string) (xpath.Object, bool) {
	if prefix == "" && local == "value" {
		return b.v, true
	}
	return nil, false
}

func (b *valueVar) ContextCaptured() { b.captured = true }

// noValue is the $value of an element-level assertion over complex content:
// the empty sequence (one shared boxed value, never appended to in place).
var noValue xpath.Object = xpath.Sequence{}

// typedSimpleValue casts an already-validated lexical to its primitive's
// typed atomic; on a cast the engine cannot do, the untyped reading stands in.
func typedSimpleValue(v string, prim xpath.AtomType) xpath.Object {
	if a, err := xpath.CastTo(xpath.NewString(v), prim); err == nil {
		return a
	}
	return xpath.NewUntyped(v)
}

// holds is the effective boolean value of a test, which is not met where the value
// has none (Structures 1.1 §3.13.4.1: a dynamic error).
func holds(v xpath.Object) bool {
	ok, err := xpath.EffectiveBoolErr(v)
	return ok && err == nil
}

// evalSimpleAssertions runs one restriction step's xs:assertion facets
// against the typed $value (§3.13.4.1 applied to datatypes): the focus is
// ABSENT — '.', position() and last() raise dynamic errors — and any dynamic
// error or non-true result makes the value invalid (assert-simple007-010).
func evalSimpleAssertions(asserts []*assertion, value xpath.Object) error {
	for _, a := range asserts {
		obj, err := a.test.Eval(&xpath.Context{
			NS:            xsdNS(a.ns),
			DefaultElemNS: a.defaultNS,
			Vars:          &valueVar{v: value},
			NoFocus:       true,
		})
		if err != nil || !holds(obj) {
			e := withMore(invalidf("cvc-assertions-valid", "assertion on the value failed"), func() string {
				return ": " + a.test.Text()
			})
			e.msgs = a.msgs
			return e
		}
	}
	return nil
}

// effectiveAsserts collects the assertions of a complex type and its base chain.
func (s *Schema) effectiveAsserts(ct *ComplexType) []*assertion {
	var out []*assertion
	for c, n := ct, 0; c != nil && n < maxDerivation; n++ {
		out = append(out, c.asserts...)
		base, ok := c.baseType.(*ComplexType)
		if !ok || c.derivation == "" {
			break
		}
		c = base
	}
	return out
}

// assertTree builds the XDM tree an assertion is evaluated against
// (§3.13.4.2): a DETACHED copy of the element — '/', '//' and ancestor axes
// cannot escape it (d4_3_15ii14i/ii15i) — with comment and PI nodes filtered
// out (assert023: empty(.//comment()) must hold).
//
// The copy is used by the assertions of this one element and then dropped,
// so its nodes, pointer slices and node extensions come from one slab each
// (xmltree.TreeAlloc), sized by a first walk over the subtree, instead of an
// allocation per node — and the slabs are sc's, reset for every tree, so
// the next element's copy is carved from the same memory. The first walk
// also looks up each node's typed-XDM annotation and leaves it in sc.annos
// for the second, in the same order, so a node is looked up once.
func (s *Schema) assertTree(el *xmltree.Node, sc *validateScratch, reads *xpath.Reads) *xmltree.Node {
	whole := reads == nil
	if whole {
		reads = wholeElement
	}
	c := assertCopier{s: s, el: el, annos: sc.annos[:0], defaults: len(s.nodeDefaults) > 0, supplied: len(s.suppliedText) > 0}
	c.count(el, reads)
	sc.annos = c.annos
	c.alloc = &sc.tree
	// The tree is DETACHED, so namespace bindings declared on ANCESTORS of
	// the assertion root would be lost: materialize the root's in-scope
	// bindings (QName-typed content — assert024's @name — resolves against
	// them). They are the same for all children of one parent.
	var above []xmltree.Name
	// Tests that read a known part of the tree look at them only through the value
	// of a QName.
	if (whole || c.qnames) && !el.NSBarrier() && el.Parent != nil {
		if sc.nsParent != el.Parent {
			sc.nsParent, sc.nsScope = el.Parent, scopeOf(el.Parent, sc.nsScope[:0])
			sc.nsNames = make([]xmltree.Name, len(sc.nsScope)) // the names of the nodes, shared by their trees
			for i, b := range sc.nsScope {
				sc.nsNames[i].Local = b.Local
			}
		}
		above = sc.nsScope
	}
	if len(above) > 0 {
		c.nodes += len(above)
		c.ptrs += len(above) + len(el.NSDecls())
		c.exts++
	}
	if len(above) > 0 {
		el.OwnNSDecls() // they go into one list with nodes made here
	}
	c.alloc.Reset(c.nodes, c.ptrs, c.exts)
	root := c.clone(el, reads)
	if len(above) > 0 {
		own := root.NSDecls()
		all := append(c.alloc.Ptrs(len(own)+len(above)), own...)
	next:
		for i, b := range above {
			for _, ns := range own {
				if ns.Local() == b.Local {
					continue next
				}
			}
			ns := c.alloc.Node()
			ns.Kind, ns.NameRef, ns.Value, ns.Parent = xmltree.KindNamespace, &sc.nsNames[i], b.Space, root
			all = append(all, ns)
		}
		c.alloc.Ext(root)
		root.SetNSDecls(all)
	}
	return root
}

// scopeOf appends the namespaces in scope at el to out, each as a name of the
// prefix and the URI: what Node.InScopeNamespaces gives, in document order
// from el upwards.
func scopeOf(el *xmltree.Node, out []xmltree.Name) []xmltree.Name {
	for p := el; p != nil; p = p.Parent {
	next:
		for _, ns := range p.NSDecls() {
			for _, b := range out {
				if b.Local == ns.Local() {
					continue next
				}
			}
			out = append(out, xmltree.Name{Local: ns.Local(), Space: ns.Value})
		}
		if p.NSBarrier() {
			break
		}
	}
	return out
}

// wholeElement stands for tests of which it is not known what they read.
var wholeElement = &xpath.Reads{All: true, Attrs: true}

// assertCopier is the state of assertTree's two walks: count sizes the
// allocator and leaves each annotated node's annotation in annos, clone
// reads them back in the same order (k). A struct with methods, not a pair
// of closures: the walks run for every element with assertions.
type assertCopier struct {
	s                 *Schema
	el                *xmltree.Node
	annos             []assertAnno
	nodes, ptrs, exts int
	defaults          bool // s.nodeDefaults has entries
	supplied          bool // s.suppliedText has entries
	qnames            bool // a value is a QName
	shift             int  // the text nodes clone has supplied so far
	alloc             *xmltree.TreeAlloc
	k                 int // the next entry of annos: clone visits in count's order
}

// note looks n's annotation up for clone (where setAssertAnno put it).
func (c *assertCopier) note(n *xmltree.Node) {
	var a assertAnno
	if i := c.s.assertAnnoIndex(n); i < 0 {
		a = c.s.assertAnnos[n]
	} else if i < len(c.s.assertList) {
		a = c.s.assertList[i]
	}
	c.annos = append(c.annos, a)
	if a.prim != 0 {
		c.exts++
		if at := xpath.AtomType(a.prim); at == xpath.XSqname || at == xpath.XSnotation {
			c.qnames = true
		}
	}
}

// count sizes the copy of n, of which r says what is read.
func (c *assertCopier) count(n *xmltree.Node, r *xpath.Reads) {
	// Only elements and attributes are ever annotated (annotateAssertType),
	// so a text node is not looked up — and clone reads annos for the same
	// nodes, in the same order.
	if n != c.el && n.Kind == xmltree.KindElement {
		c.note(n)
	}
	c.nodes++
	if r.Attrs {
		attrs := len(n.Attrs)
		for _, at := range n.Attrs {
			c.note(at)
		}
		if c.defaults {
			d := len(c.s.nodeDefaults[n])
			for _, a := range c.s.nodeDefaults[n] { // (they never pass note)
				if holdsQName(simpleContentType(a.typ)) {
					c.qnames = true
				}
			}
			attrs += d
			c.exts += d
		}
		c.nodes += attrs
		c.ptrs += attrs
	}
	kids := 0
	if !r.All {
		if len(r.Kids) > 0 {
			for _, ch := range n.Children {
				if ch.Kind != xmltree.KindElement {
					continue
				}
				if kr := r.Kid(ch.Local()); kr != nil {
					kids++
					c.count(ch, kr)
				}
			}
			c.ptrs += kids
		}
		return
	}
	for _, ch := range n.Children {
		if ch.Kind == xmltree.KindComment || ch.Kind == xmltree.KindPI {
			continue
		}
		kids++
		c.count(ch, r)
	}
	if kids == 0 && c.supplied && c.s.suppliedText[n] != "" {
		kids = 1
		c.nodes++
	}
	c.ptrs += kids
}

func (c *assertCopier) clone(n *xmltree.Node, r *xpath.Reads) *xmltree.Node {
	s, alloc := c.s, c.alloc
	cp := alloc.Node()
	// The fields that identify the node; Parent, Children and Attrs are
	// the copy's own (the allocator's node is zero).
	cp.CopyIdentity(n)
	if c.shift > 0 {
		xmltree.SetOrder(cp, n.Order()+c.shift, n.Tree())
	}
	var own assertAnno
	if n != c.el && n.Kind == xmltree.KindElement {
		own = c.annos[c.k]
		c.k++
	}
	if own.prim == 0 {
		cp.CloneExt() // annotateAssertNode below gives an annotated clone its own
	}
	if r.Attrs {
		// Attributes the element OMITTED but whose use carries a default or
		// fixed value constraint (cvc-complex-type.4) are part of the
		// post-schema-validation element the assertion is evaluated against —
		// validateAttributes has already recorded them for this element, and
		// it runs before checkAsserts.
		//
		// The W3C's own schema-for-xslt30.xsd settles that reading for this
		// engine: xsl:number declares level with default="single" and then
		// asserts `normalize-space(@level)='single'` whenever @value is
		// present, which is its way of spelling "@level was not written". A
		// plain <xsl:number value="$x"/> — legal XSLT, and used three times in
		// the Recommendation's OWN examples — can satisfy that assertion only
		// if the default is visible to it.
		var defaults []defaultAttr
		if c.defaults {
			defaults = s.nodeDefaults[n]
		}
		// Attributes are VALUE-cloned so their typed-XDM annotation lives
		// only on the assertion tree (assert_002/018, d4_3_15v02/v11: a
		// validated @length atomizes as its declared type, not untyped).
		cp.Attrs = alloc.Ptrs(len(n.Attrs) + len(defaults))
		for _, at := range n.Attrs {
			ac := alloc.Node()
			ac.CopyIdentity(at)
			if c.shift > 0 {
				xmltree.SetOrder(ac, at.Order()+c.shift, at.Tree())
			}
			ac.Parent = cp
			if a := c.annos[c.k]; a.prim == 0 {
				ac.CloneExt()
			} else {
				s.annotateAssertNode(ac, at, a, alloc)
			}
			c.k++
			cp.Attrs = append(cp.Attrs, ac)
		}
		for _, d := range defaults {
			if _, exists := n.Attr(d.name.Space, d.name.Local); exists {
				continue
			}
			ac := alloc.Node()
			ac.Kind = xmltree.KindAttribute
			ac.NameRef = &xmltree.Name{Space: d.name.Space, Local: d.name.Local}
			ac.Value = d.value
			ac.Parent = cp
			alloc.Ext(ac)
			if d.scope != nil {
				bindDefault(cp, n, d)
			}
			ac.SetTypeAnno(int32(typeAnnoForNode(d.typ, ac)))
			ac.SetListTyped(listTypedFor(d.typ))
			ac.SetListItemType(s.listItemTypeName(d.typ))
			cp.Attrs = append(cp.Attrs, ac)
		}
	}
	// Typed-XDM view (§3.13.4.1): an already-validated simple-typed
	// DESCENDANT atomizes to its typed value (assert018 data(d),
	// assert022 data(event/d)); the assertion ROOT itself stays untyped —
	// its own type is exactly what is being validated (assert022's base
	// assert demands xs:untypedAtomic there). Only elements and
	// attributes are ever annotated (annotateAssertType), so a text
	// node's lookup is skipped.
	if n != c.el && n.Kind == xmltree.KindElement {
		s.annotateAssertNode(cp, n, own, alloc)
	}
	if !r.All {
		if len(r.Kids) > 0 {
			c.cloneRead(n, cp, r)
		}
		return cp
	}
	kids := 0
	for _, ch := range n.Children {
		if ch.Kind != xmltree.KindComment && ch.Kind != xmltree.KindPI {
			kids++
		}
	}
	if kids > 0 {
		cp.Children = alloc.Ptrs(kids)
		for _, ch := range n.Children {
			if ch.Kind == xmltree.KindComment || ch.Kind == xmltree.KindPI {
				continue
			}
			c2 := c.clone(ch, r)
			c2.Parent = cp
			cp.Children = append(cp.Children, c2)
		}
	} else if c.supplied {
		if text := s.suppliedText[n]; text != "" {
			cp.Children = append(alloc.Ptrs(1), c.suppliedNode(n, cp, text))
		}
	}
	return cp
}

// cloneRead gives cp, the copy of n, those of n's children that are read.
func (c *assertCopier) cloneRead(n, cp *xmltree.Node, r *xpath.Reads) {
	kids := 0
	for _, ch := range n.Children {
		if ch.Kind == xmltree.KindElement && r.Kid(ch.Local()) != nil {
			kids++
		}
	}
	cp.Children = c.alloc.Ptrs(kids)
	for _, ch := range n.Children {
		if ch.Kind != xmltree.KindElement {
			continue
		}
		if kr := r.Kid(ch.Local()); kr != nil {
			c2 := c.clone(ch, kr)
			c2.Parent = cp
			cp.Children = append(cp.Children, c2)
		}
	}
}

// suppliedNode is the text node for the value a value constraint supplied as
// the content of src, whose clone is cp. "Where a fixed or default value for
// an element is defined in the schema, and the element takes this default
// value, a text node will be created to contain the value" (XDM §6.2.4,
// construction from a PSVI, which §3.13.4.1 clause 1.3 refers to). That is
// said of simple content; for mixed content it is left open, and nothing is
// supplied. The node is numbered after src's attributes, and what follows in
// the copy moves up by one, so document order holds in it.
func (c *assertCopier) suppliedNode(src, cp *xmltree.Node, text string) *xmltree.Node {
	t := c.alloc.Node()
	t.Kind, t.Value, t.Parent = xmltree.KindText, text, cp
	if src.Tree() == 0 {
		return t // not numbered: ordered by structure
	}
	last := src.Order()
	for _, ns := range src.OwnNSDecls() {
		last = max(last, ns.Order())
	}
	for _, at := range src.Attrs {
		last = max(last, at.Order())
	}
	c.shift++
	xmltree.SetOrder(t, last+c.shift, src.Tree())
	return t
}

// annotateAssertNode copies the typed-XDM annotation a recorded for src onto
// its assertion-tree clone dst, whose extension comes from alloc.
func (s *Schema) annotateAssertNode(dst, src *xmltree.Node, a assertAnno, alloc *xmltree.TreeAlloc) {
	if a.prim == 0 {
		return
	}
	alloc.Ext(dst)
	dst.SetTypeAnno(a.prim)
	if a.list {
		dst.SetListTyped(true)
		dst.SetListItemType(s.assertListItems[src])
	}
}

// checkAsserts evaluates a complex type's assertions against el (1.1 only).
func (s *Schema) checkAsserts(ct *ComplexType, el *xmltree.Node) error {
	return s.checkAssertsIn(ct, el, nil, false)
}

// checkAssertsIn is checkAsserts given ct's child model when the caller
// holds it (nil: looked up here). nilled says el is nilled with respect to
// its declaration, which leaves $value empty.
func (s *Schema) checkAssertsIn(ct *ComplexType, el *xmltree.Node, cm *childModel, nilled bool) error {
	if s.version != Version11 || !s.hasAsserts {
		return nil
	}
	if cm == nil {
		cm = s.childModelOf(ct)
	}
	asserts := cm.asserts
	if len(asserts) == 0 {
		return nil
	}
	// $value IS bound in element-level asserts (§3.13.4.1): the typed simple
	// content when the {content type} is simple (assert010/015; a list gives
	// a SEQUENCE — assert_035), and the EMPTY sequence otherwise (assert019
	// pins empty($value) valid on complex content) — a nilled element
	// included, whatever its content type (clause 2.3.2).
	value := noValue
	if !nilled && ct.kind == contentSimple && ct.simpleType != nil {
		text, supplied := s.suppliedText[el]
		if !supplied {
			text = elementText(el)
		}
		value = typedValueOf(ct.simpleType, text)
	}
	// The per-call scratch space, unless this is a nested use of it (an
	// assertion's evaluation cannot validate, so none is expected) or there
	// is none: then a private one, as every call used to have.
	sc := s.scratchSpace()
	if sc == nil || sc.busy {
		sc = &validateScratch{}
	}
	sc.busy = true
	err := s.evalAsserts(asserts, el, value, sc, cm.reads)
	sc.busy = false
	return err
}

// assertStackMin is the number of elements and attributes below an element
// from which its assertions have an argument stack of their own.
var assertStackMin = 64

// evalAsserts runs asserts against the detached copy of el, with $value
// bound to value.
func (s *Schema) evalAsserts(asserts []*assertion, el *xmltree.Node, value xpath.Object, sc *validateScratch, reads *xpath.Reads) error {
	orig := el
	el = s.assertTree(el, sc, reads)
	args := s.argStack()
	if len(sc.annos) >= assertStackMin {
		// A large tree has a stack of its own, which remembers what was
		// found in the tree (the shared one must not: see argStack).
		args = xpath.NewArgStack()
	}
	for _, a := range asserts {
		// One context and one resolver serve every assertion of every
		// element, until a function item captures them (see
		// xpath.Context.Captured): from then on that pair is theirs.
		ctx, vars := sc.ctx, sc.vars
		if ctx == nil || ctx.Captured() || vars.captured {
			ctx, vars = &xpath.Context{}, &valueVar{}
			sc.ctx, sc.vars = ctx, vars
		}
		vars.v = value
		*ctx = xpath.Context{
			Node: el, Pos: 1, Size: 1,
			NS:            xsdNS(a.ns),
			DefaultElemNS: a.defaultNS,
			Vars:          vars,
			RootlessTree:  true,
			ArgStack:      args,
			Interrupt:     s.xpathInterrupt,
		}
		obj, err := a.test.Eval(ctx)
		if err != nil {
			// ANY dynamic error makes the assertion NOT satisfied
			// (§3.13.4.1): the rootless-tree '/' error (d4_3_15ii31/ii32),
			// division by zero (assert012), an unavailable doc() (assert011
			// expects BOTH instances invalid).
			if cont, ret := s.failAssert(a, orig, err); !cont {
				return ret
			}
			continue
		}
		if !holds(obj) {
			if cont, ret := s.failAssert(a, orig, nil); !cont {
				return ret
			}
		}
	}
	return nil
}

// typedValueOf builds the typed $value of a simple-typed lexical: an atomic,
// a sequence of typed items for a list, or the accepting member's reading for
// a union.
func typedValueOf(st *SimpleType, raw string) xpath.Object {
	v := applyWhiteSpace(st.effectiveWhiteSpace(), raw)
	switch st.variety {
	case vList:
		items := xmlFields(v)
		seq := make([]xpath.Item, 0, len(items))
		for _, it := range items { // an item of a union type has its member's type
			if st.item.variety == vUnion {
				seq = append(seq, xpath.Items(typedValueOf(st.item, it))...)
			} else {
				seq = append(seq, typedSimpleValue(it, st.item.resolvePrim()))
			}
		}
		return xpath.FromItems(seq)
	case vUnion:
		if m := st.firstMemberRaw(v, nil); m != nil {
			return typedValueOf(m, v)
		}
		return xpath.NewUntyped(v)
	default:
		return typedSimpleValue(v, st.resolvePrim())
	}
}

// aloneFor is el, a node with E's attributes but without its children, as the root
// of a tree: with attributes that belong to it, all of E's namespaces and no parent.
func aloneFor(el *xmltree.Node) *xmltree.Node {
	root := xmltree.NewElementRef(el.NameRef)
	root.SetBase(xpath.NodeBaseURI(el, ""))
	root.SetNilled(el.Nilled())
	scope := el.InScopeNamespaces()
	for _, prefix := range slices.Sorted(maps.Keys(scope)) {
		if uri := scope[prefix]; uri != "" && prefix != "xml" {
			root.AddNS(&xmltree.Node{Kind: xmltree.KindNamespace, NameRef: &xmltree.Name{Local: prefix}, Value: uri, Parent: root})
		}
	}
	for _, a := range el.Attrs {
		at := xmltree.NewAttribute(a.QName(), a.Value)
		at.Parent = root
		root.Attrs = append(root.Attrs, at)
	}
	xmltree.AssignOrder(root)
	return root
}

// selectAlternativeType applies conditional type assignment: it returns the type
// selected by the element declaration's alternatives (1.1 only), or nil to keep
// the declared type.
func (s *Schema) selectAlternativeType(decl *ElementDecl, el *xmltree.Node) Type {
	if s.version != Version11 || len(decl.alternatives) == 0 {
		return nil
	}
	// CTA tests see the element's INHERITED attributes too (§3.4.4.1 —
	// cta0009/cta0014: @type declared inheritable on an ancestor); asserts do
	// not, so the merged view exists only here.
	// The test sees E's attributes "but not its [children]": in the copy,
	// "The [children] property is modified to have the empty list as its
	// value" (Part 1 §3.12.4 clause 1.1.2/1.2), so test="a" is false even
	// when E has an <a> child. The copy has no parent either (1.2): the node
	// made here keeps E's, which only a test that looks around would notice; that
	// one gets a tree of its own (aloneFor).
	sc := s.scratchSpace()
	if sc == nil {
		sc = &validateScratch{}
	}
	if sc.ctaCtx == nil || sc.ctaCtx.Captured() {
		sc.ctaEl, sc.ctaCtx = new(xmltree.Node), &xpath.Context{}
	}
	cp, ctx := sc.ctaEl, sc.ctaCtx
	*cp = *el
	cp.CloneExt()
	cp.Children = nil
	if inh := s.inheritedAttrs(el); len(inh) > 0 {
		cp.Attrs = append(append([]*xmltree.Node{}, el.Attrs...), inh...)
	}
	el = cp
	var alone *xmltree.Node
	for _, alt := range decl.alternatives {
		if alt.test == nil {
			return alt.typ // default alternative
		}
		if ctx.Captured() {
			ctx = &xpath.Context{} // (and the next element gets a pair of its own)
		}
		*ctx = xpath.Context{
			Node: el, Pos: 1, Size: 1,
			NS:            xsdNS(alt.ns),
			DefaultElemNS: alt.defaultNS,
			ArgStack:      s.argStack(),
			Interrupt:     s.xpathInterrupt,
		}
		if alt.apart {
			if alone == nil {
				alone = aloneFor(el)
			}
			ctx.Node, ctx.RootlessTree, ctx.ArgStack = alone, true, nil
		}
		obj, err := alt.test.Eval(ctx)
		if err != nil {
			// A dynamic error in a CTA test means the alternative is NOT
			// selected — same effect as a false test (cvc-cta / §3.4.4.1;
			// s3_12v07: xs:int("1.0") errors, the element falls through).
			continue
		}
		if holds(obj) {
			return alt.typ
		}
	}
	return nil
}

// disableReads copies the whole element for every assertion (tests).
var disableReads bool

// readsOf is what the assertions read of their element.
func readsOf(asserts []*assertion) *xpath.Reads {
	if len(asserts) == 0 || disableReads {
		return nil
	}
	tests := make([]*xpath.Parsed, len(asserts))
	for i, a := range asserts {
		tests[i] = a.test
	}
	return xpath.ReadsOf(tests...)
}

// bindDefault declares on cp, the copy of n, the prefixes in the value of a defaulted
// attribute that n does not know: the value is the one the schema means.
func bindDefault(cp, n *xmltree.Node, d defaultAttr) {
	for _, tok := range xmltree.Fields(d.value) {
		pre, _, ok := strings.Cut(tok, ":")
		if !ok {
			continue
		}
		if _, known := n.LookupPrefix(pre); known {
			continue
		}
		if uri, ok := d.scope.LookupPrefix(pre); ok {
			cp.AddNS(&xmltree.Node{Kind: xmltree.KindNamespace, NameRef: &xmltree.Name{Local: pre}, Value: uri, Parent: cp})
		}
	}
}

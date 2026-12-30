package xmltree

import "strings"

// nodeExt holds every Node field that only a minority of nodes ever set:
// schema-awareness annotations, RTF/sequence-construction bookkeeping, and a
// handful of narrow one-off flags. Keeping them off the hot Node struct and
// behind one lazily-allocated pointer is what shrinks sizeof(Node) from 304
// to 192 bytes (see node.go's doc comment) — a node that never touches any
// of these fields (the overwhelming majority in a schema-unaware, non-RTF
// workload such as fn:json-to-xml's output) pays nothing beyond the one nil
// pointer.
//
// Every field here keeps its original name, comment, and zero-value default
// from when it lived directly on Node; only the access syntax changed, from
// a direct field to the accessor methods below (n.Field() / n.SetField(v)).
type nodeExt struct {
	// RealItem carries the ACTUAL XPath item (as an untyped interface{} —
	// this package cannot import internal/xpath's Item type, which is itself
	// an alias for any) that a synthetic non-node context wrapper (SynthCtx,
	// or the analogous unmarked text-node wrappers xsl:for-each-group /
	// xsl:iterate / xsl:perform-sort / xsl:evaluate / xsl:apply-templates
	// build for a non-node sequence item) stands in for. A map, array or
	// function item has no string value at all, and of an atomic item Value
	// plus TypeAnno lose what is not in its string: the namespace of a QName,
	// the digits of a double. The collectors of internal/xslt (NoAtomicMerge)
	// therefore set it for every item that is not a node (appendAtomicItem,
	// itemText); elsewhere an atomic item may leave it nil and is read
	// from Value+TypeAnno.
	//
	// Consumers that build an xpath.Context for such a wrapper node (or for
	// pattern-matching against it) MUST set Context.CtxItem from this field
	// (a direct assignment: both are interface{}/xpath.Item) so "." resolves
	// to the real item instead of the wrapper node itself — see eng.eval and
	// the xpath.Context{Node: n, ...} construction sites in internal/xslt,
	// plus stepMatches'/matchExprPattern's per-candidate sub-contexts in
	// internal/xpath/pattern.go.
	RealItem interface{}

	// SchemaType identifies the EXACT schema type a validated node's
	// annotation names, orthogonal to TypeAnno's "what this atomizes as": a
	// user-defined restriction of xs:string atomizes through TypeAnno's
	// xs:string handling, but "is this specifically myns:ZipCodeType, or one
	// of its subtypes" needs the real declared identity, which no built-in
	// AtomType enum value can carry. nil means unannotated (or annotated only
	// with a built-in type TypeAnno already fully represents).
	//
	// Deliberately a plain, import-free struct rather than a pointer into any
	// validator's component graph: xmltree sits below both internal/xpath and
	// internal/xsd (xmltree <- xpath <- xsd) and cannot import either without
	// a cycle, so this is the shared value both the writer (internal/xsd's
	// node-validation bridge) and the reader (internal/xpath's instance-of /
	// element(name,type) name-identity matching) can hold without either
	// package depending on the other. DERIVATION-aware matching (does this
	// node's type derive from a NAMED type, not just equal it) needs more
	// than identity comparison and goes through an injected hook a
	// schema-aware caller supplies (xpath.Context.SchemaTypes), not this
	// field directly.
	SchemaType *SchemaTypeName

	// ListItemType names the ITEM type of a ListTyped node's governing list,
	// when that item type is a NAMED simple type. TypeAnno only records the
	// item's built-in primitive, which cannot answer `data($a) instance of
	// my:itemType*` — the item type's own identity is a separate fact, exactly
	// as SchemaType is for a non-list node (import-schema-029/030: a list of
	// the XSLT schema's own xsl:QName, a restriction of xs:Name, where the
	// primitive alone says only "xs:Name"). Nil for an unvalidated node, for a
	// non-list one, and for a list whose item type is anonymous.
	ListItemType *SchemaTypeName

	// ValueType names the type a validated node's TYPED VALUE is an instance
	// of, when that is not the node's own SchemaType. The two genuinely differ
	// for a UNION: XDM 3.1 §3.3.1.1/§3.3.1.2 give the node's [type-name] as
	// the union itself, while its typed value is an instance of whichever
	// MEMBER type actually accepted the lexical form — two easily-conflated
	// facts about one node.
	//
	// TypeAnno already records that member's built-in PRIMITIVE (see xsd's
	// typeAnnoForNode); this records its NAME, which the primitive alone can
	// never supply. Without it, `data($d) instance of my:MemberType` is false
	// for a node the schema validated precisely as that member
	// (validation-0202: GEDCOM's Date has the complex type DateType, whose
	// simple content is the union GeneralDate, and the stylesheet dispatches
	// on `data(.) instance of StandardDate` — the accepting member).
	//
	// Nil whenever the typed value's type is simply SchemaType, which is every
	// non-union node.
	ValueType *SchemaTypeName

	// Base is an intrinsic base-uri override for a Document/Element node,
	// never serialized as an attribute. It is set in two situations: (1) the
	// root of a temporary tree (an xsl:variable/xsl:param/xsl:function
	// result-tree-fragment) records the base URI established by the
	// constructing instruction (its own xml:base, or an ancestor's, in the
	// STYLESHEET source); (2) a node produced by xsl:copy/xsl:copy-of (or the
	// fn:copy-of/fn:snapshot XPath functions) retains its ORIGINAL node's
	// base-uri, per XSLT's node-copy semantics. Case (2) is CLEARED by the
	// caller when the copy is immediately embedded as a child of further
	// newly constructed complex content (an LRE, xsl:element, or another
	// RTF) — in that case the copy's base-uri instead derives normally from
	// its new position, exactly like any other node. Consulted by
	// xpath.NodeBaseURI, which stops climbing ancestors the moment it finds
	// a node with Base set.
	Base string

	// EntityBase is the location of the EXTERNAL PARSED ENTITY a node was
	// spliced in from. Unlike Base (which is an already-computed base URI and
	// therefore final), it is the base against which the node's OWN xml:base
	// attribute still has to be resolved — XML Base §3: an xml:base is
	// relative to the base URI of the entity containing the element, not to
	// the document entity. base-uri-051's entity content declares
	// <item xml:base="dir2/data.xml"> and <para xml:base="dir5/data.xml">,
	// both of which must resolve against the entity's own dir/data.xml.
	EntityBase string

	// SeqIndex orders a standalone ATTRIBUTE or NAMESPACE node inside a
	// discrete-sequence collector. Such an item is an ordinary member of the
	// sequence a body constructs, but it cannot live in Children (the tree
	// keeps attributes and namespaces out-of-band), so its construction
	// position would otherwise be lost and it would surface before every
	// child. SeqIndex records how many Children the collector already held
	// when the item was appended, which is exactly what is needed to
	// reconstruct the original order (see fragAsSequence in internal/xslt).
	// Zero — the value every node that predates this mechanism has — keeps the
	// old "before all children" placement.
	SeqIndex int

	// rare holds the two fields hardly any node has, so that they cost the
	// others one word (the struct ends exactly on an allocation class).
	rare *rareExt

	// NS holds the namespace nodes DECLARED on this element. Declarations sit
	// almost entirely on the document element (a UBL invoice has two, on the
	// root, and ~240,000 elements that declare none), so keeping a 24-byte
	// slice header for them in every node of every tree — text nodes and
	// attributes included — was the cheapest remaining field to take out of
	// the hot struct. Read through NSDecls, written through AddNS/SetNSDecls.
	NS []*Node

	Raw bool // text node whose value bypasses output escaping (disable-output-escaping)

	// SynthCtx marks a parentless text node that stands in for an ATOMIC
	// context item (xsl:for-each / xsl:analyze-string / filter over a
	// non-node sequence) purely so "." can address it. It is not a real node:
	// an instruction that genuinely requires a node context item must reject
	// it (error-0510a: xsl:apply-templates with no @select over "1 to 5").
	SynthCtx bool

	// NoAtomicMerge marks a document-node root built to extract a discrete
	// SEQUENCE of items (an @as-typed xsl:variable/xsl:param/xsl:template
	// body, or an xsl:function result) rather than result-tree-fragment TEXT
	// CONTENT: adjacent atomic-valued sequence-constructor items (e.g. several
	// xsl:sequence instructions in a loop) must stay separate items, each
	// independently typed/atomizable, instead of collapsing into one
	// space-joined text node the way RTF/element content construction does
	// (sequence-0115: a for-each contributing one xs:integer per iteration via
	// xsl:sequence must yield 10 items, not one merged string).
	NoAtomicMerge bool

	// KeepDocItems marks a document-node root (a scratch construction
	// collector) whose own DOCUMENT-NODE children must stay distinct
	// document-node items instead of flattening into their contents the way
	// deepCopyInto otherwise must for real element/RTF content (a document
	// node can never legally be a child of a constructed element). This is
	// narrower than NoAtomicMerge: an xsl:function body always needs it
	// (a returned document-node() item — e.g. xsl:copy-of over document(),
	// as-0136 — must stay one document-node() item, not its flattened
	// children) but, unlike NoAtomicMerge, must NOT also suppress the
	// adjacent-atomics-get-a-space-separator merge (seqtor-031/033: a
	// purely-atomic, non-node function body still collapses through
	// frag.StringValue(), which depends on that merge already having run).
	KeepDocItems bool

	// shared marks the extension of an NSList: it belongs to every element
	// that declares the list and is never written (ext makes a copy). nsShared
	// says so of the namespace nodes in NS alone: they have no parent and no
	// place in a tree (OwnNSDecls).
	shared, nsShared bool

	// NSBarrier marks an ELEMENT that does not inherit namespace declarations
	// from its ancestors: every in-scope-namespace walk (LookupPrefix,
	// InScopeNamespaces, the XPath namespace axis, the serializer) stops after
	// this element's OWN NS list and never consults its parent.
	//
	// It is set only by the XSLT engine, on the element children of a node
	// constructed with inherit-namespaces="no" (xsl:copy / xsl:element), which
	// is exactly what that attribute means: "do not copy MY namespace nodes to
	// the elements in my content" (copy-0613..0627).
	//
	// INVARIANT: every ancestor-walking namespace lookup must honour it —
	// adding a new one without the check silently reintroduces inheritance.
	NSBarrier bool

	// IDKind marks an attribute node whose DTD ATTLIST type is ID/IDREF/IDREFS
	// (0 = none), so fn:id and fn:idref can find DTD-typed id attributes.
	IDKind uint8

	// TypeAnno carries an XDM type annotation (an xpath.AtomType value) on
	// specially-built trees — today only the detached clones XSD assertions
	// evaluate against, where already-validated simple-typed elements atomize
	// to their TYPED value instead of xs:untypedAtomic. Zero means untyped.
	TypeAnno int32

	// Nilled is the XDM [nilled] property of an ELEMENT node: true when
	// validation accepted the element as empty because it carried
	// xsi:nil="true" against a nillable declaration. It is part of a node's
	// type identity, not of its content — a nilled element keeps its type
	// annotation, it simply has no value — which is why fn:nilled, the "?" of
	// element(N, T?) and schema-element(N)'s own nillable rule all consult it
	// separately from SchemaType. Always false on an unvalidated node, so a
	// schema-unaware run never observes it.
	Nilled bool

	// ListTyped marks an element or attribute whose governing simple type has
	// the LIST variety. Its typed value is then a SEQUENCE — one item per
	// whitespace-separated token of the string value, each of the ITEM type —
	// and TypeAnno holds that ITEM type's built-in primitive rather than the
	// list type's (a list has no primitive of its own). Storing the item type
	// plus this flag is what lets a list's typed value be COMPUTED on demand
	// instead of stored, which one TypeAnno field could never do.
	ListTyped bool

	// Ephemeral marks a Document node built as a constructed temporary tree
	// (an xsl:variable/xsl:param/xsl:function RTF, an @as-typed sequence
	// collector, or a detached fn:copy-of/snapshot/xsl:copy-of clone) rather
	// than a document actually retrieved from a resource. Such a node's Base
	// (set for fn:base-uri's sake — see above) must NOT be reported by
	// fn:document-uri, which is empty for anything not genuinely retrieved
	// (accessor-007). Deliberately opt-out (default false) rather than an
	// opt-in "was retrieved" flag: a host's OWN ResourceResolver (e.g. the
	// QT3 conformance harness's) has no reason to know about this field, so
	// document nodes it hands back must still read as retrieved by default.
	Ephemeral bool
	// NoDocURI marks a Document node whose Base is only the directory its
	// relative references resolve against, not the place it was retrieved
	// from: fn:base-uri keeps that Base, fn:document-uri is the empty
	// sequence (F&O 3.1 §2.6, the URI the document was retrieved from).
	NoDocURI bool
}

// rareExt is nodeExt.rare.
type rareExt struct {
	// Unparsed holds the unparsed (NDATA) general entities declared by a
	// PARSED document's DTD, keyed by entity name — the information
	// fn:unparsed-entity-uri / fn:unparsed-entity-public-id report. Set only
	// on Document nodes, and carried over to a document node cloned by
	// xsl:copy / xsl:copy-of / fn:copy-of / fn:snapshot, which per XSLT
	// preserve the source document's unparsed entities.
	Unparsed map[string]UnparsedEntity
	// text is the growing buffer behind a long text value built from pieces
	// (AppendText).
	text *textBuf
	// carried is what SetCarried put on carriedBy.
	carried   any
	carriedBy *Node
}

// Carried is what SetCarried gave this node, not one it was copied to.
func (n *Node) Carried() any {
	if n.extPtr == nil || n.extPtr.rare == nil || n.extPtr.rare.carriedBy != n {
		return nil
	}
	return n.extPtr.rare.carried
}

// SetCarried lets the host keep something as long as the node lives.
func (n *Node) SetCarried(v any) {
	e := n.ext()
	r := rareExt{}
	if e.rare != nil {
		r = *e.rare
	}
	r.carried, r.carriedBy = v, n
	e.rare = &r
}

// textBuf is the buffer of rareExt.text and the node whose Value it is.
type textBuf struct {
	owner *Node
	b     []byte
}

// ext lazily allocates n's nodeExt on first write. Every setter below goes
// through this; getters never allocate (nil ext just means every field below
// is at its zero value, which every getter returns directly).
func (n *Node) ext() *nodeExt {
	if n.extPtr == nil {
		n.extPtr = &nodeExt{}
	} else if n.extPtr.shared {
		n.CloneExt()
	}
	return n.extPtr
}

// itemText is a text node with its side struct in one allocation: the two live
// and die together.
type itemText struct {
	n Node
	e nodeExt
}

// NewItemText returns the text node that stands for an atomic value of the given
// string and type (Node.Atomic, Node.TypeAnno), or for any item (Node.RealItem);
// synth marks a synthetic context item (Node.SynthCtx).
func NewItemText(value string, typeAnno int32, item interface{}, synth bool) *Node {
	t := &itemText{}
	t.n.Kind, t.n.Value, t.n.extPtr, t.n.flags = KindText, value, &t.e, nodeFlagAtomic
	t.e.TypeAnno, t.e.RealItem, t.e.SynthCtx = typeAnno, item, synth
	return &t.n
}

// ItemTexts makes nodes like NewItemText in blocks, for a list of items that is used as
// one: a node of a block keeps all of it.
type ItemTexts struct {
	block []itemText
	left  int // how many more are wanted
}

// NewItemTexts returns an ItemTexts for n nodes.
func NewItemTexts(n int) ItemTexts { return ItemTexts{left: n} }

const itemTextBlock = 34 // (8,160 bytes: with the allocator's header one of 8,192)

// New is NewItemText, for a synthetic context item.
func (b *ItemTexts) New(value string, typeAnno int32, item interface{}) *Node {
	if len(b.block) == 0 {
		b.block = make([]itemText, max(1, min(b.left, itemTextBlock)))
	}
	t := &b.block[0]
	b.block = b.block[1:]
	b.left--
	t.n.Kind, t.n.Value, t.n.extPtr, t.n.flags = KindText, value, &t.e, nodeFlagAtomic
	t.e.TypeAnno, t.e.RealItem, t.e.SynthCtx = typeAnno, item, true
	return &t.n
}

// ResetItemText makes t, a node of NewItemText that nobody holds any more, the
// one of another value.
func ResetItemText(t *Node, value string, typeAnno int32, item interface{}) {
	t.Value, t.extPtr.TypeAnno, t.extPtr.RealItem = value, typeAnno, item
}

// NewItemCollector returns the document node a sequence is built below, item by
// item: nothing is merged and document nodes stay (NoAtomicMerge, KeepDocItems).
func NewItemCollector() *Node {
	t := &struct {
		n    Node
		e    nodeExt
		kids [2]*Node // 256 bytes, an allocation class
	}{}
	t.n.Kind, t.n.extPtr, t.n.Children = KindDocument, &t.e, t.kids[:0]
	t.e.NoAtomicMerge, t.e.KeepDocItems, t.e.Ephemeral = true, true, true
	return &t.n
}

// ResetItemCollector makes n, a NewItemCollector whose content has been moved
// elsewhere and that nobody holds any more, as good as new.
func ResetItemCollector(n *Node) {
	kids := n.Children[:0]
	clear(n.Children)
	if cap(kids) > 64 {
		kids = nil
	}
	e := n.extPtr
	*e = nodeExt{NoAtomicMerge: true, KeepDocItems: true, Ephemeral: true}
	*n = Node{Kind: KindDocument, extPtr: e, Children: kids}
}

// NewTempDocument returns the document node of a temporary tree with the base
// URI base, and the set that holds it alone, to be handed out once.
func NewTempDocument(base string) (doc *Node, set []*Node) {
	t := &struct {
		n         Node
		e         nodeExt
		set, kids [1]*Node
	}{}
	t.n.Kind, t.n.extPtr, t.n.Children = KindDocument, &t.e, t.kids[:0]
	t.e.Base, t.e.Ephemeral = base, true
	t.set[0] = &t.n
	return &t.n, t.set[:]
}

// NewTempText is NewTempDocument of a document whose only content is text,
// finished and in its order.
func NewTempText(base, text string) (set []*Node) {
	if text == "" { // (XSLT 3.0 §5.7.1: no zero-length text node)
		n, set := NewTempDocument(base)
		AssignOrder(n)
		return set
	}
	t := &struct {
		n, text   Node
		e         nodeExt
		set, kids [1]*Node
	}{}
	t.n.Kind, t.n.extPtr, t.n.Children = KindDocument, &t.e, t.kids[:]
	t.e.Base, t.e.Ephemeral = base, true
	t.text.Kind, t.text.Value, t.text.Parent = KindText, text, &t.n
	t.set[0], t.kids[0] = &t.n, &t.text
	AssignOrder(&t.n)
	return t.set[:]
}

// NewCarrier returns the text node that holds item, a node by reference or a
// map, array or function, in a sequence being built.
func NewCarrier(item interface{}) *Node {
	t := &itemText{}
	t.n.Kind, t.n.extPtr = KindText, &t.e
	t.e.RealItem, t.e.SynthCtx = item, true
	return &t.n
}

// Untyped reports whether n is an ordinary node with no type information at
// all — no schema annotation, no nilled or list marking, no item it stands
// for. Its typed value is then its string value as xs:untypedAtomic (as an
// xs:string for a comment, processing instruction or namespace node), which
// the function-argument fast path relies on without atomizing it.
func (n *Node) Untyped() bool {
	e := n.extPtr
	return e == nil || (e.TypeAnno == 0 && e.SchemaType == nil && e.ValueType == nil &&
		!e.Nilled && !e.ListTyped && e.RealItem == nil)
}

func (n *Node) RealItem() interface{} {
	if n.extPtr == nil {
		return nil
	}
	return n.extPtr.RealItem
}
func (n *Node) SetRealItem(v interface{}) { n.ext().RealItem = v }

func (n *Node) SchemaType() *SchemaTypeName {
	if n.extPtr == nil {
		return nil
	}
	return n.extPtr.SchemaType
}
func (n *Node) SetSchemaType(v *SchemaTypeName) { n.ext().SchemaType = v }

func (n *Node) ListItemType() *SchemaTypeName {
	if n.extPtr == nil {
		return nil
	}
	return n.extPtr.ListItemType
}
func (n *Node) SetListItemType(v *SchemaTypeName) { n.ext().ListItemType = v }

func (n *Node) ValueType() *SchemaTypeName {
	if n.extPtr == nil {
		return nil
	}
	return n.extPtr.ValueType
}
func (n *Node) SetValueType(v *SchemaTypeName) { n.ext().ValueType = v }

func (n *Node) Base() string {
	if n.extPtr == nil {
		return ""
	}
	return n.extPtr.Base
}
func (n *Node) SetBase(v string) {
	if v != "" || n.extPtr != nil {
		n.ext().Base = v
	}
}

func (n *Node) EntityBase() string {
	if n.extPtr == nil {
		return ""
	}
	return n.extPtr.EntityBase
}
func (n *Node) SetEntityBase(v string) { n.ext().EntityBase = v }

func (n *Node) SeqIndex() int {
	if n.extPtr == nil {
		return 0
	}
	return n.extPtr.SeqIndex
}
func (n *Node) SetSeqIndex(v int) {
	if v != 0 || n.extPtr != nil {
		n.ext().SeqIndex = v
	}
}

func (n *Node) Unparsed() map[string]UnparsedEntity {
	if n.extPtr == nil || n.extPtr.rare == nil {
		return nil
	}
	return n.extPtr.rare.Unparsed
}
func (n *Node) SetUnparsed(v map[string]UnparsedEntity) { n.ext().rare = &rareExt{Unparsed: v} }

func (n *Node) Raw() bool {
	if n.extPtr == nil {
		return false
	}
	return n.extPtr.Raw
}
func (n *Node) SetRaw(v bool) { n.ext().Raw = v }

// Atomic reports whether n is the text node made of an atomic value, in a
// sequence being built or as content: atomic values next to each other are
// separated by a space, text nodes are not. Finished content holds none
// (FinishContent).
func (n *Node) Atomic() bool { return n.flags&nodeFlagAtomic != 0 }
func (n *Node) SetAtomic(v bool) {
	n.flags &^= nodeFlagAtomic
	if v {
		n.flags |= nodeFlagAtomic
	}
}

// NewAtomicText returns the text node of an atomic value in the content of an
// element, where only its string counts.
func NewAtomicText(value string) *Node {
	return &Node{Kind: KindText, Value: value, flags: nodeFlagAtomic}
}

// FinishContent brings the constructed content of n, an element or a document
// node, into the form XSLT 3.0 §5.7.1 ends with: no zero-length text node, no
// two text nodes next to each other, and nothing left on a text node of the
// atomic value it was made of. It waits for the end of the content because an
// empty value still separates its neighbours while the content is built. Text
// written with and without output escaping stays apart.
func FinishContent(n *Node) {
	text := false
	for i, c := range n.Children {
		if c.Kind != KindText {
			text = false
			continue
		}
		if text || !c.Finished() {
			finishContent(n, i)
			return
		}
		text = true
	}
}

// Finished reports whether n may stay as it is as the only child
// (FinishContent).
func (n *Node) Finished() bool {
	return n.Kind != KindText || n.Value != "" && n.flags == 0 && n.extPtr == nil
}

// finishContent is FinishContent from the child at, the first that needs it.
func finishContent(n *Node, at int) {
	kept := n.Children[:at:at] // an append copies: the list may have been handed out
	var last *Node             // the text node before, if the child before is one
	var few [8]string
	run := few[:0] // the texts that follow last and belong to it
	if at > 0 && kept[at-1].Kind == KindText {
		last = kept[at-1]
	}
	for i, c := range n.Children[at:] {
		i += at
		if c.Kind != KindText {
			last.appendRun(run)
			last, run = nil, run[:0]
		} else {
			if c.Value == "" {
				release(c, n)
				continue
			}
			if c.flags &^= nodeFlagAtomic; c.extPtr != nil {
				raw := c.Raw()
				c.extPtr = nil
				if raw {
					c.SetRaw(true)
				}
			}
			if last != nil && last.Raw() == c.Raw() {
				run = append(run, c.Value)
				release(c, n)
				continue
			}
			last.appendRun(run)
			run = run[:0]
			last = c
		}
		if len(kept) == i { // nothing left out so far
			kept = n.Children[: i+1 : i+1]
			continue
		}
		kept = append(kept, c)
	}
	last.appendRun(run)
	n.Children = kept
}

// appendRun is AppendText of each of run, with one new string for all.
func (n *Node) appendRun(run []string) {
	if len(run) == 0 {
		return
	}
	size := len(n.Value)
	for _, s := range run {
		size += len(s)
	}
	if len(run) == 1 || size >= 512 {
		for _, s := range run {
			n.AppendText(s)
		}
		return
	}
	var b strings.Builder
	b.Grow(size)
	b.WriteString(n.Value)
	for _, s := range run {
		b.WriteString(s)
	}
	n.Value = b.String()
}

func (n *Node) SynthCtx() bool {
	if n.extPtr == nil {
		return false
	}
	return n.extPtr.SynthCtx
}
func (n *Node) SetSynthCtx(v bool) { n.ext().SynthCtx = v }

// Bare reports whether n has nothing but its kind, name, value, attributes and
// children: no type, no namespace declarations, none of the marks behind extPtr.
func (n *Node) Bare() bool { return n.extPtr == nil }

func (n *Node) NoAtomicMerge() bool {
	if n.extPtr == nil {
		return false
	}
	return n.extPtr.NoAtomicMerge
}

// Collecting reports whether n is a collector items may still be put into.
func (n *Node) Collecting() bool {
	return n.extPtr != nil && n.extPtr.NoAtomicMerge && n.flags&nodeFlagFinished == 0
}

// FinishCollector says that nothing is put into the collector n any more.
func (n *Node) FinishCollector() {
	if n.extPtr != nil && n.extPtr.NoAtomicMerge && n.Tree() != 0 {
		n.flags |= nodeFlagFinished
	}
}
func (n *Node) SetNoAtomicMerge(v bool) { n.ext().NoAtomicMerge = v }

func (n *Node) KeepDocItems() bool {
	if n.extPtr == nil {
		return false
	}
	return n.extPtr.KeepDocItems
}
func (n *Node) SetKeepDocItems(v bool) { n.ext().KeepDocItems = v }

func (n *Node) NSBarrier() bool {
	if n.extPtr == nil {
		return false
	}
	return n.extPtr.NSBarrier
}
func (n *Node) SetNSBarrier(v bool) {
	if !v && !n.NSBarrier() {
		return // the zero value needs no ext (every copied element passed here)
	}
	n.ext().NSBarrier = v
}

func (n *Node) IDKind() uint8 {
	if n.extPtr == nil {
		return 0
	}
	return n.extPtr.IDKind
}
func (n *Node) SetIDKind(v uint8) { n.ext().IDKind = v }

func (n *Node) TypeAnno() int32 {
	if n.extPtr == nil {
		return 0
	}
	return n.extPtr.TypeAnno
}
func (n *Node) SetTypeAnno(v int32) { n.ext().TypeAnno = v }

func (n *Node) Nilled() bool {
	if n.extPtr == nil {
		return false
	}
	return n.extPtr.Nilled
}
func (n *Node) SetNilled(v bool) { n.ext().Nilled = v }

func (n *Node) ListTyped() bool {
	if n.extPtr == nil {
		return false
	}
	return n.extPtr.ListTyped
}
func (n *Node) SetListTyped(v bool) { n.ext().ListTyped = v }

func (n *Node) Ephemeral() bool {
	if n.extPtr == nil {
		return false
	}
	return n.extPtr.Ephemeral
}
func (n *Node) SetEphemeral(v bool) { n.ext().Ephemeral = v }

func (n *Node) NoDocURI() bool {
	if n.extPtr == nil {
		return false
	}
	return n.extPtr.NoDocURI
}
func (n *Node) SetNoDocURI(v bool) { n.ext().NoDocURI = v }

// NSDecls returns the namespace nodes declared on this element (nil for the
// overwhelmingly common element that declares none). The returned slice and its
// nodes are to be read for the prefixes and URIs only: they may be those of an
// NSList. Whoever wants the nodes themselves, or writes to them, takes
// OwnNSDecls; whoever adds one, AddNS.
func (n *Node) NSDecls() []*Node {
	if n.extPtr == nil {
		return nil
	}
	return n.extPtr.NS
}

// AddNS appends namespace nodes to this element's declarations. It does not
// set the nodes' Parent; callers that need it set it themselves, as they did
// when they appended to the field directly.
func (n *Node) AddNS(ns ...*Node) {
	if len(ns) == 0 {
		return
	}
	if n.flags&nodeFlagNSAbove != 0 {
		n.OwnScope(n)
	}
	n.OwnNSDecls()
	e := n.ext()
	e.NS = append(e.NS, ns...)
}

// NewFixupNS returns the declaration that namespace fixup (XSLT 3.0 §5.7.3) gives
// the element parent for one of its names. It gives way to one that the stylesheet
// makes for the same prefix (IsFixup).
func NewFixupNS(parent *Node, prefix, uri string) *Node {
	return &Node{Kind: KindNamespace, NameRef: &Name{Local: prefix}, Value: uri, Parent: parent, flags: nodeFlagFixup}
}

// IsFixup reports whether the namespace node n was made by NewFixupNS.
func (n *Node) IsFixup() bool { return n.flags&nodeFlagFixup != 0 }

// SetNSDecls replaces this element's declared namespace nodes.
func (n *Node) SetNSDecls(v []*Node) {
	if v == nil && n.extPtr == nil {
		return
	}
	e := n.ext()
	e.NS, e.nsShared = v, false
}

// CloneExt gives n its own copy of its rarely-used side struct. It exists for
// the one idiom that would otherwise alias it: a struct copy (cp := *n), which
// duplicates extPtr and so would let cp's later AddNS/Set* calls mutate n.
func (n *Node) CloneExt() {
	if n.extPtr == nil {
		return
	}
	c := *n.extPtr
	c.shared = false
	n.extPtr = &c
}

// HasExt reports whether n has an extension.
func (n *Node) HasExt() bool { return n.extPtr != nil }

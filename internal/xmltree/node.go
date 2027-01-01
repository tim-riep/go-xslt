// Package xmltree provides the XML/XDM node tree that the XPath evaluator and
// XSLT engine operate on. It is a self-contained model with its own parser
// (built on encoding/xml) and serializer.
package xmltree

import (
	"sort"
	"strings"
	"unsafe"
)

// Kind enumerates the XDM node kinds we model.
type Kind uint8

const (
	KindDocument Kind = iota
	KindElement
	KindAttribute
	KindText
	KindComment
	KindPI
	KindNamespace
)

// XMLNS is the namespace URI for XML namespace declarations.
const XMLNS = "http://www.w3.org/2000/xmlns/"

// Name is an expanded-QName: namespace URI + local part, plus the original
// prefix where one was present (prefix is advisory, used for serialization).
type Name struct {
	Local  string
	Space  string
	Prefix string
}

// SchemaTypeName identifies a schema type definition by its expanded QName —
// see Node.SchemaType for why this is a plain, import-free struct rather than
// a reference into a validator's own component model.
type SchemaTypeName struct {
	Namespace, Local string
	// Complex is true for a complex type definition, false for a simple
	// (atomic/list/union) one. An element or attribute can only ever be
	// annotated with a complex type if it is an element (attributes are
	// always simply typed), but the flag is carried here rather than
	// inferred from the node kind so a type name can be resolved and
	// compared on its own, before any node is annotated with it at all
	// (@as="element(x, myns:Foo)" resolves myns:Foo at compile time).
	Complex bool
	// Content is the content of a complex type as the typed value of an
	// element asks for it (XDM 3.1 §6.2.2).
	Content SchemaContent
}

// SchemaContent is the kind of content a complex type has.
type SchemaContent uint8

const (
	ContentUnknown     SchemaContent = iota // a simple type, or nothing said
	ContentEmpty                            // the typed value is the empty sequence
	ContentElementOnly                      // there is no typed value (FOTY0012)
	ContentMixed                            // the string value, as xs:untypedAtomic
)

// Node is a single node in the tree. Not all fields apply to all kinds:
//   - Document/Element: Children (and Attrs/NS for Element)
//   - Attribute/Namespace: Value (Name holds the name; for NS, Local is prefix)
//   - Text/Comment: Value
//   - PI: Name.Local is the target, Value is the data
//
// Every field a JSON/XSLT-heavy workload's node count actually dominates by
// (Kind/Name/Value/Parent/Children/Attrs/NS) stays a direct struct field.
// Everything schema-awareness/RTF-bookkeeping/streaming-only (RealItem,
// SchemaType, ListItemType, ValueType, Base, EntityBase, SeqIndex, Unparsed,
// and every bool/uint8/int32 flag below) moved into *ext, a lazily-allocated
// nodeExt — zero for every node that never needs one of these, which is the
// overwhelming majority in ordinary (non-schema-aware, non-RTF) use. This
// dropped sizeof(Node) from 304 (Go's 320-byte size class) to 192 (its own
// exact size class, zero rounding waste), a 40% per-node reduction, with
// every field's stored VALUE and every caller-visible zero-value default
// unchanged — see the accessor methods below (nodeext.go) for the read/write
// surface every previous direct field access now goes through.
type Node struct {
	// The four small integers are declared first and together: Kind (1 byte)
	// followed by three int32s packs into 16 bytes, where int-typed Kind/Line/
	// Col/order cost 32 — what takes the whole struct from 192 to 176 bytes,
	// the next Go allocator size class down. int32 holds 2 billion lines or
	// nodes per document, far past what this engine can hold in memory.
	Kind Kind
	// flags holds the bits that fit the padding after Kind (nodeFlag*): a
	// field of its own would move every node up an allocation class.
	flags     uint8
	order     int32 // document order, assigned during parse/build
	Line, Col int32

	// The fields almost every visit of a node reads — its kind, document
	// order (order, tree), the side-struct pointer behind SynthCtx/RealItem/
	// NSDecls, its parent and name — come first, together: a node is 112
	// bytes, nearly two cache lines, and a walk over a large tree (or a
	// sorted node list, which visits it in no memory order at all) pays a
	// miss for every line of a node it touches.

	// tree identifies the tree the node was numbered in: a creation-ordered
	// stamp every node of one parse/AssignOrder walk shares (0 = never
	// numbered). Document order across trees is implementation-dependent
	// but must be stable; ordering whole trees by creation gives that
	// (evaluate-002: $settings1 | $settings2 sorts the earlier-built tree
	// first), where comparing the per-tree order indices interleaved them.
	tree uint64

	// extPtr holds every rarely-used field (see nodeext.go) behind one
	// lazily allocated pointer — nil for a node that never sets any of them.
	// Accessed through the ext()/Field()/SetField() methods in nodeext.go,
	// never directly (kept unexported so nothing outside this package can).
	extPtr *nodeExt

	Parent *Node
	// NameRef is the node's name, nil for a node without one (a document, a
	// text node, a comment). It is SHARED — by the elements of one name in a
	// parsed document, by a copy and its original — so a name is never
	// changed in place, only replaced (SetQName), and two of them are the
	// same name when they are equal, not when the pointers are. Read it
	// through Local, Space, Prefix and QName.
	NameRef  *Name
	Value    string
	Children []*Node
	Attrs    []*Node // attribute nodes
}

// Local returns the local part of the node's name (a processing instruction's
// target, the prefix a namespace node binds), "" for a node without a name.
func (n *Node) Local() string {
	if n.NameRef == nil {
		return ""
	}
	return n.NameRef.Local
}

// Space returns the namespace URI of the node's name.
func (n *Node) Space() string {
	if n.NameRef == nil {
		return ""
	}
	return n.NameRef.Space
}

// Prefix returns the prefix the node's name was written with.
func (n *Node) Prefix() string {
	if n.NameRef == nil {
		return ""
	}
	return n.NameRef.Prefix
}

// QName returns the node's name, the zero Name for a node without one.
func (n *Node) QName() Name {
	if n.NameRef == nil {
		return Name{}
	}
	return *n.NameRef
}

// SetQName gives the node a name of its own.
func (n *Node) SetQName(name Name) { n.NameRef = &name }

// Node.flags bits.
const (
	// nodeFlagNoXSI marks a document node the parser built from a source
	// that binds no prefix (and no default) to the XML Schema instance
	// namespace: no element or attribute of the document is in that
	// namespace, so there is no xsi:schemaLocation hint anywhere in it,
	// which the validator's search for one takes as its answer. Only the
	// parser sets it (never the streaming reader or a constructed tree).
	nodeFlagNoXSI uint8 = 1 << iota
	// nodeFlagStreamed marks the document node of a StreamReader, whose
	// tree changes while it is read: nothing computed from it may be
	// remembered (Streamed).
	nodeFlagStreamed
	// nodeFlagNSCover and nodeFlagNSAbove: see NSCover.
	nodeFlagNSCover
	nodeFlagNSAbove
	// nodeFlagAtomic: see Node.Atomic.
	nodeFlagAtomic
	// nodeFlagFixup: see NewFixupNS.
	nodeFlagFixup
	// nodeFlagBorrowed: see Borrow.
	nodeFlagBorrowed
	// nodeFlagIncomplete: see StreamReader.Incomplete.
	nodeFlagIncomplete
	// nodeFlagFinished marks a collector (NoAtomicMerge) whose value was handed out:
	// nothing is put into it any more. It shares the last bit, for a collector is never
	// a node of a stream: ask Collecting.
	nodeFlagFinished = nodeFlagIncomplete
)

// XSINS is the XML Schema instance namespace.
const XSINS = "http://www.w3.org/2001/XMLSchema-instance"

// XSLTNS is the XSLT namespace. Both readers bind a declaration of this
// URI to the constant itself instead of the source's substring, so a
// node's Name.Space in that namespace IS the constant's string: a
// comparison with it (the XSLT compiler's `el.Name.Space == NS`, made
// several times per stylesheet element) is decided by the pointer test
// of the runtime's string equality, not by comparing the 36 bytes.
// The value is the same either way; only the backing bytes differ.
const XSLTNS = "http://www.w3.org/1999/XSL/Transform"

// XSDNS is the XML Schema namespace, handed out in the same way: the compiler of
// schemas compares with it for every element, several times.
const XSDNS = "http://www.w3.org/2001/XMLSchema"

// wellKnownURI returns uri as the package constant's own string when it
// is one of the namespace URIs the readers hand out that way (XSLTNS, XSDNS), and
// uri itself otherwise.
func wellKnownURI(uri string) string {
	switch uri {
	case XSLTNS:
		return XSLTNS
	case XSDNS:
		return XSDNS
	}
	return uri
}

// BindsNoXSI reports whether n is a document node the parser built from a
// source that declares no namespace binding to XSINS: no element or
// attribute of the document is in that namespace. It is false for a tree
// built any other way, which says nothing about its namespaces.
func (n *Node) BindsNoXSI() bool { return n.flags&nodeFlagNoXSI != 0 }

// DTD attribute-type kinds for Node.IDKind.
const (
	IDKindNone   uint8 = 0
	IDKindID     uint8 = 1
	IDKindIDREF  uint8 = 2
	IDKindIDREFS uint8 = 3
)

// normalizeIDAttr applies the normalization a tokenized attribute value gets
// beyond CDATA's (XML 1.0 §3.3.3): leading and trailing spaces dropped, every
// run of spaces collapsed to one. It applies to xml:id, which XDM 3.1 §6.3.3
// gives xml:id processing (fn-doc-37), and to attributes the DTD declares ID,
// IDREF or IDREFS.
//
// The common case — an attribute that is no ID — returns from this small
// function, inlined where every attribute of a document passes; the
// normalization itself is normalizeIDValue.
func normalizeIDAttr(an *Node) {
	// Without an extension the attribute has no DTD kind (IDKind reads it
	// from there); the name test is by length alone, to stay within the
	// inlining budget — normalizeIDValue completes both.
	if an.extPtr == nil && len(an.Local()) != len("id") {
		return
	}
	normalizeIDValue(an)
}

// normalizeIDValue is normalizeIDAttr for an attribute with an extension or
// a two-letter name: the ID-kind and xml:id tests are completed here.
func normalizeIDValue(an *Node) {
	if an.IDKind() == IDKindNone && (an.Local() != "id" || an.Space() != xmlNS) {
		return
	}
	if !strings.Contains(an.Value, " ") {
		return
	}
	an.Value = strings.Join(strings.FieldsFunc(an.Value, func(r rune) bool { return r == ' ' }), " ")
}

// NewElement constructs a detached element node.
func NewElement(name Name) *Node { return &Node{Kind: KindElement, NameRef: &name} }

// NewElementRef is NewElement for a name that is kept elsewhere, too: it is
// shared, not copied, and must not change.
func NewElementRef(name *Name) *Node { return &Node{Kind: KindElement, NameRef: name} }

// NewText constructs a detached text node.
func NewText(value string) *Node { return &Node{Kind: KindText, Value: value} }

// NewRawText constructs a text node serialized without character escaping
// (used for disable-output-escaping="yes").
func NewRawText(value string) *Node {
	n := &Node{Kind: KindText, Value: value}
	n.SetRaw(true)
	return n
}

// NewAttributeRef is NewAttribute for a shared name (see NewElementRef).
func NewAttributeRef(name *Name, value string) *Node {
	return &Node{Kind: KindAttribute, NameRef: name, Value: value}
}

// NewAttribute constructs a detached attribute node.
func NewAttribute(name Name, value string) *Node {
	return &Node{Kind: KindAttribute, NameRef: &name, Value: value}
}

// NodeAlloc hands out zeroed nodes carved from shared slabs, for code that
// builds a whole tree at once (a deep copy) and would otherwise allocate it
// one node at a time: a node from New is exactly a new(Node), but a slab is
// one allocation for many nodes. A slab lives as long as any node carved
// from it, so the slabs are kept small — the first is sized by Reserve, none
// holds more than nodeAllocSlab nodes — which bounds what one retained node
// can keep alive.
type NodeAlloc struct {
	slab  []Node
	lists []*Node
	next  int32 // size of the next slab (0: nodeAllocSlab)
	room  int32 // of the next slab of lists (0: nodeAllocLists)
	// mem has the slabs, if there is one: for nodes that nothing can reach any
	// more when it is released.
	mem *ParseMemory
}

// In makes a take its slabs from m.
func (a *NodeAlloc) In(m *ParseMemory) { a.mem = m }

// nodeAllocSlab is the size of a NodeAlloc slab after the first: a couple of
// pages' worth, few enough that retention stays bounded. (With the allocator's
// 8-byte header of a block with pointers it fills the 8 KB class.)
const nodeAllocSlab = 73

// Reserve sizes the first slab for n nodes (at most nodeAllocSlab), so a copy
// of a few nodes takes no more than it needs. Call it before the first New.
func (a *NodeAlloc) Reserve(n int) {
	a.next = int32(min(max(n, 1), nodeAllocSlab))
	a.room = a.next
}

// more starts a slab with room for at least k nodes (k <= nodeAllocSlab). After
// the first each has twice the nodes of the one before, so that what is made of
// a small document takes little (18, 36 and 73 nodes fill their size classes).
func (a *NodeAlloc) more(k int) {
	n := int(a.next)
	if n <= 0 || n > nodeAllocSlab/2 {
		a.next = nodeAllocSlab
	} else {
		a.next = int32(2 * n)
	}
	if n <= 0 {
		n = nodeAllocSlab
	}
	if a.mem != nil {
		a.slab = a.mem.made.nodes.take(max(n, k))
	} else {
		a.slab = make([]Node, max(n, k))
	}
}

// one is more for one node. (New is inlined where it is called, and an argument
// would be too much for that.)
//
//go:noinline
func (a *NodeAlloc) one() { a.more(1) }

// New returns a zeroed node.
func (a *NodeAlloc) New() (n *Node) {
	if len(a.slab) == 0 {
		a.one()
	}
	n, a.slab = &a.slab[0], a.slab[1:]
	return
}

// nodeAllocLists is the size of a NodeAlloc's slab of lists after the first:
// with the allocator's header 4 KB.
const nodeAllocLists = 511

// List returns an empty list with room for exactly k nodes: an append past it
// moves it, as any slice.
func (a *NodeAlloc) List(k int) (l []*Node) {
	if k > len(a.lists) {
		a.moreLists(k)
	}
	l, a.lists = a.lists[:0:k], a.lists[k:]
	return
}

// HasRoom reports whether List(k) has its place in the slab begun.
func (a *NodeAlloc) HasRoom(k int) bool { return k <= len(a.lists) }

// moreLists starts a slab of lists with room for one of k nodes.
func (a *NodeAlloc) moreLists(k int) {
	n := int(a.room)
	if n == 0 {
		n = nodeAllocLists
	}
	a.room = int32(min(2*n+1, nodeAllocLists))
	if a.mem != nil && k <= nodeAllocLists {
		a.lists = a.mem.made.lists.take(max(n, k))
	} else {
		a.lists = make([]*Node, max(n, k))
	}
}

// Element makes an element with room for attrs attributes, whose nodes are in room
// (NewAttributeIn), and for children in its list.
func (a *NodeAlloc) Element(name *Name, attrs, children int) (el *Node, room []Node) {
	if attrs >= nodeAllocSlab {
		el, room = NewElementFor(name, attrs, false)
	} else {
		if len(a.slab) <= attrs {
			a.more(1 + attrs)
		}
		el, room = &a.slab[0], a.slab[1:1+attrs]
		a.slab = a.slab[1+attrs:]
		el.Kind, el.NameRef = KindElement, name
		el.Attrs = a.List(attrs)
	}
	el.Children = a.List(children)
	return el, room
}

// Cut leaves what is left of the slabs. A slab keeps its nodes, and through
// them those of the slabs before and after it: where a tree is written and
// dropped piece by piece, a new piece begins with slabs of its own.
func (a *NodeAlloc) Cut() { a.slab, a.lists = nil, nil }

// TreeAlloc carves one tree whose size is known before it is built from
// slabs — its nodes, the pointer slices of their children and attributes,
// and the extensions of the nodes that need one — one allocation each
// instead of one per node, one per slice and one per extension. It is for a
// copy that is used and discarded as a whole, such as the detached tree a
// schema assertion is evaluated against, so unlike NodeAlloc it keeps no
// slab small — every node of such a tree lives exactly as long as the tree.
// A count that turns out too small only costs an ordinary allocation for
// what is over, never a wrong tree.
//
// Reset lets one allocator serve a sequence of such trees from the same
// slabs, once the previous tree is no longer in use.
type TreeAlloc struct {
	nodes []Node
	ptrs  []*Node
	exts  []nodeExt
	// The slabs the three slices above are the unused tails of, kept so
	// that Reset can reuse them. Everything past what has been handed out is
	// zero.
	nodeSlab []Node
	ptrSlab  []*Node
	extSlab  []nodeExt
	// How much of each slab Init or Reset lent: a slab made for a large tree keeps its size,
	// and only what the last tree took of it is cleared.
	lentNodes, lentPtrs, lentExts int
}

// Init sizes the slabs for nodes nodes and ptrs pointer slots in all, and no
// extensions (Ext then allocates each one on its own).
func (a *TreeAlloc) Init(nodes, ptrs int) {
	a.nodeSlab = make([]Node, nodes)
	a.ptrSlab = make([]*Node, ptrs)
	a.nodes, a.ptrs = a.nodeSlab, a.ptrSlab
	a.extSlab, a.exts = nil, nil
	a.lentNodes, a.lentPtrs, a.lentExts = nodes, ptrs, 0
}

// Reset prepares a for a tree of nodes nodes, ptrs pointer slots and exts
// node extensions, reusing the slabs of the previous tree where they are
// large enough and allocating larger ones where not. What the previous tree
// used is cleared, so it is let go of; nothing of it may still be in use.
func (a *TreeAlloc) Reset(nodes, ptrs, exts int) {
	a.nodeSlab, a.nodes = resetSlab(a.nodeSlab, a.lentNodes-len(a.nodes), nodes)
	a.ptrSlab, a.ptrs = resetSlab(a.ptrSlab, a.lentPtrs-len(a.ptrs), ptrs)
	a.extSlab, a.exts = resetSlab(a.extSlab, a.lentExts-len(a.exts), exts)
	a.lentNodes, a.lentPtrs, a.lentExts = nodes, ptrs, exts
}

// Size is how many nodes, pointers and extensions a has room for.
func (a *TreeAlloc) Size() int {
	return len(a.nodeSlab) + len(a.ptrSlab) + len(a.extSlab)
}

// resetSlab returns a slab of at least n zero elements and the n of them to
// hand out: slab itself with its used prefix cleared when it is large
// enough, else a new one.
func resetSlab[T any](slab []T, used, n int) ([]T, []T) {
	if n > len(slab) {
		slab = make([]T, n)
		return slab, slab
	}
	clear(slab[:used])
	return slab, slab[:n]
}

// Node returns a zeroed node.
func (a *TreeAlloc) Node() *Node {
	if len(a.nodes) == 0 {
		return new(Node)
	}
	n := &a.nodes[0]
	a.nodes = a.nodes[1:]
	return n
}

// Ptrs returns an empty slice with room for exactly n pointers (an append
// past n reallocates, as it would from a make of that size).
func (a *TreeAlloc) Ptrs(n int) []*Node {
	if n == 0 {
		return nil
	}
	if len(a.ptrs) < n {
		return make([]*Node, 0, n)
	}
	s := a.ptrs[:0:n]
	a.ptrs = a.ptrs[n:]
	return s
}

// Ext gives n an extension of its own, from the slab: a copy of the one it
// shares with the node it was copied from, or a zero one. The setters that
// follow then write into it instead of allocating one.
func (a *TreeAlloc) Ext(n *Node) {
	if len(a.exts) == 0 {
		if n.extPtr == nil {
			n.extPtr = &nodeExt{}
		} else {
			n.CloneExt()
		}
		return
	}
	e := &a.exts[0]
	a.exts = a.exts[1:]
	if n.extPtr != nil {
		*e = *n.extPtr
		e.shared = false
	}
	n.extPtr = e
}

// CopyIdentity copies into n, a zero node, what identifies src — its kind,
// document order, position, name, value and extension (shared until
// CloneExt) — and not its links: Parent, Children and Attrs stay zero for
// the caller to set. A tree copied node by node (the XSD assertion tree)
// takes this over a whole-struct copy whose links it overwrites anyway.
func (n *Node) CopyIdentity(src *Node) {
	n.Kind, n.order, n.tree = src.Kind, src.order, src.tree
	n.Line, n.Col = src.Line, src.Col
	n.extPtr = src.extPtr
	n.NameRef, n.Value = src.NameRef, src.Value
}

// SetAttrFrom is SetAttr with a new attribute node taken from a.
func (n *Node) SetAttrFrom(a *NodeAlloc, name *Name, value string) *Node {
	for _, at := range n.Attrs {
		if at.NameRef == name || at.Local() == name.Local && at.Space() == name.Space {
			at.Value = value
			return at
		}
	}
	at := a.New()
	at.Kind, at.NameRef, at.Value = KindAttribute, name, value
	at.Parent = n
	if k := len(n.Attrs); k == cap(n.Attrs) && k < 16 && a.HasRoom(max(2, 2*k)) {
		n.Attrs = append(a.List(max(2, 2*k)), n.Attrs...) // (a list that grows, in the slab too)
	}
	n.Attrs = append(n.Attrs, at)
	return at
}

// Append adds child to n, setting the parent link.
func (n *Node) Append(child *Node) {
	child.Parent = n
	n.Children = append(n.Children, child)
}

// SetAttr sets (or replaces) an attribute by expanded name, returning the
// attribute node it set. A COPY routine rebuilding an element's attributes
// needs that node back to carry the source attribute's type information over
// with CopyTypeInfo; callers that only set a value ignore it.
func (n *Node) SetAttr(name Name, value string) *Node {
	for _, a := range n.Attrs {
		if a.Local() == name.Local && a.Space() == name.Space {
			a.Value = value
			return a
		}
	}
	a := NewAttribute(name, value)
	a.Parent = n
	n.Attrs = append(n.Attrs, a)
	return a
}

// SetAttrRef is SetAttr for a shared name (see NewElementRef).
func (n *Node) SetAttrRef(name *Name, value string) *Node {
	for _, a := range n.Attrs {
		if a.NameRef == name || a.Local() == name.Local && a.Space() == name.Space {
			a.Value = value
			return a
		}
	}
	a := NewAttributeRef(name, value)
	a.Parent = n
	n.Attrs = append(n.Attrs, a)
	return a
}

// CopyTypeInfo carries the TYPE-MODEL fields of a node — its XDM type
// annotation and its DTD-derived ID kind — from src to dst.
//
// Every node-rebuild path in the engine (cloneNode, deepCopyInto, snapshotNode,
// and the attribute rebuilds those do through SetAttr) constructs fresh nodes
// field by field, so a field nobody thought to list is silently dropped by all
// of them at once. TypeAnno and IDKind were exactly that: fn:id over an
// xsl:copy-of'd subtree could not see the DTD ID attributes the original
// carried. Rebuild sites call this instead of enumerating the fields, so the
// next field of this kind is added in one place.
//
// It is deliberately NOT the spec's per-instruction type-annotation RETENTION
// rules (XSLT 3.0 §5.7.1: xsl:copy of an element resets to xs:anyType even
// under validation="preserve", while xsl:copy-of keeps annotations verbatim).
// Those need real annotations to act on, and a caller that must strip clears
// the field after copying.
// The overwhelming majority of nodes are schema-unaware (src.extPtr ==
// nil) and copied onto a fresh node (dst.extPtr == nil): that case returns
// from this small function, inlined at the copy sites, and the rest is
// copyTypeInfoExt.
func CopyTypeInfo(dst, src *Node) {
	if dst == nil || src == nil || src.extPtr == nil && dst.extPtr == nil {
		return
	}
	copyTypeInfoExt(dst, src)
}

func copyTypeInfoExt(dst, src *Node) {
	// A schema-unaware source clears dst's seven fields, without allocating
	// dst's ext (the exact per-copy allocation this Node layout exists to
	// avoid) — per field, not by clearing dst.extPtr wholesale, which keeps
	// this function's effect scoped to its own fields, exactly as before.
	if !src.extPtr.typed() { // (an NSList's has no type)
		if dst.extPtr != nil && !dst.extPtr.shared {
			dst.extPtr.TypeAnno = 0
			dst.extPtr.IDKind = 0
			dst.extPtr.SchemaType = nil
			dst.extPtr.Nilled = false
			dst.extPtr.ListTyped = false
			dst.extPtr.ListItemType = nil
			dst.extPtr.ValueType = nil
		}
		return
	}
	to, from := dst.ext(), src.extPtr
	to.TypeAnno = from.TypeAnno
	to.IDKind = from.IDKind
	to.SchemaType = from.SchemaType
	to.Nilled = from.Nilled
	to.ListTyped = from.ListTyped
	to.ListItemType = from.ListItemType
	to.ValueType = from.ValueType
}

// typed reports whether e holds anything copyTypeInfoExt copies: an item of a
// sequence being made has an extension for its place alone (SeqIndex).
func (e *nodeExt) typed() bool {
	return e != nil && !e.shared && (e.TypeAnno != 0 || e.IDKind != 0 || e.SchemaType != nil || e.Nilled ||
		e.ListTyped || e.ListItemType != nil || e.ValueType != nil)
}

// Attr returns the value of the attribute with the given namespace+local, and
// whether it exists.
func (n *Node) Attr(space, local string) (string, bool) {
	for _, a := range n.Attrs {
		if nm := a.NameRef; nm != nil && nm.Local == local && nm.Space == space {
			return a.Value, true
		}
	}
	return "", false
}

// AttrLocal returns a no-namespace attribute value (the common case for XSLT
// instruction attributes like select/match/test).
func (n *Node) AttrLocal(local string) (string, bool) { return n.Attr("", local) }

// Order returns the document-order index of the node.
func (n *Node) Order() int { return int(n.order) }

// Tree returns the creation-ordered stamp of the tree the node was numbered
// in (0 when it never was) — see the tree field.
func (n *Node) Tree() uint64 { return n.tree }

// NewInheritedNamespace creates a namespace node for a binding that is in
// scope on element n but declared on an ancestor (the XDM namespace axis has
// one node per element and in-scope binding). It sorts with n in document
// order — after any preceding element's namespace nodes and before n's
// children — so that (//namespace::*)[1] is the document element's.
func (n *Node) NewInheritedNamespace(prefix, uri string) *Node {
	return &Node{Kind: KindNamespace, NameRef: &Name{Local: prefix}, Value: uri, Parent: n, order: n.order}
}

// Streamed reports whether n is the document node of a StreamReader.
func (n *Node) Streamed() bool { return n.flags&nodeFlagStreamed != 0 }

// Ascending reports whether ns holds distinct nodes of one numbered tree in
// document order, so that FindAscending can search it.
func Ascending(ns []*Node) bool {
	if len(ns) == 0 || ns[0].tree == 0 {
		return false
	}
	for i := 1; i < len(ns); i++ {
		if ns[i].tree != ns[0].tree || ns[i].order <= ns[i-1].order {
			return false
		}
	}
	return true
}

// Before reports whether n, a node of the same numbered tree as m, comes
// before it.
func (n *Node) Before(m *Node) bool { return n.order < m.order }

// CountBefore is the number of nodes of ns, for which Ascending holds, that
// come before n; ok is false when n is of another tree.
func CountBefore(ns []*Node, n *Node) (count int, ok bool) {
	if len(ns) == 0 || n.tree != ns[0].tree {
		return 0, len(ns) == 0
	}
	return sort.Search(len(ns), func(i int) bool { return ns[i].order >= n.order }), true
}

// FindAscending reports whether n is in ns, for which Ascending holds.
func FindAscending(ns []*Node, n *Node) bool {
	if n.tree != ns[0].tree {
		return false
	}
	lo, hi := 0, len(ns)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if ns[m].order < n.order {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo < len(ns) && ns[lo] == n
}

// AppendText appends s to a text node's value. A long value is kept in a
// buffer with room to grow (rareExt.text), so that a text built from many
// pieces costs their length, not its square; the strings handed out before
// share the buffer's front, which is never written again.
func (n *Node) AppendText(s string) {
	if len(n.Value)+len(s) < 512 {
		n.Value += s
		return
	}
	n.appendLongText("", s)
}

// AppendSpaced is AppendText(" " + s).
func (n *Node) AppendSpaced(s string) {
	if len(n.Value)+len(s) < 512 {
		n.Value += " " + s
		return
	}
	n.appendLongText(" ", s)
}

func (n *Node) appendLongText(sep, s string) {
	CheckString(len(n.Value) + len(sep) + len(s))
	e := n.ext()
	var t *textBuf
	if e.rare != nil {
		t = e.rare.text
	}
	// The buffer is n's own only while n.Value is all of it: a copy of the
	// node shares the side struct or carries a copy of it.
	if t == nil || t.owner != n || len(t.b) != len(n.Value) || unsafe.StringData(n.Value) != unsafe.SliceData(t.b) {
		t = &textBuf{owner: n, b: make([]byte, 0, 2*(len(n.Value)+len(sep)+len(s)))}
		t.b = append(t.b, n.Value...)
		e.rare = &rareExt{text: t}
	}
	t.b = append(append(t.b, sep...), s...)
	n.Value = unsafe.String(unsafe.SliceData(t.b), len(t.b))
}

// ChildIndex returns n's position in sibs, its parent's child list, or -1.
// The children of a numbered tree carry strictly increasing Order() indices,
// so the position is found by binary search and confirmed by identity; a list
// the search does not find n in (a tree built at run time, numbered 0
// throughout) is scanned.
func ChildIndex(sibs []*Node, n *Node) int {
	if len(sibs) > 8 {
		if o := n.Order(); o != 0 {
			lo, hi := 0, len(sibs)
			for lo < hi {
				m := int(uint(lo+hi) >> 1)
				if sibs[m].Order() < o {
					lo = m + 1
				} else {
					hi = m
				}
			}
			if lo < len(sibs) && sibs[lo] == n {
				return lo
			}
		}
	}
	for i, c := range sibs {
		if c == n {
			return i
		}
	}
	return -1
}

// Root walks up to the document/root node.
func (n *Node) Root() *Node {
	cur := n
	for cur.Parent != nil {
		cur = cur.Parent
	}
	return cur
}

// LookupPrefix returns the namespace URI in scope for prefix at this node,
// walking up the ancestor chain. The "xml" prefix is always bound. The walks end
// at a document node: it declares nothing, and the namespace nodes a collector
// (NewItemCollector) holds are items beside its children, not in scope for them.
func (n *Node) LookupPrefix(prefix string) (string, bool) {
	if prefix == "xml" {
		return "http://www.w3.org/XML/1998/namespace", true
	}
	for cur := n; cur != nil && cur.Kind != KindDocument; cur = cur.Parent {
		for _, ns := range cur.NSDecls() {
			if ns.Local() == prefix {
				return ns.Value, true
			}
		}
		if prefix == "" && cur.undoesDefault() {
			break
		}
		if cur.NSBarrier() {
			return cur.lookupPastBarrier(prefix)
		}
	}
	return "", false
}

// lookupPastBarrier goes on with LookupPrefix above n, which has NSBarrier: what
// the parent declares is not in scope.
func (n *Node) lookupPastBarrier(prefix string) (string, bool) {
	p := n.Parent
	if p == nil || p.Kind == KindDocument {
		return "", false
	}
	for _, ns := range p.ScopeDecls() {
		if ns.Local() == prefix {
			return "", false
		}
	}
	switch {
	case prefix == "" && p.undoesDefault():
		return "", false
	case p.NSBarrier():
		return p.lookupPastBarrier(prefix)
	case p.Parent == nil:
		return "", false
	}
	return p.Parent.LookupPrefix(prefix)
}

// declsFor returns the declarations of n; hidden asks for those that the child of
// n the walk comes from does not get, which are all n has in scope if n gets
// them from a copy above it (NSAbove).
func (n *Node) declsFor(hidden bool) []*Node {
	if hidden {
		return n.ScopeDecls()
	}
	return n.NSDecls()
}

// undoesDefault reports whether n is an element without a namespace: for it and
// below it no default namespace of an ancestor is in scope, though a constructed
// element holds no declaration that says so (XSLT 3.0 §5.7.1).
func (n *Node) undoesDefault() bool {
	return n.Kind == KindElement && n.Space() == ""
}

// InScopeNamespaces returns all prefix->uri bindings in scope at this node; one
// that hides an ancestor's has the URI "". An element with NSBarrier does not get
// those of its parent, but those of the ancestors above it that the parent has no
// other declaration for (XSLT 3.0 §5.7.1: each constructed element copies its own
// to all its descendants).
func (n *Node) InScopeNamespaces() map[string]string {
	out := map[string]string{}
	noDefault := false
	for cur, hidden := n, false; cur != nil && cur.Kind != KindDocument; cur, hidden = cur.Parent, cur.NSBarrier() {
		for _, ns := range cur.declsFor(hidden) {
			if _, seen := out[ns.Local()]; !seen && !(noDefault && ns.Local() == "") {
				if hidden {
					out[ns.Local()] = ""
				} else {
					out[ns.Local()] = ns.Value
				}
			}
		}
		noDefault = noDefault || cur.undoesDefault()
	}
	return out
}

// StringValue returns the XPath string-value of the node.
func (n *Node) StringValue() string {
	if nd, ok := n.RealItem().(*Node); ok {
		return nd.StringValue() // a node carried by reference (see RealItem)
	}
	switch n.Kind {
	case KindText, KindComment, KindAttribute, KindNamespace:
		return n.Value
	case KindPI:
		return n.Value
	case KindElement, KindDocument:
		if len(n.Children) == 1 {
			// One text child (the common leaf element): its value is the
			// string value, as appendText would copy it.
			if c := n.Children[0]; c.Kind == KindText && c.RealItem() == nil {
				return c.Value
			}
		}
		var b []byte
		b = appendText(b, n)
		return string(b)
	}
	return ""
}

func appendText(b []byte, n *Node) []byte {
	for _, c := range n.Children {
		if nd, ok := c.RealItem().(*Node); ok {
			b = append(b, nd.StringValue()...)
			continue
		}
		switch c.Kind {
		case KindText:
			b = append(b, c.Value...)
		case KindElement:
			b = appendText(b, c)
		}
	}
	return b
}

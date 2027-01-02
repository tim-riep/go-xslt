package xpath

import (
	"fmt"
	"math"
	"math/big"
	"strings"
	"time"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// rangeMaterializeLimit caps the size of an integer range ("a to b"). Our value
// model is eager, so a range larger than this would exhaust memory; such a
// range is an implementation limit (XPDY0130), which XPath 3.1 allows.
const rangeMaterializeLimit = 10_000_000

// rangeOperand atomizes an operand of the `to` operator: () → absent (the range
// is empty — K-RangeExpr-5), a single xs:integer (an untypedAtomic is cast to
// one) → its value, and anything else — decimals and doubles included — is
// XPTY0004 (K-RangeExpr-33..36: 1.1 to 3). xs:integer has no upper bound, so
// neither has an operand (RangeExpr-409: 10^21 to 10^21+3).
func rangeOperand(ctx *Context, o Object) (*big.Int, bool, error) {
	items, err := Atomize(o)
	if err != nil {
		return nil, false, err
	}
	if len(items) == 0 {
		return nil, false, nil
	}
	if len(items) > 1 {
		// XSLT's own backwards-compatible processing (ctx.BC10) restores the
		// function conversion rules' first-item cardinality relaxation here
		// too: "backwards-042: in range expressions (M to N), M or N can be
		// a sequence of integers, and the first-item rule holds".
		if ctx != nil && ctx.BC10 {
			items = items[:1]
		} else {
			return nil, false, fmt.Errorf("err:XPTY0004: range operand is a sequence of %d items", len(items))
		}
	}
	a := items[0].(*Atomic)
	if a.T == XSuntypedAtomic {
		if a, err = CastTo(a, XSinteger); err != nil {
			return nil, false, err
		}
	}
	if !isIntegerType(a.T) {
		return nil, false, fmt.Errorf("err:XPTY0004: %s is not a valid range operand", a.T)
	}
	return a.bigInt(), true, nil
}

// VarResolver resolves variable references.
type VarResolver interface {
	ResolveVar(prefix, local string) (Object, bool)
}

// NamespaceResolver maps a namespace prefix to its URI for the expression's
// static context.
type NamespaceResolver interface {
	ResolveNS(prefix string) (string, bool)
}

// FuncResolver resolves non-core (extension / XSLT) functions. Core XPath
// functions are handled internally and need not be provided.
type FuncResolver interface {
	ResolveFunc(prefix, local string, args []Object, ctx *Context) (Object, bool, error)
}

// Context is the evaluation context for an XPath expression.
type Context struct {
	// Interrupt, when set, is polled throughout a long evaluation — every
	// iteration of for/some/every/"!"/predicates, while a range is built, and
	// on every inline-function call — and a non-nil error stops it there.
	// The host keeps it cheap (it checks its context.Context only every so
	// many polls); nil, the default, costs one comparison.
	Interrupt func() error
	// calls counts the inline-function invocations in progress along this
	// evaluation, shared by every context derived from it (see
	// evalInlineFunc); nil until the first inline function is created.
	calls   *CallDepth
	Node    *xmltree.Node // context node
	Pos     int           // context position (1-based)
	Size    int           // context size
	CtxItem Item          // context item (non-node atomic, for simple map / "." over atomics)
	Vars    VarResolver
	NS      NamespaceResolver
	Funcs   FuncResolver
	// ResolveNamedFunction is an OPTIONAL host hook (set by the XSLT engine;
	// nil for every other caller, including plain XPath/XQuery use of this
	// package) that resolves a named function reference to a callable
	// function item OUTSIDE the built-in F&O catalog — specifically, a
	// user-declared XSLT xsl:function, which this package cannot see on its
	// own (internal/xpath does not, and must not, import internal/xslt).
	// Consulted by fn:function-lookup (function-lookup-001/002: an
	// xsl:function-declared function must be findable through the DYNAMIC
	// fn:function-lookup(name, arity) call, not just a static named-
	// function-reference at the call site) when the built-in catalog has no
	// match for the given (namespace, local, arity). Never consulted when
	// the name resolves into a reserved namespace (fn:/math:/map:/array:/
	// xs:) — isReservedNS already bars an xsl:function from ever living
	// there, so no ambiguity between a built-in and a user function can
	// arise.
	ResolveNamedFunction func(ns, local string, arity int) (*Function, bool)
	// ResolveLookupFunction, when set, is what fn:function-lookup consults
	// instead of ResolveNamedFunction (it may see fewer functions: see the XSLT
	// engine's resolveLookupFunction).
	ResolveLookupFunction func(ns, local string, arity int) (*Function, bool)
	Resolver              ResourceResolver // resolves URIs for unparsed-text/doc/collection (may be nil)
	BaseURI               string           // static base URI of the context document (may be ""); read it through StaticBase, see BaseNode
	HomeDoc               *xmltree.Node    // document root of the module containing the expression (XSLT only; nil otherwise) — doc('')/document('') return this directly rather than re-resolving through Resolver
	// BaseNode, when set, is the node whose base URI (NodeBaseURI, its
	// xml:base chain down from its module's retrieval location) is the
	// static base URI: StaticBase computes it on first use and stores it in
	// BaseURI. The XSLT engine sets it to the stylesheet element an
	// expression is written on, instead of walking that element's ancestors
	// before every evaluation; the few functions that need the static base
	// pay for the walk, once per context. Copied along with BaseURI into
	// every derived context, so a derived context computes the same value.
	BaseNode            *xmltree.Node
	DecimalFormats      map[string]DecimalFormat // named xsl:decimal-format symbols for format-number (may be nil)
	DefaultElemNS       string                   // xpath-default-namespace: namespace for unprefixed element name tests
	DefaultCollation    func(a, b string) int    // [xsl:]default-collation in scope (nil = codepoint collation)
	DefaultCollationURI string                   // its name, for fn:default-collation ("" = the codepoint collation)
	// The bool fields are kept together (one word of the struct): a bool
	// between two words costs eight bytes, and a Context is allocated per
	// predicate, per path step and per simple-map item.
	RootlessTree bool // '/' errors unless the tree root is a document node (XSD assertion trees)
	NoFocus      bool // no focus at all: '.', position(), last() raise XPDY0002 (XSD simple-type assertions)
	// HostPrefixesOnly says the host (XSLT) predeclares no function-namespace
	// prefix: a "fn:" call must find fn bound in NS or it is XPST0081
	// (namespace-6202). Standalone XPath keeps fn predeclared.
	HostPrefixesOnly bool
	// captured is set when a function item retained a POINTER to this
	// context (an inline function, a function-lookup result): such a
	// context may be read again later and so must never be overwritten in
	// place. The per-item loops (applyPredicateOrdered) reuse one scratch
	// context across items only while it is not captured.
	captured bool
	// HostAbsent says that what the host adds to the dynamic context is absent:
	// in a pattern and in a function item called dynamically, an inline function
	// included (XSLT 3.0 §5.3.4: the current group and merge group, the captured
	// substrings, the current output URI).
	HostAbsent bool
	// ViaFunctionItem marks a context that was CAPTURED into a function item
	// by a named function reference, rather than one a direct call sees.
	// XSLT 3.0 §10.3.6 draws exactly this line for a context-dependent
	// function: "the returned function value includes in its closure a copy of
	// the static and dynamic context ... In the case where the context item is
	// a node in a streamed input document, saving the node is not possible.
	// In this case, therefore, the context is saved with an absent focus".
	// Only the host (the XSLT layer) knows which documents are streamed, so
	// the flag records the capture and the host decides what follows from it.
	ViaFunctionItem bool
	// BC10 marks XPath 1.0 backward-compatibility mode (XSLT's own
	// [xsl:]version="1.0", or the QT3 catalog's "xpath-1.0-compatibility"
	// feature). Currently consulted only by fn:generate-id: XPath 1.0's
	// conversion rules take the node-set's FIRST node in document order
	// where 2.0+ requires a true singleton, so generate-id(//*) — a
	// multi-node argument — succeeds instead of XPTY0004
	// (generate-id-018: it then equals generate-id(/*), the root element,
	// which sorts first).
	BC10 bool
	// PatternTop, when non-nil, switches the child and attribute axes to the
	// XSLT 3.0 PATTERN axes child-or-top / attribute-or-top: on the node named
	// here — the top of the tree the pattern is being matched against — those
	// axes ALSO select the context node itself, because a parentless node is
	// nobody's child yet a pattern such as "x/(a|b)" must still reach the
	// children of a parentless <x> (match-265..269/282). It is set ONLY by
	// pattern matching (matchExprPattern); ordinary XPath evaluation leaves it
	// nil and is completely unaffected.
	PatternTop *xmltree.Node
	// SchemaTypes is the optional injected hook a schema-aware caller supplies
	// for derivation-aware type-test/instance-of matching — see
	// SchemaTypeResolver. Nil (the default) means no schema-derivation
	// information is available at all.
	SchemaTypes SchemaTypeResolver
	// XMLVersion is the host's declared XML version ("1.0" is the default
	// when empty, else "1.1"). Currently consulted only by
	// fn:codepoints-to-string's FOCH0001 Char-production check
	// (K-CodepointToStringFunc-8/8a/11/11b/12/12b: the identical codepoint
	// is legal under 1.1's wider Char production — [#x1-#xD7FF] etc,
	// excluding only NUL and the surrogate/noncharacter blocks — but
	// illegal under 1.0's, which additionally excludes every C0 control
	// other than tab/LF/CR).
	XMLVersion string
	// XSDVersion is "1.0" where the host asks for the lexical rules of the
	// XSD 1.0 datatypes: no "+INF" for xs:double and xs:float
	// (K2-SeqExprCast-231, xs-double-004, xs-float-004), no year 0000 in
	// xs:gYear and xs:gYearMonth, the character classes of 1.0 in regular
	// expressions. Otherwise ("" or "1.1") the datatypes are those of XSD 1.1,
	// as xs:dateTimeStamp and the year 0000 of xs:date are, and as schemas are
	// read (F&O 3.1 §1.6 and §18.1.2 leave the version to the implementation).
	XSDVersion string
	// DefaultLanguage is the host's declared default language (an
	// xs:language lexical value, e.g. "fr-CA") for fn:default-language().
	// Empty (the default) falls back to "en" — the QT3 catalog's own
	// dependency type="default-language" value="..." is a HOST
	// CONFIGURATION the harness sets per test case (default-language-006);
	// every other caller leaves this empty and keeps the old hardcoded
	// "en" behavior.
	DefaultLanguage string
	Now             time.Time   // host-supplied fixed "current instant" for a whole transformation/query (zero = fall back to time.Now() lazily) — see nowCache
	nowCache        *time.Time  // the ONE current instant (fn:current-*) of this context and those made from it: Now of the outermost (pin)
	locals          *localScope // for/let/quantified/inline-function bindings
	evalDepth       int         // recursion guard for evalExpr (prevents stack overflow)
	// ArgStack, when a host sets it on the root context of an evaluation
	// (every derived context shares the pointer), is the stack the argument
	// slices of the built-in calls listed in argStackSafe are carved from
	// instead of being allocated per call. Nil: every call allocates.
	ArgStack *ArgStack
}

// ArgStack is a stack of argument slices for built-in function calls (see
// Context.ArgStack and evalFunc): a call pushes its arguments and pops them
// when it returns, so a slice lives exactly as long as the call. Only the
// functions in argStackSafe, which never keep their argument slice, are
// called with one; any other call allocates its slice as before.
type ArgStack struct {
	regs  *regexMemo
	grow  growAs     // growas.go
	depth *CallDepth // of the run, for the calls within it
	buf   []Object
	// out is the slot the string function being called may leave its result
	// in, texts are the slots (textslot.go).
	out   *Atomic
	texts []*Atomic
	// parts are the strings of the string-join calls being evaluated
	// (evalJoin), those of an inner one above those of the outer.
	parts []string
	// nodes is the array a single predicate-free child or attribute step is
	// evaluated into when its node set is read on the spot and then dropped
	// (evalStepScratch): an argument converted to its declared atomic type,
	// a predicate's existence test. It is free again as soon as the reader
	// is done, and no evaluation happens in between — the step itself
	// evaluates nothing — so no stack discipline is needed.
	nodes NodeSet
	// nodeBufs are free arrays for the node sets of a path's steps
	// (evalPathNodes): an evaluation takes two, builds each step's set in
	// one while the other holds the set it reads, and gives both back. A
	// predicate or postfix step evaluated meanwhile takes others, so a set
	// being read is never written over.
	nodeBufs []NodeSet
	// itemBufs are free arrays to gather items in (takeItems).
	itemBufs [][]Item
	// captures counts the captures (Context.capture) of every context
	// sharing this stack: a loop that lends one local binding to every
	// item (evalFor) keeps the binding only while the count stands still.
	captures uint32
	// ctxs are free scratch contexts for the per-item loops (takeCtx).
	ctxs []*Context
	// freeScope heads the scopes to use again, linked by their parent (takeScope).
	freeScope *localScope
	// sibs remembers sibling positions for pattern predicates
	// (siblingPosition); nil until one is asked for.
	sibs *sibMemos
	// ids remembers the documents fn:id and fn:idref searched last.
	ids *idIndexes
	// trees are the numbers of the trees fn:generate-id has seen.
	trees *TreeIDs
	// paths holds the paths evaluated twice from one start (pathMemo),
	// memoNodes the size of their sets, memoBusy the one being evaluated
	// for its memo.
	paths     map[*PathExpr]*pathMemo
	memoNodes int
	memoBusy  *PathExpr
	// eqs holds the index of the long operand each comparison saw last.
	eqs      map[*CompareExpr]*eqCache
	qnames   *xmltree.QNames // of fn:name
	nameVals [16]struct {    // the last results of fn:name and fn:local-name (nameResult)
		name *xmltree.Name
		text string
		v    Object
	}
	lastText textMemo
	// loopNode is the focus of the last long loop (for, some, every), at
	// which the loop's body evaluates every relative path again (memoFocus).
	loopNode *xmltree.Node
	// ints is the last long integer range, keys the last map:keys of a map.
	ints intRange
	keys struct {
		of *Map
		v  Object
	}
	// calls holds what the calls and loops of callmemo.go gave last.
	calls map[callKey]*callMemo
	// growItems, growNodes and growStrs are the arrays of the last long
	// sequences and strings made (grow.go), plain the node set noCarriers
	// answered for last.
	loops     []*loopTest // free ones (newLoopTest)
	wild      wildMemo
	growItems *growBufs[Item]
	growNodes *growBufs[*xmltree.Node]
	growStrs  *strBufs
	plain     NodeSet
	ordered   NodeSet // the same for inOrder
	// runs holds the lists preceding-sibling:: and its kin are parts of.
	runs *axisRuns
	// lookups holds the indexes of the predicates that pick candidates by a
	// value, lastLookup the one used last, that of lastPlan.
	lookups    map[*lookupPlan]*lookupEntry
	lastPlan   *lookupPlan
	lastLookup *lookupEntry
	lookupSets map[*lookupPlan]*lookupRing
	// picked is the kept set lookupStep answered from last, or nil; held the
	// long value a path gave last that a memo keeps for later references too.
	picked *pickSet
	held   valueID
	// pics are the last two pictures fn:format-number was called with.
	pics [2]*numPicture
	// digits is the last picture of fn:format-integer (digitPatternOf).
	digits *digitPattern
	// text is the index of the long string characters were taken from last.
	text *textIndex
	// child is the last lists of children x[$i] picked from, pathSibs the
	// sibling positions fn:path found.
	child    [2]childTable // i[$n] beside i[$n - 1]
	pathSibs pathSiblings
	// treesReused: see TreesReused.
	treesReused bool
	// colls are the collations named by an argument last (namedCollation).
	colls    *collMemo
	nodeCut  nodeCut       // axisruns.go
	rising   [2]NodeSet    // sets known to be in document order, the last one first
	counting *lookupPlan   // the reader wants to know only how many it picks
	cut      cutMemo       // runvalues.go
	holders  [2]holderMemo // pathmemo.go: with children, with element children
	names    nameIndex     // nameindex.go
}

// TreesReused tells s that its host builds one tree after another from the
// same nodes, so that nothing may be remembered by a node's address.
func (s *ArgStack) TreesReused() { s.treesReused = true }

// takeCtx lends a zero scratch context (a new one when none is free).
func (s *ArgStack) takeCtx() *Context {
	if l := len(s.ctxs); l > 0 {
		c := s.ctxs[l-1]
		s.ctxs = s.ctxs[:l-1]
		return c
	}
	return new(Context)
}

// giveCtx takes a scratch context back, cleared so it keeps nothing alive;
// a captured one (a function item holds it) is left to the collector. s
// may be nil, then c is dropped.
func (s *ArgStack) giveCtx(c *Context) {
	if s == nil || c.captured {
		return
	}
	*c = Context{}
	s.ctxs = append(s.ctxs, c)
}

// takeScope lends a scope for one binding; giveScope takes it back when nothing refers to
// it any more. s may be nil.
func (s *ArgStack) takeScope() *localScope {
	if s != nil && s.freeScope != nil {
		l := s.freeScope
		s.freeScope = l.parent
		return l
	}
	return new(localScope)
}

func (s *ArgStack) giveScope(l *localScope) {
	l.val, l.key = nil, ""
	l.parent, s.freeScope = s.freeScope, l
}

// giveBinding gives back what a loop bound its variable with, the scratch context and the
// scope: this one only if no context was captured (captures) since the last item began, gen.
func (s *ArgStack) giveBinding(sub *Context, ls *localScope, gen uint32) {
	s.giveCtx(sub)
	if s != nil && s.captures == gen {
		s.giveScope(ls)
	}
}

// scratchCtx is a scratch context for a per-item loop: lent by the stack
// when there is one, else new.
func scratchCtx(ctx *Context) *Context {
	if ctx != nil && ctx.ArgStack != nil {
		return ctx.ArgStack.takeCtx()
	}
	return new(Context)
}

// maxNodeBuf is the largest array nodeBufs keeps: a step over more nodes
// has its set allocated, as before, and leaves nothing behind.
const maxNodeBuf = 4096

// itemRoom is the size of a new item array to lend, maxItemBufs how many are kept.
const (
	itemRoom    = 16
	maxItemBufs = 8
)

// takeItems lends an array to gather items in (keepItems, dropItems), nil without a stack.
func (s *ArgStack) takeItems() []Item {
	if s == nil {
		return nil
	}
	if k := len(s.itemBufs); k > 0 {
		b := s.itemBufs[k-1]
		s.itemBufs = s.itemBufs[:k-1]
		return b
	}
	return make([]Item, 0, itemRoom)
}

// dropItems takes the array back of which nothing is wanted.
func (s *ArgStack) dropItems(b []Item) {
	if s != nil && cap(b) <= maxNodeBuf && len(s.itemBufs) < maxItemBufs {
		clear(b)
		s.itemBufs = append(s.itemBufs, b[:0])
	}
}

// keepItems returns what was gathered in b, an array takeItems lent or one grown from
// it: a copy of its size, and the array is free again.
func (s *ArgStack) keepItems(b []Item) []Item {
	if s == nil || len(b) > maxNodeBuf {
		return b
	}
	var out []Item
	if len(b) > 0 {
		out = append(make([]Item, 0, len(b)), b...)
	}
	s.dropItems(b)
	return out
}

// takeNodes lends a free node array (nil when none is free: append then
// allocates one, which giveNodes keeps for the next evaluation).
func (s *ArgStack) takeNodes() NodeSet {
	if l := len(s.nodeBufs); l > 0 {
		b := s.nodeBufs[l-1]
		s.nodeBufs = s.nodeBufs[:l-1]
		return b
	}
	return nil
}

// giveNodes returns two lent arrays to the pool. s may be nil (no scratch:
// the arrays are nil too).
func (s *ArgStack) giveNodes(a, b NodeSet) {
	if s == nil {
		return
	}
	if cap(a) != 0 && cap(a) <= maxNodeBuf {
		s.nodeBufs = append(s.nodeBufs, a[:0])
	}
	if cap(b) != 0 && cap(b) <= maxNodeBuf {
		s.nodeBufs = append(s.nodeBufs, b[:0])
	}
}

// NewArgStack returns an empty stack for a root Context.
func NewArgStack() *ArgStack { return &ArgStack{buf: make([]Object, 0, 32)} }

// push reserves n slots on top of the stack, capacity-limited to the slots.
func (s *ArgStack) push(n int) []Object {
	l := len(s.buf)
	if cap(s.buf)-l < n {
		nb := make([]Object, l, 2*cap(s.buf)+n)
		copy(nb, s.buf)
		s.buf = nb
	}
	s.buf = s.buf[:l+n]
	return s.buf[l : l+n : l+n]
}

// pop releases the n slots on top, clearing them so they keep nothing alive.
func (s *ArgStack) pop(n int) {
	l := len(s.buf)
	clear(s.buf[l-n : l])
	s.buf = s.buf[:l-n]
}

// maxEvalDepth bounds the static recursion of one expression evaluation. Real
// XPath nests only a few dozen deep; a pathological or cyclic AST that would
// otherwise overflow the goroutine stack (unrecoverable) errors out instead.
const maxEvalDepth = 3000

// ResourceResolver resolves a URI to external content for fn:unparsed-text,
// fn:doc and fn:collection. Relative URIs are resolved against Context.BaseURI by
// the caller before lookup. A nil resolver makes those functions report the
// resource as unavailable.
type ResourceResolver interface {
	// ResolveText returns the text content of a URI and whether it exists.
	ResolveText(uri string) (string, bool)
	// ResolveDoc returns the parsed document node for a URI and whether it exists.
	ResolveDoc(uri string) (*xmltree.Node, bool)
}

// CollectionResolver is the optional extension a ResourceResolver may also
// implement to answer fn:collection. The empty URI names the default
// collection. A resolver that does not implement it leaves every collection
// unavailable (and the default collection empty).
type CollectionResolver interface {
	// ResolveCollection returns the nodes of the collection named by uri
	// (already resolved against the static base URI), or why there are none.
	ResolveCollection(uri string) ([]*xmltree.Node, error)
	// CollectionURIs returns the URIs of the resources in that collection,
	// which it does not read.
	CollectionURIs(uri string) ([]string, error)
}

// ResourceErrors is the optional extension of a ResourceResolver that can say why
// the resource asked for last was not there.
type ResourceErrors interface{ LastResourceError() error }

// WhyMissing is ": " and the reason why r had no answer, "" if it does not say.
func WhyMissing(r ResourceResolver) string {
	if re, ok := r.(ResourceErrors); ok {
		if err := re.LastResourceError(); err != nil {
			return ": " + xmltree.Placed(err).Error()
		}
	}
	return ""
}

// TextParser is the optional extension of a ResourceResolver that reads the external
// DTD and entities a text given to fn:parse-xml names, by references relative to base,
// the static base URI (F&O 3.1 §14.7.1). done is false where the host does not allow it:
// then nothing was read.
type TextParser interface {
	ParseText(src, base string) (doc *xmltree.Node, done bool, err error)
}

// SchemaTypeResolver answers schema-type derivation questions a schema-aware
// caller supplies via Context.SchemaTypes — the injected hook that lets
// element(name,type)/instance-of/etc. do DERIVATION-aware matching ("is this
// node's type T, or a subtype of T") without internal/xpath importing
// internal/xsd (which would cycle: xmltree <- xpath <- xsd). Exact type-name
// IDENTITY needs no hook at all — xmltree.Node.SchemaType is compared
// directly. A nil resolver (the default: no schema imported, or a
// non-schema-aware caller) makes every derivation query answer false, which
// is the correct, conservative reading of "nothing is known to derive from
// anything" rather than an error.
type SchemaTypeResolver interface {
	// DerivesFrom reports whether got IS want, or derives from it by
	// extension/restriction (for a type) or substitution-group membership
	// (for an element declaration's type).
	DerivesFrom(got, want xmltree.SchemaTypeName) bool
}

// localScope is a chain of in-expression variable bindings (for/let/etc.).
type localScope struct {
	parent *localScope
	key    string
	val    Object
}

func (s *localScope) lookup(k string) (Object, bool) {
	for ; s != nil; s = s.parent {
		if s.key == k {
			return s.val, true
		}
	}
	return nil, false
}

// withLocal returns a child context with an additional local binding.
func withLocal(ctx *Context, key string, val Object) *Context {
	var c Context
	c.copyOf(ctx)
	c.locals = &localScope{parent: ctx.locals, key: key, val: val}
	return &c
}

// varKey computes the lookup key for a variable reference (Clark notation).
func varKey(ctx *Context, prefix, local string) string {
	if prefix == "" {
		return local
	}
	uri := ""
	if bracedURI, ok := bracedVarPrefix(prefix); ok {
		// $Q{uri}local (splitVarName): the URI is explicit.
		uri = bracedURI
	} else if ctx.NS != nil {
		uri, _ = ctx.NS.ResolveNS(prefix)
	}
	if uri == "" {
		return local
	}
	return "{" + uri + "}" + local
}

// bracedVarPrefix recognises the "Q{uri}" pseudo-prefix splitVarName produces
// for a braced variable name, returning the URI.
func bracedVarPrefix(prefix string) (string, bool) {
	if strings.HasPrefix(prefix, "Q{") && strings.HasSuffix(prefix, "}") {
		return prefix[2 : len(prefix)-1], true
	}
	return "", false
}

// varPrefixKey normalises a variable's prefix for static (parse-time)
// comparison: the braced no-namespace form Q{} is the same as no prefix.
func varPrefixKey(prefix string) string {
	if uri, ok := bracedVarPrefix(prefix); ok {
		return uri
	}
	return prefix
}

func firstItem(o Object) Item {
	if itemCount(o) == 0 {
		return ""
	}
	return itemAt(o, 0)
}

// asPositionalInt reports whether a predicate value is a numeric (positional)
// predicate, returning its integer value. Atomizing first (rather than a raw
// type switch on o) recovers a singleton numeric even when it arrives as a
// *xmltree.Node — a for-each/filter/analyze-string context item over an
// atomic sequence is modelled as a synthetic, TypeAnno-stamped text node
// (see execForEach), so a variable bound to "." there and then used as a
// predicate ($expected[$n]) must still be recognized as positional, not
// silently fall through to an always-true effective-boolean-value test
// (format-date-en-013/014).
func asPositionalInt(o Object) (int, bool) {
	if itemCount(o) != 1 {
		return 0, false
	}
	item := itemAt(o, 0)
	// "If the value of the predicate expression is a singleton ATOMIC VALUE
	// of a numeric type ... otherwise the effective boolean value"
	// (XPath 3.1 §3.3.3). A NODE is not an atomic value, however its typed
	// value atomizes — which is the whole reason a[@b] is an existence test
	// and not a position test. Atomizing first (as this did) only ever agreed
	// with the spec by accident, because an unvalidated node atomizes to
	// xs:untypedAtomic, which is not numeric: the moment a schema annotates
	// @b as xs:integer, $d[self::node()] silently became "position() eq 8"
	// (import-schema-026/027/028). The same trap reaches a SynthCtx wrapper
	// node standing for an atomic for-each item.
	if _, isNode := item.(*xmltree.Node); isNode {
		return 0, false
	}
	// Bare Go scalars still reach here as items (the engine's XPath-1.0-era
	// representation of a number), so atomize the single non-node item rather
	// than requiring an *Atomic outright. A bare boolean or string (the
	// value of most predicates) would atomize to a non-numeric value: no
	// need to build it.
	switch item.(type) {
	case bool, string:
		return 0, false
	}
	a, err := toAtomic(item)
	if err != nil || !a.IsNumeric() {
		return 0, false
	}
	return positionalIndex(a.Float()), true
}

// positionalIndex maps a numeric predicate value to the position it selects.
// A non-integral value or NaN equals no position at all — (1, 2, 3)[1.1] is
// empty (K-FilterExpr-11/12) — so it maps to -1, which never matches.
func positionalIndex(f float64) int {
	if !(math.Abs(f) <= farPosition) || f != math.Trunc(f) {
		return -1
	}
	return int(f)
}

// Eval evaluates the parsed expression in ctx.
func (p *Parsed) Eval(ctx *Context) (Object, error) {
	if err := p.checkPrefixedVarRefs(ctx); err != nil {
		return nil, err
	}
	return evalExpr(p.root, ctx)
}

// EvalNodes is Eval returning a path's node set as it is: isNodes reports
// that ns is the value (v is then nil); otherwise v is the value exactly as
// Eval returns it. A host that only reads the nodes of a select, test or
// key expression saves the boxing of the set into an Object this way.
func (p *Parsed) EvalNodes(ctx *Context) (ns NodeSet, v Object, isNodes bool, err error) {
	if err := p.checkPrefixedVarRefs(ctx); err != nil {
		return nil, nil, false, err
	}
	ns, v, isPath, err := evalNodes(p.root, ctx)
	if !isPath {
		v, err = evalExpr(p.root, ctx)
	}
	if err != nil {
		return nil, nil, false, err
	}
	if isPath && v == nil {
		return ns, nil, true, nil
	}
	return nil, v, false, nil
}

// EvalNodesInto is EvalNodes for a host that reads the node set before its
// next evaluation and never keeps it: a path of one predicate-free child or
// attribute step is then built in buf's array when that has room (an
// xsl:value-of or attribute value template's select, an xsl:if test, a key's
// use expression): inBuf reports that, and ns aliases buf or, when it
// outgrew buf, is the array the host keeps as its buf (ns[:0]). Anything
// else is evaluated as EvalNodes does, with inBuf false.
//
// With text the host does the same with v: it takes the string value before its
// next evaluation and never keeps v, which may be a text slot (textslot.go).
func (p *Parsed) EvalNodesInto(ctx *Context, buf NodeSet, text bool) (ns NodeSet, v Object, isNodes, inBuf bool, err error) {
	if st := unionStep(p.root); st != nil {
		if err := p.checkPrefixedVarRefs(ctx); err != nil {
			return nil, nil, false, false, err
		}
		if ns, ok, err := evalStepScratch(st, ctx, buf); ok {
			if err != nil {
				return nil, nil, false, false, err
			}
			return ns, nil, true, true, nil
		}
	} else if sp := scratchPath(p.root); sp != nil && ctx != nil {
		// A path of several steps: its last step's set is built in buf
		// (evalPathInto), the steps before it as EvalNodes builds them.
		if err := p.checkPrefixedVarRefs(ctx); err != nil {
			return nil, nil, false, false, err
		}
		ns, v, inBuf, err = evalPathCountedInto(sp, ctx, &buf, 0)
		if err != nil {
			return nil, nil, false, false, err
		}
		if inBuf {
			return ns, nil, true, true, nil
		}
		if v == nil {
			return ns, nil, true, false, nil
		}
		return nil, v, false, false, nil
	} else if _, self := p.root.(*ContextItemExpr); self && ctx != nil && ctx.CtxItem == nil && ctx.Node != nil && !ctx.Node.SynthCtx() {
		return append(buf, ctx.Node), nil, true, true, nil // "." as evalNodeContextItemExpr gives it
	} else if seq, isSeq := p.root.(*SequenceExpr); isSeq && ctx != nil && ctx.ArgStack != nil {
		if err := p.checkPrefixedVarRefs(ctx); err != nil {
			return nil, nil, false, false, err
		}
		if ns, ok := evalStepsInto(seq, ctx, buf); ok {
			return ns, nil, true, true, nil
		}
	} else if f := textCall(p.root); f != nil && text && ctx != nil && ctx.ArgStack != nil {
		if err := p.checkPrefixedVarRefs(ctx); err != nil {
			return nil, nil, false, false, err
		}
		v, err = f.evalToSlot(ctx, ctx.ArgStack.textSlot(len(ctx.ArgStack.buf)))
		return nil, v, false, false, err
	} else if c, ok := p.root.(*StringConcatExpr); ok && text && ctx != nil && ctx.ArgStack != nil {
		if err := p.checkPrefixedVarRefs(ctx); err != nil {
			return nil, nil, false, false, err
		}
		v, err = evalStringConcatInto(c, ctx, ctx.ArgStack.textSlot(len(ctx.ArgStack.buf)))
		return nil, v, false, false, err
	}
	ns, v, isNodes, err = p.EvalNodes(ctx)
	return ns, v, isNodes, false, err
}

// checkPrefixedVarRefs is Eval's static check of the namespace prefixes of
// the variable references, decided once per parsed expression.
func (p *Parsed) checkPrefixedVarRefs(ctx *Context) error {
	pv := p.prefVars.Load()
	if pv == 0 {
		pv = 1
		if hasPrefixedVarRef(p.root) {
			pv = 2
		}
		p.prefVars.Store(pv)
	}
	if pv == 2 {
		return checkStaticVarRefPrefixes(p.root, ctx)
	}
	return nil
}

// hasPrefixedVarRef reports whether the tree holds a variable reference that
// checkStaticVarRefPrefixes would resolve — the walk and the test are that
// function's own, so it fails only where this answers true.
func hasPrefixedVarRef(root Expr) bool {
	found := false
	strmWalk(root, func(e Expr) bool {
		if found {
			return false
		}
		if v, ok := e.(*VarRef); ok && v.Prefix != "" && !strings.HasPrefix(v.Prefix, "Q{") {
			found = true
			return false
		}
		return true
	})
	return found
}

// checkStaticVarRefPrefixes performs the ONE static, lexical check XPath 3.1's
// "expressions must not be rewritten in such a way as to create or remove
// static errors" requirement needs for a namespace-prefixed variable
// reference: resolving a QName's namespace prefix is a STATIC check,
// independent of whether the branch containing it is ever dynamically
// reached (errors-and-optimization-7: `if (true()) then 1 else let
// $unbound:var := 2 return $unbound:var` must raise XPST0081 even though the
// `else` branch referencing $unbound:var is never evaluated). Walking the
// WHOLE parsed tree unconditionally — rather than deferring to the lazy
// per-VarRef lookup evalExpr already does when a reference is actually
// reached — is what makes this static rather than dynamic. Deliberately
// narrow: only $prefix:name variable references are checked (not function
// calls, type names, or node-test prefixes, each already enforced by its own
// existing static check elsewhere), and only the prefix's NAMESPACE BINDING
// (not whether a variable of that name is actually declared — that really is
// dynamic, XPath having no static variable-declaration scope of its own for
// a bare expression).
func checkStaticVarRefPrefixes(root Expr, ctx *Context) error {
	var ns NamespaceResolver
	if ctx != nil {
		ns = ctx.NS
	}
	var staticErr error
	strmWalk(root, func(e Expr) bool {
		if staticErr != nil {
			return false
		}
		v, ok := e.(*VarRef)
		if !ok || v.Prefix == "" || strings.HasPrefix(v.Prefix, "Q{") {
			// An empty prefix needs no binding; a braced-EQName pseudo-prefix
			// ($Q{uri}local) already carries its namespace URI literally, with
			// no lexical prefix to resolve at all (see evalEnv.ResolveVar).
			return true
		}
		if ns == nil {
			staticErr = fmt.Errorf("err:XPST0081: prefix %q has no namespace binding", v.Prefix)
			return false
		}
		if _, ok := ns.ResolveNS(v.Prefix); !ok {
			staticErr = fmt.Errorf("err:XPST0081: prefix %q has no namespace binding", v.Prefix)
			return false
		}
		return true
	})
	return staticErr
}

// evalExpr evaluates e, counting the nesting depth on ctx. The counting lives
// in this small wrapper, apart from the dispatch in evalExprNode, because a
// defer in a function with as many returns as that switch cannot be
// open-coded: the runtime then registers and runs it through the defer chain
// on every single call, which was a measurable share of every evaluation.
// Here it is open-coded and runs on the same paths (a panic included).
func errNesting() error { return fmt.Errorf("err:XPDY0001: expression nesting too deep") }

func evalExpr(e Expr, ctx *Context) (Object, error) {
	if ctx == nil {
		return evalExprNode(e, ctx)
	}
	ctx.evalDepth++
	if ctx.evalDepth > maxEvalDepth {
		ctx.evalDepth--
		return nil, errNesting()
	}
	// No defer: a panic ends the run (the facades recover at the top and
	// drop the context's engine; nothing inside resumes one), so the depth
	// is restored on return alone.
	v, err := evalExprNode(e, ctx)
	ctx.evalDepth--
	return v, err
}

// evalExprNode is evalExpr's dispatch on the expression's kind.
func evalExprNode(e Expr, ctx *Context) (Object, error) {
	// The three kinds met most, before the search over all of them.
	if n, ok := e.(*FuncCall); ok {
		return evalFunc(n, ctx, nil)
	}
	if n, ok := e.(*VarRef); ok {
		return evalNodeVarRef(n, ctx)
	}
	if n, ok := e.(*PathExpr); ok {
		return evalNodePathExpr(n, ctx)
	}
	switch n := e.(type) {
	case *LiteralExpr:
		return n.Val, nil
	case *UnaryExpr:
		return evalNodeUnaryExpr(n, ctx)
	case *BinaryExpr:
		return evalBinary(n, ctx)
	case *UnionExpr:
		return evalNodeUnionExpr(n, ctx)
	case *FilterExpr:
		return evalFilter(n, ctx)
	case *ContextItemExpr:
		return evalNodeContextItemExpr(n, ctx)
	case *CompareExpr:
		return evalCompareExpr(n, ctx)
	case *StringConcatExpr:
		return evalStringConcat(n, ctx)
	case *IntersectExceptExpr:
		return evalIntersectExcept(n, ctx)
	case *InstanceOfExpr:
		return evalNodeInstanceOfExpr(n, ctx)
	case *TreatExpr:
		return evalNodeTreatExpr(n, ctx)
	case *CastExpr:
		return evalCast(n, ctx)
	case *ArrowExpr:
		return evalArrow(n, ctx)
	case *SimpleMapExpr:
		return evalSimpleMap(n, ctx)
	case *NamedFuncRef:
		return evalNodeNamedFuncRef(n, ctx)
	case *Placeholder:
		return nil, fmt.Errorf("err:XPST0003: argument placeholder '?' outside a function call")
	case *SequenceExpr:
		if n.literals {
			return n.literalList(), nil
		}
		return evalSequence(n, ctx)
	case *RangeExpr:
		return evalRange(n, ctx)
	case *IfExpr:
		return evalNodeIfExpr(n, ctx)
	case *ForExpr:
		return evalForExpr(n, ctx)
	case *LetExpr:
		return evalNodeLetExpr(n, ctx)
	case *QuantExpr:
		return evalNodeQuantExpr(n, ctx)
	case *MapExpr:
		return evalNodeMapExpr(n, ctx)
	case *ArrayExpr:
		return evalArray(n, ctx)
	case *InlineFunc:
		return evalNodeInlineFunc(n, ctx)
	case *LookupExpr:
		return evalLookup(n, ctx)
	case *DynCall:
		return evalNodeDynCall(n, ctx)
	}
	return nil, fmt.Errorf("cannot evaluate expression %T", e)
}

func evalNodeVarRef(n *VarRef, ctx *Context) (Object, error) {
	if ctx.locals != nil {
		if v, ok := ctx.locals.lookup(varKey(ctx, n.Prefix, n.Local)); ok {
			return v, nil
		}
	}
	if ctx.Vars != nil {
		if v, ok := ctx.Vars.ResolveVar(n.Prefix, n.Local); ok {
			return v, nil
		}
	}
	return nil, fmt.Errorf("err:XPST0008: undefined variable $%s", qn(n.Prefix, n.Local))
}

func evalNodeUnaryExpr(n *UnaryExpr, ctx *Context) (Object, error) {
	v, err := evalExpr(n.X, ctx)
	if err != nil {
		return nil, err
	}
	return unaryArith(ctx, v, !n.Plus)
}

func evalNodeUnionExpr(n *UnionExpr, ctx *Context) (Object, error) {
	ns, err := evalUnionNodes(n, ctx)
	if err != nil {
		return nil, err
	}
	return ns, nil
}

// evalUnionNodes is a union's value.
func evalUnionNodes(n *UnionExpr, ctx *Context) (NodeSet, error) {
	if ls, rs := unionStep(n.L), unionStep(n.R); ls != nil && rs != nil &&
		ctx != nil && ctx.Node != nil && !ctx.Node.SynthCtx() && ctx.PatternTop == nil &&
		ctx.evalDepth < maxEvalDepth {
		return evalStepUnion(ls, rs, ctx)
	}
	ls, err := unionOperand(n.L, ctx)
	if err != nil {
		return nil, err
	}
	rs, err := unionOperand(n.R, ctx)
	if err != nil {
		return nil, err
	}
	if len(rs) == 0 && alreadyNormalized(ls) {
		return ls[:len(ls):len(ls)], nil
	}
	if len(ls) == 0 && alreadyNormalized(rs) {
		return rs[:len(rs):len(rs)], nil
	}
	if u, ok := argStackOf(ctx).widerPart(ls, rs, ctx); ok {
		return u, nil
	}
	if u, ok := argStackOf(ctx).joinOrdered(ls, rs); ok {
		return u, nil
	}
	if s := argStackOf(ctx); !disableLazy && s.ascending(ls) && s.ascending(rs) && ls[0].Tree() == rs[0].Tree() {
		return uniteSets(ls, rs), nil
	}
	// One exactly sized allocation (the two chained appends grew the
	// result twice for "@*|node()", the most evaluated union there is).
	u := make(NodeSet, 0, len(ls)+len(rs))
	u = append(u, ls...)
	u = append(u, rs...)
	return u.normalize(), nil
}

// unionOperand is the value of an operand of a union, which has to be nodes.
func unionOperand(e Expr, ctx *Context) (NodeSet, error) {
	ns, v, isPath, err := evalNodes(e, ctx)
	if isPath && err == nil && v == nil {
		return ns, nil
	}
	if !isPath {
		v, err = evalExpr(e, ctx)
	}
	if err != nil {
		return nil, err
	}
	return nodeSetOperand(v, "union")
}

func evalNodePathExpr(n *PathExpr, ctx *Context) (Object, error) {
	ns, v, _, err := evalPathInto(n, ctx, asObject, 0)
	if err != nil {
		return nil, err
	}
	if v != nil {
		return v, nil
	}
	return ns, nil
}

func evalNodeContextItemExpr(n *ContextItemExpr, ctx *Context) (Object, error) {
	if ctx.CtxItem != nil {
		return singleItem(ctx.CtxItem), nil
	}
	if ctx.Node != nil {
		// A SynthCtx text node is not a real node: it is the host's
		// stand-in for an ATOMIC context item (xsl:for-each /
		// xsl:apply-templates / xsl:analyze-string over a non-node
		// sequence). When the host recorded the item's original type
		// (TypeAnno), "." must yield that ATOMIC VALUE, not the stand-in
		// node — otherwise "." instance of xs:integer, ". gt 0" and
		// friends see a node and silently answer the wrong thing
		// (match-127..135, match-240*).
		if ctx.Node.SynthCtx() {
			if a, ok := nodeTypedValue(ctx.Node); ok {
				return singleItem(a), nil
			}
		}
		return setOf(ctx.Node), nil
	}
	if ctx.NoFocus {
		return nil, fmt.Errorf("err:XPDY0002: the context item is absent")
	}
	return emptySeq, nil
}

func evalNodeInstanceOfExpr(n *InstanceOfExpr, ctx *Context) (Object, error) {
	if err := checkBareTypes(n.Type, ctx); err != nil {
		return nil, err
	}
	v, err := evalExpr(n.X, ctx)
	if err != nil {
		return nil, err
	}
	return MatchesSeqTypeCtx(n.Type, v, ctx), nil
}

func evalNodeTreatExpr(n *TreatExpr, ctx *Context) (Object, error) {
	if err := checkBareTypes(n.Type, ctx); err != nil {
		return nil, err
	}
	v, err := evalExpr(n.X, ctx)
	if err != nil {
		return nil, err
	}
	if !MatchesSeqTypeCtx(n.Type, v, ctx) {
		return nil, fmt.Errorf("err:XPDY0050: value does not match treated type")
	}
	return v, nil
}

func evalNodeNamedFuncRef(n *NamedFuncRef, ctx *Context) (Object, error) {
	ref := n
	ns := ref.URI
	if ns == "" {
		var ok bool
		ns, ok = nsForKnownPrefix(ref.Prefix)
		if !ok && ctx.NS != nil {
			ns, _ = ctx.NS.ResolveNS(ref.Prefix)
		}
	}
	if fn, ok := lookupFunction(ctx, ns, ref.Local, ref.Arity); ok {
		return fn, nil
	}
	// A host-declared function (an xsl:function) referenced by name: take
	// the host's own function item, which carries its DECLARED signature,
	// rather than falling through to the untyped name-dispatch wrapper
	// below (higher-order-functions-032/033/034 test local:f#2 against
	// typed function tests).
	if ctx != nil && ctx.ResolveNamedFunction != nil && ns != "" {
		if fn, ok := ctx.ResolveNamedFunction(ns, ref.Local, ref.Arity); ok {
			return fn, nil
		}
	}
	// A KNOWN standard function referenced at an arity it does not have is
	// a static error (fn:unparsed-text#0 / #3 — XPST0017), not a deferred
	// dynamic failure.
	if lo, hi, known := stdArity(ns, ref.Local); known {
		if stdArityOutside(ns, ref.Local, lo, hi, ref.Arity) {
			return nil, fmt.Errorf("err:XPST0017: %s#%d does not exist", ref.Local, ref.Arity)
		}
	} else if ns == nsFn && ctx.Funcs == nil {
		// An fn: name that is neither implemented nor catalogued does not
		// exist (environment-variable-003/004: fn:environment-variables#0).
		// With a host resolver the name may still be a host-supplied
		// function (XSLT's current#0, key#2 …), so only a pure XPath
		// context can reject it statically.
		return nil, fmt.Errorf("err:XPST0017: function fn:%s#%d does not exist", ref.Local, ref.Arity)
	}
	// Fall back to name dispatch (host/user functions not in our registries).
	prefix := ref.Prefix
	if prefix == "" && ref.URI != "" {
		prefix = bracedPrefixForURI(ref.URI)
	}
	if prefix == "" && ref.Local == "current" && ref.Arity == 0 {
		// current() relies on the LEXICAL context of its own direct call
		// site (the innermost enclosing expression's initial focus); it
		// has no meaning called indirectly through a dereferenced
		// function item, so referencing it as current#0 and invoking it
		// dynamically is always a dynamic error (XTDE1360), regardless of
		// whether a context item happens to be available at the call
		// site.
		return sigApply(&Function{Arity: 0, Name: "current", NS: ns, Call: func(args []Object) (Object, error) {
			return nil, fmt.Errorf("err:XTDE1360: current() may not be called via a dynamic function reference")
		}}), nil
	}
	if ref.Local == "current-output-uri" && ref.Arity == 0 && (ns == nsFn || ns == "") {
		// Like current#0 above, fn:current-output-uri has no meaning when
		// reached through a function item: there is no result document
		// being written at the point of a dynamic call, so it yields the
		// empty sequence (current-output-uri-016, W3C bug 30411).
		return sigApply(&Function{Arity: 0, Name: "current-output-uri", NS: ns, Call: func(args []Object) (Object, error) {
			return emptySeq, nil
		}}), nil
	}
	if prefix == "" && ref.Arity == 0 {
		// Same rule as current#0 above for the grouping functions: the
		// current group and current grouping key are parts of the XSLT
		// dynamic context that a function item does not capture, so a call
		// made THROUGH such an item never has them — even when the call
		// happens to sit inside some other xsl:for-each-group
		// (for-each-group-090 invokes an outer group's current-group#0
		// from inside an inner grouping and must still fail).
		switch ref.Local {
		case "current-group":
			return sigApply(&Function{Arity: 0, Name: ref.Local, NS: ns, Call: func(args []Object) (Object, error) {
				return nil, fmt.Errorf("err:XTDE1061: current-group() may not be called via a dynamic function reference")
			}}), nil
		case "current-grouping-key":
			return sigApply(&Function{Arity: 0, Name: ref.Local, NS: ns, Call: func(args []Object) (Object, error) {
				return nil, fmt.Errorf("err:XTDE1071: current-grouping-key() may not be called via a dynamic function reference")
			}}), nil
		}
	}
	if prefix == "" && ref.Local == "regex-group" && ref.Arity == 1 {
		// XSLT 3.0 §5.3.4: the captured substrings belong to the dynamic
		// context of the xsl:analyze-string that is being evaluated, and a
		// dynamic function call has none — so regex-group() reached
		// through a function item sees no captured substrings and returns
		// a zero-length string, rather than the groups of whatever
		// xsl:analyze-string happens to enclose the CALL (regex-090/091:
		// $g(2) inside a nested analyze-string is "", not "222").
		return sigApply(&Function{Arity: 1, Name: "regex-group", NS: ns, Call: func(args []Object) (Object, error) {
			return "", nil
		}}), nil
	}
	// The captured context is marked so a host function that depends on
	// the focus can tell it was reached THROUGH a function item — see
	// Context.ViaFunctionItem and XSLT 3.0 §10.3.6.
	captured := ctx
	if captured != nil {
		// The function item keeps ctx (or a copy of it, which still
		// points at the host's resolvers): see Context.capture.
		ctx.capture()
		if !captured.ViaFunctionItem || captured.BC10 {
			c := *captured
			c.ViaFunctionItem, c.HostAbsent = true, true
			c.BC10 = false // (forItem)
			captured = &c
		}
	}
	return sigApply(&Function{Arity: ref.Arity, Name: ref.Local, NS: ns, Call: func(args []Object) (Object, error) {
		return dispatchFunc(prefix, ref.Local, args, captured)
	}}), nil
}

func evalNodeIfExpr(n *IfExpr, ctx *Context) (Object, error) {
	cb, err := evalBool(n.Cond, ctx)
	if err != nil {
		return nil, err
	}
	if cb {
		return evalExpr(n.Then, ctx)
	}
	return evalExpr(n.Else, ctx)
}

func evalNodeLetExpr(n *LetExpr, ctx *Context) (Object, error) {
	// One scratch context serves the bindings and the body, and the scopes are used
	// again, both while no function item holds them (as in evalForOver).
	stack := ctx.ArgStack
	var gen uint32
	if stack != nil {
		gen = stack.captures
	}
	outer := ctx.locals
	var cur *Context
	for _, b := range n.Binds {
		from := cur
		if cur == nil {
			from = ctx
		}
		v, err := evalExpr(b.Seq, from)
		if err != nil {
			return nil, err
		}
		if cur == nil || cur.captured {
			cur = scratchCtx(ctx)
			cur.copyOf(from)
			cur.captured = false
		}
		s := stack.takeScope()
		s.parent, s.key, s.val = cur.locals, varKey(cur, b.Prefix, b.Local), v
		cur.locals = s
	}
	v, err := evalExpr(n.Body, cur)
	if err != nil {
		return nil, err
	}
	if stack != nil && stack.captures == gen {
		for s := cur.locals; s != outer; {
			next := s.parent
			stack.giveScope(s)
			s = next
		}
	}
	stack.giveCtx(cur)
	return v, nil
}

func evalNodeQuantExpr(n *QuantExpr, ctx *Context) (Object, error) {
	ok, err := evalQuantExpr(n, ctx)
	return ok, err
}

func evalNodeMapExpr(n *MapExpr, ctx *Context) (Object, error) {
	m, room := newMapBlock(len(n.Keys))
	for i := range n.Keys {
		var kv Object
		var err error
		if lit, ok := n.Keys[i].(*LiteralExpr); ok {
			kv = lit.stringAtom()
		} else if kv, err = evalExpr(n.Keys[i], ctx); err != nil {
			return nil, err
		}
		vv, err := evalExpr(n.Vals[i], ctx)
		if err != nil {
			return nil, err
		}
		// A map key must be EXACTLY ONE atomic value (MapConstructor-023:
		// a filtered range yielding 0 or 2+ items is XPTY0004).
		key, count, err := atomizeOperand(kv)
		if err != nil {
			return nil, err
		}
		if count != 1 {
			return nil, fmt.Errorf("err:XPTY0004: a map key must be a single atomic value, got %d items", count)
		}
		if !m.fill(&room[i], key, vv) {
			return nil, fmt.Errorf("err:XQDY0137: duplicate key in map constructor")
		}
	}
	return m, nil
}

func evalNodeInlineFunc(n *InlineFunc, ctx *Context) (Object, error) {
	for _, pt := range n.ParamTypes {
		if err := checkBareTypes(pt, ctx); err != nil {
			return nil, err
		}
	}
	if err := checkBareTypes(n.RetType, ctx); err != nil {
		return nil, err
	}
	return evalInlineFunc(n, ctx), nil
}

func evalNodeDynCall(n *DynCall, ctx *Context) (Object, error) {
	baseV, err := evalExpr(n.Base, ctx)
	if err != nil {
		return nil, err
	}
	holes := 0
	for _, a := range n.Args {
		if _, ok := a.(*Placeholder); ok {
			holes++
		}
	}
	if holes == 0 {
		// The callee is exactly one item (xqhof12: a sequence of four
		// functions applied to an argument is XPTY0004).
		if c := itemCount(baseV); c != 1 {
			return nil, fmt.Errorf("err:XPTY0004: dynamic function call on %d items", c)
		}
		if len(n.Args) == 1 && isArith(n.Args[0]) {
			res, done, v, err := callAt(firstItem(baseV), n.Args[0], ctx)
			if done || err != nil {
				return res, err
			}
			return callItemAsFunction(firstItem(baseV), []Object{v})
		}
		if m, ok := firstItem(baseV).(*Map); ok && len(n.Args) == 1 {
			// A map lookup, $m($k): the one argument is the key, with
			// no argument slice around it (callItemAsFunction's map
			// case, which reads the key the same way).
			k, err := evalExpr(n.Args[0], ctx)
			if err != nil {
				return nil, err
			}
			return mapCallGet(m, k)
		}
		if a, ok := firstItem(baseV).(*Array); ok && len(n.Args) == 1 {
			i, err := evalExpr(n.Args[0], ctx)
			if err != nil {
				return nil, err
			}
			return arrayCallGet(a, i)
		}
		// A function that only reads its arguments finds them on the stack.
		var args []Object
		fn, isFunc := firstItem(baseV).(*Function)
		lent := isFunc && fn.readArgs && ctx != nil && ctx.ArgStack != nil
		if lent {
			args = ctx.ArgStack.push(len(n.Args))
		} else {
			args = make([]Object, len(n.Args))
		}
		for i, a := range n.Args {
			v, err := evalExpr(a, ctx)
			if err != nil {
				if lent {
					ctx.ArgStack.pop(len(n.Args))
				}
				return nil, err
			}
			args[i] = v
		}
		v, err := callItemAsFunction(firstItem(baseV), args)
		if lent {
			ctx.ArgStack.pop(len(n.Args))
		}
		return v, err
	}
	args := make([]Object, len(n.Args))
	isHole := make([]bool, len(n.Args))
	for i, a := range n.Args {
		if _, ok := a.(*Placeholder); ok {
			isHole[i] = true
			continue
		}
		v, err := evalExpr(a, ctx)
		if err != nil {
			return nil, err
		}
		args[i] = v
	}
	// Partial application of a dynamic call: $f(?, 3) — the same shape as
	// evalFunc's named-call case (fn-function-lookup-612).
	base := firstItem(baseV)
	if fn, ok := base.(*Function); ok && fn.Arity != len(n.Args) {
		return nil, fmt.Errorf("err:XPTY0004: function of arity %d called with %d arguments", fn.Arity, len(n.Args))
	}
	fn, ok := base.(*Function)
	if !ok && len(args) == 1 {
		switch base.(type) {
		case *Map, *Array:
			fn = itemAsFunction(base)
		}
	}
	return partialFunc(fn, args, isHole, holes, ctx, func(filled []Object) (Object, error) {
		return callItemAsFunction(base, filled)
	})
}

// callItemAsFunction invokes an item used in function-call position: a function
// value, or a map/array (each callable with exactly one argument — key lookup
// for a map, 1-based index for an array). Used by dynamic calls and by the
// arrow operator's expression target (ArrowPostfix-020..023).
func callItemAsFunction(base Item, args []Object) (Object, error) {
	switch b := base.(type) {
	case *Function:
		// A dynamic call must supply exactly the function's arity
		// (xqhof7: concat#3("one", "two"); hof-916: a 2-hole partial
		// application called with one argument — XPTY0004).
		if len(args) != b.Arity {
			return nil, fmt.Errorf("err:XPTY0004: function of arity %d called with %d arguments", b.Arity, len(args))
		}
		return b.Call(args)
	case *Array:
		if len(args) != 1 {
			return nil, fmt.Errorf("err:XPTY0004: array invocation requires exactly one argument")
		}
		return arrayCallGet(b, args[0])
	case *Map:
		if len(args) != 1 {
			return nil, fmt.Errorf("err:XPTY0004: map invocation requires exactly one argument")
		}
		return mapCallGet(b, args[0])
	}
	return nil, fmt.Errorf("err:XPTY0004: value is not a function")
}

// arrayCallGet is an array called as a function, $a($i): the position is
// exactly one xs:integer (Lookup-211: [1,2,3](1.1)).
func arrayCallGet(b *Array, pos Object) (Object, error) {
	i, err := sqIntegerArg("array", pos)
	if err != nil {
		return nil, err
	}
	if i < 1 || i > b.Size() {
		return nil, fmt.Errorf("err:FOAY0001: array index %d out of bounds (1..%d)", i, b.Size())
	}
	return b.Get(i), nil
}

// mapCallGet is a map called as a function, $m($k): the key argument is
// xs:anyAtomicType, exactly one atomic value (map-call-901/902: an empty or
// plural key is XPTY0004). An atomic value or a plain string is looked up as
// it is: Atomize would hand back the atom, or an xs:string whose key is the
// string's own.
func mapCallGet(m *Map, key Object) (Object, error) {
	switch k := key.(type) {
	case *Atomic, string:
		return m.Get(k), nil
	}
	keys, err := Atomize(key)
	if err != nil {
		return nil, err
	}
	if len(keys) != 1 {
		return nil, fmt.Errorf("err:XPTY0004: map invocation requires exactly one atomic key, got %d items", len(keys))
	}
	return m.Get(keys[0]), nil
}

func evalFor(binds []VarBind, i int, ctx *Context, body Expr) (Object, error) {
	if i == len(binds) {
		return evalExpr(body, ctx)
	}
	seqV, err := evalExpr(binds[i].Seq, ctx)
	if err != nil {
		return nil, err
	}
	return evalForOver(binds, i, seqV, ctx, body)
}

// evalForOver is evalFor with the value of binding i's sequence.
func evalForOver(binds []VarBind, i int, seqV Object, ctx *Context, body Expr) (Object, error) {
	key := varKey(ctx, binds[i].Prefix, binds[i].Local)
	var out []Item
	// The items are read in place (itemAt; Items copied a node set), and the
	// result is gathered in a lent array (takeItems).
	n := itemCount(seqV)
	if n > 1 {
		if out = ctx.ArgStack.takeItems(); out == nil {
			out = make([]Item, 0, min(n, 16))
		}
		if n >= callMemoMin && ctx.ArgStack != nil {
			ctx.ArgStack.loopNode = ctx.Node
		}
	}
	// One scratch context per loop (a copy of ctx, as withLocal makes),
	// overwritten per item and replaced only once an evaluation captured it
	// (as in applyPredicateOrdered). The binding is a localScope copies of
	// the context made inside the body share by pointer, so it is rebound
	// in place for the next item only while no context sharing the stack
	// was captured during the body (ArgStack.captures): a function item
	// made there holds a context whose chain of bindings has it.
	var sub *Context
	var ls *localScope
	stack := ctx.ArgStack
	var gen uint32
	for idx := 0; idx < n; idx++ {
		it := itemAt(seqV, idx)
		if err := ctx.poll(); err != nil {
			return nil, err
		}
		if sub == nil || sub.captured {
			sub = scratchCtx(ctx)
		}
		sub.copyOf(ctx)
		sub.captured = false
		if ls == nil || stack == nil || stack.captures != gen {
			ls = stack.takeScope()
			ls.parent, ls.key = ctx.locals, key
		}
		ls.val = singleItem(it)
		sub.locals = ls
		if stack != nil {
			gen = stack.captures
		}
		r, err := evalFor(binds, i+1, sub, body)
		if err != nil {
			return nil, err
		}
		out = appendItems(out, r)
	}
	if sub != nil {
		stack.giveBinding(sub, ls, gen)
	}
	if n > 1 {
		return stack.itemsValue(out), nil
	}
	return FromItems(out), nil
}

// evalRange is "a to b".
func evalRange(n *RangeExpr, ctx *Context) (Object, error) {
	if n.fixed != nil && (ctx == nil || !ctx.BC10) {
		return n.fixed, nil
	}
	var from, to number
	if err := evalNumber(n.From, ctx, &from); err != nil {
		return nil, err
	}
	if err := evalNumber(n.To, ctx, &to); err != nil {
		return nil, err
	}
	if lo, hi := from.n, to.n; from.kind == numInt {
		// Two small integers and a short range: "1 to $n", "$a to $b".
		if to.kind == numInt {
			if lo > hi {
				return emptySeq, nil
			}
			if n := uint64(hi) - uint64(lo); n < rangeMemoMin-1 {
				if n == 0 {
					return NewInteger(lo), nil
				}
				return smallRange(lo, int(n)+1), nil
			}
		}
	}
	return longRange(from.object(), to.object(), ctx)
}

// longRange is evalRange for everything but two small integers and a short range.
func longRange(fromV, toV Object, ctx *Context) (Object, error) {
	from, fromOK, err := rangeOperand(ctx, fromV)
	if err != nil {
		return nil, err
	}
	to, toOK, err := rangeOperand(ctx, toV)
	if err != nil {
		return nil, err
	}
	if !fromOK || !toOK || from.Cmp(to) > 0 {
		return emptySeq, nil
	}
	// We model sequences eagerly, so a range is materialized; one too
	// long for that ("65 to 65536*65536") is an implementation limit.
	span := new(big.Int).Sub(to, from)
	if !span.IsInt64() || span.Int64() >= rangeMaterializeLimit {
		return nil, fmt.Errorf("err:XPDY0130: integer range too large (%s to %s)", from, to)
	}
	count := span.Int64()
	if count >= rangeMemoMin-1 && count < rangeMemoMax && from.IsInt64() && to.IsInt64() && ctx.ArgStack != nil && !disableLazy {
		return ctx.ArgStack.rangeOf(from.Int64(), int(count)+1), nil
	}
	items := make([]Item, 0, count+1)
	if from.IsInt64() && to.IsInt64() {
		for k := int64(0); k <= count; k += 4096 { // by offset: lo+k never overflows past to
			if err := ctx.poll(); err != nil {
				return nil, err
			}
			items = appendIntegers(items, from.Int64()+k, int(min(count+1-k, 4096)))
		}
	} else {
		for k := int64(0); k <= count; k++ {
			items = append(items, NewIntegerBig(new(big.Int).Add(from, big.NewInt(k))))
		}
	}
	return FromItems(items), nil
}

// fixedRange is the value of a range between two literals, "-1 to 1", if it is one of
// smallRange's; else nil.
func fixedRange(r *RangeExpr) Object {
	literal := func(e Expr) bool {
		if u, ok := e.(*UnaryExpr); ok {
			e = u.X
		}
		_, ok := e.(*LiteralExpr)
		return ok
	}
	if !literal(r.From) || !literal(r.To) {
		return nil
	}
	var from, to number
	if evalNumber(r.From, &Context{}, &from) != nil || evalNumber(r.To, &Context{}, &to) != nil ||
		from.kind != numInt || to.kind != numInt || from.n <= to.n && uint64(to.n)-uint64(from.n) >= rangeMemoMin {
		return nil // (a long one is made when it is evaluated, not when it is read)
	}
	v, err := evalRange(r, &Context{})
	if err != nil {
		return nil
	}
	return v
}

// smallRange is the n integers from lo on, their atoms in one allocation.
func smallRange(lo int64, n int) Object {
	if lo >= -16 && lo <= 1024-int64(n) {
		at := int(lo + 16)
		return Sequence(smallIntItems[at : at+n : at+n])
	}
	atoms := make([]Atomic, n)
	items := make(Sequence, n)
	for i := range atoms {
		atoms[i] = *NewInteger(lo + int64(i))
		items[i] = &atoms[i]
	}
	return items
}

// atomBlock is how many atoms share an allocation where many are made at once:
// 4 KB with the header the allocator adds, so that one of them that outlives the
// others does not keep much.
const atomBlock = 63

// appendIntegers appends the n integers from lo on.
func appendIntegers(items []Item, lo int64, n int) []Item {
	var atoms []Atomic
	for k := range int64(n) {
		v := lo + k
		if v >= -16 && v < 1024 {
			items = append(items, newIntFast(v))
			continue
		}
		if len(atoms) == 0 {
			atoms = make([]Atomic, min(int64(n)-k, atomBlock))
		}
		a := &atoms[0]
		atoms = atoms[1:]
		a.T, a.f = XSinteger, math.Float64frombits(uint64(v))
		items = append(items, a)
	}
	return items
}

// singleItem is FromItems([]Item{it}) without the slice: a node becomes a
// one-node NodeSet, anything else is the item itself.
func singleItem(it Item) Object {
	if n, ok := it.(*xmltree.Node); ok {
		return setOf(n)
	}
	return it
}

func evalQuant(every bool, binds []VarBind, i int, ctx *Context, test Expr) (bool, error) {
	if i == len(binds) {
		return evalBool(test, ctx)
	}
	seqV, err := evalExpr(binds[i].Seq, ctx)
	if err != nil {
		return false, err
	}
	return evalQuantOver(every, binds, i, seqV, ctx, test)
}

// evalQuantOver is evalQuant with the value of binding i's sequence.
func evalQuantOver(every bool, binds []VarBind, i int, seqV Object, ctx *Context, test Expr) (bool, error) {
	key := varKey(ctx, binds[i].Prefix, binds[i].Local)
	// The scratch context and the binding are reused per item as in evalFor.
	var sub *Context
	var ls *localScope
	stack := ctx.ArgStack
	var gen uint32
	n := itemCount(seqV)
	if n >= callMemoMin && stack != nil {
		stack.loopNode = ctx.Node
	}
	for idx := 0; idx < n; idx++ {
		it := itemAt(seqV, idx)
		if err := ctx.poll(); err != nil {
			return false, err
		}
		if sub == nil || sub.captured {
			sub = scratchCtx(ctx)
		}
		sub.copyOf(ctx)
		sub.captured = false
		if ls == nil || stack == nil || stack.captures != gen {
			ls = stack.takeScope()
			ls.parent, ls.key = ctx.locals, key
		}
		ls.val = singleItem(it)
		sub.locals = ls
		if stack != nil {
			gen = stack.captures
		}
		ok, err := evalQuant(every, binds, i+1, sub, test)
		if err != nil {
			return false, err
		}
		if ok != every {
			stack.giveBinding(sub, ls, gen)
			return ok, nil
		}
	}
	if sub != nil {
		stack.giveBinding(sub, ls, gen)
	}
	return every, nil
}

func evalArray(n *ArrayExpr, ctx *Context) (Object, error) {
	if n.Curly {
		var members []Object
		if len(n.Items) > 0 {
			v, err := evalExpr(n.Items[0], ctx)
			if err != nil {
				return nil, err
			}
			for _, it := range Items(v) {
				members = append(members, singleItem(it))
			}
		}
		return NewArray(members), nil
	}
	a := newArray(len(n.Items))
	for i, e := range n.Items {
		v, err := evalExpr(e, ctx)
		if err != nil {
			return nil, err
		}
		a.members[i] = v
	}
	return a, nil
}

// Captured reports whether a function item retained a pointer to c (see the
// captured field): a host reusing one Context across many evaluations must
// take a fresh one once this is set.
func (c *Context) Captured() bool { return c.captured }

// ClearEvaluationState clears what an evaluation may leave on the context
// it was given — the local bindings, the
// evaluation and inline-call depths, ViaFunctionItem and the pattern top —
// so a host that keeps a Context across evaluations can reuse it with the
// same static part and a new focus. A context a function item retained
// (Captured) is never reused; the host takes a fresh one.
func (c *Context) ClearEvaluationState() {
	c.locals, c.calls, c.PatternTop = nil, nil, nil
	c.evalDepth, c.ViaFunctionItem = 0, false
}

// derive makes sub a context for evaluations within one of ctx: the static and
// dynamic context are those of ctx, whole; the focus is for the caller to set.
func (sub *Context) derive(ctx *Context) {
	sub.copyOf(ctx)
	sub.Node, sub.CtxItem, sub.Pos, sub.Size = nil, nil, 0, 0
	sub.calls, sub.PatternTop = nil, nil
	sub.evalDepth = 0
	sub.captured, sub.NoFocus, sub.ViaFunctionItem = false, false, false
}

// copyOf makes sub a copy of ctx that shares its instant.
func (sub *Context) copyOf(ctx *Context) {
	ctx.pin()
	*sub = *ctx
}

// pin says, before a context is copied, where the current instant is: every
// context made from this one then has the same (F&O 3.1 §15.3: the functions
// are stable during one execution scope).
func (c *Context) pin() {
	if c != nil && c.nowCache == nil {
		c.nowCache = &c.Now
	}
}

// reuseFrom readies sub, a scratch context the per-item loops below built
// from ctx for an earlier item, for the next one: the focus is cleared for
// the caller to set, what an evaluation may leave on a context is cleared
// (ClearEvaluationState) and the two of those fields the loops copy from
// ctx are copied again. Every other field the loops' literal copies is left
// as it is: an evaluation writes none of them, except that StaticBase may
// have resolved BaseNode into BaseURI, which it would resolve to the same
// again, and a captured context is never reused. Rebuilding the whole
// literal per item — some twenty stores and the zeroing of the rest — was
// the larger part of a cheap predicate's cost per node.
func (sub *Context) reuseFrom(ctx *Context) {
	sub.ClearEvaluationState()
	sub.locals = ctx.locals
	sub.Node, sub.CtxItem = nil, nil
}

// StaticBase returns the static base URI (BaseURI), computing it from
// BaseNode first when the host left that to be done on demand.
func (c *Context) StaticBase() string {
	if c.BaseNode != nil {
		c.BaseURI = NodeBaseURI(c.BaseNode, "")
		c.BaseNode = nil
	}
	return c.BaseURI
}

// CaptureListener is the optional interface a host's VarResolver implements to
// learn that a function item retained a Context — this one or a copy or a
// derivative of it — that resolves variables through that resolver. Such a
// function item may be called after the evaluation that built it has
// returned, so a host that reuses its resolver objects across evaluations
// must retire this one (the XSLT engine's evalEnv). The flag on the Context
// itself (Captured) cannot carry that information: an inline function created
// inside a for/let/predicate captures the DERIVED context the body ran in,
// not the one the host built, while every derived context still points at
// the host's resolver.
type CaptureListener interface {
	ContextCaptured()
}

// capture marks c as retained by a function item (never to be reused in place
// again) and tells the host's VarResolver so — every site that stores a
// Context pointer into a function item's closure calls this, never sets the
// field directly.
func (c *Context) capture() {
	c.captured = true
	if c.ArgStack != nil {
		c.ArgStack.captures++
	}
	if l, ok := c.Vars.(CaptureListener); ok {
		l.ContextCaptured()
	}
}

// forItem is the context a function item made here calls its function with:
// c without 1.0 compatibility mode, which "has no effect on dynamic function
// calls, […] partial function application, or implicit function calls that
// occur when evaluating functions such as fn:for-each and fn:filter" (XPath 3.1
// §3.1.5.2), and for a function of the host without its part of the context
// (HostAbsent). The caller has captured c.
func (c *Context) forItem(local string) *Context {
	if c == nil || !c.BC10 && (c.HostAbsent || !strings.HasPrefix(local, "current-") && local != "regex-group") {
		return c
	}
	var d Context
	d.copyOf(c)
	d.BC10, d.HostAbsent = false, true
	return &d
}

// poll asks the host's Interrupt hook whether to stop.
func (c *Context) poll() error {
	if c == nil || c.Interrupt == nil {
		return nil
	}
	return c.Interrupt()
}

// maxCallDepth bounds how deeply inline functions may call each other. An
// unbounded recursion of one (let $f := function($f) { $f($f) } …) would
// otherwise overflow the Go stack, a fatal error no recover() catches; the
// XSLT engine bounds its own templates and functions the same way.
const maxCallDepth = 10000

// maxNesting bounds the levels of all the expressions being evaluated, one within the
// other through calls: many calls of a function whose expression nests deeply need as
// much of the stack as endless recursion does.
const maxNesting = 100000 << (^uint(0) >> 63) // (half as many on 32 bits, where the stack ends at 250 MB)

// CallDepth counts the inline-function calls in progress, and how deeply the
// expressions being evaluated nest. It belongs to a run.
type CallDepth struct {
	n, nesting int
	wrapped    int // calls of function items that only call another one (counted)
}

// ShareCallDepth makes s count on d.
func (s *ArgStack) ShareCallDepth(d *CallDepth) { s.depth = d }

func (s *ArgStack) callDepth() *CallDepth {
	if s.depth == nil {
		s.depth = &CallDepth{}
	}
	return s.depth
}

// Enter counts an evaluation of p that begins within others; false: they nest too
// deeply. Leave ends it in either case.
func (s *ArgStack) Enter(p *Parsed) bool {
	d := s.callDepth()
	d.nesting += int(p.nesting)
	return d.nesting <= maxNesting
}

func (s *ArgStack) Leave(p *Parsed) { s.depth.nesting -= int(p.nesting) }

func errTooManyCalls() error {
	return fmt.Errorf("err:XPDY0130: function calls nested more than %d levels deep, or with expressions of more than %d levels (possible endless recursion)", maxCallDepth, maxNesting)
}

// counted is call, a function item that calls another one (a coerced function, a partial
// application), counted apart from the calls of what is behind it: a recursion through a
// typed parameter is as deep as one without.
func counted(ctx *Context, call func([]Object) (Object, error)) func([]Object) (Object, error) {
	var d *CallDepth
	if ctx != nil {
		d = ctx.calls
	}
	if d == nil && ctx != nil && ctx.ArgStack != nil {
		d = ctx.ArgStack.callDepth()
	}
	if d == nil {
		d = &CallDepth{}
	}
	return func(args []Object) (Object, error) {
		if d.wrapped++; d.wrapped > maxCallDepth {
			d.wrapped--
			return nil, errTooManyCalls()
		}
		v, err := call(args)
		d.wrapped--
		return v, err
	}
}

func evalInlineFunc(n *InlineFunc, ctx *Context) *Function {
	captured := ctx
	if !n.isAction(ctx) {
		ctx.capture()
	}
	// The counter travels with the function value and into the contexts its
	// body runs in, so a recursion through it — or through the inline
	// functions created inside it — is counted on one counter.
	calls := ctx.calls
	if calls == nil && ctx.ArgStack != nil {
		calls = ctx.ArgStack.callDepth()
	}
	if calls == nil {
		calls = &CallDepth{}
	}
	made := &struct { // one allocation
		Function
		inlineFunc
	}{inlineFunc: inlineFunc{def: n, ctx: captured, calls: calls}}
	f := &made.inlineFunc
	made.Function = Function{
		Arity:    len(n.Params),
		Name:     "", // inline functions are anonymous (function-name returns ())
		Typed:    true,
		Params:   n.ParamTypes,
		Ret:      n.RetType,
		Call:     f.call,
		readArgs: true,
		inline:   f,
	}
	return &made.Function
}

// inlineFunc is what an inline function item keeps: its expression and the
// context it was made in.
type inlineFunc struct {
	def   *InlineFunc
	ctx   *Context
	calls *CallDepth
	spare *inlineFrame // of the last call, for the next one
}

// inlineFrame is what one call evaluates the body with: the context and the
// bindings of the parameters. It is used again by the next call unless the
// body made a function item (ArgStack.captures moved): that one holds a
// context whose bindings lead here.
type inlineFrame struct {
	// ready says that a call was made with it before: all that is the same for
	// every call (the context but for the depth, names and parents of the
	// bindings) is there. Copying a whole Context per call was a fifth of the
	// time of a small function, most of it for the garbage collector's marks.
	ready  bool
	ctx    Context
	params [2]localScope
}

func (f *inlineFunc) call(args []Object) (Object, error) {
	captured := f.ctx
	if err := captured.poll(); err != nil {
		return nil, err
	}
	f.calls.n++
	f.calls.nesting += int(f.def.nesting)
	if f.calls.n > maxCallDepth || f.calls.nesting > maxNesting {
		f.calls.n--
		f.calls.nesting -= int(f.def.nesting)
		return nil, fmt.Errorf("err:XPDY0130: inline function calls nested more than %d levels deep (possible endless recursion)", maxCallDepth)
	}
	fr := f.spare
	f.spare = nil // (a recursive call takes one of its own)
	if fr == nil {
		fr = new(inlineFrame)
	}
	stack := captured.ArgStack
	var gen uint32
	if stack != nil {
		gen = stack.captures
	}
	r, err := f.eval(fr, args)
	f.calls.n--
	f.calls.nesting -= int(f.def.nesting)
	if err == nil && stack != nil && stack.captures == gen {
		// The arguments are let go; an evaluation leaves nothing else.
		fr.params[0].val, fr.params[1].val = nil, nil
		fr.ready, f.spare = true, fr
	}
	return r, err
}

func (f *inlineFunc) eval(fr *inlineFrame, args []Object) (Object, error) {
	captured := f.ctx
	// XPath 3.1 §3.1.7: the focus is ABSENT inside an inline function body —
	// '.' there is XPDY0002 (inline-fn-005), not the caller's context item.
	c := &fr.ctx
	n := f.def
	locals := captured.locals
	if fr.ready {
		c.evalDepth = captured.evalDepth
	} else {
		c.copyOf(captured)
		c.captured = false
		c.Node, c.CtxItem, c.Pos, c.Size, c.NoFocus = nil, nil, 0, 0, true
		c.HostAbsent = true
		c.calls = f.calls
	}
	for i, p := range n.Params {
		av := emptySeq
		if i < len(args) {
			av = args[i]
		}
		// A declared parameter type is enforced under the function
		// conversion rules — atomization + numeric promotion +
		// untypedAtomic coercion (inline-function-5: an integer arg
		// converts to the declared xs:double). Only a genuine
		// mismatch is XPTY0004 (ArrayTest-075/079).
		if i < len(n.ParamTypes) && n.ParamTypes[i] != nil {
			// The DEFINING context, so a declared parameter type
			// naming an imported schema component can still ask the
			// derivation question that decides whether the argument
			// matches (castable-005: `function($a as s:dateOrDateTime)`
			// called with an xs:date, where s:dateOrDateTime is a
			// union of xs:date and xs:dateTime — unanswerable without
			// Context.SchemaTypes).
			cv, ok := convertForParamCtx(n.ParamTypes[i], av, captured)
			if !ok {
				return nil, conversionError(n.ParamTypes[i], av, captured, fmt.Sprintf("argument %d does not match the declared parameter type", i+1))
			}
			av = cv
		}
		var ls *localScope
		if i < len(fr.params) {
			ls = &fr.params[i]
		} else {
			ls = new(localScope)
		}
		if i < len(fr.params) && fr.ready {
			ls.val = av
		} else {
			*ls = localScope{parent: locals, key: varKey(captured, p.Prefix, p.Local), val: av}
		}
		locals = ls
	}
	if c.locals != locals {
		c.locals = locals
	}
	r, err := evalExpr(n.Body, c)
	if err != nil {
		return nil, err
	}
	// The declared return type is checked under the function
	// conversion rules — e.g. an empty body against "as xs:integer"
	// is a type error (FunctionCall-048).
	if n.RetType != nil {
		cv, ok := convertForParamCtx(n.RetType, r, captured)
		if !ok {
			return nil, conversionError(n.RetType, r, captured, "the result does not match the declared return type")
		}
		r = cv
	}
	return r, nil
}

func evalLookup(n *LookupExpr, ctx *Context) (Object, error) {
	baseV, err := evalExpr(n.Base, ctx)
	if err != nil {
		return nil, err
	}
	if n.Wild && ctx != nil {
		switch b := baseV.(type) {
		case *Array:
			if v, ok := ctx.ArgStack.wildOf(b); ok {
				return v, nil
			}
		case *Map:
			if v, ok := ctx.ArgStack.wildOf(b); ok {
				return v, nil
			}
		}
	}
	// The key specifier may yield a sequence of keys ("?(1 to 2)"); each key is
	// applied to every map/array in the base sequence.
	var keys []Item
	if !n.Wild {
		kv, err := evalExpr(n.Key, ctx)
		if err != nil {
			return nil, err
		}
		_, lit := n.Key.(*LiteralExpr)
		if _, num := kv.(float64); lit || !num { // (a computed double is no position)
			if v, ok := lookupOne(ctx, baseV, kv); ok {
				return v, nil
			}
		}
		if lit { // ?name, ?N: a plain string or number
			keys = Items(kv)
		} else if keys, err = Atomize(kv); err != nil { // XPath 3.1 §3.11.3.2: fn:data(KS)
			return nil, err
		}
	}
	// $list?*?name again, of the same maps.
	var m *callMemo
	if _, lit := n.Key.(*LiteralExpr); lit && !n.Wild {
		if id := longID(baseV); id.at != nil && remembers(ctx) {
			s := ctx.ArgStack
			if c := s.callMemoOf(n, id); c.id == id {
				if c.kept {
					return c.v, nil
				}
				m = c
			} else {
				s.memoNodes -= c.size
				*c = callMemo{id: id, arg: baseV}
			}
		}
	}
	var out []Item
	if a, ok := baseV.(*Array); ok && n.Wild {
		out = make([]Item, 0, a.Size())
	}
	for _, it := range Items(baseV) {
		switch v := it.(type) {
		case *Map:
			if n.Wild {
				v.Range(func(_ Item, val Object) bool {
					out = appendItems(out, val)
					return true
				})
			} else {
				for _, k := range keys {
					out = appendItems(out, v.Get(k))
				}
			}
		case *Array:
			if n.Wild {
				for _, m := range v.Members() {
					out = appendItems(out, m)
				}
			} else {
				for _, k := range keys {
					// The key is array:get's $position, an xs:integer: neither
					// ?1.0 nor ?name (Lookup-009/018/019).
					idx, err := arrayPosition("array lookup", k)
					if err != nil {
						return nil, err
					}
					if idx < 1 || idx > v.Size() {
						return nil, fmt.Errorf("err:FOAY0001: array index %d out of bounds [1,%d]", idx, v.Size())
					}
					out = appendItems(out, v.Get(idx))
				}
			}
		default:
			// Lookup requires a map or array on the left; anything else (node,
			// atomic, function) is a type error.
			return nil, fmt.Errorf("err:XPTY0004: lookup operator '?' requires a map or array, got %T", it)
		}
	}
	if m != nil {
		v := FromItems(out[:len(out):len(out)])
		ctx.ArgStack.keep(m, v)
		return v, nil
	}
	if n.Wild && ctx != nil && len(out) >= lookupMin {
		switch b := baseV.(type) {
		case *Array, *Map:
			v := FromItems(out[:len(out):len(out)])
			ctx.ArgStack.keepWild(b, v)
			return v, nil
		}
	}
	return FromItems(out), nil
}

// lookupOne is the value of one map or array for one key, as it is stored: what is in a
// map never changes. ok is false for everything that is not that simple, errors included.
func lookupOne(ctx *Context, base, key Object) (_ Object, ok bool) {
	switch key.(type) {
	case *Atomic, string, float64:
	default:
		return nil, false
	}
	var v Object
	switch b := base.(type) {
	case *Map:
		v = b.Get(key)
	case *Array:
		i, err := arrayPosition("array lookup", key)
		if err != nil || i < 1 || i > b.Size() {
			return nil, false
		}
		v = b.Get(i)
	default:
		return nil, false
	}
	switch s := v.(type) {
	case nil:
		return emptySeq, true
	case *Atomic, string, float64, bool, *Map, *Array, *Function:
		return v, true
	case Sequence:
		if len(s) == 0 {
			return emptySeq, true
		}
		if _, node := s[0].(*xmltree.Node); node || len(s) == 1 {
			return nil, false // (it may be a set of nodes)
		}
		if cap(s) == len(s) {
			return v, true
		}
		return s[:len(s):len(s)], true
	case NodeSet:
		if len(s) >= growMin && ctx != nil && s[0] != nil {
			if !ctx.ArgStack.noCarriers(s) {
				return nil, false
			}
		} else {
			for _, n := range s {
				if n == nil || n.RealItem() != nil {
					return nil, false
				}
			}
		}
		switch {
		case len(s) == 0:
			return emptySeq, true
		case cap(s) == len(s):
			return v, true
		}
		return s[:len(s):len(s)], true
	}
	return nil, false
}

func evalFilter(n *FilterExpr, ctx *Context) (Object, error) {
	ns, v, err := evalFilterNodes(n, ctx)
	if err != nil || v != nil {
		return v, err
	}
	return ns, nil
}

// evalFilterNodes is evalFilter with the nodes as they are: v is nil where ns is
// the value.
func evalFilterNodes(n *FilterExpr, ctx *Context) (ns NodeSet, v Object, err error) {
	if p, ok := n.Primary.(*PathExpr); ok && ctx != nil {
		// "(//item)[1]": the path need not be walked past the position.
		if lit, ok := n.Preds[0].(*LiteralExpr); ok {
			if num, ok := asPositionalInt(lit.Val); ok && num >= 1 {
				ns, v, _, err := evalPathCountedInto(p, ctx, nil, num)
				if err != nil {
					return nil, nil, err
				}
				if v == nil {
					for i, pred := range n.Preds {
						if ns, err = applyPredicateOrdered(ns, pred, ctx, wantedOf(n.Preds, i, len(ns), ctx)); err != nil {
							return nil, nil, err
						}
					}
					return ns, nil, nil
				}
				items := Items(v)
				for i, pred := range n.Preds {
					if items, err = applyPredicateToItems(items, pred, ctx, wantedOf(n.Preds, i, len(items), ctx)); err != nil {
						return nil, nil, err
					}
				}
				return nil, FromItems(items), nil
			}
		}
	}
	if s, ok := n.Primary.(*SequenceExpr); ok && len(n.Preds) == 1 && !disableLazy && isOne(n.Preds[0]) {
		// "($given, 'default')[1]": what comes after the first item is not evaluated.
		v, err := s.first(ctx)
		if ns, ok := v.(NodeSet); ok {
			return ns, nil, err
		}
		return nil, v, err
	}
	done := false
	v, done, err = n.primaryMemo(ctx)
	if !done && err == nil {
		v, err = evalExpr(n.Primary, ctx)
	}
	if err != nil {
		return nil, nil, err
	}
	if ns, ok := v.(NodeSet); ok {
		if len(ns) >= lookupMin && ctx != nil && n.look.Load() != noLookup {
			if picked, done, err := lookupFilter(n, ns, ctx); done {
				return picked, nil, err
			}
		}
		if _, isVar := n.Primary.(*VarRef); isVar {
			ctx.noteNodeCut(ns)
		}
		for i, pred := range n.Preds {
			ns, err = applyPredicateOrdered(ns, pred, ctx, wantedOf(n.Preds, i, len(ns), ctx))
			if err != nil {
				return nil, nil, err
			}
		}
		return ns, nil, nil
	}
	// General sequence: filter items, modelling the context item as a node
	// (atomics are wrapped in a synthetic text node so "." works).
	items := Items(v)
	if len(items) >= lookupMin && ctx != nil && n.look.Load() != noLookup {
		if picked, done, err := lookupItems(n, items, ctx); done {
			return nil, FromItems(picked), err
		}
	}
	for i, pred := range n.Preds {
		items, err = applyPredicateToItems(items, pred, ctx, wantedOf(n.Preds, i, len(items), ctx))
		if err != nil {
			return nil, nil, err
		}
	}
	return nil, FromItems(items), nil
}

// isOne reports whether e is the literal 1.
func isOne(e Expr) bool {
	lit, ok := e.(*LiteralExpr)
	if !ok {
		return false
	}
	n, ok := asPositionalInt(lit.Val)
	return ok && n == 1
}

// first is the first item of the sequence.
func (s *SequenceExpr) first(ctx *Context) (Object, error) {
	for _, e := range s.Items {
		var v Object
		var err error
		if p, ok := e.(*PathExpr); ok && ctx != nil {
			var ns NodeSet
			if ns, v, _, err = evalPathCountedInto(p, ctx, nil, 1); v == nil {
				v = ns
			}
		} else {
			v, err = evalExpr(e, ctx)
		}
		if err != nil {
			return nil, err
		}
		if itemCount(v) > 0 {
			return singleItem(itemAt(v, 0)), nil
		}
	}
	return emptySeq, nil
}

// applyPredicateToItems is applyPredicateOrdered for items of any kind.
func applyPredicateToItems(items []Item, pred Expr, ctx *Context, want int) ([]Item, error) {
	size := len(items)
	if _, lit := pred.(*LiteralExpr); !lit && size > 0 {
		lo, hi, ok, err := selectRange(pred, ctx, size, items[0])
		if err != nil {
			return nil, err
		}
		if ok {
			if lo > hi {
				return nil, nil
			}
			part := items[lo-1 : hi : hi]
			// (Of one item nobody keeps the list.)
			if kept := ctx.noteCut(items); 2*len(part) < size && !kept && len(part) > 1 {
				part = append(make([]Item, 0, len(part)), part...)
			}
			return part, nil
		}
		if c, isComp := pred.(*CompareExpr); isComp && size >= placesMin && !disableLazy {
			if p, ok := pagePlaces(c, ctx, size); ok {
				lo, hi := p.span(want)
				part := make([]Item, 0, hi-lo)
				for ; lo < hi; lo++ {
					part = append(part, items[p.at(lo)-1])
				}
				return part, nil
			}
		}
	}
	// A numeric literal predicate selects one position, as in
	// applyPredicateOrdered: "($m($k), 0)[1]" picks it without a context
	// per item.
	if lit, ok := pred.(*LiteralExpr); ok {
		if num, ok := asPositionalInt(lit.Val); ok {
			if num >= 1 && num <= size {
				return items[num-1 : num : num], nil
			}
			return nil, nil
		}
	}
	if want != 0 {
		return keepWanted(items, pred, ctx, want)
	}
	out := ctx.ArgStack.takeItems()
	pathPred, _ := pred.(*PathExpr)
	var test *loopTest
	if size >= loopTestMin && pathPred == nil {
		test = newLoopTest(pred, ctx)
	}
	// One scratch context serves every item, as in applyPredicateOrdered:
	// overwritten per item, replaced only once an evaluation captured it.
	sub := scratchCtx(ctx)
	fresh := true // sub holds nothing of ctx yet (built below on its first item)
	for i, it := range items {
		if err := ctx.poll(); err != nil {
			return nil, err
		}
		pos := i + 1
		if sub.captured {
			sub, fresh = scratchCtx(ctx), true
		}
		if fresh {
			sub.derive(ctx)
			sub.Pos, sub.Size = pos, size
			fresh = false
		} else if test == nil || test.dirty {
			sub.reuseFrom(ctx)
			sub.Pos = pos
		} else {
			sub.Node, sub.CtxItem, sub.Pos = nil, nil, pos
		}
		switch nd := it.(type) {
		case *xmltree.Node:
			sub.Node = nd
		default:
			// A non-node context item stays ITSELF — the old synthetic text
			// node made atomics answer node questions (root()/local-name()
			// silently succeeded — K-NodeRootFunc-2, K2-NameTest) and broke
			// predicate lookups over maps/arrays (Lookup-001).
			sub.CtxItem = it
		}
		if test != nil {
			test.dirty = sub.Node != nil && isCarrier(sub.Node) // (then evaluated below)
		}
		if test != nil && !test.dirty {
			keep, err := test.holds(sub)
			if err != nil {
				return nil, err
			}
			if keep {
				out = append(out, it)
			}
			continue
		}
		// A path predicate: an existence test, as in applyPredicateOrdered.
		var v Object
		var err error
		if pathPred != nil {
			var ns NodeSet
			ns, v, err = evalPathPredicate(pathPred, sub)
			if err != nil {
				return nil, err
			}
			if v == nil {
				vb, err := nodeSetEBV(ns)
				if err != nil {
					return nil, err
				}
				if vb {
					out = append(out, it)
				}
				continue
			}
		} else {
			v, err = evalExpr(pred, sub)
			if err != nil {
				return nil, err
			}
		}
		if num, ok := asPositionalInt(v); ok {
			if num == pos {
				out = append(out, it)
			}
			continue
		}
		vb, err := EffectiveBoolErr(v)
		if err != nil {
			return nil, err // FORG0006: a predicate value with no EBV (predicate-056)
		}
		if vb {
			out = append(out, it)
		}
	}
	ctx.ArgStack.giveLoop(test)
	ctx.ArgStack.giveCtx(sub)
	if len(out) == size { // all of them: the list itself, which nobody writes to
		ctx.ArgStack.dropItems(out)
		return items[:size:size], nil
	}
	return ctx.ArgStack.keepItems(out), nil
}

// evalNodes evaluates e to its node set without boxing it into an Object
// when e is a path expression — the one allocation a path's value costs as
// an Object, paid by every operand, predicate and argument of that shape —
// with evalExpr's own nesting count. isPath is false, and nothing has been
// evaluated, for any other expression: the caller then evaluates it as
// before. A path ending in a postfix step may yield items that are not
// nodes: that value comes back as v (ns is then unused), as evalExpr would
// return it.
func evalNodes(e Expr, ctx *Context) (ns NodeSet, v Object, isPath bool, err error) {
	switch n := e.(type) {
	case *PathExpr:
		ns, v, err = evalPathCounted(n, ctx)
		return ns, v, true, err
	case *FilterExpr:
		if ctx != nil {
			if ctx.evalDepth++; ctx.evalDepth > maxEvalDepth {
				ctx.evalDepth--
				return nil, nil, true, errNesting()
			}
			ns, v, err = evalFilterNodes(n, ctx)
			ctx.evalDepth--
			return ns, v, true, err
		}
	case *UnionExpr:
		if ctx != nil {
			if ctx.evalDepth++; ctx.evalDepth > maxEvalDepth {
				ctx.evalDepth--
				return nil, nil, true, errNesting()
			}
			ns, err = evalUnionNodes(n, ctx)
			ctx.evalDepth--
			return ns, nil, true, err
		}
	}
	return nil, nil, false, nil
}

// evalPathCounted is evalPathNodes under evalExpr's nesting count: what
// evalExpr does for a path, without the Object.
func evalPathCounted(p *PathExpr, ctx *Context) (ns NodeSet, v Object, err error) {
	if ctx == nil {
		return evalPathNodes(p, ctx)
	}
	ctx.evalDepth++
	if ctx.evalDepth > maxEvalDepth {
		ctx.evalDepth--
		return nil, nil, fmt.Errorf("err:XPDY0001: expression nesting too deep")
	}
	ns, v, err = evalPathNodes(p, ctx)
	ctx.evalDepth--
	return ns, v, err
}

// evalPathCountedInto is evalPathCounted building the last step's set in
// dst's array (evalPathInto). ctx is not nil.
func evalPathCountedInto(p *PathExpr, ctx *Context, dst *NodeSet, lim int) (ns NodeSet, v Object, inBuf bool, err error) {
	ctx.evalDepth++
	if ctx.evalDepth > maxEvalDepth {
		ctx.evalDepth--
		return nil, nil, false, fmt.Errorf("err:XPDY0001: expression nesting too deep")
	}
	ns, v, inBuf, err = evalPathInto(p, ctx, dst, lim)
	ctx.evalDepth--
	return ns, v, inBuf, err
}

// evalPathNodes evaluates the path n to its node set; v is set instead (and
// ns is nil) when the last step is a postfix step whose items are not all
// nodes, the one case a path's value is not a node set.
func evalPathNodes(n *PathExpr, ctx *Context) (ns NodeSet, v Object, err error) {
	ns, v, _, err = evalPathInto(n, ctx, nil, 0)
	return ns, v, err
}

// evalPathInto is evalPathNodes with a destination for the last step's set:
// when dst is not nil and the last step is a direct one (directStep, no
// postfix), its set is built in dst's array — grown, the array is given back
// through dst, as keepScratch does — and inBuf reports that ns aliases it
// (an empty result is then an empty non-nil set). The caller reads such a
// set before its next evaluation and never keeps it: the readers of a
// one-step scratch set (evalStepScratch), whose rule this extends to a path
// of several steps. The steps before the last may evaluate predicates and
// postfix expressions, which may use dst's array themselves; the last
// step evaluates nothing while it is built.
//
// lim says how much of the set the caller reads: 0 all of it, pathExists
// only whether there is a node in it (any one is returned), n > 0 its first
// n nodes in document order (more may be returned). The last step then ends
// its walk early where it can (lazyStep).
func evalPathInto(n *PathExpr, ctx *Context, dst *NodeSet, lim int) (ns NodeSet, v Object, inBuf bool, err error) {
	boxed := dst == asObject
	if boxed {
		dst = nil
	}
	// XPST0081 is STATIC: a name-test prefix with no binding is an error
	// regardless of whether any node is selected (K2-NameTest-11/41/42, an
	// empty input must still raise it). "xmlns" is never a legal name-test
	// prefix (K2-NameTest-43..46).
	// (A path without a prefix or a namespace has nothing to check.)
	use := n.memo.use.Load()
	if use == 0 && ctx != nil {
		use = n.pathMemoUse(ctx)
	}
	if use&memoPrefix != 0 {
		if err := checkStepNames(n, ctx); err != nil {
			return nil, nil, false, err
		}
	}
	var current NodeSet
	// one is the path's single starting node (the context node, or the root
	// for "/…") while current has not been materialized: the first axis step
	// is applied to it directly, saving the one-element NodeSet a relative
	// path like "@*" or "node()" otherwise allocated on every evaluation.
	var one *xmltree.Node
	if n.Start != nil {
		sv, err := evalExpr(n.Start, ctx)
		if err != nil {
			return nil, nil, false, err
		}
		ns, ok := ToNodeSet(sv)
		if !ok {
			return nil, nil, false, fmt.Errorf("err:XPTY0019: a path step needs nodes on its left side")
		}
		current = ns
	} else if n.Absolute {
		cn := ctx.Node
		if cn == nil {
			if nd, ok := ctx.CtxItem.(*xmltree.Node); ok {
				cn = nd
			} else if ctx.CtxItem != nil {
				return nil, nil, false, fmt.Errorf("err:XPTY0020: the context item for a path expression is not a node")
			} else if ctx.NoFocus {
				// '/' with no focus at all is XPDY0002 (K2-Axes-45).
				return nil, nil, false, fmt.Errorf("err:XPDY0002: the context item is absent for '/'")
			}
		}
		if cn != nil && cn.SynthCtx() {
			// The context item is an ATOMIC value modelled as a text node
			// (xsl:for-each / xsl:analyze-string over a non-node sequence):
			// a path expression rooted at it has no tree to navigate
			// (error-XPTY0020a/b).
			return nil, nil, false, fmt.Errorf("err:XPTY0020: the context item for a path expression is not a node")
		}
		if cn != nil {
			root := cn.Root()
			if ctx.RootlessTree {
				// effectiveRoot (not the raw Root()) so a node extracted from
				// an @as-typed variable/param/function/xsl:sequence body is
				// judged by where its REAL content ends — a throwaway
				// NoAtomicMerge scratch collector further up doesn't count
				// as a document root any more than XSD's already-fully-
				// detached (Parent==nil) assertion-tree copies do.
				root = effectiveRoot(cn)
				if root.Kind != xmltree.KindDocument {
					// XPDY0050: '/' requires a tree rooted at a document node.
					return nil, nil, false, fmt.Errorf("err:XPDY0050: the tree has no document root")
				}
			}
			one = root
		}
	} else {
		if ctx.Node != nil {
			if ctx.Node.SynthCtx() {
				return nil, nil, false, fmt.Errorf("err:XPTY0020: the context item for an axis step is not a node")
			}
			one = ctx.Node
		} else if nd, ok := ctx.CtxItem.(*xmltree.Node); ok {
			// A node focus set only through CtxItem (simple map "!").
			one = nd
		} else if ctx.CtxItem != nil {
			// An axis step with an atomic (or function) context item is
			// XPTY0020 (K2-Axes-38/39: 123[..], 1[element()]).
			return nil, nil, false, fmt.Errorf("err:XPTY0020: the context item for an axis step is not a node")
		} else if ctx.CtxItem == nil {
			// A relative path with no context item at all is XPDY0002
			// (format-integer-019 in the "empty" environment), not empty.
			return nil, nil, false, fmt.Errorf("err:XPDY0002: the context item is absent")
		}
	}

	if use&^memoPrefix == memoUp && !disableLazy && ctx.PatternTop == nil {
		cn := one
		if cn == nil && len(current) == 1 {
			cn = current[0]
		}
		if cn != nil && !isCarrier(cn) {
			u := n.memo.up.Load()
			if top := u.climb(n, cn, ctx); top != nil {
				n, one, current = u.rest, top, nil
				use = n.memo.use.Load()
			}
		}
		if use&^memoPrefix == memoUp {
			if u := n.memo.up.Load(); u.other != 0 {
				use = u.other | use&memoPrefix
			}
		}
	}

	firstStep := 0
	if plain := use &^ memoPrefix; plain == memoFocus {
		if one != nil && ctx.ArgStack != nil && ctx.ArgStack.loopNode == one && !disableLazy {
			if ns, v, done, err := ctx.ArgStack.pathMemo(n, ctx, one, nil, lim); done {
				return ns, v, false, err
			}
		}
	} else if plain != memoNever && plain != memoUp && (plain != memoLargeSets || len(current) >= memoLargeSet) {
		// The run may have the set, or a list it is a part of.
		if plain == memoLookup {
			cn := one
			if cn == nil && len(current) == 1 {
				cn = current[0]
			}
			if cn != nil {
				p := n.memo.look.Load()
				ns, done, err := lookupStep(n, p, ctx, cn, lim)
				if err != nil {
					return nil, nil, false, err
				}
				if done {
					set := ctx.ArgStack.picked
					if p.at == len(n.Steps)-1 {
						return ns, nil, false, nil
					}
					// (A lookup in one of p's predicates leaves its own there.)
					if set != nil && lim == 0 && p.restOnly && len(set.ns) == len(ns) && len(ns) > 0 && &set.ns[0] == &ns[0] {
						if done, err := set.restOf(n.Steps[p.at+1:], ctx); done || err != nil {
							return set.rest, set.restV, false, err
						}
					}
					one, current, firstStep = nil, ns, p.at+1
				}
			}
		} else if plain == memoRunValues {
			cn := one
			if cn == nil && len(current) == 1 {
				cn = current[0]
			}
			if cn != nil && ctx.ArgStack != nil {
				if v, done := ctx.ArgStack.runValuesPart(n.memo.split.Load(), ctx, cn, lim); done {
					return nil, v, false, nil
				}
			}
		} else if plain == memoSplit {
			cn := one
			if cn == nil && len(current) == 1 {
				cn = current[0]
			}
			if cn != nil && ctx.ArgStack != nil && !disableLazy {
				sp := n.memo.split.Load()
				ns, v, err := evalFrom(sp.head, cn, ctx)
				if err != nil {
					return nil, nil, false, err
				}
				if v == nil {
					if len(ns) == 1 {
						if ns, v, done, err := rememberedPath(sp.tail, memoRuns, ctx, ns[0], nil, lim); done {
							return ns, v, false, err
						}
					}
					one, current, firstStep = nil, ns, len(sp.head.Steps)
				}
			}
		} else if plain == memoCut {
			cn := one
			if cn == nil && len(current) == 1 {
				cn = current[0]
			}
			if s := ctx.ArgStack; cn != nil && s != nil && lim == 0 && !disableLazy {
				sp := n.memo.split.Load()
				ns, _, err := evalFrom(sp.head, cn, ctx)
				if err != nil {
					return nil, nil, false, err
				}
				if s.nodeCut.n >= cutMin && len(ns) > 1 && within(s.nodeCut.set, ns) {
					if part, ok := s.belowCut(sp.tail, ctx, ns); ok {
						return part, nil, false, nil
					}
				}
				one, current, firstStep = nil, ns, len(sp.head.Steps)
			}
		} else if plain == memoPicked {
			// What the filter gave may be a kept set.
			if s := ctx.ArgStack; s != nil && lim == 0 && s.picked != nil && len(current) > 0 && len(s.picked.ns) == len(current) && &s.picked.ns[0] == &current[0] {
				set := s.picked
				if done, err := set.restOf(n.Steps, ctx); done || err != nil {
					return set.rest, set.restV, false, err
				}
			}
			if s := ctx.ArgStack; s != nil && s.runs != nil && len(n.Steps) == 1 && n.Steps[0].Postfix != nil && len(current) >= callMemoMin && exprPosUse(n.Steps[0].Postfix)&(posReads|posLast) == 0 {
				if v, ok := s.valuesOnRun(n.Steps[0], current, ctx); ok {
					return nil, v, false, nil
				}
			}
			if s := ctx.ArgStack; s != nil && s.nodeCut.n >= cutMin && len(current) > 1 && within(s.nodeCut.set, current) {
				if ns, ok := s.belowCut(n, ctx, current); ok {
					return ns, nil, false, nil
				}
			}
		} else if ns, v, done, err := rememberedPath(n, use, ctx, one, current, lim); done {
			return ns, v, false, err
		}
	}

	// The node set of a step that another step follows is read by that step
	// and dropped, so it is built in an array the evaluation scratch lends
	// (two, taken in turns: the one being read and the one being built —
	// a predicate or postfix step evaluated meanwhile takes others from
	// the pool), and the last step's set, built there too, leaves as one
	// copy of its final size. Without a scratch (no ArgStack) every set is
	// its own allocation, as before.
	var bufs *ArgStack
	var cur, nxt NodeSet // the lent arrays; current aliases cur once built there
	if len(n.Steps) > 0 && ctx != nil && ctx.ArgStack != nil {
		bufs = ctx.ArgStack
		cur, nxt = bufs.takeNodes(), bufs.takeNodes()
	}
	inScratch := false // current is built in cur
	var patternTop *xmltree.Node
	if ctx != nil {
		patternTop = ctx.PatternTop
	}
	var oneNode [1]*xmltree.Node
	for i := firstStep; i < len(n.Steps); i++ {
		step := n.Steps[i]
		if patternTop != nil && step.Postfix == nil && (i > 0 || n.Absolute || n.Start != nil) {
			// Only the first step of a relative path is on the axes of a
			// pattern (XSLT 3.0 §5.5.3), those written in parentheses
			// included.
			ctx = plainAxes(ctx)
		}
		if step.Fuse != nil {
			// "//name": one descendant:: step in place of descendant-or-self::
			// node() followed by child:: (see fuseSlashSlash).
			step = step.Fuse
			i++
		}
		if step.Axis == "descendant-or-self" && bufs != nil && i+1 < len(n.Steps) && holdersStep(step, n.Steps[i+1], ctx) {
			// "//a[1]": of all nodes, those that have children matter.
			cn := one
			if cn == nil && len(current) == 1 {
				cn = current[0]
			}
			if cn != nil {
				one = nil
				elems := n.Steps[i+1].Test.Kind == testName
				m := &bufs.holders[0]
				if elems {
					m = &bufs.holders[1]
				}
				if current = m.of(cn, elems, bufs); current == nil {
					nxt = appendHolders(nxt[:0], cn, elems)
					current, cur, nxt = nxt, nxt[:0], cur
					inScratch = true
				} else {
					inScratch = false
				}
				continue
			}
		}
		if step.Axis == "descendant-or-self" && bufs != nil && i+1 < len(n.Steps) && attrsStep(step, n.Steps[i+1], ctx) {
			cn := one
			if cn == nil && len(current) == 1 {
				cn = current[0]
			}
			if cn != nil {
				one = nil
				i++
				ns, own, err := bufs.attrsBelow(nxt[:0], n.Steps[i], cn, ctx)
				if err != nil {
					bufs.giveNodes(cur, nxt)
					return nil, nil, false, err
				}
				current, inScratch = ns, own
				if own {
					cur, nxt = ns[:0], cur
				}
				continue
			}
		}
		last := i == len(n.Steps)-1
		if last && lim != 0 && step.Postfix == nil {
			from := current
			if one != nil {
				oneNode[0] = one
				from = oneNode[:]
			}
			ns, inBuf, done, err := lastStepLimited(step, from, ctx, dst, lim)
			if done || err != nil {
				bufs.giveNodes(cur, nxt)
				return ns, nil, inBuf, err
			}
		}
		if one != nil {
			cn := one
			one = nil
			if step.Postfix == nil {
				// Exactly the len(current) == 1 case of the loop below.
				var pc prefixCache
				direct := directStep(step, ctx) || (len(step.Preds) == 1 && nthStep(step, ctx) != 0)
				if dst != nil && last && direct {
					matched, err := appendStep((*dst)[:0], step, cn, ctx, &pc)
					if err != nil {
						bufs.giveNodes(cur, nxt)
						return nil, nil, false, err
					}
					bufs.giveNodes(cur, nxt)
					ns, inBuf = intoDst(matched, dst)
					return ns, nil, inBuf, nil
				}
				if bufs == nil || !direct {
					// (A step evalStep builds a set of its own for is
					// taken as it is, not copied.)
					matched, err := evalStep(step, cn, ctx, &pc)
					if err != nil {
						bufs.giveNodes(cur, nxt)
						return nil, nil, false, err
					}
					current = bufs.normalized(matched)
					inScratch = false
					continue
				}
				matched, err := appendStep(nxt[:0], step, cn, ctx, &pc)
				if err != nil {
					bufs.giveNodes(cur, nxt)
					return nil, nil, false, err
				}
				current = matched.normalize()
				cur, nxt = matched[:0], cur
				inScratch = true
				continue
			}
			current = NodeSet{cn}
		}
		if step.Postfix != nil {
			// PostfixExpr step (function call etc.): evaluate per context node.
			var items []Item
			size := len(current)
			// One scratch context per step, overwritten per context node and
			// replaced only once an evaluation captured it (as in
			// applyPredicateOrdered).
			sub := scratchCtx(ctx)
			fresh := true
			for idx, cn := range current {
				if sub.captured {
					sub, fresh = scratchCtx(ctx), true
				}
				if fresh {
					sub.derive(ctx)
					sub.Node, sub.Pos, sub.Size, sub.CtxItem = cn, idx+1, size, cn
					fresh = false
				} else {
					sub.reuseFrom(ctx)
					sub.Node, sub.CtxItem, sub.Pos = cn, cn, idx+1
				}
				if patternTop != nil {
					sub.PatternTop = patternTop
				}
				pv, err := evalExpr(step.Postfix, sub)
				if err != nil {
					bufs.giveNodes(cur, nxt)
					return nil, nil, false, err
				}
				items = appendItems(items, pv)
			}
			bufs.giveCtx(sub)
			inScratch = false
			// XPath 3.1 §3.3.3: when E1/E2 yields NODES the result is returned
			// in document order with duplicates eliminated. That applies to a
			// postfix (non-axis) right operand just as much as to an axis step
			// — "./(//c[@id='33'], //c[@id='11'])" is ordered by the tree, not
			// by the way the sequence was written (bug-5802). A postfix step
			// that is not the right operand of "/" at all (the first step of a
			// relative path) keeps the order its own expression produced, and is
			// not itself subject to the last-step mixed node/atomic check.
			isPathStep := i > 0 || n.Absolute || n.Start != nil
			if i == len(n.Steps)-1 {
				var res Object
				if isPathStep {
					res, err = pathStepResult(items)
					if err != nil {
						bufs.giveNodes(cur, nxt)
						return nil, nil, false, err
					}
				} else {
					res = FromItems(items)
				}
				bufs.giveNodes(cur, nxt)
				if ns, isNodes := res.(NodeSet); isNodes {
					return ns, nil, false, nil
				}
				return nil, res, false, nil
			}
			result := FromItems(items)
			// Only nodes can be navigated further.
			ns, ok := ToNodeSet(result)
			if !ok {
				bufs.giveNodes(cur, nxt)
				return nil, nil, false, fmt.Errorf("err:XPTY0019: a path step needs nodes on its left side")
			}
			current = ns.normalize()
			continue
		}
		var pc prefixCache // one prefix resolution for this step across ALL its context nodes
		direct := directStep(step, ctx) || (len(step.Preds) == 1 && nthStep(step, ctx) != 0)
		if len(step.Preds) == 0 && len(current) > 1 {
			current = essentialContexts(step.Axis, current)
			if (step.Axis == "ancestor" || step.Axis == "ancestor-or-self") && len(current) > 1 && !disableLazy && lazyStep(step, ctx) && xmltree.Ascending(current) {
				up, err := commonAncestors(step, current, ctx, &pc)
				if err != nil {
					bufs.giveNodes(cur, nxt)
					return nil, nil, false, err
				}
				current, inScratch = up, false
				continue
			}
		}
		if dst != nil && last && direct {
			next := (*dst)[:0]
			for _, cn := range current {
				var err error
				if next, err = appendStep(next, step, cn, ctx, &pc); err != nil {
					bufs.giveNodes(cur, nxt)
					return nil, nil, false, err
				}
			}
			bufs.giveNodes(cur, nxt)
			ns, inBuf = intoDst(next, dst)
			return ns, nil, inBuf, nil
		}
		if len(current) == 1 && (bufs == nil || !direct) {
			// The step's result is taken as is rather than copied: evalStep
			// always builds it by appending into a slice of its own (never
			// the tree's Children/Attrs that axisNodes hands it), so nothing
			// else references it. One context node is the shape of every
			// select="child" in a template body.
			matched, err := evalStep(step, current[0], ctx, &pc)
			if err != nil {
				bufs.giveNodes(cur, nxt)
				return nil, nil, false, err
			}
			current = bufs.normalized(matched)
			inScratch = false
			continue
		}
		next := nxt[:0]
		for _, cn := range current {
			var err error
			if next, err = appendStep(next, step, cn, ctx, &pc); err != nil {
				bufs.giveNodes(cur, nxt)
				return nil, nil, false, err
			}
		}
		current = next.normalize()
		if bufs != nil {
			cur, nxt = next[:0], cur
			inScratch = true
		}
	}
	if boxed && (one != nil || inScratch && len(current) == 1) {
		if one == nil {
			one = current[0]
		}
		bufs.giveNodes(cur, nxt)
		return nil, setOf(one), false, nil
	}
	if one != nil {
		current = NodeSet{one} // a path without steps: its starting node
	}
	if inScratch && cap(current) <= maxNodeBuf {
		// (A set that outgrew the pool's bound is in an array append made
		// for it, which the pool would not keep: it is the result as it is.)
		current = detachNodes(current)
	}
	bufs.giveNodes(cur, nxt)
	return current, nil, false, nil
}

// intoDst is a last step's set built in *dst's array: normalized in place,
// and the array given back through dst when the set outgrew it. A set that
// outgrew the pool's bound (maxNodeBuf) is in an array append made for it,
// which is not kept as the scratch (it would pin that much for the run and
// be copied by a reader that passes the set on): inBuf is false for it, as
// for a set of a path's own, and it is the result as it is.
func intoDst(ns NodeSet, dst *NodeSet) (NodeSet, bool) {
	ns = ns.normalize()
	if cap(ns) > maxNodeBuf {
		if len(ns) == 0 {
			return nil, false
		}
		return ns, false
	}
	if cap(ns) > cap(*dst) {
		*dst = ns[:0]
	}
	return ns, true
}

// scratchPath returns e as a path whose last step is a direct one with no
// postfix — "items/item/@sku", "$o/date", "/orders/order" — for a reader
// that may have it built in its scratch array (evalPathInto): nil for
// anything else. A pattern top (checked at evaluation) still rules it out.
func scratchPath(e Expr) *PathExpr {
	p, ok := e.(*PathExpr)
	if !ok || len(p.Steps) == 0 {
		return nil
	}
	st := p.Steps[len(p.Steps)-1]
	if st.Postfix != nil || !directStep(st, nil) {
		return nil
	}
	return p
}

// appendStep appends the nodes step selects from context node cn to dst —
// evalStep's result without the set of its own, for a step whose result is
// appended to a larger one or read and dropped. A step with predicates, a
// reverse axis, the namespace axis or a pattern top (evalStep's special
// cases) is evaluated as before and copied.
func appendStep(dst NodeSet, step *Step, cn *xmltree.Node, ctx *Context, pc *prefixCache) (NodeSet, error) {
	if directStep(step, ctx) {
		switch step.Axis {
		case "descendant", "descendant-or-self":
			if step.Axis == "descendant-or-self" {
				ok, err := matchTestC(&step.Test, step.Axis, cn, ctx, pc)
				if err != nil {
					return nil, err
				}
				if ok {
					dst = append(dst, cn)
				}
			}
			if err := collectDescendantsFiltered(cn, &step.Test, step.Axis, ctx, pc, &dst); err != nil {
				return nil, err
			}
			return dst, nil
		case "parent":
			p := baseURIParent(cn)
			if p == nil {
				return dst, nil
			}
			one := [1]*xmltree.Node{p}
			return appendMatches(dst, one[:], step, ctx, pc)
		case "preceding-sibling":
			// In document order at once.
			sibs, idx := siblingsOf(cn)
			if idx <= 0 {
				return dst, nil
			}
			return appendMatches(dst, sibs[:idx], step, ctx, pc)
		default:
			if step.Axis == "self" {
				one := [1]*xmltree.Node{cn}
				return appendMatches(dst, one[:], step, ctx, pc)
			}
			return appendMatches(dst, axisNodes(step.Axis, cn), step, ctx, pc)
		}
	}
	if num := nthStep(step, ctx); num != 0 {
		return axisRange(dst, step, cn, ctx, pc, num, num)
	}
	matched, err := evalStep(step, cn, ctx, pc)
	if err != nil {
		return nil, err
	}
	return append(dst, matched...), nil
}

// directStep reports whether step's nodes can be appended to a set as they
// are matched (appendStep): no predicates, a forward axis other than
// namespace, or parent or preceding-sibling, and no pattern top (evalStep's special cases).
func directStep(step *Step, ctx *Context) bool {
	if len(step.Preds) != 0 || (ctx != nil && ctx.PatternTop != nil) {
		return false
	}
	switch step.Axis {
	case "ancestor", "ancestor-or-self", "preceding", "namespace", "": // ("": a postfix step)
		return false
	}
	return true
}

// nthStep is the position a step selects one node by, "item[1]", which appendStep
// takes without a set of its own; 0 for any other step.
func nthStep(step *Step, ctx *Context) int {
	if len(step.Preds) == 1 {
		if lit, ok := step.Preds[0].(*LiteralExpr); ok {
			if num, ok := asPositionalInt(lit.Val); ok && num > 0 && lazyStep(step, ctx) {
				return num
			}
		}
	}
	return 0
}

// unionStep returns e's step when e is a relative path of one predicate-free
// child:: or attribute:: step with no prefix to resolve — "@*", "node()",
// "text()", "@id" — the operands of "@*|node()", the most evaluated union
// there is; nil for anything else.
func unionStep(e Expr) *Step {
	p, ok := e.(*PathExpr)
	if !ok || p.Start != nil || p.Absolute || len(p.Steps) != 1 {
		return nil
	}
	st := p.Steps[0]
	if st.Postfix != nil || st.Fuse != nil || len(st.Preds) > 0 ||
		(st.Axis != "child" && st.Axis != "attribute") ||
		st.Test.Prefix != "" || st.Test.URI == nsXMLNS {
		return nil
	}
	return st
}

// evalStepScratch evaluates the one-step relative path st — unionStep's
// shape: a predicate-free child:: or attribute:: step with no prefix to
// resolve — from the context node into buf's array, with the result
// evalPathNodes gives that path: the step's matches, normalized. ok is false,
// and nothing has been evaluated, whenever the context is not the plain one
// (no node, an atomic or synthetic context item, a pattern top): the caller
// then evaluates the path as before, which raises the errors and applies the
// child-or-top rule. The result aliases buf when that has room, so a caller
// reads it before its next evaluation and never keeps it, and gives buf back
// grown (ns[:0]) when it did not. An empty result is an empty, non-nil set.
func evalStepScratch(st *Step, ctx *Context, buf NodeSet) (ns NodeSet, ok bool, err error) {
	if ctx == nil || ctx.PatternTop != nil {
		return nil, false, nil
	}
	cn := ctx.Node
	if cn == nil {
		cn, _ = ctx.CtxItem.(*xmltree.Node)
	}
	if cn == nil || cn.SynthCtx() {
		return nil, false, nil
	}
	// evalExpr's nesting count, as evalPathCounted keeps it for the path.
	ctx.evalDepth++
	if ctx.evalDepth > maxEvalDepth {
		ctx.evalDepth--
		return nil, false, fmt.Errorf("err:XPDY0001: expression nesting too deep")
	}
	var pc prefixCache
	ns, err = appendMatches(buf[:0], axisNodes(st.Axis, cn), st, ctx, &pc)
	ctx.evalDepth--
	if err != nil {
		return nil, true, err
	}
	return ns.normalize(), true, nil
}

// keepScratch gives a grown scratch array back to the stack.
func keepScratch(ctx *Context, ns NodeSet) {
	if cap(ns) > cap(ctx.ArgStack.nodes) {
		ctx.ArgStack.nodes = ns[:0]
	}
}

// detachNodes is a node set built in a scratch array as a set of its own:
// nil when empty, as a path evaluates to, else a copy.
func detachNodes(ns NodeSet) NodeSet {
	if len(ns) == 0 {
		return nil
	}
	return append(make(NodeSet, 0, len(ns)), ns...)
}

// evalPathPredicate evaluates the path predicate p for an item's existence
// test: the unboxed set (v == nil) or, for a postfix last step, the value.
// A single predicate-free step is built in sub's scratch array, read by the
// caller's effective-boolean test only.
func evalPathPredicate(p *PathExpr, sub *Context) (ns NodeSet, v Object, err error) {
	if sub != nil && sub.ArgStack != nil {
		if st := unionStep(p); st != nil {
			if ns, ok, err := evalStepScratch(st, sub, sub.ArgStack.nodes); ok {
				if err == nil {
					keepScratch(sub, ns)
				}
				return ns, nil, err
			}
		} else if scratchPath(p) != nil {
			ns, v, _, err = evalPathCountedInto(p, sub, &sub.ArgStack.nodes, pathExists)
			return ns, v, err
		}
	}
	if sub == nil {
		return evalPathNodes(p, sub)
	}
	ns, v, _, err = evalPathCountedInto(p, sub, nil, pathExists)
	return ns, v, err
}

// evalStepUnion evaluates L|R for two unionStep operands from the context
// node, with the result the general UnionExpr case computes — each operand
// is the step's matches normalized, exactly as evalPath returns them, then
// the concatenation normalized — but built in ONE slice: the general case
// allocates each operand's slice, boxes each as an Object, and copies both
// into a third. The caller has checked everything evalPath would reject or
// treat specially (no context node, an atomic one, a PatternTop, the
// nesting limit its two nested evalExpr calls would reach).
func evalStepUnion(ls, rs *Step, ctx *Context) (NodeSet, error) {
	if bufs := argStackOf(ctx); bufs != nil && namesOne(&ls.Test) && namesOne(&rs.Test) {
		// "a|b" keeps few of the children: built in a lent array, and a set of
		// its own of the size it comes to.
		buf := bufs.takeNodes()
		ns, err := evalStepUnionInto(ls, rs, ctx, buf)
		if err != nil {
			bufs.giveNodes(buf, nil)
			return nil, err
		}
		out := detachNodes(ns)
		if cap(ns) > cap(buf) {
			buf = ns
		}
		bufs.giveNodes(buf, nil)
		return out, nil
	}
	ns, err := evalStepUnionInto(ls, rs, ctx, nil)
	if err != nil {
		return nil, err
	}
	return ns, nil
}

// namesOne reports whether t is the test for one name.
func namesOne(t *NodeTest) bool { return t.Kind == testName && !t.AnyName && !t.WildNS }

// evalStepUnionInto is evalStepUnion building its result in buf's array when
// that has room for every candidate.
//
// It returns the node set itself: boxing it into an Object is one allocation
// per call (the slice header), which only evalStepUnion's caller needs —
// EvalStaticStepUnionInto, the apply-templates select path, does not.
func evalStepUnionInto(ls, rs *Step, ctx *Context, buf NodeSet) (NodeSet, error) {
	cn := ctx.Node
	lc, rc := axisNodes(ls.Axis, cn), axisNodes(rs.Axis, cn)
	u := buf[:0]
	if cap(u) < len(lc)+len(rc) {
		u = make(NodeSet, 0, len(lc)+len(rc))
	}
	var pc prefixCache
	u, err := appendMatches(u, lc, ls, ctx, &pc)
	if err != nil {
		return nil, err
	}
	if ls.Axis == "attribute" && rs.Axis == "child" {
		// @*|node(), the identity template's select: a node's attributes
		// and its children are each listed in document order without
		// duplicates, and every attribute precedes every child (the order
		// assignOrder and the stream reader stamp, and docOrderBefore's
		// structural fallback), so the union is normalized as built.
		pc = prefixCache{}
		return appendMatches(u, rc, rs, ctx, &pc)
	}
	u = u.normalize() // in place on u's array, or a fresh slice
	mid := len(u)
	pc = prefixCache{}
	u, err = appendMatches(u, rc, rs, ctx, &pc)
	if err != nil {
		return nil, err
	}
	r := u[mid:].normalize()
	u = append(u[:mid], r...) // r is u[mid:] itself or its in-place prefix, or a fresh slice
	return u.normalize(), nil
}

// staticStepUnion returns the two steps of e when it is exactly L|R of two
// unionStep operands whose node tests read nothing of a Context but
// DefaultElemNS — "@*|node()", the select of every identity-style template,
// being the one evaluated most.
func staticStepUnion(e Expr) (ls, rs *Step, ok bool) {
	u, isUnion := e.(*UnionExpr)
	if !isUnion {
		return nil, nil, false
	}
	ls, rs = unionStep(u.L), unionStep(u.R)
	if ls == nil || rs == nil || !testNeedsOnlyDefaultNS(&ls.Test) || !testNeedsOnlyDefaultNS(&rs.Test) {
		return nil, nil, false
	}
	return ls, rs, true
}

// EvalStaticStepUnion evaluates p with context node n without a full Context,
// when p is a union of two plain steps that need none (staticStepUnion) and
// n is a real node: the result is the value Eval returns for any Context
// whose Node is n and whose DefaultElemNS is scratch's — Eval takes its union
// fast path then (evalExprNode), which reads nothing else. scratch must hold
// nothing but that DefaultElemNS; its Node is set for the call and cleared
// again. ok is false, and nothing evaluated, when p is not of that shape.
func (p *Parsed) EvalStaticStepUnion(n *xmltree.Node, scratch *Context) (NodeSet, bool) {
	return p.EvalStaticStepUnionInto(n, scratch, nil)
}

// EvalStaticStepUnionInto is EvalStaticStepUnion building the result in
// buf's array when that has room; buf's contents are overwritten.
func (p *Parsed) EvalStaticStepUnionInto(n *xmltree.Node, scratch *Context, buf NodeSet) (NodeSet, bool) {
	var ls, rs *Step
	switch p.unionState.Load() {
	case 1:
		return nil, false
	case 2:
		ls, rs = p.unionL, p.unionR
	default:
		var ok bool
		if ls, rs, ok = staticStepUnion(p.root); !ok {
			p.unionState.Store(1)
			return nil, false
		}
		p.unionL, p.unionR = ls, rs
		p.unionState.Store(2)
	}
	if n == nil || n.SynthCtx() {
		return nil, false
	}
	scratch.Node = n
	ns, err := evalStepUnionInto(ls, rs, scratch, buf)
	scratch.Node = nil
	if err != nil {
		return nil, false
	}
	return ns, true
}

// plainNameTest is a name test with nothing for the typed-mode rewrite to
// check (matchNameTestC's whole test), decided once for a step instead of
// per candidate: the principal node kind of the axis, and which of the
// expanded name's parts are compared with what. A candidate matches when
// its kind is kind and each part that is compared equals the test's.
type plainNameTest struct {
	uri, local string
	plainNameTests
	// hit is the name that matched last in one walk of
	// collectDescendantsPlain: nodes of one name share it.
	hit *xmltree.Name
}

// plainNameTests says what a plainNameTest compares.
type plainNameTests struct {
	kind             xmltree.Kind
	cmpURI, cmpLocal bool
	// noNS: the namespace compared with is the empty one, so a candidate
	// matches it by the length of its namespace alone (no memequal call
	// for the usual document in no namespace); cmpURI is then false.
	noNS bool
}

// decidePlainName decides a plain name test for the step's axis, in the
// order matchNameTestC decides them, so the answer is its answer for every
// candidate; a prefix that does not resolve is its error. A NodeTest field
// that changes what a name test matches must be added here, or make the
// callers fall through to matchTestC.
func decidePlainName(t *NodeTest, axis string, ctx *Context, pc *prefixCache) (pn plainNameTest, err error) {
	pn.kind = xmltree.KindElement
	switch axis {
	case "attribute":
		pn.kind = xmltree.KindAttribute
	case "namespace":
		pn.kind = xmltree.KindNamespace
	}
	pn.local = t.Local
	pn.cmpURI, pn.cmpLocal = true, !t.AnyName
	switch {
	case t.AnyName && t.Prefix == "" && !t.Braced:
		pn.cmpURI = false
	case t.WildNS:
		pn.cmpURI, pn.cmpLocal = false, true
	case t.Braced:
		pn.uri = t.URI
	default:
		if pc != nil {
			if !pc.done {
				pc.uri, pc.err = resolvePrefix(ctx, t.Prefix)
				pc.done = true
			}
			pn.uri, err = pc.uri, pc.err
		} else {
			pn.uri, err = resolvePrefix(ctx, t.Prefix)
		}
		if err != nil {
			return pn, err
		}
		if t.Prefix == "" && pn.uri == "" && pn.kind == xmltree.KindElement {
			pn.uri = ctx.DefaultElemNS
		}
	}
	if pn.cmpURI && pn.uri == "" {
		pn.cmpURI, pn.noNS = false, true
	}
	return pn, nil
}

// stepPlainName is decidePlainName for a step, answered from the step's
// cache (Step.pnDNS) when it holds the decision for ctx's default element
// namespace, and filling it, once, for an unprefixed test — the only kind
// whose decision reads nothing of the context but that namespace
// (resolvePrefix of "" is ""). A prefixed test is decided per evaluation,
// since its prefix resolves through the context's resolver.
//
// The step keeps what was decided in four bytes and not the whole test, whose
// strings it has: a compiled stylesheet consists of steps more than of
// anything else but its tree.
func stepPlainName(step *Step, ctx *Context, pc *prefixCache) (pn plainNameTest, err error) {
	t := &step.Test
	if ctx != nil && step.pnState.Load() == 1 && step.pnDNS == ctx.DefaultElemNS {
		if pn.uri = step.pnDNS; t.Braced { // (read only with cmpURI)
			pn.uri = t.URI
		}
		pn.local, pn.plainNameTests = t.Local, step.pnTests
		return pn, nil
	}
	pn, err = decidePlainName(t, step.Axis, ctx, pc)
	if err == nil && ctx != nil && t.Prefix == "" && step.pnState.CompareAndSwap(0, 2) {
		step.pnDNS, step.pnTests = ctx.DefaultElemNS, pn.plainNameTests
		step.pnState.Store(1)
	}
	return pn, err
}

// appendMatches appends the candidates that satisfy step's node test to dst.
// For a test that selects most of what it sees (node(), * or @*), a nil dst
// is allocated at the first match, sized for what can still follow (capped,
// so a long child list is not reserved whole): node() or @* over a handful of
// children or attributes is one allocation, not append's 1-2-4-8 regrowth. A
// name test, which typically keeps one candidate of several, grows by append
// as before rather than reserving room it will not use.
func appendMatches(dst, candidates NodeSet, step *Step, ctx *Context, pc *prefixCache) (NodeSet, error) {
	t := &step.Test
	broad := t.Kind == testNode ||
		(t.Kind == testName && t.AnyName && !t.WildNS && t.Prefix == "" && !t.Braced)
	if t.Kind == testName && !t.TypedElem && len(candidates) > 0 {
		// A plain name test, decided once for the step instead of per
		// candidate (plainNameTest); a prefix that does not resolve is its
		// error.
		pn, err := stepPlainName(step, ctx, pc)
		if err != nil {
			return nil, err
		}
		is := &noName // the name that matched last: most have the same one
		for i, c := range candidates {
			if c.Kind != pn.kind {
				continue
			}
			if nm := c.NameRef; nm != is {
				if nm == nil {
					nm = &unnamed
				}
				if (pn.cmpLocal && nm.Local != pn.local) || (pn.noNS && len(nm.Space) != 0) || (pn.cmpURI && nm.Space != pn.uri) {
					continue
				}
				is = nm
			}
			if dst == nil && broad {
				dst = make(NodeSet, 0, min(len(candidates)-i, 16))
			}
			dst = append(dst, c)
		}
		return dst, nil
	}
	for i, c := range candidates {
		ok, err := matchTestC(&step.Test, step.Axis, c, ctx, pc)
		if err != nil {
			return nil, err
		}
		if ok {
			if dst == nil && broad {
				dst = make(NodeSet, 0, min(len(candidates)-i, 16))
			}
			dst = append(dst, c)
		}
	}
	return dst, nil
}

// onOrTop reports whether axis, as child-or-top, attribute-or-top or
// namespace-or-top of a pattern (XSLT 3.0 §5.5.3), selects a parentless context
// node of kind k (see Context.PatternTop).
func onOrTop(axis string, k xmltree.Kind) bool {
	switch k {
	case xmltree.KindElement, xmltree.KindText, xmltree.KindComment, xmltree.KindPI:
		return axis == "child"
	case xmltree.KindAttribute:
		return axis == "attribute"
	case xmltree.KindNamespace:
		return axis == "namespace"
	}
	return false
}

// plainAxes is ctx with the axes of an ordinary path.
func plainAxes(ctx *Context) *Context {
	if ctx.PatternTop == nil {
		return ctx
	}
	var plain Context
	plain.copyOf(ctx)
	plain.PatternTop = nil
	return &plain
}

// evalPatternStep answers for a step on the axes of a pattern where they differ
// from those of a path (XSLT 3.0 §5.5.3); done is false where they do not.
func evalPatternStep(step *Step, cn *xmltree.Node, ctx *Context, pc *prefixCache) (ns NodeSet, done bool, err error) {
	keep := len(step.Preds) > 0 && step.firstShape(ctx) == predOther
	if step.Axis == "child" && !step.AxisExplicit && step.Test.Kind == testDocument {
		// document-node() without an axis is on the self axis.
		if ns, err = appendMatches(nil, NodeSet{cn}, step, ctx, pc); err == nil {
			ns, err = finishStep(step, ns, step.Preds, ctx, keep)
		}
		return ns, true, err
	}
	if cn != ctx.PatternTop || !onOrTop(step.Axis, cn.Kind) {
		return nil, false, nil
	}
	// child-or-top and the like: the node itself, whose position is 1
	// ("para[1]" matches a para without a parent). The step gives its children
	// too, as "node()" matches every element, "whether or not it has a parent".
	top, err := appendMatches(nil, NodeSet{cn}, step, ctx, pc)
	if err == nil {
		top, err = finishStep(step, top, step.Preds, ctx, false)
	}
	if err != nil || len(top) == 0 {
		return nil, false, err
	}
	if ns, err = appendMatches(nil, axisNodes(step.Axis, cn), step, ctx, pc); err == nil {
		ns, err = finishStep(step, ns, step.Preds, ctx, keep)
	}
	return append(top, ns...), true, err
}

// evalStep produces the nodes selected by step from context node cn.
func evalStep(step *Step, cn *xmltree.Node, ctx *Context, pc *prefixCache) (NodeSet, error) {
	var matched NodeSet
	preds := step.Preds
	if len(preds) > 0 {
		// A first predicate that selects by position ends the walk there.
		lazy, done, err := lazyPreds(step, cn, ctx, pc)
		if err != nil {
			return nil, err
		}
		if done > 0 {
			if len(lazy) == 0 {
				return nil, nil
			}
			return finishStep(step, lazy, preds[done:], ctx, false)
		}
	}
	if ctx != nil && ctx.PatternTop != nil {
		if ns, done, err := evalPatternStep(step, cn, ctx, pc); done || err != nil {
			return ns, err
		}
	}
	switch step.Axis {
	case "descendant", "descendant-or-self":
		// Fused walk+filter (collectDescendantsFiltered's doc comment) — the
		// one axis where materializing every candidate before testing it is
		// genuinely wasteful at scale, since a descendant walk's candidate
		// count grows with the WHOLE subtree, not with one node's immediate
		// neighborhood the way child/attribute/sibling do.
		if step.Axis == "descendant-or-self" {
			ok, err := matchTestC(&step.Test, step.Axis, cn, ctx, pc)
			if err != nil {
				return nil, err
			}
			if ok {
				matched = append(matched, cn)
			}
		}
		if err := collectDescendantsFiltered(cn, &step.Test, step.Axis, ctx, pc, &matched); err != nil {
			return nil, err
		}
	case "ancestor", "ancestor-or-self":
		var err error
		if len(preds) == 0 && lazyStep(step, ctx) {
			// Without a list of all candidates.
			depth := 1
			for p := cn.Parent; p != nil; p = p.Parent {
				depth++
			}
			matched, err = axisRange(make(NodeSet, 0, depth), step, cn, ctx, pc, 1, math.MaxInt)
		} else {
			matched, err = appendMatches(nil, axisNodes(step.Axis, cn), step, ctx, pc)
		}
		if err != nil {
			return nil, err
		}
	default:
		var candidates, lent NodeSet
		if step.Axis == "namespace" {
			candidates = namespaceNodes(cn)
		} else if step.Axis == "preceding-sibling" && ctx != nil && ctx.ArgStack != nil {
			// The list, which is in the other direction, in a lent array.
			sibs, idx := siblingsOf(cn)
			candidates = ctx.ArgStack.takeNodes()
			for i := idx - 1; i >= 0; i-- {
				candidates = append(candidates, sibs[i])
			}
			lent = candidates
		} else {
			candidates = axisNodes(step.Axis, cn)
		}
		if len(preds) == 1 && ctx != nil && ctx.ArgStack != nil && step.firstShape(ctx) == predOther {
			ns, err := filterCandidates(step, candidates, ctx, pc)
			if lent != nil {
				ctx.ArgStack.giveNodes(lent, nil)
			}
			return ns, err
		}
		var err error
		if matched, err = appendMatches(nil, candidates, step, ctx, pc); err != nil {
			return nil, err
		}
		if lent != nil {
			ctx.ArgStack.giveNodes(lent, nil)
		}
	}
	return finishStep(step, matched, preds, ctx, len(preds) > 0 && step.firstShape(ctx) == predOther)
}

// filterCandidates is what the one predicate of step, which does not select by
// position, leaves of the candidates. The nodes it is asked for are in a lent array.
func filterCandidates(step *Step, candidates NodeSet, ctx *Context, pc *prefixCache) (NodeSet, error) {
	buf, err := appendMatches(ctx.ArgStack.takeNodes(), candidates, step, ctx, pc)
	if err != nil {
		return nil, err
	}
	kept, err := applyPredicateEach(buf, step.Preds[0], ctx, 0)
	if err != nil {
		return nil, err
	}
	ctx.ArgStack.giveNodes(buf, nil)
	if isReverseAxis(step.Axis) {
		reverseNodes(kept) // (finishStep)
	}
	return kept, nil
}

// finishStep applies the predicates preds to a step's matched nodes, in axis
// order, and puts what is left in document order. byValue says that the first
// of them does not select by position (predOther).
func finishStep(step *Step, matched NodeSet, preds []Expr, ctx *Context, byValue bool) (NodeSet, error) {
	reverse := isReverseAxis(step.Axis)
	for i, pred := range preds {
		var err error
		if i == 0 && byValue {
			matched, err = applyPredicateEach(matched, pred, ctx, wantedOf(preds, i, len(matched), ctx))
		} else {
			matched, err = applyPredicateOrdered(matched, pred, ctx, wantedOf(preds, i, len(matched), ctx))
		}
		if err != nil {
			return nil, err
		}
	}
	if reverse {
		// A reverse axis delivers its nodes in REVERSE document order — which
		// is what the predicates' proximity positions above are based on — but
		// the STEP's result is a node-set, and a path expression's result is in
		// document order. The caller restores that with normalize(), which
		// sorts on Node.Order() — an index only a PARSED tree carries, so in a
		// tree constructed at run time (an RTF, an xsl:copy-of result, a
		// stylesheet function's result) the sort is a no-op and the reversal
		// would survive. Undo it here instead (copy-4305:
		// "$copied/d/ancestor-or-self::*" must read c, d — not d, c).
		reverseNodes(matched)
	}
	return matched, nil
}

// applyPredicateOrdered applies a predicate to a node set as it is. It must NOT re-normalize (sort+dedupe) here: its one caller, evalFilter,
// hands it whatever NodeSet-typed value the FilterExpr's primary evaluated
// to — for a genuine path/union expression that value is already normalized
// by evalPath/UnionExpr's own construction, but for a general sequence
// constructor or variable reference (e.g. "(root(), /, /doc)[3]",
// "$var as='node()+'[3]") FromItems ALSO returns a NodeSet whenever every
// item happens to be a node, even though such a sequence deliberately
// preserves construction order and duplicate node identities (the comma
// operator is order/duplicate-preserving, unlike a location path) — a
// re-normalize here silently collapsed two equal-identity nodes into one,
// shifting every later item's position (as-1304: (root(), /, /doc)[3] must
// still see 3 positions, not 2).
//
// The nodes are in AXIS order: axisNodes returns a reverse axis nearest-first, so the context position is
// the list index for forward and reverse axes alike (bang-13:
// preceding-sibling::*[1] is the nearest sibling; flipping the position a
// second time selected the document-order first one). want says which of the
// survivors the next predicate looks at (wantedOf): others may be missing.
func applyPredicateOrdered(ns NodeSet, pred Expr, ctx *Context, want int) (NodeSet, error) {
	size := len(ns)
	if _, lit := pred.(*LiteralExpr); !lit && size > 0 {
		lo, hi, ok, err := selectRange(pred, ctx, size, ns[0])
		if err != nil {
			return nil, err
		}
		if ok {
			if lo > hi {
				return nil, nil
			}
			// Handed out as a cut of ns, capacity cut too, when that keeps
			// most of it (as fn:subsequence does); else a copy.
			part := ns[lo-1 : hi : hi]
			if 2*len(part) < size && !ctx.ArgStack.holdsNodes(ns) {
				part = append(make(NodeSet, 0, len(part)), part...)
			}
			return part, nil
		}
		if c, isComp := pred.(*CompareExpr); isComp && size >= placesMin && !disableLazy {
			if p, ok := pagePlaces(c, ctx, size); ok {
				lo, hi := p.span(want)
				part := make(NodeSet, 0, hi-lo)
				for ; lo < hi; lo++ {
					part = append(part, ns[p.at(lo)-1])
				}
				return part, nil
			}
		}
	}
	// A numeric LITERAL predicate ("[1]", "[3]") selects one position and
	// depends on nothing in the per-item context: pick it directly instead of
	// building a context for and evaluating the literal against every item
	// (key('k', .)[1] over a large key group paid that for the whole group).
	if lit, ok := pred.(*LiteralExpr); ok {
		if num, ok := asPositionalInt(lit.Val); ok {
			if num < 1 || num > size {
				return nil, nil
			}
			if size <= 16 { // (nothing to speak of is kept)
				return ns[num-1 : num : num], nil
			}
			return NodeSet{ns[num-1]}, nil
		}
	}
	return applyPredicateEach(ns, pred, ctx, want)
}

// applyPredicateEach evaluates pred on every node of ns in turn.
func applyPredicateEach(ns NodeSet, pred Expr, ctx *Context, want int) (NodeSet, error) {
	size := len(ns)
	if want != 0 {
		return keepWanted(ns, pred, ctx, want)
	}
	var out NodeSet
	pathPred, _ := pred.(*PathExpr)
	var test *loopTest
	if size >= loopTestMin && pathPred == nil {
		test = newLoopTest(pred, ctx)
	}
	// One scratch context serves every item: it is overwritten wholesale per
	// item, and replaced by a fresh one only when an evaluation CAPTURED it
	// (Context.captured — a function item holding the pointer could otherwise
	// observe a later item's focus). It is lent by the stack and given back.
	sub := scratchCtx(ctx)
	fresh := true // sub holds nothing of ctx yet (built below on its first item)
	for i, node := range ns {
		if err := ctx.poll(); err != nil {
			return nil, err
		}
		pos := i + 1
		if sub.captured {
			sub, fresh = scratchCtx(ctx), true
		}
		if fresh {
			sub.derive(ctx)
			sub.Node, sub.Pos, sub.Size = node, pos, size
			fresh = false
		} else if test != nil && !test.dirty {
			sub.Node, sub.Pos = node, pos
		} else {
			// Between two items only the focus changes (reuseFrom).
			sub.reuseFrom(ctx)
			sub.Node, sub.Pos = node, pos
		}
		if test != nil {
			test.dirty = isCarrier(node) // (then evaluated below)
		}
		if test != nil && !test.dirty {
			keep, err := test.holds(sub)
			if err != nil {
				return nil, err
			}
			if keep {
				out = append(out, node)
			}
			if i == 0 && test.nodes[0].one {
				rest, ok, err := test.theOne(ns[1:], ctx)
				if err != nil {
					return nil, err
				}
				if ok {
					out = append(out, rest...)
					break
				}
			}
			continue
		}
		// A path predicate ([@b], [item]) is an existence test: its node
		// set is never a position (asPositionalInt), so only its effective
		// boolean value is needed, taken without boxing the set.
		var v Object
		var err error
		if pathPred != nil {
			var ns NodeSet
			ns, v, err = evalPathPredicate(pathPred, sub)
			if err != nil {
				return nil, err
			}
			if v == nil {
				vb, err := nodeSetEBV(ns)
				if err != nil {
					return nil, err
				}
				if vb {
					out = append(out, node)
				}
				continue
			}
		} else {
			v, err = evalExpr(pred, sub)
			if err != nil {
				return nil, err
			}
		}
		if num, ok := asPositionalInt(v); ok {
			if num == pos {
				out = append(out, node)
			}
			continue
		}
		vb, err := EffectiveBoolErr(v)
		if err != nil {
			return nil, err
		}
		if vb {
			out = append(out, node)
		}
	}
	ctx.ArgStack.giveLoop(test)
	ctx.ArgStack.giveCtx(sub)
	return out, nil
}

// evalBool is the effective boolean value of e. The nodes of a path are looked at
// where they are gathered, and one is enough (evalPathPredicate).
func evalBool(e Expr, ctx *Context) (bool, error) {
	if p, ok := e.(*PathExpr); ok && ctx != nil {
		ns, v, err := evalPathPredicate(p, ctx)
		if err != nil {
			return false, err
		}
		if v == nil {
			return nodeSetEBV(ns)
		}
		return EffectiveBoolErr(v)
	}
	v, err := evalExpr(e, ctx)
	if err != nil {
		return false, err
	}
	return EffectiveBoolErr(v)
}

// decidedByRight is the value of an and/or whose left operand failed with err:
// a right operand that decides the value alone does so (XPath 3.1 §3.8 leaves
// the choice, but not in 1.0 compatibility mode), any other leaves the error.
// A rule of a validation, xs:decimal(x) = y or not(x), then has an answer for a
// document that is wrong elsewhere, in whatever order it was written.
func decidedByRight(n *BinaryExpr, or bool, err error, ctx *Context) (Object, error) {
	if !ctx.BC10 && ValueError(err) {
		if ok, rerr := evalBool(n.R, ctx); rerr == nil && ok == or {
			return ok, nil
		}
	}
	return nil, err
}

// ValueError reports whether err is about the values of an expression: not a
// limit of the processor, a cancellation, an xsl:message that terminates or an
// error the expression raised on purpose.
func ValueError(err error) bool {
	msg := err.Error()
	i := strings.Index(msg, "err:")
	if i < 0 {
		return false
	}
	code := msg[i+4:]
	return strings.HasPrefix(code, "XPTY") || strings.HasPrefix(code, "XPDY0002") ||
		strings.HasPrefix(code, "FO") && !strings.HasPrefix(code, "FOER")
}

func evalBinary(n *BinaryExpr, ctx *Context) (Object, error) {
	if or := n.Op == "or"; or || n.Op == "and" {
		var ok bool
		var err error
		if p, isPath := n.L.(*PathExpr); isPath {
			if ok, err = evalBool(p, ctx); err != nil {
				return decidedByRight(n, or, err, ctx)
			}
		} else {
			v, err := evalExpr(n.L, ctx)
			if err != nil {
				return decidedByRight(n, or, err, ctx)
			}
			if ok, err = EffectiveBoolErr(v); err != nil {
				return decidedByRight(n, or, err, ctx)
			}
		}
		if ok == or {
			return ok, nil
		}
		if p, isPath := n.R.(*PathExpr); isPath {
			if ok, err = evalBool(p, ctx); err != nil {
				return nil, err
			}
		} else {
			v, err := evalExpr(n.R, ctx)
			if err != nil {
				return nil, err
			}
			if ok, err = EffectiveBoolErr(v); err != nil {
				return nil, err
			}
		}
		return ok, nil
	}

	if n.lean && ctx != nil && !ctx.BC10 {
		var x number
		if err := n.number(ctx, &x); err != nil {
			return nil, err
		}
		return x.object(), nil
	}
	l, err := evalExpr(n.L, ctx)
	if err != nil {
		return nil, err
	}
	r, err := evalExpr(n.R, ctx)
	if err != nil {
		return nil, err
	}

	switch n.Op {
	case "+", "-", "*", "div", "mod", "idiv":
		return evalArith(ctx, n.Op, l, r)
	}
	return nil, fmt.Errorf("unknown operator %q", n.Op)
}

// nodeSetOperand converts an operand of union/intersect/except to a node set.
// The operators take node()* only: any atomic, map, array or function item is
// XPTY0004 ((1, 2, 3) union (1, 2, 3), 1 intersect 2 — K2-SeqUnion-5/46/47,
// K2-SeqIntersect-1/43/44, K2-SeqExcept-1).
func nodeSetOperand(o Object, op string) (NodeSet, error) {
	if o == nil {
		return nil, nil
	}
	ns, ok := ToNodeSet(o)
	if !ok {
		return nil, fmt.Errorf("err:XPTY0004: operands of %s must be nodes", op)
	}
	return ns, nil
}

func evalIntersectExcept(n *IntersectExceptExpr, ctx *Context) (Object, error) {
	l, err := evalExpr(n.L, ctx)
	if err != nil {
		return nil, err
	}
	r, err := evalExpr(n.R, ctx)
	if err != nil {
		return nil, err
	}
	ln, err := nodeSetOperand(l, n.Op)
	if err != nil {
		return nil, err
	}
	rn, err := nodeSetOperand(r, n.Op)
	if err != nil {
		return nil, err
	}
	if s := argStackOf(ctx); !disableLazy && s.ascending(ln) && s.ascending(rn) {
		return mergeSets(ln, rn, n.Op == "intersect"), nil
	}
	inR := newNodeSet(len(rn))
	for _, x := range rn {
		inR.add(x)
	}
	var out NodeSet
	for _, x := range ln {
		if n.Op == "intersect" && inR.has(x) {
			out = append(out, x)
		} else if n.Op == "except" && !inR.has(x) {
			out = append(out, x)
		}
	}
	return out.normalize(), nil
}

func evalCast(n *CastExpr, ctx *Context) (Object, error) {
	o, err := evalOperand(n.X, ctx)
	if err != nil {
		return nil, err
	}
	if v, known, err := evalCastPlain(n, &o, ctx); known {
		return v, err
	}
	v := o.object()
	items, err := Atomize(v)
	if err != nil {
		return nil, err
	}
	target := n.Type.Item.Atom
	allowEmpty := n.Type.Occur == '?'
	// A USER-DEFINED simple type target goes to the schema, which owns the
	// facets that decide validity (import-schema-021..025, notation-0002).
	if st := n.Type.Item.SchemaType; st != nil {
		if len(items) == 0 {
			if n.Castable {
				return allowEmpty, nil
			}
			if allowEmpty {
				return emptySeq, nil
			}
			return nil, fmt.Errorf("err:XPTY0004: cannot cast empty sequence")
		}
		if len(items) != 1 {
			if n.Castable {
				return false, nil
			}
			return nil, fmt.Errorf("err:XPTY0004: the operand of a cast is a sequence of %d items", len(items))
		}
		v, err := castToNamedSchemaType(items[0], *st, ctx)
		if n.Castable {
			return err == nil, nil
		}
		return v, err
	}
	// Abstract types are never legal cast/castable targets — a STATIC error
	// regardless of the operand ('x' castable as xs:anyAtomicType,
	// () castable as xs:NOTATION — XPST0080).
	if target == XSnotation || target == XSanyAtomicType {
		return nil, fmt.Errorf("err:XPST0080: %s is not a valid cast target", target)
	}
	if err := checkBareTypes(n.Type, ctx); err != nil {
		return nil, err
	}
	if n.Castable {
		if len(items) == 0 {
			return allowEmpty, nil
		}
		if len(items) != 1 {
			return false, nil
		}
		if n.Type.List {
			_, err := castToXSList(items[0], target)
			return err == nil, nil
		}
		_, err := castInContext(items[0], target, ctx)
		return err == nil, nil
	}
	if len(items) == 0 {
		if allowEmpty {
			return emptySeq, nil
		}
		return nil, fmt.Errorf("err:XPTY0004: cannot cast empty sequence")
	}
	if len(items) != 1 {
		return nil, fmt.Errorf("err:XPTY0004: the operand of a cast is a sequence of %d items", len(items))
	}
	if n.Type.List {
		return castToXSList(items[0], target)
	}
	return castInContext(items[0], target, ctx)
}

// castInContext is CastTo for the XPath cast/castable expression and the xs:T()
// constructors — the places that have a static context. A string cast to
// xs:QName resolves its prefix against the in-scope namespaces (K2-SeqExprCast-1,
// FONS0004 when unbound), and xs:anyURI additionally requires a well-formed
// URI (the shared CastTo stays XSD-1.1-lenient for the schema validator).
func castInContext(it Item, target AtomType, ctx *Context) (Object, error) {
	if target == XSqname {
		if a, ok := it.(*Atomic); ok && a.T != XSqname && a.T != XSuntypedAtomic && a.T != XSanyURI && (isStringType(a.T) || a.T == XSstring) {
			return constructQName(ctx, a)
		}
		// xs:untypedAtomic → xs:QName: XQuery/XPath 1.0 disallowed this
		// unconditionally, but XPath/XQuery 3.0 (bug 16059) permits it —
		// resolved exactly like a plain string source (constructQName), the
		// one difference being the error code on an ill-formed lexical
		// value: FORG0001 (a general CAST error, K-SeqExprCast-422a), not
		// fn:QName's own FOCA0002 — so this does its own qnValidLexical
		// check rather than sharing constructQName's (K-SeqExprCast-71b:
		// "ncname" with no prefix succeeds; -71a/422/423 pin the PRE-3.0
		// unconditional rejection, but are version-gated to XP20/XQ10 only,
		// which this XP31 engine never satisfies).
		if a, ok := it.(*Atomic); ok && a.T == XSuntypedAtomic {
			lex := xmltree.TrimSpace(a.Lexical())
			prefix, local, lok := qnValidLexical(lex)
			if !lok {
				return nil, fmt.Errorf("err:FORG0001: %q is not a valid lexical QName", lex)
			}
			space := ""
			if prefix != "" {
				if space, lok = ctx.prefixURI(prefix); !lok {
					return nil, fmt.Errorf("err:FONS0004: no namespace declared for prefix %q", prefix)
				}
			} else if ctx != nil {
				space = ctx.DefaultElemNS
				if space == "" && ctx.NS != nil {
					space, _ = ctx.NS.ResolveNS("")
				}
			}
			return NewQName(xmltree.Name{Prefix: prefix, Local: local, Space: space}), nil
		}
	}
	if (target == XSdouble || target == XSfloat) && ctx != nil && ctx.XSDVersion == "1.0" {
		if a, ok := it.(*Atomic); ok && !a.IsNumeric() && a.T != XSboolean {
			if xmltree.TrimSpace(a.Lexical()) == "+INF" {
				return nil, fmt.Errorf("err:FORG0001: %q is not a valid %s literal under XSD 1.0", "+INF", target)
			}
		}
	}
	// A year of all zeros ("0000", "-0000", "0000-05", …) is prohibited by
	// XSD 1.0's gYear/gYearMonth lexical grammar note ("'0000' is
	// prohibited"); XSD 1.1 changed this so '0000' denotes 1 BCE
	// (cbcl-cast-gYear-002/003, cbcl-cast-gYearMonth-003 want FORG0001 under
	// 1.0; cbcl-cast-gYear-003a's XSD-1.1 sibling
	// accepts the identical "-0000" as equal to gYear('0000'), which the
	// shared, version-agnostic CastTo below already computes correctly).
	if (target == XSgYear || target == XSgYearMonth) && ctx != nil && ctx.XSDVersion == "1.0" {
		if a, ok := it.(*Atomic); ok {
			lex := xmltree.TrimSpace(a.Lexical())
			var yr string
			if target == XSgYear {
				if m := reGYear().FindStringSubmatch(lex); m != nil {
					yr = m[1]
				}
			} else if m := reGYearMo().FindStringSubmatch(lex); m != nil {
				yr = m[1]
			}
			if yr != "" && strings.Trim(yr, "-0") == "" {
				return nil, fmt.Errorf("err:FORG0001: %q is not a valid %s literal under XSD 1.0 ('0000' is prohibited)", a.Lexical(), target)
			}
		}
	}
	r, err := CastTo(it, target)
	if err != nil {
		return nil, err
	}
	if target == XSanyURI && !anyURIWellFormed(r.Lexical()) {
		return nil, fmt.Errorf("err:FORG0001: %q is not a valid xs:anyURI", r.Lexical())
	}
	return r, nil
}

func evalArrow(n *ArrowExpr, ctx *Context) (Object, error) {
	cur, err := evalExpr(n.Base, ctx)
	if err != nil {
		return nil, err
	}
	for _, step := range n.Steps {
		args := make([]Object, 0, len(step.Args)+1)
		args = append(args, cur)
		isHole := []bool{false}
		holes := 0
		for _, a := range step.Args {
			if _, ok := a.(*Placeholder); ok {
				args = append(args, nil)
				isHole = append(isHole, true)
				holes++
				continue
			}
			av, err := evalExpr(a, ctx)
			if err != nil {
				return nil, err
			}
			args = append(args, av)
			isHole = append(isHole, false)
		}
		var call func(filled []Object) (Object, error)
		var fn *Function // (for its signature)
		if step.Name != "" {
			pre, name := step.Pre, step.Name
			cc := ctx
			if holes > 0 { // a partial application (kept: ctx.capture below)
				cc = ctx.forItem(name)
				fn = calledFunc(pre, name, len(args), ctx)
			}
			call = func(filled []Object) (Object, error) { return dispatchFunc(pre, name, filled, cc) }
		} else {
			spec, err := evalExpr(step.Spec, ctx)
			if err != nil {
				return nil, err
			}
			fi := firstItem(spec)
			fn, _ = fi.(*Function)
			call = func(filled []Object) (Object, error) { return callItemAsFunction(fi, filled) }
		}
		if holes == 0 {
			if cur, err = call(args); err != nil {
				return nil, err
			}
			continue
		}
		// An arrow step with '?' arguments is a partial application whose
		// first bound argument is the arrow operand: "$" => concat(?) is
		// concat("$", ?) (ArrowPostfix-108).
		ctx.capture() // call may keep ctx (its focus)
		if cur, err = partialFunc(fn, args, isHole, holes, ctx, call); err != nil {
			return nil, err
		}
	}
	return cur, nil
}

func evalSimpleMap(n *SimpleMapExpr, ctx *Context) (Object, error) {
	cur, err := evalExpr(n.Steps[0], ctx)
	if err != nil {
		return nil, err
	}
	return evalSimpleMapOver(n, cur, ctx)
}

// mapFocus makes the scratch context sub the one item it, at pos of size, is
// mapped with; fresh for the first item, or after sub was captured.
func (sub *Context) mapFocus(ctx *Context, it Item, pos, size int, fresh bool) {
	if fresh {
		sub.derive(ctx)
		sub.Pos, sub.Size, sub.CtxItem = pos, size, it
	} else {
		sub.reuseFrom(ctx)
		sub.CtxItem, sub.Pos = it, pos
	}
	if nd, ok := it.(*xmltree.Node); ok {
		sub.Node = nd
	}
}

// evalSimpleMapOver is evalSimpleMap with the value of the first step.
func evalSimpleMapOver(n *SimpleMapExpr, cur Object, ctx *Context) (Object, error) {
	var m *callMemo
	if ns, isNodes := cur.(NodeSet); isNodes && len(ns) >= callMemoMin {
		if v, ok := n.ofRun(ns, ctx); ok {
			return v, nil
		}
	}
	if longID(cur).at != nil && remembers(ctx) {
		if d := n.depsOf(ctx, nil, nil, n.Steps); d.closed {
			var v Object
			var done bool
			if v, m, done = loopMemo(n, d, cur, ctx); done {
				return v, nil
			}
		}
	}
	for _, step := range n.Steps[1:] {
		in, n := cur, itemCount(cur)
		var out []Item
		if n > 1 {
			out = make([]Item, 0, min(n, 16)) // as evalForOver's
		}
		var only Object // the value of the one item there is
		// One scratch context per step, overwritten per item and replaced
		// only once an evaluation captured it (as in applyPredicateOrdered).
		sub := scratchCtx(ctx)
		fresh := true
		for i := 0; i < n; i++ {
			it := itemAt(in, i)
			if err := ctx.poll(); err != nil {
				return nil, err
			}
			if sub.captured {
				sub, fresh = scratchCtx(ctx), true
			}
			sub.mapFocus(ctx, it, i+1, n, fresh)
			fresh = false
			r, err := evalExpr(step, sub)
			if err != nil {
				return nil, err
			}
			if n == 1 {
				only = r
			} else {
				out = appendItems(out, r)
			}
		}
		ctx.ArgStack.giveCtx(sub)
		if a, ok := only.(*Atomic); ok {
			cur = a
		} else if ns, ok := only.(NodeSet); ok && len(ns) > 0 && !carrierIn(ns) {
			cur = only // as FromItems would make it again
		} else if n == 1 {
			cur = FromItems(appendItems(nil, only))
		} else {
			cur = FromItems(out)
		}
	}
	if m != nil {
		ctx.ArgStack.keep(m, cur)
	}
	return cur, nil
}

func qn(prefix, local string) string {
	if prefix == "" {
		return local
	}
	return prefix + ":" + local
}

// pathStepResult applies the XPath rule for the result of a path expression
// (XPath 3.1 §3.3): every item must be a node or every item must be a
// non-node (XPTY0018 otherwise — expression-0932/0933), and a node result is
// returned in document order with duplicates removed (expression-0907: a
// parenthesized last step may deliver its nodes in any order).
func pathStepResult(items []Item) (Object, error) {
	nodes, others := 0, 0
	for _, it := range items {
		if _, ok := it.(*xmltree.Node); ok {
			nodes++
		} else {
			others++
		}
	}
	if nodes > 0 && others > 0 {
		return nil, fmt.Errorf("err:XPTY0018: the result of the last step of a path expression mixes nodes and atomic values")
	}
	if nodes == 0 {
		return FromItems(items), nil
	}
	ns := make(NodeSet, 0, len(items))
	for _, it := range items {
		ns = append(ns, it.(*xmltree.Node))
	}
	return ns.normalize(), nil
}

// evalSequence evaluates (a, b, …).
func evalSequence(n *SequenceExpr, ctx *Context) (Object, error) {
	if ctx != nil && ctx.ArgStack != nil && ctx.ArgStack.grow.seq == n {
		g := ctx.ArgStack.grow
		ctx.ArgStack.grow = growAs{}
		if v, ok, err := evalGrown(n, g, ctx); ok {
			return v, err
		}
	}
	// The nodes in front are gathered as nodes: a sequence of paths is one
	// node set, and each path's own set is only read (evalPart).
	var nodes NodeSet
	i := 0
	for ; i < len(n.Items); i++ {
		p, isPath := n.Items[i].(*PathExpr)
		if !isPath {
			break
		}
		ns, v, err := evalPart(p, ctx)
		if err != nil {
			return nil, err
		}
		if v != nil || len(ns) >= growMin || carrierIn(ns) {
			if v == nil {
				v = ns
			}
			return evalSequenceFrom(n, i, nodes, v, ctx)
		}
		if nodes == nil && len(ns) > 0 {
			nodes = make(NodeSet, 0, len(ns)+len(n.Items)-i-1)
		}
		nodes = append(nodes, ns...)
	}
	if i == len(n.Items) {
		if len(nodes) == 0 {
			return emptySeq, nil
		}
		return nodes, nil
	}
	v, err := evalExpr(n.Items[i], ctx)
	if err != nil {
		return nil, err
	}
	return evalSequenceFrom(n, i, nodes, v, ctx)
}

// evalStepsInto builds the nodes of a sequence of plain steps (@sku, @qty) in
// buf's array. It says no for any other sequence, for a node that stands for
// another item and for an error, which evalSequence then meets again.
func evalStepsInto(n *SequenceExpr, ctx *Context, buf NodeSet) (NodeSet, bool) {
	ns := buf[:0]
	for _, e := range n.Items {
		st := unionStep(e)
		if st == nil {
			return nil, false
		}
		part, ok, err := evalStepScratch(st, ctx, ctx.ArgStack.nodes)
		if !ok || err != nil || carrierIn(part) {
			return nil, false
		}
		keepScratch(ctx, part)
		ns = append(ns, part...)
	}
	return ns, true
}

// evalPart evaluates a path that is part of a sequence, whose nodes are read
// before the next evaluation: in the scratch array where it can be. A set of
// growMin nodes or more is the path's own, for joinSequence to remember.
func evalPart(p *PathExpr, ctx *Context) (NodeSet, Object, error) {
	if ctx != nil && ctx.ArgStack != nil {
		if st := unionStep(p); st != nil {
			if ns, ok, err := evalStepScratch(st, ctx, ctx.ArgStack.nodes); ok {
				if err != nil {
					return nil, nil, err
				}
				keepScratch(ctx, ns)
				if len(ns) >= growMin {
					ns = detachNodes(ns)
				}
				return ns, nil, nil
			}
		}
	}
	return evalPathCounted(p, ctx)
}

// carrierIn reports whether a node of ns stands for another item.
func carrierIn(ns NodeSet) bool {
	for _, n := range ns {
		if n == nil || n.RealItem() != nil {
			return true
		}
	}
	return false
}

// evalSequenceFrom is evalSequence from part i, whose value is v, after the
// nodes front.
func evalSequenceFrom(n *SequenceExpr, i int, front NodeSet, v Object, ctx *Context) (Object, error) {
	var stack *ArgStack
	if ctx != nil {
		stack = ctx.ArgStack
	}
	items := stack.takeItems()
	if items == nil {
		items = make([]Item, 0, len(front)+len(n.Items)-i)
	}
	for _, nd := range front {
		items = append(items, nd)
	}
	for {
		switch x := v.(type) {
		case nil:
		case Sequence:
			if len(x) >= growMin {
				return evalLongSequence(n, i, stack.keepItems(items), v, ctx)
			}
			items = append(items, x...)
		case NodeSet:
			if len(x) >= growMin {
				return evalLongSequence(n, i, stack.keepItems(items), v, ctx)
			}
			items = appendItems(items, v)
		default:
			items = append(items, v)
		}
		if i++; i == len(n.Items) {
			return stack.itemsValue(items), nil
		}
		var err error
		if v, err = evalExpr(n.Items[i], ctx); err != nil {
			return nil, err
		}
	}
}

// itemsValue is FromItems of the items gathered in b, an array takeItems lent or one grown
// from it, which is free again.
func (s *ArgStack) itemsValue(b []Item) Object {
	if s == nil || len(b) == 0 {
		s.dropItems(b)
		return FromItems(b)
	}
	var v Object
	if len(b) == 1 {
		v = singleItem(b[0])
	} else if ns := nodesOf(b); ns != nil {
		v = ns
	} else {
		return Sequence(s.keepItems(b))
	}
	s.dropItems(b)
	return v
}

// nodesOf is items as a node set, nil if one of them is no node.
func nodesOf(items []Item) NodeSet {
	for _, it := range items {
		if _, ok := it.(*xmltree.Node); !ok {
			return nil
		}
	}
	ns := make(NodeSet, len(items))
	for i, it := range items {
		ns[i] = it.(*xmltree.Node)
	}
	return ns
}

// evalLongSequence goes on with evalSequence from part i, whose value long
// is a long one, after the items in front: what is joined to it need not be
// a copy of it (joinSequence).
func evalLongSequence(n *SequenceExpr, i int, front []Item, long Object, ctx *Context) (Object, error) {
	var items []Item // what follows long
	total := len(front) + itemCount(long)
	for _, it := range n.Items[i+1:] {
		v, err := evalExpr(it, ctx)
		if err != nil {
			return nil, err
		}
		total += itemCount(v)
		checkJoined(total)
		if itemCount(v) > itemCount(long) {
			front = append(appendItems(front, long), items...)
			long, items = v, nil
			continue
		}
		items = appendItems(items, v)
	}
	if ctx != nil && ctx.ArgStack != nil {
		if v, ok := ctx.ArgStack.joinSequence(front, long, items); ok {
			return v, nil
		}
	}
	return FromItems(append(appendItems(front, long), items...)), nil
}

// evalStringConcat evaluates a || b || ….
func evalStringConcat(n *StringConcatExpr, ctx *Context) (Object, error) {
	return evalStringConcatInto(n, ctx, nil)
}

// evalStringConcatInto is evalStringConcat, whose string goes into slot, if there
// is one and the string is short (strResult).
func evalStringConcatInto(n *StringConcatExpr, ctx *Context, slot *Atomic) (Object, error) {
	// The parts' strings are kept and joined once: they are substrings of
	// the document or literals nearly always.
	var room [8]string
	strs := room[:0]
	size := 0
	for _, part := range n.Parts {
		str, err := concatPart(part, ctx)
		if err != nil {
			return nil, err
		}
		if str != "" || len(strs) == 0 {
			strs = append(strs, str)
			size += len(str)
		}
	}
	first := strs[0]
	if len(strs) == 1 {
		return NewString(first), nil
	}
	if len(first) >= growMinStr {
		strs, size = strs[1:], size-len(first)
		rest := strs[0]
		if len(strs) > 1 {
			rest = concatStrings(strs, size)
		}
		if ctx != nil {
			return NewString(ctx.ArgStack.appendString(first, rest)), nil
		}
		return NewString(first + rest), nil
	}
	s := concatStrings(strs, size)
	if slot != nil && size < textSlotMax {
		slot.s = s
		return slot, nil
	}
	return NewString(s), nil
}

func concatStrings(strs []string, size int) string {
	checkString(size)
	var b strings.Builder
	b.Grow(size)
	for _, s := range strs {
		b.WriteString(s)
	}
	return b.String()
}

// evalOperand evaluates e for a reader that is done with the value before
// anything else is evaluated: a path's set may then be the scratch array's,
// and "." is the one node of it.
func evalOperand(e Expr, ctx *Context) (o operand, err error) {
	if ctx == nil || ctx.ArgStack == nil {
		o.v, err = evalExpr(e, ctx)
		return o, err
	}
	switch p := e.(type) {
	case *PathExpr:
		if st := unionStep(p); st != nil {
			var ok bool
			if o.nodes, ok, err = evalStepScratch(st, ctx, ctx.ArgStack.nodes); ok {
				if err == nil {
					keepScratch(ctx, o.nodes)
				}
				o.isNodes, o.scratch = true, true
				return o, err
			}
		} else if scratchPath(p) != nil {
			o.nodes, o.v, o.scratch, err = evalPathCountedInto(p, ctx, &ctx.ArgStack.nodes, 0)
			o.isNodes = o.v == nil
			return o, err
		}
		o.nodes, o.v, err = evalPathCounted(p, ctx)
		o.isNodes = o.v == nil
		return o, err
	case *ContextItemExpr:
		if o.nodes = selfScratch(ctx); o.nodes != nil {
			o.isNodes, o.scratch = true, true
			return o, nil
		}
	}
	o.v, err = evalExpr(e, ctx)
	return o, err
}

// selfScratch is "." in the scratch array when the context item is a node,
// else nil.
func selfScratch(ctx *Context) NodeSet {
	nd := ctx.Node
	if ctx.CtxItem != nil {
		nd, _ = ctx.CtxItem.(*xmltree.Node)
	} else if nd != nil && nd.SynthCtx() {
		return nil
	}
	if nd == nil {
		return nil
	}
	ns := append(ctx.ArgStack.nodes[:0], nd)
	keepScratch(ctx, ns)
	return ns
}

// concatPart is one operand of ||: xs:anyAtomicType?, so atomization rejects
// a function item (op-concat-18, FOTY0013) and more than one item is
// XPTY0004.
func concatPart(part Expr, ctx *Context) (string, error) {
	var v Object
	if lit, ok := part.(*LiteralExpr); ok {
		if s, ok := lit.Val.(string); ok {
			return s, nil
		}
		v = lit.Val
	} else {
		o, err := evalOperand(part, ctx)
		if err != nil {
			return "", err
		}
		if o.isNodes {
			if len(o.nodes) == 1 && plainNode(o.nodes[0]) {
				return o.nodes[0].StringValue(), nil
			}
			v = o.nodes // (read below, before anything else is evaluated)
		} else {
			v = o.v
		}
	}
	it, n, err := atomizeOperand(v)
	switch {
	case err != nil:
		return "", err
	case n > 1:
		return "", fmt.Errorf("err:XPTY0004: '||' operand is a sequence of %d items", n)
	case n == 0:
		return "", nil
	}
	return itemString(it), nil
}

const nsXMLNS = "http://www.w3.org/2000/xmlns/"

// checkStepNames reports a step of path n whose name test cannot be resolved.
func checkStepNames(n *PathExpr, ctx *Context) error {
	for _, step := range n.Steps {
		p := step.Test.Prefix
		if step.Test.Braced && step.Test.URI == nsXMLNS {
			// The xmlns namespace can never be the namespace of a name test
			// (eqname-910: XQST0070).
			return fmt.Errorf("err:XQST0070: the xmlns namespace URI cannot be used in a name")
		}
		if p == "" || step.Test.URI != "" {
			continue
		}
		if p == "xmlns" {
			return fmt.Errorf("err:XPST0081: xmlns is not a valid namespace prefix")
		}
		if _, err := resolvePrefix(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

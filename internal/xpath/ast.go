package xpath

import (
	"sync/atomic"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// Expr is a parsed XPath expression node.
type Expr interface{ expr() }

// LiteralExpr is a string or number literal (Val is string or float64).
type LiteralExpr struct {
	Val  Object
	atom atomic.Pointer[Atomic] // of a string: see stringAtom
}

// VarRef is a variable reference $name (Prefix optional).
type VarRef struct {
	Prefix string
	Local  string
}

// FuncCall is a function invocation. Name keeps the (possibly prefixed) QName.
type FuncCall struct {
	Prefix string
	Local  string
	Args   []Expr
	// Holes counts the Placeholder arguments (a partial application), so
	// evalFunc need not look for one on every call. Set by newFuncCall; a
	// FuncCall is only ever built through it.
	Holes int
	// sig remembers the catalogued fn: signature of a call written with no
	// prefix or the fn prefix (fnSig), once looked up; noFnSig when there is
	// none. The catalogue never changes, so the answer is the same for every
	// evaluation of the node. plan is what evalFunc can do for the call
	// without boxing an argument (fnPlan), decided once from sig and the
	// argument expressions.
	sig  atomic.Pointer[builtinSig]
	plan atomic.Uint32
	form atomic.Pointer[sigForm] // the signature of the call's arity, with planFuseArgs
	// scratch, decided with plan: bit i is set when fused argument i is a
	// one-step path evalStepScratch builds in the ArgStack's scratch array.
	scratch atomic.Uint32
	// pass, decided with plan: bit i is set when argument i is a literal
	// whose value satisfies its parameter (argSpec.fast, or a parameter
	// with nothing to check) — the same value on every evaluation, so the
	// test need not be repeated (sigForm.argsPass).
	pass atomic.Uint32
	loop atomic.Uint32          // loopForm of contains, starts-with and ends-with
	tail bool                   // see MarkTailCalls
	made atomic.Pointer[Atomic] // the value of xs:T('literal') (planMade)
}

// newFuncCall builds a function call node over its arguments, counting the
// placeholders among them (Holes).
func newFuncCall(prefix, local string, args []Expr) *FuncCall {
	return initFuncCall(new(FuncCall), prefix, local, args)
}

func initFuncCall(n *FuncCall, prefix, local string, args []Expr) *FuncCall {
	n.Prefix, n.Local, n.Args = prefix, local, args
	for _, a := range args {
		if _, ok := a.(*Placeholder); ok {
			n.Holes++
		}
	}
	if i, ok := actionArgs[local]; ok && i < len(args) && n.Holes == 0 {
		if f, ok := args[i].(*InlineFunc); ok {
			f.action, f.actionPrefix = true, prefix
		}
	}
	return n
}

// actionArgs gives, for each built-in that calls a function item during its
// own call only and never hands it on, which argument that is. The map: and
// array: functions of these names take it in the same place.
var actionArgs = map[string]int{
	"for-each": 1, "filter": 1, "fold-left": 2, "fold-right": 2, "for-each-pair": 2, "sort": 2,
}

// BinaryExpr is an infix operation: and, or, =, !=, <, <=, >, >=, +, -, *, div, mod.
type BinaryExpr struct {
	Op    string
	arith bool // arithOp(Op), set by the parser (numexpr.go)
	lean  bool // spares(), too
	L, R  Expr
}

// UnaryExpr is arithmetic negation, or (Plus) a unary plus — which does not
// change the value but still requires a numeric operand.
type UnaryExpr struct {
	X    Expr
	Plus bool
}

// UnionExpr is a node-set union (|).
type UnionExpr struct{ L, R Expr }

// PathExpr is a location path, optionally rooted at a primary filter expression.
type PathExpr struct {
	// Start is nil for a pure location path. When set, the path is a filter
	// expression (primary + predicates) followed by relative steps.
	Start    Expr
	Absolute bool // leading '/'
	Steps    []*Step
	// predPattern marks the synthetic self::node() path ParsePattern builds
	// for an XSLT PredicatePattern ("." followed by one or more predicates).
	// It exists only so the XSLT default-priority table can give that pattern
	// its own value; it is never set by ordinary expression parsing.
	predPattern bool
	// dotPattern marks the same synthetic path built for a bare "." pattern
	// (a PredicatePattern with an empty predicate list), whose default
	// priority is -1 (XSLT 3.0 §6.5). Never set by expression parsing.
	dotPattern bool
	memo       memoSlot
}

// FilterExpr is a primary expression with trailing predicates.
type FilterExpr struct {
	Primary Expr
	Preds   []Expr
	look    atomic.Pointer[lookupPlan] // decided on first use (lookupFilter)
	prim    atomic.Uint32              // likewise (primaryMemo)
}

// testKind classifies a node test.
type testKind uint8

const (
	testName          testKind = iota // element/attribute name test (possibly wildcard)
	testNode                          // node()
	testText                          // text()
	testComment                       // comment()
	testPI                            // processing-instruction('target'?)
	testElement                       // element() / element(name) / element(name,type)
	testAttribute                     // attribute() / attribute(name) / attribute(name,type)
	testDocument                      // document-node() / document-node(element(...))
	testNamespace                     // namespace-node()
	testSchemaElement                 // schema-element(name)  (never matches: no schema)
	testSchemaAttr                    // schema-attribute(name) (never matches: no schema)
)

// NodeTest is the node test of a step (and the node ItemType of a SequenceType).
type NodeTest struct {
	Kind    testKind
	AnyName bool // '*' (wildcard, incl. prefix:* / *:local when combined with Prefix/Local)
	WildNS  bool // '*:local' (any namespace, specific local)
	Braced  bool // the name was written as Q{uri}local: URI is authoritative even when ""
	// TypedElem marks a plain element NAME test that xsl:mode/@typed=
	// "strict"/"lax" has additionally bound to a global element declaration
	// (see Pattern.TypedModeRewrite): the test then matches like
	// schema-element(N) — substitution group included, SchemaType derivation
	// required — while keeping the default priority and streamability
	// classification of the name test it was written as.
	TypedElem bool
	// Nillable records the optional "?" of element(N, T?): the test then also
	// matches a NILLED element, which element(N, T) does not (XPath 3.1
	// §2.5.5.3 clause 3). It is meaningless without a TypeName, exactly as the
	// grammar has it.
	Nillable bool

	Prefix   string    // namespace prefix (unresolved); "" if none
	URI      string    // explicit namespace URI (from Q{uri}local); "" if none
	Local    string    // local name for a name test
	PITarget string    // optional literal target for processing-instruction()
	Inner    *NodeTest // nested element test for document-node(element(...))
	TypeName string    // optional element/attribute type name
	// SchemaType is TypeName RESOLVED against an imported schema — the
	// declared type of a schema-element()/schema-attribute() test, or the
	// named type of element(N,T)/attribute(N,T) when T is a user-defined
	// component rather than a built-in. It is filled in at PARSE time by the
	// host-supplied SchemaNameLookup (see schema_names.go) and is nil for
	// every ordinary, schema-unaware parse, so matching falls back to the
	// built-in-only reading exactly as before.
	SchemaType *xmltree.SchemaTypeName
}

// Step is one location step: axis + node test + predicates.
type Step struct {
	Axis string // child, descendant, parent, self, attribute, ...
	// AxisExplicit records that the axis was WRITTEN ("child::", "@",
	// "attribute::", ...) rather than defaulted. XSLT pattern semantics
	// (§5.5.3) distinguish the two: a document-node() test with no explicit
	// axis is evaluated on the self axis, while "child::document-node()"
	// keeps the child axis and therefore matches nothing.
	AxisExplicit bool
	pnTests      plainNameTests // see pnDNS
	Test         NodeTest
	Preds        []Expr
	// Postfix is a non-axis step: a PostfixExpr (e.g. a function call like
	// xs:decimal(.) or $f(.)) used as a relative-path step. When set, Axis/Test
	// are unused and the expression is evaluated with each context node as focus.
	Postfix Expr
	// Fuse is set only on the descendant-or-self::node() step the parser
	// expands "//" into, and only when the child:: step right after it can
	// be folded into one equivalent descendant:: step (see fuseSlashSlash for
	// the exact conditions). evalPath then walks the subtree once, testing
	// each node as it goes, instead of first materializing EVERY node of the
	// subtree as a NodeSet just to apply the child step to each of them. Only
	// expression evaluation reads it; pattern matching, streamability and
	// static analysis keep seeing the two literal steps.
	Fuse *Step
	// pnDNS and pnTests say what the plain name test decided for this step is under
	// the default element namespace pnDNS (stepPlainName): for an unprefixed
	// test the decision is a function of the test, the axis and that
	// namespace alone, and was made again on every evaluation of the step.
	// pnState publishes them (0 empty, 1 filled, 2 being filled by the
	// evaluation that claimed it); a step evaluated under another default
	// namespace decides afresh, without caching.
	pnDNS   string
	pnState atomic.Uint32
	// predUse remembers what the predicates read of their position when the
	// step is a pattern's (predPosUse); 0 until asked.
	predUse atomic.Uint32
}

// SequenceExpr is a comma-separated sequence constructor: (a, b, c).
type SequenceExpr struct {
	Items []Expr
	// literals says that it is a list of string and number literals, ('a', 'b', 'c'),
	// whose value is made once (literalList).
	literals bool
	fixed    atomic.Pointer[Object]
}

func allLiterals(items []Expr) bool {
	for _, e := range items {
		l, ok := e.(*LiteralExpr)
		if !ok {
			return false
		}
		switch l.Val.(type) {
		case string, *Atomic:
		default:
			return false
		}
	}
	return true
}

// literalList is the value of a list of literals, made when it is first asked for:
// shared by all runs and, like every sequence, never written to. Its strings are atoms.
func (n *SequenceExpr) literalList() Object {
	if v := n.fixed.Load(); v != nil {
		return *v
	}
	seq := make(Sequence, len(n.Items))
	for i, e := range n.Items {
		seq[i] = e.(*LiteralExpr).stringAtom()
	}
	var v Object = seq
	n.fixed.Store(&v)
	return v
}

// RangeExpr is the integer range operator: from to to.
type RangeExpr struct {
	From, To Expr
	fixed    Object // the value of a short range between two literals (fixedRange)
}

// VarBind binds a variable to a sequence (for/let/quantified clauses).
type VarBind struct {
	Prefix string
	Local  string
	Seq    Expr
}

// ForExpr is "for $v in seq[, ...] return body".
type ForExpr struct {
	loopSlot
	quantForm
	Binds []VarBind
	Body  Expr
}

// LetExpr is "let $v := seq[, ...] return body" (XPath 3.0).
type LetExpr struct {
	Binds []VarBind
	Body  Expr
}

// QuantExpr is "some|every $v in seq[, ...] satisfies test".
type QuantExpr struct {
	loopSlot
	quantForm
	Every     bool
	Binds     []VarBind
	Satisfies Expr
}

// IfExpr is "if (cond) then a else b".
type IfExpr struct{ Cond, Then, Else Expr }

// MapExpr is a map constructor: map { k : v, ... }.
type MapExpr struct {
	Keys []Expr
	Vals []Expr
}

// ArrayExpr is a square ([a,b]) or curly (array{seq}) array constructor.
type ArrayExpr struct {
	Items []Expr
	Curly bool // array { expr } flattens the sequence into members
}

// InlineFunc is an inline function expression: function($x) { body }.
type InlineFunc struct {
	quantForm             // (filterForm)
	Params     []VarBind  // only Prefix/Local used
	ParamTypes []*SeqType // declared param types (nil element = untyped)
	RetType    *SeqType   // declared "as" return type (nil = none)
	Body       Expr
	// action: the expression is written as the function argument of one of
	// actionArgs, called as actionPrefix says (isAction).
	action       bool
	nesting      int32 // of the body (parser.nesting)
	actionPrefix string
}

// isAction reports whether the function item lives no longer than the call of
// the built-in it is an argument of: then it need not capture ctx, which stays
// as it is during that call.
func (n *InlineFunc) isAction(ctx *Context) bool {
	if !n.action || ctx.ArgStack == nil {
		return false
	}
	switch n.actionPrefix {
	case "":
		return true
	case "fn", "map", "array":
		want, _ := nsForKnownPrefix(n.actionPrefix)
		if ctx.NS != nil {
			if uri, ok := ctx.NS.ResolveNS(n.actionPrefix); ok {
				return uri == want
			}
		}
		return true
	}
	return false
}

// LookupExpr is the postfix lookup operator: base?key (maps/arrays).
type LookupExpr struct {
	Base Expr
	Key  Expr // nil when Wildcard
	Wild bool // base?*
}

// DynCall is a dynamic function call: base(args) where base is a function item.
type DynCall struct {
	Base Expr
	Args []Expr
}

// ContextItemExpr is the context-item expression ".".
type ContextItemExpr struct{}

// compKind classifies a comparison.
type compKind int

const (
	compGeneral compKind = iota // = != < <= > >=
	compValue                   // eq ne lt le gt ge
	compNode                    // is << >>
)

// CompareExpr is a (non-chaining) comparison.
type CompareExpr struct {
	Kind compKind
	Op   string
	L, R Expr
	loopForm
	eqSlot // index cache for "x = $long" (compare_index.go)
	// genID: both operands are fn:generate-id calls and Op tests equality,
	// decided by the parser (generateIDComparison).
	genID bool
	// numbers: ofNumbers, decided by the parser, too.
	numbers bool
}

// StringConcatExpr is the || operator over two-or-more operands.
type StringConcatExpr struct{ Parts []Expr }

// IntersectExceptExpr is the intersect/except node-set operator.
type IntersectExceptExpr struct {
	Op   string // "intersect" | "except"
	L, R Expr
}

// InstanceOfExpr is "x instance of SeqType".
type InstanceOfExpr struct {
	X    Expr
	Type *SeqType
}

// TreatExpr is "x treat as SeqType".
type TreatExpr struct {
	X    Expr
	Type *SeqType
}

// CastExpr is "x cast as T" or "x castable as T" (Castable distinguishes).
type CastExpr struct {
	X        Expr
	Type     *SeqType // a SingleType (atomic + optional '?')
	Castable bool
}

// ArrowStep is one "=> spec(args)" in an arrow expression.
type ArrowStep struct {
	Spec Expr   // function specifier: EQName(FuncCall w/ no args carrier)|VarRef|Parenthesized
	Name string // set when Spec is an EQName function name
	Pre  string // prefix for the EQName
	Args []Expr
}

// ArrowExpr is "base => f(args) => g(args) ..." with more steps than maxArrowCalls.
type ArrowExpr struct {
	Base  Expr
	Steps []ArrowStep
}

// SimpleMapExpr is "e1 ! e2 ! ...".
type SimpleMapExpr struct {
	loopSlot
	each  atomic.Pointer[Step] // the second of two steps, for runValues; noStep: not one of its kind
	Steps []Expr
}

// NamedFuncRef is "EQName#arity".
type NamedFuncRef struct {
	Prefix string
	Local  string
	URI    string // set when written as the EQName braced form Q{uri}local
	Arity  int
}

// Placeholder is an argument placeholder "?" (partial application).
type Placeholder struct{}

func (*ContextItemExpr) expr()     {}
func (*CompareExpr) expr()         {}
func (*StringConcatExpr) expr()    {}
func (*IntersectExceptExpr) expr() {}
func (*InstanceOfExpr) expr()      {}
func (*TreatExpr) expr()           {}
func (*CastExpr) expr()            {}
func (*ArrowExpr) expr()           {}
func (*SimpleMapExpr) expr()       {}
func (*NamedFuncRef) expr()        {}
func (*Placeholder) expr()         {}

func (*SequenceExpr) expr() {}
func (*RangeExpr) expr()    {}
func (*ForExpr) expr()      {}
func (*LetExpr) expr()      {}
func (*QuantExpr) expr()    {}
func (*IfExpr) expr()       {}
func (*MapExpr) expr()      {}
func (*ArrayExpr) expr()    {}
func (*InlineFunc) expr()   {}
func (*LookupExpr) expr()   {}
func (*DynCall) expr()      {}

func (*LiteralExpr) expr() {}
func (*VarRef) expr()      {}
func (*FuncCall) expr()    {}
func (*BinaryExpr) expr()  {}
func (*UnaryExpr) expr()   {}
func (*UnionExpr) expr()   {}
func (*PathExpr) expr()    {}
func (*FilterExpr) expr()  {}

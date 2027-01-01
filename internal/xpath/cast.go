package xpath

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// itemAtomType returns the atomic type of an item, applying the implied types
// of bare Go scalars (string->xs:string, float64->xs:double, bool->xs:boolean).
func itemAtomType(it Item) (AtomType, bool) {
	switch v := it.(type) {
	case *Atomic:
		return v.T, true
	case string:
		return XSstring, true
	case float64:
		return XSdouble, true
	case bool:
		return XSboolean, true
	}
	return 0, false
}

// ItemAtomTypeTag returns the atomic type tag of an atomic item (an *Atomic,
// or a bare Go string/float64/bool) as an int32 suitable for
// xmltree.Node.TypeAnno. A host that must model a non-node sequence ITEM as a
// synthetic node — the context item of an xsl:for-each/filter/analyze-string
// iteration over an atomic sequence — stamps this so atomization later
// recovers the item's exact original type instead of degrading it to
// xs:untypedAtomic (position-0102: "." over an xs:integer item must stay
// xs:integer through arithmetic, not promote to xs:double as untypedAtomic
// would). ok is false for a non-atomic item (a node, map, array, or
// function), which the caller should leave unstamped.
func ItemAtomTypeTag(it Item) (int32, bool) {
	t, ok := itemAtomType(it)
	return int32(t), ok
}

// AtomicFromItem coerces a bare scalar, node, or *Atomic item to an *Atomic
// (exported wrapper around toAtomic, for hosts — e.g. the XSLT engine's
// xsl:merge cross-source key comparability check, XTTE2230 — that need this
// outside the fn:-call path).
func AtomicFromItem(it Item) (*Atomic, error) { return toAtomic(it) }

// toAtomic coerces a bare scalar or *Atomic item to an *Atomic. Nodes are
// atomized to xs:untypedAtomic; non-atomizable items return an error.
func toAtomic(it Item) (*Atomic, error) {
	switch v := it.(type) {
	case *Atomic:
		return v, nil
	case string:
		return NewString(v), nil
	case float64:
		return NewDouble(v), nil
	case bool:
		return NewBool(v), nil
	case *xmltree.Node:
		// A comment, namespace or processing-instruction node's typed-value is
		// always xs:string (XDM 3.1 5.13/6.5.4), regardless of schema
		// validation — unlike every other node kind, it never carries
		// xs:untypedAtomic (accessor-021/022/026: data() on comment()/
		// processing-instruction()/namespace::* must be an xs:string, not
		// xs:untypedAtomic).
		if v.Kind == xmltree.KindComment || v.Kind == xmltree.KindPI || v.Kind == xmltree.KindNamespace {
			return NewString(v.StringValue()), nil
		}
		// A QName- or NOTATION-annotated node needs its own prefix resolution
		// — CastTo has no namespace context (assert024: @name eq
		// xsd:QName('xsd:element')).
		//
		// xs:NOTATION shares xs:QName's value space (XSD 1.0 Part 2 §3.2.19:
		// expanded names) and must take this branch for a second reason: it is
		// an ABSTRACT type, so CastTo refuses it outright (XPST0080) and
		// nodeTypedValue would read that refusal as "not annotated after all"
		// and hand back xs:untypedAtomic. That rule is about `cast as`, not
		// about the typed value of a node the PSVI already annotated
		// (notation-0103/0201/0202/0501/0502), and building the value here
		// leaves the cast path untouched.
		if at, ok := nodeAnnotationType(v); ok && (at == XSqname || at == XSnotation) {
			if qa, ok := qnameOfNode(v, xmltree.TrimSpace(v.StringValue()), at); ok {
				// The node's USER-DEFINED type identity is carried across just
				// as the general path below does it: a NOTATION is only ever
				// usable through a named restriction of xs:NOTATION (XSD 1.0
				// Part 2 §3.2.19), so `data(@a) instance of my:nota` — exactly
				// what notation-0101/0102 ask — can only be answered from the
				// annotation's own name, never from the primitive.
				return qa.withSchemaType(v.SchemaType()), nil
			}
		}
		// A type-annotated node (XSD assertion trees, schema validation)
		// atomizes to its typed value — see nodeTypedValue (typeanno.go) —
		// which KEEPS the node's user-defined type identity: `data($e)
		// instance of my:hatsize` is the whole point of having validated it,
		// and the built-in primitive alone cannot answer that.
		if a, ok := nodeTypedValue(v); ok {
			return a.withSchemaType(nodeValueTypeName(v)), nil
		}
		return NewUntyped(v.StringValue()), nil
	}
	return nil, fmt.Errorf("item of type %T is not atomizable", it)
}

// qnameOfNode is the value of type at (xs:QName or xs:NOTATION) that s is within the
// namespaces of n; false for a prefix that is not bound there. The prefix is kept: it is
// what the lexical form of the value is built from (notation-0303 asserts the written
// prefixes).
func qnameOfNode(n *xmltree.Node, s string, at AtomType) (*Atomic, bool) {
	pre, local := "", s
	if i := strings.IndexByte(s, ':'); i >= 0 {
		pre, local = s[:i], s[i+1:]
	}
	uri, ok := n.LookupPrefix(pre)
	if !ok && pre != "" {
		return nil, false
	}
	return newAtomRest(at, atomRest{qn: xmltree.Name{Space: uri, Local: local, Prefix: pre}}), true
}

// Atomize implements fn:data: it converts a value to a sequence of atomic
// items. Nodes yield xs:untypedAtomic; arrays atomize their members; maps and
// functions raise a type error.
func Atomize(o Object) ([]Item, error) {
	// The common shapes are taken without first building the []Item that
	// Items would allocate: one item, or a node list (whose carrier nodes
	// unwrap to their real items, exactly as in Items). The result has room
	// for one item per input item.
	var out []Item
	var err error
	switch v := o.(type) {
	case NodeSet:
		// (atomizeNodes, kept in line here: this is the hottest shape.)
		if len(v) == 0 {
			return nil, nil
		}
		out = make([]Item, 0, len(v))
		for _, n := range v {
			var it Item = n
			if n != nil && n.RealItem() != nil {
				it = n.RealItem()
			}
			if out, err = atomizeItem(out, it); err != nil {
				return nil, err
			}
		}
		return out, nil
	case Sequence:
		if len(v) == 0 {
			return nil, nil
		}
		out = make([]Item, 0, len(v))
		for _, it := range v {
			if out, err = atomizeItem(out, it); err != nil {
				return nil, err
			}
		}
		return out, nil
	case nil:
		return nil, nil
	}
	if out, err = atomizeItem(make([]Item, 0, 1), o); err != nil {
		return nil, err
	}
	return out, nil
}

// atomizeNodes is Atomize of a node set: a carrier node unwraps to the item
// it stands for, exactly as in Items.
func atomizeNodes(v NodeSet) ([]Item, error) {
	if len(v) == 0 {
		return nil, nil
	}
	out := make([]Item, 0, len(v))
	var err error
	for _, n := range v {
		var it Item = n
		if n != nil && n.RealItem() != nil {
			it = n.RealItem()
		}
		if out, err = atomizeItem(out, it); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// atomizeOne atomizes o when that yields at most one atomic value, without
// the slice Atomize builds: n is 0 (empty) or 1 (a is the value), or 2 when o
// has more than one item or atomizes to something this shortcut does not
// handle (a list-typed node, an array, a map or function, an element with
// element-only content) — the caller then uses Atomize, which decides those
// exactly as before.
func atomizeOne(o Object) (a Item, n int, err error) {
	var it Item
	switch v := o.(type) {
	case nil:
		return nil, 0, nil
	case NodeSet:
		if len(v) != 1 {
			return nil, min(len(v), 2), nil
		}
		it = v[0]
		if nd := v[0]; nd != nil && nd.RealItem() != nil {
			it = nd.RealItem()
		}
	case Sequence:
		if len(v) != 1 {
			return nil, min(len(v), 2), nil
		}
		it = v[0]
	default:
		it = o
	}
	switch x := it.(type) {
	case *Array, *Map, *Function:
		return nil, 2, nil
	case *xmltree.Node:
		// The same order of checks as atomizeItem.
		if x.Kind == xmltree.KindElement && x.Nilled() {
			return nil, 0, nil
		}
		if x.ListTyped() {
			return nil, 2, nil
		}
		switch complexContent(x) {
		case xmltree.ContentEmpty:
			return nil, 0, nil
		case xmltree.ContentElementOnly:
			return nil, 2, nil
		}
	}
	a, err = toAtomic(it)
	if err != nil {
		return nil, 0, err
	}
	return a, 1, nil
}

// atomizeOperand atomizes an operand that must be a singleton: the one
// atomic value and n = 1, or n = 0 for the empty sequence, or n > 1.
func atomizeOperand(o Object) (Item, int, error) {
	a, n, err := atomizeOne(o)
	if err != nil || n != 2 {
		return a, n, err
	}
	items, err := Atomize(o)
	if err != nil {
		return nil, 0, err
	}
	if len(items) != 1 {
		return nil, len(items), nil
	}
	return items[0], 1, nil
}

// AtomizeOperand atomizes o when that yields at most one atomic value, which
// it returns with n = 1 (n = 0 for the empty sequence), without the sequence
// Atomize builds; for more than one value n is their count and the item is
// nil. An atomization error is reported as Atomize reports it.
func AtomizeOperand(o Object) (Item, int, error) { return atomizeOperand(o) }

// atomizeOneNodes is atomizeOne of a node set: its one node (a carrier node
// unwrapped to the item it stands for) is atomized as a one-item Object, which
// boxes a pointer and so allocates nothing.
func atomizeOneNodes(v NodeSet) (a Item, n int, err error) {
	if len(v) != 1 {
		return nil, min(len(v), 2), nil
	}
	var it Item = v[0]
	if nd := v[0]; nd != nil && nd.RealItem() != nil {
		it = nd.RealItem()
	}
	return atomizeOne(it)
}

// atomizeOperandNodes is atomizeOperand of a node set.
func atomizeOperandNodes(v NodeSet) (Item, int, error) {
	a, n, err := atomizeOneNodes(v)
	if err != nil || n != 2 {
		return a, n, err
	}
	items, err := atomizeNodes(v)
	if err != nil {
		return nil, 0, err
	}
	if len(items) != 1 {
		return nil, len(items), nil
	}
	return items[0], 1, nil
}

// functionKind names a function item for a message.
func functionKind(it Item) string {
	if _, ok := it.(*Map); ok {
		return "map"
	}
	return "function"
}

// maxValueDepth bounds the arrays and maps that lie one in the other where a value is
// walked to its end: fold-left(1 to 5000000, [], function($a, $b) { [$a] }).
const maxValueDepth = 100000

func errValueDepth() error {
	return fmt.Errorf("err:XPDY0130: arrays or maps nested more than %d levels deep", maxValueDepth)
}

func atomizeArray(out []Item, a *Array, depth int) (_ []Item, err error) {
	if depth > maxValueDepth {
		return out, errValueDepth()
	}
	for _, m := range a.Members() {
		if in := oneArray(m); in != nil {
			out, err = atomizeArray(out, in, depth+1)
		} else {
			for _, it := range Items(m) {
				if in, ok := it.(*Array); ok {
					out, err = atomizeArray(out, in, depth+1)
				} else {
					out, err = atomizeItem(out, it)
				}
				if err != nil {
					break
				}
			}
		}
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

// oneArray is the array o is, or nil.
func oneArray(o Object) *Array {
	if s, ok := o.(Sequence); ok && len(s) == 1 {
		o = s[0]
	}
	a, _ := o.(*Array)
	return a
}

func atomizeItem(out []Item, it Item) ([]Item, error) {
	switch v := it.(type) {
	case *Array:
		return atomizeArray(out, v, 1)
	case *Map, *Function:
		return out, fmt.Errorf("err:FOTY0013: cannot atomize a %s", functionKind(it))
	default:
		if nd, isNode := it.(*xmltree.Node); isNode {
			// XDM 3.1 §5.3 dm:typed-value: a NILLED element's typed value
			// is the empty sequence, whatever its declared type — checked
			// before anything else, since a nilled element can carry any
			// content type otherwise (fn-nilled-38/39/47/51: nilled
			// elements of a mixed, simple-content-complex, and
			// user-defined simple type all atomize to empty).
			if nd.Kind == xmltree.KindElement && nd.Nilled() {
				return out, nil
			}
			// A LIST-typed node atomizes to a SEQUENCE, so it is handled
			// here rather than in toAtomic, whose one-*Atomic result
			// cannot carry it (see nodeTypedItems).
			if items, ok := nodeTypedItems(nd); ok {
				out = append(out, items...)
				return out, nil
			}
			switch complexContent(nd) {
			case xmltree.ContentEmpty:
				return out, nil
			case xmltree.ContentElementOnly:
				return out, fmt.Errorf("err:FOTY0012: element %q has element-only content and no typed value", nd.Local())
			}
		}
		a, err := toAtomic(it)
		if err != nil {
			return out, err
		}
		out = append(out, a)
	}
	return out, nil
}

// complexContent is the content an element has by its type: ContentUnknown for
// one that has a typed value of its own (not validated, a simple type, simple
// content). XDM 3.1 §6.2.2 (dm:typed-value): the typed value is empty for empty
// content, the string value for mixed content and does not exist for
// element-only content.
func complexContent(nd *xmltree.Node) xmltree.SchemaContent {
	if nd.Kind != xmltree.KindElement {
		return xmltree.ContentUnknown
	}
	if st := nd.SchemaType(); st != nil && nd.TypeAnno() == 0 && !nd.ListTyped() {
		return st.Content
	}
	return xmltree.ContentUnknown
}

// CastTo casts an atomic item to the target type, returning an *Atomic or an
// error (err:FORG0001 for invalid lexical values).
func CastTo(it Item, target AtomType) (*Atomic, error) {
	if nd, ok := it.(*xmltree.Node); ok && plainNode(nd) && nd.RealItem() == nil {
		// A plain node atomizes to the xs:untypedAtomic of its string
		// value; the numeric and date/time targets take the string itself.
		if r, ok, err := castLexical(nd.StringValue(), target); ok {
			return r, err
		}
	}
	a, err := toAtomic(it)
	if err != nil {
		return nil, err
	}
	// xs:string and xs:untypedAtomic are universal targets (cast from any type).
	if target == XSuntypedAtomic {
		return NewUntyped(a.Lexical()), nil
	}
	if target == XSstring {
		return NewString(a.Lexical()), nil
	}

	// xs:NOTATION is an abstract type — it can never be a cast/constructor target.
	if target == XSnotation {
		return nil, fmt.Errorf("err:XPST0080: xs:NOTATION is an abstract type")
	}
	// xs:numeric is the union(double,float,decimal): a value that already is
	// a member type is returned unchanged (xs-numeric-013..017: 17 cast as
	// xs:numeric is the xs:integer 17); anything else casts to xs:double
	// (xs-numeric-007: xs:numeric('12') instance of xs:double).
	if target == XSnumeric {
		if a.IsNumeric() {
			return a, nil
		}
		if a.T != XSboolean && !isStringType(a.T) && a.T != XSuntypedAtomic {
			// Castable to none of the member types (§19.3.5).
			return nil, fmt.Errorf("err:FORG0001: cannot cast %s to xs:numeric", a.T)
		}
		target = XSdouble
	}
	// Numeric targets accept only numeric, boolean and string-like sources;
	// date/time, duration, gregorian, binary, QName and anyURI sources are invalid.
	if isNumericType(target) {
		if !(a.IsNumeric() || a.T == XSboolean || isStringType(a.T) || a.T == XSuntypedAtomic) {
			return nil, fmt.Errorf("err:XPTY0004: cannot cast %s to %s", a.T, target)
		}
	}

	// stringSource reports whether the source can supply a lexical form to a
	// "parse from string" target (anyURI, QName, gregorian, duration, binary,
	// derived string types). Per the XSD casting table, those targets reject
	// numeric/date/duration/binary sources.
	// (An xs:anyURI casts to nothing but strings and itself, F&O 3.1 §19.1.)
	stringSource := isStringType(a.T) || a.T == XSuntypedAtomic || a.T == XSanyURI && target == XSanyURI

	switch {
	case isStringType(target): // derived string types (normalizedString/token/Name/NCName…)
		// Every atomic value casts to a type derived from xs:string by way of
		// xs:string (F&O 3.1 §19.3.4); the lexical space is then checked below
		// (K2-SeqExprCast-157/158: xs:language(true())).
		lex := whitespaceFacet(target, a.Lexical())
		if !derivedStringValid(target, lex) {
			return nil, fmt.Errorf("err:FORG0001: %q is not a valid %s", a.Lexical(), target)
		}
		return &Atomic{T: target, s: lex}, nil

	case target == XSanyURI:
		if !stringSource {
			return nil, fmt.Errorf("err:XPTY0004: cannot cast %s to xs:anyURI", a.T)
		}
		// NB: XSD 1.1 anyURI accepts even ":a" and "%" (anyURI_a003/b004), so
		// no stricter well-formedness check can run here without breaking the
		// XSD validator, which shares this cast — the XPath cast expression
		// and xs:anyURI() constructor add it (castInContext/anyURIWellFormed).
		// The anyURI whiteSpace facet is collapse (K2-SeqExprCast-208/420).
		return NewAnyURI(whitespaceFacet(XStoken, a.Lexical())), nil

	case target == XSboolean:
		return castToBool(a)

	case isIntegerType(target):
		return castToInteger(a, target)

	case target == XSdecimal:
		return castToDecimal(a)

	case target == XSdouble || target == XSfloat:
		return castToDouble(a, target)

	case isDateTimeType(target):
		var res *Atomic
		if isDateTimeType(a.T) {
			r, err := castDateTimeToDateTime(a, target)
			if err != nil {
				return nil, err
			}
			res = r
		} else {
			if !stringSource {
				return nil, fmt.Errorf("err:XPTY0004: cannot cast %s to %s", a.T, target)
			}
			return dateTimeFromLexical(a.Lexical(), target)
		}
		// xs:dateTimeStamp is an xs:dateTime whose timezone is REQUIRED
		// (xs-dateTimeStamp-3/4: no timezone is FORG0001).
		if target == XSdateTimeStamp && !res.hasTZ {
			return nil, fmt.Errorf("err:FORG0001: xs:dateTimeStamp requires a timezone")
		}
		return res, nil

	case isDurationType(target):
		if isDurationType(a.T) {
			return castDurationToDuration(a, target), nil
		}
		if !stringSource {
			return nil, fmt.Errorf("err:XPTY0004: cannot cast %s to %s", a.T, target)
		}
		d, err := parseDurationValue(target, a.Lexical())
		if err != nil {
			return nil, castFailed(err)
		}
		return NewDuration(target, d), nil

	case target == XShexBinary:
		if a.T == XShexBinary || a.T == XSbase64Binary {
			return NewBinary(XShexBinary, a.binv()), nil
		}
		if !stringSource {
			return nil, fmt.Errorf("err:XPTY0004: cannot cast %s to xs:hexBinary", a.T)
		}
		b, err := hexDecode(a.Lexical())
		if err != nil {
			return nil, fmt.Errorf("err:FORG0001: invalid hexBinary")
		}
		return NewBinary(XShexBinary, b), nil

	case target == XSbase64Binary:
		if a.T == XShexBinary || a.T == XSbase64Binary {
			return NewBinary(XSbase64Binary, a.binv()), nil
		}
		if !stringSource {
			return nil, fmt.Errorf("err:XPTY0004: cannot cast %s to xs:base64Binary", a.T)
		}
		b, err := base64Decode(a.Lexical())
		if err != nil {
			return nil, fmt.Errorf("err:FORG0001: invalid base64Binary")
		}
		return NewBinary(XSbase64Binary, b), nil

	case target == XSqname || target == XSnotation:
		// The casting table admits string-family, QName and NOTATION sources
		// only: xs:anyURI → xs:QName is XPTY0004 (K-SeqExprCast-1414/1415),
		// while xs:NOTATION → xs:QName is "Y" (F&O 3.0 §19.1's table, shipped
		// with the suite at specs/functions-and-operators-rec30.xml — the two
		// types share one value space, the expanded name), which is exactly
		// what notation-0002's case g asks for.
		if !(stringSource || a.T == XSqname || a.T == XSnotation) || a.T == XSanyURI {
			return nil, fmt.Errorf("err:XPTY0004: cannot cast %s to xs:QName", a.T)
		}
		// A computed xs:untypedAtomic cannot be cast to xs:QName/xs:NOTATION —
		// only a string literal (handled by the xs:QName() constructor) or an
		// existing QName may (K-SeqExprCast-71a/422/423). xs:string is left
		// permitted because the XSD validator casts string instance values.
		if a.T == XSuntypedAtomic {
			return nil, fmt.Errorf("err:XPTY0004: cannot cast xs:untypedAtomic to xs:QName")
		}
		if a.T == XSqname || a.T == XSnotation {
			return NewQName(a.qnv()), nil
		}
		prefix, local := "", a.Lexical()
		if i := strings.IndexByte(local, ':'); i >= 0 {
			prefix, local = local[:i], local[i+1:]
		}
		return NewQName(xmltree.Name{Prefix: prefix, Local: local}), nil
	}
	if target == XSerror { // no value at all (F&O 3.1 §18.2, xs-error-009)
		return nil, fmt.Errorf("err:FORG0001: %s cannot be cast to xs:error", a.T)
	}
	return nil, fmt.Errorf("err:XPST0080: cannot cast to %s", target)
}

// derivedStringValid enforces the lexical space of the derived string types
// that constrain it (language / Name / NCName / NMTOKEN / the ID family).
// The looser types (string / normalizedString / token) accept anything.
func derivedStringValid(target AtomType, s string) bool {
	switch target {
	case XSlanguage:
		return IsLanguage(s)
	case XSname:
		return xmltree.IsName(s)
	case XSncname, XSid, XSidref, XSentity:
		return xmltree.IsNCName(s)
	case XSnmtoken:
		return xmltree.IsNmtoken(s)
	}
	return true
}

// IsLanguage reports whether s is in the lexical space of xs:language:
// [a-zA-Z]{1,8}(-[a-zA-Z0-9]{1,8})*.
func IsLanguage(s string) bool {
	run, first := 0, true
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', !first && c >= '0' && c <= '9':
			if run++; run > 8 {
				return false
			}
		case c == '-' && run > 0:
			run, first = 0, false
		default:
			return false
		}
	}
	return run > 0
}

// whitespaceFacet applies the XSD whitespace facet implied by a derived string
// type: "replace" (tab/newline/CR → space) for xs:normalizedString, "collapse"
// (replace, then trim and squeeze runs) for xs:token and everything derived from
// it, and "preserve" for xs:string.
func whitespaceFacet(target AtomType, s string) string {
	switch target {
	case XSstring:
		return s
	case XSnormalizedString:
		return strings.Map(func(r rune) rune {
			if r == '\t' || r == '\n' || r == '\r' {
				return ' '
			}
			return r
		}, s)
	default: // token, language, Name, NCName, ID, IDREF, ENTITY, NMTOKEN
		// Collapse acts on the four XML whitespace characters only — a
		// no-break space (U+00A0) is content (CastAs678).
		return strings.Join(strings.FieldsFunc(s, isXMLSpaceRune), " ")
	}
}

// castDateTimeToDateTime converts between date/time/dateTime subtypes (and is
// the entry point for date/time → gregorian, handled in datetime.go).
func castDateTimeToDateTime(a *Atomic, target AtomType) (*Atomic, error) {
	allowed := map[AtomType]map[AtomType]bool{
		XSdateTime:      {XSdate: true, XStime: true, XSdateTime: true, XSdateTimeStamp: true, XSgYear: true, XSgYearMonth: true, XSgMonth: true, XSgMonthDay: true, XSgDay: true},
		XSdateTimeStamp: {XSdate: true, XStime: true, XSdateTime: true, XSdateTimeStamp: true, XSgYear: true, XSgYearMonth: true, XSgMonth: true, XSgMonthDay: true, XSgDay: true},
		XSdate:          {XSdate: true, XSdateTime: true, XSdateTimeStamp: true, XSgYear: true, XSgYearMonth: true, XSgMonth: true, XSgMonthDay: true, XSgDay: true},
		XStime:          {XStime: true},
		// Gregorian types can only cast to themselves (and to string, handled earlier).
		XSgYear:      {XSgYear: true},
		XSgYearMonth: {XSgYearMonth: true},
		XSgMonth:     {XSgMonth: true},
		XSgMonthDay:  {XSgMonthDay: true},
		XSgDay:       {XSgDay: true},
	}
	if m, ok := allowed[a.T]; ok && m[target] {
		tm := a.tmv()
		// Casting to a GREGORIAN type keeps only that type's components and
		// fills the rest with the SAME reference values the lexical parser
		// uses (parseDateTimeValue), so xs:gYear(dateTime) equals
		// xs:gYear("YYYY") under the ordinary instant comparison
		// (K-SeqExprCast-326..).
		_, off := tm.Zone()
		loc := tm.Location()
		y, mo, d := tm.Date()
		hh, mi, s := tm.Clock()
		ns := tm.Nanosecond()
		switch target {
		case XSdate:
			hh, mi, s, ns = 0, 0, 0, 0
		case XStime:
			y, mo, d = 1972, 12, 31
		case XSgYear:
			mo, d, hh, mi, s, ns = 1, 1, 0, 0, 0, 0
		case XSgYearMonth:
			d, hh, mi, s, ns = 1, 0, 0, 0, 0
		case XSgMonth:
			y, d, hh, mi, s, ns = 1972, 1, 0, 0, 0, 0
		case XSgMonthDay:
			y, hh, mi, s, ns = 1972, 0, 0, 0, 0
		case XSgDay:
			y, mo, hh, mi, s, ns = 1972, 12, 0, 0, 0, 0
		}
		_ = off
		tm = time.Date(y, time.Month(mo), d, hh, mi, s, ns, loc)
		return NewDateTime(target, tm, a.hasTZ), nil
	}
	return nil, fmt.Errorf("err:XPTY0004: cannot cast %s to %s", a.T, target)
}

// castDurationToDuration extracts the relevant components when converting among
// duration subtypes.
func castDurationToDuration(a *Atomic, target AtomType) *Atomic {
	d := a.durv()
	switch target {
	case XSyearMonthDuration:
		d.Secs = 0
	case XSdayTimeDuration:
		d.Months = 0
	}
	return NewDuration(target, d)
}

func castToBool(a *Atomic) (*Atomic, error) {
	if a.T == XSboolean {
		return a, nil
	}
	if a.IsNumeric() {
		f := a.Float()
		return NewBool(f != 0 && !math.IsNaN(f)), nil
	}
	if !isStringType(a.T) && a.T != XSuntypedAtomic {
		// F&O 3.1 §19.1: from no other type, whatever its lexical form.
		return nil, fmt.Errorf("err:XPTY0004: cannot cast %s to xs:boolean", a.T)
	}
	switch xmltree.TrimSpace(a.Lexical()) {
	case "true", "1":
		return NewBool(true), nil
	case "false", "0":
		return NewBool(false), nil
	}
	return nil, fmt.Errorf("err:FORG0001: invalid boolean %q", a.Lexical())
}

func castToInteger(a *Atomic, target AtomType) (*Atomic, error) {
	var z *big.Int
	switch {
	case isIntegerType(a.T):
		z = a.intCopy()
	case a.T == XSdecimal:
		if m, s, ok := a.decFast(); ok {
			z = big.NewInt(m / pow10i64[s]) // truncates toward zero, as Quo does
		} else {
			z = new(big.Int).Quo(a.d.Num(), a.d.Denom())
		}
	case a.T == XSdouble || a.T == XSfloat:
		if math.IsNaN(a.f) || math.IsInf(a.f, 0) {
			return nil, fmt.Errorf("err:FOCA0002: cannot cast %v to integer", a.f)
		}
		bf := big.NewFloat(math.Trunc(a.f))
		z, _ = bf.Int(nil)
	case a.T == XSboolean:
		n := int64(0)
		if a.b {
			n = 1
		}
		z = big.NewInt(n)
	default:
		return integerFromLexical(a.Lexical(), target)
	}
	if err := checkIntegerBounds(z, target); err != nil {
		return nil, err
	}
	return newIntTyped(target, z), nil
}

// integerFromLexical casts a string or xs:untypedAtomic source's lexical
// form to the integer type target.
func integerFromLexical(lex string, target AtomType) (*Atomic, error) {
	s := xmltree.TrimSpace(lex)
	// A STRING/untypedAtomic source must be a valid xs:integer LEXICAL:
	// no '.' and no exponent (xs:long("3.0") is FORG0001, not 3). Only a
	// numeric decimal/double VALUE source truncates (castToInteger).
	// strconv.ParseInt accepts exactly the base-10 grammar big.Int.SetString
	// does (an optional sign, then digits — no underscores, no spaces),
	// only bounded, so a value it parses is one SetString would parse to
	// the same number; anything else, overflow included, goes the general
	// way, which also decides the lexical question.
	var z *big.Int
	if n, perr := strconv.ParseInt(s, 10, 64); perr == nil {
		if target == XSinteger {
			return newIntFast(n), nil
		}
		if int64InRange(n, target) {
			return &Atomic{T: target, f: math.Float64frombits(uint64(n))}, nil
		}
		z = big.NewInt(n)
	} else {
		ok, _ := castableLexical(s, XSinteger) // (big.Int makes much of what it refuses)
		if ok = ok || len(s) > 18; ok {
			z, ok = new(big.Int).SetString(s, 10)
		}
		if !ok {
			return nil, fmt.Errorf("err:FORG0001: invalid integer %q", s)
		}
	}
	if err := checkIntegerBounds(z, target); err != nil {
		return nil, err
	}
	return newIntTyped(target, z), nil
}

// castLexical casts the string value of a plain node — which atomizes to
// the xs:untypedAtomic of it — to xs:string, a numeric or date/time target without
// that intermediate atom: the branches CastTo takes for such a source, and
// nothing else (ok is false for any other target, which casts as before).
func castLexical(s string, target AtomType) (*Atomic, bool, error) {
	switch {
	case target == XSstring:
		return NewString(s), true, nil
	case target == XSdecimal:
		a, err := decimalFromLexical(s)
		return a, true, err
	case isIntegerType(target):
		a, err := integerFromLexical(s, target)
		return a, true, err
	case target == XSdouble || target == XSfloat:
		a, err := doubleFromLexical(s, target)
		return a, true, err
	case isDateTimeType(target):
		a, err := dateTimeFromLexical(s, target)
		return a, true, err
	}
	return nil, false, nil
}

// castFailed gives an error met in a cast its code: FORG0001 for a value that is
// not in the lexical space, the code it has already for one beyond the limits.
func castFailed(err error) error {
	if strings.HasPrefix(err.Error(), "err:") {
		return err
	}
	return fmt.Errorf("err:FORG0001: %v", err)
}

// dateTimeFromLexical casts a string or xs:untypedAtomic source's lexical
// form to the date/time type target.
func dateTimeFromLexical(lex string, target AtomType) (*Atomic, error) {
	tm, hasTZ, err := parseDateTimeValue(target, lex)
	if err != nil {
		return nil, castFailed(err)
	}
	res := NewDateTime(target, tm, hasTZ)
	// xs:dateTimeStamp is an xs:dateTime whose timezone is REQUIRED
	// (xs-dateTimeStamp-3/4: no timezone is FORG0001).
	if target == XSdateTimeStamp && !res.hasTZ {
		return nil, fmt.Errorf("err:FORG0001: xs:dateTimeStamp requires a timezone")
	}
	return res, nil
}

// integerRange is the value range of a derived integer type; a nil bound is
// unbounded on that side.
type integerRange struct{ lo, hi *big.Int }

// integerRanges holds the bounds of every bounded derived integer type, built
// once: checkIntegerBounds used to construct two big.Ints (four for the
// 64-bit types) on every call, i.e. for every integer an XSD validation
// typed. Read-only after init, so safe to share.
var integerRanges = func() map[AtomType]integerRange {
	bi := func(s string) *big.Int { v, _ := new(big.Int).SetString(s, 10); return v }
	return map[AtomType]integerRange{
		XSbyte:               {big.NewInt(-128), big.NewInt(127)},
		XSshort:              {big.NewInt(-32768), big.NewInt(32767)},
		XSint:                {big.NewInt(-2147483648), big.NewInt(2147483647)},
		XSlong:               {bi("-9223372036854775808"), bi("9223372036854775807")},
		XSunsignedByte:       {big.NewInt(0), big.NewInt(255)},
		XSunsignedShort:      {big.NewInt(0), big.NewInt(65535)},
		XSunsignedInt:        {big.NewInt(0), big.NewInt(4294967295)},
		XSunsignedLong:       {big.NewInt(0), bi("18446744073709551615")},
		XSnonNegativeInteger: {big.NewInt(0), nil},
		XSpositiveInteger:    {big.NewInt(1), nil},
		XSnonPositiveInteger: {nil, big.NewInt(0)},
		XSnegativeInteger:    {nil, big.NewInt(-1)},
	}
}()

// int64InRange reports whether n is surely in the value range of the integer
// type t; checkIntegerBounds has the last word where it is not.
func int64InRange(n int64, t AtomType) bool {
	switch t {
	case XSbyte:
		return math.MinInt8 <= n && n <= math.MaxInt8
	case XSshort:
		return math.MinInt16 <= n && n <= math.MaxInt16
	case XSint:
		return math.MinInt32 <= n && n <= math.MaxInt32
	case XSlong:
		return true
	case XSunsignedByte:
		return 0 <= n && n <= math.MaxUint8
	case XSunsignedShort:
		return 0 <= n && n <= math.MaxUint16
	case XSunsignedInt:
		return 0 <= n && n <= math.MaxUint32
	case XSunsignedLong, XSnonNegativeInteger:
		return n >= 0
	case XSpositiveInteger:
		return n > 0
	case XSnonPositiveInteger:
		return n <= 0
	case XSnegativeInteger:
		return n < 0
	}
	return false
}

// checkIntegerBounds enforces the value range of a derived integer type.
func checkIntegerBounds(z *big.Int, target AtomType) error {
	b, ok := integerRanges[target]
	if !ok {
		return nil
	}
	if b.lo != nil && z.Cmp(b.lo) < 0 {
		return fmt.Errorf("err:FORG0001: value %s below %s minimum", z, target)
	}
	if b.hi != nil && z.Cmp(b.hi) > 0 {
		return fmt.Errorf("err:FORG0001: value %s above %s maximum", z, target)
	}
	return nil
}

func castToDecimal(a *Atomic) (*Atomic, error) {
	switch {
	case a.T == XSdecimal:
		return a, nil
	case isIntegerType(a.T):
		if n, ok := a.intFast(); ok {
			return newDecFast(n, 0), nil
		}
		return NewDecimal(new(big.Rat).SetInt(a.i)), nil
	case a.T == XSdouble || a.T == XSfloat:
		if math.IsNaN(a.f) || math.IsInf(a.f, 0) {
			return nil, fmt.Errorf("err:FOCA0002: cannot cast to decimal")
		}
		r := new(big.Rat).SetFloat64(a.f)
		if r == nil {
			return nil, fmt.Errorf("err:FOCA0002: cannot cast to decimal")
		}
		return NewDecimal(r), nil
	case a.T == XSboolean:
		if a.b {
			return newDecFast(1, 0), nil
		}
		return newDecFast(0, 0), nil
	default:
		return decimalFromLexical(a.Lexical())
	}
}

// decimalFromLexical casts a string or xs:untypedAtomic source's lexical
// form to xs:decimal.
func decimalFromLexical(lex string) (*Atomic, error) {
	s := xmltree.TrimSpace(lex)
	a, ok := NewDecimalFromString(s)
	if !ok {
		return nil, fmt.Errorf("err:FORG0001: invalid xs:decimal %q", s)
	}
	return a, nil
}

// pow10i64 holds the powers of ten an int64 mantissa can be scaled by.
var pow10i64 = [...]int64{1, 10, 100, 1000, 10000, 100000, 1000000, 10000000, 100000000, 1000000000,
	10000000000, 100000000000, 1000000000000, 10000000000000, 100000000000000, 1000000000000000,
	10000000000000000, 100000000000000000, 1000000000000000000}

// plainDecimal reads a decimal lexical of the strict form [+-]?D+(.D+)? with
// at most 18 digits in all as the integer mant and the scale (digits after
// the point), so that the value is mant / 10^scale. Any other string — a
// leading or trailing point, more digits, anything else — is left to
// Rat.SetString, so this only shortens what SetString would parse to the
// same number.
func plainDecimal(s string) (mant int64, scale int, ok bool) {
	i := 0
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	digits := 0
	intDigits := 0
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		mant = mant*10 + int64(s[i]-'0')
		digits++
	}
	intDigits = digits
	if intDigits == 0 {
		return 0, 0, false
	}
	if i < len(s) && s[i] == '.' {
		i++
		for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
			mant = mant*10 + int64(s[i]-'0')
			digits++
		}
		scale = digits - intDigits
		if scale == 0 {
			return 0, 0, false
		}
	}
	if i != len(s) || digits > 18 {
		return 0, 0, false
	}
	if neg {
		mant = -mant
	}
	return mant, scale, true
}

// newFloating builds an xs:double, or an xs:float rounded to single precision
// (NewFloat) — the cast path must produce the same value as arithmetic does,
// or xs:float("1.5e38") + 0 would not eq xs:float("1.5e38").
func newFloating(target AtomType, f float64) *Atomic {
	if target == XSfloat {
		return NewFloat(f)
	}
	return &Atomic{T: target, f: f}
}

func castToDouble(a *Atomic, target AtomType) (*Atomic, error) {
	if a.IsNumeric() {
		return newFloating(target, a.Float()), nil
	}
	if a.T == XSboolean {
		if a.b {
			return &Atomic{T: target, f: 1}, nil
		}
		return &Atomic{T: target, f: 0}, nil
	}
	return doubleFromLexical(a.Lexical(), target)
}

// doubleFromLexical casts a string or xs:untypedAtomic source's lexical
// form to xs:double or xs:float.
func doubleFromLexical(lex string, target AtomType) (*Atomic, error) {
	f, ok := doubleOfLexical(lex)
	if !ok {
		return nil, fmt.Errorf("err:FORG0001: invalid %s %q", target, xmltree.TrimSpace(lex))
	}
	return newFloating(target, f), nil
}

// doubleOfLexical is doubleFromLexical's value: the double a string or
// xs:untypedAtomic lexical form denotes, or ok false where the cast is
// FORG0001.
func doubleOfLexical(lex string) (f float64, ok bool) {
	f = parseNumber(lex)
	return f, f == f || xmltree.TrimSpace(lex) == "NaN"
}

// anyURIWellFormed applies the XPath-level xs:anyURI lexical check (F&O 19.2
// allows a processor to reject a string that is not a valid IRI reference):
// a percent sign must start a %HH escape (K2-SeqExprCast-210/422,
// K2-SeqExprCastable-6/7) and a URI may not begin with ':' — an empty scheme
// (K2-SeqExprCast-423/424/505). Everything else, including spaces and
// non-ASCII characters (IRIs), is accepted.
func anyURIWellFormed(s string) bool {
	if strings.HasPrefix(s, ":") {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			continue
		}
		if i+2 >= len(s) || !isHexDigit(s[i+1]) || !isHexDigit(s[i+2]) {
			return false
		}
		i += 2
	}
	return true
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// Castable reports whether the item can be cast to target without error.
func Castable(it Item, target AtomType) bool {
	_, err := CastTo(it, target)
	return err == nil
}

// constructorType is AtomTypeByName for the types that have a constructor
// function: the abstract ones have none (F&O 3.1 §18.1).
func constructorType(local string) (AtomType, bool) {
	t, ok := AtomTypeByName(local)
	return t, ok && t != XSnotation && t != XSanyAtomicType
}

// CallConstructor implements an xs:T(arg) type-constructor function call.
func CallConstructor(local string, arg Object) (Object, bool, error) {
	t, ok := constructorType(local)
	if !ok {
		return nil, false, nil
	}
	// A plain node (bareArgCall) is one untyped value.
	if nd, ok := arg.(*xmltree.Node); ok && nd != nil && nd.Untyped() {
		res, err := CastTo(nd, t)
		if err != nil {
			return nil, true, err
		}
		return res, true, nil
	}
	if itemCount(arg) == 0 {
		return emptySeq, true, nil
	}
	it := itemAt(arg, 0)
	if nd, ok := it.(*xmltree.Node); ok && (nd.ListTyped() || nd.Nilled() ||
		complexContent(nd) == xmltree.ContentEmpty || complexContent(nd) == xmltree.ContentElementOnly) {
		return constructorOfMany(local, t, arg)
	}
	switch it.(type) {
	case *Array, *Map, *Function: // (some casts take an array for its first value)
		return constructorOfMany(local, t, arg)
	}
	res, err := CastTo(it, t)
	if err != nil {
		return nil, true, err
	}
	return res, true, nil
}

// constructorOfMany is CallConstructor for an argument that need not atomize to
// one value by itself: the parameter is xs:anyAtomicType?.
func constructorOfMany(local string, t AtomType, arg Object) (Object, bool, error) {
	items, err := Atomize(arg)
	if err != nil {
		return nil, true, err
	}
	switch len(items) {
	case 0:
		return emptySeq, true, nil
	case 1:
		res, err := CastTo(items[0], t)
		if err != nil {
			return nil, true, err
		}
		return res, true, nil
	}
	return nil, true, fmt.Errorf("err:XPTY0004: xs:%s() requires a single atomic value, got %d items", local, len(items))
}

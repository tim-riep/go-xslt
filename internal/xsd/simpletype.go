package xsd

import (
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// validateIn checks a raw lexical value against the simple type, applying the
// type's effective whiteSpace processing first. It carries the INSTANCE NODE
// whose value is being checked (or nil). One facet needs it: an enumeration over xs:QName or xs:NOTATION
// constrains the VALUE space (XSD 1.0 Part 2 §4.3.5), whose members are
// EXPANDED names — so "one:mp3" and "smokey:mp3" are the same value when both
// prefixes are bound to the same namespace, and the instance's own bindings
// are the only place that can be read from. Every other facet ignores it, and
// a nil node simply falls back to the lexical comparison this always did.
func (st *SimpleType) validateIn(raw string, at *xmltree.Node) error {
	if st.allValid {
		// A facet-free string-family chain rejects nothing (see allValid):
		// the whitespace normalization and the walk up the chain would
		// only find that out.
		return nil
	}
	if st.cacheOK {
		// The cached whiteSpace as a constant: applyWhiteSpace's switch on
		// the mode's name compared strings for every value validated.
		return st.checkIn(applyWhiteSpaceKind(st.wsKind, raw), at)
	}
	return st.checkIn(applyWhiteSpace(st.effectiveWhiteSpace(), raw), at)
}

// fixedEqual reports whether content equals a fixed value constraint in the
// type's VALUE space: both lexicals are normalized with the governing type's
// whiteSpace — for a union, the whiteSpace of the FIRST member accepting each
// side — then compared as values (boolean "1"="true", decimal "2"="2.0").
// A preserve-whiteSpace string therefore distinguishes "   1  2" from " 1 2"
// (attO008/addB105/test93160), while a collapse member equates them
// (attO006/stE065/stE066 — the stE063-vs-stE065 pair pins the union rule).
//
// at and scope are the elements whose namespaces the two are read with, where
// they are xs:QName or xs:NOTATION values; nil compares those as written.
func (st *SimpleType) fixedEqual(content, fixed string, at, scope *xmltree.Node) bool {
	switch st.variety {
	case vUnion:
		// Each side takes the first member that accepts it; equal only when
		// both land in the same member and are equal THERE.
		ma, mb := st.firstMemberRaw(content, at), st.firstMemberRaw(fixed, scope)
		return ma != nil && ma == mb && ma.fixedEqual(content, fixed, at, scope)
	case vList:
		fa, fb := xmlFields(content), xmlFields(fixed)
		if len(fa) != len(fb) {
			return false
		}
		for i := range fa {
			if st.item == nil {
				if fa[i] != fb[i] {
					return false
				}
				continue
			}
			if !st.item.fixedEqual(fa[i], fb[i], at, scope) {
				return false
			}
		}
		return true
	default:
		ws := st.effectiveWhiteSpace()
		a, b := applyWhiteSpace(ws, content), applyWhiteSpace(ws, fixed)
		if at != nil && scope != nil {
			if prim := st.resolvePrim(); prim == xpath.XSqname || prim == xpath.XSnotation {
				return resolveQName(at, a) == resolveQName(scope, b)
			}
		}
		if a == b {
			return true
		}
		return st.atomicEqual(a, b)
	}
}

// accepts reports whether v is a value of m, a member of a union: validateIn's
// verdict, mostly without making an error of a "no". Each member applies its
// OWN whiteSpace processing (a union has none of its own).
func (m *SimpleType) accepts(v string, at *xmltree.Node) bool {
	if m.cacheOK && m.variety == vAtomic && m.wsKind == wsCollapse && lexicallyOut(m.primCache, collapseWhiteSpace(v)) {
		return false
	}
	if m.variety == vAtomic && m.facets.hasEnum && m.enumerationOut(v) {
		return false
	}
	return m.validateIn(v, at) == nil
}

// enumerationOut reports whether the enumeration of m, a type of strings, refuses v:
// what checkPatternEnumIn would find out, without an error for it.
func (m *SimpleType) enumerationOut(v string) bool {
	prim := m.resolvePrim()
	switch prim {
	case xpath.XSstring, xpath.XSnormalizedString, xpath.XStoken:
	default:
		return false
	}
	v = applyWhiteSpace(m.effectiveWhiteSpace(), v)
	if x := m.facets.enum; x != nil {
		_, in := x.set[v]
		return x.prim == prim && !in
	}
	return !slices.Contains(m.facets.enumeration, v)
}

// scan returns the types to try for a value of a union: its members, and in place of a
// member that is itself no more than a union, those of that one, each type once. A
// chain of unions that name the next one twice would else be tried 2^n times.
func (st *SimpleType) scan() []*SimpleType {
	if st.tries != nil {
		return st.tries
	}
	return st.members
}

// anyBasic reports whether f holds for an atomic or list type among the members of the
// union st, at any depth, or for st itself if it is no union. Each type is asked once.
func (st *SimpleType) anyBasic(f func(*SimpleType) bool) bool {
	if st.variety != vUnion {
		return f(st)
	}
	var seen map[*SimpleType]bool // of the unions
	var walk func(u *SimpleType) bool
	walk = func(u *SimpleType) bool {
		for _, m := range u.members {
			if m == nil {
				continue
			}
			if m.variety != vUnion {
				if f(m) {
					return true
				}
				continue
			}
			if seen == nil {
				seen = map[*SimpleType]bool{}
			}
			if !seen[m] {
				seen[m] = true
				if walk(m) {
					return true
				}
			}
		}
		return false
	}
	return walk(st)
}

// noteTries makes the list for scan, for a union with unions among its members, whose
// own lists are there.
func (st *SimpleType) noteTries() {
	plain := func(m *SimpleType) bool {
		return m != nil && m.variety == vUnion && m.base == nil && !unionFacets(m) && len(m.assertions) == 0 && len(m.members) > 0
	}
	if st.variety != vUnion || !slices.ContainsFunc(st.members, plain) {
		return
	}
	seen := map[*SimpleType]bool{}
	var tries []*SimpleType
	add := func(m *SimpleType) {
		if !seen[m] {
			seen[m] = true
			tries = append(tries, m)
		}
	}
	for _, m := range st.members {
		if !plain(m) {
			add(m)
			continue
		}
		for _, k := range m.scan() {
			add(k)
		}
	}
	st.tries = tries
}

// firstMemberRaw returns the first union member whose whiteSpace-normalized
// reading of the raw lexical validates.
func (st *SimpleType) firstMemberRaw(v string, at *xmltree.Node) *SimpleType {
	for _, m := range st.scan() {
		if m.accepts(v, at) {
			return m
		}
	}
	return nil
}

func (st *SimpleType) atomicEqual(a, b string) bool {
	prim := st.resolvePrim()
	if zoneDiffers(a, b, prim) {
		return false
	}
	if c, ok := lexicalCompare(a, b, prim); ok {
		return c == 0
	}
	ca, e1 := xpath.CastTo(xpath.NewString(a), prim)
	cb, e2 := xpath.CastTo(xpath.NewString(b), prim)
	if e1 != nil || e2 != nil {
		return false
	}
	c, ok := xpath.CompareAtomic(ca, cb)
	return ok && c == 0
}

// listEnumMatch reports whether the list value items equals one of the
// enumerated lists item by item in the value space of the item type.
func (f *facetSet) listEnumMatch(items []string, item *SimpleType, at *xmltree.Node) bool {
	if item == nil {
		return false
	}
	for n, e := range f.enumeration {
		scope := f.scopeOf(n)
		ev := xmlFields(e)
		if len(ev) != len(items) {
			continue
		}
		eq := true
		for i := range ev {
			if (ev[i] != items[i] || scope != nil) && !item.fixedEqual(items[i], ev[i], at, scope) {
				eq = false
				break
			}
		}
		if eq {
			return true
		}
	}
	return false
}

// unionEnumMatch reports whether v, a value of the member acc of the union st,
// is one of the enumerated values: they are of the first member that takes them,
// and equal by value, "+1" and "01" of a decimal member.
func (st *SimpleType) unionEnumMatch(v string, acc *SimpleType, at *xmltree.Node) bool {
	for n, e := range st.facets.enumeration {
		scope := st.facets.scopeOf(n)
		if m := st.firstMemberRaw(e, scope); m != nil && sameValue(v, acc, e, m, at, scope) {
			return true
		}
	}
	return false
}

// scopeOf returns the namespaces for the n-th value of the enumeration, nil
// where it needs none.
func (f *facetSet) scopeOf(n int) *xmltree.Node {
	if n < len(f.enumScope) {
		return f.enumScope[n]
	}
	return nil
}

// sameValue compares a, of type ta, with b, of type tb, read with the
// namespaces of at and scope. Values of two types are
// equal if they are one value of the primitive type both are derived from.
func sameValue(a string, ta *SimpleType, b string, tb *SimpleType, at, scope *xmltree.Node) bool {
	if ta == tb {
		return ta.fixedEqual(a, b, at, scope)
	}
	if ta.variety != vAtomic || tb.variety != vAtomic {
		return false
	}
	pa, pb := ta.resolvePrim(), tb.resolvePrim()
	switch {
	case pa == pb:
	case (isIntegerLike(pa) || pa == xpath.XSdecimal) && (isIntegerLike(pb) || pb == xpath.XSdecimal):
		pa = xpath.XSdecimal
	default:
		return false
	}
	if (pa == xpath.XSqname || pa == xpath.XSnotation) && at != nil && scope != nil {
		return resolveQName(at, a) == resolveQName(scope, b)
	}
	return valueEqual(applyWhiteSpace(ta.effectiveWhiteSpace(), a), applyWhiteSpace(tb.effectiveWhiteSpace(), b), pa)
}

// errCode is err's validation rule, "" for any other error or none.
func errCode(err error) string {
	if e, ok := err.(*Error); ok {
		return e.Code
	}
	return ""
}

// check validates an already-whiteSpace-processed value.
// xmlFields splits a list value on XML whitespace ONLY (space/tab/CR/LF).
// strings.Fields would also split on Unicode spaces like U+000C, NEL, and
// U+2028, silently turning one invalid NMTOKEN into two valid ones
// (xv009.n01-n03).
func xmlFields(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
}

func (st *SimpleType) checkIn(v string, at *xmltree.Node) error {
	if st.absent() {
		// Using a declaration whose type reference never resolved IS the error
		// the Missing family defers to validation time (cvc-type / src-resolve).
		return invalidf("cvc-type", "the declaration has a type that the schema does not contain: %s", st.name.Local[1:])
	}
	if st == xsErrorType {
		return invalidf("cvc-type", "xs:error has an empty value space")
	}
	switch st.variety {
	case vList:
		items := xmlFields(v)
		// EVERY restriction step's facets apply (a derived list must still
		// honor the base's — e.g. the built-in list types' minLength 1);
		// item checks run once against the resolved item type.
		hasAsserts := false
		for s := st; s != nil; s = s.base {
			if err := s.facets.checkListLength(len(items)); err != nil {
				return err
			}
			err := s.facets.checkPatternEnumIn(v, xpath.XSstring, at)
			if err == nil && s.facets.enumScope != nil && at != nil && !s.facets.listEnumMatch(items, st.item, at) {
				err = errEnumeration(&s.facets, v)
			}
			if err != nil {
				// The patterns passed (they are checked first); the
				// enumeration compares VALUES — "Two lists A and B are equal
				// if and only if they have the same length and their items
				// are pairwise equal" (Datatypes §2.2.3) — so "01 2" is the
				// enumerated "1 2" of an xs:int list.
				if errCode(err) != "cvc-enumeration-valid" ||
					!s.facets.listEnumMatch(items, st.item, at) {
					return err
				}
			}
			if len(s.assertions) > 0 {
				hasAsserts = true
			}
		}
		if st.item != nil {
			for _, it := range items {
				if err := st.item.checkIn(it, at); err != nil {
					return err
				}
			}
		}
		if hasAsserts {
			// $value is the SEQUENCE of typed items (assert-simple005:
			// count($value) over a list of xs:integer).
			val := typedValueOf(st, v)
			for s := st; s != nil; s = s.base {
				if err := evalSimpleAssertions(s.assertions, val); err != nil {
					return err
				}
			}
		}
		return nil
	case vUnion:
		_, err := st.checkUnion(v, at)
		return err
	default: // atomic
		prim := st.resolvePrim()
		if st.base != nil {
			if err := st.base.checkIn(v, at); err != nil {
				return err
			}
		} else {
			if err := checkPrimitiveLexical(prim, v); err != nil {
				return err
			}
			// XSD Part 2 §3.2.18: the VALUE of an xs:QName (and of an
			// xs:NOTATION) is an expanded name, so a prefixed lexical is valid
			// only where that prefix is actually bound. checkPrimitiveLexical
			// sees nothing but the string and so can only check the shape; the
			// binding lives on the node carrying the value, which is exactly
			// what the `at` carrier exists to supply.
			//
			// Skipped when no carrier is available (a value checked outside any
			// instance, e.g. a schema's own default), which keeps the old
			// shape-only reading wherever the question cannot be asked.
			if at != nil && (prim == xpath.XSqname || prim == xpath.XSnotation) {
				if err := checkQNamePrefixBound(v, prim, at); err != nil {
					return err
				}
			}
		}
		if !(st.cacheOK && st.noFacets) {
			if err := st.facets.checkIn(v, prim, at); err != nil {
				return err
			}
		}
		if len(st.assertions) > 0 {
			if err := evalSimpleAssertions(st.assertions, typedSimpleValue(v, prim)); err != nil {
				return err
			}
		}
		return nil
	}
}

// maxDerivation bounds the walks up a chain of derivations. A compiled schema has no
// circular one (checkTypeCycles, visitST); some walks run before that is known.
const maxDerivation = 100_000

// resolvePrim walks the base chain to the built-in primitive (cycle-guarded).
func (st *SimpleType) resolvePrim() xpath.AtomType {
	if st.cacheOK {
		return st.primCache
	}
	for s, n := st, 0; s != nil && n < maxDerivation; n++ {
		if s.baseBuiltin {
			return s.prim
		}
		if s.base == nil {
			if s.prim != 0 {
				return s.prim
			}
			return xpath.XSanyAtomicType
		}
		s = s.base
	}
	return xpath.XSanyAtomicType
}

// effectiveWhiteSpace is the strongest of the primitive default and any explicit
// whiteSpace facet down the base chain (preserve < replace < collapse).
func (st *SimpleType) effectiveWhiteSpace() string {
	if st.cacheOK {
		return st.wsCache
	}
	best := primitiveWhiteSpace(st.resolvePrim(), st.variety)
	for s, n := st, 0; s != nil && n < maxDerivation; n++ {
		if s.facets.whiteSpace != "" {
			best = strongerWS(best, s.facets.whiteSpace)
		}
		if s.baseBuiltin || s.base == nil {
			break
		}
		s = s.base
	}
	return best
}

func primitiveWhiteSpace(prim xpath.AtomType, v variety) string {
	if v == vList {
		return "collapse"
	}
	if v == vUnion {
		return "preserve"
	}
	switch prim {
	case xpath.XSstring, xpath.XSuntypedAtomic, xpath.XSanyAtomicType:
		return "preserve"
	case xpath.XSnormalizedString:
		return "replace"
	default:
		return "collapse"
	}
}

func strongerWS(a, b string) string {
	if wsRank(b) > wsRank(a) {
		return b
	}
	return a
}
func wsRank(w string) int {
	switch w {
	case "replace":
		return 1
	case "collapse":
		return 2
	default:
		return 0
	}
}

// The whiteSpace modes as constants (wsKindOf), for the cached type.
const (
	wsPreserve uint8 = iota
	wsReplace
	wsCollapse
)

func wsKindOf(mode string) uint8 {
	switch mode {
	case "replace":
		return wsReplace
	case "collapse":
		return wsCollapse
	}
	return wsPreserve
}

// applyWhiteSpaceKind is applyWhiteSpace for a mode given as its constant.
func applyWhiteSpaceKind(kind uint8, s string) string {
	switch kind {
	case wsReplace:
		return applyWhiteSpace("replace", s)
	case wsCollapse:
		return collapseWhiteSpace(s)
	}
	return s
}

func applyWhiteSpace(mode, s string) string {
	switch mode {
	case "replace":
		return strings.Map(func(r rune) rune {
			if r == '\t' || r == '\n' || r == '\r' {
				return ' '
			}
			return r
		}, s)
	case "collapse":
		return collapseWhiteSpace(s)
	default:
		return s
	}
}

func isXMLSpace(c byte) bool { return byteClass[c] == clSpace || byteClass[c] == clBreak }

// byteClass sorts bytes for the hand-written scanners below.
const (
	clOther  = iota
	clSpace  // ' '
	clBreak  // '\t' '\r' '\n'
	clB64    // [A-Za-z0-9+/]
	clEquals // '='
)

var byteClass = func() (t [256]byte) {
	t[' '] = clSpace
	t['\t'], t['\r'], t['\n'] = clBreak, clBreak, clBreak
	for c := 'A'; c <= 'Z'; c++ {
		t[c], t[c+'a'-'A'] = clB64, clB64
	}
	for c := '0'; c <= '9'; c++ {
		t[c] = clB64
	}
	t['+'], t['/'] = clB64, clB64
	t['='] = clEquals
	return
}()

// collapseWhiteSpace is the whiteSpace="collapse" normalization: every run of
// XML whitespace (#x20 #x9 #xD #xA, nothing else) becomes one space, and a
// leading or trailing run is dropped. One linear pass; a value that is
// already collapsed (the usual case) is returned as is, without copying —
// this runs over every simple value, including multi-megabyte base64 ones.
func collapseWhiteSpace(s string) string {
	i := 0
	for ; i < len(s); i++ {
		// Every byte above the space is clOther here (the table's other
		// classes are the base64 scanner's), so one comparison clears it
		// and only the C0 range looks closer: the same verdict as the
		// table's two classes (TestCollapseWhiteSpaceMatchesReference).
		if c := s[i]; c <= ' ' {
			switch c {
			case ' ':
				if i == 0 || i == len(s)-1 || s[i+1] == ' ' {
					goto slow
				}
			case '\t', '\r', '\n':
				goto slow
			}
		}
	}
	return s
slow:
	if i > 0 && s[i-1] == ' ' {
		i-- // the run starts at that space: the kept prefix ends in a non-space
	}
	b := make([]byte, 0, len(s))
	b = append(b, s[:i]...)
	pending := false
	for ; i < len(s); i++ {
		c := s[i]
		if isXMLSpace(c) {
			pending = len(b) > 0
			continue
		}
		if pending {
			b = append(b, ' ')
			pending = false
		}
		b = append(b, c)
	}
	return string(b)
}

// --- primitive lexical validation -------------------------------------------

// Approximate XML productions (Unicode letters) for the string-family types
// whose lexical space xpath.CastTo does not itself validate.
// validQNameLexical checks the structural shape of a QName: (NCName ':')? NCName,
// with a DELIBERATELY permissive NCName reading — the first rune must be a letter
// or '_' and later runes must be name-ish (letters, digits, marks, ._-, extender
// dots, or any non-ASCII rune) — so exotic-but-valid Unicode names are never
// rejected, while ASCII shape violations ("", "1fo", "-foo", ":foo", "@x", "a/b",
// a second ':') are. The reserved prefix "xmlns" is never a legal QName prefix.
func validQNameLexical(s string) bool {
	if i := strings.IndexByte(s, ':'); i >= 0 {
		prefix, local := s[:i], s[i+1:]
		return prefix != "xmlns" && permissiveNCName(prefix) && permissiveNCName(local)
	}
	return permissiveNCName(s)
}

func permissiveNCName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r == ':' {
			return false
		}
		if i == 0 {
			// Nl (letter numbers) covers XML name starters IsLetter misses:
			// U+3007 ideographic zero, Roman numerals (sun AD_name00102m1).
			// The 5th edition's NameStartChar adds what no letter category
			// holds (an emoji, a Bengali digit).
			if !(unicode.IsLetter(r) || unicode.Is(unicode.Nl, r) || r == '_' || xmltree.IsNCNameStartChar(r)) {
				return false
			}
			continue
		}
		if r < 0x80 {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
				r == '.', r == '-', r == '_':
			default:
				return false
			}
		}
		// any non-ASCII rune is permitted (avoids Unicode-class false rejections)
	}
	return true
}

// checkQNamePrefixBound reports whether the prefix of a QName/NOTATION lexical
// is bound to a namespace where the value sits. An UNPREFIXED name is always
// fine: it takes the default namespace, or none.
func checkQNamePrefixBound(v string, prim xpath.AtomType, at *xmltree.Node) error {
	i := strings.IndexByte(v, ':')
	if i <= 0 {
		return nil
	}
	if _, ok := at.LookupPrefix(v[:i]); !ok {
		return invalidf("cvc-datatype-valid",
			"the prefix %q of %s value %q is not bound to a namespace", v[:i], atomName(prim), v)
	}
	return nil
}

// checkPrimitiveLexical validates v against the built-in primitive's lexical
// space. String-family types are handled directly (with approximate XML-name
// productions); everything else defers to xpath.CastTo, which rejects invalid
// numeric/date/duration/binary/URI/boolean lexicals.
// stringFamilyPrim reports the primitives whose lexical space is every
// string: checkPrimitiveLexical's first case, which allValid relies on.
func stringFamilyPrim(prim xpath.AtomType) bool {
	switch prim {
	case xpath.XSstring, xpath.XSnormalizedString, xpath.XStoken,
		xpath.XSanyAtomicType, xpath.XSuntypedAtomic:
		return true
	}
	return false
}

func checkPrimitiveLexical(prim xpath.AtomType, v string) error {
	switch prim {
	case xpath.XSstring, xpath.XSnormalizedString, xpath.XStoken,
		xpath.XSanyAtomicType, xpath.XSuntypedAtomic:
		return nil // string family: every value is lexically valid (stringFamilyPrim)
	case xpath.XSqname, xpath.XSnotation:
		// QName/NOTATION: structural lexical check only ((NCName ':')? NCName with
		// a permissive NCName reading — no namespace resolution, so an unbound
		// prefix is NOT an error here; only shape violations are.
		if !validQNameLexical(v) {
			return invalidf("cvc-datatype-valid", "%q is not a valid %s", v, atomName(prim))
		}
		return nil
	case xpath.XSlanguage:
		return checkLexical(xpath.IsLanguage(v), prim, v)
	case xpath.XSname:
		return checkLexical(xmltree.IsName(v), prim, v)
	case xpath.XSncname, xpath.XSid, xpath.XSidref, xpath.XSentity:
		return checkLexical(xmltree.IsNCName(v), prim, v)
	case xpath.XSnmtoken:
		return checkLexical(xmltree.IsNmtoken(v), prim, v)
	case xpath.XShexBinary:
		return checkLexical(validHexBinary(v), prim, v)
	case xpath.XSbase64Binary:
		return checkLexical(validBase64Binary(v), prim, v)
	case xpath.XSdouble, xpath.XSfloat:
		// Overflow of the mantissa/exponent maps to ±INF and is a VALID double/
		// float (IEEE), so validate the lexical shape directly rather than via
		// CastTo, whose parseNumber turns an out-of-range value into NaN→error.
		switch v {
		case "INF", "+INF", "-INF", "NaN":
			return nil
		}
		return checkLexical(isDoubleLex(v), prim, v)
	default:
		// The integer/decimal lexical spaces need an explicit guard: xpath.CastTo
		// truncates "1.5"→1 for integers and accepts big.Rat fraction syntax
		// ("1/2") for decimals, neither of which is a valid XSD lexical.
		if isIntegerLike(prim) {
			n, ok, short := integerLex(v)
			if !ok {
				return invalidf("cvc-datatype-valid", "%q is not a valid %s", v, atomName(prim))
			}
			// With the lexical shape settled, all the cast below can still
			// reject is the derived type's value range (xpath.checkIntegerBounds).
			// A value that fits int64 is range-checked here against the same
			// bounds, without building the string atomic, the big.Int and the
			// result atomic the cast builds for every integer an instance
			// holds; one that overflows int64 takes the cast as before. The
			// lexical scan has the value of a short one (at most 18 digits,
			// nearly every integer an instance holds); a longer one is
			// parsed, as before (TestIntegerLexMatchesParseInt).
			if !short {
				var perr error
				if n, perr = strconv.ParseInt(v, 10, 64); perr != nil {
					n, short = 0, false
				} else {
					short = true
				}
			}
			if short {
				if !integerInRange(n, prim) {
					return invalidf("cvc-datatype-valid", "%q is not a valid %s", v, atomName(prim))
				}
				return nil
			}
		}
		if prim == xpath.XSdecimal {
			if !isDecimalLex(v) {
				return invalidf("cvc-datatype-valid", "%q is not a valid xs:decimal", v)
			}
			// Every string the regex admits is one big.Rat.SetString accepts
			// (checked exhaustively over the regex's shapes), and that is the
			// whole of what the cast below does with a string source, so for a
			// decimal the cast cannot fail: the lexical check is complete here.
			return nil
		}
		if prim == xpath.XSboolean && isBooleanLex(v) || prim == xpath.XSanyURI {
			return nil
		}
		if handled, valid := dateLexicalFast(prim, v); handled {
			// The common date and dateTime shapes, decided in place (see
			// dateLexicalFast); the verdict is the general check's.
			if !valid {
				return invalidf("cvc-datatype-valid", "%q is not a valid %s", v, atomName(prim))
			}
			return nil
		}
		if handled, err := xpath.CheckDateTimeLexical(prim, v); handled {
			// The cast's own verdict, without the two atomics it would build
			// (every date in an instance passed through here).
			if err != nil {
				return invalidf("cvc-datatype-valid", "%q is not a valid %s", v, atomName(prim))
			}
			return nil
		}
		if _, err := xpath.CastTo(xpath.NewString(v), prim); err != nil {
			return invalidf("cvc-datatype-valid", "%q is not a valid %s", v, atomName(prim))
		}
		return nil
	}
}

func isIntegerLike(t xpath.AtomType) bool {
	switch t {
	case xpath.XSinteger, xpath.XSnonNegativeInteger, xpath.XSpositiveInteger,
		xpath.XSnonPositiveInteger, xpath.XSnegativeInteger, xpath.XSlong, xpath.XSint,
		xpath.XSshort, xpath.XSbyte, xpath.XSunsignedLong, xpath.XSunsignedInt,
		xpath.XSunsignedShort, xpath.XSunsignedByte:
		return true
	}
	return false
}

// integerInRange reports whether n lies in the value space of the integer-
// family type t — the same bounds xpath's checkIntegerBounds enforces, for a
// value already known to fit int64 (so xs:long and the lower half of
// xs:unsignedLong need only the sign test; a larger value never reaches this).
func integerInRange(n int64, t xpath.AtomType) bool {
	switch t {
	case xpath.XSbyte:
		return n >= -128 && n <= 127
	case xpath.XSshort:
		return n >= -32768 && n <= 32767
	case xpath.XSint:
		return n >= -2147483648 && n <= 2147483647
	case xpath.XSunsignedByte:
		return n >= 0 && n <= 255
	case xpath.XSunsignedShort:
		return n >= 0 && n <= 65535
	case xpath.XSunsignedInt:
		return n >= 0 && n <= 4294967295
	case xpath.XSunsignedLong, xpath.XSnonNegativeInteger:
		return n >= 0
	case xpath.XSpositiveInteger:
		return n >= 1
	case xpath.XSnonPositiveInteger:
		return n <= 0
	case xpath.XSnegativeInteger:
		return n <= -1
	}
	return true // xs:integer, xs:long: unbounded within int64
}

// validAnyURI10 checks the XSD 1.0 xs:anyURI lexical space: an RFC 2396
// URI-reference, with RFC 2732's brackets, once the characters that
// XLink §5.4 escapes are escaped: non-ASCII ones and those RFC 2396 §2.4.3
// excludes, the space among them (Part 2 §3.2.17.1 says so in a note). A
// backslash is one of those too, but the W3C suite has it invalid (anyURI_b006,
// a ruling of its task force). XSD 1.1 dropped the constraint — callers gate on
// 1.0.
func validAnyURI10(s string) bool {
	colon, head := -1, true // the first ':' before any '/', '?' or '#'
	path, fragment := true, false
	for i := 0; i < len(s); i++ {
		switch uriClass[s[i]] {
		case uriColon:
			if head {
				colon, head = i, false
			}
		case uriEnd:
			head = false
			if s[i] != '/' {
				path = false
				if s[i] == '#' {
					if fragment {
						return false // one fragment only, and '#' is not escaped
					}
					fragment = true
				}
			}
		case uriBracket:
			if path && (colon < 0 || s[colon+1] == '/') && !bracketsOK(s) { // (not in "mailto:…")
				return false
			}
		case uriPercent:
			if i+2 >= len(s) || !isHexDigit(s[i+1]) || !isHexDigit(s[i+2]) {
				return false // a bare '%' is not a uric (anyURI_b004)
			}
			i += 2
		case uriBad:
			return false // a backslash (anyURI_b006)
		}
	}
	if colon < 0 {
		return true
	}
	// The ':' splits off a scheme, which must be ALPHA (alpha|digit|+|-|.)* and
	// be followed by a non-empty part before any fragment (":a" and "b:" are
	// invalid — anyURI_a003; a leading-digit pseudo-scheme is an invalid
	// rel_segment — anyURI_a001).
	for i := 0; i < colon; i++ {
		c := s[i]
		if l := c | 0x20; l >= 'a' && l <= 'z' {
			continue
		}
		if i == 0 || c != '+' && c != '-' && c != '.' && (c < '0' || c > '9') {
			return false
		}
	}
	return colon > 0 && colon+1 < len(s) && s[colon+1] != '#'
}

// bracketsOK reports whether the square brackets before the query and fragment of
// s stand where RFC 2732 has them, around the IPv6 address of an authority.
func bracketsOK(s string) bool {
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	i := strings.Index(s, "//")
	if i < 0 || i > 0 && s[i-1] != ':' {
		return false
	}
	auth, rest, _ := strings.Cut(s[i+2:], "/")
	auth = auth[strings.LastIndexByte(auth, '@')+1:]
	end := strings.IndexByte(auth, ']')
	return end > 1 && auth[0] == '[' && strings.Trim(auth[1:end], "0123456789abcdefABCDEF:.") == "" &&
		(end+1 == len(auth) || auth[end+1] == ':') && !strings.ContainsAny(s[:i]+auth[end+1:]+rest, "[]")
}

func isHexDigit(c byte) bool {
	return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'f'
}

// uriClass sorts the bytes of an xs:anyURI for validAnyURI10.
const (
	uriPlain = iota
	uriColon
	uriEnd     // '/', '?', '#': no scheme behind it
	uriPercent // '%'
	uriBracket // '[', ']'
	uriBad     // no character of a URI, nor one that XLink §5.4 escapes
)

var uriClass = func() (t [256]uint8) {
	for c := range 0x80 {
		t[c] = uriBad
	}
	for c := byte('a'); c <= 'z'; c++ {
		t[c], t[c-0x20] = uriPlain, uriPlain
	}
	for c := byte('0'); c <= '9'; c++ {
		t[c] = uriPlain
	}
	for _, c := range []byte("-_.!~*'();@&=+$,<>\" {}|^`") {
		t[c] = uriPlain
	}
	t[':'], t['%'], t['['], t[']'] = uriColon, uriPercent, uriBracket, uriBracket
	t['/'], t['?'], t['#'] = uriEnd, uriEnd, uriEnd
	return
}()

func checkLexical(ok bool, prim xpath.AtomType, v string) error {
	if !ok {
		return invalidf("cvc-datatype-valid", "%q is not a valid %s", v, atomName(prim))
	}
	return nil
}

// hexBinary and base64Binary are scanned by hand rather than by regexp: an
// e-invoice embeds a whole PDF as one base64Binary value, tens of megabytes
// long, and the regexp machine over it dominated validation. Both scanners
// accept exactly what these regexps did (lexical_large_test.go keeps them as
// the oracle):
//
//	hexBinary     ^([0-9A-Fa-f]{2})*$
//	base64Binary  ^((([A-Za-z0-9+/] ?){4})*(([A-Za-z0-9+/] ?){3}[A-Za-z0-9+/]|
//	              ([A-Za-z0-9+/] ?){2}[AEIMQUYcgkosw048] ?=|[A-Za-z0-9+/] ?[AQgw] ?= ?=))?$
//
// i.e. the XSD Part 2 grammar: an even number of hex digits with no
// whitespace; base64 characters in groups of four with optional single spaces
// between characters, where only the final group may be padded — "=" needs a
// B16 character before it, "==" a B04 character before that.

func validHexBinary(v string) bool {
	if len(v)%2 != 0 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
			return false
		}
	}
	return true
}

func validBase64Binary(v string) bool {
	n := 0        // base64 characters and '=' seen, spaces excluded
	pad := 0      // '=' seen so far; nothing but '=' may follow the first
	var last byte // the last base64 character, the one before any padding
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch byteClass[c] {
		case clB64:
			if pad > 0 {
				return false
			}
			last = c
		case clSpace:
			// A single space between characters; none leading, trailing or
			// doubled.
			if i == 0 || i == len(v)-1 || v[i-1] == ' ' {
				return false
			}
			continue
		case clEquals:
			pad++
		default:
			return false
		}
		n++
	}
	if n%4 != 0 {
		return false
	}
	switch pad {
	case 0:
		return true
	case 1:
		return strings.IndexByte("AEIMQUYcgkosw048", last) >= 0
	case 2:
		return strings.IndexByte("AQgw", last) >= 0
	}
	return false
}

func atomName(t xpath.AtomType) string { return t.String() }

// validateXSDRegex checks a pattern-facet value against the XSD
// regular-expression grammar (XML Schema Part 2, Appendix F / G) — the parts
// Go's RE2 accepts but XSD forbids, so that a schema carrying such a pattern is
// correctly rejected. The grammar checker itself lives in internal/xpath
// (regex_grammar.go) so this pattern-facet path and the XPath
// fn:matches/replace/tokenize path share ONE implementation and cannot drift
// apart; only the grammar selector differs.
func validateXSDRegex(pat string, ver Version) error {
	g := xpath.GrammarXSD10
	if ver == Version11 {
		g = xpath.GrammarXSD11
	}
	if err := xpath.ValidateRegexGrammar(pat, g); err != nil {
		return invalidf("src-pattern-value", "%v", err)
	}
	return nil
}

// compileXSDPattern compiles an XSD pattern, which matches the whole of a value.
// XSD's own ^ and $ are literal characters.
func compileXSDPattern(pat string, ver Version) (*xpath.FacetPattern, error) {
	if ver == Version11 {
		pat = rewriteUnknownBlocks(pat)
	}
	return xpath.CompileFacetPattern(escapeXSDAnchors(pat))
}

// rewriteUnknownBlocks replaces top-level \\p{IsX}/\\P{IsX} atoms naming a
// block this engine does not know with a match-anything atom — XSD 1.1
// semantics for unrecognized block names (reK88, bug 13670).
func rewriteUnknownBlocks(pat string) string {
	var b strings.Builder
	rs := []rune(pat)
	inClass := false
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if r == '\\' && i+1 < len(rs) {
			n := rs[i+1]
			if (n == 'p' || n == 'P') && !inClass && i+2 < len(rs) && rs[i+2] == '{' {
				j := i + 3
				for j < len(rs) && rs[j] != '}' {
					j++
				}
				if j < len(rs) {
					body := string(rs[i+3 : j])
					if strings.HasPrefix(body, "Is") && !xpath.XSDBlockKnown(body[2:]) {
						b.WriteString(`[\s\S]`) // XSD-syntax match-anything atom
						i = j
						continue
					}
				}
			}
			b.WriteRune(r)
			b.WriteRune(n)
			i++
			continue
		}
		if r == '[' {
			inClass = true
		} else if r == ']' {
			inClass = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// escapeXSDAnchors escapes ^ and $ outside character classes: XSD patterns
// have no anchors — both are ordinary characters (reZ001). fn:matches keeps
// anchor semantics, so this applies only on the XSD pattern-facet path.
func escapeXSDAnchors(pat string) string {
	var b strings.Builder
	rs := []rune(pat)
	inClass := false
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if r == '\\' && i+1 < len(rs) {
			b.WriteRune(r)
			b.WriteRune(rs[i+1])
			i++
			continue
		}
		switch r {
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '^', '$':
			if !inClass {
				b.WriteRune('\\')
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

// cacheSimpleTypes records resolvePrim's and effectiveWhiteSpace's answers
// on every simple type the schema reaches from its global components (the
// types themselves, the declarations, and whatever a complex type's
// content, attributes and base lead to), once the components are final.
// The caches are written here only, before the schema is shared, so a
// validation reads them without synchronization.
func (sch *Schema) cacheSimpleTypes() {
	seen := map[Type]bool{}
	var visit func(t Type)
	var visitParticle func(p *particle)
	visitParticle = func(p *particle) {
		if p == nil {
			return
		}
		switch tm := p.term.(type) {
		case *ElementDecl:
			visit(tm.typ)
			for _, alt := range tm.alternatives {
				visit(alt.typ)
			}
		case *modelGroup:
			sch.indexChoice(tm)
			for _, q := range tm.particles {
				visitParticle(q)
			}
		}
	}
	visit = func(t Type) {
		if t == nil || seen[t] {
			return
		}
		seen[t] = true
		switch tt := t.(type) {
		case *SimpleType:
			if tt.base != nil {
				visit(tt.base)
			}
			if tt.item != nil {
				visit(tt.item)
			}
			for _, m := range tt.members {
				visit(m)
			}
			tt.cache()
		case *ComplexType:
			visit(tt.baseType)
			if tt.simpleType != nil {
				visit(tt.simpleType)
			}
			for _, u := range tt.attrUses {
				if u.decl != nil && u.decl.typ != nil {
					visit(u.decl.typ)
				}
			}
			visitParticle(tt.particle)
		}
	}
	for _, t := range sch.types {
		visit(t)
	}
	for _, e := range sch.elements {
		visit(e.typ)
		for _, alt := range e.alternatives {
			visit(alt.typ)
		}
	}
	for _, a := range sch.attributes {
		if a.typ != nil {
			visit(a.typ)
		}
	}
}

// cache records what is asked of the type for every value, once its base, item and
// members have been done.
func (tt *SimpleType) cache() {
	prim, ws := tt.resolvePrim(), tt.effectiveWhiteSpace()
	tt.noFacets, tt.yearZero = tt.facets.none(), yearZeroPrim(prim)
	tt.idLike = prim == xpath.XSid || prim == xpath.XSidref || prim == xpath.XSentity
	if tt.variety != vAtomic { // its item and members were visited before it
		tt.idLike = tt.item != nil && (!tt.item.cacheOK || tt.item.idLike) ||
			slices.ContainsFunc(tt.members, func(m *SimpleType) bool { return !m.cacheOK || m.idLike })
		tt.yearZero = tt.item != nil && (!tt.item.cacheOK || tt.item.yearZero) ||
			slices.ContainsFunc(tt.members, func(m *SimpleType) bool { return !m.cacheOK || m.yearZero })
	}
	tt.noteTries()
	tt.primCache, tt.wsCache, tt.wsKind, tt.cacheOK = prim, ws, wsKindOf(ws), true
	if tt.variety == vAtomic {
		tt.facets.indexEnum(prim)
	} else {
		tt.facets.indexEnum(xpath.XSstring)
	}
	// allValid: checkIn can reject no value of this chain — an
	// atomic type whose primitive's lexical space is every string
	// (checkPrimitiveLexical's string family), with no constraining
	// facet and no assertion at this step, over a base that is the
	// same (the base was visited first). An absentType and xsErrorType
	// are rejections of their own.
	tt.allValid = tt.variety == vAtomic && !tt.absent() && tt != xsErrorType &&
		tt.noFacets && len(tt.assertions) == 0 && stringFamilyPrim(prim) &&
		(tt.base == nil || tt.base.allValid)
}

// builtinTypes holds a reference to each built-in atomic type an xsi:type has named.
var builtinTypes sync.Map

// builtinType is a reference to a built-in atomic type, never changed.
func builtinType(at xpath.AtomType) *SimpleType {
	if t, ok := builtinTypes.Load(at); ok {
		return t.(*SimpleType)
	}
	st := &SimpleType{variety: vAtomic, baseBuiltin: true, prim: at}
	st.cache()
	t, _ := builtinTypes.LoadOrStore(at, st)
	return t.(*SimpleType)
}

// checkUnion is checkIn for a union, and gives the basic member that takes v.
func (st *SimpleType) checkUnion(v string, at *xmltree.Node) (*SimpleType, error) {
	var acc, basic *SimpleType
	for _, m := range st.scan() {
		if m.variety != vUnion {
			if m.accepts(v, at) {
				acc, basic = m, m
			}
		} else if b, err := m.checkUnion(v, at); err == nil {
			acc, basic = m, b
		}
		if acc != nil {
			break
		}
	}
	if acc == nil {
		return nil, invalidf("cvc-datatype-valid", "value %q is not valid for any union member", v)
	}
	// Facets on the union restriction (pattern/enumeration) constrain the
	// whole lexical in addition to member validity: the value as the
	// whiteSpace of the basic member that takes it normalizes it, never
	// as it is written (Datatypes 1.1 §4.1.4, note on Datatype Valid;
	// 1.0 §4.3.6). EVERY restriction step's facets apply, as for a list.
	var mv string
	if unionFacets(st) {
		mv = applyWhiteSpace(basic.effectiveWhiteSpace(), v)
	}
	for s := st; s != nil && s.variety == vUnion; s = s.base {
		err := s.facets.checkPatternEnumIn(mv, xpath.XSstring, at)
		if err != nil {
			// The patterns passed (they are checked first); an
			// enumeration compares values.
			if errCode(err) == "cvc-enumeration-valid" && s.unionEnumMatch(v, acc, at) {
				err = nil
			}
		} else if s.facets.enumScope != nil && at != nil && !s.unionEnumMatch(v, acc, at) {
			err = errEnumeration(&s.facets, v)
		}
		if err != nil {
			return nil, err
		}
		if len(s.assertions) > 0 {
			// $value carries the ACCEPTING member's type (assert-simple006:
			// string($value) of a date/dateTime member).
			if err := evalSimpleAssertions(s.assertions, typedValueOf(acc, v)); err != nil {
				return nil, err
			}
		}
	}
	return basic, nil
}

package xsd

import (
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// Structural validation of the schema document against the "schema for schemas"
// grammar: each XSD element admits only a fixed set of attributes. Unknown
// attributes make the schema invalid. The allowed-attribute sets are the union
// of XSD 1.0 and 1.1 (so a 1.1 attribute is never wrongly rejected in 1.0 mode);
// `id` is permitted everywhere, and foreign-namespace attributes are always
// allowed. Modeled on internal/xslt/validate.go.
//
// Only the attribute dimension is checked (not child-element grammar), which is
// enough to catch the large "misspelled / misplaced attribute" cluster while
// keeping false-positive risk low.

func xsdAllowedAttrs() map[string]map[string]bool {
	return map[string]map[string]bool{
		"schema":             set("targetNamespace", "version", "elementFormDefault", "attributeFormDefault", "blockDefault", "finalDefault", "defaultAttributes", "xpathDefaultNamespace", "lang"),
		"element":            set("name", "ref", "type", "minOccurs", "maxOccurs", "default", "fixed", "nillable", "abstract", "substitutionGroup", "block", "final", "form", "targetNamespace"),
		"attribute":          set("name", "ref", "type", "use", "default", "fixed", "form", "targetNamespace", "inheritable"),
		"complexType":        set("name", "abstract", "mixed", "block", "final", "defaultAttributesApply"),
		"simpleType":         set("name", "final"),
		"complexContent":     set("mixed"),
		"simpleContent":      set(),
		"restriction":        set("base"),
		"extension":          set("base"),
		"sequence":           set("minOccurs", "maxOccurs"),
		"choice":             set("minOccurs", "maxOccurs"),
		"all":                set("minOccurs", "maxOccurs"),
		"group":              set("name", "ref", "minOccurs", "maxOccurs"),
		"attributeGroup":     set("name", "ref"),
		"any":                set("namespace", "processContents", "minOccurs", "maxOccurs", "notNamespace", "notQName"),
		"anyAttribute":       set("namespace", "processContents", "notNamespace", "notQName"),
		"key":                set("name", "ref"),
		"keyref":             set("name", "ref", "refer"),
		"unique":             set("name", "ref"),
		"selector":           set("xpath", "xpathDefaultNamespace"),
		"field":              set("xpath", "xpathDefaultNamespace"),
		"annotation":         set(),
		"appinfo":            set("source"),
		"documentation":      set("source", "lang"),
		"notation":           set("name", "public", "system"),
		"import":             set("namespace", "schemaLocation"),
		"include":            set("schemaLocation"),
		"redefine":           set("schemaLocation"),
		"override":           set("schemaLocation"),
		"list":               set("itemType"),
		"union":              set("memberTypes"),
		"enumeration":        set("value"),
		"pattern":            set("value"),
		"whiteSpace":         set("value", "fixed"),
		"length":             set("value", "fixed"),
		"minLength":          set("value", "fixed"),
		"maxLength":          set("value", "fixed"),
		"minInclusive":       set("value", "fixed"),
		"maxInclusive":       set("value", "fixed"),
		"minExclusive":       set("value", "fixed"),
		"maxExclusive":       set("value", "fixed"),
		"totalDigits":        set("value", "fixed"),
		"fractionDigits":     set("value", "fixed"),
		"explicitTimezone":   set("value", "fixed"),
		"assert":             set("test", "xpathDefaultNamespace"),
		"assertion":          set("test", "xpathDefaultNamespace"),
		"alternative":        set("test", "type", "xpathDefaultNamespace"),
		"openContent":        set("mode"),
		"defaultOpenContent": set("mode", "appliesToEmpty"),
	}
}

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names)+1)
	m["id"] = true
	for _, n := range names {
		m[n] = true
	}
	return m
}

func cset(names ...string) map[string]bool {
	m := make(map[string]bool, len(names)+1)
	m["annotation"] = true
	for _, n := range names {
		m[n] = true
	}
	return m
}

// xsd11OnlyElements are schema constructs XSD 1.1 introduced; their appearance
// in a schema compiled under 1.0 rules is a schema error (complex018).
var xsd11OnlyElements = map[string]bool{
	"openContent":        true,
	"defaultOpenContent": true,
	"assert":             true,
	"alternative":        true,
	"override":           true,
	"assertion":          true,
	"explicitTimezone":   true,
}

// xsd11OnlyAttrs are the attributes XSD 1.1 added, by element. notNamespace and
// notQName are not among them: the W3C suite runs its cases of both (s3_10_*)
// under 1.0 as well and wants them obeyed.
var xsd11OnlyAttrs = map[string]map[string]bool{
	"schema":      {"defaultAttributes": true, "xpathDefaultNamespace": true},
	"element":     {"targetNamespace": true},
	"attribute":   {"targetNamespace": true, "inheritable": true},
	"complexType": {"defaultAttributesApply": true},
	"key":         {"ref": true},
	"keyref":      {"ref": true},
	"unique":      {"ref": true},
	"selector":    {"xpathDefaultNamespace": true},
	"field":       {"xpathDefaultNamespace": true},
}

// localTypeForbids are the attributes that only a global complex type has
// (localComplexType in the schema for schema documents).
var localTypeForbids = map[string]bool{"abstract": true, "block": true, "final": true}

// qnameAttrs are the attributes of a schema document whose value is a QName or
// a list of them.
var qnameAttrs = map[string]bool{
	"type": true, "ref": true, "base": true, "refer": true, "itemType": true,
	"memberTypes": true, "substitutionGroup": true, "defaultAttributes": true,
	"notQName": true,
}

// schemaElem is what the tables of this file say of one element of the XSD
// namespace, for checkSchemaElement to look up once.
type schemaElem struct {
	attrs      map[string]uint8           // nil: an element the tables do not know
	children   map[string]bool            // nil: not checked here
	derivation map[string]map[string]bool // of its restriction and extension
	facet      bool                       // must have a value
}

// What a schemaElem says of an attribute.
const (
	attrAllowed uint8 = 1 << iota
	attrOnly11
	attrGlobal // only on a global complex type
	attrQName
)

var (
	schemaElems  = map[string]schemaElem{}
	schemaTables sync.Once // makes schemaElems and contentModels
)

// They are made by the first compile (schemaTables), not at the start of a
// program, which may never see a schema.
func makeSchemaTables() {
	contentModels = makeContentModels()
	xsdAllowedAttrs := xsdAllowedAttrs()
	// The two elements that are no annotated components have no id either.
	delete(xsdAllowedAttrs["appinfo"], "id")
	delete(xsdAllowedAttrs["documentation"], "id")
	for el, allowed := range xsdAllowedAttrs {
		attrs := make(map[string]uint8, len(allowed))
		for a := range allowed {
			is := attrAllowed
			if xsd11OnlyAttrs[el][a] {
				is |= attrOnly11
			}
			if el == "complexType" && localTypeForbids[a] {
				is |= attrGlobal
			}
			if qnameAttrs[a] {
				is |= attrQName
			}
			attrs[a] = is
		}
		schemaElems[el] = schemaElem{attrs: attrs}
	}
	for el, children := range xsdAllowedChildren() {
		e := schemaElems[el]
		e.children = children
		schemaElems[el] = e
	}
	for el, d := range derivChildrenByParent() {
		e := schemaElems[el]
		e.derivation = d
		schemaElems[el] = e
	}
	for el := range facetChildren {
		if el != "simpleType" && el != "assertion" && el != "annotation" {
			e := schemaElems[el]
			e.facet = true
			schemaElems[el] = e
		}
	}
}

// unboundPrefix returns the first name in the attribute a whose prefix is not
// bound where it is written: no QName, so it names nothing (src-resolve).
func unboundPrefix(el, a *xmltree.Node) (string, bool) {
	if strings.IndexByte(a.Value, ':') < 0 {
		return "", false
	}
	for q, rest := xmltree.NextField(a.Value); q != ""; q, rest = xmltree.NextField(rest) {
		if i := strings.IndexByte(q, ':'); i > 0 {
			if _, bound := el.LookupPrefix(q[:i]); !bound {
				return q, true
			}
		}
	}
	return "", false
}

// xsdAllowedChildren gives the permitted child elements for XSD elements whose
// content model is unambiguous (restriction/extension are omitted — their
// children differ between the simple- and complex-content contexts). annotation
// is allowed everywhere (added by cset). Elements absent from this map are not
// child-checked.
func xsdAllowedChildren() map[string]map[string]bool {
	return map[string]map[string]bool{
		"redefine":           cset("simpleType", "complexType", "group", "attributeGroup"),
		"override":           cset("simpleType", "complexType", "group", "attributeGroup", "element", "attribute", "notation"),
		"element":            cset("simpleType", "complexType", "key", "keyref", "unique", "alternative"),
		"attribute":          cset("simpleType"),
		"simpleType":         cset("restriction", "list", "union"),
		"complexType":        cset("simpleContent", "complexContent", "group", "sequence", "choice", "all", "attribute", "attributeGroup", "anyAttribute", "assert", "openContent"),
		"complexContent":     cset("restriction", "extension"),
		"simpleContent":      cset("restriction", "extension"),
		"sequence":           cset("element", "group", "sequence", "choice", "any"),
		"choice":             cset("element", "group", "sequence", "choice", "any"),
		"all":                cset("element", "group", "any"),
		"group":              cset("sequence", "choice", "all"),
		"attributeGroup":     cset("attribute", "attributeGroup", "anyAttribute"),
		"key":                cset("selector", "field"),
		"keyref":             cset("selector", "field"),
		"unique":             cset("selector", "field"),
		"list":               cset("simpleType"),
		"union":              cset("simpleType"),
		"selector":           cset(),
		"field":              cset(),
		"any":                cset(),
		"anyAttribute":       cset(),
		"openContent":        cset("any"),
		"defaultOpenContent": cset("any"),
		"notation":           cset(),
		// xs:annotation holds only appinfo/documentation (and never another
		// annotation), and the schema-assembly elements hold only an annotation —
		// which is what makes a top-level-only declaration such as xs:notation
		// invalid when it turns up inside one.
		"annotation": {"appinfo": true, "documentation": true},
		"include":    cset(),
		"import":     cset(),
		"schema": cset("include", "import", "redefine", "override", "element", "attribute",
			"notation", "simpleType", "complexType", "group", "attributeGroup",
			"defaultOpenContent"),
		"enumeration":    cset(),
		"pattern":        cset(),
		"whiteSpace":     cset(),
		"length":         cset(),
		"minLength":      cset(),
		"maxLength":      cset(),
		"minInclusive":   cset(),
		"maxInclusive":   cset(),
		"minExclusive":   cset(),
		"maxExclusive":   cset(),
		"totalDigits":    cset(),
		"fractionDigits": cset(),
	}
}

// facetChildren: the constraining facets (plus annotation), for simple-type and
// simpleContent restrictions.
var facetChildren = cset("simpleType", "minExclusive", "minInclusive", "maxExclusive",
	"maxInclusive", "totalDigits", "fractionDigits", "length", "minLength", "maxLength",
	"enumeration", "whiteSpace", "pattern", "assertion", "explicitTimezone")

// derivChildrenByParent gives, per parent element, the allowed children of a
// restriction/extension nested under it.
func derivChildrenByParent() map[string]map[string]map[string]bool {
	return map[string]map[string]map[string]bool{
		"simpleType": {
			"restriction": facetChildren,
		},
		"simpleContent": {
			"restriction": union(facetChildren, cset("attribute", "attributeGroup", "anyAttribute", "assert")),
			"extension":   cset("attribute", "attributeGroup", "anyAttribute", "assert"),
		},
		"complexContent": {
			"restriction": cset("group", "sequence", "choice", "all", "attribute", "attributeGroup", "anyAttribute", "assert", "openContent"),
			"extension":   cset("group", "sequence", "choice", "all", "attribute", "attributeGroup", "anyAttribute", "assert", "openContent"),
		},
	}
}

func union(a, b map[string]bool) map[string]bool {
	m := make(map[string]bool, len(a)+len(b))
	for k := range a {
		m[k] = true
	}
	for k := range b {
		m[k] = true
	}
	return m
}

// ncNameElems are the XSD elements whose @name must be a valid NCName.
var ncNameElems = map[string]bool{
	"element": true, "attribute": true, "simpleType": true, "complexType": true,
	"group": true, "attributeGroup": true, "notation": true,
	"key": true, "keyref": true, "unique": true,
}

// occursValue parses a whiteSpace-collapsed occurrence value, reporting whether
// it is a valid nonNegativeInteger; on overflow it returns a very large sentinel
// (still valid) so the min≤max comparison stays correct.
func occursValue(s string) (int, bool) {
	if !isIntegerLex(s) || s[0] == '-' {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return math.MaxInt >> 3, true
	}
	return n, true
}

// checkOccurs validates the minOccurs/maxOccurs attributes on a particle element:
// minOccurs is a nonNegativeInteger, maxOccurs is a nonNegativeInteger or
// "unbounded", and minOccurs must not exceed maxOccurs.
func checkOccurs(el *xmltree.Node) error {
	minV, maxV := 1, 1
	if v, ok := el.AttrLocal("minOccurs"); ok {
		n, valid := occursValue(applyWhiteSpace("collapse", v))
		if !valid {
			return invalidf(attInvalid, "invalid minOccurs %q", v)
		}
		minV = n
	}
	if v, ok := el.AttrLocal("maxOccurs"); ok {
		switch cv := applyWhiteSpace("collapse", v); cv {
		case "unbounded":
			maxV = math.MaxInt
		default:
			n, valid := occursValue(cv)
			if !valid {
				return invalidf(attInvalid, "invalid maxOccurs %q", v)
			}
			maxV = n
		}
	}
	if minV > maxV {
		return invalidf("p-props-correct.2.1", "minOccurs (%d) exceeds maxOccurs", minV)
	}
	return nil
}

// checkDeclConstraints enforces the syntactic Schema-Representation constraints
// on xs:attribute and xs:element declarations that are independent of the wider
// schema (mutual exclusions between attributes / child type definitions). These
// never fire on a valid schema.
func checkDeclConstraints(el *xmltree.Node, v Version) error {
	has := func(a string) bool { _, ok := el.AttrLocal(a); return ok }
	val := func(a string) string { v, _ := el.AttrLocal(a); return v }
	hasChild := func(local string) bool {
		for _, ch := range el.Children {
			if ch.Kind == xmltree.KindElement && ch.Space() == xsNS && ch.Local() == local {
				return true
			}
		}
		return false
	}
	// An identity constraint is `annotation? selector field+` — exactly one
	// selector, at least one field, selector before every field, and (for keyref)
	// a @refer. A @name is required unless this is the 1.1 @ref form.
	switch el.Local() {
	case "key", "keyref", "unique":
		nSel, nField, sawSel := 0, 0, false
		for _, ch := range el.Children {
			if ch.Kind != xmltree.KindElement || ch.Space() != xsNS {
				continue
			}
			switch ch.Local() {
			case "annotation":
			case "selector":
				if sawSel || nField > 0 {
					return invalidAt(ch, errElementContent, "xs:%s must have exactly one xs:selector, before its fields", el.Local())
				}
				sawSel, nSel = true, nSel+1
			case "field":
				if !sawSel {
					return invalidAt(ch, errElementContent, "xs:%s: xs:field must follow the xs:selector", el.Local())
				}
				nField++
			}
		}
		if !has("ref") {
			if nSel != 1 || nField == 0 {
				rule := errElementContent
				if v == Version11 && has("name") && nSel == 0 {
					rule = "src-identity-constraint.2" // 1.1's schema for schemas lets it be absent, for @ref
				}
				return invalidf(rule, "xs:%s requires one xs:selector followed by at least one xs:field", el.Local())
			}
			if !has("name") {
				return invalidf(v.rule(attMustAppear, "src-identity-constraint.1"), "xs:%s requires a name", el.Local())
			}
			if el.Local() == "keyref" && !has("refer") {
				return invalidf(v.rule(attMustAppear, "src-identity-constraint.3"), "xs:keyref requires a refer")
			}
		}
	}

	// Position-dependent attributes. A top-level declaration is named and has no
	// occurrence or use of its own (checked with its parent, below); a local one
	// is the mirror image.
	topLevel := el.Parent != nil && el.Parent.Kind == xmltree.KindElement &&
		el.Parent.Space() == xsNS &&
		(el.Parent.Local() == "schema" || el.Parent.Local() == "redefine" || el.Parent.Local() == "override")
	switch el.Local() {
	case "simpleType", "complexType", "group", "attributeGroup", "notation":
		if topLevel && !has("name") {
			return invalidf(attMustAppear, "a top-level xs:%s requires a name", el.Local())
		}
	case "element", "attribute":
		if topLevel {
			if !has("name") {
				return invalidf(attMustAppear, "a top-level xs:%s requires a name", el.Local())
			}
		}
	}

	// The particle child of a NAMED model-group definition carries no occurrence
	// of its own — the occurrence belongs to the group reference.
	if el.Local() == "group" && has("name") {
		for _, ch := range el.Children {
			if ch.Kind != xmltree.KindElement || ch.Space() != xsNS {
				continue
			}
			switch ch.Local() {
			case "sequence", "choice", "all":
				if _, ok := ch.AttrLocal("minOccurs"); ok {
					return invalidAt(ch, attNotAllowed, "the content of a named xs:group must not have minOccurs")
				}
				if _, ok := ch.AttrLocal("maxOccurs"); ok {
					return invalidAt(ch, attNotAllowed, "the content of a named xs:group must not have maxOccurs")
				}
			}
		}
	}

	// A reference carries no content of its own: xs:element/xs:attribute/
	// xs:group/xs:attributeGroup with a @ref may hold nothing but an annotation.
	switch el.Local() {
	case "element", "attribute", "group", "attributeGroup":
		if has("ref") {
			for _, ch := range el.Children {
				if ch.Kind == xmltree.KindElement && ch.Space() == xsNS && ch.Local() != "annotation" {
					return invalidAt(ch, refContentRule(el.Local()), "xs:%s with a ref must not have %s children", el.Local(), ch.Local())
				}
			}
		}
	}

	// An element/attribute may hold at most one inline type definition.
	if el.Local() == "attribute" || el.Local() == "element" {
		types := 0
		for _, ch := range el.Children {
			if ch.Kind == xmltree.KindElement && ch.Space() == xsNS &&
				(ch.Local() == "simpleType" || ch.Local() == "complexType") {
				types++
			}
		}
		if types > 1 {
			return invalidf(errElementContent, "xs:%s may have at most one inline type definition", el.Local())
		}
	}
	switch el.Local() {
	case "complexType", "restriction", "extension", "group", "attributeGroup":
		groups, anyAttrs, seenAttr, seenAnyAttr := 0, 0, false, false
		for _, ch := range el.Children {
			if ch.Kind != xmltree.KindElement || ch.Space() != xsNS {
				continue
			}
			switch ch.Local() {
			case "group", "all", "choice", "sequence":
				groups++
				// The content model must precede attribute declarations.
				if seenAttr {
					return invalidAt(ch, errElementContent, "model group must come before attributes in xs:%s", el.Local())
				}
			case "anyAttribute":
				anyAttrs++
				seenAttr = true
				seenAnyAttr = true
			case "attribute", "attributeGroup":
				seenAttr = true
				// The attribute wildcard must be the last of the attribute uses.
				if seenAnyAttr {
					return invalidAt(ch, errElementContent, "anyAttribute must be the last attribute in xs:%s", el.Local())
				}
			}
		}
		// A complex type / derivation body admits at most one model-group particle
		// (the content model) and at most one attribute wildcard.
		if groups > 1 {
			return invalidf(errElementContent, "xs:%s has more than one model-group child", el.Local())
		}
		if anyAttrs > 1 {
			return invalidf(errElementContent, "xs:%s has more than one anyAttribute", el.Local())
		}
	}
	// Every named schema component's name must be a valid NCName. (Top-level names
	// are re-checked in the loader; this also covers local/anonymous decls.)
	if name, ok := el.AttrLocal("name"); ok && ncNameElems[el.Local()] {
		if !isNCName(applyWhiteSpace("collapse", name)) {
			return invalidf(attInvalid, "invalid name %q for xs:%s", name, el.Local())
		}
	}
	// An inline type definition (a simpleType nested in restriction/list/union, or a
	// complexType nested in an element) must be anonymous.
	if _, hasName := el.AttrLocal("name"); hasName && el.Parent != nil && el.Parent.Space() == xsNS {
		pl := el.Parent.Local()
		if el.Local() == "simpleType" && (pl == "restriction" || pl == "list" || pl == "union") ||
			el.Local() == "complexType" && pl == "element" {
			return invalidf(attNotAllowed, "an inline xs:%s must not have a name", el.Local())
		}
	}
	switch el.Local() {
	case "all":
		// cos-all-limited: an xs:all has minOccurs 0/1, maxOccurs 1, and (1.0 only)
		// each of its member particles has maxOccurs ≤ 1. XSD 1.1 drops the member
		// restriction — a member may repeat, and xs:any / a group ref to another
		// xs:all may appear alongside the element members.
		if a, ok := el.AttrLocal("maxOccurs"); ok {
			switch applyWhiteSpace("collapse", a) {
			case "1":
			case "0":
				// XSD 1.1 allows maxOccurs="0" on xs:all (mgO001/mgO018).
				if v == Version10 {
					return invalidf(attInvalid, "xs:all must have maxOccurs=1")
				}
			default:
				return invalidf(attInvalid, "xs:all must have maxOccurs=1")
			}
		}
		if v == Version10 {
			for _, ch := range el.Children {
				if ch.Kind != xmltree.KindElement || ch.Space() != xsNS || ch.Local() != "element" {
					continue
				}
				if a, ok := ch.AttrLocal("maxOccurs"); ok {
					switch applyWhiteSpace("collapse", a) {
					case "0", "1":
					default:
						return invalidAt(ch, "cos-all-limited.2", "a member of xs:all must have maxOccurs 0 or 1")
					}
				}
			}
		}
	case "appinfo", "documentation":
		// @source is typed xs:anyURI — under 1.0 it must be an RFC 2396 URI
		// reference (anyURI_a001; @public stays out, it is xs:token per errata).
		if v == Version10 {
			if src, ok := el.AttrLocal("source"); ok {
				if !validAnyURI10(applyWhiteSpace("collapse", src)) {
					return invalidf(attInvalid, "invalid anyURI %q for @source", src)
				}
			}
		}
	case "openContent", "defaultOpenContent":
		// S4S consistency of @mode with the xs:any child: mode="none" forbids
		// it (open036, spec bug 7069), any other mode requires it (s3_4_1si01s),
		// and defaultOpenContent has no "none" at all.
		mode := "interleave"
		if m, ok := el.AttrLocal("mode"); ok {
			mode = applyWhiteSpace("collapse", m)
		}
		switch mode {
		case "none", "interleave", "suffix":
		default:
			return invalidf(attInvalid, "invalid xs:%s mode %q", el.Local(), mode)
		}
		if el.Local() == "defaultOpenContent" && mode == "none" {
			return invalidf(attInvalid, "xs:defaultOpenContent mode may not be \"none\"")
		}
		hasAny := false
		for _, ch := range el.Children {
			if isXS(ch, "any") {
				hasAny = true
			}
		}
		if mode == "none" && hasAny {
			return invalidf("src-ct.4", "xs:openContent with mode=\"none\" must not have an xs:any child")
		}
		if mode != "none" && !hasAny {
			return invalidf(openContentRule(el.Local()), "xs:%s with mode=%q requires an xs:any child", el.Local(), mode)
		}
		// Inside a complexContent RESTRICTION an openContent needs a particle
		// sibling to attach to (spec bug 16786, complex018); extensions are
		// exempt (s3_4_1si06 — the base supplies their particle).
		if el.Local() == "openContent" && el.Parent != nil && isXS(el.Parent, "restriction") {
			hasParticle := false
			for _, sib := range el.Parent.Children {
				if isXS(sib, "group") || isXS(sib, "sequence") || isXS(sib, "choice") || isXS(sib, "all") {
					hasParticle = true
					break
				}
			}
			if !hasParticle {
				return invalidf(errElementContent, "xs:openContent in a restriction requires a sibling particle")
			}
		}
		// The open-content xs:any is not a particle: it admits no occurrence
		// attributes (bug 15618, open048).
		for _, ch := range el.Children {
			if !isXS(ch, "any") {
				continue
			}
			if _, has := ch.AttrLocal("minOccurs"); has {
				return invalidAt(ch, attNotAllowed, "minOccurs is not allowed on an open-content xs:any")
			}
			if _, has := ch.AttrLocal("maxOccurs"); has {
				return invalidAt(ch, attNotAllowed, "maxOccurs is not allowed on an open-content xs:any")
			}
		}
	case "simpleType", "simpleContent":
		// A simple-type (or simpleContent) restriction must not derive from
		// xs:anySimpleType or xs:anyType (the ur-types cannot be a simple-type
		// base; stZ010).
		for _, ch := range el.Children {
			if !isXS(ch, "restriction") {
				continue
			}
			if b, ok := ch.AttrLocal("base"); ok {
				switch resolveQName(ch, b) {
				case xname{xsNS, "anyType"}:
					// simpleContent may restrict xs:anyType — mixed with an
					// emptiable particle — when the restriction carries its
					// own <simpleType> (XSD 1.0 src-ct.2.1.2/2.2; 1.1
					// derivation-ok-restriction 2.1).
					if el.Local() == "simpleContent" && firstXSChild(ch, "simpleType") != nil {
						break
					}
					return invalidAt(ch, urBaseRule(el.Local(), v), "a simpleType cannot restrict %s", b)
				case xname{xsNS, "anySimpleType"}:
					return invalidAt(ch, urBaseRule(el.Local(), v), "a simpleType cannot restrict %s", b)
				case xname{xsNS, "anyAtomicType"}:
					// 1.1 Part 2 §3.4.1: anyAtomicType may not be the base of a
					// user-defined restriction (simple051); it stays usable as
					// an element/attribute type (simple050).
					if v != Version10 {
						return invalidAt(ch, urBaseRule(el.Local(), v), "a simpleType cannot restrict %s", b)
					}
				}
			}
		}
	case "schema", "redefine", "override":
		// A top-level element/attribute/group/attributeGroup is a global
		// definition: it must carry a name (not a ref), and the local-only
		// attributes minOccurs/maxOccurs/form do not apply to it.
		// xs:defaultOpenContent additionally belongs to the schema PROLOG: it
		// must precede every component declaration (s3_4_1si02s).
		seenComponent, seenDefault := false, false
		for _, ch := range el.Children {
			if ch.Kind != xmltree.KindElement || ch.Space() != xsNS {
				continue
			}
			switch ch.Local() {
			case "element", "attribute", "notation", "simpleType", "complexType", "group", "attributeGroup":
				seenComponent = true
			case "include", "import", "redefine", "override":
				if seenComponent || seenDefault {
					return invalidAt(ch, errElementContent, "xs:%s must precede the schema's component declarations", ch.Local())
				}
			case "defaultOpenContent":
				if seenDefault {
					return invalidAt(ch, errElementContent, "xs:schema may have at most one xs:defaultOpenContent")
				}
				seenDefault = true
				if seenComponent {
					return invalidAt(ch, errElementContent, "xs:defaultOpenContent must precede the schema's component declarations")
				}
			}
			switch ch.Local() {
			case "element", "attribute", "group", "attributeGroup":
				if _, ok := ch.AttrLocal("ref"); ok {
					return invalidAt(ch, attNotAllowed, "a top-level xs:%s must be a definition, not a ref", ch.Local())
				}
				if _, ok := ch.AttrLocal("minOccurs"); ok {
					return invalidAt(ch, attNotAllowed, "minOccurs is not allowed on a top-level xs:%s", ch.Local())
				}
				if _, ok := ch.AttrLocal("maxOccurs"); ok {
					return invalidAt(ch, attNotAllowed, "maxOccurs is not allowed on a top-level xs:%s", ch.Local())
				}
				if ch.Local() == "element" || ch.Local() == "attribute" {
					if _, ok := ch.AttrLocal("form"); ok {
						return invalidAt(ch, attNotAllowed, "form is not allowed on a top-level xs:%s", ch.Local())
					}
				}
				if ch.Local() == "attribute" {
					if _, ok := ch.AttrLocal("use"); ok {
						return invalidAt(ch, attNotAllowed, "use is not allowed on a top-level attribute")
					}
				}
			}
		}
	}
	switch el.Local() {
	case "attribute":
		hasRef := has("ref")
		hasType := has("type")
		hasST := hasChild("simpleType")
		if has("default") && has("fixed") {
			return invalidf("src-attribute.1", "xs:attribute has both default and fixed")
		}
		if hasRef && (hasType || has("form") || has("name") || hasST) {
			rule := "src-attribute.3.2"
			if has("name") {
				rule = "src-attribute.3.1"
			}
			return invalidf(rule, "xs:attribute ref is not compatible with name/type/form/simpleType")
		}
		if hasType && hasST {
			return invalidf("src-attribute.4", "xs:attribute has both a type attribute and a simpleType child")
		}
		if has("default") {
			switch val("use") {
			case "required", "prohibited":
				return invalidf("src-attribute.2", "xs:attribute default requires use=optional")
			}
		}
		if has("targetNamespace") && has("form") {
			return invalidf("src-attribute.6.2", "xs:attribute has both targetNamespace and form")
		}
		if n := val("name"); n == "xmlns" {
			return invalidf("no-xmlns", "an attribute declaration must not be named xmlns")
		}
	case "alternative":
		n := 0
		for _, is := range []bool{has("type"), hasChild("simpleType"), hasChild("complexType")} {
			if is {
				n++
			}
		}
		if n != 1 {
			return invalidf("src-ta", "xs:alternative must have either a type attribute or one inline type")
		}
	case "whiteSpace":
		switch applyWhiteSpace("collapse", val("value")) {
		case "preserve", "replace", "collapse":
		default:
			return invalidf(attInvalid, "facet xs:whiteSpace has an invalid value %q", val("value"))
		}
	case "element":
		if has("targetNamespace") && has("form") {
			return invalidf("src-element.4.2", "xs:element has both targetNamespace and form")
		}
		if has("default") && has("fixed") {
			return invalidf("src-element.1", "xs:element has both default and fixed")
		}
		if has("ref") {
			for _, a := range []string{"name", "type", "form", "nillable", "block",
				"final", "abstract", "substitutionGroup", "default", "fixed"} {
				if has(a) {
					rule := "src-element.2.2"
					if a == "name" {
						rule = "src-element.2.1"
					}
					return invalidf(rule, "xs:element ref is not compatible with %s", a)
				}
			}
		}
		if has("type") && (hasChild("simpleType") || hasChild("complexType")) {
			return invalidf("src-element.3", "xs:element has both a type attribute and an inline type")
		}
		// abstract/final/substitutionGroup are only permitted on a global (top-level)
		// element declaration.
		if p := el.Parent; !isTopLevelParent(p) {
			for _, a := range []string{"abstract", "final", "substitutionGroup"} {
				if has(a) {
					return invalidf(attNotAllowed, "%s is not allowed on a local element", a)
				}
			}
		}
	}
	return nil
}

// isTopLevelParent reports whether p is an xs:schema/redefine/override element
// (so a component directly under it is a global definition).
func isTopLevelParent(p *xmltree.Node) bool {
	if p == nil || p.Space() != xsNS {
		return false
	}
	switch p.Local() {
	case "schema", "redefine", "override":
		return true
	}
	return false
}

// errElementContent is the code of a misplaced or repeated child element, as
// Xerces names the schema-for-schemas content-model violation.
const errElementContent = "s4s-elt-invalid-content.1"

// checkContentGrammar enforces, for the containers of a type's content, the
// part of the schema-for-schemas content model that the allowed-children sets
// cannot say: how many of which children, and which ones exclude each other.
//
//	complexType:    annotation?, (simpleContent | complexContent |
//	                (openContent?, (group|all|choice|sequence)?,
//	                 (attribute|attributeGroup)*, anyAttribute?, assert*))
//	simpleContent,
//	complexContent: annotation?, (restriction | extension)
//
// The ORDER inside the third alternative is not checked here (the particle
// before the attributes and anyAttribute last are enforced where the type is
// built); the point is that no child is accepted and then ignored, as an
// xs:assert or xs:openContent beside xs:simpleContent used to be. XSD 1.0 has
// no assert/openContent; they are refused before this runs.
func checkContentGrammar(el *xmltree.Node) error {
	switch el.Local() {
	case "complexType":
		return checkComplexTypeContent(el)
	case "simpleContent", "complexContent":
		var body *xmltree.Node
		for _, ch := range el.Children {
			if !isXS(ch, "restriction") && !isXS(ch, "extension") {
				continue
			}
			if body != nil {
				return invalidAt(ch, errElementContent,
					"xs:%s must contain exactly one of xs:restriction and xs:extension (a second, xs:%s, is not allowed)", el.Local(), ch.Local())
			}
			body = ch
		}
		if body == nil {
			return invalidAt(el, errElementContent,
				"xs:%s must contain xs:restriction or xs:extension", el.Local())
		}
	}
	return nil
}

func checkComplexTypeContent(el *xmltree.Node) error {
	var model, openContent, particle *xmltree.Node // simple/complexContent; the implicit-model parts
	for _, ch := range el.Children {
		if !isXSElement(ch) {
			continue
		}
		switch ch.Local() {
		case "simpleContent", "complexContent":
			if model != nil {
				return invalidAt(ch, errElementContent,
					"xs:complexType may have only one of xs:simpleContent and xs:complexContent (a second, xs:%s, is not allowed)", ch.Local())
			}
			model = ch
		case "openContent":
			if openContent != nil {
				return invalidAt(ch, errElementContent, "xs:complexType may have at most one xs:openContent")
			}
			openContent = ch
		case "group", "all", "choice", "sequence":
			if particle != nil {
				return invalidAt(ch, errElementContent, "xs:complexType may have at most one model group (a second, xs:%s, is not allowed)", ch.Local())
			}
			particle = ch
		}
	}
	if model == nil {
		return nil
	}
	for _, ch := range el.Children {
		if !isXSElement(ch) || ch == model || ch.Local() == "annotation" {
			continue
		}
		return invalidAt(ch, errElementContent,
			"xs:%s is not allowed in an xs:complexType with xs:%s (put it inside the xs:restriction or xs:extension)", ch.Local(), model.Local())
	}
	return nil
}

// validateSchemaAttrs walks el and every descendant XSD element, rejecting an
// unqualified attribute that the element's grammar does not allow, a child the
// grammar does not allow, and the content arrangements checked by
// checkContentGrammar. An error leaves with the line and column of the
// element it concerns.
func validateSchemaAttrs(el *xmltree.Node, v Version) error {
	if err := checkSchemaElement(el, v); err != nil {
		return locateSchemaError(err, el)
	}
	if el.Kind == xmltree.KindElement && el.Space() == xsNS &&
		(el.Local() == "appinfo" || el.Local() == "documentation") {
		return nil // arbitrary content — nothing below is schema grammar
	}
	for _, ch := range el.Children {
		if err := validateSchemaAttrs(ch, v); err != nil {
			return err
		}
	}
	return nil
}

// locateSchemaError gives a schema error that has no position yet the line and
// column of el.
func locateSchemaError(err error, el *xmltree.Node) error {
	if e, ok := err.(*Error); ok && el != nil && e.Line == 0 && e.Col == 0 {
		e.Line, e.Col, e.at = int(el.Line), int(el.Col), el
	}
	return err
}

// locate, deferred by a function that builds the component of el, gives the
// error it returns el's position, unless one further in has done so.
func locate(err *error, el *xmltree.Node) {
	if *err != nil {
		*err = locateSchemaError(*err, el)
	}
}

// invalidAt is invalidf for an error about node n itself.
func invalidAt(n *xmltree.Node, code, format string, args ...any) *Error {
	e := invalidf(code, format, args...)
	if n != nil {
		e.Line, e.Col, e.at = int(n.Line), int(n.Col), n
	}
	return e
}

// checkSchemaElement runs the checks that concern el alone (its attributes and
// its direct children).
func checkSchemaElement(el *xmltree.Node, v Version) error {
	if el.Kind == xmltree.KindElement && el.Space() == xsNS {
		spec := schemaElems[el.Local()]
		if spec.attrs != nil {
			for _, a := range el.Attrs {
				if a.Space() != "" {
					continue // foreign / xsi:* attributes are permitted
				}
				is := spec.attrs[a.Local()]
				if is&attrAllowed == 0 {
					return invalidf(attNotAllowed, "attribute %q is not allowed on xs:%s%s", a.Local(), el.Local(), attrHint(spec, a.Local()))
				}
				if is&attrOnly11 != 0 && v == Version10 {
					return invalidAt(el, attNotAllowed, "attribute %q of xs:%s is not allowed in XSD 1.0", a.Local(), el.Local())
				}
				if is&attrGlobal != 0 && !isTopLevelParent(el.Parent) {
					return invalidAt(el, attNotAllowed, "attribute %q is not allowed on a local xs:complexType", a.Local())
				}
				if is&attrQName != 0 {
					if q, bad := unboundPrefix(el, a); bad {
						return invalidAt(el, "src-resolve", "undefined namespace prefix in %q", q)
					}
				}
			}
		}
		if lang, ok := el.Attr(xmlNS, "lang"); ok && !xpath.IsLanguage(lang) {
			return invalidf(attInvalid, "xml:lang %q is not a valid xs:language", lang)
		}
		// The schema-for-schemas gives component elements element-only content:
		// no character data and no foreign-namespace children anywhere except
		// inside xs:appinfo / xs:documentation (notatG001/002/003).
		if el.Local() != "appinfo" && el.Local() != "documentation" {
			for _, ch := range el.Children {
				if ch.Kind == xmltree.KindText && xmltree.TrimSpace(ch.Value) != "" {
					return invalidAt(ch, eltCharacter, "character data is not allowed inside xs:%s", el.Local())
				}
				if ch.Kind == xmltree.KindElement && ch.Space() != xsNS {
					return invalidAt(ch, errElementContent, "element {%s}%s is not allowed inside xs:%s", ch.Space(), ch.Local(), el.Local())
				}
			}
		}
		if allowedCh := spec.children; allowedCh != nil {
			for _, ch := range el.Children {
				if ch.Kind != xmltree.KindElement || ch.Space() != xsNS {
					continue // text / foreign elements handled elsewhere
				}
				if v == Version10 && el.Local() == "all" && (ch.Local() == "any" || ch.Local() == "group") {
					return invalidAt(ch, errElementContent, "an XSD 1.0 xs:all group may contain only element declarations")
				}
				if v == Version10 && xsd11OnlyElements[ch.Local()] {
					return invalidAt(ch, errElementContent, "xs:%s is an XSD 1.1 construct (not valid in a 1.0 schema)", ch.Local())
				}
				if !allowedCh[ch.Local()] {
					return invalidAt(ch, errElementContent, "element xs:%s is not allowed inside xs:%s%s", ch.Local(), el.Local(), elementHint(allowedCh, ch.Local()))
				}
			}
		}
		if el.Local() == "element" {
			// Grammar order: annotation?, (simpleType|complexType)?, then the
			// identity constraints — a type AFTER unique/key/keyref is invalid
			// (idZ003).
			seenIC := false
			for _, ch := range el.Children {
				if ch.Kind != xmltree.KindElement || ch.Space() != xsNS {
					continue
				}
				switch ch.Local() {
				case "unique", "key", "keyref":
					seenIC = true
				case "simpleType", "complexType":
					if seenIC {
						return invalidAt(ch, errElementContent, "xs:%s must precede the identity constraints of xs:element", ch.Local())
					}
				}
			}
		}
		// Every component element admits at most one xs:annotation, and it must be
		// the first child. Only xs:schema / xs:redefine / xs:override may carry
		// several annotations interspersed with their other children.
		switch el.Local() {
		case "schema", "redefine", "override":
			// several annotations allowed, interspersed
		case "appinfo", "documentation":
			// arbitrary content — a nested xs:annotation here is just data
		default:
			seenOther, annots := false, 0
			for _, ch := range el.Children {
				if ch.Kind != xmltree.KindElement || ch.Space() != xsNS {
					continue
				}
				if ch.Local() == "annotation" {
					if annots++; annots > 1 {
						return invalidAt(ch, errElementContent, "xs:%s may have at most one xs:annotation", el.Local())
					}
					if seenOther {
						return invalidAt(ch, errElementContent, "xs:annotation must be the first child of xs:%s", el.Local())
					}
				} else {
					seenOther = true
				}
			}
		}
		if err := checkContentGrammar(el); err != nil {
			return err
		}
		if err := checkOccurs(el); err != nil {
			return err
		}
		if err := checkDeclConstraints(el, v); err != nil {
			return err
		}
		// restriction/extension children depend on their context (simple type vs
		// simpleContent vs complexContent), so validate them from the parent.
		if allowedD := spec.derivation; allowedD != nil {
			for _, body := range el.Children {
				if !isXS(body, "restriction") && !isXS(body, "extension") {
					continue
				}
				allowed := allowedD[body.Local()]
				for _, ch := range body.Children {
					if ch.Kind != xmltree.KindElement || ch.Space() != xsNS {
						continue
					}
					if !allowed[ch.Local()] {
						return invalidAt(ch, errElementContent, "element xs:%s is not allowed inside xs:%s", ch.Local(), body.Local())
					}
					if v == Version10 && xsd11OnlyElements[ch.Local()] {
						return invalidAt(ch, errElementContent, "xs:%s is an XSD 1.1 construct (not valid in a 1.0 schema)", ch.Local())
					}
				}
			}
		}
		if spec.facet {
			if _, ok := el.AttrLocal("value"); !ok {
				return invalidAt(el, attMustAppear, "xs:%s requires a value", el.Local())
			}
		}
		return checkContentOrder(el)
	}
	return nil
}

// isXSElement reports whether n is an element of the XSD namespace.
func isXSElement(n *xmltree.Node) bool {
	return n.Kind == xmltree.KindElement && n.Space() == xsNS
}

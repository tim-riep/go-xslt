package xslt

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// Static validation of XSLT-namespace elements: allowed/required attributes
// (XTSE0090/XTSE0010), attribute values (XTSE0020), and content models
// (XTSE0010). Only elements listed in xsltElemSpecs are checked, so unknown
// (future/extension) elements are never falsely rejected.

// vSpec describes the static shape of one XSLT element.
type vSpec struct {
	attrs    string // space-separated allowed no-namespace attributes ("" = none beyond standard)
	required string // space-separated required attributes
	children string // content model: "" = unchecked, "empty", or a space-separated child whitelist
	noText   bool   // non-whitespace text content is not allowed
	sheet    bool   // the element a module begins with

	once         sync.Once
	id           uint8    // its place in an elemSet
	attrList     []string // attrs taken apart, and children
	kidSet       elemSet
	requiredList []string

	// What the tables below say of the element.
	parents         *elemSet // vAllowedParents
	bools, boolAVTs []string // vBoolAttrs, vBoolAVTAttrs
	qname, reserved bool     // vQNameAttrs (@name in every case), vReservedNSNames
	selectExcl      *vSelectRule
	selectKids      elemSet       // selectExcl.allowedKids
	tokens          []vTokenAttr  // vTokenAttrs
	steps           []contentStep // contentSummaries

	// Which attributes of attrList the lists above are about, bit by bit (a
	// name the list does not have is no error of these, but of XTSE0090).
	schema64                                                    uint64 // type and validation
	empty                                                       bool   // children is "empty"
	special                                                     uint8  // specialElems
	required64, bools64, boolAVTs64, tokens64, name64, select64 uint64
}

// bit is the place in the list of the element's own attributes of the one named
// local, as a bit, 0 if it has none of that name.
func (s *vSpec) bit(local string) uint64 {
	for i, a := range s.attrList {
		if a == local {
			return 1 << i
		}
	}
	return 0
}

// bitsOf are the bits of several.
func (s *vSpec) bitsOf(names []string) uint64 {
	var bits uint64
	for _, n := range names {
		bits |= s.bit(n)
	}
	return bits
}

// elemSet is a set of XSLT elements, by the id of their vSpec.
type elemSet [2]uint64

func (e *elemSet) add(id uint8)      { e[id>>6&1] |= 1 << (id & 63) }
func (e *elemSet) has(id uint8) bool { return e[id>>6&1]&(1<<(id&63)) != 0 }

// within reports whether every element of e is in o.
func (e *elemSet) within(o *elemSet) bool { return e[0]&^o[0]|e[1]&^o[1] == 0 }

// elemSetOf is the set of the elements with these names; one that is not in the
// table is none of any set.
func elemSetOf(names map[string]bool) (e elemSet) {
	for n := range names {
		if spec := xsltElemSpecs[n]; spec != nil {
			e.add(spec.id)
		}
	}
	return e
}

// notXSLT and unknownXSLT stand for the vSpec of an element of another
// namespace, and of one that XSLT does not have.
var notXSLT, unknownXSLT = &vSpec{id: 0}, &vSpec{id: 1}

// specCache finds the vSpec of an element. The elements of a module share their
// names, so nearly every one is found by the address of its name.
type specCache [64]struct {
	name *xmltree.Name
	spec *vSpec
}

func (c *specCache) of(el *xmltree.Node) *vSpec {
	n := el.NameRef
	if n == nil || len(n.Local) == 0 {
		return notXSLT
	}
	e := &c[(int(n.Local[0])+int(n.Local[len(n.Local)-1])*5+len(n.Local)*3)&63]
	if e.name != n {
		e.name, e.spec = n, notXSLT
		if n.Space == NS {
			if e.spec = xsltElemSpecs[n.Local]; e.spec == nil {
				e.spec = unknownXSLT
			} else {
				e.spec.prepare(n.Local)
			}
		}
	}
	return e.spec
}

// strange is the first element child of el that is not in the set.
func (c *specCache) strange(el *xmltree.Node, set *elemSet) *xmltree.Node {
	for _, ch := range el.Children {
		if ch.Kind == xmltree.KindElement && !set.has(c.of(ch).id) {
			return ch
		}
	}
	return el
}

// parentOf is the vSpec of el's parent, notXSLT without a parent element.
func (c *specCache) parentOf(el *xmltree.Node) *vSpec {
	if p := el.Parent; p != nil && p.Kind == xmltree.KindElement {
		return c.of(p)
	}
	return notXSLT
}

// vStdAttrs are the standard attributes permitted on every XSLT element.
var vStdAttrs = map[string]bool{
	"version": true, "exclude-result-prefixes": true, "extension-element-prefixes": true,
	"xpath-default-namespace": true, "expand-text": true, "default-collation": true,
	"use-when": true, "default-validation": true, "default-mode": true,
}

// elemTables is done by the first validation of a program.
var elemTables sync.Once

// makeElemTables gives every element its id. What the tables say of one is taken
// apart when the first of its name is met (vSpec.prepare).
func makeElemTables() {
	for i, name := range slices.Sorted(maps.Keys(xsltElemSpecs)) {
		xsltElemSpecs[name].id = uint8(i) + 2
	}
	sequence := elemSetOf(sequenceInstructions)
	sequence.add(notXSLT.id)
	sequence.add(unknownXSLT.id)
	bodySteps[0].set = sequence
}

// prepare takes the lists of the tables apart for the element called name.
func (spec *vSpec) prepare(name string) {
	spec.once.Do(func() {
		spec.attrList, spec.kidSet = xmltree.Fields(spec.attrs), elemSetOf(fieldSet(spec.children))
		spec.requiredList = xmltree.Fields(spec.required)
		if parents := vAllowedParents[name]; parents != nil {
			set := elemSetOf(parents)
			spec.parents = &set
		}
		spec.bools, spec.boolAVTs = slices.Sorted(maps.Keys(vBoolAttrs[name])), slices.Sorted(maps.Keys(vBoolAVTAttrs[name]))
		spec.qname, spec.reserved = vQNameAttrs[name], vReservedNSNames[name]
		if rule, ok := vSelectExcl[name]; ok {
			spec.selectExcl, spec.selectKids = &rule, elemSetOf(rule.allowedKids)
		}
		spec.tokens = vTokenAttrs[name]
		for i := range spec.tokens {
			spec.tokens64 |= spec.bit(spec.tokens[i].name)
		}
		// (Of the required attributes only @version of a stylesheet is not
		// one of the element's own.)
		spec.required64, spec.bools64, spec.boolAVTs64 = spec.bitsOf(spec.requiredList), spec.bitsOf(spec.bools), spec.bitsOf(spec.boolAVTs)
		spec.schema64 = spec.bit("type") | spec.bit("validation")
		spec.empty, spec.special = spec.children == "empty", specialElems[name]
		spec.name64, spec.select64 = spec.bit("name"), spec.bit("select")
		if sum, ok := contentSummaries[name]; ok {
			spec.steps = parseContentSummary(sum)
		} else if spec.children == "" && name != "stylesheet" && name != "transform" && name != "package" {
			spec.steps = bodySteps
		}
	})
}

var xsltElemSpecs = map[string]*vSpec{
	"stylesheet": {sheet: true, attrs: "id input-type-annotations", required: "version"},
	"transform":  {sheet: true, attrs: "id input-type-annotations", required: "version"},
	// xsl:package is accepted as a module root (compile.go); @name /
	// @package-version / @declared-modes are the three attributes it has
	// beyond xsl:stylesheet's.
	"package": {sheet: true, attrs: "id input-type-annotations name package-version declared-modes", required: "version"},
	// xsl:use-package and its two children (XSLT 3.0 §3.5). xsl:use-package is
	// consumed by gatherModules, which splices the named library package in at
	// lower import precedence; xsl:override's declarations join the USING
	// module, and xsl:accept only adjusts accepted visibility.
	"use-package": {attrs: "name package-version", required: "name", children: "accept override", noText: true},
	"accept":      {attrs: "component names visibility", required: "component names visibility", children: "empty", noText: true},
	"expose":      {attrs: "component names visibility", required: "component names visibility", children: "empty", noText: true},
	"override":    {children: "template function variable param attribute-set", noText: true},

	"template":        {attrs: "match name priority mode as visibility"},
	"apply-templates": {attrs: "select mode", children: "sort with-param", noText: true},
	"apply-imports":   {attrs: "", children: "with-param", noText: true},
	"next-match":      {attrs: "", children: "with-param fallback", noText: true},
	"call-template":   {attrs: "name", required: "name", children: "with-param", noText: true},

	"for-each": {attrs: "select", required: "select"},
	"for-each-group": {attrs: "select group-by group-adjacent group-starting-with " +
		"group-ending-with collation composite bind-group bind-grouping-key", required: "select"},
	"if":        {attrs: "test", required: "test"},
	"choose":    {attrs: "", children: "when otherwise", noText: true},
	"when":      {attrs: "test", required: "test"},
	"otherwise": {attrs: ""},

	"value-of": {attrs: "select separator disable-output-escaping"},
	"copy-of":  {attrs: "select copy-accumulators copy-namespaces type validation", required: "select", children: "empty", noText: true},
	"copy":     {attrs: "select copy-namespaces inherit-namespaces use-attribute-sets type validation"},
	"text":     {attrs: "disable-output-escaping", children: "empty"},
	"sequence": {attrs: "select"},

	"variable":   {attrs: "name select as static visibility", required: "name"},
	"param":      {attrs: "name select as required tunnel static", required: "name"},
	"with-param": {attrs: "name select as tunnel", required: "name"},

	"attribute":              {attrs: "name namespace select separator type validation", required: "name"},
	"element":                {attrs: "name namespace inherit-namespaces use-attribute-sets type validation", required: "name"},
	"attribute-set":          {attrs: "name use-attribute-sets visibility streamable", required: "name", children: "attribute", noText: true},
	"namespace":              {attrs: "name select", required: "name"},
	"comment":                {attrs: "select"},
	"processing-instruction": {attrs: "name select", required: "name"},
	"document":               {attrs: "validation type"},

	"sort": {attrs: "select lang order collation stable case-order data-type"},

	"key": {attrs: "name match use composite collation", required: "name match"},
	"decimal-format": {attrs: "name decimal-separator grouping-separator infinity minus-sign " +
		"exponent-separator NaN percent per-mille zero-digit digit pattern-separator",
		children: "empty", noText: true},
	"import":         {attrs: "href", required: "href", children: "empty", noText: true},
	"include":        {attrs: "href", required: "href", children: "empty", noText: true},
	"strip-space":    {attrs: "elements", required: "elements", children: "empty", noText: true},
	"preserve-space": {attrs: "elements", required: "elements", children: "empty", noText: true},
	"output": {attrs: "name method allow-duplicate-names build-tree byte-order-mark " +
		"cdata-section-elements doctype-public doctype-system encoding escape-uri-attributes " +
		"html-version include-content-type indent item-separator json-node-output-method " +
		"media-type normalization-form omit-xml-declaration parameter-document standalone " +
		"suppress-indentation undeclare-prefixes use-character-maps version",
		children: "empty", noText: true},
	"namespace-alias":  {attrs: "stylesheet-prefix result-prefix", required: "stylesheet-prefix result-prefix", children: "empty", noText: true},
	"character-map":    {attrs: "name use-character-maps", required: "name", children: "output-character", noText: true},
	"output-character": {attrs: "character string", required: "character string", children: "empty", noText: true},

	"number": {attrs: "value select level count from format lang letter-value ordinal " +
		"start-at grouping-separator grouping-size", children: "empty", noText: true},
	"message": {attrs: "select terminate error-code"},
	"assert":  {attrs: "test select error-code", required: "test"},

	"function": {attrs: "name as visibility override override-extension-function cache " +
		"new-each-time identity-sensitive streamability", required: "name"},

	"analyze-string":         {attrs: "select regex flags", required: "select regex", children: "matching-substring non-matching-substring fallback", noText: true},
	"matching-substring":     {attrs: ""},
	"non-matching-substring": {attrs: ""},
	"fallback":               {attrs: ""},
	"where-populated":        {attrs: ""},
	"fork":                   {attrs: "", children: "sequence for-each-group fallback", noText: true},
	"on-empty":               {attrs: "select"},
	"on-non-empty":           {attrs: "select"},
	"iterate":                {attrs: "select", required: "select"},
	"next-iteration":         {attrs: "", children: "with-param", noText: true},
	"break":                  {attrs: "select"},
	"on-completion":          {attrs: "select"},
	"try":                    {attrs: "select rollback-output"},
	"catch":                  {attrs: "errors select"},
	"perform-sort":           {attrs: "select"},
	"merge":                  {attrs: "", children: "merge-source merge-action fallback", noText: true},
	"merge-source": {attrs: "name for-each-item for-each-source select streamable use-accumulators " +
		"sort-before-merge validation type", required: "select", children: "merge-key", noText: true},
	"merge-action": {attrs: ""},
	"merge-key":    {attrs: "select lang order collation case-order data-type"},
	"mode": {attrs: "name streamable use-accumulators on-no-match on-multiple-match " +
		"warning-on-no-match warning-on-multiple-match typed visibility", children: "empty", noText: true},
	"accumulator":      {attrs: "name initial-value as streamable visibility", required: "name initial-value", children: "accumulator-rule", noText: true},
	"accumulator-rule": {attrs: "match phase select", required: "match"},
	"source-document":  {attrs: "href streamable use-accumulators validation type", required: "href"},
	"result-document": {attrs: "format href validation type method allow-duplicate-names " +
		"build-tree byte-order-mark cdata-section-elements doctype-public doctype-system " +
		"encoding escape-uri-attributes html-version include-content-type indent " +
		"item-separator json-node-output-method media-type normalization-form " +
		"omit-xml-declaration output-version parameter-document standalone " +
		"suppress-indentation undeclare-prefixes use-character-maps version"},
	"map":       {attrs: ""},
	"map-entry": {attrs: "key select", required: "key"},
	"evaluate": {attrs: "xpath as base-uri with-params context-item namespace-context " +
		"schema-aware", required: "xpath"},
	"global-context-item": {attrs: "as use", children: "empty", noText: true},
	"context-item":        {attrs: "as use", children: "empty", noText: true},
	"import-schema":       {attrs: "namespace schema-location"},
}

// specialElems are the elements for which validateXSLTElement has checks of their
// own, beyond what the tables say.
var specialElems = map[string]uint8{
	"template":            specialTemplate,
	"decimal-format":      specialDecl,
	"global-context-item": specialDecl,
	"output":              specialDecl | specialOther,
	"accumulator":         specialDecl,
	"mode":                specialDecl,
	"apply-templates":     specialDecl | specialOther,
	"param":               specialParam,
	"variable":            specialParam,
	"function":            specialParam,
	"number":              specialOther,
	"for-each-group":      specialOther,
}

const (
	specialTemplate = 1 << iota // validateTemplateAttrs
	specialDecl                 // validateDeclAttrs
	specialParam                // validateParamAttrs
	specialOther                // validateOtherAttrs
)

// vQNameAttrs lists the elements whose @name must be a lexical QName (it is
// no AVT, so braces or path characters are static errors, XTSE0020).
var vQNameAttrs = map[string]bool{
	"template":       true,
	"call-template":  true,
	"variable":       true,
	"param":          true,
	"with-param":     true,
	"attribute-set":  true,
	"key":            true,
	"function":       true,
	"character-map":  true,
	"accumulator":    true,
	"decimal-format": true,
	// xsl:mode/@name names the mode being declared, so it must be a genuine
	// EQName — not one of the pseudo-mode tokens (#unnamed/#default/#all/
	// #current) that are only meaningful on a DIFFERENT attribute,
	// xsl:template/xsl:apply-templates's own @mode (package-909: name="#unnamed"
	// is XTSE0020, not a synonym for omitting @name).
	"mode": true,
}

// vBoolAttrs lists non-AVT attributes restricted to the XSLT boolean lexical
// space (yes|no|true|false|1|0).
var vBoolAttrs = map[string]map[string]bool{
	"param":          {"required": true, "tunnel": true, "static": true},
	"with-param":     {"tunnel": true},
	"variable":       {"static": true},
	"copy-of":        {"copy-namespaces": true},
	"text":           {"disable-output-escaping": true},
	"value-of":       {"disable-output-escaping": true},
	"copy":           {"copy-namespaces": true, "inherit-namespaces": true},
	"element":        {"inherit-namespaces": true},
	"key":            {"composite": true},
	"for-each-group": {"composite": true},
	// xsl:output's xs:boolean-valued serialization parameters (they are not
	// AVTs, so the check is purely static): output-0197a..0199a, 0280a..0283a.
	"try":             {"rollback-output": true},
	"source-document": {"streamable": true},
	"output": {"allow-duplicate-names": true, "build-tree": true, "indent": true, "omit-xml-declaration": true, "byte-order-mark": true,
		"escape-uri-attributes": true, "include-content-type": true, "undeclare-prefixes": true},
	"mode":          {"streamable": true, "warning-on-no-match": true, "warning-on-multiple-match": true},
	"attribute-set": {"streamable": true},
	"function": {"override": true, "override-extension-function": true, "cache": true,
		"identity-sensitive": true},
}

// vBoolAVTAttrs lists ATTRIBUTE VALUE TEMPLATES whose effective value is
// restricted to the XSLT boolean lexical space. Unlike vBoolAttrs these may
// contain a variable part, so they are only checked when they do not.
var vBoolAVTAttrs = map[string]map[string]bool{
	"message":  {"terminate": true},
	"evaluate": {"schema-aware": true},
	"result-document": {"allow-duplicate-names": true, "build-tree": true, "indent": true,
		"omit-xml-declaration": true, "byte-order-mark": true, "undeclare-prefixes": true}, // the others: rdCompile
}

// vTokenAttr is an attribute with a fixed list of values.
type vTokenAttr struct {
	name   string
	values []string
	avt    bool // an attribute value template: checked unless it has a variable part
}

// vTokenAttrs lists the attributes with a fixed list of values that no other
// table or check knows (XTSE0020).
var vTokenAttrs = func() map[string][]vTokenAttr {
	order := vTokenAttr{"order", []string{"ascending", "descending"}, true}
	caseOrder := vTokenAttr{"case-order", []string{"upper-first", "lower-first"}, true}
	visibility := vTokenAttr{"visibility", []string{"public", "private", "final", "abstract"}, false}
	validation := vTokenAttr{"validation", []string{"strict", "lax", "preserve", "strip"}, false}
	annotations := vTokenAttr{"input-type-annotations", []string{"preserve", "strip", "unspecified"}, false}
	return map[string][]vTokenAttr{
		"stylesheet":      {annotations},
		"transform":       {annotations},
		"package":         {annotations},
		"sort":            {order, caseOrder},
		"merge-key":       {order, caseOrder},
		"number":          {{"letter-value", []string{"alphabetic", "traditional"}, true}},
		"template":        {visibility},
		"accept":          {{"visibility", []string{"public", "private", "final", "abstract", "hidden"}, false}},
		"expose":          {visibility},
		"function":        {visibility},
		"attribute-set":   {visibility},
		"variable":        {visibility},
		"attribute":       {validation},
		"element":         {validation},
		"document":        {validation},
		"copy":            {validation},
		"copy-of":         {validation},
		"merge-source":    {validation},
		"source-document": {validation},
		"result-document": {validation, {"standalone", []string{"yes", "no", "true", "false", "1", "0", "omit"}, true}},
	}
}()

// xsltBool parses an XSLT boolean attribute value (yes|no|true|false|1|0,
// already validated as such by vBoolAttrs) to a Go bool.
func xsltBool(v string) bool {
	switch xmltree.TrimSpace(v) {
	case "yes", "true", "1":
		return true
	}
	return false
}

type vSelectRule struct {
	code        string
	allowedKids map[string]bool
}

// vSelectExcl lists elements where a select attribute is mutually exclusive
// with (some kinds of) content: allowedKids names the XSLT children still
// permitted alongside select (nil = none, i.e. select requires empty content).
var vSelectExcl = map[string]vSelectRule{
	"attribute":              {"XTSE0840", nil},
	"value-of":               {"XTSE0870", nil},
	"processing-instruction": {"XTSE0880", nil},
	"comment":                {"XTSE0940", nil},
	"namespace":              {"XTSE0910", map[string]bool{"fallback": true}},
	"sort":                   {"XTSE1015", nil},
	"perform-sort":           {"XTSE1040", map[string]bool{"sort": true, "fallback": true}},
	"break":                  {"XTSE3125", nil},
	"on-completion":          {"XTSE3125", nil},
	"try":                    {"XTSE3140", map[string]bool{"catch": true, "fallback": true}},
	"catch":                  {"XTSE3150", nil},
	"sequence":               {"XTSE3185", map[string]bool{"fallback": true}},
	"merge-key":              {"XTSE3200", nil},
	"on-empty":               {"XTSE3185", map[string]bool{"fallback": true}},
	"on-non-empty":           {"XTSE3185", map[string]bool{"fallback": true}},
	"accumulator-rule":       {"XTSE0010", nil},
	"map-entry":              {"XTSE3280", map[string]bool{"fallback": true}},
	"variable":               {"XTSE0620", nil},
	"param":                  {"XTSE0620", nil},
	"with-param":             {"XTSE0620", nil},
}

// vReservedNSNames lists elements whose name attribute (a declaration, not a
// reference) must not resolve into a reserved namespace (XTSE0080).
var vReservedNSNames = map[string]bool{
	"template": true, "mode": true, "attribute-set": true, "key": true,
	"decimal-format": true, "variable": true, "param": true, "function": true,
	"output": true, "character-map": true,
}

// vLREAttrs lists the XSLT-namespace attributes a literal result element may
// carry — anything else in the XSLT namespace is XTSE0805.
var vLREAttrs = map[string]bool{
	"version": true, "exclude-result-prefixes": true, "extension-element-prefixes": true,
	"xpath-default-namespace": true, "expand-text": true, "default-collation": true,
	"use-when": true, "default-validation": true, "default-mode": true,
	"use-attribute-sets": true, "type": true, "validation": true,
	"inherit-namespaces": true,
}

// checkExcludeResultPrefixes validates an [xsl:]exclude-result-prefixes
// value: every prefix token must be bound (XTSE0808), and #default requires a
// default namespace to be in scope (XTSE0809).
func checkExcludeResultPrefixes(el *xmltree.Node, v string) error {
	for _, tok := range xmltree.Fields(v) {
		if tok == "#all" {
			continue
		}
		if tok == "#default" {
			if _, ok := el.LookupPrefix(""); !ok {
				return errAt(el, "err:XTSE0809: #default in exclude-result-prefixes but no default namespace is in scope")
			}
			continue
		}
		if _, bound := el.LookupPrefix(tok); !bound {
			return errAt(el, "err:XTSE0808: prefix %q in exclude-result-prefixes has no namespace binding", tok)
		}
	}
	return nil
}

// checkExtensionPrefixes validates an [xsl:]extension-element-prefixes value:
// every prefix must be bound, #default to a default namespace (XTSE1430), and
// none to a reserved namespace, which cannot be that of an extension
// instruction (XTSE0085, extension-functions-0105).
func checkExtensionPrefixes(el *xmltree.Node, v string) error {
	for _, tok := range xmltree.Fields(v) {
		pfx := tok
		if pfx == "#default" {
			pfx = ""
		}
		uri, bound := el.LookupPrefix(pfx)
		if !bound || uri == "" {
			return errAt(el, "err:XTSE1430: prefix %q in extension-element-prefixes has no namespace binding", tok)
		}
		if isReservedNS(uri) {
			return errAt(el, "err:XTSE0085: prefix %q in extension-element-prefixes names a reserved namespace", tok)
		}
	}
	return nil
}

// vOneCharAttrs: xsl:decimal-format attributes that must hold a single character.
var vOneCharAttrs = map[string]bool{
	"decimal-separator": true, "grouping-separator": true, "percent": true,
	"per-mille": true, "zero-digit": true, "digit": true, "pattern-separator": true,
	"exponent-separator": true,
}

// validateTree walks a stylesheet subtree, applying the static checks to every
// element in the XSLT namespace.
func validateTree(root *xmltree.Node) error {
	if root.Kind != xmltree.KindElement {
		return nil
	}
	elemTables.Do(makeElemTables)
	var specs specCache
	return validateElement(root, specs.of(root), specs.parentOf(root), &specs)
}

// validateAlone validates an XSLT element, not what it holds.
func validateAlone(el *xmltree.Node) error {
	elemTables.Do(makeElemTables)
	var specs specCache
	return validateXSLTElement(el, specs.of(el), specs.parentOf(el), &specs)
}

// validateElement validates el, whose vSpec is spec, and all below it.
func validateElement(el *xmltree.Node, spec, parent *vSpec, specs *specCache) error {
	switch {
	case spec == notXSLT:
		if len(el.Attrs) != 0 {
			if err := validateLREAttrs(el); err != nil {
				return err
			}
		}
	case spec == unknownXSLT && inForwardsCompatScope(el):
		// Forwards-compatible processing (XSLT 3.0 §3.9): an XSLT-namespace
		// element this version does not recognize is ignored ALONG WITH ITS
		// CONTENT — nothing inside it is statically checked, even an otherwise
		// valid-looking XSLT instruction (forwards-203/204/205: xsl:accumulator
		// and xsl:use-package appear inside an xsl:future).
		return nil
	default:
		if err := validateXSLTElement(el, spec, parent, specs); err != nil {
			return err
		}
	}
	isSheet := spec.sheet
	for _, ch := range el.Children {
		switch ch.Kind {
		case xmltree.KindText:
			if isSheet && xmltree.TrimSpace(ch.Value) != "" {
				return errAt(el, "err:XTSE0120: text is not allowed at the top level of a stylesheet")
			}
		case xmltree.KindElement:
			// In forwards-compatibility mode ANY XSLT element that XSLT 3.0
			// does not allow as a child of xsl:stylesheet is ignored along
			// with its content — whether the name is unknown (version-024) or
			// known but out of place (forwards-005 xsl:value-of, forwards-006
			// xsl:transform, forwards-007 xsl:when, forwards-011 xsl:expose).
			chSpec := specs.of(ch)
			if isSheet && chSpec == notXSLT && ch.Space() != "" {
				continue // a data element: see isDataElement
			}
			if isSheet && chSpec != notXSLT && !validTopLevelDecls[ch.Local()] && inForwardsCompatScope(ch) {
				continue
			}
			if err := validateElement(ch, chSpec, spec, specs); err != nil {
				return err
			}
		}
	}
	return nil
}

// isDataElement reports whether el is a user-defined data element (XSLT 3.0 §3.7.3):
// a child of xsl:stylesheet in a namespace of its own. The namespaces of those being
// unknown here, they are ignored with all they hold, "without giving an error".
func isDataElement(el *xmltree.Node) bool {
	if el.Space() == NS || el.Space() == "" || el.Parent == nil || el.Parent.Space() != NS {
		return false
	}
	switch el.Parent.Local() {
	case "stylesheet", "transform", "package":
		return true
	}
	return false
}

// validateLREAttrs checks the XSLT attributes of a literal result element.
func validateLREAttrs(el *xmltree.Node) error {
	xslt := false
	for _, a := range el.Attrs {
		xslt = xslt || a.Space() == NS
	}
	if !xslt {
		return nil
	}
	if _, ok := el.Attr(NS, "type"); ok && !featuresAt(el).SchemaAware {
		return errAt(el, "err:XTSE1660: xsl:type requires a schema-aware processor")
	}
	// XTSE1660 fires for a value this run cannot honour — see
	// validationValueOK (schema_property.go) for which those are. The xsl:-
	// prefixed spelling on a literal result element is the same attribute
	// as validateXSLTElement's unprefixed one and must agree with it.
	if v, ok := el.Attr(NS, "validation"); ok && !validationValueOK(v, featuresAt(el)) {
		return errAt(el, "err:XTSE1660: xsl:validation=%q requires a schema-aware processor", v)
	}
	if v, ok := el.Attr(NS, "default-collation"); ok {
		if err := checkDefaultCollation(el, v); err != nil {
			return err
		}
	}
	if v, ok := el.Attr(NS, "default-validation"); ok {
		if !validationValueOK(v, featuresAt(el)) {
			return errAt(el, "err:XTSE1660: xsl:default-validation=%q requires a schema-aware processor", v)
		}
		if err := checkDefaultValidationValue(el, v); err != nil {
			return err
		}
	}
	if v, ok := el.Attr(NS, "version"); ok {
		if !isXSDDecimalLexical(xmltree.TrimSpace(v)) {
			return errAt(el, "err:XTSE0110: xsl:version=%q is not a valid number", v)
		}
		// An xsl:version BELOW 2.0 on a literal result element switches
		// backwards-compatible behaviour on for that subtree. A run that
		// does not claim genuine 1.0-compatible processing
		// (backwardsCompatRun, off by default) must say so rather than
		// silently ignore the request (error-0160a); one that does claim
		// it implements the relaxations instead (inBackwardsCompatScope),
		// so there is nothing to reject. Note this is xsl:version on an
		// LRE only — never xsl:stylesheet/@version, which is how every
		// 1.0 stylesheet in the suite declares itself.
		if f, err := strconv.ParseFloat(xmltree.TrimSpace(v), 64); err == nil && f < 2.0 && !featuresAt(el).BackwardsCompatible {
			return errAt(el, "err:XTDE0160: xsl:version=%q requests backwards compatible behaviour, which this processor does not support", v)
		}
	}
	for _, a := range el.Attrs {
		if a.Space() == NS && !vLREAttrs[a.Local()] && !inForwardsCompatScope(el) {
			return errAt(el, "err:XTSE0805: xsl:%s is not allowed on a literal result element", a.Local())
		}
	}
	if v, ok := el.Attr(NS, "exclude-result-prefixes"); ok {
		if err := checkExcludeResultPrefixes(el, v); err != nil {
			return err
		}
	}
	if v, ok := el.Attr(NS, "extension-element-prefixes"); ok {
		if err := checkExtensionPrefixes(el, v); err != nil {
			return err
		}
	}
	if v, ok := el.Attr(NS, "inherit-namespaces"); ok {
		switch xmltree.TrimSpace(v) {
		case "yes", "no", "true", "false", "1", "0":
		default:
			return errAt(el, "err:XTSE0020: xsl:inherit-namespaces=%q is not an XSLT boolean", v)
		}
	}
	if v, ok := el.Attr(NS, "expand-text"); ok {
		if err := checkXSLTBooleanAttr(el, "xsl:expand-text", v); err != nil {
			return err
		}
	}
	return nil
}

// checkIterateExit enforces the position rules for xsl:break and
// xsl:next-iteration (XSLT 3.0 §8.3): each must be the LAST instruction of the
// sequence constructor forming the content of xsl:iterate, or of an
// xsl:if/xsl:when/xsl:otherwise/xsl:try/xsl:catch/xsl:fork that is itself in
// that position — XTSE3120 (iterate-009 puts a sibling after xsl:break,
// iterate-010 wraps it in a literal result element, iterate-011 in an
// xsl:for-each). With no enclosing xsl:iterate at all it is XTSE0010
// (iterate-006 puts xsl:next-iteration in a called template).
//
// For xsl:next-iteration each xsl:with-param must also name a parameter the
// enclosing xsl:iterate declares — XTSE3130 (iterate-022 tries to update the
// enclosing TEMPLATE's parameter).
func checkIterateExit(el *xmltree.Node) error {
	var iter *xmltree.Node
	for cur := el; ; {
		p := cur.Parent
		if p == nil || p.Kind != xmltree.KindElement {
			break
		}
		if !isLastInstruction(p, cur) {
			if hasIterateAncestor(el) {
				return errAt(el, "err:XTSE3120: xsl:%s must be the last instruction in its sequence constructor", el.Local())
			}
			return errAt(el, "err:XTSE0010: xsl:%s must appear within xsl:iterate", el.Local())
		}
		if p.Space() == NS {
			if p.Local() == "iterate" {
				iter = p
				break
			}
			switch p.Local() {
			case "if", "try", "catch", "fork":
				cur = p
				continue
			case "when", "otherwise":
				// A branch of xsl:choose need not be the LAST branch — it is
				// the xsl:choose itself whose position matters next
				// (iterate-003: xsl:break in an xsl:when followed by an
				// xsl:otherwise is perfectly legal).
				c := p.Parent
				if c == nil || c.Kind != xmltree.KindElement || c.Space() != NS || c.Local() != "choose" {
					break
				}
				cur = c
				continue
			}
		}
		break
	}
	if iter == nil {
		if hasIterateAncestor(el) {
			return errAt(el, "err:XTSE3120: xsl:%s is not in a permitted position within xsl:iterate", el.Local())
		}
		return errAt(el, "err:XTSE0010: xsl:%s must appear within xsl:iterate", el.Local())
	}
	if el.Local() != "next-iteration" {
		return nil
	}
	declared := map[string]bool{}
	for _, ch := range iter.Children {
		if ch.Kind == xmltree.KindElement && ch.Space() == NS && ch.Local() == "param" {
			if n, ok := ch.AttrLocal("name"); ok {
				declared[clarkName(resolveQName(ch, n))] = true
			}
		}
	}
	for _, ch := range el.Children {
		if ch.Kind != xmltree.KindElement || ch.Space() != NS || ch.Local() != "with-param" {
			continue
		}
		n, ok := ch.AttrLocal("name")
		if !ok {
			continue
		}
		if !declared[clarkName(resolveQName(ch, n))] {
			return errAt(ch, "err:XTSE3130: xsl:next-iteration/xsl:with-param %q does not match a parameter of the enclosing xsl:iterate", n)
		}
	}
	return nil
}

// hasIterateAncestor reports whether el has an xsl:iterate ancestor at all.
func hasIterateAncestor(el *xmltree.Node) bool {
	for cur := el.Parent; cur != nil && cur.Kind == xmltree.KindElement; cur = cur.Parent {
		if cur.Space() == NS && cur.Local() == "iterate" {
			return true
		}
	}
	return false
}

// isLastInstruction reports whether child is the last element child of parent,
// with nothing but whitespace text after it.
func isLastInstruction(parent, child *xmltree.Node) bool {
	seen := false
	for _, ch := range parent.Children {
		if ch == child {
			seen = true
			continue
		}
		if !seen {
			continue
		}
		switch ch.Kind {
		case xmltree.KindElement:
			// Declarations and fallbacks are not INSTRUCTIONS: an
			// xsl:fallback, xsl:param, xsl:on-completion, xsl:sort,
			// xsl:with-param or xsl:catch after the break still leaves it the
			// last instruction (iterate-016).
			if ch.Space() == NS && vNonInstructionSiblings[ch.Local()] {
				continue
			}
			return false
		case xmltree.KindComment:
			continue
		case xmltree.KindText:
			if !isXMLSpaceOnly(ch.Value) {
				return false
			}
		}
	}
	return seen
}

// vNonInstructionSiblings are XSLT elements that may follow an instruction in
// a sequence constructor without being instructions themselves.
var vNonInstructionSiblings = map[string]bool{
	"fallback": true, "param": true, "on-completion": true, "sort": true,
	"with-param": true, "catch": true,
}

// validTopLevelDecls names every XSLT element XSLT 3.0 allows as a child of
// xsl:stylesheet / xsl:transform / xsl:package. Anything else in the XSLT
// namespace found there is out of place, and under forwards-compatible
// processing is ignored rather than rejected.
var validTopLevelDecls = map[string]bool{
	"accumulator": true, "attribute-set": true, "character-map": true,
	"decimal-format": true, "function": true, "global-context-item": true,
	"import": true, "import-schema": true, "include": true, "key": true,
	"mode": true, "namespace-alias": true, "output": true, "param": true,
	"preserve-space": true, "strip-space": true, "template": true,
	"variable": true, "use-package": true,
	// xsl:expose / xsl:override are deliberately NOT listed: they belong to
	// xsl:package/xsl:use-package, which this processor rejects, and leaving
	// them out lets forwards-compatible processing ignore one carried on a
	// future-version element (forwards-011) while a plain occurrence is still
	// reported as the unsupported optional feature it is.
}

// vAllowedParents restricts elements that only make sense inside specific
// parents (checked only when the parent is itself an XSLT element, so
// extension wrappers are not falsely rejected).
var vAllowedParents = map[string]map[string]bool{
	"sort":                   {"for-each": true, "for-each-group": true, "apply-templates": true, "perform-sort": true},
	"with-param":             {"apply-templates": true, "call-template": true, "apply-imports": true, "next-match": true, "next-iteration": true, "evaluate": true},
	"param":                  {"stylesheet": true, "transform": true, "package": true, "template": true, "function": true, "iterate": true, "override": true},
	"when":                   {"choose": true},
	"otherwise":              {"choose": true},
	"matching-substring":     {"analyze-string": true},
	"non-matching-substring": {"analyze-string": true},
	"output-character":       {"character-map": true},
	"merge-source":           {"merge": true},
	"merge-action":           {"merge": true},
	"merge-key":              {"merge-source": true},
	"accumulator-rule":       {"accumulator": true},
	"catch":                  {"try": true},
	"on-completion":          {"iterate": true},
	"context-item":           {"template": true},
	"function":               {"stylesheet": true, "transform": true, "package": true, "override": true},
	"accept":                 {"use-package": true},
	"expose":                 {"package": true},
	"override":               {"use-package": true},
	"key":                    {"stylesheet": true, "transform": true, "package": true},
	"attribute-set":          {"stylesheet": true, "transform": true, "package": true, "override": true},
	"character-map":          {"stylesheet": true, "transform": true, "package": true},
	"decimal-format":         {"stylesheet": true, "transform": true, "package": true},
	"namespace-alias":        {"stylesheet": true, "transform": true, "package": true},
	"strip-space":            {"stylesheet": true, "transform": true, "package": true},
	"preserve-space":         {"stylesheet": true, "transform": true, "package": true},
	"output":                 {"stylesheet": true, "transform": true, "package": true},
	"accumulator":            {"stylesheet": true, "transform": true, "package": true},
	"import":                 {"stylesheet": true, "transform": true, "package": true},
	"include":                {"stylesheet": true, "transform": true, "package": true},
	"mode":                   {"stylesheet": true, "transform": true, "package": true},
	"global-context-item":    {"stylesheet": true, "transform": true, "package": true},
	"import-schema":          {"stylesheet": true, "transform": true, "package": true},
}

// attrIf is el.AttrLocal for an attribute known to be there, or not.
func attrIf(el *xmltree.Node, there bool, local string) (string, bool) {
	if !there {
		return "", false
	}
	return el.AttrLocal(local)
}

func validateXSLTElement(el *xmltree.Node, spec, parent *vSpec, specs *specCache) error {
	// Which attributes are there: have has the bits of the element's own ones
	// (vSpec.bit), has those of the standard ones and of some others that are
	// looked at below; most elements have few. other is the first one that is
	// neither, an error reported in its turn.
	var has uint16
	var have uint64
	other := -1
	const hasVersion, hasDefVal, hasExpand, hasVal, hasColl, hasType, hasExclude, hasExt = 1, 2, 4, 8, 16, 32, 64, 128
	for i, a := range el.Attrs {
		if len(a.Space()) != 0 {
			if a.Space() == NS && other < 0 {
				other = i
			}
			continue
		}
		name := a.Local()
		if own := spec.bit(name); own != 0 {
			have |= own
			if own&spec.schema64 != 0 {
				if name == "type" {
					has |= hasType
				} else {
					has |= hasVal
				}
			}
			continue
		}
		switch name {
		case "version":
			has |= hasVersion
		case "default-validation":
			has |= hasDefVal
		case "expand-text":
			has |= hasExpand
		case "validation":
			has |= hasVal
		case "default-collation":
			has |= hasColl
		case "type":
			has |= hasType
		case "exclude-result-prefixes":
			has |= hasExclude
		case "extension-element-prefixes":
			has |= hasExt
		}
		if other < 0 && !vStdAttrs[name] && !strings.HasPrefix(name, "_") {
			other = i
		}
	}
	local := el.Local()
	if has != 0 {
		if v, ok := attrIf(el, has&hasVersion != 0, "version"); ok && !isXSDDecimalLexical(xmltree.TrimSpace(v)) {
			return errAt(el, "err:XTSE0110: version=%q is not a valid number", v)
		}
		if v, ok := attrIf(el, has&hasDefVal != 0, "default-validation"); ok {
			if !validationValueOK(v, featuresAt(el)) {
				return errAt(el, "err:XTSE1660: default-validation=%q requires a schema-aware processor", v)
			}
			if err := checkDefaultValidationValue(el, v); err != nil {
				return err
			}
		}
		// expand-text is a STANDARD attribute allowed on every XSLT element, so it
		// is not covered by the per-element boolean table; its value is still an
		// XSLT boolean and nothing else — in particular it is not an AVT
		// (cvt-008 "{$yesOrNo}", cvt-009 "TRUE", cvt-010 "").
		if v, ok := attrIf(el, has&hasExpand != 0, "expand-text"); ok {
			if err := checkXSLTBooleanAttr(el, "expand-text", v); err != nil {
				return err
			}
		}
		// @validation="strict" asks for schema validation, which a non-schema-aware
		// processor cannot provide (validation-0101). XSLT 3.0 deliberately makes
		// validation="lax" acceptable without a schema (validation-0102b).
		// Note this deliberately checks ONLY "strict", not the whole vocabulary the
		// literal-result-element path above rejects: an out-of-vocabulary value on
		// an XSLT element is caught by that element's own attribute-value checks.
		if v, ok := attrIf(el, has&hasVal != 0, "validation"); ok && xmltree.TrimSpace(v) == "strict" && !featuresAt(el).SchemaAware {
			return errAt(el, "err:XTSE1660: validation=%q requires a schema-aware processor", v)
		}
		if v, ok := attrIf(el, has&hasColl != 0, "default-collation"); ok {
			if err := checkDefaultCollation(el, v); err != nil {
				return err
			}
		}
	}
	switch local {
	case "break", "next-iteration":
		if err := checkIterateExit(el); err != nil {
			return err
		}
	}
	allowedIn, restricted := false, spec.parents != nil
	if restricted {
		allowedIn = spec.parents.has(parent.id)
	} else if spec == unknownXSLT {
		if parents := vAllowedParents[local]; parents != nil {
			restricted = true
			allowedIn = parent != notXSLT && parents[el.Parent.Local()]
		}
	}
	if restricted && !allowedIn {
		if p := el.Parent; p != nil && p.Kind == xmltree.KindElement {
			if parent != notXSLT {
				return errAt(el, "err:%s: xsl:%s is not allowed inside xsl:%s", misplacedCode(local), local, p.Local())
			}
			// Literal result elements cannot contain these either (extension
			// instructions are given the benefit of the doubt for
			// sort/with-param).
			if !((local == "sort" || local == "with-param") && isExtensionElement(p)) {
				return errAt(el, "err:%s: xsl:%s is not allowed inside a literal result element", misplacedCode(local), local)
			}
		}
	}
	if spec == unknownXSLT {
		return nil
	}

	// @type (which every element that allows it reads as [xsl:]type) asks for
	// schema validation, as below.
	if v, ok := attrIf(el, has&hasType != 0, "type"); ok && spec.bit("type") != 0 && !featuresAt(el).SchemaAware {
		return errAt(el, "err:XTSE1660: type=%q requires a schema-aware processor", v)
	}

	// Attributes: no-namespace attributes must be declared for the element or
	// standard; XSLT-namespace attributes are not allowed on XSLT elements.
	if other >= 0 {
		// Forwards-compatible processing (XSLT §3.4): an attribute a known
		// element doesn't otherwise allow is not a static error when the
		// nearest [xsl:]version in scope is greater than 3.0 — it is simply
		// ignored (version-007).
		forwards := inForwardsCompatScope(el)
		for _, a := range el.Attrs[other:] {
			switch {
			case a.Space() == NS && !forwards:
				return errAt(el, "err:XTSE0090: XSLT-namespace attribute %q is not allowed on xsl:%s", a.Local(), local)
			case a.Space() == "" && !forwards && spec.bit(a.Local()) == 0 && !vStdAttrs[a.Local()] && !strings.HasPrefix(a.Local(), "_"):
				return errAt(el, "err:XTSE0090: attribute %q is not allowed on xsl:%s%s", a.Local(), local, xpath.DidYouMean(a.Local(), slices.Values(spec.attrList)))
			}
		}
	}

	// Required attributes.
	if spec.required64&^have != 0 || spec.sheet {
		for _, req := range spec.requiredList {
			if _, ok := el.AttrLocal(req); !ok {
				return errAt(el, "err:XTSE0010: xsl:%s requires a %s attribute", local, req)
			}
		}
	}
	if spec.special&specialTemplate != 0 {
		if err := validateTemplateAttrs(el); err != nil {
			return err
		}
	}

	// Attribute values.
	// name is the value of a @name that must be a QName, or that declares one,
	// prefixed says that it is more than an NCName.
	name, prefixed := "", false
	if have&spec.name64 != 0 && (spec.qname || spec.reserved) {
		name, _ = el.AttrLocal("name")
		prefixed = !isNCName(name)
		if prefixed && spec.qname && !isLexicalQName(name) {
			return errAt(el, "err:XTSE0020: name=%q is not a valid QName on xsl:%s", name, local)
		}
	}
	// It is a static error to use a reserved namespace (the XSLT namespace, or
	// the xml: namespace) in the name of a named template, a mode, an
	// attribute set, a key, a decimal-format, a variable or parameter, a
	// stylesheet function, a named output definition, or a character map
	// (XTSE0080).
	if spec.reserved && prefixed {
		rq := resolveQName(el, name)
		// xsl:initial-template is the one reserved name a stylesheet may
		// declare — and it is recognized by EXPANDED name, so any prefix
		// bound to the XSLT namespace works (output-0702/0713..0717 bind
		// it as t:initial-template).
		if rq.Space == NS && rq.Local == "initial-template" && local == "template" {
			// allowed
		} else if rq.Space == NS || rq.Space == "http://www.w3.org/XML/1998/namespace" {
			return errAt(el, "err:XTSE0080: %q on xsl:%s uses a reserved namespace", name, local)
		}
	}
	for i := 0; have&spec.bools64 != 0 && i < len(spec.bools); i++ {
		name := spec.bools[i]
		if v, ok := el.AttrLocal(name); ok {
			switch xmltree.TrimSpace(v) {
			case "yes", "no", "true", "false", "1", "0":
			default:
				return errAt(el, "err:XTSE0020: %s=%q is not an XSLT boolean on xsl:%s", name, v, local)
			}
		}
	}
	// An attribute value template whose effective value is restricted to a fixed
	// token set is still checked STATICALLY whenever it has no variable part
	// (message-0316: terminate="NO").
	for i := 0; have&spec.boolAVTs64 != 0 && i < len(spec.boolAVTs); i++ {
		name := spec.boolAVTs[i]
		if v, ok := el.AttrLocal(name); ok && !strings.ContainsAny(v, "{}") {
			switch xmltree.TrimSpace(v) {
			case "yes", "no", "true", "false", "1", "0":
			default:
				return errAt(el, "err:XTSE0020: %s=%q is not an XSLT boolean on xsl:%s", name, v, local)
			}
		}
	}
	for i := 0; have&spec.tokens64 != 0 && i < len(spec.tokens); i++ {
		ta := &spec.tokens[i]
		v, ok := el.AttrLocal(ta.name)
		if ok && !(ta.avt && strings.ContainsAny(v, "{}")) && !slices.Contains(ta.values, xmltree.TrimSpace(v)) {
			return errAt(el, "err:XTSE0020: %s=%q is not one of the values allowed on xsl:%s: %s", ta.name, v, local, strings.Join(ta.values, ", "))
		}
		if ok && ta.name == "visibility" && xmltree.TrimSpace(v) == "abstract" {
			if err := checkAbstract(el, local); err != nil {
				return err
			}
		}
	}
	if spec.special&specialDecl != 0 {
		if err := validateDeclAttrs(el); err != nil {
			return err
		}
	}

	// Content model. kids are the element children there are, params how many
	// of them are an xsl:param or xsl:with-param.
	var kids elemSet
	params, text := 0, false
	for _, ch := range el.Children {
		switch ch.Kind {
		case xmltree.KindElement:
			chSpec := specs.of(ch)
			kids.add(chSpec.id)
			if chSpec == paramSpec || chSpec == withParamSpec {
				params++
			}
		case xmltree.KindText:
			text = text || xmltree.TrimSpace(ch.Value) != ""
			// Within an element required to be empty, a whitespace-only text
			// node kept alive by an ancestor xml:space="preserve" is ALSO a
			// static error (XTSE0260, error-0260d) — but ordinary stylesheet
			// whitespace (not yet stripped at this point in compilation) must
			// not be flagged, so this only fires under an explicit
			// xml:space="preserve" in scope.
			if spec.empty && spec.noText && ch.Value != "" && xmlSpacePreserved(ch) {
				return errAt(el, "err:XTSE0260: xsl:%s must be empty", local)
			}
		}
	}
	if spec.children != "" && !kids.within(&spec.kidSet) {
		ch := specs.strange(el, &spec.kidSet)
		if spec.empty && spec.noText { // (xsl:text has a content, of text alone)
			return errAt(ch, "err:XTSE0260: xsl:%s must be empty, but holds <%s>", local, tagName(ch))
		}
		return errAt(ch, "err:XTSE0010: element <%s> is not allowed inside xsl:%s", tagName(ch), local)
	}
	if spec.noText && text {
		code := "XTSE0010"
		if spec.empty {
			code = "XTSE0260"
		}
		return errAt(el, "err:%s: text content is not allowed inside xsl:%s", code, local)
	}
	if excl := spec.selectExcl; excl != nil && have&spec.select64 != 0 && (text || !kids.within(&spec.selectKids)) {
		return errAt(el, "err:%s: xsl:%s must have empty content when select is present", excl.code, local)
	}

	// Prefixed QName-valued attributes must have a bound prefix (XTSE0280).
	if spec.qname && prefixed {
		if err := checkPrefixBound(el, name); err != nil {
			return err
		}
	}

	if spec.special&specialParam != 0 {
		if err := validateParamAttrs(el); err != nil {
			return err
		}
	}
	if has != 0 {
		// exclude-result-prefixes / extension-element-prefixes tokens must be bound
		// (XTSE0808 / XTSE1430).
		if v, ok := attrIf(el, has&hasExclude != 0, "exclude-result-prefixes"); ok {
			if err := checkExcludeResultPrefixes(el, v); err != nil {
				return err
			}
		}
		if v, ok := attrIf(el, has&hasExt != 0, "extension-element-prefixes"); ok {
			if err := checkExtensionPrefixes(el, v); err != nil {
				return err
			}
		}
	}
	if spec.special&specialOther != 0 {
		if err := validateOtherAttrs(el); err != nil {
			return err
		}
	}

	// Duplicate sibling xsl:with-param names (XTSE0670) and duplicate
	// xsl:param declarations (XTSE0580); those of global parameters are
	// checkDupGlobal's (XTSE0630), a declaration of higher precedence settles them.
	if params > 1 && spec != overrideSpec && el.Parent != nil && el.Parent.Kind == xmltree.KindElement {
		if err := checkDuplicateParams(el, specs); err != nil {
			return err
		}
	}

	switch local {
	case "analyze-string":
		// Content model (xsl:matching-substring?, xsl:non-matching-substring?,
		// xsl:fallback*): each of the first two is optional but, if present,
		// must come in that order, and at least one of them is required
		// (XTSE1130); xsl:fallback must come after both (analyze-string-093/094).
		state := 0
		sawMatching, sawNonMatching := false, false
		for _, ch := range elementChildren(el) {
			switch ch.Local() {
			case "matching-substring":
				if state > 0 {
					return errAt(el, "err:XTSE0010: xsl:matching-substring must precede xsl:non-matching-substring and xsl:fallback")
				}
				sawMatching = true
				state = 1
			case "non-matching-substring":
				if state > 1 {
					return errAt(el, "err:XTSE0010: xsl:non-matching-substring must precede xsl:fallback")
				}
				sawNonMatching = true
				state = 2
			case "fallback":
				state = 2
			}
		}
		if !sawMatching && !sawNonMatching {
			return errAt(el, "err:XTSE1130: xsl:analyze-string requires an xsl:matching-substring or xsl:non-matching-substring")
		}
	case "fork":
		return checkForkContent(el)
	}
	switch {
	case spec.steps == nil:
	case !spec.steps[0].many || spec.steps[0].needed || len(spec.steps) > 1:
		return checkContentOrder(el, spec.steps, specs)
	case !kids.within(&spec.steps[0].set):
		// One set of names in any order, most often a sequence constructor.
		ch := specs.strange(el, &spec.steps[0].set)
		return errAt(ch, "err:%s: <%s> is not allowed here in xsl:%s", misplacedCode(ch.Local()), tagName(ch), local)
	case text && !spec.steps[0].body:
		return errAt(el, "err:XTSE0010: text is not allowed here in xsl:%s", local)
	}
	return nil
}

// validateTemplateAttrs checks which attributes an xsl:template has together. It
// and the three below are for the elements that vSpec.special marks.
func validateTemplateAttrs(el *xmltree.Node) error {
	_, hasMatch := el.AttrLocal("match")
	_, hasName := el.AttrLocal("name")
	if !hasMatch && !hasName {
		return errAt(el, "err:XTSE0500: xsl:template requires a match or name attribute")
	}
	if !hasMatch {
		// mode/priority are only allowed together with match.
		if _, ok := el.AttrLocal("mode"); ok {
			return errAt(el, "err:XTSE0500: xsl:template with mode requires a match attribute")
		}
		if _, ok := el.AttrLocal("priority"); ok {
			return errAt(el, "err:XTSE0500: xsl:template with priority requires a match attribute")
		}
	}
	if mode, ok := el.AttrLocal("mode"); ok {
		if err := validateModeList(el, mode); err != nil {
			return err
		}
	}
	if !hasName {
		// visibility names a PACKAGE COMPONENT's exposure, and a template
		// rule (match, no name) declares no such component — it only
		// contributes to a MODE (package-001t: match+visibility with no
		// name is a static error, not a silent no-op).
		if _, ok := el.AttrLocal("visibility"); ok {
			return errAt(el, "err:XTSE0500: xsl:template with no name attribute cannot have a visibility attribute")
		}
	}
	return nil
}

// validateDeclAttrs checks the values of attributes of single declarations.
func validateDeclAttrs(el *xmltree.Node) error {
	local := el.Local()
	if local == "decimal-format" {
		for _, a := range el.Attrs {
			if a.Space() == "" && vOneCharAttrs[a.Local()] && len([]rune(a.Value)) != 1 {
				return errAt(el, "err:XTSE0020: xsl:decimal-format %s=%q must be a single character", a.Local(), a.Value)
			}
		}
	}
	if local == "global-context-item" {
		use, hasUse := el.AttrLocal("use")
		use = xmltree.TrimSpace(use)
		if hasUse {
			switch use {
			case "required", "optional", "absent":
			default:
				return errAt(el, "err:XTSE0020: use=%q is not allowed on xsl:global-context-item", use)
			}
		}
		as, hasAs := el.AttrLocal("as")
		if as = xmltree.TrimSpace(as); as != "" && strings.ContainsRune("?*+", rune(as[len(as)-1])) && !strings.Contains(as, " as ") {
			return errAt(el, "err:XTSE0020: as=%q on xsl:global-context-item must be an item type, without an occurrence indicator", as)
		}
		if hasAs && use == "absent" {
			return errAt(el, "err:XTSE3089: xsl:global-context-item cannot combine use=\"absent\" with an as attribute")
		}
	}
	if local == "output" {
		// standalone is xs:boolean plus the extra value "omit".
		if v, ok := el.AttrLocal("standalone"); ok {
			switch xmltree.TrimSpace(v) {
			case "yes", "no", "true", "false", "1", "0", "omit":
			default:
				return errAt(el, "err:XTSE0020: standalone=%q is not allowed on xsl:output", v)
			}
		}
	}
	// xsl:package/@package-version is validated by checkPackageAttrs
	// (shadow.go), which runs AFTER shadow-attribute expansion so a
	// _package-version override is checked at its effective value
	// (package-version-007 vs -908) — this function's static validation
	// pass runs too early in the compile pipeline for that.
	if local == "accumulator" {
		// An accumulator must have at least one xsl:accumulator-rule
		// (accumulator-024).
		n := 0
		for _, ch := range el.Children {
			if ch.Kind == xmltree.KindElement && ch.Space() == NS && ch.Local() == "accumulator-rule" {
				n++
			}
		}
		if n == 0 {
			return errAt(el, "err:XTSE0010: xsl:accumulator requires at least one xsl:accumulator-rule")
		}
	}
	if local == "mode" {
		// XSLT 3.0 xsl:mode attribute value vocabularies (XTSE0020). These are
		// fixed token sets, not AVTs, and the tokens are case-sensitive
		// ("Yes" is not an XSLT boolean).
		vocab := func(name string, allowed ...string) error {
			v, ok := el.AttrLocal(name)
			if !ok {
				return nil
			}
			v = xmltree.TrimSpace(v)
			for _, a := range allowed {
				if v == a {
					return nil
				}
			}
			return errAt(el, "err:XTSE0020: %s=%q is not allowed on xsl:mode", name, v)
		}
		if err := vocab("on-no-match", "deep-copy", "shallow-copy", "deep-skip", "shallow-skip", "text-only-copy", "fail"); err != nil {
			return err
		}
		if err := vocab("on-multiple-match", "use-last", "fail"); err != nil {
			return err
		}
		if err := vocab("typed", "yes", "no", "true", "false", "1", "0", "lax", "strict", "unspecified"); err != nil {
			return err
		}
		if v, ok := el.AttrLocal("typed"); ok && !featuresAt(el).SchemaAware {
			switch xmltree.TrimSpace(v) {
			case "yes", "true", "1", "strict":
				return errAt(el, "err:XTSE1660: typed=%q requires a schema-aware processor", v)
			}
		}
		if err := vocab("visibility", "public", "private", "final"); err != nil {
			return err
		}
		if _, named := el.AttrLocal("name"); !named {
			// The unnamed mode is implicitly private and its visibility
			// cannot be declared otherwise (mode-1507/1508).
			if v, ok := el.AttrLocal("visibility"); ok && xmltree.TrimSpace(v) != "private" {
				return errAt(el, "err:XTSE0020: visibility=%q is not allowed on a declaration of the unnamed mode", xmltree.TrimSpace(v))
			}
		}
	}
	if local == "apply-templates" {
		if m, ok := el.AttrLocal("mode"); ok {
			m = xmltree.TrimSpace(m)
			if m != "#current" && m != "#default" && m != "#unnamed" && !isLexicalQName(m) {
				return errAt(el, "err:XTSE0020: mode=%q is not a valid mode name", m)
			}
		}
	}
	return nil
}

// validateParamAttrs checks attributes of variables, parameters and functions
// that depend on where they are declared.
func validateParamAttrs(el *xmltree.Node) error {
	local := el.Local()
	// tunnel="yes" is only meaningful on template parameters (XTSE0020 on
	// stylesheet-level or function parameters).
	if local == "param" {
		if t, ok := el.AttrLocal("tunnel"); ok && (t == "yes" || t == "true" || t == "1") {
			if p := el.Parent; p != nil && p.Kind == xmltree.KindElement && p.Space() == NS {
				switch p.Local() {
				case "stylesheet", "transform", "function":
					return errAt(el, "err:XTSE0020: tunnel parameters are not allowed on xsl:%s", p.Local())
				}
			}
		}
		// A function's parameters are always required, so @required="yes" is
		// accepted (function-0119b) but any other value is pointless/invalid
		// (function-0120b: required="no").
		if rq, ok := el.AttrLocal("required"); ok && !xsltBool(rq) {
			if p := el.Parent; p != nil && p.Kind == xmltree.KindElement && p.Space() == NS && p.Local() == "function" {
				return errAt(el, "err:XTSE0020: required=%q is not allowed on a parameter of xsl:function", rq)
			}
		}
	}
	if _, ok := attrIf(el, local == "variable", "visibility"); ok && !isTopLevel(el) {
		return errAt(el, "err:XTSE0090: visibility is only allowed on a top-level xsl:variable")
	}
	if local == "param" || local == "variable" {
		// static="yes" declares a value bound at COMPILE time, which only a
		// top-level (global) declaration can be: a template/function parameter
		// or a local variable has no value until the transform runs
		// (static-025 puts static="yes" on an xsl:template's xsl:param).
		if st, ok := el.AttrLocal("static"); ok && xsltBool(st) {
			if !isTopLevel(el) {
				return errAt(el, "err:XTSE0090: static=%q is only allowed on a top-level xsl:%s", st, local)
			}
			// A static variable is bound before any package is assembled, so
			// it cannot be exposed across package boundaries: only the default
			// visibility="private" is compatible with static="yes"
			// (static-026 combines it with visibility="final").
			if v, ok := el.AttrLocal("visibility"); ok && xmltree.TrimSpace(v) != "private" {
				return errAt(el, "err:XTSE0020: visibility=%q is not allowed on a static xsl:%s", v, local)
			}
		}
	}
	if local == "function" {
		// @new-each-time's lexical space is {yes, no, maybe} (a tri-state,
		// NOT a plain XSLT boolean) — "maybe" is the default and a valid
		// value (function-1033), but any other spelling, including a
		// differently-cased boolean like "Yes", is XTSE0020 (function-0118).
		if v, ok := el.AttrLocal("new-each-time"); ok {
			switch v {
			case "yes", "no", "maybe", "true", "false", "1", "0":
			default:
				return errAt(el, "err:XTSE0020: new-each-time=%q is not yes, no or maybe on xsl:function", v)
			}
		}
		if v, ok := el.AttrLocal("streamability"); ok && !isLexicalQName(v) {
			return errAt(el, "err:XTSE0020: streamability=%q is not a name on xsl:function", v)
		}
		// override-extension-function is the current name for the deprecated
		// override attribute; both may be given together as long as they
		// agree (function-0116: yes+true), but conflicting values are a
		// static error (function-0117: 1+no).
		ov, hasOverride := el.AttrLocal("override")
		ovExt, hasOverrideExt := el.AttrLocal("override-extension-function")
		if hasOverride && hasOverrideExt && xsltBool(ov) != xsltBool(ovExt) {
			return errAt(el, "err:XTSE0020: xsl:function override=%q conflicts with override-extension-function=%q", ov, ovExt)
		}
	}
	return nil
}

// checkAbstract refuses content in the declaration of an abstract component: it has no
// body (XSLT 3.0 §9.2, §10.1.1, §10.2.2, §10.3.1), parameters and a context item apart.
func checkAbstract(el *xmltree.Node, local string) error {
	switch local {
	case "template", "function", "variable", "attribute-set":
	default:
		return nil
	}
	for _, a := range []string{"select", "use-attribute-sets"} {
		if _, ok := el.AttrLocal(a); ok {
			return errAt(el, "err:XTSE0020: an xsl:%s with visibility=\"abstract\" must not have the attribute %s", local, a)
		}
	}
	for _, ch := range childNodesForBody(el) {
		switch {
		case ch.Kind == xmltree.KindElement && ch.Space() == NS && (ch.Local() == "param" || ch.Local() == "context-item"):
		case ch.Kind == xmltree.KindElement, ch.Kind == xmltree.KindText && xmltree.TrimSpace(ch.Value) != "":
			return errAt(ch, "err:XTSE0010: an xsl:%s with visibility=\"abstract\" must be empty", local)
		}
	}
	return nil
}

// validateOtherAttrs checks attributes that exclude one another.
func validateOtherAttrs(el *xmltree.Node) error {
	local := el.Local()
	switch local {
	case "number":
		if _, hasValue := el.AttrLocal("value"); hasValue {
			for _, excl := range []string{"select", "count", "from", "level"} {
				if _, ok := el.AttrLocal(excl); ok {
					return errAt(el, "err:XTSE0975: xsl:number value attribute excludes %s", excl)
				}
			}
		}
	case "for-each-group":
		n := 0
		for _, g := range []string{"group-by", "group-adjacent", "group-starting-with", "group-ending-with"} {
			if _, ok := el.AttrLocal(g); ok {
				n++
			}
		}
		if n != 1 {
			return errAt(el, "err:XTSE1080: xsl:for-each-group requires exactly one grouping attribute (got %d)", n)
		}
	case "apply-templates":
		if m, ok := el.AttrLocal("mode"); ok && !strings.HasPrefix(m, "#") {
			if err := checkPrefixBound(el, xmltree.TrimSpace(m)); err != nil {
				return err
			}
		}
	case "output":
		if m, ok := el.AttrLocal("method"); ok {
			mt := xmltree.TrimSpace(m)
			if !isLexicalQName(mt) {
				return errAt(el, "err:XTSE1570: xsl:output method=%q is not a valid EQName", m)
			}
			if !strings.Contains(mt, ":") {
				switch mt {
				case "xml", "html", "xhtml", "text", "json", "adaptive":
				default:
					return errAt(el, "err:XTSE1570: xsl:output method=%q must be xml, html, xhtml, text, json, or adaptive", m)
				}
			}
		}
	}
	return nil
}

// checkDuplicateParams reports two xsl:with-param (XTSE0670) or two xsl:param
// (XTSE0580) of one name among the children of el.
func checkDuplicateParams(el *xmltree.Node, specs *specCache) error {
	type param struct {
		spec         *vSpec
		space, local string
	}
	var few [8]param
	seen := few[:0]
	var many map[param]bool // in place of seen, where there are many
	for _, ch := range el.Children {
		if ch.Kind != xmltree.KindElement {
			continue
		}
		spec := specs.of(ch)
		if spec != paramSpec && spec != withParamSpec {
			continue
		}
		name, _ := ch.AttrLocal("name")
		q := resolveQName(ch, name)
		p := param{spec, q.Space, q.Local}
		if many != nil && many[p] || many == nil && slices.Contains(seen, p) {
			code := "XTSE0670"
			if spec == paramSpec {
				code = "XTSE0580"
			}
			return errAt(ch, "err:%s: duplicate xsl:%s name %q", code, ch.Local(), name)
		}
		switch {
		case many != nil:
			many[p] = true
		case len(seen) < len(few):
			seen = append(seen, p)
		default:
			many = map[param]bool{p: true}
			for _, p := range seen {
				many[p] = true
			}
		}
	}
	return nil
}

var paramSpec, withParamSpec, overrideSpec = xsltElemSpecs["param"], xsltElemSpecs["with-param"], xsltElemSpecs["override"]

// validateModeList checks xsl:template/@mode (XTSE0550: tokens must be valid,
// non-duplicate, and #all must appear alone).
func validateModeList(el *xmltree.Node, mode string) error {
	toks := xmltree.Fields(mode)
	if len(toks) == 0 {
		return errAt(el, "err:XTSE0550: empty mode list")
	}
	seen := map[string]bool{}
	for _, tok := range toks {
		if seen[tok] {
			return errAt(el, "err:XTSE0550: duplicate mode token %q", tok)
		}
		seen[tok] = true
		switch tok {
		case "#all":
			if len(toks) > 1 {
				return errAt(el, "err:XTSE0550: #all must be the only mode token")
			}
		case "#default", "#unnamed":
		default:
			if !isLexicalQName(tok) {
				return errAt(el, "err:XTSE0550: mode token %q is not a valid QName", tok)
			}
			if err := checkPrefixBound(el, tok); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkPrefixBound reports XTSE0280 for a prefixed QName whose prefix has no
// in-scope namespace binding.
func checkPrefixBound(el *xmltree.Node, qname string) error {
	// Whitespace-normalize first, like every other reader of a QName-typed
	// attribute: " Q{uri}local " is an EQName, not a prefix " Q{http"
	// (call-template-0109).
	qname = xmltree.TrimSpace(qname)
	i := strings.IndexByte(qname, ':')
	if i <= 0 || strings.HasPrefix(qname, "Q{") {
		return nil
	}
	prefix := qname[:i]
	if _, ok := el.LookupPrefix(prefix); !ok {
		return errAt(el, "err:XTSE0280: prefix %q in %q has no namespace binding", prefix, qname)
	}
	return nil
}

// isXSDDecimalLexical reports whether s is a valid xs:decimal lexical form
// (optional sign, digits, optional fractional part; no exponent) — the shape
// required of an [xsl:]version attribute value (XTSE0110).
func isXSDDecimalLexical(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '+' || s[0] == '-' {
		s = s[1:]
	}
	if s == "" {
		return false
	}
	dot := false
	digits := false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digits = true
		case r == '.' && !dot:
			dot = true
		default:
			return false
		}
	}
	return digits
}

func fieldSet(s string) map[string]bool {
	if s == "" || s == "empty" {
		return nil
	}
	out := map[string]bool{}
	for _, f := range xmltree.Fields(s) {
		out[f] = true
	}
	return out
}

// isLexicalQName checks NCName(':'NCName)? (also accepting EQName Q{uri}local).
// Leading/trailing whitespace is stripped first, matching the whitespace
// normalization a QName-typed attribute undergoes (call-template-0109);
// INTERNAL whitespace (name="a b") is still rejected.
func isLexicalQName(s string) bool {
	s = xmltree.TrimSpace(s)
	if strings.HasPrefix(s, "Q{") {
		i := strings.IndexByte(s, '}')
		if i < 0 {
			return false
		}
		return isNCName(s[i+1:])
	}
	if i := strings.IndexByte(s, ':'); i >= 0 {
		return isNCName(s[:i]) && isNCName(s[i+1:])
	}
	return isNCName(s)
}

// isNCName is the XML Names NCName production (xmltree.IsNCName: the XML 1.0
// 5th edition characters, the same ones the XPath lexer and xs:NCName casting
// accept), so xsl:element, xsl:attribute, xsl:namespace and
// xsl:processing-instruction judge a name exactly as the rest of the engine.
func isNCName(s string) bool { return xmltree.IsNCName(s) }

// isPackageVersion (the PackageVersion grammar) lives in shadow.go, used by
// checkPackageAttrs — that runs AFTER shadow-attribute expansion, which this
// file's static validation pass runs too early in compile to do correctly.

// checkXSLTBooleanAttr reports XTSE0020 unless v is in the XSLT boolean lexical
// space ("yes"/"no" plus the xs:boolean forms), ignoring surrounding whitespace.
func checkXSLTBooleanAttr(el *xmltree.Node, name, v string) error {
	switch xmltree.TrimSpace(v) {
	case "yes", "no", "true", "false", "1", "0":
		return nil
	}
	return errAt(el, "err:XTSE0020: %s=%q is not an XSLT boolean", name, v)
}

// misplacedCode is the error of an element at a place where it is not allowed:
// xsl:include and xsl:import have codes of their own (XSLT 3.0 §3.11).
func misplacedCode(local string) string {
	switch local {
	case "include":
		return "XTSE0170"
	case "import":
		return "XTSE0190"
	}
	return "XTSE0010"
}

// isTopLevel reports whether el is a declaration at the top level of a module or
// in an xsl:override.
func isTopLevel(el *xmltree.Node) bool {
	p := el.Parent
	if p == nil || p.Space() != NS {
		return false
	}
	switch p.Local() {
	case "stylesheet", "transform", "package", "override":
		return true
	}
	return false
}

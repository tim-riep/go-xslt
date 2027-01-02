// Package xslt compiles XSLT stylesheets into an instruction tree and executes
// transformations against a source document. It targets a useful subset of
// XSLT 1.0/3.0 (template rules, modes, the common instructions, AVTs) built on
// the internal xpath evaluator. Coverage grows toward full XSLT 3.0 over time.
package xslt

import (
	"context"
	"fmt"
	"github.com/tim-riep/go-xslt/internal/fileuri"
	"github.com/tim-riep/go-xslt/internal/fsaccess"
	"iter"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tim-riep/go-xslt/internal/slab"
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// NS is the XSLT namespace URI.
const NS = "http://www.w3.org/1999/XSL/Transform"

// xmlnsURI is the reserved namespace URI XML itself uses for xmlns
// declarations: never a legal namespace for a constructed name (XTDE0835/
// XTDE0865/XTDE0905 — namespace-2621/2622/2623).
const xmlnsURI = "http://www.w3.org/2000/xmlns/"

// xpathFunctionsNS is the standard XPath/XQuery function namespace: XSLT's
// own no-prefix "instruction" functions (document, key, current, …) are
// formally members of it too, so an explicit fn: prefix bound here also
// resolves them (document-0301).
const xpathFunctionsNS = "http://www.w3.org/2005/xpath-functions"

// xsNS is the XML Schema namespace URI (xs: type constructor names).
const xsNS = "http://www.w3.org/2001/XMLSchema"

// isReservedNS reports whether uri is one of the namespaces XSLT 3.0 §3.5.2
// reserves — a user-defined xsl:function (XTSE0080), variable, or
// attribute-set name may not use one (function-1021: xs:test).
func isReservedNS(uri string) bool {
	switch uri {
	case NS, xsNS, "http://www.w3.org/2001/XMLSchema-instance",
		xpathFunctionsNS, "http://www.w3.org/2005/xpath-functions/math",
		"http://www.w3.org/2005/xpath-functions/map",
		"http://www.w3.org/2005/xpath-functions/array",
		"http://www.w3.org/XML/1998/namespace":
		return true
	}
	return false
}

// CompileError carries a source line/column.
type CompileError struct {
	Line, Col int
	Msg       string
	cause     *xpath.Error  // what fn:error, xsl:message or xsl:assert raised, for its code and value
	el        *xmltree.Node // where it arose, if that is known
	module    string        // of an error in a stylesheet fn:transform ran, or in the source
	source    bool          // the place is in the source document
	more      []*CompileError
}

// SourceError is the error of a source document, read from uri, that cannot be parsed;
// one read from nowhere is called "Source".
func SourceError(err error, uri string) error {
	pe, ok := err.(*xmltree.ParseError)
	if !ok {
		return err
	}
	if uri == "" {
		uri = "Source"
	}
	return &CompileError{Line: pe.Line, Col: pe.Col, Msg: "source: " + pe.Msg, module: uri, source: true}
}

// OfSource reports whether err is the error of a source document.
func OfSource(err error) bool {
	ce, ok := err.(*CompileError)
	return ok && ce.source
}

// Module returns the file Line and Col are a place in, if it is not the first module
// of the stylesheet.
func (e *CompileError) Module() string {
	if e.module != "" || e.Line == 0 {
		return e.module
	}
	return moduleOf(e.el)
}

// Unwrap gives an xsl:catch the code and the value of the error itself.
func (e *CompileError) Unwrap() error {
	if e.cause == nil {
		return nil
	}
	return e.cause
}

// inNested is an error of a stylesheet that fn:transform ran, whose first module is
// path: that file is named with the place, and without one the place is dropped, for
// it is none in the calling stylesheet.
func inNested(err error, path string) error {
	ce, ok := err.(*CompileError)
	if !ok || ce.Line == 0 {
		return err
	}
	cp := *ce
	if cp.module = ce.Module(); cp.module == "" {
		cp.module = path
	}
	if cp.module == "" {
		cp.Line, cp.Col = 0, 0
	}
	cp.el = nil
	return &cp
}

func (e *CompileError) Error() string { return e.Msg }

func errAt(el *xmltree.Node, format string, args ...any) *CompileError {
	if n := len(args); n > 1 {
		// "bad select %q: %v": the error of an expression begins with its text, too.
		if err, ok := args[n-1].(error); ok {
			if src, ok := args[n-2].(string); ok {
				if rest, ok := strings.CutPrefix(err.Error(), fmt.Sprintf("xpath %q: ", src)); ok {
					args = append(args[:n-1:n-1], rest)
				}
			}
		}
	}
	e := &CompileError{Msg: fmt.Sprintf(format, args...)}
	if el != nil {
		e.Line, e.Col, e.el = int(el.Line), int(el.Col), el
	}
	return e
}

// checkPatternGroupingFuncs rejects a match pattern that statically calls
// current-group() (XTSE1060) or current-grouping-key() (XTSE1070): neither
// has a defined value in the context a pattern is evaluated in, so the error
// applies regardless of whether the pattern is ever matched against a node.
func checkPatternGroupingFuncs(el *xmltree.Node, pat *xpath.Pattern) error {
	if pat == nil {
		return nil
	}
	if pat.UsesFunction("current-group") {
		return errAt(el, "err:XTSE1060: current-group() may not be used within a pattern")
	}
	if pat.UsesFunction("current-grouping-key") {
		return errAt(el, "err:XTSE1070: current-grouping-key() may not be used within a pattern")
	}
	if pat.UsesFunction("current-merge-group") {
		return errAt(el, "err:XTSE3470: current-merge-group() may not be used within a pattern")
	}
	if pat.UsesFunction("current-merge-key") {
		return errAt(el, "err:XTSE3500: current-merge-key() may not be used within a pattern")
	}
	return nil
}

// Output captures xsl:output settings.
type Output struct {
	Method             string
	Indent             bool
	OmitXMLDeclaration bool
	Encoding           string
	UseCharacterMaps   []string // xsl:output/@use-character-maps (QName list)
	DoctypePublic      string   // xsl:output/@doctype-public
	DoctypeSystem      string   // xsl:output/@doctype-system
	// NoEscapeURIAttributes is the negated sense of xsl:output/@escape-uri-attributes
	// (default "yes") so the zero value keeps the spec default (escaping ON)
	// without every Output/SerializeOptions literal having to opt in.
	NoEscapeURIAttributes bool
	// Standalone is xsl:output/@standalone ("yes"/"no"); "" means omitted
	// (the spec default — no standalone pseudo-attribute is written).
	Standalone string
	// MediaType is xsl:output/@media-type; "" keeps the serializer's
	// method-based default (text/html) for the html/xhtml content-type meta.
	MediaType string
	// NoContentType is the negated sense of xsl:output/@include-content-type
	// (default "yes") — same zero-value-keeps-default pattern as
	// NoEscapeURIAttributes.
	NoContentType bool
	// CDATASectionElements / SuppressIndentation are xsl:output/@cdata-section-elements
	// and @suppress-indentation: whitespace-separated QName lists.
	CDATASectionElements []xmltree.Name
	SuppressIndentation  []xmltree.Name
	// HTMLVersion is xsl:output/@html-version.
	HTMLVersion string
	// ByteOrderMark is xsl:output/@byte-order-mark: a leading U+FEFF is
	// prepended to the serialized output when set.
	ByteOrderMark bool
	// Version is xsl:output/@version (the serialization version, e.g. an XML
	// version "1.0"/"1.1" or an HTML version); "" means unspecified.
	Version string
	// NormalizationForm is xsl:output/@normalization-form ("" / "none" /
	// "NFC" / "NFD" / "NFKC" / "NFKD" are the ones this serializer accepts;
	// anything else is a serialization error, SESU0011).
	NormalizationForm string
	// UndeclarePrefixes is xsl:output/@undeclare-prefixes.
	UndeclarePrefixes bool
	// InlineCharMap holds character mappings that came from a serialization
	// PARAMETER DOCUMENT (xsl:output/@parameter-document), which spells out
	// output:character-map entries inline instead of naming an
	// xsl:character-map declaration. It is merged with the named maps at
	// serialization time.
	InlineCharMap map[rune]string
	// ItemSeparator / HasItemSeparator are xsl:output/@item-separator: the
	// string written between adjacent ITEMS of the result sequence during
	// serialization (sequence normalization). When one is in force the result
	// root is built with NoAtomicMerge so adjacent atomic items stay discrete
	// instead of being merged with the default single space.
	ItemSeparator    string
	HasItemSeparator bool
	// BuildTree is xsl:output/@build-tree (an XSLT-level attribute, not a
	// serialization parameter): "" leaves it unspecified, in which case the
	// method decides — see outputIsRaw.
	BuildTree string
	// JSONNodeOutputMethod is json-node-output-method: the output method used
	// to render a NODE that appears inside a value serialized by the json
	// output method. "" means the spec default, xml.
	JSONNodeOutputMethod string
	// AllowDuplicateNames is allow-duplicate-names: whether two map keys whose
	// string values coincide may produce duplicate JSON object names instead
	// of raising SERE0022.
	AllowDuplicateNames bool
}

// outputIsRaw reports whether this output definition must collect the result as
// a RAW ITEM SEQUENCE rather than as result-tree content.
//
// Only the two value-serializing output methods need that: json and adaptive
// render maps, arrays, function items and typed atomic values by their own
// rules, so each must survive collection intact rather than being flattened
// into text. XSLT 3.0's @build-tree defaults to "no" for exactly those two
// methods, and an explicit build-tree="yes" opts back out.
//
// build-tree="no" under a NODE-TREE method (xml/html/xhtml/text) deliberately
// does NOT switch this on: there the raw sequence still goes through the
// serializer's own sequence normalization, which joins adjacent atomic items
// with a space — which is precisely what this engine models during collection
// (result-document-0305: build-tree="no" method="xml" over "1 to 2" must still
// serialize as "1 2", not "12"). Its other observable effect, the
// item-separator, is handled by Output.HasItemSeparator independently.
func outputIsRaw(o Output) bool {
	if o.Method != "json" && o.Method != "adaptive" {
		return false
	}
	switch xmltree.TrimSpace(o.BuildTree) {
	case "yes", "true", "1":
		return false
	}
	return true
}

// yesTrue widens an xsl:output boolean-style attribute value: XSLT 1.0/2.0
// only recognize "yes", but XSLT 3.0 relaxed several of these (indent,
// omit-xml-declaration, ...) to accept the xs:boolean lexical forms too
// (output-0106a/0110a/0110b/0116b/0148a use indent="true"/"0" etc. under
// version="3.0"). Accepting them unconditionally is safe: a 1.0/2.0
// stylesheet has no legitimate reason to rely on "true" being silently
// treated as false.
func yesTrue(v string) bool {
	switch xmltree.TrimSpace(v) {
	case "yes", "true", "1":
		return true
	default:
		return false
	}
}

// VarDef is a variable or parameter definition (top-level or local).
type VarDef struct {
	name          xmltree.Name
	sel           *xpath.Parsed
	body          []instruction
	el            *xmltree.Node
	isParam       bool
	tunnel        bool      // xsl:param/with-param tunnel="yes"
	key           string    // what a local xsl:variable is bound as (nameMemo.keyOf)
	as            string    // @as sequence type: content form yields the raw sequence, not a doc fragment
	requiredParam bool      // xsl:param required="yes" (XTDE0700 when not supplied)
	asString      bool      // as FuncDef.asString
	shape         listShape // the body's, where as is given and it is no single xsl:sequence
	plainText     bool      // no @as, and the body makes nothing but text (plainText)
	importPrec    int       // for global duplicate detection (XTSE0630)
	// staticVal/hasStatic carry the value the static pass settled for a
	// static="yes" declaration. It is the variable's value at run time too —
	// re-evaluating @select then would resolve a name against the DYNAMIC
	// declarations, where a non-static variable of the same name and higher
	// precedence shadows the static one the static expression bound to
	// (static-027: q="{$p+10}" is 11, not 10).
	staticVal xpath.Object
	hasStatic bool
	// unread: nothing in the stylesheet refers to this global variable, so it
	// is not evaluated to find out whether that fails (XSLT 3.0 §2.14).
	unread bool
}

// Template is a compiled template rule.
type Template struct {
	shape       listShape      // of the body
	pattern     *xpath.Pattern // compiled match pattern (nil for named-only templates)
	matchSrc    string
	name        string
	mode        string
	priority    float64
	hasPriority bool
	body        []instruction
	params      []*VarDef
	el          *xmltree.Node
	order       int
	importPrec  int      // import precedence (higher = wins); from the module
	importLo    int      // lowest precedence this template's module imports (see modChildren.importLo)
	modeToks    []string // parsed @mode list (nil when mode is a single plain name)
	pkg         string   // its package (Stylesheet.pkgKey): "#all" means the modes of that one
	as          string   // @as declared return sequence type (XTTE0505 on mismatch)
	// visibility is @visibility as written ("" = the default, private). Only
	// consulted when a template is selected as the entry point ACROSS a
	// package boundary (fn:transform's package-based invocation).
	visibility string
	// ctxItem is the template's xsl:context-item declaration (XSLT 3.0 §6.4),
	// lifted out of the body by splitContextItem; nil when it has none.
	ctxItem *contextItemDecl
	// alone is the one-element candidate list []*Template{t} that
	// matchingTemplates returns when t is the only rule matching a node — by
	// far the common case — instead of allocating one per matched node. Set
	// once at the end of the compile (finishTemplates), read-only afterwards;
	// its capacity is 1, so an append by any holder copies.
	alone []*Template
	// ctxFree records that the match pattern reads nothing of its Context
	// but the default element namespace (xpath.Pattern.NeedsOnlyDefaultNS),
	// so matchingTemplates matches it without building a full one. Set with
	// alone, after every pattern rewrite; false (the ordinary path) for a
	// template the finishing pass never saw.
	ctxFree bool
	// lastName is the local name every node has that the pattern matches, ""
	// if there is not one name (xpath.Pattern.LastNames). Set with alone.
	lastName string
	// versionOK records that checkBackwardsCompatVersion passed for el when
	// the compile finished. Its answer depends only on el's own @version and
	// its module's registered features, both fixed by then, so a call need
	// not repeat the registry lookup; false means "check at the call" (the
	// ordinary path), also for a template the finishing pass never saw.
	versionOK bool
	tail      bool // it calls itself in tail position (markTailCalls)
	keeps     bool // its body may bind something, or it calls itself: runFramedTemplate
	asString  bool // as FuncDef.asString
}

// lastNameOf is what Template.lastName holds.
func lastNameOf(p *xpath.Pattern) string {
	name, one := "", true
	if p == nil || !p.LastNames(func(_ xmltree.Kind, local string) {
		one = one && (name == "" || name == local)
		name = local
	}) || !one {
		return ""
	}
	return name
}

// finishTemplates fills in each template's read-only alone list (see
// Template.alone) and its ctxFree and versionOK flags.
func finishTemplates(ss *Stylesheet) {
	all := slices.Clone(ss.templates)
	for i, t := range ss.templates {
		t.alone = all[i : i+1 : i+1]
		t.ctxFree = t.pattern != nil && t.pattern.NeedsOnlyDefaultNS()
		t.lastName = lastNameOf(t.pattern)
		t.versionOK = checkBackwardsCompatVersion(t.el) == nil
	}
}

// Stylesheet is a compiled stylesheet.
type Stylesheet struct {
	// nested are the stylesheets fn:transform compiled for this one.
	nested nestedSheets
	// kept are documents its runs have read.
	kept keptDocs
	// files is the compile's file guard (see CompileFromFS), nil for none.
	files *fsaccess.Guard
	// feat are the optional capabilities the stylesheet was compiled with.
	feat Features
	// packages is the host-supplied library-package registry this stylesheet
	// was compiled with; fn:transform's package-based invocation resolves
	// against the same set (transform-005/006).
	packages []PackageSource
	// accumulators are the compiled xsl:accumulator declarations.
	accumulators []*acc2Def
	templates    []*Template
	modeRules    modeRuleSet // the template rules by mode, filed as runs need them
	// named holds the named templates by expanded name ("{uri}local"); see
	// templateFor.
	named       map[string]*Template
	output      Output
	globals     []*VarDef
	space       spaceRules             // the principal package's xsl:strip-space and xsl:preserve-space
	spacePkg    map[string]*spaceRules // those of the packages it uses, by package key (space.go)
	keys        []*KeyDef
	functions   map[string]*FuncDef                       // by funcKey(name, arity) — see funcKey
	modes       map[string]*ModeDef                       // mode name ("" = unnamed) -> EFFECTIVE declaration (populated by resolveModeDecls)
	modeDecls   map[string][]*ModeDef                     // every raw xsl:mode declaration, by name, before precedence resolution
	attrSets    map[string][]attrSetDecl                  // xsl:attribute-set name -> its declarations, in document order
	decFmts     map[string]xpath.DecimalFormat            // xsl:decimal-format name ("" = default) — final, resolved values (checkDecimalFormatConflicts)
	decFmtsPkg  map[string]map[string]xpath.DecimalFormat // per-package formats when several packages take part (scope.go)
	decFmtDecls map[string][]decFmtDecl                   // every raw declaration seen, by name, before precedence resolution
	charMaps    map[string]*xmltree.Node                  // xsl:character-map declarations by name (resolved lazily)
	// NoNextMatch reports that no module of the stylesheet — used packages
	// and overrides included, since one compiler compiles them all — holds
	// an xsl:next-match or xsl:apply-imports instruction: nothing can ever
	// read the current template rule's remaining candidates, so a run of
	// such a stylesheet need not keep them (the applyStack). It is decided
	// by the compiler from the instructions it compiled (compileElement),
	// and is false for a stylesheet built any other way.
	NoNextMatch bool
	usesDOE     bool // something is written with disable-output-escaping
	// schema is the components xsl:import-schema brought in, nil when none
	// were (or when the run is not schema-aware). Every OTHER consumer reaches
	// them through schemaForElement, keyed by the stylesheet element an
	// expression is written on; this field exists for source-document
	// validation, which has no such element.
	schema *importedSchema
	// stripInputTypes is input-type-annotations="strip" (XSLT 3.0 §3.11),
	// declared on ANY module of the package: the transformation then sees
	// every input document as untyped regardless of what the host supplied.
	// Only observable once something can actually annotate input — see
	// validateSourceDocument.
	stripInputTypes     bool
	namedOutputs        map[string]Output // named xsl:output declarations (for xsl:result-document/@format)
	globalCtxUse        string            // xsl:global-context-item/@use ("" = no declaration)
	globalCtxAs         string            // xsl:global-context-item/@as ("" = none)
	globalCtxEl         *xmltree.Node     // the declaration, for resolving @as
	hasXPathDefaultNS   bool              // any module uses xpath-default-namespace (skip the walk otherwise)
	hasXMLBase          bool              // any module uses xml:base
	hasDefaultCollation bool              // any module uses [xsl:]default-collation (skip the walk otherwise)
	// hasBackwardsCompat records whether ANY module carries a [xsl:]version
	// attribute below 2.0 anywhere in the tree (including the stylesheet
	// root's own @version, which is how the whole ~2000-case XSLT 1.0 default
	// suite is written) — so eval's per-node inBackwardsCompatScope walk is
	// skipped entirely for a stylesheet that could never trigger it. Genuine
	// 1.0-compatible RELAXATIONS still only apply when the stylesheet was
	// compiled with Features.BackwardsCompatible; this flag alone changes no behaviour.
	hasBackwardsCompat bool
	scopes             scopeStore // the static scopes of its modules (scopeAt)
	// principalVersionIsOne records whether the PRINCIPAL stylesheet
	// module's own outermost element declares @version="1.0" EXACTLY (not
	// merely <2.0 — XSLT 3.0's default-output-method carve-out for backward-
	// compatible processing, quoted verbatim in the "backwards" test-set's
	// own -019/-019b comment, names the value 1.0 specifically). Consulted
	// only under Features.BackwardsCompatible (transform.go's implicit-xhtml-result
	// default-method override); false changes nothing.
	principalVersionIsOne bool
	charMapPrec           map[string]int // xsl:character-map: name -> import precedence it was declared at (XTSE1580)
	// defaultMode is the DEFAULT INITIAL MODE: the default mode in scope for
	// the principal stylesheet module's root element ([xsl:]default-mode,
	// XSLT 3.0). "" (the unnamed mode) when the attribute is absent, which is
	// the pre-3.0 behaviour. Used only when the caller does not name an
	// initial mode itself.
	defaultMode string
	// isPackage records whether the compiled module's OWN root element was
	// literally xsl:package, as opposed to xsl:stylesheet/xsl:transform (an
	// "implicit package" per XSLT 3.0 §3.5.1). Gates the one default that
	// genuinely differs between the two: an xsl:mode declaration's default
	// @visibility is "private" (XSLT 3.0's own xsl:mode attribute table), but
	// only inside a real xsl:package — an ordinary top-level stylesheet's
	// modes stay unenforced here for backward compatibility with pre-3.0
	// processors that had no visibility concept at all (mode-1801/1902 name
	// an unstated-visibility mode as their initial mode and must still
	// succeed). See its one read, in TransformEntry's initial-mode check.
	isPackage bool
	// exposedIgnored records the symbolic names ("kind#clarkName", e.g.
	// "template#{uri}local") an xsl:expose element NAMED, when that element
	// itself was dropped by forwards-compatible processing (a validly-placed
	// but version-unrecognized xsl:expose — xsl:expose is otherwise rejected
	// outright as an unsupported optional feature, see decls.go). xsl:expose
	// is exactly the mechanism XSLT 3.0 gives for granting a component
	// visibility WITHOUT annotating the component itself, so a named
	// template this engine cannot fully honor such a declaration for must
	// not be enforced as private-by-default either (forwards-011: a
	// same-shaped, but version-recognized, xsl:expose is the ONLY thing
	// that would make its "go" template eligible as an initial template —
	// dropping the declaration silently while still enforcing the
	// component's bare default would make an unimplemented optional
	// feature look like a hard rejection instead of the graceful
	// non-effect forwards-compatible processing promises). Consulted only
	// by the one check this narrowly needs — see its use in TransformEntry.
	exposedIgnored map[string]bool
	// principalRoot is the principal package's root element.
	principalRoot *xmltree.Node
	// pkgs maps the top element of each module to the copy of the package it
	// belongs to; nil unless several packages take part (link.go).
	pkgs map[*xmltree.Node]*pkgInst
	// implicitPrivateModes: modes named only by a template's @mode that an
	// xsl:expose made private (so they are not eligible initial modes).
	implicitPrivateModes map[string]bool
}

// attrSetDecl is one xsl:attribute-set declaration's own use-attribute-sets
// and body. Two xsl:attribute-set elements sharing a name are merged as
// SEPARATE UNITS in document order (each one's own use-attribute-sets
// expanded immediately before its own body), not by globally hoisting every
// declaration's use-attribute-sets ahead of every declaration's body —
// attribute-set-1512 pins down the exact interleaving this produces.
type attrSetDecl struct {
	el   *xmltree.Node
	uses []string
	body []instruction
	// streamable records the declaration's own streamable="yes", which
	// XTSE0730 makes binding on every set it references.
	streamable bool
	// original is what this declaration REPLACED when it is an xsl:override of
	// a used package's attribute set; use-attribute-sets="xsl:original"
	// expands to it (XSLT 3.0 §3.6.3.2).
	original []attrSetDecl
	// abstract: declared visibility="abstract" — it has no body to run.
	abstract bool
}

// KeyDef is a compiled xsl:key declaration. Its value is produced either by a
// @use expression or (when @use is absent) a sequence-constructor body — the
// same select-attribute-or-content pattern xsl:variable/xsl:param/xsl:sort
// use (key-073/074: a body of xsl:for-each/xsl:sequence computing the values).
type KeyDef struct {
	name         string
	match        *xpath.Pattern
	use          *xpath.Parsed
	body         []instruction
	composite    bool   // @composite="yes"/"1"/"true": the use value's items form ONE compound tuple key, not a multi-value key (key-096/097)
	hasComposite bool   // whether @composite was explicitly specified (XTSE1222)
	collURI      string // resolved @collation, else in-scope default-collation ("" = codepoint)
	el           *xmltree.Node
}

// FuncDef is a compiled xsl:function (user-defined function).
type FuncDef struct {
	shape      listShape // of the body, where its value may be gathered in a list
	name       xmltree.Name
	params     []*VarDef
	body       []instruction
	el         *xmltree.Node
	as         string // @as declared return sequence type (XTTE0780 on mismatch)
	importPrec int    // import precedence (XTSE0770: a same-name/arity redeclaration at the SAME precedence is an error; higher precedence legitimately overrides)
	// visibility is @visibility as written ("" = the default, private). It
	// gates the two places where a function must be PUBLIC or FINAL to be
	// reachable: the static context of xsl:evaluate (XTDE3160) and selection
	// as the initial entry function (XTDE0041).
	visibility string
	// memoize marks a function the stylesheet has declared repeatable:
	// new-each-time="no" (two calls with the same arguments must return the
	// SAME nodes, not merely equal ones) or cache="yes" (a request to reuse
	// results). Both make the result a pure function of the arguments, so it
	// is computed once per distinct argument tuple — see engine.funcMemo.
	// deterministic is set for the first of the two, which is no hint.
	memoize, deterministic bool
	// valued marks a body whose value is computed without a temporary tree
	// (valueShaped); wantsNodes is xpath.SeqTypeWantsNodes(as).
	valued, wantsNodes bool
	asString           bool // as is xs:string, with or without an occurrence indicator
	tail               bool // it calls itself in tail position (markTailCalls)
	// unnamed is the key of the unnamed mode of its package, the current mode
	// of its body (modeKey).
	unnamed string
	sig     funcSig // made for the first function item
}

// instruction is one compiled template-body item.
type instruction interface{ instr() }

// execer is implemented by registry-based instructions (instr_*.go). When an
// instruction implements it, execInstr dispatches here instead of the legacy
// type switch.
type execer interface {
	exec(eng *engine, r rt, out *xmltree.Node) error
}

// instrRegistry maps an xsl: instruction local-name to its compiler. Each
// instr_<name>.go registers via init(); compileElement checks this before the
// legacy switch. This is a package-var literal so init() additions are safe.
var instrRegistry = map[string]func(c *compiler, el *xmltree.Node) (instruction, error){}

type litElement struct {
	name    xmltree.Name
	attrs   []litAttr
	ns      *scopeNS // the namespaces it declares
	body    []instruction
	useSets []string
	el      *xmltree.Node // the stylesheet element itself, for its in-scope namespaces (avt-2101)
	// val is the xsl:validation / xsl:type request (XSLT 3.0 §24.4), nil
	// unless this run is schema-aware — see schema_validation.go.
	val *valRequest
	// noInheritNS is xsl:inherit-namespaces="no" (XSLT 3.0 §11.1.3): the
	// element children of the new element do not inherit its namespaces.
	noInheritNS bool
	// shareNS says that the element may leave its declarations to one above
	// it with the same ones, or serve those below it (engine.shareScope).
	shareNS bool
}
type litAttr struct {
	name  xmltree.Name
	value *avt
}
type litText struct{ text string }

type valueOf struct {
	sel *xpath.Parsed
	el  *xmltree.Node
	// @separator, an attribute value template. When absent (nil) the default
	// separator of XSLT 3.0 §5.8.2 applies: a single space for the @select
	// form, a zero-length string for the sequence-constructor form
	// (attribute-set-1811 g/h, construct-node-012).
	sep  *avt
	doe  bool          // disable-output-escaping="yes"
	body []instruction // when @select is absent (3.0 content form)
}
type applyTemplates struct {
	sel    *xpath.Parsed
	mode   string
	sorts  []sortKey
	params []*VarDef
	el     *xmltree.Node
	tail   int           // see markTailCalls
	owner  *xmltree.Node // the xsl:template it is in, with tail
}
type forEach struct {
	sel   *xpath.Parsed
	sorts []sortKey
	body  []instruction
	el    *xmltree.Node
	// itself says that body is no more than <xsl:sequence select="."/>, and fixed that
	// the order of the sorts depends on nothing but the nodes sorted (sortMemo).
	itself, fixed bool
	shape         listShape   // of body
	join          *forEach    // the loop to run instead (loopjoin.go)
	long          atomic.Bool // it had loopJoinMin items or more once
}
type ifInstr struct {
	test  *xpath.Parsed
	body  []instruction
	el    *xmltree.Node
	shape listShape // of body
}
type chooseInstr struct {
	whens     []whenClause
	otherwise []instruction
	shape     listShape // of otherwise
}
type whenClause struct {
	test  *xpath.Parsed
	body  []instruction
	el    *xmltree.Node
	shape listShape
}
type localVar struct {
	def *VarDef
	// unused marks a variable no later sibling (or its descendants) can
	// reference, so it is never evaluated: XSLT evaluates variables lazily,
	// and param-0301 relies on an unreferenced $b := $x inside a function
	// that $x itself calls NOT tripping the circularity check. It is set
	// ONLY for a select that is a bare variable reference — evaluating any
	// richer expression can surface an error the suite expects reported
	// (maps-901..906: type errors in an otherwise-unused map variable) —
	// and refs, the names such a select mentions, must all resolve in
	// scope, so an undeclared or self-referencing $x (error-XPST0008b) is
	// still raised by evaluating it.
	unused bool
	refs   []string
	// read says, once an evaluation has failed, whether anything can refer to
	// the variable: 0 not yet known, 1 no, 2 yes (failLocal).
	read atomic.Uint32
}
type callTemplate struct {
	name   string
	key    string // the expanded name, see Stylesheet.named
	params []*VarDef
	el     *xmltree.Node
	tail   int // see markTailCalls
}
type attrInstr struct {
	name *avt
	// known is the name when it is the same every time (fixedName), else nil.
	known *xmltree.Name
	ns    *avt
	sel   *xpath.Parsed // @select (XSLT 2.0+): mutually exclusive with body
	sep   *avt          // @separator (XSLT 3.0): joins a @select sequence; default " "
	body  []instruction
	el    *xmltree.Node
	// val is the [xsl:]validation / [xsl:]type request — see litElement.val.
	val *valRequest
}

// fixedName is the name of an xsl:element or xsl:attribute whose attributes hold no
// expression, and nil where they do or are wrong (an error only once it is evaluated).
func fixedName(name, ns *avt, of func(name string, hasNS bool, uri string) (*xmltree.Name, error)) *xmltree.Name {
	s, fixed := name.isConstant()
	uri := ""
	if fixed && ns != nil {
		uri, fixed = ns.isConstant()
	}
	if !fixed {
		return nil
	}
	qn, err := of(s, ns != nil, uri)
	if err != nil {
		return nil
	}
	return qn
}

type elemInstr struct {
	name    *avt
	known   *xmltree.Name // as attrInstr.known
	ns      *avt
	body    []instruction
	el      *xmltree.Node
	useSets []string
	// noInheritNS is inherit-namespaces="no": the element children this
	// instruction constructs must not inherit its namespace declarations
	// (xmltree.Node.NSBarrier).
	noInheritNS bool
	// val is the [xsl:]validation / [xsl:]type request — see litElement.val.
	val *valRequest
}
type textInstr struct {
	text string
	doe  bool // disable-output-escaping="yes"
}
type copyInstr struct {
	body    []instruction
	el      *xmltree.Node
	useSets []string
	sel     *xpath.Parsed // @select (XSLT 3.0+): the item to copy, overriding the context item
	// noInheritNS is inherit-namespaces="no" — see elemInstr.noInheritNS.
	noInheritNS bool
	// noCopyNS is copy-namespaces="no" — see copyOf.noCopyNS.
	noCopyNS bool
	// val is the [xsl:]validation / [xsl:]type request — see litElement.val.
	val *valRequest
}
type copyOf struct {
	sel *xpath.Parsed
	el  *xmltree.Node
	// copyAccumulators is @copy-accumulators="yes": the copied nodes keep the
	// accumulator values of the nodes they were copied from (XSLT 3.0
	// §18.2.4). See engine.recordAccOrigin.
	copyAccumulators bool
	// noCopyNS is copy-namespaces="no": the copy keeps only the namespace
	// bindings its own name (or an attribute name) actually needs.
	noCopyNS bool
	// val is the [xsl:]validation / [xsl:]type request — see litElement.val.
	val *valRequest
}
type commentInstr struct {
	sel  *xpath.Parsed // @select (XSLT 2.0+): mutually exclusive with body
	body []instruction
	el   *xmltree.Node
}
type piInstr struct {
	name *avt
	sel  *xpath.Parsed // @select (XSLT 2.0+): mutually exclusive with body
	body []instruction
	el   *xmltree.Node
}
type sequenceInstr struct {
	sel  *xpath.Parsed
	body []instruction // when @select is absent (3.0 content form)
	el   *xmltree.Node
	tail int // see markTailCalls: 1 more than the instructions it is away
	// fresh says that sel gives only nodes that functions have just made (markNewNodes).
	fresh bool
}
type analyzeString struct {
	sel         *xpath.Parsed
	regex       *avt
	flags       *avt // @flags (an AVT — avt-0601)
	matching    []instruction
	nonMatching []instruction
	el          *xmltree.Node
}

type sortKey struct {
	sel       *xpath.Parsed
	body      []instruction // sequence-constructor key (XSLT 2.0+, when @select is absent)
	el        *xmltree.Node // the xsl:sort element itself (namespace context for body)
	dataType  *avt          // "text" | "number" (AVT; nil = "text")
	order     *avt          // "ascending" | "descending" (AVT; nil = "ascending")
	caseOrder *avt          // "upper-first" | "lower-first" (AVT; nil = unspecified)
	collation *avt          // @collation (nil = not given; case-order is then ignored, collations-0201)
	lang      *avt          // @lang (nil = not given)
}

func (*litElement) instr()     {}
func (*litText) instr()        {}
func (*valueOf) instr()        {}
func (*applyTemplates) instr() {}
func (*forEach) instr()        {}
func (*ifInstr) instr()        {}
func (*chooseInstr) instr()    {}
func (*localVar) instr()       {}
func (*callTemplate) instr()   {}
func (*attrInstr) instr()      {}
func (*elemInstr) instr()      {}
func (*textInstr) instr()      {}
func (*copyInstr) instr()      {}
func (*copyOf) instr()         {}
func (*commentInstr) instr()   {}
func (*piInstr) instr()        {}
func (*sequenceInstr) instr()  {}
func (*analyzeString) instr()  {}

// Compile parses and compiles an XSLT stylesheet from source text (no file
// resolution; xsl:import/include are ignored).
func Compile(src string) (*Stylesheet, error) { return CompileFrom(src, "") }

// CompileFrom compiles a stylesheet, resolving xsl:import/xsl:include relative
// to baseDir (a workspace directory). Imported modules get lower import
// precedence than the importing module.
func CompileFrom(src, baseDir string) (*Stylesheet, error) {
	return compileModule(src, baseDir, "", nil, nil, nil, CompileOptions{})
}

// CompileFromFS is CompileFrom with every file the compile reads checked by
// files (nil: no check): xsl:import/xsl:include modules, xsl:import-schema
// schema-location documents, static fn:doc/unparsed-text in use-when, and the
// external DTD subsets and entities of all of them. A module or schema
// outside the allowed directories is reported as not found. The guard is kept
// on the Stylesheet, so the runtime of fn:transform uses it too.
func CompileFromFS(src, baseDir string, files *fsaccess.Guard) (*Stylesheet, error) {
	return CompileWith(src, baseDir, CompileOptions{Files: files})
}

// CompileOptions are the per-compile settings of CompileWith.
type CompileOptions struct {
	// Files checks every file the compile and the later runs read (see
	// CompileFromFS); nil checks nothing.
	Files *fsaccess.Guard
	// Features are the optional capabilities the stylesheet is compiled
	// with; nil means DefaultFeatures().
	Features *Features
	// Packages are the library packages xsl:use-package can find.
	Packages []PackageSource
	// AllErrors asks for all static errors of a stylesheet that cannot be compiled,
	// not only the first (CompileError.More).
	AllErrors bool
	// URI is where the stylesheet was read from, its static base URI; empty:
	// the directory baseDir.
	URI string
	// StaticParams are the values the host gives for static parameters, as XPath
	// expressions, by the names hostParam knows.
	StaticParams map[string]string

	// Context, when set, ends the evaluation of static expressions (use-when,
	// static variables, shadow attributes) when it is done.
	Context context.Context

	found *foundErrors // the second compile for AllErrors
}

// CompileWith is CompileFrom with per-compile options.
func CompileWith(src, baseDir string, o CompileOptions) (*Stylesheet, error) {
	ss, err := compileModule(src, baseDir, o.URI, o.StaticParams, o.Packages, nil, o)
	if err != nil && o.AllErrors {
		err = withMore(err, func(f *foundErrors) error {
			again := o
			again.found = f
			_, err := compileModule(src, baseDir, o.URI, o.StaticParams, o.Packages, nil, again)
			return err
		})
	}
	return ss, err
}

// features resolves o.Features against the process-wide defaults.
func (o CompileOptions) features() Features {
	if o.Features != nil {
		return *o.Features
	}
	return DefaultFeatures()
}

// CompileAt compiles a stylesheet whose own retrieval location is known:
// selfPath is the file the source was read from, which becomes the module's
// static base URI (fn:static-base-uri, and the base for relative hrefs) —
// more precise than CompileFrom's directory-only base (use-when-0119).
func CompileAt(src, selfPath string) (*Stylesheet, error) {
	return compileModule(src, fileuri.Dir(selfPath), selfPath, nil, nil, nil, CompileOptions{})
}

// CompileAtWithStatic is CompileAt plus HOST-SUPPLIED STATIC PARAMETERS
// (XSLT 3.0 §3.6: xsl:param static="yes"). Each map entry's key is the
// parameter's name as the host writes it — a lexical QName resolved against
// the declaring xsl:param's in-scope namespaces, or a Q{uri}local — and its
// value an XPath expression evaluated once in the static context. A supplied
// value REPLACES the declaration's own @select before any other static
// expression runs, so use-when, static variables and shadow attributes all see
// it. Names the stylesheet does not declare as static parameters are ignored.
//
// INVARIANT: static parameters are fixed at COMPILE time, which is why they
// cannot travel with the per-run Entry.Params — a caller that caches compiled
// stylesheets must include the supplied static parameters in its cache key;
// the same source with different static parameters is a different Stylesheet.
func CompileAtWithStatic(src, selfPath string, static map[string]string) (*Stylesheet, error) {
	return compileModule(src, fileuri.Dir(selfPath), selfPath, static, nil, nil, CompileOptions{})
}

// CompileAtWithPackages is CompileAtWithStatic plus the set of LIBRARY
// PACKAGES the host makes available to xsl:use-package (XSLT 3.0 §3.5).
// Unlike xsl:import, xsl:use-package names a package rather than locating a
// file, so the mapping from package name + version to a module can only come
// from the host. A package whose PackageSource leaves Name/Version empty takes
// them from its own xsl:package/@name and @package-version.
func CompileAtWithPackages(src, selfPath string, static map[string]string, pkgs []PackageSource) (*Stylesheet, error) {
	return compileModule(src, fileuri.Dir(selfPath), selfPath, static, pkgs, nil, CompileOptions{})
}

// SchemaSource is a schema document the HOST makes available to
// xsl:import-schema, identified by file path.
//
// XSLT 3.0 §3.16 makes @schema-location only a HINT: "the processor is not
// required to use" it, and a processor that already has a schema for the
// namespace being imported may use that instead. This is the channel for
// exactly that — the W3C catalog's own <schema role="stylesheet-import"/>,
// which names the document a test's xsl:import-schema is MEANT to pick up,
// frequently one whose @schema-location hint names a file that does not exist
// (import-schema-185's "variousTypesSchemaInline.xsd").
//
// A source whose Namespace is empty is matched by reading the document's own
// @targetNamespace, which is how the catalog supplies them.
type SchemaSource struct {
	Namespace string
	Path      string
}

// CompileAtWithSchemas is CompileAtWithPackages plus the host-offered schema
// documents above. Host schemas are consulted only when the declaration's own
// @schema-location resolves to nothing, so a stylesheet whose hint works keeps
// using it.
func CompileAtWithSchemas(src, selfPath string, static map[string]string, pkgs []PackageSource, schemas []SchemaSource) (*Stylesheet, error) {
	return compileModule(src, fileuri.Dir(selfPath), selfPath, static, pkgs, schemas, CompileOptions{})
}

func compileModule(src, baseDir, selfPath string, hostStatic map[string]string, pkgs []PackageSource, hostSchemas []SchemaSource, o CompileOptions) (*Stylesheet, error) {
	files := o.Files
	feat := o.features()
	doc, err := xmltree.ParseLenient11WithBaseFS(src, baseDir, files)
	if err != nil {
		if pe, ok := err.(*xmltree.ParseError); ok {
			return nil, &CompileError{Line: pe.Line, Col: pe.Col, Msg: pe.Msg}
		}
		return nil, err
	}
	// The primary module's own retrieval location becomes its intrinsic
	// base-uri (xmltree.Node.Base): the static base URI used to resolve
	// relative hrefs in document()/doc()/unparsed-text() calls and by
	// fn:static-base-uri() when no xml:base attribute overrides it anywhere
	// in the module (document-0107/0701/1201). Only the DIRECTORY is known
	// here (the caller passes no filename), so it is given a trailing slash
	// — a directory reference, not a "file" whose last segment a relative
	// resolution would strip. filepath.Abs resolves any ".."/"." segments
	// against the process's working directory FIRST: net/url's RFC 3986
	// dot-segment removal assumes an absolute path and mangles a base that
	// itself starts with ".." (as the test harness's caller-relative
	// repoRoot() does), silently truncating to the wrong directory.
	if selfPath != "" && strings.Contains(selfPath, "://") {
		// Already a real URI rather than a bare filesystem path — e.g.
		// fn:transform's stylesheet-location can be an arbitrary retrieval
		// URI a host resolver fetched, not necessarily something on disk.
		// Report it as static-base-uri() verbatim (running it through
		// filepath.Abs below would mangle it into a bogus local path):
		// F&O 3.1 §16.3.2 states that stylesheet-location "also acts as the
		// default for stylesheet-base-uri" (fn-transform-20/21).
		doc.SetBase(selfPath)
	} else if selfPath != "" {
		abs := selfPath
		if a, err := filepath.Abs(selfPath); err == nil {
			abs = a
		}
		doc.SetBase(fileURI(abs))
	} else if baseDir != "" {
		abs := baseDir
		if a, err := filepath.Abs(baseDir); err == nil {
			abs = a
		}
		doc.SetBase(fileURI(ensureTrailingSlash(abs)))
	}
	root := xmltree.RootElement(doc)
	if root == nil {
		return nil, &CompileError{Msg: "stylesheet has no root element"}
	}

	registerFeatures(doc, feat)
	c := &compiler{baseDir: baseDir, hostStatic: hostStatic, packages: pkgs, hostSchemas: hostSchemas, files: files, feat: feat, found: o.found, ctx: o.Context}
	if b := newBudget(Limits{}, o.Context); b.interrupt != nil {
		// A function item in a static variable outlives the compile, and its context.
		finished := false
		defer func() { finished = true; b.release() }()
		c.interrupt = func() error {
			if finished {
				return nil
			}
			return b.interrupt()
		}
	}
	c.names.Memory = &c.mem.exprs
	ss := newStylesheet()
	ss.files = files.Fresh()
	ss.feat = feat
	ss.packages = pkgs
	if baseDir != "" || selfPath != "" || files.FindsURIs() {
		// A module base (xmltree.Node.Base, set above and — per module — in
		// gatherModules/loadFile below) means every eval() now needs its
		// per-node static-base walk (staticBaseFor), not just when an
		// explicit xml:base attribute is present.
		ss.hasXMLBase = true
	}

	// Simplified stylesheet: a non-xsl root is the body of a match="/" template.
	if root.Space() != NS {
		if _, ok := root.Attr(NS, "version"); !ok {
			return nil, errAt(root, "err:XTSE0150: %s", noStylesheet(root))
		}
		// Static validation (XTSE0010/0020/0090/…) applies to a simplified
		// stylesheet's body just as it does to a full xsl:stylesheet module —
		// this was previously skipped entirely for the literal-root form.
		if o.found != nil {
			o.found.validate(root)
		} else if err := validateTree(root); err != nil {
			return nil, err
		}
		// This module's own tree never reaches the scanStaticAttrs loop over
		// mods below (this branch returns before it), so a simplified
		// stylesheet's own xsl:version (backwards-036/037: the WHOLE
		// document root is "<out xsl:version=...>") would otherwise never
		// set ss.hasBackwardsCompat / the other ambient-property flags.
		scanStaticAttrs(root, ss)
		ss.principalVersionIsOne = principalVersionIsOne(root)
		tmpl := &Template{matchSrc: "/", el: root}
		tmpl.pattern, _ = xpath.ParsePattern("/")
		body, err := c.compileSequence([]*xmltree.Node{root})
		if err != nil {
			return nil, err
		}
		tmpl.body = body
		ss.templates = append(ss.templates, tmpl)
		if err := c.checkOpenNames(ss); err != nil {
			return nil, err
		}
		ss.NoNextMatch = !c.nextMatchUsed
		return ss, nil
	}
	// A TOP-LEVEL xsl:package with no xsl:use-package children is, for every
	// purpose this processor implements, an xsl:stylesheet: the package
	// machinery (separate compilation, visibility, overriding) only becomes
	// observable once one package USES another, and xsl:use-package is still
	// rejected (decls.go). Accepting the element as a module root lets the
	// large body of test material that is simply written as xsl:package run.
	// See checkDeclaredModes for the one package-only static rule that does
	// apply to a stand-alone package.
	if root.Local() != "stylesheet" && root.Local() != "transform" && root.Local() != "package" {
		return nil, errAt(root, "err:XTSE0010: the root element must be xsl:stylesheet or xsl:transform")
	}
	ss.isPackage = root.Local() == "package"
	ss.principalVersionIsOne = principalVersionIsOne(root)
	// XSLT 3.0: the DEFAULT INITIAL MODE of a transformation is the default
	// mode in scope for the principal stylesheet module's root element, i.e.
	// its [xsl:]default-mode attribute ("" — the unnamed mode — when absent,
	// which is the pre-3.0 behaviour).
	ss.defaultMode = defaultModeWalk(root)

	// Conditional inclusion: bind static parameters and prune use-when="false"
	// subtrees before module gathering (so excluded xsl:include/import are skipped).
	// Static variables/parameters are in scope in stylesheet TREE order, which
	// spans modules: establish them across the whole include/import graph
	// before any module is pruned (staticdecl.go). Skipped for a single-module
	// stylesheet, where applyStatic below already sees the declarations in the
	// right order and this pass would only cost an extra parse.
	if hasSecondaryModules(root) {
		if err := c.collectStaticsTreeOrder(root, baseDir); err != nil {
			return nil, err
		}
	}
	if err := c.applyStatic(root, true); err != nil {
		return nil, err
	}
	// After applyStatic, so @package-version reflects any _package-version
	// shadow attribute (package-version-007 vs -908).
	if root.Local() == "package" {
		if err := checkPackageAttrs(root); err != nil {
			return nil, err
		}
	}

	// Gather modules in import-precedence order (lowest first), then compile.
	c.principalRoot = root
	mods, err := c.gatherModules(root, baseDir, map[string]bool{})
	c.staticParsed = nil // consumed (an error discards the compiler anyway)
	if err != nil {
		return nil, err
	}
	ss.principalRoot = root
	if len(c.uses[root]) > 0 || root.Local() == "package" {
		if _, err := c.newPackage("", root, mods); err != nil {
			return nil, err
		}
		c.linkPackages(ss)
		ss.defaultMode = c.modeKey(root, ss.defaultMode)
	}
	// Shadow attributes ("_select" etc — resolveShadowAttrs' own doc comment
	// carries the full rationale) are resolved here: every module's static
	// params (c.staticParams) are now fully populated (gatherModules calls
	// applyStatic per module as it loads them), and nothing below this point
	// has looked at a real attribute value yet.
	// (The static pass has seen every element that is left: without a shadow
	// attribute among them there is nothing to do.)
	for _, r := range c.moduleRoots {
		if !c.shadowSeen {
			break
		}
		if err := resolveShadowAttrs(r, c.staticsOf(r).staticParams, c.staticResolver()); err != nil {
			return nil, err
		}
	}
	// Pre-scan all modules for xsl:namespace-alias so literal result elements
	// compiled in any module see the full alias set, and note whether any
	// element carries xpath-default-namespace / xml:base (hot-path walks are
	// skipped when absent).
	for prec, mod := range mods {
		for _, child := range mod.children {
			if child.Space() == NS && child.Local() == "namespace-alias" {
				c.addNamespaceAlias(child, prec)
			}
		}
	}
	for _, r := range c.moduleRoots {
		if c.ambientSeen || c.shadowSeen {
			scanStaticAttrs(r, ss)
			continue
		}
		// No element below the declarations has one of these attributes.
		scanOwnStaticAttrs(r, ss)
		for _, ch := range r.Children {
			scanOwnStaticAttrs(ch, ss)
		}
	}
	if c.nsAliasErr != nil {
		return nil, c.nsAliasErr
	}
	if err := c.conflicts.first(); err != nil {
		return nil, err
	}
	// Static validation (XTSE0010/0020/0090/0120/0500/0550) of every module.
	for _, r := range c.moduleRoots {
		if o.found != nil {
			o.found.validate(r)
		} else if err := validateTree(r); err != nil {
			return nil, err
		}
	}
	// Schema components have to be in scope BEFORE any expression is parsed:
	// a type name written in @as / a pattern / a node test is resolved where
	// it is parsed, not where it is matched (decl_import_schema.go). Inert
	// unless the run claims schema-awareness.
	if err := c.compileImportedSchemas(ss, mods); err != nil {
		return nil, err
	}
	// gatherModules has already resolved the package-wide
	// input-type-annotations value (and rejected a conflict with XTSE0265);
	// this is simply where it becomes visible to the run.
	ss.stripInputTypes = c.inputTypeAnn == "strip"
	for prec, mod := range mods {
		c.baseDir = mod.baseDir
		c.importPrec = prec
		c.importLo = mod.importLo
		if err := c.compileTopLevel(ss, mod.children); err != nil {
			return nil, err
		}
	}
	if o.found != nil && len(o.found.errs) > 0 {
		// The checks below would report consequences.
		o.found.names(c, ss)
		return nil, nil
	}
	// Collapse the raw xsl:mode declarations into one effective ModeDef per
	// mode (per-attribute import precedence, deferred XTSE0545 detection).
	// Nothing may read ss.modes before this point.
	if err := resolveModeDecls(ss); err != nil {
		return nil, err
	}
	// XTSE3085: inside an xsl:package, declared-modes defaults to "yes" and
	// every mode used must then be declared by an xsl:mode declaration.
	if p := c.insts[root]; root.Local() == "package" {
		if err := applyExposure(ss, p.decls, c.overrideNodes); err != nil {
			return nil, err
		}
		if err := checkOwnAbstract(append([]*xmltree.Node{root}, c.incRoots[root]...)); err != nil {
			return nil, err
		}
		if modesDeclared(root) && c.pkgs == nil {
			if err := checkDeclaredModes(ss, c.moduleRoots); err != nil {
				return nil, err
			}
		}
	}
	if err := c.checkLinkedModes(); err != nil {
		return nil, err
	}
	if err := checkStripPreserveConflict(ss); err != nil {
		return nil, err
	}
	ss.finishLinks()
	if err := checkStaticRefs(ss, mods); err != nil {
		return nil, err
	}
	if err := checkKeyConflicts(ss); err != nil {
		return nil, err
	}
	if err := checkDecimalFormatConflicts(ss); err != nil {
		return nil, err
	}
	if err := c.validateCharacterMaps(ss, root); err != nil {
		return nil, err
	}
	if err := checkAccumulatorConflicts(ss); err != nil {
		return nil, err
	}
	// XTSE3430: every template rule of a mode declared streamable="yes" must be
	// guaranteed-streamable (streamability.go).
	if err := strmCheckStreamableModes(ss); err != nil {
		return nil, err
	}
	// §6.6.3's typed="strict"/"lax" pattern rewrite (and XTSE3105). Last, so
	// no earlier analysis can see a rewritten node test.
	if err := applyTypedModeRewrites(ss); err != nil {
		return nil, err
	}
	finishTemplates(ss)
	if err := c.conflicts.first(); err != nil {
		return nil, err
	}
	if err := c.checkOpenNames(ss); err != nil {
		return nil, err
	}
	if err := c.checkUseAccumulators(ss); err != nil {
		return nil, err
	}
	ss.NoNextMatch = !c.nextMatchUsed
	markTailCalls(ss)
	ss.usesDOE = c.usesDOE
	markNewNodes(ss, c.callSeqs)
	return ss, nil
}

// validateCharacterMaps statically checks every use-character-maps reference
// — an xsl:character-map's own, plus the unnamed and named xsl:output
// declarations' — against the set of xsl:character-map names the stylesheet
// actually declares (XTSE1590), and rejects a circular use-character-maps
// chain among the character maps themselves (XTSE1600). el is used only for
// error positioning when no more specific node is available.
func (c *compiler) validateCharacterMaps(ss *Stylesheet, el *xmltree.Node) error {
	uses := map[string][]string{}
	for key, cm := range ss.charMaps {
		if v, ok := cm.AttrLocal("use-character-maps"); ok {
			for _, tok := range xmltree.Fields(v) {
				ref := scopedName(ss.pkgKey(cm), clarkName(resolveQName(cm, tok)))
				if _, ok := ss.charMaps[ref]; !ok {
					return errAt(cm, "err:XTSE1590: xsl:character-map %q references unknown character-map %q", key, tok)
				}
				uses[key] = append(uses[key], ref)
			}
		}
	}
	const (
		white = iota
		gray
		black
	)
	color := map[string]int{}
	var visit func(name string) error
	visit = func(name string) error {
		color[name] = gray
		for _, dep := range uses[name] {
			switch color[dep] {
			case gray:
				return errAt(ss.charMaps[name], "err:XTSE1600: circular use-character-maps reference involving %q", dep)
			case white:
				if err := visit(dep); err != nil {
					return err
				}
			}
		}
		color[name] = black
		return nil
	}
	// Deterministic order so a cycle always reports from the same starting
	// point across runs.
	names := make([]string, 0, len(ss.charMaps))
	for key := range ss.charMaps {
		names = append(names, key)
	}
	sort.Strings(names)
	for _, key := range names {
		if color[key] == white {
			if err := visit(key); err != nil {
				return err
			}
		}
	}
	checkList := func(list []string) error {
		for _, ref := range list {
			if _, ok := ss.charMaps[ref]; !ok {
				return errAt(el, "err:XTSE1590: use-character-maps references unknown character-map %q", ref)
			}
		}
		return nil
	}
	if err := checkList(ss.output.UseCharacterMaps); err != nil {
		return err
	}
	for _, o := range ss.namedOutputs {
		if err := checkList(o.UseCharacterMaps); err != nil {
			return err
		}
	}
	for _, n := range c.charMapUsers {
		for _, m := range n.useCMaps {
			if _, ok := ss.charMaps[scopedName(ss.pkgKey(n.el), m)]; !ok {
				return errAt(n.el, "err:XTSE1590: use-character-maps references unknown character-map %q", showName(m))
			}
		}
	}
	return nil
}

// addNamespaceAlias records an xsl:namespace-alias declaration: literal result
// elements/attributes in the stylesheet namespace are emitted in the result
// namespace with the result prefix. "#default" refers to the default namespace
// in scope on the declaration. prec is the declaring module's import
// precedence: two declarations for the same stylesheet-prefix at DIFFERENT
// precedence are not a conflict — the higher-precedence one silently wins,
// same as any other XSLT declaration (namespace-alias-1002/2620) — only two
// declarations at the SAME precedence that disagree are XTSE0810.
func (c *compiler) addNamespaceAlias(el *xmltree.Node, prec int) {
	lookup := func(p string) string {
		if p == "#default" {
			p = ""
		}
		uri, _ := el.LookupPrefix(p)
		return uri
	}
	sp, hasSP := el.AttrLocal("stylesheet-prefix")
	rp, hasRP := el.AttrLocal("result-prefix")
	if !hasSP || !hasRP {
		if c.nsAliasErr == nil {
			c.nsAliasErr = errAt(el, "err:XTSE0010: xsl:namespace-alias requires stylesheet-prefix and result-prefix")
		}
		return
	}
	for _, p := range []string{sp, rp} {
		if p == "#default" {
			continue
		}
		if _, bound := el.LookupPrefix(p); !bound {
			if c.nsAliasErr == nil {
				c.nsAliasErr = errAt(el, "err:XTSE0812: xsl:namespace-alias prefix %q has no in-scope namespace binding", p)
			}
			return
		}
	}
	pfx := rp
	if pfx == "#default" {
		pfx = ""
	}
	// Aliases are local to a package (use-package-103): with several packages
	// each keeps its own table.
	aliases, precs := c.nsAliasTables(el)
	styURI := lookup(sp)
	target := xmltree.Name{Space: lookup(rp), Prefix: pfx}
	if prev, ok := aliases[styURI]; ok {
		key := "alias " + c.pkgKey(el) + " " + styURI
		if precs[styURI] != prec {
			// A different precedence always means prec is HIGHER (modules are
			// scanned lowest-first): it settles the declarations below it.
			c.conflicts.settle(key)
		} else if prev.Space != target.Space {
			c.conflicts.add(key, errAt(el, "err:XTSE0810: conflicting xsl:namespace-alias declarations for prefix %q", sp))
		}
	}
	aliases[styURI] = target
	precs[styURI] = prec
}

// principalVersionIsOne reports whether root — the outermost element of the
// PRINCIPAL stylesheet module (an xsl:stylesheet/transform/package, or a
// simplified stylesheet's own literal root) — declares its OWN @version (or
// xsl:version, for the simplified form) as EXACTLY the number 1.0.
func principalVersionIsOne(root *xmltree.Node) bool {
	v, ok := root.AttrLocal("version")
	if !ok {
		v, ok = root.Attr(NS, "version")
	}
	if !ok {
		return false
	}
	f, err := strconv.ParseFloat(xmltree.TrimSpace(v), 64)
	return err == nil && f == 1.0
}

// scanStaticAttrs walks a module tree once, flagging use of
// xpath-default-namespace and xml:base so per-eval ancestor walks can be
// skipped in the common case.
func scanStaticAttrs(el *xmltree.Node, ss *Stylesheet) {
	scanOwnStaticAttrs(el, ss)
	for _, ch := range el.Children {
		if ch.Kind == xmltree.KindElement {
			scanStaticAttrs(ch, ss)
		}
	}
}

// scanOwnStaticAttrs is scanStaticAttrs for el alone. The names it looks for are
// those of isAmbientName.
func scanOwnStaticAttrs(el *xmltree.Node, ss *Stylesheet) {
	if el.Kind == xmltree.KindElement {
		for _, a := range el.Attrs {
			nm := a.NameRef
			if nm == nil {
				continue
			}
			switch {
			case nm.Local == "xpath-default-namespace" && (nm.Space == "" || nm.Space == NS):
				ss.hasXPathDefaultNS = true
			case nm.Local == "base" && nm.Space == "http://www.w3.org/XML/1998/namespace":
				ss.hasXMLBase = true
			case nm.Local == "default-collation" && (nm.Space == "" || nm.Space == NS):
				ss.hasDefaultCollation = true
			case nm.Local == "version" && (nm.Space == "" || nm.Space == NS):
				if f, err := strconv.ParseFloat(xmltree.TrimSpace(a.Value), 64); err == nil && f < 2.0 {
					ss.hasBackwardsCompat = true
				}
			}
		}
	}
}

// ensureTrailingSlash returns dir with exactly one trailing "/" so it resolves
// as a DIRECTORY reference (RFC 3986 relative resolution otherwise treats the
// last path segment as a "file" and strips it before appending).
func ensureTrailingSlash(dir string) string {
	if dir == "" || strings.HasSuffix(dir, "/") {
		return dir
	}
	return dir + "/"
}

// fileURI turns an absolute filesystem path into a "file:" URI. fn:resolve-uri
// requires its base argument to be an ABSOLUTE URI, meaning it must carry a
// SCHEME (RFC 3986) — a bare "/a/b/c" path does not qualify and fn:resolve-uri
// rejects it with FORG0002 (document-1301: static-base-uri() feeding straight
// into resolve-uri()). fileResolver.path already strips a "file:" prefix back
// off before touching the filesystem, so this round-trips cleanly.
func fileURI(absPath string) string {
	if absPath == "" || strings.HasPrefix(absPath, "file:") || fileuri.IsRemote(absPath) {
		return absPath
	}
	return fileuri.FromPath(absPath)
}

func newStylesheet() *Stylesheet {
	return &Stylesheet{
		named:        map[string]*Template{},
		output:       Output{Method: "", Encoding: "UTF-8"},
		functions:    map[string]*FuncDef{},
		modes:        map[string]*ModeDef{},
		modeDecls:    map[string][]*ModeDef{},
		attrSets:     map[string][]attrSetDecl{},
		decFmts:      map[string]xpath.DecimalFormat{},
		charMaps:     map[string]*xmltree.Node{},
		namedOutputs: map[string]Output{},
	}
}

// compileTopLevel compiles the top-level declarations of one module.
func (c *compiler) compileTopLevel(ss *Stylesheet, children []*xmltree.Node) error {
	for _, child := range children {
		if err := c.compileDecl(ss, child); err != nil && !c.found.addDecl(child, err) {
			return placed(child, err)
		}
	}
	return nil
}

// compileDecl compiles one of them.
func (c *compiler) compileDecl(ss *Stylesheet, child *xmltree.Node) error {
	if child.Space() != NS {
		// XTSE0130 only applies to a genuine direct child of xsl:stylesheet/
		// xsl:transform itself — an included SIMPLIFIED module contributes
		// its single literal root's children here too (gatherModules), and
		// those are ordinary content, not stray top-level declarations.
		if child.Space() == "" && child.Parent != nil && child.Parent.Space() == NS &&
			(child.Parent.Local() == "stylesheet" || child.Parent.Local() == "transform") {
			return errAt(child, "err:XTSE0130: xsl:stylesheet child <%s> has a null namespace URI", child.Local())
		}
		return nil
	}
	c.memo.startDecl()
	switch child.Local() {
	case "template":
		t, err := c.compileTemplate(child, c.order)
		if err != nil {
			return err
		}
		c.order++
		ss.templates = append(ss.templates, t)
		// XSLT §6.4: a union match pattern denotes a SET of template
		// rules, one per alternative, each with its own default priority
		// and each separately reachable by xsl:next-match
		// (next-match-021/023/025/026/039). t keeps the first
		// alternative; the rest become clones sharing its body, ordered
		// after it so that — at equal priority — the LAST alternative is
		// still the one apply-templates picks. The rule is stated as part
		// of the DEFAULT-priority computation, so an explicit @priority
		// keeps the union as a single rule that xsl:next-match passes over
		// once (next-match-024).
		if t.pattern != nil && !t.hasPriority {
			alts := xpath.PatternAlternatives(t.matchSrc)
			for i, src := range alts {
				pat, perr := c.parsePatternFor(t.el, src)
				if perr != nil {
					return errAt(child, "bad match pattern %q: %v", src, perr)
				}
				target := t
				if i > 0 {
					clone := *t
					clone.name = "" // the named template is registered once, on t
					clone.order = c.order
					c.order++
					ss.templates = append(ss.templates, &clone)
					target = &clone
				}
				target.pattern = pat
				if !t.hasPriority {
					target.priority = pat.DefaultPriority()
				}
			}
		}
		if t.name != "" {
			key := scopedName(c.pkgKey(child), clarkName(resolveQName(child, t.name)))
			prev := ss.named[key]
			if prev != nil {
				c.conflicts.declared("template "+key, prev.importPrec == t.importPrec, child,
					"err:XTSE0660: duplicate named template %q at the same import precedence", t.name)
			}
			ss.named[key] = t // higher precedence compiled later overrides
		}
	case "output":
		// xsl:output of a used library package does not shape THIS
		// package's result (use-package-108/108b).
		if name, ok := child.AttrLocal("name"); ok && name == "" || !ok {
			if c.pkgKey(child) != "" {
				return nil // only the principal package's UNNAMED format is the result format
			}
		}
		if name, ok := child.AttrLocal("name"); ok && name != "" {
			// Keyed by the expanded {uri}local QName (not the literal
			// prefix text) so xsl:result-document/@format can resolve it
			// via a different prefix bound to the same namespace
			// (result-document-0238).
			key := scopedName(c.pkgKey(child), clarkName(resolveQName(child, name))) // named outputs are local to a package
			c.checkOutputConflict(key, child)
			o := ss.namedOutputs[key]
			applyOutput(&o, child)
			c.scopeCharMapRefs(&o, child)
			if err := c.applyParameterDocument(&o, child); err != nil {
				return err
			}
			ss.namedOutputs[key] = o
		} else {
			c.checkOutputConflict("", child)
			applyOutput(&ss.output, child)
			c.scopeCharMapRefs(&ss.output, child)
			if err := c.applyParameterDocument(&ss.output, child); err != nil {
				return err
			}
		}
	case "param", "variable":
		vd, err := c.compileVarDef(child, child.Local() == "param")
		if err != nil {
			return err
		}
		if err := checkGlobalSelfReference(vd, child); err != nil {
			return err
		}
		c.checkDupGlobal(vd, child)
		if err := c.bindSettledStatic(vd, child); err != nil {
			return err
		}
		vd.key = scopedName(c.pkgKey(child), clarkName(vd.name))
		ss.globals = append(ss.globals, vd)
	case "strip-space":
		if err := addNames(&c.spaceRulesFor(ss, child).strip, child, c.importPrec); err != nil {
			return err
		}
	case "preserve-space":
		if err := addNames(&c.spaceRulesFor(ss, child).preserve, child, c.importPrec); err != nil {
			return err
		}
	case "key":
		kd, err := c.compileKey(child)
		if err != nil {
			return err
		}
		kd.name = scopedName(c.pkgKey(child), kd.name) // keys are local to a package
		for _, prev := range ss.keys {
			if prev.name == kd.name && prev.collURI != kd.collURI {
				return errAt(child, "err:XTSE1220: xsl:key %q declared with different collations", kd.name)
			}
		}
		ss.keys = append(ss.keys, kd)
	case "function":
		fd, err := c.compileFunction(child)
		if err != nil {
			return err
		}
		fd.unnamed = c.modeKey(child, "")
		key := scopedName(c.pkgKey(child), funcKey(fd.name.Space, fd.name.Local, len(fd.params)))
		if prev, ok := ss.functions[key]; ok {
			c.conflicts.declared("function "+key, prev.importPrec == fd.importPrec, child,
				"err:XTSE0770: duplicate function %s#%d at the same import precedence", fd.name.Local, len(fd.params))
		}
		// A one-argument stylesheet function must not take the name of a
		// CONSTRUCTOR FUNCTION either: XPath 3.1 §3.14.4 gives every
		// atomic type in the in-scope schema types a constructor of
		// exactly that name and arity, so an xsl:function with the same
		// expanded QName and arity 1 is a second function with one
		// signature — the same clash XTSE0770 names for two xsl:function
		// declarations (type-functions-0503, whose catalog entry notes
		// "the error isn't explicit in the XSLT spec, but this is the
		// closest it gets"). Only reachable in a schema-aware run, where
		// a user type can be in scope at all.
		if len(fd.params) == 1 && c.feat.SchemaAware {
			if a := schemaAdapterFor(child); a != nil {
				if t, ok := a.sch.TypeByName(fd.name.Space, fd.name.Local); ok && !t.Complex {
					return errAt(child, "err:XTSE0770: xsl:function %s#1 has the same name and arity as the constructor function of the imported type %s",
						fd.name.Local, fd.name.Local)
				}
			}
		}
		ss.functions[key] = fd
	case "decimal-format":
		name, ok := child.AttrLocal("name")
		if !ok {
			name = ""
		}
		// checkDecimalFormat (symbol distinctness, XTSE1300) runs once
		// per NAME on the final MERGED result in
		// checkDecimalFormatConflicts, not here per raw declaration:
		// compileDecimalFormat fills every unspecified attribute with
		// the XSLT default, so validating this declaration standalone
		// gives a false XTSE1300 whenever a sibling declaration (at the
		// same precedence) is what actually supplies the attribute that
		// would make the symbols distinct (format-number-053/054: "q"
		// split across two declarations, decimal-separator="," in one
		// and grouping-separator="." in the other — the second alone
		// looks like DecimalSep='.' (default) clashing with its own
		// GroupingSep='.').
		//
		// Key by the expanded {uri}local QName so a lookup via any alias
		// prefix or a Q{uri}local literal finds it (matches fn:format-number).
		if name != "" {
			name = clarkName(resolveQName(child, name))
		}
		// Conflict resolution (XTSE1290) is deferred to
		// checkDecimalFormatConflicts, once every module has been
		// compiled: a conflict between two LOWER-precedence declarations
		// is not an error at all if a higher-precedence one later
		// overrides both (format-number-046: the imported module alone
		// has two directly conflicting "q" declarations, which would be
		// an error if compiled standalone, but the importing module's
		// own higher-precedence "q" wins outright and neither lower one
		// is ever consulted).
		if ss.decFmtDecls == nil {
			ss.decFmtDecls = map[string][]decFmtDecl{}
		}
		dk := scopedName(c.pkgKey(child), name) // decimal formats are local to a package
		ss.decFmtDecls[dk] = append(ss.decFmtDecls[dk], decFmtDecl{prec: c.importPrec, el: child})
	case "character-map":
		if name, ok := child.AttrLocal("name"); ok {
			key := scopedName(c.pkgKey(child), clarkName(resolveQName(child, name))) // character maps are local to a package
			if ss.charMapPrec == nil {
				ss.charMapPrec = map[string]int{}
			}
			if prevPrec, exists := ss.charMapPrec[key]; exists {
				c.conflicts.declared("character-map "+key, prevPrec == c.importPrec, child,
					"err:XTSE1580: duplicate xsl:character-map %q at the same import precedence", name)
			}
			ss.charMaps[key] = child
			ss.charMapPrec[key] = c.importPrec
		}
	default:
		if err := c.compileTopLevelExtra(ss, child); err != nil {
			return err
		}
	}
	return nil
}

// compileMemory makes the most frequent parts of a compiled stylesheet in
// blocks: they are all kept, or none of them (package slab).
type compileMemory struct {
	templates slab.Of[Template]
	varDefs   slab.Of[VarDef]
	localVars slab.Of[localVar]
	applies   slab.Of[applyTemplates]
	calls     slab.Of[callTemplate]
	ifs       slab.Of[ifInstr]
	chooses   slab.Of[chooseInstr]
	whens     slab.Of[whenClause]
	elements  slab.Of[litElement]
	valueOfs  slab.Of[valueOf]
	texts     slab.Of[textInstr]
	litTexts  slab.Of[litText]
	bodies    slab.Of[instruction]
	exprs     xpath.ExprMemory
}

func (c *compiler) litText(text string) *litText {
	t := c.mem.litTexts.New()
	t.text = text
	return t
}

func (c *compiler) textInstr(text string, doe bool) *textInstr {
	t := c.mem.texts.New()
	t.text, t.doe = text, doe
	c.usesDOE = c.usesDOE || doe
	return t
}

type compiler struct {
	started   time.Time    // see now
	found     *foundErrors // the errors of a second compile that goes on after one; else nil
	localVars int          // how many variables and parameters were compiled
	mem       compileMemory
	ctx       context.Context // that of the compile, for imported schemas; may be nil
	interrupt func() error    // ends static expressions of a cancelled compile; may be nil

	// names collects the names of the expression parsed last, openNames those
	// that no declaration around their expression settles (staticnames.go).
	names     xpath.NameUses
	openNames []openName
	accUsers  []*xmltree.Node // the elements with a use-accumulators attribute
	// charMapUsers are the xsl:result-document instructions with
	// use-character-maps, checked once every character map is known.
	charMapUsers []*rdResultDocument
	memo         nameMemo
	wsSeen       [16]string // see spaceOnly
	// files checks every file the compile reads; nil checks nothing.
	files *fsaccess.Guard
	// exclDecl caches each element's own exclude-result-prefixes
	// contribution (excludedResultURIsAt), and nsScratch is
	// ambientResultNamespaces' list of in-scope bindings, reused per call.
	exclDecl  map[*xmltree.Node]map[string]bool
	nsScratch []nsBinding
	nsFrom    *xmltree.Node // the declaring element nsScratch is the scope of
	// lreBinds are the last two lists of namespaces of a literal result
	// element, lreScratch the list they are gathered in.
	lreBinds   [2]*scopeNS
	lreLast    [2]lreScope
	lreScratch []nsBinding
	// feat are the optional capabilities this compile claims.
	feat    Features
	baseDir string
	// nextMatchUsed records that an xsl:next-match or xsl:apply-imports was
	// compiled (Stylesheet.NoNextMatch is its negation).
	nextMatchUsed bool
	usesDOE       bool             // Stylesheet.usesDOE
	callSeqs      []*sequenceInstr // those whose select is made of calls (markNewNodes)
	// hostStatic holds host-supplied static-parameter values (see
	// CompileAtWithStatic): parameter name as written -> XPath expression. A
	// name present here overrides the xsl:param's own @select default.
	hostStatic map[string]string
	// packages holds the library packages the host makes available to
	// xsl:use-package (CompileAtWithPackages); see packages.go.
	packages []PackageSource
	// hostSchemas are schema documents the host offers to xsl:import-schema
	// when a declaration's own @schema-location hint resolves to nothing
	// (see SchemaSource).
	hostSchemas []SchemaSource
	// uses holds the xsl:use-package elements of a package (or, until it is put
	// together, of a module), insts the copies of packages made, by their root,
	// and pkgs what linkPackages made of them (link.go).
	uses     map[*xmltree.Node][]*usedPkg
	insts    map[*xmltree.Node]*pkgInst
	pkgs     map[*xmltree.Node]*pkgInst
	pkgOrder []*pkgInst // the same in the order they were made: used before using
	// moduleRoots are the top elements of all modules, in the order they were
	// gathered. A modChildren does not have them: what a module includes is put
	// among its own children.
	moduleRoots []*xmltree.Node

	// Whether the static pass (applyStatic) has seen a shadow attribute, and
	// one that scanStaticAttrs looks for on an element below the root.
	shadowSeen, ambientSeen bool
	// Whether an element below the declarations of a module may have
	// exclude-result-prefixes or extension-element-prefixes.
	exclSeen bool
	// incRoots: the included/imported module roots of each package module root.
	incRoots map[*xmltree.Node][]*xmltree.Node
	pkgOf    map[*xmltree.Node]*xmltree.Node
	// principalRoot is the root of the module being compiled as the principal
	// package/stylesheet; globalCtxDecls the xsl:global-context-item seen.
	principalRoot  *xmltree.Node
	globalCtxDecls []globalCtxDecl
	pkgStatics
	// pkgStaticsOf holds, by the root of each module of a used package, what the static
	// names of its package mean; the other modules are of the principal package.
	pkgStaticsOf map[*xmltree.Node]*pkgStatics
	importPrec   int
	// importLo is the lowest import precedence the module now being compiled
	// transitively imports; see modChildren.importLo.
	importLo  int
	order     int
	staticRes xpath.ResourceResolver // fn:doc resolver for static expressions (see staticResolver)
	// staticParsed holds, by absolute path, the module documents the static
	// pass (loadStaticModule) parsed, for loadFile to take instead of
	// reading and parsing the same file again. Each document is handed out
	// once: a module reached twice through the include/import graph gets a
	// tree of its own from the second parse, exactly as before.
	staticParsed   map[string][]*xmltree.Node
	nsAlias        map[string]xmltree.Name            // xsl:namespace-alias: stylesheet URI -> result {Space, Prefix}
	nsAliasPkg     map[string]map[string]xmltree.Name // per-package tables when several packages take part (scope.go)
	nsAliasPrecPkg map[string]map[string]int
	nsAliasPrec    map[string]int                       // stylesheet URI -> import precedence of the recorded alias
	nsAliasErr     error                                // an alias with an unbound prefix (XTSE0812)
	conflicts      declConflicts                        // XTSE0630, XTSE0660, XTSE0770, XTSE0810, XTSE1560
	globalPrec     map[string]int                       // the import precedence of a global variable's last declaration
	inputTypeAnn   string                               // first explicit input-type-annotations value seen across all modules (XTSE0265)
	outputSeen     map[string]map[string]outputAttrSeen // xsl:output conflict tracking (XTSE1560): output key ("" = unnamed) -> attr name -> last seen value/precedence
	// overrideNodes marks the top-level declaration nodes that are direct
	// children of an xsl:override (gatherUsedPackage) — the population that
	// may legitimately call xsl:original (XSLT 3.0 §3.6.3.2).
	overrideNodes map[*xmltree.Node]bool
}

// outputAttrSeen records the last explicit value seen for one xsl:output
// serialization attribute, and the import precedence that set it.
type outputAttrSeen struct {
	value string
	prec  int
}

// declConflicts are the conflicts between declarations of one import
// precedence. A declaration of higher precedence for the same thing settles
// one, and modules are read lowest precedence first, so they are errors only
// once every module has been read.
type declConflicts struct {
	keys []string
	errs map[string]error
}

func (d *declConflicts) add(key string, err error) {
	if d.errs == nil {
		d.errs = map[string]error{}
	}
	if d.errs[key] == nil {
		d.keys = append(d.keys, key)
		d.errs[key] = err
	}
}

// declared takes note of a declaration of something declared before: another one
// of the same import precedence is a conflict, one of higher precedence settles it.
func (d *declConflicts) declared(key string, same bool, el *xmltree.Node, format string, args ...any) {
	if same {
		d.add(key, errAt(el, format, args...))
	} else {
		d.settle(key)
	}
}

func (d *declConflicts) settle(key string) {
	if d.errs[key] != nil {
		delete(d.errs, key)
	}
}

// first is the first conflict that nothing settled.
func (d *declConflicts) first() error {
	for _, k := range d.keys {
		if err := d.errs[k]; err != nil {
			return err
		}
	}
	return nil
}

// checkOutputConflict records XTSE1560: two xsl:output declarations within
// the same output definition (key = "" for the unnamed one, else the named
// output's expanded QName) giving different explicit values for the same
// attribute at the same import precedence, and none of higher precedence.
// cdata-section-elements, suppress-indentation and use-character-maps are
// exempt: they accumulate.
func (c *compiler) checkOutputConflict(key string, el *xmltree.Node) {
	if c.outputSeen == nil {
		c.outputSeen = map[string]map[string]outputAttrSeen{}
	}
	m := c.outputSeen[key]
	if m == nil {
		m = map[string]outputAttrSeen{}
		c.outputSeen[key] = m
	}
	for _, name := range outputAttrNames {
		if name == "cdata-section-elements" || name == "suppress-indentation" || name == "use-character-maps" {
			continue
		}
		v, ok := el.AttrLocal(name)
		if !ok {
			continue
		}
		if prev, seen := m[name]; seen && prev.prec == c.importPrec && prev.value != v {
			c.conflicts.add("output "+key+" "+name, errAt(el, "err:XTSE1560: conflicting xsl:output/@%s values %q and %q at the same import precedence", name, prev.value, v))
		} else if seen && prev.prec != c.importPrec {
			c.conflicts.settle("output " + key + " " + name)
		}
		m[name] = outputAttrSeen{value: v, prec: c.importPrec}
	}
}

// outputAttrNames lists every serialization attribute applyOutput/
// applyOutputAttr understands — the vocabulary xsl:output and
// xsl:result-document share (result-document's own attributes are
// AVT-evaluated first, then dispatched through applyOutputAttr with the
// resolved string, so both entry points share one implementation).
var outputAttrNames = []string{
	"method", "indent", "omit-xml-declaration", "encoding", "use-character-maps",
	"doctype-public", "doctype-system", "escape-uri-attributes", "standalone",
	"media-type", "include-content-type", "cdata-section-elements",
	"suppress-indentation", "html-version", "byte-order-mark", "version",
	"normalization-form", "undeclare-prefixes", "item-separator",
	"json-node-output-method", "allow-duplicate-names", "build-tree",
}

// serParamNS is the namespace of a serialization parameter document
// (xsl:output/@parameter-document).
const serParamNS = "http://www.w3.org/2010/xslt-xquery-serialization"

// applyParameterDocument implements xsl:output/@parameter-document: the named
// document holds <output:NAME value="..."/> serialization parameters (plus an
// output:use-character-maps element whose output:character-map children give
// inline character mappings). It takes precedence over the attributes written
// on the xsl:output element (XSLT 3.0 §26.1), so it is applied after them.
func (c *compiler) applyParameterDocument(o *Output, el *xmltree.Node) error {
	href, ok := el.AttrLocal("parameter-document")
	if !ok || xmltree.TrimSpace(href) == "" {
		return nil
	}
	return loadParameterDocument(o, el, c.baseDir, href, c.files)
}

// loadParameterDocument is applyParameterDocument's engine-independent core, so
// xsl:result-document/@parameter-document — whose href is an AVT and therefore
// only known at RUN time — can reuse exactly the same reader (result-document-
// 1406).
func loadParameterDocument(o *Output, el *xmltree.Node, baseDir, href string, files *fsaccess.Guard) error {
	// Resolve against the DECLARING element's static base URI (the module it
	// is written in), not the principal module's directory — an xsl:output in
	// an included module resolves its parameter-document relative to that
	// module (output-0722).
	base := xpath.NodeBaseURI(el, "")
	res := newFileResolver(baseDir, nil)
	res.files, res.net = files, files.Network()
	target := xmltree.TrimSpace(href)
	if base != "" {
		if abs, err := xpath.ResolveURIRef(target, base); err == nil && abs != "" {
			target = abs
		}
	}
	doc, ok := res.ResolveDoc(target)
	if !ok || doc == nil {
		if res.missing(target) {
			return nil // "the attribute should be ignored"
		}
		return errAt(el, "err:SEPM0017: cannot read the parameter-document %q%s", href, xpath.WhyMissing(res))
	}
	root := xmltree.RootElement(doc)
	if root == nil || root.Space() != serParamNS || root.Local() != "serialization-parameters" {
		return errAt(el, "err:SEPM0017: %q is not a serialization-parameters document", href)
	}
	if err := xpath.CheckSerializationParameters(root); err != nil {
		return errAt(el, "%v", err)
	}
	for _, p := range root.Children {
		if p.Kind != xmltree.KindElement || p.Space() != serParamNS {
			continue
		}
		if p.Local() == "use-character-maps" {
			for _, cm := range p.Children {
				if cm.Kind != xmltree.KindElement || cm.Local() != "character-map" {
					continue
				}
				ch, _ := cm.AttrLocal("character")
				to, _ := cm.AttrLocal("map-string")
				r := []rune(ch) // one character, as checked above
				if o.InlineCharMap == nil {
					o.InlineCharMap = map[rune]string{}
				}
				o.InlineCharMap[r[0]] = to
			}
			continue
		}
		if v, ok := p.AttrLocal("value"); ok {
			applyOutputAttr(o, p, p.Local(), v)
		}
	}
	return nil
}

func applyOutput(o *Output, el *xmltree.Node) {
	for _, name := range outputAttrNames {
		if v, ok := el.AttrLocal(name); ok {
			applyOutputAttr(o, el, name, v)
		}
	}
}

// applyOutputAttr applies one already-resolved serialization attribute value
// (name, v) to o. el supplies the in-scope namespaces for the QName-list
// attributes (cdata-section-elements/suppress-indentation/use-character-maps)
// — resolved against el's OWN static namespace bindings even when v itself
// came from evaluating an AVT (a dynamically-computed name cannot introduce a
// namespace binding that wasn't already declared in the stylesheet).
func applyOutputAttr(o *Output, el *xmltree.Node, name, v string) {
	switch name {
	case "method":
		// An attribute of type QName/enumeration is whitespace-normalized, so
		// method=" xhtml " names the xhtml method (output-0221 writes it with
		// surrounding spaces on purpose).
		o.Method = xmltree.TrimSpace(v)
	case "indent":
		o.Indent = yesTrue(v)
	case "omit-xml-declaration":
		o.OmitXMLDeclaration = yesTrue(v)
	case "encoding":
		o.Encoding = v
	case "use-character-maps":
		for _, tok := range xmltree.Fields(v) {
			o.UseCharacterMaps = append(o.UseCharacterMaps, clarkName(resolveQName(el, tok)))
		}
	case "doctype-public":
		o.DoctypePublic = v
	case "doctype-system":
		o.DoctypeSystem = v
	case "escape-uri-attributes":
		switch xmltree.TrimSpace(v) {
		case "no", "false", "0":
			o.NoEscapeURIAttributes = true
		default: // "yes", "true", "1", or anything else — the spec default is on
			o.NoEscapeURIAttributes = false
		}
	case "standalone":
		// XSLT 3.0 widens standalone's lexical space to the xs:boolean forms
		// too (output-0149a/b: " true "/"1", output-0150a/b: " false "/" 0 ");
		// "omit" (or anything else) means no standalone pseudo-attribute at
		// all (output-0152), matching the "" sentinel SerializeOptions uses.
		switch xmltree.TrimSpace(v) {
		case "yes", "true", "1":
			o.Standalone = "yes"
		case "no", "false", "0":
			o.Standalone = "no"
		default:
			o.Standalone = ""
		}
	case "media-type":
		o.MediaType = v
	case "include-content-type":
		switch xmltree.TrimSpace(v) {
		case "no", "false", "0":
			o.NoContentType = true
		default: // "yes", "true", "1", or anything else — the spec default is on
			o.NoContentType = false
		}
	case "cdata-section-elements":
		// Unlike most xsl:output attributes (last-wins), the spec accumulates
		// cdata-section-elements as the UNION across every xsl:output
		// declaration that specifies it (output-0122): two separate
		// declarations each naming one element both apply.
		for _, tok := range xmltree.Fields(v) {
			o.CDATASectionElements = append(o.CDATASectionElements, resolveElementName(el, tok))
		}
	case "suppress-indentation":
		// Same union treatment as cdata-section-elements above.
		for _, tok := range xmltree.Fields(v) {
			o.SuppressIndentation = append(o.SuppressIndentation, resolveElementName(el, tok))
		}
	case "html-version":
		o.HTMLVersion = v
	case "byte-order-mark":
		o.ByteOrderMark = yesTrue(v)
	case "version":
		o.Version = xmltree.TrimSpace(v)
	case "normalization-form":
		o.NormalizationForm = xmltree.TrimSpace(v)
	case "undeclare-prefixes":
		o.UndeclarePrefixes = yesTrue(v)
	case "item-separator":
		// XSLT 3.0 lets an xsl:result-document attribute reset a named
		// format's value back to "unspecified" with the reserved value
		// "#absent" (result-document-0305).
		if xmltree.TrimSpace(v) == "#absent" {
			o.ItemSeparator, o.HasItemSeparator = "", false
			return
		}
		o.ItemSeparator, o.HasItemSeparator = v, true
	case "json-node-output-method":
		o.JSONNodeOutputMethod = xmltree.TrimSpace(v)
	case "allow-duplicate-names":
		o.AllowDuplicateNames = yesTrue(v)
	case "build-tree":
		o.BuildTree = xmltree.TrimSpace(v)
	}
}

// checkDupGlobal notes XTSE0630 for two global variables/params with the same
// expanded name at the same import precedence, and none of higher precedence.
func (c *compiler) checkDupGlobal(vd *VarDef, el *xmltree.Node) {
	vd.importPrec = c.importPrec
	key := scopedName(c.pkgKey(el), clarkName(vd.name))
	if prec, ok := c.globalPrec[key]; ok {
		c.conflicts.declared("variable "+key, prec == vd.importPrec, el,
			"err:XTSE0630: duplicate global variable $%s at the same import precedence", vd.name.Local)
	} else if c.globalPrec == nil {
		c.globalPrec = map[string]int{}
	}
	c.globalPrec[key] = vd.importPrec
}

// checkDecimalFormat enforces the decimal-format symbol constraints: zero-digit
// must be a digit denoting zero (XTSE1295), and the picture-significant symbols
// must be distinct (XTSE1300).
func checkDecimalFormat(el *xmltree.Node, df xpath.DecimalFormat) error {
	if zd, ok := el.AttrLocal("zero-digit"); ok {
		r := []rune(zd)
		if len(r) != 1 || !unicode.IsDigit(r[0]) || unicode.ToLower(r[0]) != r[0] || int(r[0])-int('0') != 0 && !isZeroDigit(r[0]) {
			return errAt(el, "err:XTSE1295: zero-digit %q must be a digit with value zero", zd)
		}
	}
	syms := []rune{df.DecimalSep, df.GroupingSep, df.Percent, df.PerMille, df.Digit, df.PatternSep}
	seen := map[rune]bool{}
	for _, r := range syms {
		if seen[r] {
			return errAt(el, "err:XTSE1300: decimal-format symbols must be distinct (%q reused)", string(r))
		}
		seen[r] = true
	}
	// The digit family (zero-digit..zero-digit+9) must not collide with the
	// other symbols.
	for _, r := range syms {
		if r >= df.ZeroDigit && r <= df.ZeroDigit+9 {
			return errAt(el, "err:XTSE1300: decimal-format symbol %q collides with the digit family", string(r))
		}
	}
	return nil
}

// isZeroDigit reports whether r is a Unicode digit whose numeric value is 0.
func isZeroDigit(r rune) bool {
	return unicode.IsDigit(r) && unicode.ToLower(r) == r && digitZeroBase(r) == r
}

// digitZeroBase returns the zero of r's decimal-digit block.
func digitZeroBase(r rune) rune {
	for base := r; base >= r-9; base-- {
		if !unicode.IsDigit(base) {
			return base + 1
		}
		if base == r-9 {
			return base
		}
	}
	return r
}

// spaceTest is a resolved xsl:strip-space / xsl:preserve-space element name
// test. Names are resolved against the declaration's in-scope namespaces, and
// an unprefixed name is in NO namespace (never the default namespace), per
// XSLT §strip-space.
type spaceTest struct {
	kind       int    // 0 = "*"; 1 = wildcard ("pfx:*" or "*:local"); 2 = exact
	space      string // resolved namespace URI (kind 1 prefix-wildcard / kind 2)
	local      string // local name (kind 2, or kind-1 "*:local")
	anyNS      bool   // kind 1: "*:local" (any namespace, specific local)
	importPrec int    // the declaring module's import precedence (higher wins)
	el         *xmltree.Node
}

// addNames resolves the whitespace-declaration @elements name-tests against the
// declaration element's in-scope namespaces and appends them to set, stamped
// with prec (the declaring module's import precedence — strip-space-020: a
// strip-space in a higher-precedence module beats a preserve-space in a lower
// one for the SAME element, regardless of which pattern is more specific).
// A prefix with no in-scope binding is XTSE0280 (strip-space-002).
func addNames(set *[]spaceTest, el *xmltree.Node, prec int) error {
	v, ok := el.AttrLocal("elements")
	if !ok {
		return nil
	}
	for _, tok := range xmltree.Fields(v) {
		var t spaceTest
		if !isNameTest(tok) {
			return errAt(el, "err:XTSE0020: %q in xsl:%s/@elements is not a name test", tok, el.Local())
		}
		switch {
		case tok == "*":
			t = spaceTest{kind: 0}
		case strings.HasPrefix(tok, "Q{"): // Q{uri}local braced EQName (strip-space-025)
			uri, local, ok := bracedEQName(tok)
			if !ok {
				return errAt(el, "err:XTSE0280: %q is not a valid EQName in xsl:%s/@elements", tok, el.Local())
			}
			t = spaceTest{kind: 2, space: uri, local: local}
			if local == "*" { // Q{uri}*
				t = spaceTest{kind: 1, space: uri}
			}
		case strings.HasSuffix(tok, ":*"): // pfx:*
			pfx := tok[:len(tok)-2]
			uri, bound := el.LookupPrefix(pfx)
			if !bound {
				return errAt(el, "err:XTSE0280: prefix %q in xsl:%s/@elements is not bound to a namespace", pfx, el.Local())
			}
			t = spaceTest{kind: 1, space: uri}
		case strings.HasPrefix(tok, "*:"): // *:local
			t = spaceTest{kind: 1, anyNS: true, local: tok[2:]}
		default:
			local := tok
			// An unprefixed name is NOT affected by an ordinary xmlns default
			// namespace declaration (strip-space-002), but IS affected by an
			// in-scope [xsl:]xpath-default-namespace (xpath-default-namespace-0201/0202).
			uri := xpathDefaultNSWalk(el)
			if i := strings.LastIndexByte(tok, ':'); i >= 0 {
				pfx := tok[:i]
				var bound bool
				uri, bound = el.LookupPrefix(pfx)
				if !bound {
					return errAt(el, "err:XTSE0280: prefix %q in xsl:%s/@elements is not bound to a namespace", pfx, el.Local())
				}
				local = tok[i+1:]
			} else {
				// An unprefixed name resolves like any other unprefixed
				// element name test: no namespace, unless xpath-default-
				// namespace is in scope on the declaring element or an
				// ancestor (xpath-default-namespace-0201).
				uri = xpathDefaultNSWalk(el)
			}
			t = spaceTest{kind: 2, space: uri, local: local}
		}
		t.importPrec = prec
		t.el = el
		*set = append(*set, t)
	}
	return nil
}

// isNameTest reports whether tok is a NameTest of XPath 3.1: "*", "p:*", "*:n",
// "Q{uri}*" or an EQName.
func isNameTest(tok string) bool {
	if strings.HasPrefix(tok, "Q{") {
		i := strings.IndexByte(tok, '}')
		return i > 0 && !strings.Contains(tok[2:i], "{") && (tok[i+1:] == "*" || isNCName(tok[i+1:]))
	}
	pfx, local, ok := strings.Cut(tok, ":")
	if !ok {
		return tok == "*" || isNCName(tok)
	}
	return pfx == "*" && isNCName(local) || isNCName(pfx) && (local == "*" || isNCName(local))
}

// checkStripPreserveConflict reports XTSE0270: the same element NameTest (two
// name-tests are "the same" when they match the same set of names) appearing
// in both an xsl:strip-space and an xsl:preserve-space declaration at the
// same import precedence.
func checkStripPreserveConflict(ss *Stylesheet) error {
	if err := ss.space.checkConflict(); err != nil {
		return err
	}
	for _, r := range ss.spacePkg {
		if err := r.checkConflict(); err != nil {
			return err
		}
	}
	return nil
}

// checkConflict is asked when every declaration is read, and files the tests of
// long lists.
func (s *spaceRules) checkConflict() error {
	for _, a := range s.strip {
		for _, b := range s.preserve {
			if a.importPrec == b.importPrec && a.kind == b.kind && a.space == b.space &&
				a.local == b.local && a.anyNS == b.anyNS {
				return errAt(b.el, "err:XTSE0270: conflicting xsl:strip-space/xsl:preserve-space declarations at the same import precedence")
			}
		}
	}
	s.stripIdx, s.preserveIdx = indexSpace(s.strip), indexSpace(s.preserve)
	return nil
}

// decFmtDecl is one raw xsl:decimal-format declaration seen during
// compileTopLevel, before precedence resolution (see checkDecimalFormatConflicts).
type decFmtDecl struct {
	prec int
	el   *xmltree.Node
}

// checkDecimalFormatConflicts resolves every xsl:decimal-format name to its
// winning value: only the declarations at the HIGHEST import precedence seen
// for that name matter (XTSE1290 fires only if more than one DISTINCT value
// exists among those, not among precedences a higher one already overrides —
// format-number-046/053/054/055).
func checkDecimalFormatConflicts(ss *Stylesheet) error {
	if ss.decFmts == nil {
		ss.decFmts = map[string]xpath.DecimalFormat{}
	}
	for dk, decls := range ss.decFmtDecls {
		pk, name := splitScoped(dk)
		merged, errEl, err := mergeDecimalFormatDecls(name, decls)
		if err != nil {
			return err
		}
		if err := checkDecimalFormat(errEl, merged); err != nil {
			return err
		}
		if pk == "" {
			ss.decFmts[name] = merged
			continue
		}
		if ss.decFmtsPkg == nil {
			ss.decFmtsPkg = map[string]map[string]xpath.DecimalFormat{}
		}
		if ss.decFmtsPkg[pk] == nil {
			ss.decFmtsPkg[pk] = map[string]xpath.DecimalFormat{}
		}
		ss.decFmtsPkg[pk][name] = merged
	}
	return nil
}

// mergeDecimalFormatDecls combines every xsl:decimal-format declaration of
// one name, at ANY import precedence, into a single definition — resolved
// per ATTRIBUTE, not per declaration: each of the ten symbol/string
// attributes independently takes its value from whichever declaration
// EXPLICITLY sets that attribute at the HIGHEST import precedence (an
// attribute a higher-precedence declaration leaves unset is simply
// INHERITED from a lower-precedence one that does set it, rather than
// falling back to the XSLT default — format-number-055: importing module
// overrides only minus-sign, inheriting the imported module's own decimal-
// separator/grouping-separator). Two declarations conflict (XTSE1290) only
// when they are the joint-highest explicit setters of the SAME attribute and
// disagree (format-number-046: entirely superseded by a higher precedence,
// no error; format-number-053/054: same precedence but different attributes,
// no error).
func mergeDecimalFormatDecls(name string, decls []decFmtDecl) (xpath.DecimalFormat, *xmltree.Node, error) {
	df := xpath.DefaultDecimalFormat()
	first := func(s string) rune {
		for _, r := range s {
			return r
		}
		return 0
	}
	type attrSpec struct {
		attr  string
		apply func(*xpath.DecimalFormat, string)
	}
	specs := []attrSpec{
		{"decimal-separator", func(d *xpath.DecimalFormat, v string) { d.DecimalSep = first(v) }},
		{"grouping-separator", func(d *xpath.DecimalFormat, v string) { d.GroupingSep = first(v) }},
		{"percent", func(d *xpath.DecimalFormat, v string) { d.Percent = first(v) }},
		{"per-mille", func(d *xpath.DecimalFormat, v string) { d.PerMille = first(v) }},
		{"zero-digit", func(d *xpath.DecimalFormat, v string) { d.ZeroDigit = first(v) }},
		{"digit", func(d *xpath.DecimalFormat, v string) { d.Digit = first(v) }},
		{"pattern-separator", func(d *xpath.DecimalFormat, v string) { d.PatternSep = first(v) }},
		{"minus-sign", func(d *xpath.DecimalFormat, v string) { d.MinusSign = first(v) }},
		{"infinity", func(d *xpath.DecimalFormat, v string) { d.Infinity = v }},
		{"NaN", func(d *xpath.DecimalFormat, v string) { d.NaN = v }},
		{"exponent-separator", func(d *xpath.DecimalFormat, v string) { d.ExponentSep = first(v) }},
	}
	// errEl is whichever declaration ends up contributing to the merged
	// result, for XTSE1295/1300 error-position purposes if the FINAL
	// combination turns out to have colliding symbols; zero-digit's own
	// setter is preferred (checkDecimalFormat re-reads that attribute off it).
	var errEl *xmltree.Node
	for _, sp := range specs {
		// Two passes: first find the HIGHEST precedence that sets this
		// attribute at all, so a lower-precedence disagreement is never
		// even inspected once a higher override exists (format-number-046:
		// the imported module's OWN two directly-conflicting declarations,
		// both superseded, must never be compared against each other).
		maxPrec, have := 0, false
		for _, d := range decls {
			if _, ok := d.el.AttrLocal(sp.attr); ok && (!have || d.prec > maxPrec) {
				maxPrec, have = d.prec, true
			}
		}
		if !have {
			continue
		}
		var value string
		var set bool
		for _, d := range decls {
			if d.prec != maxPrec {
				continue
			}
			v, ok := d.el.AttrLocal(sp.attr)
			if !ok {
				continue
			}
			if set && v != value {
				return xpath.DecimalFormat{}, nil, errAt(d.el, "err:XTSE1290: conflicting xsl:decimal-format declarations for %q", name)
			}
			set, value = true, v
			if errEl == nil || sp.attr == "zero-digit" {
				errEl = d.el
			}
		}
		sp.apply(&df, value)
	}
	if errEl == nil {
		errEl = decls[0].el
	}
	return df, errEl, nil
}

// checkKeyConflicts reports XTSE1222: two xsl:key declarations with the same
// name but different effective composite values. (XTSE1220, for collations, is
// found as they are added.)
func checkKeyConflicts(ss *Stylesheet) error {
	seenComp := map[string]bool{}
	for _, kd := range ss.keys {
		// XTSE1222 compares the EFFECTIVE @composite value (default "no"), so
		// one declaration writing composite="yes" while another omits it is a
		// conflict too (key-095).
		if prev, ok := seenComp[kd.name]; ok && prev != kd.composite {
			return errAt(kd.el, "err:XTSE1222: xsl:key %q has conflicting composite declarations", kd.name)
		}
		seenComp[kd.name] = kd.composite
	}
	return nil
}

func (c *compiler) compileTemplate(el *xmltree.Node, order int) (*Template, error) {
	t := c.mem.templates.New()
	t.el, t.order, t.importPrec, t.importLo = el, order, c.importPrec, c.importLo
	if m, ok := el.AttrLocal("match"); ok {
		t.matchSrc = m
		pat, err := c.parsePatternFor(el, m)
		if err != nil {
			return nil, errAt(el, "bad match pattern %q: %v", m, err)
		}
		if err := checkPatternGroupingFuncs(el, pat); err != nil {
			return nil, err
		}
		t.pattern = pat
		t.priority = pat.DefaultPriority()
	}
	if n, ok := el.AttrLocal("name"); ok {
		t.name = xmltree.TrimSpace(n)
	}
	if v, ok := el.AttrLocal("visibility"); ok {
		t.visibility = xmltree.TrimSpace(v)
	}
	if mode, ok := el.AttrLocal("mode"); ok {
		if strings.ContainsAny(mode, " \t\n\r#") {
			toks := xmltree.Fields(mode)
			for i, tok := range toks {
				if tok == "#default" {
					// XSLT 3.0: #default means "the default mode", which is
					// whatever [xsl:]default-mode is in scope (the unnamed
					// mode when none is).
					toks[i] = c.modeKey(el, defaultModeWalk(el))
					continue
				}
				toks[i] = c.modeKey(el, resolveModeName(el, tok))
			}
			t.modeToks = toks
		} else {
			t.mode = c.modeKey(el, resolveModeName(el, mode))
		}
	} else {
		t.mode = c.modeKey(el, defaultModeWalk(el))
	}
	t.pkg = c.pkgKey(el)
	if p, ok := el.AttrLocal("priority"); ok {
		trimmed := xmltree.TrimSpace(p)
		if !isXSDDecimalLexical(trimmed) {
			return nil, errAt(el, "err:XTSE0530: priority %q is not a valid number", p)
		}
		f, err := strconv.ParseFloat(trimmed, 64)
		if err != nil {
			return nil, errAt(el, "err:XTSE0530: bad priority %q", p)
		}
		t.priority = f
		t.hasPriority = true
	}
	if a, ok := el.AttrLocal("as"); ok {
		if err := c.checkAs(el, a); err != nil {
			return nil, err
		}
		t.as, t.asString = a, isStringType(el, a)
	}

	// xsl:param children (which must precede other content) define template
	// parameters; everything else (text + elements) is the body.
	for _, ch := range el.Children {
		if ch.Kind != xmltree.KindElement {
			continue
		}
		if ch.Space() == NS && ch.Local() == "param" {
			vd, err := c.compileVarDef(ch, true)
			if err != nil {
				return nil, err
			}
			t.params = append(t.params, vd)
		}
	}
	ci, bodyNodes, err := splitContextItem(el)
	if err != nil {
		return nil, err
	}
	t.ctxItem = ci
	if ci != nil && ci.as != "" {
		if err := c.checkAs(ci.el, ci.as); err != nil {
			return nil, err
		}
	}
	vars := c.localVars
	body, err := c.compileSequence(bodyNodes)
	if err != nil {
		return nil, err
	}
	t.body, t.shape = body, shapeOf(body)
	t.keeps = len(t.params) > 0 || c.localVars != vars
	if t.visibility == "abstract" {
		// Its parameters stay known to xsl:with-param, and ask for nothing.
		for i, p := range t.params {
			t.params[i] = &VarDef{name: p.name, el: p.el, isParam: true, tunnel: p.tunnel}
		}
		t.ctxItem, t.as = nil, ""
		t.body = []instruction{&abstractBody{el: el, what: "template", name: t.name}}
	}
	return t, nil
}

func (c *compiler) compileVarDef(el *xmltree.Node, isParam bool) (*VarDef, error) {
	c.localVars++
	vd := c.mem.varDefs.New()
	vd.el, vd.isParam = el, isParam
	name, _ := el.AttrLocal("name") // required: validateXSLTElement
	vd.name = resolveQName(el, name)
	c.memo.addLocal(el, vd.name)
	if t, ok := el.AttrLocal("tunnel"); ok && xsltBool(t) {
		vd.tunnel = true
	}
	if a, ok := el.AttrLocal("as"); ok {
		if err := c.checkAs(el, a); err != nil {
			return nil, err
		}
		vd.as, vd.asString = a, isStringType(el, a)
	}
	if rq, ok := el.AttrLocal("required"); ok && (rq == "yes" || rq == "true" || rq == "1") {
		vd.requiredParam = true
	}
	if isParam && vd.requiredParam {
		_, hasSel := el.AttrLocal("select")
		if !hasSel && len(childNodesForBody(el)) > 0 {
			return nil, errAt(el, "err:XTSE0010: xsl:%s may not specify both required=\"yes\" and a default value", el.Local())
		}
		if hasSel {
			// XTSE0010: an xsl:param (global or local, including
			// with-param's own required — though with-param has no
			// required attribute in practice, xsl:param does) may not
			// specify BOTH required="yes" and a default select — a
			// required parameter, by definition, never falls back to a
			// default (param-0111).
			return nil, errAt(el, "err:XTSE0010: xsl:%s may not specify both required=\"yes\" and a select attribute", el.Local())
		}
	}
	if sel, ok := el.AttrLocal("select"); ok {
		// @select and non-empty content are mutually exclusive.
		for _, ch := range el.Children {
			bad := ch.Kind == xmltree.KindElement ||
				(ch.Kind == xmltree.KindText && xmltree.TrimSpace(ch.Value) != "")
			if bad {
				return nil, errAt(el, "err:XTSE0620: xsl:%s has both a select attribute and content", el.Local())
			}
		}
		p, err := c.parseXPathFor(el, sel)
		if err != nil {
			return nil, errAt(el, "bad select %q: %v", sel, err)
		}
		vd.sel = p
	} else {
		body, err := c.compileSequence(childNodesForBody(el))
		if err != nil {
			return nil, err
		}
		vd.body, vd.plainText = body, vd.as == "" && plainText(body)
		if vd.as != "" && len(body) > 0 && !(len(body) == 1 && isSequenceSelect(body[0])) {
			vd.shape = shapeOf(body)
		}
	}
	if v, ok := el.AttrLocal("visibility"); ok && !isParam && xmltree.TrimSpace(v) == "abstract" {
		vd.as, vd.sel, vd.plainText, vd.shape = "", nil, false, listNone
		vd.body = []instruction{&abstractBody{el: el, what: "variable", name: clarkName(vd.name)}}
	}
	// "If an optional parameter has no select attribute and has an empty
	// sequence constructor, and there is an as attribute, then the default
	// value of the parameter is an empty sequence. If the empty sequence is
	// not a valid instance of the required type ..., the parameter is
	// treated as a required parameter" (error-0610d/iterate-902/static-012:
	// as="xs:decimal"/"xs:integer" with no default has NO valid empty-
	// sequence default, so it is a non-recoverable XTDE0700 when the caller
	// supplies no value — exactly like an explicit required="yes"). A "?"/"*"
	// occurrence (as-0129: "document-node()?") legitimately defaults to (),
	// so it stays optional.
	if isParam && !vd.requiredParam && vd.sel == nil && len(vd.body) == 0 && vd.as != "" {
		if _, ok := xpath.CoerceToDeclaredType(vd.as, xpath.Sequence{}); !ok {
			vd.requiredParam = true
		}
	}
	return vd, nil
}

// bindSettledStatic records on vd the value the static pass settled for a
// static="yes" global declaration (see VarDef.staticVal).
func (c *compiler) bindSettledStatic(vd *VarDef, el *xmltree.Node) error {
	if st, _ := el.AttrLocal("static"); !isXSLTTrue(xmltree.TrimSpace(st)) {
		return nil
	}
	sd, ok := c.staticsOf(el).staticDecls[clark(vd.name.Space, vd.name.Local)]
	if !ok || sd.unset {
		return nil
	}
	if !hasFunction(sd.value) {
		vd.staticVal, vd.hasStatic = sd.value, true
		return nil
	}
	// A function item holds the context it was made in: the counters, the documents and the
	// cancellation of the compile. Every run therefore makes one of its own, of the same
	// expression.
	if sel, ok := c.hostStaticSelect(el, clark(vd.name.Space, vd.name.Local)); ok {
		p, err := c.parseXPathFor(el, sel)
		if err != nil {
			return errAt(el, "bad select %q: %v", sel, err)
		}
		vd.sel, vd.body = p, nil
	}
	return nil
}

// hasFunction reports whether v is or holds a function item (one made by the user or the
// engine; a map or an array counts for what is in it).
func hasFunction(v xpath.Object) bool {
	for _, it := range xpath.Items(v) {
		switch x := it.(type) {
		case *xpath.Function:
			return true
		case *xpath.Array:
			if slices.ContainsFunc(x.Members(), hasFunction) {
				return true
			}
		case *xpath.Map:
			found := false
			x.Range(func(_ xpath.Item, v xpath.Object) bool {
				found = hasFunction(v)
				return !found
			})
			if found {
				return true
			}
		}
	}
	return false
}

// xmlSpacePreserved reports whether a stylesheet text node is under an
// xml:space="preserve" element (nearest xml:space ancestor wins).
func xmlSpacePreserved(textNode *xmltree.Node) bool {
	for el := textNode.Parent; el != nil; el = el.Parent {
		if el.Kind != xmltree.KindElement {
			continue
		}
		if v, ok := el.Attr("http://www.w3.org/XML/1998/namespace", "space"); ok {
			return v == "preserve"
		}
	}
	return false
}

// localVarReferenced reports whether anything in scope of a local xsl:variable
// — its following siblings and their descendants — could refer to $local.
// Deliberately conservative: any "$", optionally prefixed or Q{}-qualified,
// followed by the local name, anywhere in an attribute value or text node
// (XPath, AVT, TVT, pattern), counts, whatever namespace it would resolve to.
func localVarReferenced(el *xmltree.Node, local string) bool {
	p := el.Parent
	if p == nil {
		return true
	}
	after := false
	for _, sib := range p.Children {
		if sib == el {
			after = true
			continue
		}
		if after && mentionsVar(sib, local) {
			return true
		}
	}
	return false
}

func mentionsVar(n *xmltree.Node, local string) bool {
	switch n.Kind {
	case xmltree.KindText:
		return textMentionsVar(n.Value, local)
	case xmltree.KindElement:
		for _, a := range n.Attrs {
			if textMentionsVar(a.Value, local) {
				return true
			}
		}
		for _, c := range n.Children {
			if mentionsVar(c, local) {
				return true
			}
		}
	}
	return false
}

// textMentionsVar finds "$" [Q{...}] [prefix ":"] local not followed by a
// further name character.
func textMentionsVar(s, local string) bool {
	for i := strings.IndexByte(s, '$'); i >= 0 && i < len(s); i = strings.IndexByte(s, '$') {
		rest := s[i+1:]
		rest = strings.TrimLeft(rest, " \t\r\n")
		if strings.HasPrefix(rest, "Q{") {
			if j := strings.IndexByte(rest, '}'); j >= 0 {
				rest = rest[j+1:]
			}
		} else {
			rest = afterVarPrefix(rest)
		}
		if strings.HasPrefix(rest, local) {
			tail := rest[len(local):]
			if tail == "" || !isNameCharByte(tail[0]) {
				return true
			}
		}
		s = s[i+1:]
	}
	return false
}

// afterVarPrefix drops the "prefix:" of the variable name s starts with. Only
// a ':' directly followed by a name start makes a prefix, as in the XPath
// lexer: in map{$q:1} and map{$q:$r} it separates a map entry and the variable
// is q.
func afterVarPrefix(s string) string {
	j := strings.IndexByte(s, ':')
	if j <= 0 || !isNCNameText(s[:j]) {
		return s
	}
	r, _ := utf8.DecodeRuneInString(s[j+1:])
	if r == ':' || !xmltree.IsNameStartChar(r) {
		return s
	}
	return s[j+1:]
}

// isBareVarRef reports whether an expression is exactly one variable
// reference ("$x", "$p:x", "$Q{u}x") and nothing else.
func isBareVarRef(expr string) bool {
	e := xmltree.TrimSpace(expr)
	if !strings.HasPrefix(e, "$") {
		return false
	}
	e = xmltree.TrimSpace(e[1:])
	if strings.HasPrefix(e, "Q{") {
		j := strings.IndexByte(e, '}')
		if j < 0 {
			return false
		}
		e = e[j+1:]
	} else if j := strings.IndexByte(e, ':'); j > 0 {
		if !isNCNameText(e[:j]) {
			return false
		}
		e = e[j+1:]
	}
	return isNCNameText(e)
}

// varRefsUnder collects the local names of every "$name" mentioned in el's
// own attributes and its subtree (attributes and text).
func varRefsUnder(el *xmltree.Node) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		for i := strings.IndexByte(s, '$'); i >= 0 && i < len(s); i = strings.IndexByte(s, '$') {
			rest := strings.TrimLeft(s[i+1:], " \t\r\n")
			if strings.HasPrefix(rest, "Q{") {
				if j := strings.IndexByte(rest, '}'); j >= 0 {
					rest = rest[j+1:]
				}
			} else {
				rest = afterVarPrefix(rest)
			}
			k := 0
			for k < len(rest) && isNameCharByte(rest[k]) {
				k++
			}
			if k > 0 && !seen[rest[:k]] {
				seen[rest[:k]] = true
				out = append(out, rest[:k])
			}
			s = s[i+1:]
		}
	}
	for _, a := range el.Attrs { // el has no content (its one caller says so)
		add(a.Value)
	}
	return out
}

func isNCNameText(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isNameCharByte(s[i]) {
			return false
		}
	}
	return s != ""
}

// isNameCharByte is a byte-level over-approximation of an XML NameChar: any
// non-ASCII byte counts, so a reference is never missed on a Unicode name.
func isNameCharByte(b byte) bool {
	return b >= 0x80 || b == '_' || b == '-' || b == '.' ||
		(b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// stripDespiteXMLSpace reports whether a whitespace-only stylesheet text node is
// removed even under xml:space="preserve" (XSLT 3.0 §4.3): its immediate
// following sibling is xsl:param/xsl:sort/xsl:context-item/xsl:on-completion,
// its immediate preceding sibling is xsl:catch, or its parent is one of the
// elements whose whitespace children are always removed (whitespace-015: the
// runs before each xsl:sort of an xml:space="preserve" xsl:for-each go, the
// run after the last one stays). Comments and PIs are invisible to the
// adjacency test since §4.3 removes them first; the text nodes they separated
// are one, which mergeTextAcrossComments gave the position of the first.
func stripDespiteXMLSpace(textNode *xmltree.Node) bool {
	p := textNode.Parent
	if p == nil || p.Kind != xmltree.KindElement {
		return false
	}
	if p.Space() == NS {
		switch p.Local() {
		case "accumulator", "analyze-string", "apply-imports", "apply-templates",
			"attribute-set", "call-template", "character-map", "choose", "evaluate",
			"fork", "merge", "merge-source", "mode", "next-iteration", "next-match",
			"override", "package", "stylesheet", "transform", "use-package":
			return true
		}
	}
	idx := -1
	for i, c := range p.Children {
		if c == textNode || c.Kind == xmltree.KindText && c.Line == textNode.Line && c.Col == textNode.Col {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	isXSL := func(n *xmltree.Node, names ...string) bool {
		if n.Kind != xmltree.KindElement || n.Space() != NS {
			return false
		}
		for _, nm := range names {
			if n.Local() == nm {
				return true
			}
		}
		return false
	}
	for i := idx + 1; i < len(p.Children); i++ {
		c := p.Children[i]
		if c.Kind != xmltree.KindElement { // a comment, or more of the same text
			continue
		}
		if isXSL(c, "param", "sort", "context-item", "on-completion") {
			return true
		}
		break
	}
	for i := idx - 1; i >= 0; i-- {
		c := p.Children[i]
		if c.Kind == xmltree.KindComment || c.Kind == xmltree.KindPI {
			continue
		}
		return isXSL(c, "catch")
	}
	return false
}

// expandTextFor returns the effective expand-text setting for a text node: the
// nearest ancestor element carrying an expand-text (xsl: elements) or
// xsl:expand-text (literal elements) attribute wins; otherwise it is off.
func (c *compiler) expandTextFor(textNode *xmltree.Node) bool {
	for el := textNode.Parent; el != nil; el = el.Parent {
		if el.Kind != xmltree.KindElement {
			continue
		}
		var v string
		var ok bool
		if el.Space() == NS {
			v, ok = el.AttrLocal("expand-text")
		} else {
			v, ok = el.Attr(NS, "expand-text")
		}
		if ok {
			// The attribute is an XSLT boolean, so surrounding whitespace is
			// insignificant (cvt-004..007 spell it " yes " / " true " / " 1 ").
			return isXSLTTrue(xmltree.TrimSpace(v))
		}
	}
	// expand-text is an INHERITED attribute scoped to one stylesheet module's
	// element tree: an imported module that declares none has it off, whatever
	// the importing module said (cvt-049). The walk above already finds the
	// principal module's own root, so there is no cross-module default here.
	return false
}

// isXSLTTrue reports whether an XSLT yes-or-no attribute value is true: the
// legacy "yes" plus the full xs:boolean lexical space ("true"/"1"), matching
// how xsl:key/@composite and xsl:param/@required are already read here.
func isXSLTTrue(v string) bool {
	return v == "yes" || v == "true" || v == "1"
}

// instructionsUpTo bounds the instructions compileSequence makes of
// nodes[i:]: its elements and the text nodes that are not whitespace only
// (the whitespace between elements is stripped, whether or not xml:space
// keeps it, so counting it would double the list's capacity). It sizes the
// list once, at the first instruction, in place of the 1-2-4-8 regrowth.
func (c *compiler) instructionsUpTo(nodes []*xmltree.Node, i int) int {
	n := 0
	for _, nd := range nodes[i:] {
		switch nd.Kind {
		case xmltree.KindElement:
			n++
		case xmltree.KindText:
			if !c.spaceOnly(nd.Value) {
				n++
			}
		}
	}
	return n
}

// compileSequence compiles the children (in document order, including text) of
// a template-body element into instructions.
// spaceOnly is isXMLSpaceOnly, with the runs of white space seen last kept by
// their length: the indentation of a stylesheet is the same few strings, and
// the parser shares each.
func (c *compiler) spaceOnly(v string) bool {
	at := &c.wsSeen[len(v)%len(c.wsSeen)]
	if v == *at {
		return true
	}
	if !isXMLSpaceOnly(v) {
		return false
	}
	*at = v
	return true
}

func (c *compiler) compileSequence(nodes []*xmltree.Node) ([]instruction, error) {
	var out []instruction
	nodes = mergeTextAcrossComments(nodes)
	// Whether xml:space preserves whitespace is a property of the parent
	// element's scope, the same for every text node under one parent: it is
	// looked up once per parent (an ancestor walk), not once per
	// whitespace-only text node — most text nodes of a pretty-printed
	// stylesheet.
	var spaceParent *xmltree.Node
	preserved := false
	for i, n := range nodes {
		switch n.Kind {
		case xmltree.KindText:
			if c.spaceOnly(n.Value) {
				if n.Parent != spaceParent || spaceParent == nil {
					spaceParent, preserved = n.Parent, xmlSpacePreserved(n)
				}
				if !preserved || stripDespiteXMLSpace(n) {
					// Strip whitespace-only text nodes from the stylesheet.
					continue
				}
			}
			if out == nil {
				out = c.mem.bodies.List(c.instructionsUpTo(nodes, i))[:0]
			}
			if c.expandTextFor(n) {
				a, err := c.parseAVTFor(n, n.Value) // TVT uses the same {expr} syntax as AVTs
				if err != nil {
					if c.found.add(n, err) {
						continue
					}
					return nil, placed(n, err)
				}
				if lit, ok := a.isConstant(); ok {
					out = append(out, c.litText(lit))
				} else {
					out = append(out, newTVT(a, n.Parent))
				}
				continue
			}
			out = append(out, c.litText(n.Value))
		case xmltree.KindElement:
			ins, err := c.compileElement(n)
			if err != nil {
				if c.found.add(n, err) {
					continue
				}
				return nil, placed(n, err)
			}
			if ins != nil {
				if out == nil {
					out = c.mem.bodies.List(c.instructionsUpTo(nodes, i))[:0]
				}
				out = append(out, ins)
			}
		}
	}
	// xsl:on-empty / xsl:on-non-empty need the whole constructor's result
	// before deciding: wrap the list in a coordinating instruction. XTSE0010:
	// xsl:on-empty may only be followed by other on-empty/on-non-empty markers.
	hasMarker := false
	for i, in := range out {
		m, ok := in.(*onEmptyInstr)
		if !ok {
			continue
		}
		hasMarker = true
		if !m.nonEmpty && i != len(out)-1 {
			// xsl:on-empty must be the LAST instruction in the sequence
			// constructor — not merely the last content-generating one: an
			// xsl:on-non-empty after it is equally an error
			// (on-non-empty-013, alongside on-empty-003/004's ordinary
			// instructions).
			return nil, fmt.Errorf("err:XTSE0010: xsl:on-empty must be the last instruction in the sequence constructor")
		}
	}
	if hasMarker {
		return []instruction{&condContent{parts: out}}, nil
	}
	return out, nil
}

func (c *compiler) bodyOf(el *xmltree.Node) ([]instruction, error) {
	return c.compileSequence(childNodesForBody(el))
}

func (c *compiler) compileElement(el *xmltree.Node) (instruction, error) {
	if el.Space() != NS {
		if c.isExtensionElement(el) {
			if el.Space() == exslNS && el.Local() == "document" {
				return c.compileExsltDocument(el)
			}
			return c.compileExtensionElement(el)
		}
		return c.compileLiteralElement(el)
	}
	// Registry-based instructions (instr_*.go) take precedence.
	if fn, ok := instrRegistry[el.Local()]; ok {
		if el.Local() == "next-match" || el.Local() == "apply-imports" {
			c.nextMatchUsed = true
		}
		return fn(c, el)
	}
	switch el.Local() {
	case "value-of":
		vo := c.mem.valueOfs.New()
		vo.el = el
		if s, ok := el.AttrLocal("separator"); ok {
			sepavt, err := c.parseAVTFor(el, s)
			if err != nil {
				return nil, errAt(el, "bad separator %q: %v", s, err)
			}
			vo.sep = sepavt
		}
		if d, ok := el.AttrLocal("disable-output-escaping"); ok && xsltBool(d) {
			vo.doe, c.usesDOE = true, true
		}
		if sel, ok := el.AttrLocal("select"); ok {
			p, err := c.parseXPathFor(el, sel)
			if err != nil {
				return nil, errAt(el, "bad select %q: %v", sel, err)
			}
			vo.sel = p
		} else {
			// XSLT 3.0: xsl:value-of may take a sequence-constructor body.
			body, err := c.compileSequence(childNodesForBody(el))
			if err != nil {
				return nil, err
			}
			vo.body = body
		}
		return vo, nil
	case "text":
		var sb strings.Builder
		var firstText *xmltree.Node
		for _, ch := range el.Children {
			if ch.Kind == xmltree.KindText {
				if firstText == nil {
					firstText = ch
				}
				sb.WriteString(ch.Value)
			}
		}
		doe := false
		if d, ok := el.AttrLocal("disable-output-escaping"); ok && xsltBool(d) {
			doe = true
		}
		// Text value templates apply inside xsl:text too when expand-text is on.
		if firstText != nil && c.expandTextFor(firstText) {
			a, err := c.parseAVTFor(el, sb.String())
			if err != nil {
				return nil, err
			}
			if lit, ok := a.isConstant(); ok {
				return c.textInstr(lit, doe), nil
			}
			return newTVT(a, el), nil
		}
		return c.textInstr(sb.String(), doe), nil
	case "apply-templates":
		at := c.mem.applies.New()
		at.el = el
		if sel, ok := el.AttrLocal("select"); ok {
			p, err := c.parseXPathFor(el, sel)
			if err != nil {
				return nil, errAt(el, "bad select %q: %v", sel, err)
			}
			at.sel = p
		}
		if mode, ok := el.AttrLocal("mode"); ok {
			if xmltree.TrimSpace(mode) == "#default" {
				at.mode = c.modeKey(el, defaultModeWalk(el))
			} else {
				at.mode = c.modeKey(el, resolveModeName(el, xmltree.TrimSpace(mode)))
			}
		} else {
			at.mode = c.modeKey(el, defaultModeWalk(el))
		}
		sorts, params, err := c.compileSortsAndParams(el)
		if err != nil {
			return nil, err
		}
		at.sorts = sorts
		at.params = params
		return at, nil
	case "for-each":
		sel, err := c.requireExpr(el, "select")
		if err != nil {
			return nil, err
		}
		fe := &forEach{sel: sel, el: el}
		sorts, _, err := c.compileSortsAndParams(el)
		if err != nil {
			return nil, err
		}
		fe.sorts = sorts
		body, err := c.compileSequence(nonSortChildren(el))
		if err != nil {
			return nil, err
		}
		fe.body = body
		fe.itself, fe.fixed = isContextItem(body), fixedOrder(sorts)
		fe.shape = shapeOf(body)
		fe.join = fe.joined()
		return fe, nil
	case "if":
		test, err := c.requireExpr(el, "test")
		if err != nil {
			return nil, err
		}
		body, err := c.bodyOf(el)
		if err != nil {
			return nil, err
		}
		in := c.mem.ifs.New()
		in.test, in.body, in.el, in.shape = test, body, el, shapeOf(body)
		return in, nil
	case "choose":
		return c.compileChoose(el)
	case "variable":
		vd, err := c.compileVarDef(el, false)
		if err != nil {
			return nil, err
		}
		vd.key = c.memo.keyOf(el, vd.name)
		lv := c.mem.localVars.New()
		lv.def = vd
		if sel, ok := el.AttrLocal("select"); ok && isBareVarRef(sel) && len(elementChildren(el)) == 0 &&
			!localVarReferenced(el, vd.name.Local) {
			lv.unused = true
			lv.refs = varRefsUnder(el)
		}
		return lv, nil
	case "call-template":
		name, _ := el.AttrLocal("name") // required: validateXSLTElement
		_, params, err := c.compileSortsAndParams(el)
		if err != nil {
			return nil, err
		}
		ct := c.mem.calls.New()
		ct.name, ct.key, ct.params, ct.el = name, clarkName(resolveQName(el, name)), params, el
		return ct, nil
	case "attribute":
		name, err := c.requireAVT(el, "name")
		if err != nil {
			return nil, err
		}
		var nsavt *avt
		if v, ok := el.AttrLocal("namespace"); ok {
			var nerr error
			if nsavt, nerr = c.parseAVTFor(el, v); nerr != nil {
				return nil, errAt(el, "bad namespace %q: %v", v, nerr)
			}
		}
		// @select (XSLT 2.0+) computes the value directly from an XPath
		// expression instead of a sequence-constructor body
		// (attribute-set-1813/1814); @separator (XSLT 3.0) then joins a
		// multi-item result (default: a single space).
		var sepavt *avt
		if s, ok := el.AttrLocal("separator"); ok {
			var serr error
			if sepavt, serr = c.parseAVTFor(el, s); serr != nil {
				return nil, errAt(el, "bad separator %q: %v", s, serr)
			}
		}
		val, err := compileValidation(el, vkAttribute)
		if err != nil {
			return nil, err
		}
		if v, ok := el.AttrLocal("select"); ok {
			sel, err := c.parseXPathFor(el, v)
			if err != nil {
				return nil, errAt(el, "bad select %q: %v", v, err)
			}
			n := &attrInstr{name: name, ns: nsavt, sel: sel, sep: sepavt, el: el, val: val}
			n.known = fixedName(name, nsavt, n.nameOf)
			return n, nil
		}
		body, err := c.bodyOf(el)
		if err != nil {
			return nil, err
		}
		n := &attrInstr{name: name, ns: nsavt, body: body, sep: sepavt, el: el, val: val}
		n.known = fixedName(name, nsavt, n.nameOf)
		return n, nil
	case "element":
		name, err := c.requireAVT(el, "name")
		if err != nil {
			return nil, err
		}
		var nsavt *avt
		if v, ok := el.AttrLocal("namespace"); ok {
			var nerr error
			if nsavt, nerr = c.parseAVTFor(el, v); nerr != nil {
				return nil, errAt(el, "bad namespace %q: %v", v, nerr)
			}
		}
		val, err := compileValidation(el, vkElement)
		if err != nil {
			return nil, err
		}
		body, err := c.bodyOf(el)
		if err != nil {
			return nil, err
		}
		n := &elemInstr{name: name, ns: nsavt, body: body, el: el, useSets: attrSetNames(el),
			noInheritNS: noInheritNamespaces(el), val: val}
		n.known = fixedName(name, nsavt, n.nameOf)
		return n, nil
	case "copy":
		body, err := c.bodyOf(el)
		if err != nil {
			return nil, err
		}
		cval, err := compileValidation(el, vkCopy)
		if err != nil {
			return nil, err
		}
		ci := &copyInstr{body: body, el: el, useSets: attrSetNames(el), noInheritNS: noInheritNamespaces(el), val: cval}
		if v, ok := el.AttrLocal("copy-namespaces"); ok && !xsltBool(v) {
			ci.noCopyNS = true
		}
		if v, ok := el.AttrLocal("select"); ok {
			sel, err := c.parseXPathFor(el, v)
			if err != nil {
				return nil, errAt(el, "bad select %q: %v", v, err)
			}
			ci.sel = sel
		}
		return ci, nil
	case "copy-of":
		sel, err := c.requireExpr(el, "select")
		if err != nil {
			return nil, err
		}
		coval, err := compileValidation(el, vkCopyOf)
		if err != nil {
			return nil, err
		}
		co := &copyOf{sel: sel, el: el, val: coval}
		if v, ok := el.AttrLocal("copy-accumulators"); ok {
			if !isXSLTBooleanLexical(v) {
				return nil, errAt(el, "err:XTSE0020: copy-accumulators=%q is not an XSLT boolean", v)
			}
			co.copyAccumulators = isXSLTTrue(xmltree.TrimSpace(v))
		}
		if v, ok := el.AttrLocal("copy-namespaces"); ok && !xsltBool(v) {
			co.noCopyNS = true
		}
		return co, nil
	case "comment":
		// @select (XSLT 2.0+) computes the value directly from an XPath
		// expression instead of a sequence-constructor body.
		if v, ok := el.AttrLocal("select"); ok {
			sel, err := c.parseXPathFor(el, v)
			if err != nil {
				return nil, errAt(el, "bad select %q: %v", v, err)
			}
			return &commentInstr{sel: sel, el: el}, nil
		}
		body, err := c.bodyOf(el)
		if err != nil {
			return nil, err
		}
		return &commentInstr{body: body, el: el}, nil
	case "processing-instruction":
		name, err := c.requireAVT(el, "name")
		if err != nil {
			return nil, err
		}
		if v, ok := el.AttrLocal("select"); ok {
			sel, err := c.parseXPathFor(el, v)
			if err != nil {
				return nil, errAt(el, "bad select %q: %v", v, err)
			}
			return &piInstr{name: name, sel: sel, el: el}, nil
		}
		body, err := c.bodyOf(el)
		if err != nil {
			return nil, err
		}
		return &piInstr{name: name, body: body, el: el}, nil
	case "sequence":
		// XSLT 3.0 allows either @select or a contained sequence constructor.
		if _, ok := el.AttrLocal("select"); ok {
			sel, err := c.requireExpr(el, "select")
			if err != nil {
				return nil, err
			}
			n := &sequenceInstr{sel: sel, el: el}
			if sel.OnlyCalls(func(string, string, int) bool { return true }) {
				c.callSeqs = append(c.callSeqs, n)
			}
			return n, nil
		}
		body, err := c.compileSequence(childNodesForBody(el))
		if err != nil {
			return nil, err
		}
		return &sequenceInstr{body: body, el: el}, nil
	case "analyze-string":
		return c.compileAnalyzeString(el)
	default:
		if inForwardsCompatScope(el) {
			return c.compileForwardsCompat(el)
		}
		return nil, errAt(el, "err:XTSE0010: unknown instruction xsl:%s%s", el.Local(), xpath.DidYouMean(el.Local(), maps.Keys(xsltElemSpecs)))
	}
}

func (c *compiler) compileKey(el *xmltree.Node) (*KeyDef, error) {
	name, _ := el.AttrLocal("name") // name and match are required: validateXSLTElement
	// The key name is a QName resolved against the in-scope namespaces of the
	// xsl:key declaration; store its expanded (Clark) form so key('prefix:name',
	// ...) calls that use a DIFFERENT prefix bound to the same namespace URI
	// still find it (key-013: xsl:key uses prefix "baz", the key() call "bar",
	// both bound to the same URI).
	kd := &KeyDef{name: clarkName(resolveQName(el, name)), el: el}
	if comp, ok := el.AttrLocal("composite"); ok {
		kd.composite = comp == "yes" || comp == "1" || comp == "true"
		kd.hasComposite = true
	}
	if coll, ok := el.AttrLocal("collation"); ok {
		if _, err := xpath.ResolveCollator(absCollation(el, coll)); err != nil {
			return nil, errAt(el, "err:XTSE1210: xsl:key collation %q is not recognized by this processor", coll)
		}
	}
	if v, ok := el.AttrLocal("collation"); ok {
		kd.collURI = absCollation(el, v)
	} else {
		kd.collURI = defaultCollationWalk(el)
	}
	m, _ := el.AttrLocal("match")
	pat, err := c.parsePatternFor(el, m)
	if err != nil {
		return nil, errAt(el, "bad key match %q: %v", m, err)
	}
	if err := checkPatternGroupingFuncs(el, pat); err != nil {
		return nil, err
	}
	kd.match = pat
	// @use and non-empty content are mutually exclusive, and exactly one of
	// them must be present (err:XTSE1205 — error-1205a/b): a use-attribute
	// key with a body, or a body-less key with no use attribute either, are
	// both static errors.
	hasContent := false
	for _, ch := range el.Children {
		if ch.Kind == xmltree.KindElement || (ch.Kind == xmltree.KindText && xmltree.TrimSpace(ch.Value) != "") {
			hasContent = true
			break
		}
	}
	if useSrc, ok := el.AttrLocal("use"); ok {
		if hasContent {
			return nil, errAt(el, "err:XTSE1205: xsl:key has both a use attribute and non-empty content")
		}
		use, err := c.parseXPathFor(el, useSrc)
		if err != nil {
			return nil, errAt(el, "bad use %q: %v", useSrc, err)
		}
		kd.use = use
	} else {
		if !hasContent {
			return nil, errAt(el, "err:XTSE1205: xsl:key requires either a use attribute or non-empty content")
		}
		// No @use: the values come from a sequence-constructor body instead
		// (key-073/074 — mirrors xsl:variable's select-attribute-or-content
		// pattern).
		body, err := c.compileSequence(childNodesForBody(el))
		if err != nil {
			return nil, err
		}
		kd.body = body
	}
	return kd, nil
}

func (c *compiler) compileFunction(el *xmltree.Node) (*FuncDef, error) {
	name, _ := el.AttrLocal("name") // required: validateXSLTElement
	fd := &FuncDef{name: resolveQName(el, name), el: el, importPrec: c.importPrec}
	if fd.name.Space == "" {
		return nil, errAt(el, "err:XTSE0740: xsl:function name %q must be in a namespace", name)
	}
	if isReservedNS(fd.name.Space) {
		return nil, errAt(el, "err:XTSE0080: xsl:function name %q is in a reserved namespace", name)
	}
	if a, ok := el.AttrLocal("as"); ok {
		if err := c.checkAs(el, a); err != nil {
			return nil, err
		}
		fd.as, fd.asString = a, isStringType(el, a)
	}
	if v, ok := el.AttrLocal("visibility"); ok {
		fd.visibility = xmltree.TrimSpace(v)
	}
	// new-each-time="no" makes the function DETERMINISTIC in the strong sense:
	// repeated calls with the same arguments must deliver the same node
	// identities (function-1025 counts distinct nodes, -1026 distinct
	// generate-id values). cache="yes" is the weaker "please reuse results"
	// request (function-1031's fib(92) is unusable without it). Both are
	// honoured by memoizing on the argument values.
	if v, ok := el.AttrLocal("new-each-time"); ok {
		switch xmltree.TrimSpace(v) {
		case "no", "false", "0":
			fd.memoize, fd.deterministic = true, true
		}
	}
	if v, ok := el.AttrLocal("cache"); ok && isXSLTTrue(xmltree.TrimSpace(v)) {
		fd.memoize = true
	}
	for _, ch := range el.Children {
		if ch.Kind != xmltree.KindElement {
			continue
		}
		if ch.Space() == NS && ch.Local() == "param" {
			// A stylesheet function's parameters must not specify a default
			// value: no select attribute, and empty content (XTSE0760) —
			// every call supplies every argument.
			if _, ok := ch.AttrLocal("select"); ok {
				return nil, errAt(ch, "err:XTSE0760: xsl:param inside xsl:function must not have a select attribute")
			}
			for _, gc := range ch.Children {
				if gc.Kind == xmltree.KindElement || (gc.Kind == xmltree.KindText && xmltree.TrimSpace(gc.Value) != "") {
					return nil, errAt(ch, "err:XTSE0760: xsl:param inside xsl:function must have empty content")
				}
			}
			vd, err := c.compileVarDef(ch, true)
			if err != nil {
				return nil, err
			}
			fd.params = append(fd.params, vd)
		}
	}
	body, err := c.compileSequence(childNodesForBody(el))
	if err != nil {
		return nil, err
	}
	fd.body = body
	fd.valued = len(body) > 1 || len(body) == 1 && !isSequenceSelect(body[0])
	fd.wantsNodes = fd.as != "" && xpath.SeqTypeWantsNodes(fd.as)
	withText := fd.as != "" && !fd.wantsNodes
	fd.valued = fd.valued && valueShaped(body, withText)
	if s := shapeOf(body); !(len(body) == 1 && isSequenceSelect(body[0])) && (s == listValues || s == listText && withText) {
		fd.shape = s
	}
	return fd, nil
}

func (c *compiler) compileAnalyzeString(el *xmltree.Node) (instruction, error) {
	sel, err := c.requireExpr(el, "select")
	if err != nil {
		return nil, err
	}
	regex, err := c.requireAVT(el, "regex")
	if err != nil {
		return nil, err
	}
	as := &analyzeString{sel: sel, regex: regex, el: el}
	if v, ok := el.AttrLocal("flags"); ok {
		a, err := c.parseAVTFor(el, v)
		if err != nil {
			return nil, errAt(el, "xsl:analyze-string bad flags %q: %v", v, err)
		}
		as.flags = a
	}
	for _, ch := range el.Children {
		if ch.Kind != xmltree.KindElement {
			continue
		}
		switch ch.Local() { // no other child: validateXSLTElement
		case "matching-substring":
			body, err := c.compileSequence(childNodesForBody(ch))
			if err != nil {
				return nil, err
			}
			as.matching = body
		case "non-matching-substring":
			body, err := c.compileSequence(childNodesForBody(ch))
			if err != nil {
				return nil, err
			}
			as.nonMatching = body
		}
	}
	return as, nil
}

func (c *compiler) compileChoose(el *xmltree.Node) (instruction, error) {
	ch := c.mem.chooses.New()
	n := 0
	for _, w := range el.Children {
		if w.Kind == xmltree.KindElement && w.Local() == "when" {
			n++
		}
	}
	ch.whens = c.mem.whens.List(n)[:0]
	for _, w := range el.Children {
		if w.Kind != xmltree.KindElement {
			continue
		}
		switch w.Local() {
		case "when":
			test, err := c.requireExpr(w, "test")
			if err != nil {
				return nil, err
			}
			body, err := c.bodyOf(w)
			if err != nil {
				return nil, err
			}
			ch.whens = append(ch.whens, whenClause{test: test, body: body, el: w, shape: shapeOf(body)})
		case "otherwise":
			body, err := c.bodyOf(w)
			if err != nil {
				return nil, err
			}
			ch.otherwise, ch.shape = body, shapeOf(body)
		}
	}
	return ch, nil
}

// excludedResultURIs collects, from el and every stylesheet ancestor, the
// namespace URIs an exclude-result-prefixes (xsl:exclude-result-prefixes on a
// literal element; plain exclude-result-prefixes on an xsl: element) token
// resolves to at ITS OWN declaring element's scope — "#default" resolves to
// that scope's default-namespace URI, "#all" sets excludeAll (nothing is ever
// copied below that point).
func excludedResultURIs(el *xmltree.Node) map[string]bool {
	var uris map[string]bool
	for cur := el; cur != nil; cur = cur.Parent {
		if cur.Kind != xmltree.KindElement {
			continue
		}
		for uri := range excludedResultURIsAt(cur) {
			if uris == nil {
				uris = map[string]bool{}
			}
			uris[uri] = true
		}
	}
	return uris
}

// excludedResultURIs is the free function of that name through a cache of
// each declaring element's contribution (excludedResultURIsAt): the walk
// from a literal result element up to the stylesheet element parsed that
// element's attribute, and built a map, for every literal result element
// of the stylesheet. The map of a lone contributing element is returned
// itself (read-only to every caller), and only several are merged.
//
// by is the one contributing element, nil if there is none, and el itself where
// there are several: then nothing is known of another element.
func (c *compiler) excludedResultURIs(el *xmltree.Node) (uris map[string]bool, by *xmltree.Node) {
	var merged map[string]bool
	for cur := el; cur != nil; cur = cur.Parent {
		if cur.Kind != xmltree.KindElement {
			continue
		}
		if p := cur.Parent; !c.exclSeen && p != nil && p.Parent != nil && p.Parent.Kind == xmltree.KindElement {
			continue
		}
		own, ok := c.exclDecl[cur]
		if !ok {
			own = excludedResultURIsAt(cur)
			if c.exclDecl == nil {
				c.exclDecl = map[*xmltree.Node]map[string]bool{}
			}
			c.exclDecl[cur] = own
		}
		if len(own) == 0 {
			continue
		}
		switch {
		case uris == nil:
			uris, by = own, cur
		case merged == nil:
			merged = make(map[string]bool, len(uris)+len(own))
			for u := range uris {
				merged[u] = true
			}
			uris, by = merged, el
			fallthrough
		default:
			for u := range own {
				merged[u] = true
			}
		}
	}
	return uris, by
}

// excludedResultURIsAt is the contribution of one element's own
// exclude-result-prefixes and extension-element-prefixes attributes to
// excludedResultURIs: the URIs their tokens resolve to at that element, nil
// without either.
func excludedResultURIsAt(cur *xmltree.Node) map[string]bool {
	// An extension namespace is an excluded one, too (§11.1.3).
	uris := extensionURIsAt(cur)
	var v string
	var ok bool
	if cur.Space() == NS {
		v, ok = cur.AttrLocal("exclude-result-prefixes")
	} else {
		v, ok = cur.Attr(NS, "exclude-result-prefixes")
	}
	if !ok {
		return uris
	}
	for _, tok := range xmltree.Fields(v) {
		switch tok {
		case "#all":
			// "#all indicates that all namespaces that are in scope FOR
			// THE STYLESHEET ELEMENT that is the parent of the
			// exclude-result-prefixes attribute are designated as
			// excluded namespaces" (XSLT 3.0 §5.6.2) — a fixed snapshot
			// taken AT cur, not "everything found anywhere in the
			// subtree forever after". The spec's own worked example:
			// exclude-result-prefixes="#all" on xsl:stylesheet (in
			// scope there: xsl, a, b) does NOT exclude xmlns:d="d.uri"
			// declared later on a literal result element deep inside a
			// template, because d.uri was never in scope at
			// xsl:stylesheet itself (copy-1220/1221: an unrelated
			// "w" prefix declared on a literal element nested inside
			// the template survives an ancestor #all the same way).
			for _, uri := range cur.InScopeNamespaces() {
				if uri == "" {
					continue
				}
				if uris == nil {
					uris = map[string]bool{}
				}
				uris[uri] = true
			}
		case "#default":
			if def, ok := cur.LookupPrefix(""); ok && def != "" {
				if uris == nil {
					uris = map[string]bool{}
				}
				uris[def] = true
			}
		default:
			if uri, ok := cur.LookupPrefix(tok); ok {
				if uris == nil {
					uris = map[string]bool{}
				}
				uris[uri] = true
			}
		}
	}
	return uris
}

// extensionElementURIs collects, from el and every stylesheet ancestor, the
// namespace URIs an extension-element-prefixes (xsl:extension-element-prefixes
// on a literal element; plain extension-element-prefixes on an xsl: element —
// most commonly xsl:stylesheet/xsl:transform itself) token resolves to at ITS
// OWN declaring element's scope — "#default" resolves to that scope's
// default-namespace URI. Per XSLT §3.5 these namespaces are extension
// namespaces for el and every descendant, cumulatively across all declaring
// ancestors (version-005/032: a literal element in one of these namespaces
// that this processor doesn't implement as an extension instruction runs its
// xsl:fallback content instead of being copied through).
func extensionElementURIs(el *xmltree.Node) map[string]bool {
	var uris map[string]bool
	for cur := el; cur != nil; cur = cur.Parent {
		if cur.Kind != xmltree.KindElement {
			continue
		}
		for uri := range extensionURIsAt(cur) {
			if uris == nil {
				uris = map[string]bool{}
			}
			uris[uri] = true
		}
	}
	return uris
}

// extensionURIsAt is what one element's own attribute adds to
// extensionElementURIs, nil without the attribute.
func extensionURIsAt(cur *xmltree.Node) map[string]bool {
	var v string
	var ok bool
	if cur.Space() == NS {
		v, ok = cur.AttrLocal("extension-element-prefixes")
	} else {
		v, ok = cur.Attr(NS, "extension-element-prefixes")
	}
	if !ok {
		return nil
	}
	uris := map[string]bool{}
	for _, tok := range xmltree.Fields(v) {
		if tok == "#default" {
			tok = ""
		}
		if uri, found := cur.LookupPrefix(tok); found && uri != "" {
			uris[uri] = true
		}
	}
	return uris
}

// isExtensionElement reports whether el's own namespace is an extension
// namespace in scope for it (see extensionElementURIs). Such an element
// is compiled as an extension instruction: exsl:document, or the fallback-driven
// extInstr of one this processor does not know.
func isExtensionElement(el *xmltree.Node) bool {
	if el.Space() == "" || el.Space() == NS {
		return false
	}
	return extensionElementURIs(el)[el.Space()]
}

// isExtensionElement is the function of that name, which asks only the elements
// that may have the attribute (exclSeen).
func (c *compiler) isExtensionElement(el *xmltree.Node) bool {
	if c.exclSeen {
		return isExtensionElement(el)
	}
	if el.Space() == "" {
		return false
	}
	for cur := el; cur != nil; cur = cur.Parent {
		if p := cur.Parent; cur.Kind == xmltree.KindElement && (p == nil || p.Parent == nil || p.Parent.Kind != xmltree.KindElement) &&
			extensionURIsAt(cur)[el.Space()] {
			return true
		}
	}
	return false
}

// ambientResultNamespaces implements the XSLT rule that a literal result
// element carries every namespace binding that is in scope for it IN THE
// STYLESHEET (not just ones its own name/attributes happen to use), unless
// excluded via exclude-result-prefixes, aliased via xsl:namespace-alias, or
// it is the XSLT namespace itself (attribute-0601/1301: a "ped"/"bdd" prefix
// bound only on an ancestor xsl:stylesheet must still show up — and still
// occupy that prefix, forcing a real conflict's fixup elsewhere — on a
// literal result element deep inside it). already lists the namespace nodes
// explicitly declared ON el (so they are not duplicated).
// usedURIs marks the namespace URIs actually needed to represent el's own
// (post-alias) name or one of its attribute names — those survive exclusion
// below (namespace-0913/0914: even under exclude-result-prefixes="#all",
// nothing else would supply the binding an element's own QName needs).
func (c *compiler) ambientResultNamespaces(out []nsBinding, el *xmltree.Node, already []*xmltree.Node, nsAlias map[string]xmltree.Name, usedURIs map[string]bool, neededPrefix map[string]string, excl map[string]bool) []nsBinding {
	// The in-scope bindings, nearest declaration first per prefix, gathered
	// into the compiler's scratch list and sorted by prefix (deterministic
	// output order) — where a map was built and its keys copied out and
	// sorted for every literal result element. The two or three bindings
	// el declares itself (already) are scanned, not indexed.
	// (Elements without a declaration of their own below the same declaring
	// element have the same ones: the list stays for the next of them.)
	from := el
	for from != nil && len(from.NSDecls()) == 0 {
		if from.NSBarrier() { // inherit-namespaces="no"
			return out
		}
		from = from.Parent
	}
	if from == nil {
		return out
	}
	if c.nsFrom != from {
		scope := c.nsScratch[:0]
		var seen map[string]bool
		for cur := from; cur != nil; cur = cur.Parent {
			for _, ns := range cur.NSDecls() {
				pfx := ns.Local()
				if len(scope) == 16 {
					seen = map[string]bool{}
					for _, b := range scope {
						seen[b.pfx] = true
					}
				}
				if seen != nil && seen[pfx] || seen == nil && slices.ContainsFunc(scope, func(b nsBinding) bool { return b.pfx == pfx }) {
					continue
				}
				if seen != nil {
					seen[pfx] = true
				}
				scope = append(scope, nsBinding{pfx: pfx, uri: ns.Value})
			}
			if cur.NSBarrier() {
				break
			}
		}
		slices.SortFunc(scope, func(a, b nsBinding) int { return strings.Compare(a.pfx, b.pfx) })
		c.nsFrom, c.nsScratch = from, scope
	}
	scope := c.nsScratch
	for _, b := range scope {
		pfx, uri := b.pfx, b.uri
		if uri == "" || uri == NS {
			continue
		}
		have := false
		for _, ns := range already {
			if ns.Local() == pfx {
				have = true
				break
			}
		}
		if have {
			continue
		}
		aliasTarget := false
		for _, t := range nsAlias {
			if t.Space == uri {
				aliasTarget = true
			}
		}
		if excl[uri] && !aliasTarget {
			// The used-URI exception only applies when nothing else already
			// provides this URI a binding (result-document-0217/0401: el's
			// own literal xmlns="..." already satisfies its name's need, so
			// a second, ambient prefix for the same excluded URI must still
			// be dropped, not duplicated).
			haveURI := false
			for _, ns := range already {
				if ns.Value == uri {
					haveURI = true
					break
				}
			}
			if !usedURIs[uri] || haveURI || pfx != neededPrefix[uri] {
				continue
			}
		}
		if _, aliased := nsAlias[uri]; aliased {
			continue
		}
		out = append(out, b)
	}
	return out
}

// nsBinding is one in-scope namespace binding (ambientResultNamespaces).
type nsBinding struct{ pfx, uri string }

// scopeNS is a list of namespaces that elements declare (shareScope). The
// xmltree.NSList they share is made for the first of them.
type scopeNS struct {
	binds []nsBinding
	made  atomic.Pointer[xmltree.NSList] // (a stylesheet's are used by concurrent runs)
}

func (s *scopeNS) list() *xmltree.NSList {
	if l := s.made.Load(); l != nil {
		return l
	}
	return s.make()
}

func (s *scopeNS) make() *xmltree.NSList {
	decls := make([]xmltree.Name, len(s.binds))
	for i, b := range s.binds {
		decls[i] = xmltree.Name{Local: b.pfx, Space: b.uri}
	}
	l := xmltree.NewNSList(decls)
	s.made.Store(l)
	return l
}

// literalNamespaces returns the namespaces of a literal result element named name
// with the declarations nsNodes: those and the ones in scope for it.
func (c *compiler) literalNamespaces(el *xmltree.Node, name xmltree.Name, nsNodes []*xmltree.Node, nsAlias map[string]xmltree.Name, excl map[string]bool) *scopeNS {
	// exclude-result-prefixes applies to el's OWN namespace nodes too, not
	// just the ambient ones added below (namespace-0911: it excludes by
	// resolved URI, so a prefix re-declared here to an already-excluded URI
	// is dropped as well) — the namespace:: axis's normal ancestor-walk
	// inheritance then still finds an unexcluded outer binding of the same
	// prefix, if any, exactly as if this element had never redeclared it.
	// A URI actually used by el's own (post-alias) name or one of its
	// attribute names is never dropped — it is structurally required to
	// serialize that name at all (result-document-0217/0401: an excluded
	// prefix's URI, used as this very element's unprefixed default
	// namespace, must still appear).
	usedURIs := map[string]bool{name.Space: true}
	// neededPrefix pairs each used URI with the SPECIFIC prefix that el's own
	// name (or an attribute name) actually spells it with — not just any
	// prefix bound to that URI. Two different excluded prefixes can be bound
	// to the same URI (output-0138: "my" and "one" both -> ns.example.com);
	// only the one this particular element's name is written with may survive
	// the exclusion below, or a sibling element using the OTHER prefix for
	// the same URI would wrongly resurrect both bindings on every element.
	neededPrefix := map[string]string{name.Space: name.Prefix}
	for _, a := range el.Attrs {
		if a.Space() == NS || a.Space() == "" {
			continue
		}
		aSpace := a.Space()
		aPrefix := a.Prefix()
		if alias, ok := nsAlias[aSpace]; ok {
			aSpace = alias.Space
			aPrefix = alias.Prefix
		}
		usedURIs[aSpace] = true
		if _, ok := neededPrefix[aSpace]; !ok {
			neededPrefix[aSpace] = aPrefix
		}
	}
	// XSLT §11.1: the namespace nodes copied from a literal result element
	// NEVER include one whose string value is the XSLT namespace URI — under
	// ANY prefix, and whether declared on this element itself or inherited
	// (ambientResultNamespaces already skips the inherited ones). A stylesheet
	// that deliberately generates XSLT output does so through
	// xsl:namespace-alias, which rewrites the element's own name into that
	// namespace; that use is kept (next-match-021/023/025/026/039).
	if !usedURIs[NS] && len(nsNodes) > 0 {
		kept := nsNodes[:0:0]
		for _, ns := range nsNodes {
			if ns.Value != NS {
				kept = append(kept, ns)
			}
		}
		nsNodes = kept
	}
	if len(excl) > 0 && len(nsNodes) > 0 {
		kept := nsNodes[:0:0]
		for _, ns := range nsNodes {
			// (Of the prefixes of an excluded namespace that a name here
			// needs, only the one it is written with: namespace-2503.)
			if !excl[ns.Value] || usedURIs[ns.Value] && neededPrefix[ns.Value] == ns.Local() {
				kept = append(kept, ns)
			}
		}
		nsNodes = kept
	}
	binds := c.lreScratch[:0]
	for _, ns := range nsNodes {
		// (An undeclaration is no namespace node: the element inherits what
		// its parent has, spec bug 5857, namespace-2616.)
		if ns.Value != "" {
			binds = append(binds, nsBinding{ns.Local(), ns.Value})
		}
	}
	binds = c.ambientResultNamespaces(binds, el, nsNodes, nsAlias, usedURIs, neededPrefix, excl)
	c.lreScratch = binds
	// Most elements of a stylesheet have the same: one list for them.
	if l := &c.lreBinds; l[0] == nil || !slices.Equal(binds, l[0].binds) {
		l[0], l[1] = l[1], l[0]
		if l[0] == nil || !slices.Equal(binds, l[0].binds) {
			l[0] = &scopeNS{binds: slices.Clone(binds)}
		}
	}
	return c.lreBinds[0]
}

// lreScope says which namespaces a literal result element without declarations of
// its own and without attributes in a namespace gets, where there are no aliases:
// it depends on the element whose scope it is in, on its name's namespace and
// prefix and on where namespaces are excluded.
type lreScope struct {
	from, by      *xmltree.Node
	space, prefix string
	ns            *scopeNS
}

func (c *compiler) compileLiteralElement(el *xmltree.Node) (instruction, error) {
	name := el.QName()
	nsAlias := c.aliasesFor(el)
	nsNodes := el.NSDecls()
	if alias, ok := nsAlias[name.Space]; ok {
		name = xmltree.Name{Local: name.Local, Space: alias.Space, Prefix: alias.Prefix}
	}
	if len(nsAlias) > 0 && len(nsNodes) > 0 {
		// Drop namespace nodes for aliased stylesheet URIs (the result
		// namespace is declared via the rewritten names instead).
		kept := nsNodes[:0:0]
		for _, ns := range nsNodes {
			if _, aliased := nsAlias[ns.Value]; !aliased {
				kept = append(kept, ns)
			}
		}
		nsNodes = kept
	}
	excl, by := c.excludedResultURIs(el)
	var key lreScope
	if len(nsAlias) == 0 && len(nsNodes) == 0 && by != el &&
		!slices.ContainsFunc(el.Attrs, func(a *xmltree.Node) bool { s := a.Space(); return s != "" && s != NS }) {
		key = lreScope{from: el.Parent, by: by, space: name.Space, prefix: name.Prefix}
		for key.from != nil && len(key.from.NSDecls()) == 0 && !key.from.NSBarrier() {
			key.from = key.from.Parent
		}
	}
	ns := (*scopeNS)(nil)
	if key.from != nil {
		if key.ns = c.lreLast[0].ns; key == c.lreLast[0] {
			ns = key.ns
		} else if key.ns = c.lreLast[1].ns; key == c.lreLast[1] {
			ns = key.ns
			c.lreLast[0], c.lreLast[1] = c.lreLast[1], c.lreLast[0]
		}
	}
	if ns == nil {
		ns = c.literalNamespaces(el, name, nsNodes, nsAlias, excl)
		if key.from != nil {
			key.ns = ns
			c.lreLast[0], c.lreLast[1] = key, c.lreLast[0]
		}
	}
	leVal, err := compileValidation(el, vkElement)
	if err != nil {
		return nil, err
	}
	le := c.mem.elements.New()
	le.name, le.ns, le.useSets, le.el, le.val = name, ns, attrSetNames(el), el, leVal
	if v, ok := el.Attr(NS, "inherit-namespaces"); ok && !xsltBool(v) {
		le.noInheritNS = true
	}
	le.shareNS = len(le.ns.binds) > 0 && !le.noInheritNS && len(le.useSets) == 0 &&
		// (a default namespace that is not that of the unprefixed name does
		// not get into the output: Node.foreignDefault)
		(name.Prefix != "" || !slices.ContainsFunc(le.ns.binds, func(b nsBinding) bool { return b.pfx == "" && b.uri != name.Space }))
	for _, a := range el.Attrs {
		// Skip attributes in the XSLT namespace on literal result elements.
		if a.Space() == NS {
			continue
		}
		av, err := c.parseAVTFor(el, a.Value)
		if err != nil {
			return nil, errAt(el, "bad attribute value template %q: %v", a.Value, err)
		}
		aname := a.QName()
		if alias, ok := nsAlias[aname.Space]; ok && aname.Space != "" {
			aname = xmltree.Name{Local: aname.Local, Space: alias.Space, Prefix: alias.Prefix}
		}
		le.attrs = append(le.attrs, litAttr{name: aname, value: av})
	}
	body, err := c.compileSequence(el.Children)
	if err != nil {
		return nil, err
	}
	le.body = body
	return le, nil
}

// isValidLangLiteral reports whether s is a valid xsl:sort/@lang value: the
// xs:language lexical space (an xml:lang-shaped tag), reusing the engine's
// own xs:language cast rather than duplicating its lexical-space regex.
func isValidLangLiteral(s string) bool {
	_, err := xpath.CastTo(s, xpath.XSlanguage)
	return err == nil
}

// isValidStableLiteral reports whether s is a valid literal value for
// xsl:sort/@stable: an xs:boolean lexical form (whitespace-collapsed) or the
// XSLT-specific "yes"/"no" spelling.
func isValidStableLiteral(s string) bool {
	switch xmltree.TrimSpace(s) {
	case "true", "false", "1", "0", "yes", "no":
		return true
	}
	return false
}

func (c *compiler) compileSortsAndParams(el *xmltree.Node) ([]sortKey, []*VarDef, error) {
	var sorts []sortKey
	var params []*VarDef
	for _, ch := range el.Children {
		if ch.Kind != xmltree.KindElement {
			continue
		}
		if ch.Space() != NS {
			continue
		}
		switch ch.Local() {
		case "sort":
			sk := sortKey{el: ch}
			if v, ok := ch.AttrLocal("select"); ok {
				p, err := c.parseXPathFor(ch, v)
				if err != nil {
					return nil, nil, errAt(ch, "bad sort select %q: %v", v, err)
				}
				sk.sel = p
			} else {
				// XSLT 2.0+: with no @select, the sort key for each item is
				// computed by evaluating the xsl:sort element's own sequence-
				// constructor content (sort-004/051: the key can call a
				// function, or dispatch through xsl:apply-templates, rather
				// than being a plain XPath expression).
				body, err := c.compileSequence(childNodesForBody(ch))
				if err != nil {
					return nil, nil, err
				}
				sk.body = body
			}
			// data-type/order are attribute value templates (sort-041/042: a
			// stylesheet may compute data-type from a variable), so they are
			// resolved at sort time (transform.go resolveSortAttrs), not here.
			if v, ok := ch.AttrLocal("data-type"); ok {
				a, err := c.parseAVTFor(ch, v)
				if err != nil {
					return nil, nil, errAt(ch, "bad data-type %q: %v", v, err)
				}
				sk.dataType = a
			}
			if v, ok := ch.AttrLocal("order"); ok {
				a, err := c.parseAVTFor(ch, v)
				if err != nil {
					return nil, nil, errAt(ch, "bad order %q: %v", v, err)
				}
				sk.order = a
			}
			if v, ok := ch.AttrLocal("case-order"); ok {
				a, err := c.parseAVTFor(ch, v)
				if err != nil {
					return nil, nil, errAt(ch, "bad case-order %q: %v", v, err)
				}
				sk.caseOrder = a
			}
			if v, ok := ch.AttrLocal("collation"); ok {
				a, err := c.parseAVTFor(ch, v)
				if err != nil {
					return nil, nil, errAt(ch, "bad collation %q: %v", v, err)
				}
				sk.collation = a
			}
			if v, ok := ch.AttrLocal("lang"); ok {
				a, err := c.parseAVTFor(ch, v)
				if err != nil {
					return nil, nil, errAt(ch, "bad lang %q: %v", v, err)
				}
				// A literal (non-AVT) value must be a valid xml:lang-shaped
				// language code (XTSE0020, sort-028); a computed AVT value is
				// checked at sort time instead (XTDE0030, sort-029).
				if lit, isLit := a.isConstant(); isLit && lit != "" && !isValidLangLiteral(lit) {
					return nil, nil, errAt(ch, "err:XTSE0020: invalid value %q for xsl:sort/@lang", v)
				}
				sk.lang = a
			}
			if v, ok := ch.AttrLocal("stable"); ok {
				// XTSE1017: stable is only meaningful (and only allowed) on
				// the first of a group of sibling xsl:sort elements.
				if len(sorts) > 0 {
					return nil, nil, errAt(ch, "err:XTSE1017: stable is only allowed on the first xsl:sort")
				}
				a, err := c.parseAVTFor(ch, v)
				if err != nil {
					return nil, nil, errAt(ch, "bad stable %q: %v", v, err)
				}
				// A literal (non-AVT) value must be a valid xs:boolean lexical
				// form or the XSLT yes-or-no form (XTSE0020); a computed AVT
				// value is left for the (unimplemented) runtime check.
				if lit, isLit := a.isConstant(); isLit && !isValidStableLiteral(lit) {
					return nil, nil, errAt(ch, "err:XTSE0020: invalid value %q for xsl:sort/@stable", v)
				}
			}
			sorts = append(sorts, sk)
		case "with-param":
			vd, err := c.compileVarDef(ch, false)
			if err != nil {
				return nil, nil, err
			}
			params = append(params, vd)
		}
	}
	return sorts, params, nil
}

// --- small helpers ----------------------------------------------------------

func elementChildren(n *xmltree.Node) []*xmltree.Node {
	var out []*xmltree.Node
	for _, c := range n.Children {
		if c.Kind == xmltree.KindElement {
			out = append(out, c)
		}
	}
	return out
}

// childNodesForBody returns body children (text + elements) excluding leading
// xsl:param and xsl:sort/with-param housekeeping children.
func childNodesForBody(el *xmltree.Node) []*xmltree.Node {
	return childrenExcept(el, func(c *xmltree.Node) bool {
		switch c.Local() {
		case "param", "sort", "with-param":
			return true
		}
		return false
	})
}

func nonSortChildren(el *xmltree.Node) []*xmltree.Node {
	return childrenExcept(el, func(c *xmltree.Node) bool { return c.Local() == "sort" })
}

// childrenExcept is el's children without the xsl: elements skip reports.
// Most bodies have none to drop, and then the result is el's own list,
// capped at its length so an append by the caller can never write into the
// tree — every caller only reads it.
func childrenExcept(el *xmltree.Node, skip func(*xmltree.Node) bool) []*xmltree.Node {
	kids := el.Children
	for i, c := range kids {
		if c.Kind == xmltree.KindElement && c.Space() == NS && skip(c) {
			out := make([]*xmltree.Node, i, len(kids)-1)
			copy(out, kids[:i])
			for _, c := range kids[i+1:] {
				if c.Kind == xmltree.KindElement && c.Space() == NS && skip(c) {
					continue
				}
				out = append(out, c)
			}
			return out
		}
	}
	return kids[:len(kids):len(kids)]
}

func (c *compiler) requireExpr(el *xmltree.Node, attr string) (*xpath.Parsed, error) {
	v, ok := el.AttrLocal(attr)
	if !ok {
		return nil, errAt(el, "err:XTSE0010: xsl:%s requires a %s attribute", el.Local(), attr)
	}
	// Resolves any schema component name against the components the
	// stylesheet imported and el's own namespace bindings; identical to
	// xpath.Parse when none were (decl_import_schema.go).
	p, err := c.parseXPathFor(el, v)
	if err != nil {
		return nil, errAt(el, "bad %s %q: %v", attr, v, err)
	}
	return p, nil
}

func (c *compiler) requireAVT(el *xmltree.Node, attr string) (*avt, error) {
	v, ok := el.AttrLocal(attr)
	if !ok {
		return nil, errAt(el, "err:XTSE0010: xsl:%s requires a %s attribute", el.Local(), attr)
	}
	return c.parseAVTFor(el, v)
}

// resolveElementName resolves a QName in an "element name list" xsl:output
// attribute (cdata-section-elements, suppress-indentation): unlike
// resolveQName, an unprefixed name here takes the ambient default namespace
// (output-0138: cdata-section-elements="h1 ..." must match a literal <h1>
// that inherits xmlns="http://www.w3.org/1999/xhtml" from an ancestor) —
// these name QNames just like element/attribute names in the source, not
// like the no-namespace-by-default names used elsewhere (e.g. use-character-maps).
func resolveElementName(el *xmltree.Node, q string) xmltree.Name {
	if uri, local, ok := bracedEQName(q); ok {
		return xmltree.Name{Local: local, Space: uri}
	}
	prefix, local := "", q
	if i := strings.IndexByte(q, ':'); i >= 0 {
		prefix, local = q[:i], q[i+1:]
	}
	uri, _ := el.LookupPrefix(prefix) // prefix=="" resolves the default namespace
	return xmltree.Name{Local: local, Space: uri, Prefix: prefix}
}

// resolveQName builds an expanded name from a lexical QName using the
// in-scope namespaces of el. A braced EQName Q{uri}local carries its namespace
// explicitly (variable-0119: name="Q{v}var" binds under {v}var).
func resolveQName(el *xmltree.Node, q string) xmltree.Name {
	// A QName/EQName-typed attribute is whitespace-normalized before it is
	// interpreted (XSLT 3.0 §3.2), so name=" Q{}temp " names the same
	// component as name="temp" (call-template-0109).
	q = xmltree.TrimSpace(q)
	if uri, local, ok := bracedEQName(q); ok {
		return xmltree.Name{Local: local, Space: uri}
	}
	prefix, local := "", q
	if i := strings.IndexByte(q, ':'); i >= 0 {
		prefix, local = q[:i], q[i+1:]
	}
	uri := ""
	if prefix != "" {
		uri, _ = el.LookupPrefix(prefix)
	}
	return xmltree.Name{Local: local, Space: uri, Prefix: prefix}
}

// bracedEQName parses a Q{uri}local EQName (URI whitespace collapsed), matching
// the XPath lexer's handling.
func bracedEQName(s string) (uri, local string, ok bool) {
	if !strings.HasPrefix(s, "Q{") {
		return "", "", false
	}
	end := strings.IndexByte(s, '}')
	if end < 0 {
		return "", "", false
	}
	return strings.Join(xmltree.Fields(s[2:end]), " "), s[end+1:], true
}

// funcKey is the sheet.functions map key: xsl:function permits several
// declarations of the same name at DIFFERENT arities (function-1002), each an
// independent overload, so the name alone is not a unique key.
func funcKey(uri, local string, arity int) string {
	// One concatenation, one allocation: this runs on every call of a
	// stylesheet function.
	if uri == "" {
		return local + "#" + strconv.Itoa(arity)
	}
	return "{" + uri + "}" + local + "#" + strconv.Itoa(arity)
}

func clarkName(n xmltree.Name) string { return clark(n.Space, n.Local) }

// noInheritNamespaces reports whether an xsl:copy / xsl:element carries
// inherit-namespaces="no" — its constructed element children must not inherit
// its namespace declarations (see xmltree.Node.NSBarrier).
func noInheritNamespaces(el *xmltree.Node) bool {
	v, ok := el.AttrLocal("inherit-namespaces")
	return ok && !xsltBool(v)
}

// pruneCopiedNamespaces implements copy-namespaces="no": a copied element
// keeps only the namespace bindings its own name — or one of its attribute
// names — actually requires; every other declaration it carried is dropped
// (copy-0614/0615/0622/0623: an unused "s" prefix must not survive the copy).
func pruneCopiedNamespaces(n *xmltree.Node) {
	ownScopes(n)
	pruneScopes(n)
}

func pruneScopes(n *xmltree.Node) {
	pruneOwnNamespaces(n)
	for _, c := range n.Children {
		if c.Kind != xmltree.KindElement {
			continue
		}
		// What n has for its names alone is not in scope for its children:
		// each element of the copy gets what its own names need (§11.9.2,
		// §5.7.3), and what the copy is put into gives to all of them.
		if n.NameRef != nil && hides(n, c) { // a document has no names
			for _, name := range elementNames(n) {
				if name.Space != "" && name.Prefix != "xml" && !declares(n, name) {
					n.AddNS(xmltree.NewFixupNS(n, name.Prefix, name.Space))
				}
			}
			c.SetNSBarrier(true)
		}
		pruneScopes(c)
	}
}

// elementNames yields the name of the element n and those of its attributes.
func elementNames(n *xmltree.Node) iter.Seq2[int, *xmltree.Name] {
	return func(yield func(int, *xmltree.Name) bool) {
		if !yield(0, n.NameRef) {
			return
		}
		for i, a := range n.Attrs {
			if !yield(i+1, a.NameRef) {
				return
			}
		}
	}
}

// declares reports whether n itself has the declaration for name.
func declares(n *xmltree.Node, name *xmltree.Name) bool {
	for _, ns := range n.NSDecls() {
		if ns.Local() == name.Prefix {
			return ns.Value == name.Space
		}
	}
	return false
}

// hides reports whether the names of n use a prefix that those of its child c do
// not use and that c would have from n.
func hides(n, c *xmltree.Node) bool {
next:
	for _, name := range elementNames(n) {
		if name.Space == "" || name.Prefix == "xml" || name.Prefix == "" && c.Space() == "" {
			continue
		}
		for _, own := range elementNames(c) {
			if own.Prefix == name.Prefix && own.Space != "" {
				continue next
			}
		}
		return true
	}
	return false
}

// ownScopes makes the elements of a copy that get their namespaces from one
// above them declare them, before that one's declarations are pruned.
func ownScopes(n *xmltree.Node) {
	for _, c := range n.Children {
		ownScopes(c)
	}
	if n.NSAbove() {
		n.OwnScope(n)
	}
}

// pruneOwnNamespaces is pruneCopiedNamespaces for n alone: it keeps the
// declarations with the prefix and the namespace of one of n's names, and adds
// those that n no longer inherits.
func pruneOwnNamespaces(n *xmltree.Node) {
	if n.Kind != xmltree.KindElement {
		return
	}
	if len(n.NSDecls()) > 0 {
		var kept []*xmltree.Node
		for _, ns := range n.OwnNSDecls() {
			needed := n.Space() == ns.Value && n.Prefix() == ns.Local()
			for _, a := range n.Attrs {
				needed = needed || a.Space() == ns.Value && a.Prefix() == ns.Local()
			}
			if needed {
				kept = append(kept, ns)
			}
		}
		n.SetNSDecls(kept)
	}
	if n.Space() != "" {
		bindName(n, n.NameRef)
	}
	for _, a := range n.Attrs {
		if a.Space() != "" {
			bindName(n, a.NameRef)
		}
	}
}

// markNSBarrier applies inherit-namespaces="no" to everything an instruction's
// body appended to el after mark: each new ELEMENT child becomes a namespace-
// inheritance barrier.
func markNSBarrier(el *xmltree.Node, mark int) {
	for _, c := range el.Children[mark:] {
		if c.Kind == xmltree.KindElement {
			c.SetNSBarrier(true)
			bindNames(c) // what it no longer inherits
		}
	}
}

// sortInstrUnused keeps the sort import referenced (sorting is in transform.go).
var _ = sort.Strings

// isXMLSpaceOnly reports whether s consists solely of XML whitespace (space,
// tab, LF, CR) — the ONLY four characters XSLT's stylesheet whitespace
// stripping may remove (xmltree.TrimSpace's): Go's
// unicode.IsSpace also covers U+0085 NEL and U+00A0 NBSP, which are ordinary
// characters to XML and must survive into the result (xml-version-023's
// <nel>&#x85;</nel>).
func isXMLSpaceOnly(s string) bool {
	// A table look per byte: it runs over every text node of a stylesheet,
	// and the four-way comparison cost more than the look.
	for i := 0; i < len(s); i++ {
		if !xmlSpaceByte[s[i]] {
			return false
		}
	}
	return true
}

// xmlSpaceByte marks the four XML white space bytes.
var xmlSpaceByte = [256]bool{' ': true, '\t': true, '\n': true, '\r': true}

// checkGlobalSelfReference reports XPST0008 when a global variable/parameter's
// own @select refers to the variable being declared: a global variable is OUT
// OF SCOPE within its own declaration (XSLT 3.0 §9.5), so such a reference is
// STATICALLY unbound — not a circularity (XTDE0640), which is why it must be
// caught here rather than at evaluation time. The two differ observably when
// the reference sits inside an inline function that is only invoked later, by
// which point the variable IS bound and nothing would ever complain
// (variable-0118, higher-order-functions-070: a recursive gcd written as
// "function($x,$y){ ... $gcd($y, $x mod $y) }").
//
// The comparison is by the name's LEXICAL spelling, and a reference shadowed by
// an enclosing for/let/some/every binding or inline-function parameter does not
// count — so the check under-reports rather than ever rejecting a valid
// stylesheet.
func checkGlobalSelfReference(vd *VarDef, el *xmltree.Node) error {
	if vd == nil || vd.sel == nil {
		return nil
	}
	name, _ := el.AttrLocal("name")
	name = xmltree.TrimSpace(name)
	prefix, local := "", name
	if i := strings.IndexByte(name, ':'); i > 0 {
		prefix, local = name[:i], name[i+1:]
	}
	if local == "" {
		return nil
	}
	if vd.sel.UsesVariable(prefix, local) {
		return errAt(el, "err:XPST0008: $%s is out of scope within its own declaration", name)
	}
	return nil
}

// mergeTextAcrossComments applies the part of stylesheet-tree preparation that
// makes a comment or processing instruction INVISIBLE to the constructor it
// sits in: such a node contributes nothing, and the text nodes it separated are
// then adjacent and form a single text node.
//
// This matters because a text value template may legally be split by one:
// <out expand-text="yes">The Lord of the {str<!--n-->ing($p)} Rings</out> is
// one TVT, and compiling the two text nodes separately fails on an unbalanced
// '{' (cvt-043/044/050). Merging also runs BEFORE the whitespace-only strip in
// compileSequence, so a run whose FIRST piece is whitespace is no longer
// discarded (whitespace-012/013).
//
// The stylesheet tree itself is deliberately NOT mutated: it is reachable via
// doc(”)/document(”), where the comments must still be there.
func mergeTextAcrossComments(nodes []*xmltree.Node) []*xmltree.Node {
	need := false
	for i, n := range nodes {
		if i > 0 && n.Kind == xmltree.KindText &&
			(nodes[i-1].Kind == xmltree.KindComment || nodes[i-1].Kind == xmltree.KindPI) {
			need = true
			break
		}
	}
	if !need {
		return nodes
	}
	out := make([]*xmltree.Node, 0, len(nodes))
	var lastText *xmltree.Node // the merged node currently at the tail of out
	var lastSrc *xmltree.Node  // the ORIGINAL node it was last extended from
	at := 0                    // see onlyCommentsBetween
	for _, n := range nodes {
		if n.Kind == xmltree.KindComment || n.Kind == xmltree.KindPI {
			continue // invisible: skipped without breaking an adjacent text run
		}
		if n.Kind == xmltree.KindText && lastText != nil && onlyCommentsBetween(lastSrc, n, &at) {
			if lastText == lastSrc { // of the stylesheet's own tree
				merged := xmltree.NewText(lastText.Value)
				merged.Parent = lastText.Parent
				merged.Line, merged.Col = lastText.Line, lastText.Col
				out[len(out)-1] = merged
				lastText = merged
			}
			lastText.AppendText(n.Value)
			lastSrc = n
			continue
		}
		out = append(out, n)
		if n.Kind == xmltree.KindText {
			lastText, lastSrc = n, n
		} else {
			lastText, lastSrc = nil, nil
		}
	}
	return out
}

// onlyCommentsBetween reports whether a and b are siblings with nothing but
// comments and processing instructions between them. Without this check a text
// node could be merged across a sibling the CALLER filtered out for its own
// reasons — childNodesForBody drops xsl:param, so two text nodes separated by
// one must stay separate. a is not among the first *at siblings, and *at is moved
// to its place: the caller goes through the siblings once.
func onlyCommentsBetween(a, b *xmltree.Node, at *int) bool {
	if a == nil || b == nil || a.Parent == nil || a.Parent != b.Parent {
		return false
	}
	sibs := a.Parent.Children
	for *at < len(sibs) && sibs[*at] != a {
		*at++
	}
	for i := *at + 1; i < len(sibs); i++ {
		if sibs[i] == b {
			return true
		}
		if k := sibs[i].Kind; k != xmltree.KindComment && k != xmltree.KindPI {
			return false
		}
	}
	return false
}

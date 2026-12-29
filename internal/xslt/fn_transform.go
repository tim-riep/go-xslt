package xslt

import (
	"fmt"
	"github.com/tim-riep/go-xslt/internal/fileuri"
	"github.com/tim-riep/go-xslt/internal/fsaccess"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// This file implements fn:transform($options as map(*)) as map(*) — F&O 3.1
// §16.3.2 (https://www.w3.org/TR/xpath-functions-31/#func-transform): "run a
// SECOND transformation from within a stylesheet (or from a static/bare XPath
// expression) and get its results back as a map."
//
// The returned map holds the principal result under the key "output" (unless
// base-output-uri names it otherwise) plus one entry per xsl:result-document
// secondary output, keyed by that document's absolute URI.
//
// Every option of the Recommendation's table is known (xfOptionTypes). Those that
// have no effect are vendor-options, cache and enable-trace. package-name needs
// the packages of a calling stylesheet, which a bare call does not have.
//
// All private helpers in this file are prefixed with "xf".

func init() {
	xsltExtraArity["transform"] = [2]int{1, 1}
	xsltFuncs["transform"] = func(eng *engine, args []xpath.Object, env *evalEnv) (xpath.Object, bool, error) {
		opts, err := xfOptsArg(args)
		if err != nil {
			return nil, true, err
		}
		var el *xmltree.Node
		if env != nil {
			el = env.el
		}
		host := xfHost{
			baseURI:  xpath.NodeBaseURI(el, ""),
			baseDir:  eng.baseDir,
			resolver: eng.resolver,
			packages: eng.sheet.packages,
			files:    eng.sheet.files,
			feat:     &eng.sheet.feat,
			budget:   eng.budget,
			depth:    eng.depth,
			nested:   &eng.sheet.nested,
		}
		if fr, ok := eng.resolver.(*fileResolver); ok {
			host.files = fr.files
		}
		v, err := xfRun(opts, host)
		return v, true, err
	}
	// The bare/standalone entry point (no enclosing stylesheet — e.g. the
	// W3C QT3/FOTS conformance harness evaluates fn:transform directly as a
	// plain XPath expression): internal/xpath's own coreFuncs dispatch tries
	// ctx.Funcs first (reaching the fuller registration above, with package
	// access) and falls back to this hook only when there is no ctx.Funcs at
	// all — see internal/xpath/fn_transform.go.
	xpath.TransformFunc = func(ctx *xpath.Context, opts *xpath.Map) (xpath.Object, error) {
		host := xfHost{baseURI: ctx.StaticBase(), resolver: ctx.Resolver}
		if hint, ok := ctx.Resolver.(xfBaseDirHint); ok {
			host.baseDir = hint.TransformBaseDir()
		}
		return xfRun(opts, host)
	}
}

// xfBaseDirHint is an OPTIONAL capability a host's xpath.ResourceResolver may
// implement (checked via a type assertion, exactly as xpath.CollectionResolver
// already extends xpath.ResourceResolver) to supply a real filesystem
// directory fn:transform can resolve a relative stylesheet-location/
// stylesheet-base-uri against when the calling expression's own static base
// URI is absent or not locally meaningful. This engine's own production
// resolver never needs it (its caller already has a real baseDir at hand —
// see the xsltFuncs registration above); only a bare host without an
// enclosing stylesheet, such as the QT3 conformance harness, does.
type xfBaseDirHint interface{ TransformBaseDir() string }

// xfHost carries everything fn:transform needs from its caller: the static
// base URI of the call site, a resolver for URIs (the SAME xpath.
// ResourceResolver fn:doc/fn:unparsed-text already use — no second resolver
// mechanism), a filesystem directory fallback, and — only for an in-
// stylesheet call — the calling stylesheet's own package registry.
type xfHost struct {
	baseURI  string
	baseDir  string
	resolver xpath.ResourceResolver
	packages []PackageSource
	// files checks the local files the nested transformation reads; it is
	// the caller's guard, so fn:transform cannot widen what a run may read.
	files *fsaccess.Guard
	// feat are the caller's optional capabilities; nil means the defaults.
	feat *Features
	// budget and depth are the caller's limits, steps spent and nesting
	// depth: a nested transformation spends from the same budget, so it
	// cannot multiply what one request may execute.
	budget *budget
	depth  int
	// nested keeps the stylesheets compiled by earlier calls, nil for none.
	nested *nestedSheets
}

// xfOptsArg validates the single map(*) argument shape shared by both call
// paths (the in-stylesheet xsltFuncs registration takes args directly; the
// standalone path is already validated once in internal/xpath's fnTransform,
// but the in-stylesheet path bypasses that, so it is repeated here).
func xfOptsArg(args []xpath.Object) (*xpath.Map, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("err:XPTY0004: transform() expects a single map")
	}
	items := xpath.Items(args[0])
	if len(items) != 1 {
		return nil, fmt.Errorf("err:XPTY0004: transform() expects a single map")
	}
	opts, ok := items[0].(*xpath.Map)
	if !ok {
		return nil, fmt.Errorf("err:XPTY0004: transform() expects a map")
	}
	return opts, nil
}

// xfRun is the shared implementation, usable both at run time (from within a
// compiled stylesheet, or from a static expression — a static variable may
// call fn:transform to decide what the enclosing stylesheet should contain,
// transform-004) and from a bare/standalone XPath expression.
func xfRun(opts *xpath.Map, host xfHost) (xpath.Object, error) {
	opts, err := xfOptions(opts)
	if err != nil {
		return nil, err
	}
	nStyle, pkg := 0, false
	for _, k := range [...]string{"stylesheet-location", "stylesheet-node", "stylesheet-text",
		"package-name", "package-location", "package-node", "package-text"} {
		if xfHas(opts, k) {
			nStyle++
			pkg = strings.HasPrefix(k, "package")
		}
	}
	if nStyle > 1 {
		return nil, fmt.Errorf("err:FOXT0002: transform(): the stylesheet/package options are mutually exclusive")
	}
	if xfHas(opts, "initial-template") && xfHas(opts, "initial-mode") {
		return nil, fmt.Errorf("err:FOXT0002: transform(): initial-template and initial-mode are mutually exclusive")
	}
	if xfHas(opts, "source-node") && xfHas(opts, "initial-match-selection") {
		return nil, fmt.Errorf("err:FOXT0002: transform(): source-node and initial-match-selection are mutually exclusive")
	}
	if xfHas(opts, "xslt-version") && xpath.ToNumber(opts.Get(xpath.NewString("xslt-version"))) > 3 {
		return nil, fmt.Errorf("err:FOXT0001: transform(): this is an XSLT 3.0 processor, version %s was asked for", xfString(opts, "xslt-version"))
	}
	if xfHas(opts, "delivery-format") {
		switch xfString(opts, "delivery-format") {
		case "document", "serialized", "raw":
		default:
			return nil, fmt.Errorf("err:FOXT0002: transform(): invalid delivery-format %q", xfString(opts, "delivery-format"))
		}
	}
	if err := xfCheckRequestedProperties(opts, host.feat); err != nil {
		return nil, err
	}

	// --- locate and compile the stylesheet -----------------------------------
	var src, selfPath string
	// A package comes from a location, a node or a text like a stylesheet.
	form := "stylesheet"
	if pkg {
		form = "package"
	}
	switch {
	case xfHas(opts, "package-name"):
		// Package-based invocation: resolve the named package (and optional
		// package-version range) against the SAME host-supplied registry the
		// calling stylesheet was compiled with (transform-005/006/007). Not
		// reachable outside a stylesheet: a bare call has no registry.
		name := xfString(opts, "package-name")
		ver := "*"
		if xfHas(opts, "package-version") {
			ver = xfString(opts, "package-version")
		}
		srcPkg, err := resolvePackageIn(host.packages, name, ver)
		if err != nil {
			return nil, fmt.Errorf("err:FOXT0002: transform(): cannot locate package %q: %v", name, err)
		}
		b, rerr := os.ReadFile(srcPkg.Path)
		if rerr != nil {
			return nil, fmt.Errorf("err:FOXT0002: transform(): cannot retrieve package %q", name)
		}
		src, selfPath = string(b), srcPkg.Path
	case xfHas(opts, form+"-location"):
		loc := xfString(opts, form+"-location")
		uri := xpath.ResolveAgainstBase(host.baseURI, loc)
		text, ok := xfFetchText(uri, host)
		if !ok {
			return nil, fmt.Errorf("err:FOXT0002: transform(): cannot retrieve %s %q", form, loc)
		}
		src, selfPath = text, xfFinalizeSelfPath(uri, host)
	case xfHas(opts, form+"-text"):
		src = xfString(opts, form+"-text")
		// No inherent base at all for bare stylesheet text: only an explicit
		// stylesheet-base-uri gives it one (fn-transform-18/22); with
		// neither, selfPath stays "" — genuinely unresolved, so a relative
		// xsl:include inside it fails naturally (fn-transform-err-9) instead
		// of guessing a host directory it was never told about.
		if xfHas(opts, "stylesheet-base-uri") {
			selfPath = xfFinalizeSelfPath(xpath.ResolveAgainstBase(host.baseURI, xfString(opts, "stylesheet-base-uri")), host)
		}
	case xfHas(opts, form+"-node"):
		nodes, _ := xpath.ToNodeSet(opts.Get(xpath.NewString(form + "-node")))
		if len(nodes) != 1 || nodes[0].Kind != xmltree.KindDocument && nodes[0].Kind != xmltree.KindElement {
			return nil, fmt.Errorf("err:FOXT0002: transform(): %s-node is neither a document nor an element node", form)
		}
		src = xmltree.Serialize(nodes[0], xmltree.SerializeOptions{Method: "xml", OmitXMLDeclaration: true})
		// The node's OWN base URI is the default for stylesheet-base-uri
		// (F&O 3.1's stylesheet-node row); an explicit stylesheet-base-uri
		// option is honored only when the node has none of its own — "it is
		// implementation-defined whether this parameter has any effect"
		// otherwise, and preferring a node's real, already-known location is
		// the more precise choice (fn-transform-19/41 accept either answer).
		switch nodeBase := xpath.NodeBaseURI(nodes[0], ""); {
		case nodeBase != "":
			selfPath = xfFinalizeSelfPath(nodeBase, host)
		case xfHas(opts, "stylesheet-base-uri"):
			selfPath = xfFinalizeSelfPath(xpath.ResolveAgainstBase(host.baseURI, xfString(opts, "stylesheet-base-uri")), host)
		}
	default:
		return nil, fmt.Errorf("err:FOXT0002: transform(): no stylesheet supplied")
	}

	statics := map[string]string{}
	if m, ok := xfMap(opts, "static-params"); ok {
		for _, k := range m.Keys() {
			lit, err := xfLiteralOf(m.Get(k))
			if err != nil {
				return nil, err
			}
			name := xfQNameKey(k)
			if !strings.HasPrefix(name, "{") {
				name = "{}" + name // exactly that parameter (hostParam)
			}
			statics[name] = lit
		}
	}
	ss, err := host.compile(src, selfPath, statics, !xfHas(opts, "cache") || xpath.ToBool(opts.Get(xpath.NewString("cache"))))
	if err != nil {
		return nil, inNested(err, selfPath)
	}

	// --- build the entry point -----------------------------------------------
	e := Entry{RequirePublicEntry: pkg}
	// A nested transformation runs under its caller's network policy, and
	// shares its caller's fetched resources (one execution scope).
	if fr, ok := host.resolver.(*fileResolver); ok {
		e.Fetcher = fr.net
	}
	e.Files = host.files
	e.budget, e.startDepth = host.budget, host.depth
	runDir := filepath.Dir(selfPath)
	if runDir == "." || runDir == "" || fileuri.IsRemote(selfPath) {
		runDir = host.baseDir
	}
	// The first of these that applies says how the stylesheet is invoked.
	switch {
	case xfHas(opts, "initial-function"):
		e.Function = xfFirstKey(opts, "initial-function")
		if arr, ok := xfArray(opts, "function-params"); ok {
			e.funcValues = append(e.funcValues, arr.Members()...)
		}
	case xfHas(opts, "initial-template"):
		e.Template = xfFirstKey(opts, "initial-template")
	case xfHas(opts, "source-node"), xfHas(opts, "initial-match-selection"):
		if xfHas(opts, "initial-mode") {
			e.Mode = xfFirstKey(opts, "initial-mode")
		}
	default:
		e.Template = clark(NS, "initial-template")
	}
	e.noAssertions = !xfHas(opts, "enable-assertions") || !xpath.ToBool(opts.Get(xpath.NewString("enable-assertions")))
	if m, ok := xfMap(opts, "stylesheet-params"); ok {
		e.paramValues = map[string]xpath.Object{}
		for _, k := range m.Keys() {
			e.paramValues[xfQNameKey(k)] = m.Get(k)
		}
	}
	for _, spec := range [...]struct {
		key    string
		tunnel bool
	}{{"template-params", false}, {"tunnel-params", true}} {
		if m, ok := xfMap(opts, spec.key); ok {
			for _, k := range m.Keys() {
				e.TemplateParams = append(e.TemplateParams, EntryParam{
					Name: xfQNameKey(k), value: m.Get(k), Tunnel: spec.tunnel,
				})
			}
		}
	}
	// The global context item is the root of the tree with the source node,
	// unless it is given; an initial match selection has nothing to do with it.
	if items := xpath.Items(opts.Get(xpath.NewString("source-node"))); len(items) == 1 {
		e.InitialItems = items
		e.GlobalContextItem = rootOfNode(items[0].(*xmltree.Node))
	} else if xfHas(opts, "initial-match-selection") {
		e.InitialItems = append([]xpath.Item{}, xpath.Items(opts.Get(xpath.NewString("initial-match-selection")))...)
	}
	if xfHas(opts, "global-context-item") {
		e.GlobalContextItem = xpath.Items(opts.Get(xpath.NewString("global-context-item")))[0]
	}

	primaryKey := "output"
	if xfHas(opts, "base-output-uri") {
		e.BaseOutputURI = xpath.ResolveAgainstBase(host.baseURI, xfString(opts, "base-output-uri"))
		primaryKey = e.BaseOutputURI
	} else if e.BaseOutputURI = xfURIOf(selfPath); e.BaseOutputURI == "" {
		// The keys of the secondary results are absolute URIs: without a base
		// they are resolved against that of the stylesheet, or of the call.
		e.BaseOutputURI = xfURIOf(host.baseURI)
	}

	format := ""
	if xfHas(opts, "delivery-format") {
		format = xfString(opts, "delivery-format")
	}
	explicitFormat := format != ""
	if !explicitFormat && xfBuildsNoTree(ss.output) {
		format = "raw" // the default of delivery-format under build-tree="no"
	}
	e.rawResult = format == "raw"
	e.unserialized = format != "serialized"
	// The serialization parameters are for the principal result alone.
	if m, ok := xfMap(opts, "serialization-params"); ok && format == "serialized" {
		cfg, err := xfOutput(ss.output, m)
		if err != nil {
			return nil, err
		}
		e.output = &cfg
		e.rawResult = outputIsRaw(cfg)
	}

	res, err := ss.TransformEntry("", e, runDir)
	if err != nil {
		return nil, inNested(err, selfPath)
	}
	// The result documents themselves are still as their instructions left
	// them: what stands side by side in one is one text node (§5.7.1). The
	// content of every element below was finished when the element was.
	xfMergeAdjacentText(res.Root)
	for _, sd := range res.Secondary {
		xfMergeAdjacentText(sd.Root)
	}

	// --- assemble the result map ---------------------------------------------
	var postProcess *xpath.Function
	if xfHas(opts, "post-process") {
		items := xpath.Items(opts.Get(xpath.NewString("post-process")))
		if len(items) == 1 {
			if fn, ok := items[0].(*xpath.Function); ok {
				postProcess = fn
			}
		}
	}
	out := xpath.NewMap()
	// "Empty/absent principal result document" (the W3C catalog's own bug
	// 30209 note, cited on nearly every multi-result-document test case):
	// when a template constructs NOTHING at the top level — every one of its
	// xsl:result-document instructions redirected all the content — there is
	// no principal result at all, and the returned map must have no entry
	// for it (fn-transform-13a/33/37/38/43/44 all assert
	// not(map:contains($result, "output"))). A real raw/typed result
	// (fn-transform-62/84) always leaves something in resultRoot, so this
	// only ever suppresses the genuinely-empty case.
	principalAbsent := len(res.Root.Children) == 0
	if !principalAbsent {
		primary := xfDeliver(res.Root, res.Output, format)
		if postProcess != nil {
			if primary, err = postProcess.Call([]xpath.Object{xpath.NewString(primaryKey), primary}); err != nil {
				return nil, err
			}
		}
		out.Put(xpath.NewString(primaryKey), primary)
	}
	for _, sd := range res.Secondary {
		sdFormat := format
		if !explicitFormat {
			sdFormat = "document"
			if sd.Root.KeepDocItems() {
				sdFormat = "raw"
			}
		}
		v := xfDeliver(sd.Root, sd.Content, sdFormat)
		// The map key is "the URI of the document, as an absolute URI" (F&O
		// 3.1 §16.3.2) — SecondaryDoc.Href is deliberately the RAW,
		// UNRESOLVED xsl:result-document/@href (its own doc comment: "the
		// key the harness and the XTDE1490 duplicate check use"), so it must
		// be resolved here rather than used as-is (fn-transform-13a/33/37/
		// 38/43/44 all key off the resolved absolute form). An already-
		// absolute href resolves to itself regardless of base; a relative
		// one with no usable base is passed through unresolved as the best
		// available answer (matches resolveOutputURI's own fallback).
		key := sd.Href
		if abs, aerr := xpath.ResolveURIRef(sd.Href, e.BaseOutputURI); aerr == nil && abs != "" {
			key = abs
		}
		if postProcess != nil {
			if v, err = postProcess.Call([]xpath.Object{xpath.NewString(key), v}); err != nil {
				return nil, err
			}
		}
		out.Put(xpath.NewString(key), v)
	}
	return out, nil
}

// xfOptionTypes are the options of F&O 3.1 §16.3.2 with their types.
var xfOptionTypes = [...]struct{ name, as string }{
	{"base-output-uri", "xs:string"},
	{"cache", "xs:boolean"},
	{"delivery-format", "xs:string"},
	{"enable-assertions", "xs:boolean"},
	{"enable-messages", "xs:boolean"},
	{"enable-trace", "xs:boolean"},
	{"function-params", "array(*)"},
	{"global-context-item", "item()"},
	{"initial-function", "xs:QName"},
	{"initial-match-selection", "item()*"},
	{"initial-mode", "xs:QName"},
	{"initial-template", "xs:QName"},
	{"package-location", "xs:string"},
	{"package-name", "xs:string"},
	{"package-node", "node()"},
	{"package-text", "xs:string"},
	{"package-version", "xs:string"},
	{"post-process", "function(xs:string, item()*) as item()*"},
	{"requested-properties", "map(*)"},
	{"serialization-params", "map(*)"},
	{"source-node", "node()"},
	{"static-params", "map(*)"},
	{"stylesheet-base-uri", "xs:string"},
	{"stylesheet-location", "xs:string"},
	{"stylesheet-node", "node()"},
	{"stylesheet-params", "map(*)"},
	{"stylesheet-text", "xs:string"},
	{"template-params", "map(*)"},
	{"tunnel-params", "map(*)"},
	{"vendor-options", "map(*)"},
	{"xslt-version", "xs:decimal"},
}

// xfOptions returns the options fn:transform knows with their values converted
// to their types by the function conversion rules (F&O 3.1 §1.5, the option
// parameter conventions). A key of a map of parameters that is not an xs:QName
// is an error in the supplied parameters, FOXT0002.
func xfOptions(opts *xpath.Map) (*xpath.Map, error) {
	out := xpath.NewMap()
	for _, o := range xfOptionTypes {
		key := xpath.NewString(o.name)
		if !opts.Contains(key) {
			continue
		}
		v, ok := xpath.CoerceToDeclaredType(o.as, opts.Get(key))
		if !ok {
			return nil, fmt.Errorf("err:XPTY0004: transform(): the value of the option %s is not of the type %s", o.name, o.as)
		}
		if m, isMap := v.(*xpath.Map); isMap && o.as == "map(*)" && o.name != "serialization-params" {
			for _, k := range m.Keys() {
				a, isAtomic := k.(*xpath.Atomic)
				if isAtomic {
					_, isAtomic = a.QNameValue()
				}
				if !isAtomic {
					return nil, fmt.Errorf("err:FOXT0002: transform(): the keys of the option %s must be xs:QName values", o.name)
				}
			}
		}
		out.Put(key, v)
	}
	return out, nil
}

// xfURIOf returns a path or URI as an absolute URI, or "".
func xfURIOf(s string) string {
	switch {
	case s == "" || !xfLooksAbsolute(s):
		return ""
	case filepath.IsAbs(s):
		return fileuri.FromPath(s)
	}
	return s
}

// xfFinalizeSelfPath resolves an already-non-empty, possibly-relative
// selfPath value (from stylesheet-location or an explicit stylesheet-base-uri
// option — never called for "nothing was supplied at all") against the
// host's own directory when it is not already absolute or a real URI —
// the QT3/FOTS environment's directory when no static base URI is in scope
// at the calling expression either (fn-transform-22/err-9a).
func xfFinalizeSelfPath(selfPath string, host xfHost) string {
	// A "file:"/"file://" URI is always a real local path underneath —
	// stripped down to one here so filepath.Dir/Join (used both below and by
	// the compiler's own further xsl:include/import resolution) operate on
	// an actual OS path rather than a string with a literal "file:" still
	// embedded partway through it (fn-transform-23/24: $include's own base
	// URI, xpath.NodeBaseURI, is exactly such a URI).
	selfPath = xfPathOf(selfPath)
	if selfPath == "" || xfLooksAbsolute(selfPath) {
		return selfPath
	}
	if host.baseDir != "" {
		return filepath.Join(host.baseDir, selfPath)
	}
	return selfPath
}

// xfLooksAbsolute reports whether s is a real filesystem-absolute path or
// carries its own URI scheme (e.g. "http://…", "file://…") — in either case
// it needs no further resolution against a base directory.
func xfLooksAbsolute(s string) bool {
	if filepath.IsAbs(s) {
		return true
	}
	if i := strings.IndexByte(s, ':'); i > 0 {
		scheme := s[:i]
		for _, c := range scheme {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.') {
				return false
			}
		}
		return true
	}
	return false
}

// xfFetchText retrieves the text at an already-resolved uri: first via the
// SAME xpath.ResourceResolver fn:doc/fn:unparsed-text use (which, for this
// engine's own production resolver, already resolves a relative reference
// against its baseDir — and for the QT3 harness's resolver, additionally
// knows the environment's declared synthetic URIs), falling back to a direct
// filesystem read of a real absolute path the resolver does not recognize.
func xfFetchText(uri string, host xfHost) (string, bool) {
	if host.resolver != nil {
		if s, ok := host.resolver.ResolveText(uri); ok {
			return s, true
		}
	}
	p := xfPathOf(uri)
	if filepath.IsAbs(p) {
		if text, err := host.files.ReadText(p); err == nil {
			return text, true
		}
	}
	return "", false
}

// xfCheckRequestedProperties reports FOXT0001 for the option requested-properties
// if it asks for another value of a yes-or-no property than this processor has.
// What else it asks for (a product, a version) is ignored, as F&O 3.1 §16.3.2
// leaves it to the implementation.
func xfCheckRequestedProperties(opts *xpath.Map, feat *Features) error {
	m, ok := xfMap(opts, "requested-properties")
	if !ok {
		return nil
	}
	f := DefaultFeatures()
	if feat != nil {
		f = *feat
	}
	for _, k := range m.Keys() {
		qn, _ := k.(*xpath.Atomic).QNameValue()
		if qn.Space != NS {
			continue
		}
		have := xsltSystemProperty(qn.Local, f)
		if have != "yes" && have != "no" {
			continue
		}
		want := xpath.ToString(m.Get(k)) // true() and false() are the same as "yes" and "no"
		if (want == "yes" || want == "true") && have != "yes" || (want == "no" || want == "false") && have != "no" {
			return fmt.Errorf("err:FOXT0001: transform(): the property xsl:%s is %q, not %q", qn.Local, have, want)
		}
	}
	return nil
}

func xfHas(m *xpath.Map, key string) bool { return m.Contains(xpath.NewString(key)) }

// xfFirstKey renders the single item of option key as a component name.
func xfFirstKey(m *xpath.Map, key string) string {
	its := xpath.Items(m.Get(xpath.NewString(key)))
	if len(its) == 0 {
		return ""
	}
	return xfQNameKey(its[0])
}

func xfString(m *xpath.Map, key string) string {
	return xpath.ToString(m.Get(xpath.NewString(key)))
}

func xfMap(m *xpath.Map, key string) (*xpath.Map, bool) {
	its := xpath.Items(m.Get(xpath.NewString(key)))
	if len(its) != 1 {
		return nil, false
	}
	mm, ok := its[0].(*xpath.Map)
	return mm, ok
}

func xfArray(m *xpath.Map, key string) (*xpath.Array, bool) {
	its := xpath.Items(m.Get(xpath.NewString(key)))
	if len(its) != 1 {
		return nil, false
	}
	a, ok := its[0].(*xpath.Array)
	return a, ok
}

// xfQNameKey renders an option value that names a component: an xs:QName
// becomes its "{uri}local" Clark form (the engine's entry-point lookups accept
// that spelling and it carries the namespace the caller resolved), anything
// else its string value.
func xfQNameKey(it xpath.Item) string {
	if a, err := xpath.AtomicFromItem(it); err == nil {
		if qn, ok := a.QNameValue(); ok {
			return clark(qn.Space, qn.Local)
		}
	}
	return xpath.ToString(xpath.FromItems([]xpath.Item{it}))
}

// xfBuildsNoTree says whether an output definition has build-tree="no", which is
// also the default of the json and adaptive methods (XSLT 3.0 §25.1).
func xfBuildsNoTree(o Output) bool {
	switch xmltree.TrimSpace(o.BuildTree) {
	case "no", "false", "0":
		return true
	}
	return outputIsRaw(o)
}

// xfLiteralOf renders a value as a static expression that gives it again, type
// included: a static parameter is handed to the compiler as an expression. A
// node or a function has none.
func xfLiteralOf(v xpath.Object) (string, error) {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	var parts []string
	for _, it := range xpath.Items(v) {
		switch x := it.(type) {
		case *xpath.Map:
			var entries []string
			for _, k := range x.Keys() {
				key, err := xfLiteralOf(xpath.FromItems([]xpath.Item{k}))
				if err != nil {
					return "", err
				}
				val, err := xfLiteralOf(x.Get(k))
				if err != nil {
					return "", err
				}
				entries = append(entries, key+" : "+val)
			}
			parts = append(parts, "map{"+strings.Join(entries, ", ")+"}")
			continue
		case *xpath.Array:
			var members []string
			for _, m := range x.Members() {
				val, err := xfLiteralOf(m)
				if err != nil {
					return "", err
				}
				members = append(members, val)
			}
			parts = append(parts, "["+strings.Join(members, ", ")+"]")
			continue
		case *xmltree.Node, *xpath.Function:
			return "", fmt.Errorf("err:FOXT0002: transform(): a node or function as the value of a static parameter is not supported by this processor")
		}
		a, err := xpath.AtomicFromItem(it)
		if err != nil {
			return "", err
		}
		if qn, ok := a.QNameValue(); ok {
			parts = append(parts, "Q{http://www.w3.org/2005/xpath-functions}QName("+quote(qn.Space)+", "+quote(a.Lexical())+")")
			continue
		}
		parts = append(parts, "Q{"+xsdNS+"}"+strings.TrimPrefix(a.T.String(), "xs:")+"("+quote(a.Lexical())+")")
	}
	return "(" + strings.Join(parts, ", ") + ")", nil
}

// xfPathOf maps a file: URI (or a plain path) to a filesystem path.
func xfPathOf(uri string) string {
	return fileuri.Local(xmltree.TrimSpace(uri))
}

// xfMergeAdjacentText merges text nodes side by side below a result document.
// Those of a raw result are items of a sequence and stay as they are.
func xfMergeAdjacentText(n *xmltree.Node) {
	plainText := func(c *xmltree.Node) bool {
		return c.Kind == xmltree.KindText && !c.Atomic() && !c.SynthCtx() && c.RealItem() == nil
	}
	if n.KeepDocItems() {
		xmltree.AssignOrder(n) // a sequence: its text nodes stay apart
		return
	}
	merged := make([]*xmltree.Node, 0, len(n.Children))
	for _, c := range n.Children {
		if plainText(c) && len(merged) > 0 && plainText(merged[len(merged)-1]) {
			merged[len(merged)-1].AppendText(c.Value)
			continue
		}
		merged = append(merged, c)
	}
	n.Children = merged
	xmltree.AssignOrder(n) // the tree is finished, and the caller may compare its nodes
}

// xfDeliver shapes one output document per the delivery-format option:
// "serialized" hands back the serialized string, "raw" the result sequence
// without its document wrapper, and "document" (the default) the document node.
func xfDeliver(root *xmltree.Node, serialized, format string) xpath.Object {
	switch format {
	case "serialized":
		return xpath.NewString(serialized)
	case "raw":
		return constructedValue(root)
	default:
		return xpath.NodeSet{root}
	}
}

// xfOutput is the output definition of the principal result under the option
// serialization-params (F&O 3.1 §16.3.2): the parameters override or augment
// those of the stylesheet's unnamed xsl:output, an empty value stands for the
// default. The map follows the rules of the one fn:serialize takes: a parameter
// is named by a string, any other key is ignored.
func xfOutput(cfg Output, params *xpath.Map) (Output, error) {
	for _, k := range params.Keys() {
		a, err := xpath.AtomicFromItem(k)
		if err != nil || !a.IsStringFamily() {
			continue
		}
		name := a.Lexical()
		v := params.Get(k)
		its := xpath.Items(v)
		switch {
		case name == "build-tree" || !slices.Contains(outputAttrNames, name):
			// Not a serialization parameter.
		case name == "cdata-section-elements":
			cfg.CDATASectionElements = xfQNameList(cfg.CDATASectionElements, v)
		case name == "suppress-indentation":
			cfg.SuppressIndentation = xfQNameList(cfg.SuppressIndentation, v)
		case name == "use-character-maps":
			if len(its) == 0 {
				cfg.UseCharacterMaps, cfg.InlineCharMap = nil, nil
				continue
			}
			cm, ok := its[0].(*xpath.Map)
			if !ok || len(its) > 1 {
				return cfg, fmt.Errorf("err:XPTY0004: transform(): the parameter use-character-maps must be a map")
			}
			inline := maps.Clone(cfg.InlineCharMap)
			if inline == nil {
				inline = map[rune]string{}
			}
			for _, ck := range cm.Keys() {
				r := []rune(xpath.ToString(xpath.FromItems([]xpath.Item{ck})))
				if len(r) != 1 {
					return cfg, fmt.Errorf("err:SEPM0016: transform(): %q is not a character of a character map", string(r))
				}
				inline[r[0]] = xpath.ToString(cm.Get(ck))
			}
			cfg.InlineCharMap = inline
		case len(its) == 0:
			applyOutputAttr(&cfg, nil, name, xfOutputDefaults[name])
		case len(its) > 1:
			return cfg, fmt.Errorf("err:XPTY0004: transform(): the parameter %s must be a single item", name)
		default:
			val := xpath.ToString(v)
			b, isAtom := its[0].(*xpath.Atomic)
			_, plain := its[0].(bool)
			switch isBool := plain || isAtom && b.T == xpath.XSboolean; {
			case isBool && xpath.ToBool(v):
				val = "yes"
			case isBool:
				val = "no"
			case rdBoolAttrs[name]:
				return cfg, fmt.Errorf("err:XPTY0004: transform(): the parameter %s must be an xs:boolean", name)
			}
			applyOutputAttr(&cfg, nil, name, val)
		}
	}
	return cfg, nil
}

// xfOutputDefaults are the defaults of the serialization parameters that the
// empty string does not stand for.
var xfOutputDefaults = map[string]string{"encoding": "UTF-8", "item-separator": "#absent"}

// xfQNameList is a parameter that adds a list of xs:QName values, or an array
// of them, to the names given before; an empty value takes those away.
func xfQNameList(names []xmltree.Name, o xpath.Object) []xmltree.Name {
	its := xpath.Flatten(xpath.Items(o))
	if len(its) == 0 {
		return nil
	}
	out := slices.Clone(names)
	for _, it := range its {
		if a, err := xpath.AtomicFromItem(it); err == nil {
			if qn, ok := a.QNameValue(); ok {
				out = append(out, qn)
			}
		}
	}
	return out
}

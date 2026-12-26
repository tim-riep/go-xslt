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
// Options implemented (Recommendation's own option table): stylesheet-
// location / stylesheet-node / stylesheet-text, stylesheet-base-uri,
// stylesheet-params, static-params, source-node, initial-match-selection,
// global-context-item, initial-template, initial-mode, initial-function,
// function-params, template-params, tunnel-params, delivery-format
// ("document" | "serialized" | "raw"), base-output-uri, serialization-params,
// post-process, xslt-version (type-checked only — this engine has one XSLT
// implementation and always runs the stylesheet's own declared version).
// package-name (+ package-version) is implemented for an in-stylesheet call,
// which has a package registry to search (xsl:use-package); package-location/
// package-node are NOT implemented (no package manager) and reported as
// FOXT0002, matching what a processor without them must say. requested-
// properties, vendor-options, cache, enable-messages/-trace/-assertions are
// accepted and, per the Recommendation's own "may ignore the request" leave,
// silently ignored — this is a single, fixed XSLT engine with nothing to
// negotiate.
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
	nStyle := 0
	for _, k := range [...]string{"stylesheet-location", "stylesheet-node", "stylesheet-text"} {
		if xfHas(opts, k) {
			nStyle++
		}
	}
	if xfHas(opts, "package-name") {
		nStyle++
	}
	if nStyle > 1 {
		return nil, fmt.Errorf("err:FOXT0002: transform(): the stylesheet/package options are mutually exclusive")
	}
	if xfHas(opts, "package-location") || xfHas(opts, "package-node") {
		// Only package-NAME invocation is supported: locating a package by
		// URI or taking it from a node needs a package manager this
		// processor does not have.
		return nil, fmt.Errorf("err:FOXT0002: transform(): package-location/package-node invocation is not supported by this processor")
	}
	if xfHas(opts, "initial-template") && xfHas(opts, "initial-mode") {
		return nil, fmt.Errorf("err:FOXT0002: transform(): initial-template and initial-mode are mutually exclusive")
	}
	if xfHas(opts, "source-node") && xfHas(opts, "initial-match-selection") {
		return nil, fmt.Errorf("err:FOXT0002: transform(): source-node and initial-match-selection are mutually exclusive")
	}
	if xfHas(opts, "xslt-version") {
		v := opts.Get(xpath.NewString("xslt-version"))
		items := xpath.Items(v)
		if len(items) != 1 || !xfIsNumeric(items[0]) {
			return nil, fmt.Errorf("err:XPTY0004: transform(): xslt-version must be a single numeric value")
		}
	}
	if xfHas(opts, "delivery-format") {
		switch xfString(opts, "delivery-format") {
		case "document", "serialized", "raw":
		default:
			return nil, fmt.Errorf("err:FOXT0002: transform(): invalid delivery-format %q", xfString(opts, "delivery-format"))
		}
	}
	if err := xfCheckRequestedProperties(opts); err != nil {
		return nil, err
	}

	// --- locate and compile the stylesheet -----------------------------------
	var src, selfPath string
	packageEntry := false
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
		src, selfPath, packageEntry = string(b), srcPkg.Path, true
	case xfHas(opts, "stylesheet-location"):
		loc := xfString(opts, "stylesheet-location")
		uri := xpath.ResolveAgainstBase(host.baseURI, loc)
		text, ok := xfFetchText(uri, host)
		if !ok {
			return nil, fmt.Errorf("err:FOXT0002: transform(): cannot retrieve stylesheet %q", loc)
		}
		src, selfPath = text, xfFinalizeSelfPath(uri, host)
	case xfHas(opts, "stylesheet-text"):
		src = xfString(opts, "stylesheet-text")
		// No inherent base at all for bare stylesheet text: only an explicit
		// stylesheet-base-uri gives it one (fn-transform-18/22); with
		// neither, selfPath stays "" — genuinely unresolved, so a relative
		// xsl:include inside it fails naturally (fn-transform-err-9) instead
		// of guessing a host directory it was never told about.
		if xfHas(opts, "stylesheet-base-uri") {
			selfPath = xfFinalizeSelfPath(xpath.ResolveAgainstBase(host.baseURI, xfString(opts, "stylesheet-base-uri")), host)
		}
	case xfHas(opts, "stylesheet-node"):
		nodes, _ := xpath.ToNodeSet(opts.Get(xpath.NewString("stylesheet-node")))
		if len(nodes) == 0 {
			return nil, fmt.Errorf("err:FOXT0002: transform(): stylesheet-node is empty")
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
	if xfHas(opts, "static-params") {
		m, ok := xfMap(opts, "static-params")
		if !ok {
			return nil, fmt.Errorf("err:XPTY0004: transform(): static-params must be a map")
		}
		for _, k := range m.Keys() {
			lit, err := xfLiteralOf(m.Get(k))
			if err != nil {
				return nil, err
			}
			statics[xfQNameKey(k)] = lit
		}
	}
	ss, err := compileModule(src, filepath.Dir(selfPath), selfPath, statics, host.packages, nil, CompileOptions{Files: host.files, Features: host.feat})
	if err != nil {
		return nil, err
	}

	// --- build the entry point -----------------------------------------------
	e := Entry{RequirePublicEntry: packageEntry}
	// A nested transformation runs under its caller's network policy, and
	// shares its caller's fetched resources (one execution scope).
	if fr, ok := host.resolver.(*fileResolver); ok {
		e.Fetcher = fr.net
	}
	e.Files = host.files
	e.budget, e.startDepth = host.budget, host.depth
	runDir := filepath.Dir(selfPath)
	if runDir == "." || runDir == "" {
		runDir = host.baseDir
	}
	if xfHas(opts, "initial-template") {
		e.Template = xfFirstKey(opts, "initial-template")
	}
	if xfHas(opts, "initial-mode") {
		e.Mode = xfFirstKey(opts, "initial-mode")
	}
	if xfHas(opts, "initial-function") {
		e.Function = xfFirstKey(opts, "initial-function")
		if arr, ok := xfArray(opts, "function-params"); ok {
			e.funcValues = append(e.funcValues, arr.Members()...)
		}
	}
	if xfHas(opts, "stylesheet-params") {
		m, ok := xfMap(opts, "stylesheet-params")
		if !ok {
			return nil, fmt.Errorf("err:XPTY0004: transform(): stylesheet-params must be a map")
		}
		e.paramValues = map[string]xpath.Object{}
		for _, k := range m.Keys() {
			if !xfIsQName(k) {
				return nil, fmt.Errorf("err:FOXT0002: transform(): stylesheet-params keys must be xs:QName")
			}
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
	// The initial context item / match selection. A node travels as a real
	// node (InitialItems); anything else is handed over as an expression.
	// F&O 3.1's source-node row: the global context item defaults to the
	// ROOT of the tree containing the supplied node (fn-transform-82b), not
	// the node itself — computed here, distinctly from the match selection,
	// so an explicit global-context-item option can still override it
	// (fn-transform-82c/82d).
	var globalItem xpath.Item
	switch {
	case xfHas(opts, "source-node"):
		its := xpath.Items(opts.Get(xpath.NewString("source-node")))
		e.InitialItems = its
		if len(its) == 1 {
			if nd, ok := its[0].(*xmltree.Node); ok {
				globalItem = rootOfNode(nd)
			} else {
				globalItem = its[0]
			}
		}
	case xfHas(opts, "initial-match-selection"):
		e.InitialItems = xpath.Items(opts.Get(xpath.NewString("initial-match-selection")))
	}
	if xfHas(opts, "global-context-item") {
		its := xpath.Items(opts.Get(xpath.NewString("global-context-item")))
		if len(its) == 1 {
			globalItem = its[0]
		}
	}
	e.GlobalContextItem = globalItem

	if xfHas(opts, "base-output-uri") {
		e.BaseOutputURI = xpath.ResolveAgainstBase(host.baseURI, xfString(opts, "base-output-uri"))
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
		return nil, err
	}
	// The result documents themselves are still as their instructions left
	// them: what stands side by side in one is one text node (§5.7.1). The
	// content of every element below was finished when the element was.
	xfMergeAdjacentText(res.Root)
	for _, sd := range res.Secondary {
		xfMergeAdjacentText(sd.Root)
	}

	// --- assemble the result map ---------------------------------------------
	primaryKey := "output"
	if e.BaseOutputURI != "" {
		primaryKey = e.BaseOutputURI
	}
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
		primary := xfDeliver(res.Root, res.Output, res.Value, format)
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
		v := xfDeliver(sd.Root, sd.Content, nil, sdFormat)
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

// xfIsNumeric reports whether it is a single numeric atomic value (F&O 3.1's
// xslt-version option is typed xs:decimal — a plain string is a type error,
// fn-transform-err-4).
func xfIsNumeric(it xpath.Item) bool {
	a, err := xpath.AtomicFromItem(it)
	return err == nil && a.IsNumeric()
}

// xfIsQName reports whether an item is an xs:QName (stylesheet-params keys
// must be, fn-transform-err-18).
func xfIsQName(it xpath.Item) bool {
	a, err := xpath.AtomicFromItem(it)
	if err != nil {
		return false
	}
	_, ok := a.QNameValue()
	return ok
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
		if b, err := host.files.ReadFile(p); err == nil {
			return string(b), true
		}
	}
	return "", false
}

// xfCheckRequestedProperties honors the "requested-properties" option (F&O
// 3.1 §16.3.2, keyed by the xsl:system-property QNames the request names) for
// the small set of properties this engine's characteristics are genuinely
// FIXED for, rather than silently ignoring a request this one, single XSLT
// implementation cannot actually vary per call. Per the Recommendation's own
// text this is a deliberate choice ("it may be appropriate to ignore the
// request... in other cases it may be more appropriate to raise an error
// [err:FOXT0001]") — this engine chooses to raise it whenever the request
// asks for a capability toggle it has no way to honor, rather than quietly
// running as if the request had never been made. Every other requested
// property (vendor/product-name, is-schema-aware, xpath-version, …) is left
// alone: this engine's actual behavior already happens to satisfy every such
// request the W3C catalog exercises, or the request is for a capability
// (e.g. a specific vendor extension) that already fails naturally with a
// real error if unmet.
func xfCheckRequestedProperties(opts *xpath.Map) error {
	m, ok := xfMap(opts, "requested-properties")
	if !ok {
		return nil
	}
	for _, k := range m.Keys() {
		a, err := xpath.AtomicFromItem(k)
		if err != nil || a.T != xpath.XSqname {
			continue
		}
		qn, _ := a.QNameValue()
		if qn.Space != NS {
			continue // only xsl:-namespaced properties are ones this engine has a fixed answer for
		}
		requested := xpath.ToBool(m.Get(k))
		var have bool
		switch qn.Local {
		case "supports-backwards-compatibility":
			have = true // XSLT 1.0 backwards-compatibility mode is always honored
		case "supports-namespace-axis":
			have = true // the namespace:: axis is always implemented
		case "supports-streaming":
			have = false // fn:transform does not itself enforce/guarantee bounded-memory execution
		default:
			continue
		}
		if requested != have {
			return fmt.Errorf("err:FOXT0001: transform(): requested-properties xsl:%s=%v is not available", qn.Local, requested)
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
	u := xmltree.TrimSpace(uri)
	if strings.HasPrefix(u, "file://") {
		return fileuri.StripFile(u)
	}
	if strings.HasPrefix(u, "file:") {
		return strings.TrimPrefix(u, "file:")
	}
	return u
}

// xfMergeAdjacentText merges text nodes side by side below a result document.
// An atomic value and the carrier of a map, array or function, which a raw
// result may hold, are left alone.
func xfMergeAdjacentText(n *xmltree.Node) {
	plainText := func(c *xmltree.Node) bool {
		return c.Kind == xmltree.KindText && !c.Atomic() && !c.SynthCtx() && c.RealItem() == nil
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
// without its document wrapper (rawValue, when non-nil, is the ACTUAL
// sequence an initial-function/template's typed result produced, preferred
// over reconstructing it from the collector tree — see RunResult.Value), and
// "document" (the default) the document node.
func xfDeliver(root *xmltree.Node, serialized string, rawValue xpath.Object, format string) xpath.Object {
	switch format {
	case "serialized":
		return xpath.NewString(serialized)
	case "raw":
		if rawValue != nil {
			return rawValue
		}
		return fragAsSequence(root)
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

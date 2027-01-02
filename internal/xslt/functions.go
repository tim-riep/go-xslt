package xslt

import (
	"fmt"
	"github.com/tim-riep/go-xslt/internal/lazyre"
	"sort"
	"strings"
	"sync"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// xsltFuncs is the registry of XSLT context functions (no-prefix) added by
// instr_*.go via init(). Package-var literal so init() additions are safe.
// Returns (value, ok, err); ok=false means "not this function".
var xsltFuncs = map[string]func(eng *engine, args []xpath.Object, env *evalEnv) (xpath.Object, bool, error){}

// callFunc resolves XSLT-specific functions not handled by the core XPath
// library. It returns ok=false for unknown functions so the caller can report
// checkCapturedFocus implements XSLT 3.0 §10.3.6 for the two accumulator
// functions: a named function reference (or fn:function-lookup) saves the
// focus into the function item's closure, but "in the case where the context
// item is a node in a streamed input document, saving the node is not
// possible. In this case, therefore, the context is saved with an absent
// focus, so the call on F will fail with a dynamic error saying that there is
// no context item available" — XTDE3350.
//
// Scoped to a call that actually came THROUGH a function item
// (Context.ViaFunctionItem) and whose captured node is in a document the host
// declared streamed. A direct call is untouched, and so is a function item
// captured over an ordinary tree — accumulator-062 is exactly that case, and
// its catalog entry ("succeeds with early binding of context item") pins the
// early binding this must not disturb.
func (eng *engine) checkCapturedFocus(local string, ctx *xpath.Context) error {
	if ctx == nil || !ctx.ViaFunctionItem || len(eng.hostStreamedDocs) == 0 {
		return nil
	}
	if local != "accumulator-before" && local != "accumulator-after" {
		return nil
	}
	if ctx.Node == nil || !eng.hostStreamedDocs[rootOfNode(ctx.Node)] {
		return nil
	}
	return errAt(nil, "err:XTDE3350: %s() has no context item: the focus of a streamed node cannot be saved in a function item", local)
}

// funcRef names a stylesheet function as a call sees it.
type funcRef struct {
	uri, local string
	arity      int
}

// userFunc is Stylesheet.funcFor for a call, remembered per run by (uri,
// local, arity) — funcFor's key is their concatenation, which was built (one
// allocation for a namespaced name) on every call of a stylesheet function.
// With several packages the answer depends on the calling one, which has a
// table of its own.
func (eng *engine) userFunc(el *xmltree.Node, uri, local string, arity int) (*FuncDef, bool) {
	if eng.sheet.pkgs != nil {
		if eng.evalHome != nil && eng.sheet.pkgs[topElement(el)] == nil {
			el = eng.evalHome // el is an @namespace-context, a node of a source document
		}
		return eng.sheet.funcFor(el, uri, local, arity)
	}
	ref := funcRef{uri, local, arity}
	if fd, seen := eng.userFuncs[ref]; seen {
		return fd, fd != nil
	}
	fd, ok := eng.sheet.functions[funcKey(uri, local, arity)]
	if !ok {
		fd = nil
	}
	if eng.userFuncs == nil {
		eng.userFuncs = map[funcRef]*FuncDef{}
	}
	eng.userFuncs[ref] = fd
	return fd, ok
}

// absentInItems are the functions of the XSLT part of the dynamic context that
// raise an error where it is absent (xpath.Context.HostAbsent).
var absentInItems = map[string]string{
	"current-group": "XTDE1061", "current-grouping-key": "XTDE1071",
	"current-merge-group": "XTDE3480", "current-merge-key": "XTDE3510",
}

// callFunc calls a function of the stylesheet or of XSLT; false: there is none,
// an "unknown function" error.
func (eng *engine) callFunc(prefix, local string, args []xpath.Object, env *evalEnv, ctx *xpath.Context) (xpath.Object, bool, error) {
	// User-defined xsl:function (always namespace-qualified).
	if prefix != "" {
		uri, ok := env.el.LookupPrefix(prefix)
		if !ok {
			// A braced EQName call Q{uri}local() for a namespace outside the
			// fn/math/map/array/xs set arrives here with prefix set to the
			// raw URI itself (the parser's bracedPrefixForURI passes an
			// unrecognized namespace straight through instead of a real
			// in-scope prefix token) — use it directly as the namespace,
			// rather than failing to resolve it as a prefix (function-0121:
			// both the xsl:function declaration and the call site name the
			// function via Q{http://app.com/}count-elements).
			uri = prefix
		}
		if fd, ok := eng.userFunc(env.el, uri, local, len(args)); ok {
			return eng.callUserFunc(fd, args, env)
		}
		if uri == xpathFunctionsNS {
			// XSLT's own "instruction" functions below (document, key,
			// current, generate-id, …) — normally called with no prefix —
			// may also be invoked with an explicit fn: prefix, since they are
			// formally members of the standard function namespace
			// (document-0301: document($u) is fn:document($u)).
			return eng.callFunc("", local, args, env, ctx)
		}
		if hostExtension(uri, local, len(args)) {
			v, err := callExtension(args)
			return v, true, err
		}
		return nil, false, nil
	}
	// The arguments of an XSLT-defined function meet the function
	// conversion rules (XPath 3.1 §3.1.5.2) like those of any built-in.
	args, known, arityOK, err := xsltSigs.CheckCall(local, args, ctx)
	if known && !arityOK {
		return nil, true, errAt(nil, "err:XPST0017: %s() does not accept %d arguments", local, len(args))
	}
	if err != nil {
		return nil, true, err
	}
	if ctx != nil && ctx.HostAbsent {
		if code := absentInItems[local]; code != "" {
			return nil, true, errAt(nil, "err:%s: %s() has no value in a function called dynamically", code, local)
		}
		if local == "regex-group" {
			return "", true, nil
		}
	}
	// Registry-based XSLT context functions (current-group, current-merge-*,
	// accumulator-before/after, …) registered by instr_*.go via init().
	if fn, ok := xsltFuncs[local]; ok {
		if ctx != nil && strings.HasPrefix(local, "accumulator-") {
			if err := acc2focus(ctx); err != nil {
				return nil, true, err
			}
		}
		if err := eng.checkCapturedFocus(local, ctx); err != nil {
			return nil, true, err
		}
		return fn(eng, args, env)
	}
	switch local {
	case "key":
		// The key name argument is a lexical QName resolved against the
		// in-scope namespaces at the key() call site, to its expanded (Clark)
		// form — matching how xsl:key's own @name is resolved at compile time
		// (compileKey), so a different prefix bound to the same namespace URI
		// still finds the key (key-013).
		keyLex := xpath.ToString(arg0(args))
		keyName := keyLex
		if env.el != nil && !plainKeyName(keyLex) {
			if prefix, _, ok := strings.Cut(keyLex, ":"); ok && prefix != "" && !strings.HasPrefix(keyLex, "Q{") {
				// A prefixed key name with no in-scope namespace declaration
				// for its prefix is XTDE1260 (error-1260f), not silently
				// treated as the no-namespace name.
				if _, boundOK := env.el.LookupPrefix(prefix); !boundOK {
					return nil, true, errAt(nil, "err:XTDE1260: no namespace declaration in scope for prefix %q in key name %q", prefix, keyLex)
				}
			}
			keyName = clarkName(resolveQName(env.el, keyLex))
		}
		keyName = scopedName(eng.sheet.pkgKey(env.el), keyName)
		// The key must be declared (XTDE1260). A composite key ties its
		// second argument's items together as ONE compound tuple to look up,
		// rather than searching for any one of them separately (key-096/097)
		// — every xsl:key declaration sharing a name must agree, so finding
		// composite="yes" on any one of them is enough.
		known := false
		composite, bc := false, false
		collURI := ""
		ks := eng.keyState()
		if d := &ks.decl[0]; keyName == d.name && keyName != "" {
			// A name of the last two calls: what the walk below gathered.
			known, composite, bc, collURI = true, d.composite, d.bc, d.coll
		} else if d := &ks.decl[1]; keyName == d.name && keyName != "" {
			known, composite, bc, collURI = true, d.composite, d.bc, d.coll
		} else {
			for _, kd := range eng.sheet.keys {
				if kd.name == keyName {
					known = true
					if kd.composite {
						composite = true
					}
					if kd.collURI != "" {
						collURI = kd.collURI
					}
				}
			}
			if known {
				ks.decl[1] = ks.decl[0]
				bc = !composite && eng.keyBC(keyName)
				ks.decl[0] = keyDecl{keyName, composite, bc, collURI}
			}
		}
		if !known {
			return nil, true, errAt(nil, "err:XTDE1260: no xsl:key named %q", keyLex)
		}
		// The searched tree is the context node's document, or (third argument)
		// the tree containing $top — results are then scoped to $top's subtree.
		root := eng.doc
		haveCtxNode := ctx != nil && ctx.Node != nil
		if haveCtxNode {
			root = xdmRoot(ctx.Node)
		}
		var scope xpath.NodeSet
		if len(args) > 2 {
			if ns, ok := xpath.ToNodeSet(args[2]); ok && len(ns) > 0 {
				root = xdmRoot(ns[0])
				scope = ns
			}
		} else if !haveCtxNode {
			// The two-argument form searches the tree containing the context
			// node — with no context node at all, that is undefined (XTDE1270).
			return nil, true, errAt(nil, "err:XTDE1270: key() requires a context node in a document")
		}
		if root == nil {
			return nil, true, errAt(nil, "err:XTDE1270: key() requires a context node in a document")
		}
		if root.Kind != xmltree.KindDocument {
			return nil, true, errAt(nil, "err:XTDE1270: key() requires the searched tree's root to be a document node")
		}
		idx, kerr := eng.keyIndexOn(keyName, root)
		if kerr != nil {
			return nil, true, kerr
		}
		// The one or two search values of the usual lookup live in a stack
		// array; the loops below append within its capacity.
		var valBuf [2]string
		values := valBuf[:0]
		if composite {
			// The whole second-argument sequence is ONE tuple to look up
			// (mirrors CompositeKeyString's use in keyIndexOn exactly).
			values = []string{ks.compositeKey(xpath.Items(argN(args, 1)), collURI)}
		} else if n, ok := argN(args, 1).(*xmltree.Node); ok {
			// One plain node, as evalFunc hands a string parameter its path
			// argument.
			if n.Untyped() {
				values = append(values, ks.canon(n.StringValue(), collURI))
			} else {
				values = keyNodeStrings(values, n, bc)
				for i, v := range values {
					values[i] = ks.canon(v, collURI)
				}
			}
		} else if ns, ok := xpath.ToNodeSet(argN(args, 1)); ok {
			for _, n := range ns {
				if n.Untyped() {
					values = append(values, n.StringValue())
				} else {
					values = keyNodeStrings(values, n, bc)
				}
			}
			for i, v := range values {
				values[i] = ks.canon(v, collURI)
			}
		} else {
			// A typed atomic search value (e.g. xs:dateTime(...), xs:double(...))
			// must be canonicalized the same "eq"-equivalence-class way the index
			// itself is built (KeyString), not by lexical string form — otherwise
			// e.g. two dateTimes denoting the same instant with different
			// timezone offsets, or NaN, would (mis)match by accident of spelling
			// (key-069/070); collURI additionally re-canonicalizes string-family
			// keys per the key's @collation/@default-collation (collations-0105).
			var oneItem [1]xpath.Item
			var items []xpath.Item
			switch v := argN(args, 1).(type) {
			case *xpath.Atomic, string:
				// One atomic value (a string from concat, a number): no
				// slice built around it.
				oneItem[0] = v
				items = oneItem[:]
			default:
				if items = xpath.Items(v); bc {
					items, _ = xpath.Atomize(v)
				}
			}
			for _, it := range items {
				values = append(values, ks.canon(keyItemString(it, bc), collURI))
			}
		}
		if len(values) == 1 && scope == nil {
			// The common lookup — one search value, no scoping: the index's own
			// list, which nothing writes to.
			return idx.value(values[0]), true, nil
		}
		var out xpath.NodeSet
		if len(values) == 1 {
			out = idx.list(values[0])
		} else {
			for _, v := range values {
				out = append(out, idx.list(v)...)
			}
		}
		if len(scope) == 1 && len(values) == 1 && len(out) >= keyScopeMin {
			// An entry list is in document order, and the nodes of a subtree
			// stand together in it.
			if part, ok := eng.keyScope(out, scope[0]); ok {
				return part, true, nil
			}
		}
		if scope != nil {
			var scoped xpath.NodeSet
			for _, n := range out {
				for _, top := range scope {
					if nodeInSubtree(n, top) {
						scoped = append(scoped, n)
						break
					}
				}
			}
			out = scoped
		}
		return dedupNodes(out), true, nil

	case "regex-group":
		n := int(xpath.ToNumber(arg0(args)))
		if len(eng.regexGroups) > 0 {
			g := eng.regexGroups[len(eng.regexGroups)-1]
			if n >= 0 && n < len(g) {
				return xpath.StringResult(ctx, g[n]), true, nil
			}
		}
		return "", true, nil
	}
	switch local {
	case "current":
		if env.current == nil {
			return nil, true, errAt(nil, "err:XTDE1360: current() called when the context item is absent")
		}
		// An xsl:for-each/filter/analyze-string iteration over an ATOMIC
		// sequence models its item as a synthetic type-annotated text node
		// (so "." can still answer node questions) — current() must give
		// back the ORIGINAL ATOMIC VALUE there (XSLT 3.0's current() is
		// item()-valued, not node()-only), not the wrapper node itself,
		// which as a NodeSet is never a NUMBER for e.g. a $seq[current()]
		// positional predicate test (function-1013).
		if env.current.Kind == xmltree.KindText && xpath.IsTypeAnnotated(env.current) {
			if items, aerr := xpath.Atomize(xpath.NodeSet{env.current}); aerr == nil && len(items) == 1 {
				return items[0], true, nil
			}
		}
		// (Asked for once per candidate in a predicate: the set is read only, like
		// every set handed out.)
		cur := &eng.patState().current
		if cur.node != env.current {
			cur.node, cur.set = env.current, xpath.SetOf(env.current)
		}
		return cur.set, true, nil

	case "document":
		// document($uri-sequence[, $base-node]) — XSLT's legacy analog of
		// fn:doc, extended (2.0+) to accept a general sequence (XSLT 1.0
		// §12.1). A NODE item's string value resolves against THAT node's own
		// base-uri; a plain atomic item's resolves against the base-uri of
		// the first node in $base-node when given, else the static base URI
		// of the stylesheet element containing this call (ctx.BaseURI,
		// document-0107/0111/0203). The result never contains duplicate
		// nodes (document-0401).
		atomicBase := ctx.StaticBase()
		haveBaseNode := false
		if len(args) > 1 {
			if ns, ok := xpath.ToNodeSet(args[1]); ok && len(ns) > 0 {
				atomicBase = xpath.NodeBaseURI(ns[0], ctx.StaticBase())
				haveBaseNode = true
			}
		}
		var out xpath.NodeSet
		var items []xpath.Item
		for _, it := range xpath.Items(args[0]) {
			if _, isNode := it.(*xmltree.Node); isNode {
				items = append(items, it)
				continue
			}
			vals, err := xpath.Atomize(xpath.FromItems([]xpath.Item{it}))
			if err != nil {
				return nil, true, err
			}
			for _, v := range vals {
				items = append(items, v)
			}
		}
		for _, it := range items {
			// ToString needs an Object, not a bare Item: xpath.Items(NodeSet)
			// yields raw *xmltree.Node items, which ToString's type switch
			// does not itself recognize (only its NodeSet/Sequence wrappers)
			// — wrapping via FromItems (as key()'s own argN(args,1) loop
			// above already does) is what makes a node argument stringify to
			// its string-value instead of silently going to "".
			uri := xpath.ToString(xpath.FromItems([]xpath.Item{it}))
			// A fragment identifier selects a node WITHIN the retrieved
			// document rather than the document node itself (XSLT §16.1): for
			// XML media types it names an element by its ID (id-001).
			frag := ""
			if h := strings.IndexByte(uri, '#'); h >= 0 {
				uri, frag = uri[:h], uri[h+1:]
			}
			base := atomicBase
			// An explicit $base-node governs EVERY item, including node items
			// that would otherwise resolve against their own base-uri
			// (XSLT 1.0 §12.1 — resolve-uri-010).
			if nd, ok := it.(*xmltree.Node); ok && !haveBaseNode {
				base = xpath.NodeBaseURI(nd, ctx.StaticBase())
			}
			if frag != "" && uri == "" && len(args) > 1 {
				// document('#id', $node): the empty URI reference denotes the
				// document $node belongs to, whose retrieval URI this engine
				// may not know (a source document supplied as text has none).
				if ns, ok := xpath.ToNodeSet(args[1]); ok && len(ns) > 0 {
					if root := rootOfNode(ns[0]); root != nil {
						if el := elementWithID(root, frag); el != nil {
							out = append(out, el)
						}
						continue
					}
				}
			}
			// XTDE1162: a $base-node was supplied but has NO base URI at all
			// (a parentless node built by an @as-typed variable), so a
			// relative href cannot be resolved. Without this the unresolved
			// relative reference would silently fall through to the resolver
			// and be resolved against the workspace directory instead
			// (error-1162b). Scoped to the explicit-$base-node case: the
			// ctx.BaseURI fallback legitimately stays empty for a caller that
			// compiled a stylesheet from a string with no location.
			if haveBaseNode && base == "" && uri != "" && !strings.Contains(uri, ":") {
				return nil, true, errAt(nil, "err:XTDE1162: the second argument of document() has no base URI, so %q cannot be resolved", uri)
			}
			if nd, ok := it.(*xmltree.Node); ok && base == "" && uri != "" && !strings.Contains(uri, ":") &&
				nd.Kind != xmltree.KindElement && nd.Kind != xmltree.KindDocument && xpath.NodeBaseURI(nd, "/") == "" {
				return nil, true, errAt(nil, "err:XTDE1162: the node holding %q has no base URI to resolve it against", uri)
			}
			resolved := uri
			if r, rerr := xpath.ResolveURIRef(uri, base); rerr == nil {
				resolved = r
			}
			// document(""): the tree of the stylesheet module containing this
			// call (copy-1203) — but ONLY when the effective (resolved) URI
			// actually denotes that module's own location. An xml:base
			// override in scope at the call site can redirect an EMPTY href
			// elsewhere entirely (base-uri-050: xml:base="baseuri023.xml" on
			// the enclosing template means document('') there names THAT
			// file, not this stylesheet), in which case it must fall through
			// to a real resolver lookup like any other href.
			if env.el != nil {
				if home := rootOfNode(env.el); home != nil && (resolved == "" || resolved == home.Base()) {
					// Read as a SOURCE document: stripped per xsl:strip-space
					// (eng.homeDoc — where-populated-100).
					if err := checkXMLFragment(frag); err != nil {
						return nil, true, err
					}
					out = appendDocResult(out, eng.homeDoc(home), frag)
					continue
				}
			}
			if eng.resolver == nil {
				return nil, true, errAt(nil, "err:FODC0002: document(%q) could not be retrieved", uri)
			}
			res := eng.resolverAt(env.el)
			d, ok := res.ResolveDoc(resolved)
			if !ok {
				return nil, true, errAt(nil, "err:FODC0002: document(%q) could not be retrieved%s", uri, xpath.WhyMissing(res))
			}
			if err := checkXMLFragment(frag); err != nil {
				return nil, true, err
			}
			out = appendDocResult(out, d, frag)
		}
		// Deduplicate by node IDENTITY, not dedupNodes/NodeSet.Unique's
		// document-order sort: Order() is a PER-DOCUMENT counter (assigned
		// independently by each separate xmltree.Parse), so comparing it
		// ACROSS the several unrelated documents document() can return is
		// meaningless — two document ROOTS routinely tie at Order()==0,
		// which leaves genuine repeats (document-0107's doc02.xml, loaded
		// once directly and once via $ea) non-adjacent after the sort and
		// so uncaught. The catalog's own comment concedes multi-document
		// order is "unpredictable" here, so first-occurrence order is fine.
		seen := make(map[*xmltree.Node]bool, len(out))
		uniq := out[:0]
		for _, d := range out {
			if !seen[d] {
				seen[d] = true
				uniq = append(uniq, d)
			}
		}
		return uniq, true, nil

	case "current-output-uri":
		// The absolute URI of the result document currently being written, or
		// the empty sequence when there is none: no host-supplied base output
		// URI (current-output-uri-013/015), temporary output state — an
		// xsl:function/variable/key/accumulator body (005/006/007), or a
		// context where the XSLT dynamic context is not available at all, such
		// as a match pattern or a dynamically-called function item (008/016/017).
		if ctx != nil && ctx.HostAbsent {
			return xpath.EmptySequence, true, nil
		}
		uri := eng.currentOutputURI()
		if uri == "" {
			return xpath.EmptySequence, true, nil
		}
		return xpath.NewAnyURI(uri), true, nil

	case "copy-of", "snapshot":
		// Deep copy of the argument (context item when omitted): nodes get fresh
		// identity, atomic/map/array items pass through unchanged. fn:snapshot
		// additionally rebuilds the ANCESTOR SPINE (see snapshotNode).
		var in xpath.Object
		switch {
		case len(args) > 0:
			in = args[0]
		case ctx != nil && ctx.CtxItem != nil:
			in = xpath.FromItems([]xpath.Item{ctx.CtxItem})
		case ctx != nil && ctx.Node != nil:
			// The CONTEXT ITEM of the call site, not the template's current
			// node: "/doc/*/copy-of()" applies to each step's context node
			// (copy-of-001).
			in = xpath.NodeSet{ctx.Node}
		case env.current != nil:
			in = xpath.NodeSet{env.current}
		default:
			return nil, true, errAt(nil, "err:XPDY0002: fn:%s has no context item", local)
		}
		if ns, ok := in.(xpath.NodeSet); ok && len(ns) == 1 && ns[0].RealItem() == nil {
			cp, err := eng.copyForFunc(ns[0], local)
			if err != nil {
				return nil, true, err
			}
			return xpath.NodeSet{cp}, true, nil
		}
		var items []xpath.Item
		for _, it := range xpath.Items(in) {
			nd, ok := it.(*xmltree.Node)
			if !ok {
				items = append(items, it)
				continue
			}
			cp, err := eng.copyForFunc(nd, local)
			if err != nil {
				return nil, true, err
			}
			items = append(items, cp)
		}
		return xpath.FromItems(items), true, nil

	case "available-system-properties":
		return availableSystemProperties(), true, nil

	case "system-property":
		name := xpath.ToString(arg0(args))
		if err := checkQNameArg(env, name, "XTDE1390"); err != nil {
			return nil, true, err
		}
		var el *xmltree.Node
		if env != nil {
			el = env.el
		}
		uri, local := funcAvailableName(el, name)
		if uri == NS {
			return xsltSystemProperty(local, eng.sheet.feat), true, nil
		}
		return "", true, nil

	case "function-available":
		name := xpath.ToString(arg0(args))
		if err := checkQNameArg(env, name, "XTDE1400"); err != nil {
			return nil, true, err
		}
		hasArity := len(args) > 1
		arity := 0
		if hasArity {
			arity = int(xpath.ToNumber(args[1]))
		}
		return eng.funcAvailable(env, name, arity, hasArity), true, nil

	case "element-available":
		name := xpath.ToString(arg0(args))
		if err := checkQNameArg(env, name, "XTDE1440"); err != nil {
			return nil, true, err
		}
		var el *xmltree.Node
		if env != nil {
			el = env.el
		}
		uri, local := elementAvailableName(el, name)
		return xsltElementAvailable(el, uri, local), true, nil

	case "type-available":
		name := xpath.ToString(arg0(args))
		if err := checkQNameArg(env, name, "XTDE1428"); err != nil {
			return nil, true, err
		}
		var el *xmltree.Node
		if env != nil {
			el = env.el
		}
		uri, local := resolveAvailableName(el, name, defaultNamespace(el))
		return typeAvailable(el, uri, local), true, nil

	case "unparsed-entity-uri", "unparsed-entity-public-id":
		notInDoc := "XTDE1370"
		if local == "unparsed-entity-public-id" {
			notInDoc = "XTDE1380"
		}
		var node *xmltree.Node
		if len(args) > 1 {
			ns, _ := xpath.ToNodeSet(args[1])
			node = ns[0]
		} else if node, err = xpath.FocusNode(ctx); err != nil {
			return nil, true, err
		}
		root := xdmRoot(node)
		if root == nil || root.Kind != xmltree.KindDocument {
			return nil, true, errAt(nil, "err:%s: %s() requires the context node's tree to be rooted in a document node", notInDoc, local)
		}
		ent, ok := root.Unparsed()[xpath.ToString(arg0(args))]
		if !ok {
			// No such unparsed entity: the zero-length string (never an error).
			if local == "unparsed-entity-uri" {
				return xpath.NewAnyURI(""), true, nil
			}
			return "", true, nil
		}
		if local == "unparsed-entity-public-id" {
			return ent.PublicID, true, nil
		}
		// The system identifier is resolved against the base URI of the
		// document in which the entity was declared, and the result is typed
		// xs:anyURI (unparsed-entity-11).
		uri := ent.SystemID
		if abs, err := xpath.ResolveURIRef(uri, xpath.NodeBaseURI(root, ctx.StaticBase())); err == nil && abs != "" {
			uri = abs
		}
		return xpath.NewAnyURI(uri), true, nil

	case "stream-available":
		// This engine never streams (documented design choice), but
		// fn:stream-available is a required function on every processor and
		// its contract is about the DOCUMENT, not about whether this
		// processor would use streaming: true when the resource can be
		// retrieved and begins as well-formed XML — a truncated document
		// (stream-available-004) or one with two top-level elements
		// (stream-available-005) still starts streamably, while a missing
		// file (001), a non-XML file (003) or one that is nothing but a DTD
		// (006) does not.
		if eng.resolver == nil {
			return false, true, nil
		}
		uri := xpath.ToString(arg0(args))
		if uri == "" {
			return false, true, nil
		}
		if env != nil && env.el != nil {
			if abs, err := xpath.ResolveURIRef(uri, xpath.NodeBaseURI(env.el, "")); err == nil && abs != "" {
				uri = abs
			}
		}
		text, ok := eng.resolver.ResolveText(uri)
		if !ok {
			return false, true, nil
		}
		return startsWithXMLElement(text), true, nil
	}
	return nil, false, nil
}

// startsWithXMLElement reports whether s, after its XML prolog (BOM,
// whitespace, XML declaration, processing instructions, comments and a
// DOCTYPE declaration with any internal subset), begins with an element start
// tag. It deliberately inspects only the prolog: whether the REST of the
// document is well-formed is exactly what a streaming processor cannot know
// up front, and fn:stream-available must not pretend otherwise.
func startsWithXMLElement(s string) bool {
	s = strings.TrimPrefix(s, "\ufeff")
	i := 0
	for {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		if i >= len(s) || s[i] != '<' {
			return false
		}
		switch {
		case strings.HasPrefix(s[i:], "<?"):
			j := strings.Index(s[i:], "?>")
			if j < 0 {
				return false
			}
			i += j + 2
		case strings.HasPrefix(s[i:], "<!--"):
			j := strings.Index(s[i+4:], "-->")
			if j < 0 {
				return false
			}
			i += 4 + j + 3
		case strings.HasPrefix(s[i:], "<!DOCTYPE"):
			j := skipDoctype(s, i)
			if j < 0 {
				return false
			}
			i = j
		default:
			// An element start tag: "<" followed by a name start character.
			if i+1 >= len(s) {
				return false
			}
			c := s[i+1]
			return c == '_' || c == ':' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
		}
	}
}

// skipDoctype returns the index just past the DOCTYPE declaration beginning at
// s[i], including any bracketed internal subset, or -1 if it is unterminated.
func skipDoctype(s string, i int) int {
	depth := 0
	for ; i < len(s); i++ {
		switch s[i] {
		case '[':
			depth++
		case ']':
			depth--
		case '>':
			if depth <= 0 {
				return i + 1
			}
		}
	}
	return -1
}

// checkQNameArg validates a QName-valued function argument (lexical form and
// prefix binding), raising the given dynamic error code.
func checkQNameArg(env *evalEnv, name, code string) error {
	if !isLexicalQName(name) {
		return errAt(nil, "err:%s: %q is not a valid QName", code, name)
	}
	if env != nil && env.el != nil {
		if err := checkPrefixBound(env.el, name); err != nil {
			return errAt(nil, "err:%s: unbound prefix in %q", code, name)
		}
	}
	return nil
}

func arg0(args []xpath.Object) xpath.Object {
	if len(args) > 0 {
		return args[0]
	}
	return ""
}

// plainKeyName reports a key name whose expanded form is itself: no prefix
// (no colon), not a braced EQName (no "Q{" start) and nothing for
// resolveQName's whitespace trim to remove — its first and last bytes are
// ASCII and not space. clarkName(resolveQName(el, lex)) is then lex for any
// el, so the resolution is skipped for it; anything else goes through the
// resolution as before.
func plainKeyName(lex string) bool {
	if lex == "" || strings.IndexByte(lex, ':') >= 0 || strings.HasPrefix(lex, "Q{") {
		return false
	}
	f, l := lex[0], lex[len(lex)-1]
	return f > ' ' && f < 0x80 && l > ' ' && l < 0x80
}

func argN(args []xpath.Object, i int) xpath.Object {
	if i < len(args) {
		return args[i]
	}
	return ""
}

func dedupNodes(ns xpath.NodeSet) xpath.NodeSet { return ns.Unique() }

// callUserFunc invokes a compiled xsl:function. Arguments are bound positionally
// to the declared params; the body is evaluated to a value (a leading
// xsl:sequence/xsl:value-of yields its raw value, otherwise the body's text).
func (eng *engine) callUserFunc(fd *FuncDef, args []xpath.Object, env *evalEnv) (xpath.Object, bool, error) {
	if fd.visibility == "abstract" {
		// XTDE3052: an abstract component of a used package declares a
		// signature but no implementation — a using package must override it
		// before it can ever actually be CALLED (use-package-295: the
		// override never happens, and the call is reached only through
		// another function, so this can only be caught here, dynamically,
		// not by the static XTSE3080 checks, checkPackage and
		// checkOwnAbstract).
		return nil, true, errAt(fd.el, "err:XTDE3052: function %s#%d is abstract and has no implementation", clarkName(fd.name), len(fd.params))
	}
	// Everything the call changes on the engine is undone here, after the
	// body (callUserFuncBody) returns, with no defer: a panic ends the run
	// at the facade's recover and the engine is never read again. The scope
	// and tunnel state is undone only once it has been set (st.entered).
	eng.depth++
	eng.funcDepth++
	var st userCallState
	v, confident, err := eng.callUserFuncBody(fd, args, env, &st)
	eng.depth--
	eng.funcDepth--
	if st.entered {
		eng.tunnel = st.prevTunnel
		// The body's frame (its parameters and locals) is kept for the next
		// call when no function item can be holding it.
		if len(eng.scopes) > 0 {
			eng.recycleFrame(eng.scopes[0], st.gen)
		}
		eng.leaveScopes(st.callerScopes, st.own)
	}
	return v, confident, err
}

// userCallState is what callUserFuncBody changed on the engine, for
// callUserFunc to undo.
type userCallState struct {
	entered      bool
	callerScopes []*scopeFrame
	own          bool
	gen          uint64
	prevTunnel   map[string]xpath.Object
}

// callUserFuncBody is callUserFunc between the depth counts: it binds the
// parameters in a scope of its own and evaluates the body; st records the
// state it switched.
func (eng *engine) callUserFuncBody(fd *FuncDef, args []xpath.Object, env *evalEnv, st *userCallState) (xpath.Object, bool, error) {
	if eng.tooDeep() {
		return nil, true, errAt(fd.el, "err:XPDY0130: function recursion too deep (possible non-terminating stylesheet)")
	}
	// A function declared new-each-time="no" / cache="yes" is a pure function
	// of its arguments, so each distinct argument tuple is evaluated once and
	// the RESULT ITSELF is reused — which is what makes repeated calls deliver
	// the same node identities (function-1025/1026) and what makes a naively
	// exponential recursion finish at all (function-1031's fib(92)).
	key, memoOK := "", false
	var held []*xmltree.Node
	if fd.memoize {
		// The function gets the arguments as its parameters declare them: two
		// nodes with one text are the same xs:string.
		for i := range min(len(args), len(fd.params)) {
			v, err := eng.convertArg(fd, i, args[i])
			if err != nil {
				return nil, true, err
			}
			args[i] = v
		}
		if key, held, memoOK = funcMemoKey(fd, args); memoOK {
			if hit, ok := eng.funcMemo[key]; ok {
				return hit.val, hit.confident, nil
			}
		}
	}
	// A function body is lexically scoped (XSLT 3.0 §9.10): it sees the global
	// variables, its own parameters and its own locals — NOT the local
	// variables of whatever happens to be calling it. The scope stack is the
	// dynamic call chain, so run the body on a stack of its own.
	st.callerScopes = eng.scopes
	eng.scopes, st.own = eng.calleeScopes(st.callerScopes)
	eng.pushScope()
	st.gen = eng.captureGen
	// Calling a stylesheet function establishes a fresh, EMPTY tunnel
	// parameter set: unlike xsl:call-template/apply-templates (which forward
	// the ambient tunnel set unless a NEW one is supplied), a function
	// invocation is fully isolated from whatever tunnel context happens to
	// be active at its call site (tunnel-0113: an apply-templates further
	// out supplies tunnel param "par"="abc", but a nested xsl:call-template
	// inside a function body — with no with-param of its own — must see the
	// CALLED template's own default "123", not "abc" leaking through).
	st.prevTunnel = eng.tunnel
	eng.tunnel = nil
	st.entered = true
	if err := eng.bindArgs(fd, args); err != nil {
		return nil, true, err
	}
	// A stylesheet function call establishes a context with NO context item
	// (unless a future xsl:context-item/use="required" feature says
	// otherwise) — it does not inherit the caller's context node
	// (error-XPDY0002c/d, error-1270a/b: key()/"."/count(//*) used inside a
	// function body with no supplied context is XPDY0002).
	r := rt{noFocus: true}
	// XSLT §15.2: the set of captured substrings is part of the dynamic
	// context and is reset to an EMPTY sequence when a stylesheet function is
	// evaluated, so regex-group() inside a function called from an
	// xsl:matching-substring returns "" rather than the caller's groups
	// (analyze-string-034/076/077).
	savedGroups := eng.regexGroups
	eng.regexGroups = nil
	// XSLT 2.0 erratum XT.E19: the CURRENT MODE is likewise not part of a
	// stylesheet function's dynamic context — mode="#current" inside a
	// function body means the unnamed mode, not the mode the caller happened
	// to be running in (mode-1401).
	savedMode := eng.curMode
	eng.curMode = fd.unnamed
	// The current template rule is cleared inside xsl:function (XSLT 3.0
	// §6.8), so xsl:next-match / xsl:apply-imports in a function body is
	// XTDE0560 rather than a continuation of the caller's rule.
	savedApply := eng.applyStack
	eng.applyStack = nil
	// So are the current group and the current grouping key (§14.2.1, §14.2.2:
	// a function call "sets the current group to absent").
	savedGroupOK := eng.curGroupOK
	eng.curGroupOK = false
	var result xpath.Object
	var err error
	if fd.tail {
		result, err = eng.evalTailBody(fd, r, st)
	} else {
		result, err = eng.evalFuncBody(fd, r)
	}
	eng.curGroupOK = savedGroupOK
	eng.applyStack = savedApply
	eng.curMode = savedMode
	eng.regexGroups = savedGroups
	if err != nil {
		return nil, true, err
	}
	if fd.as != "" {
		// If the as attribute of xsl:function is specified, the sequence
		// constructor's result is converted to the required type using the
		// function conversion rules; it is a type error (XTTE0780) if this
		// conversion fails (as-0113/0136/0146).
		cv, ok := eng.coerceAs(fd.as, result, fd.el)
		if ok {
			result = cv
		} else {
			return nil, true, errAt(fd.el, "err:XTTE0780: result of function %s does not match declared return type %q: it is %s", funcLabel(fd), fd.as, xpath.DescribeValue(result))
		}
	}
	if memoOK {
		if eng.funcMemo == nil {
			eng.funcMemo = map[string]memoResult{}
		}
		eng.funcMemo[key] = memoResult{val: result, confident: true, held: held}
	}
	return result, true, nil
}

// bindArgs binds the parameters of fd, converted to their declared types as
// convertArg does it (written out: a call per argument costs 0.5 % of a call).
func (eng *engine) bindArgs(fd *FuncDef, args []xpath.Object) error {
	for i, p := range fd.params {
		var v xpath.Object = ""
		if i < len(args) {
			v = args[i]
		}
		if p.as != "" && !fd.memoize { // (else callUserFuncBody has converted it)
			cv, ok := eng.coerceAs(p.as, v, p.el)
			if !ok {
				return argError(fd, i, v)
			}
			v = cv
		}
		if nd, bare := v.(*xmltree.Node); bare {
			v = xpath.NodeSet{nd} // (xpath's evalNodeArg)
		}
		eng.bindVar(p.name, v)
	}
	return nil
}

// convertArg converts v, argument i of fd, to the parameter's declared @as type
// under the function-conversion rules (e.g. xs:anyURI → xs:string, numeric
// promotion) — function-1015. A supplied value the conversion rules cannot
// reconcile with the declared type is an error as in any function call (XSLT
// 3.0 §10.3.2 refers to XPath): XPTY0004 (function-1019: 'banana' passed where
// xs:integer is declared), or that of the atomization or cast that failed. The
// rules are those without XPath 1.0 compatibility mode, also for a call written
// where that mode is on (§10.3.2).
func (eng *engine) convertArg(fd *FuncDef, i int, v xpath.Object) (xpath.Object, error) {
	p := fd.params[i]
	if p.as != "" {
		cv, ok := eng.coerceAs(p.as, v, p.el)
		if !ok {
			return nil, argError(fd, i, v)
		}
		v = cv
	}
	if nd, bare := v.(*xmltree.Node); bare {
		v = xpath.NodeSet{nd} // (xpath's evalNodeArg)
	}
	return v, nil
}

// argError is the error of v, argument i of fd, that does not convert to the
// parameter's type. (Its place is that of the call, where the argument comes from.)
func argError(fd *FuncDef, i int, v xpath.Object) error {
	p := fd.params[i]
	return xpath.DeclaredTypeError(p.as, v, asTypeCtx(p.el),
		fmt.Sprintf("%s(): argument %d ($%s) does not match its declared type %q: it is %s", funcLabel(fd), i+1, p.name.Local, p.as, xpath.DescribeValue(v)))
}

// evalFuncBody computes the raw (pre-@as-conversion) value of an xsl:function
// body: a leading xsl:sequence/xsl:value-of yields its raw value directly,
// otherwise the body's constructed content.
func (eng *engine) evalFuncBody(fd *FuncDef, r rt) (result xpath.Object, err error) {
	// An xsl:function body runs in TEMPORARY OUTPUT STATE: it is not writing a
	// result document, so fn:current-output-uri() is the empty sequence there
	// (current-output-uri-005/008). The general path below increments this too;
	// the counter is a depth, so the overlap is harmless — but the fast paths
	// that return early were previously not covered at all. Restored without
	// a defer (a panic ends the run).
	eng.tempOutputDepth++
	result, err = eng.evalFuncBodyRaw(fd, r)
	eng.tempOutputDepth--
	return result, err
}

// evalFuncBodyRaw is evalFuncBody inside the temporary-output count.
func (eng *engine) evalFuncBodyRaw(fd *FuncDef, r rt) (result xpath.Object, err error) {
	var made xpath.Object // a valued body's value that has to go through the tree
	if fd.shape != listNone && !disableValueBody {
		v, err := eng.bodyValue(fd.body, r, fd.asString, fd.shape)
		if err != nil {
			return nil, err
		}
		if v == nil {
			v = xpath.Sequence{}
		}
		if !fd.wantsNodes || allTreeNodes(v) {
			return v, nil
		}
		made = v
	}
	if len(fd.body) == 1 && made == nil {
		switch b := fd.body[0].(type) {
		case *sequenceInstr:
			if b.sel != nil { // body (content) form falls through to general handling
				if err := eng.enterCall(); err != nil {
					return nil, err
				}
				if b.tail != 0 {
					return eng.evalTailSequence(b, r)
				}
				v, err := eng.eval(b.sel, b.el, r)
				if err != nil {
					eng.errAtElement(err, b.el)
				}
				return v, err
			}
		case *valueOf:
			if b.sel == nil { // body (content) form falls through to general handling
				break
			}
			s, err := eng.valueOfString(b, r)
			if err != nil {
				eng.errAtElement(err, b.el)
				return nil, err
			}
			if fd.as != "" && !xpath.SeqTypeWantsNodes(fd.as) {
				// xsl:value-of constructs a TEXT NODE, whose atomized value is
				// xs:untypedAtomic — not the concrete xs:string a bare Go
				// string is otherwise treated as (itemAtomType) — so a
				// non-node-kind declared type (item(), an atomic type, …)
				// still gets the untypedAtomic->target cast (function
				// conversion rules) instead of an XSstring mismatch (as-0146:
				// as="xs:nonPositiveInteger" over <xsl:value-of
				// select="xs:nonPositiveInteger(...)"/>).
				return xpath.NewUntyped(s), nil
			}
			// A node-kind target (text()/node()), or none, needs an actual text node —
			// xsl:value-of always constructs exactly one (avt-1205: as="text()*").
			t := textNode(s, b.doe)
			xmltree.AssignOrder(t)
			return xpath.NodeSet{t}, nil
		case *evEvaluate:
			// A function body that is a single xsl:evaluate returns the
			// dynamic expression's SEQUENCE (evaluate-028/029).
			v, err := b.value(eng, r)
			if err != nil {
				eng.errAtElement(err, b.el)
			}
			return v, err
		case *performSort:
			// xsl:perform-sort's result is a SEQUENCE, and a function whose
			// whole body is one such instruction returns exactly that — not
			// the flat string the general tree-construction path below would
			// make of a purely atomic result (namespace-2401: a sort helper
			// over in-scope-prefixes() feeding xsl:value-of/@separator).
			nodes, err := psInput(b, eng, r)
			if err != nil {
				return nil, err
			}
			if len(b.sorts) > 0 {
				if nodes, err = eng.sortNodes(nodes, b.sorts, b.el, r); err != nil {
					return nil, err
				}
			}
			items := make([]xpath.Item, 0, len(nodes))
			for _, nd := range nodes {
				if nd.Kind == xmltree.KindText && nd.Atomic() {
					// A synthetic wrapper stands in for an atomic item; hand
					// back the atomic value it represents.
					if at, aerr := xpath.Atomize(xpath.NodeSet{nd}); aerr == nil && len(at) == 1 {
						items = append(items, at[0])
						continue
					}
				}
				items = append(items, nd)
			}
			return xpath.FromItems(items), nil
		case *wherePopulated:
			// xsl:where-populated's result is well-defined and precisely
			// computed by its own exec (itemPopulated's doc comment) —
			// unlike the general multi-instruction path below, it never
			// under-reports the true shape of its result, so a function
			// whose whole body is one xsl:where-populated is just as
			// "confident" as the xsl:sequence/xsl:perform-sort cases above:
			// an empty result here genuinely IS the empty sequence, and
			// @as="element()" (etc) enforcement in callUserFunc must see it
			// (where-populated-coco-102: XTTE0780 when the wrapped element
			// this drops as unpopulated was the function's only possible
			// result).
			frag := &xmltree.Node{Kind: xmltree.KindDocument}
			frag.SetNoAtomicMerge(true)
			frag.SetKeepDocItems(true)
			frag.SetEphemeral(true)
			if err := b.exec(eng, r, frag); err != nil {
				return nil, err
			}
			// Give this now-finalized temporary tree real document-order
			// numbering (xmltree.AssignOrder's doc comment), the same
			// treatment an xsl:variable's RTF gets at transform.go:2139 —
			// a function's returned value is just as reachable as a
			// standalone sequence a caller may later sort/union/compare.
			numberValue(frag)
			return fragAsSequence(frag), nil
		}
	}
	// General case: an xsl:function body is a sequence constructor. When it
	// constructs real markup (elements, comments, PIs, attributes, namespace
	// nodes) the function's value must be that SEQUENCE, preserving node
	// identity, so a caller can path-step off the result (copy-3702: a body
	// of xsl:copy-of followed by a conditional xsl:sequence must return the
	// copied element(s), not their concatenated string-value).
	//
	// But every atomic-valued sequence constructor item (xsl:value-of,
	// xsl:sequence select="'x'", a literal expand-text {..}) is ALSO built by
	// appending a synthetic text node — execution has no other way to place
	// an atomic value into a tree — and once several such items are baked
	// into frag.Children as separate nodes, re-embedding them elsewhere via
	// deepCopyInto (a NODE copy) permanently loses the "adjacent atomics get
	// a space separator" rule that appendAtomicText applies only to genuine
	// atomic items (seqtor-024/030/031/033: several sequence/text items,
	// none of them real markup, must still join with the customary spaces).
	// So: only switch to the sequence form when frag actually contains
	// structure beyond plain text — otherwise keep the flat string-value
	// this always returned, which is exactly the pre-existing, correct
	// behavior for a purely atomic-valued function body. This construction
	// is unaffected by @as (a multi-instruction body's own item/merge
	// semantics come first); @as is enforced afterward, in callUserFunc, by
	// converting whatever value this produces.
	// XSLT 3.0 "temporary output state" (5.7.1): evaluating an xsl:function's
	// body forbids xsl:result-document (err:XTDE1480 — result-document-1142).
	// KeepDocItems: true so a document-node item constructed in the body
	// (e.g. xsl:copy-of over document(...)) stays one document-node() item
	// instead of flattening into its children (as-0136: my:func2()
	// as="document-node()*" tested with "instance of document-node()").
	//
	// wantsNodes gates NoAtomicMerge: a node-kind @as (text()/node()) still
	// needs the OLD eager space-merge-during-construction behavior, since its
	// own branch below reads frag.StringValue() directly (avt-1205,
	// static-032, copy-4802 — see that branch's comment). Every other case
	// keeps each instruction's atomic-valued contribution a separate item
	// during construction (mirroring sequenceFromBody, used for an
	// @as-typed xsl:variable/param/template body — sequence-0101: three
	// xsl:text items must atomize to 3 distinct items, not merge into one).
	// A caller re-embedding a multi-item result via ITS OWN xsl:sequence
	// re-applies the identical adjacent-atomics-get-a-space rule at ITS
	// construction site, so a purely-atomic recursive function whose result
	// is immediately re-embedded (seqtor-031/033) still serializes with
	// exactly the same spacing as when this function merged eagerly — the
	// merge is just deferred to wherever the sequence actually needs to
	// become text, instead of baked in prematurely and losing discreteness
	// along the way (function-0701: a declared as="xs:integer*" body mixing
	// a leading non-content xsl:variable with a multi-item xsl:sequence tail
	// must not silently collapse to one joined string).
	wantsNodes := fd.wantsNodes
	frag := xmltree.NewItemCollector()
	if wantsNodes {
		frag.SetNoAtomicMerge(false)
	}
	eng.tempOutputDepth++
	if made != nil {
		err = eng.emitSequenceValueRef(made, frag)
	} else {
		err = eng.execSequence(fd.body, r, frag)
	}
	eng.tempOutputDepth--
	if err != nil {
		return nil, err
	}
	// Same treatment as xsl:variable's RTF (transform.go:2139): once this
	// tree is finished it is an independently-reachable value, so it needs
	// real document-order numbering before any later union/sort/compare of
	// the returned nodes — see xmltree.AssignOrder's doc comment.
	numberValue(frag)
	if fragHasMarkup(frag) {
		// (The nodes of the sequence are parentless, as in every other collector.)
		frag.SetNoAtomicMerge(true)
		return fnUntypeAtomics(fragAsSequence(frag)), nil
	}
	if len(frag.Children) == 0 {
		// A body that constructed NOTHING (e.g. xsl:copy-of over an empty
		// select, with no further content) is the empty SEQUENCE — zero
		// items — not a one-item empty string (copy-3702: this exact case
		// is what a recursive helper call returns on its terminating branch,
		// and a caller re-embedding it via xsl:sequence must see zero items
		// contributed, not a spurious empty text node).
		return xpath.EmptySequence, nil
	}
	if fd.as == "" && len(frag.Children) == 1 &&
		frag.Children[0].Kind == xmltree.KindText && !frag.Children[0].Atomic() {
		// A body that is exactly one literal text node or text value template
		// CONSTRUCTS a text node, and with no declared @as the function's
		// result is the sequence the body constructed — so it must stay a node
		// (cvt-030 asserts f:sum(1,2) instance of text()), not be flattened to
		// the Go string below. The !Atomic guard is load-bearing: an atomic
		// value produced by xsl:value-of / xsl:sequence is modelled as a
		// SYNTHETIC text node (Node.Atomic), and those keep the long-standing
		// flat-string treatment.
		return xpath.NodeSet{frag.Children[0]}, nil
	}
	if wantsNodes {
		// A node-kind declared type (text()/node()) needs an actual text
		// NODE, not a bare string — but still merging every text-producing
		// instruction's contribution the same way frag.StringValue() below
		// always has (avt-1205: as="text()*" over <xsl:text/>[<xsl:value-of/
		// >]<xsl:text/> must read back as "[N]", not just its first
		// constituent node's value; static-032: a leaf xsl:value-of inside
		// xsl:choose under as="text()"). A
		// leaf of copy-4802's recursive identity-transform helper can
		// legitimately need >1 item here (its xsl:copy of a document node
		// flattens instead of yielding one wrapped document-node item).
		return xpath.NodeSet{textNode(frag.StringValue(), false)}, nil
	}
	if len(frag.Children) > 1 {
		// Genuinely multiple discrete atomic items (NoAtomicMerge kept them
		// apart during construction) — return the actual sequence, each item
		// independently typed/atomizable, not a single joined string.
		return fragAsSequence(frag), nil
	}
	if ch := frag.Children[0]; xpath.IsTypeAnnotated(ch) || ch.RealItem() != nil {
		if it, ok := xpath.TypedTextItem(ch); ok {
			// An atomic item the construction stamped with its original type:
			// hand back the VALUE, not the text node standing in for it. An
			// xsl:function body of xsl:try select="false()" must return the
			// xs:boolean false — as a node it would have an effective boolean
			// value of TRUE (higher-order-functions-067).
			return xpath.FromItems([]xpath.Item{it}), nil
		}
		// ONE item, but one whose real XDM identity the construction recorded
		// (a type annotation, or a carried map/array/function): flattening it
		// to a string would discard that. A body of xsl:try select="false()"
		// must return the xs:boolean false, not the xs:untypedAtomic "false"
		// whose effective boolean value is TRUE
		// (higher-order-functions-067). Untyped text content — the ordinary
		// case — still takes the string path below.
		return fragAsSequence(frag), nil
	}
	s := frag.StringValue()
	if fd.as != "" {
		// This flat string is RTF/text CONTENT (no real markup), whose XDM
		// type is xs:untypedAtomic — not the concrete xs:string a bare Go
		// string is otherwise treated as (itemAtomType) — so a declared
		// non-node return type still gets the untypedAtomic->target cast
		// (function conversion rules), not a spurious XSstring mismatch
		// (function-1001: a recursive xsl:choose/xsl:sequence body declared
		// as="xs:integer").
		return xpath.NewUntyped(s), nil
	}
	return s, nil
}

// fragHasMarkup reports whether frag's constructed content includes anything
// beyond plain text nodes: attributes, namespace nodes, or an
// element/comment/PI child — i.e. real markup whose node identity a caller
// might need, as opposed to a sequence of purely atomic-valued items.
func fragHasMarkup(frag *xmltree.Node) bool {
	if len(frag.Attrs) > 0 || len(frag.NSDecls()) > 0 {
		return true
	}
	for _, c := range frag.Children {
		if c.Kind != xmltree.KindText {
			return true
		}
		if _, ok := c.RealItem().(*xmltree.Node); ok {
			// A node xsl:sequence contributed by reference (see
			// emitSequenceValueOpts) is markup, whatever its kind: the
			// result must go through fragAsSequence, which hands back the
			// node itself (function-1201's nine sorted @author attributes).
			return true
		}
	}
	return false
}

// xsltSigSrc declares the XSLT-defined functions in the standard function
// namespace that are not part of the core F&O catalog tracked by package
// xpath (current, document, key, …), in the notation of that package's
// builtinCatalogSrc. callFunc checks their arguments by the function
// conversion rules (XPath 3.1 §3.1.5.2) like any other built-in, and the
// arities drive fn:function-available's arity-qualified form. A function
// registered in xsltFuncs, or named in a case of callFunc, needs a line here
// (TestXSLTFunctionCatalogComplete).
const xsltSigSrc = `
fn:current() as item()
fn:document($uri-sequence as item()*) as node()*
fn:document($uri-sequence as item()*, $base-node as node()) as node()*
fn:key($key-name as xs:string, $key-value as xs:anyAtomicType*) as node()*
fn:key($key-name as xs:string, $key-value as xs:anyAtomicType*, $top as node()) as node()*
fn:current-output-uri() as xs:anyURI?
fn:copy-of() as item()*
fn:copy-of($input as item()*) as item()*
fn:snapshot() as item()*
fn:snapshot($input as item()*) as item()*
fn:system-property($property-name as xs:string) as xs:string
fn:function-available($function-name as xs:string) as xs:boolean
fn:function-available($function-name as xs:string, $arity as xs:integer) as xs:boolean
fn:element-available($element-name as xs:string) as xs:boolean
fn:type-available($type-name as xs:string) as xs:boolean
fn:current-group() as item()*
fn:current-grouping-key() as xs:anyAtomicType*
fn:current-merge-group() as item()*
fn:current-merge-group($source-name as xs:string) as item()*
fn:current-merge-key() as xs:anyAtomicType*
fn:regex-group($group-number as xs:integer) as xs:string
fn:stream-available($uri as xs:string?) as xs:boolean
fn:accumulator-before($name as xs:string) as item()*
fn:accumulator-after($name as xs:string) as item()*
fn:unparsed-entity-uri($entity-name as xs:string) as xs:anyURI
fn:unparsed-entity-uri($entity-name as xs:string, $doc as node()) as xs:anyURI
fn:unparsed-entity-public-id($entity-name as xs:string) as xs:string
fn:unparsed-entity-public-id($entity-name as xs:string, $doc as node()) as xs:string
fn:available-system-properties() as xs:QName*
`

// xsltSigs is xsltSigSrc, parsed.
var xsltSigs = xpath.LazySigCatalog(xsltSigSrc)

// xsltExtraArity is the [min,max] arity of each function in xsltSigSrc.
var xsltExtraArity = sync.OnceValue(func() map[string][2]int {
	ranges := xsltSigs.ArityRanges()
	ranges["transform"] = [2]int{1, 1} // fn_transform.go
	return ranges
})

// elementAvailableExtra names XSLT elements this processor implements that
// have no entry in xsltElemSpecs (whose purpose is STATIC validation, which
// these do not currently get) but which fn:element-available must still report
// as available — catalog-006 scans every stylesheet in the suite and asserts
// element-available() is true for every XSLT element they use.
var elementAvailableExtra = map[string]bool{
	"merge-source": true,
}

// xsltDynamicCallable lists the XSLT-defined functions in the standard function
// namespace that may be obtained as a FUNCTION ITEM (fn:function-lookup, a
// named-function reference) and called dynamically. It is deliberately a small
// allowlist rather than all of xsltExtraArity: most XSLT-defined functions read
// the XSLT focus (current(), current-group(), regex-group(), accumulator-*, …)
// and calling those other than directly is itself a dynamic error — XTDE1360
// and friends (error-1360b) — which the generic named-function fallback in
// xpath already reports correctly.
var xsltDynamicCallable = map[string]bool{
	"available-system-properties": true,
	// fn:system-property reads only the STATIC context (the stylesheet element
	// whose namespace bindings resolve its QName argument), not the XSLT
	// focus, so the rationale above for keeping this list short does not apply
	// to it — it is callable dynamically (system-property-024).
	"system-property": true,
}

// HostFuncArity implements xpath.HostFuncCatalog: it declares the XSLT-defined
// additions to the standard function namespace that fn:function-lookup and a
// named-function reference may build a function item for
// (available-system-properties-001/002).
func (e *evalEnv) HostFuncArity(uri, local string) (int, int, bool) {
	if uri != xpathFunctionsNS || !xsltDynamicCallable[local] {
		return 0, 0, false
	}
	if r, ok := xsltExtraArity()[local]; ok {
		return r[0], r[1], true
	}
	return 0, 0, false
}

// xsltSystemPropertyNames lists every system property this processor reports a
// value for, in the order fn:available-system-properties returns them. It MUST
// stay in step with xsltSystemProperty: available-system-properties-014..028
// check that system-property() gives a value for each name listed here.
var xsltSystemPropertyNames = []string{
	"version", "vendor", "vendor-url", "product-name", "product-version",
	"is-schema-aware", "supports-serialization",
	"supports-backwards-compatibility", "supports-namespace-axis",
	"supports-streaming", "supports-dynamic-evaluation",
	"supports-higher-order-functions", "xpath-version", "xsd-version",
}

// availableSystemProperties builds the fn:available-system-properties() result:
// one xs:QName per property, all in the XSLT namespace.
func availableSystemProperties() xpath.Object {
	seq := make(xpath.Sequence, 0, len(xsltSystemPropertyNames))
	for _, n := range xsltSystemPropertyNames {
		seq = append(seq, xpath.NewQName(xmltree.Name{Space: NS, Local: n, Prefix: "xsl"}))
	}
	return seq
}

// funcAvailableName resolves the lexical/EQName $name argument of
// fn:function-available (and the static-context use-when analog) to its
// expanded (uri, local) form: a braced Q{uri}local carries its own
// namespace; a prefixed name resolves through el's in-scope namespaces (a
// prefix rebound to some OTHER uri therefore does not match the real
// function namespace, function-available-1006); an unprefixed name defaults
// to the standard function namespace, matching how an unprefixed function
// call itself resolves (function-available-0801/1015).
func funcAvailableName(el *xmltree.Node, name string) (uri, local string) {
	return resolveAvailableName(el, name, xpathFunctionsNS)
}

// xsltElementAvailable answers element-available for a resolved name, written on
// el. xsl:import-schema is available exactly when the stylesheet claims
// schema-awareness, as system-property('xsl:is-schema-aware') says (catalog-006).
func xsltElementAvailable(el *xmltree.Node, uri, local string) bool {
	if uri == exslNS {
		return local == "document"
	}
	if uri != NS {
		return false
	}
	if local == "import-schema" {
		return featuresAt(el).SchemaAware
	}
	_, known := xsltElemSpecs[local]
	return known || elementAvailableExtra[local]
}

// elementAvailableName is funcAvailableName's analog for fn:element-available:
// an unprefixed name is in the default namespace of el, none included.
func elementAvailableName(el *xmltree.Node, name string) (uri, local string) {
	return resolveAvailableName(el, name, defaultNamespace(el))
}

// defaultNamespace is the one an unprefixed name in the argument of
// element-available and type-available is in (XSLT 3.0 §24.2.2, §24.3.1).
func defaultNamespace(el *xmltree.Node) string {
	if el == nil {
		return ""
	}
	uri, _ := el.LookupPrefix("")
	return uri
}

// resolveAvailableName is the shared QName-resolution logic behind
// fn:function-available/fn:element-available's $name argument: a braced
// Q{uri}local carries its own namespace (including an explicitly EMPTY one,
// Q{}local — function-0303's a10); a prefixed name resolves through el's
// in-scope namespaces (a prefix rebound to some OTHER uri does not match);
// an unprefixed name defaults to defaultNS.
func resolveAvailableName(el *xmltree.Node, name, defaultNS string) (uri, local string) {
	name = xmltree.TrimSpace(name)
	if u, l, ok := bracedEQName(name); ok {
		return u, l
	}
	prefix := ""
	if i := strings.IndexByte(name, ':'); i >= 0 {
		prefix, local = name[:i], name[i+1:]
	} else {
		local = name
	}
	if prefix == "" {
		return defaultNS, local
	}
	if el != nil {
		if u, ok := el.LookupPrefix(prefix); ok {
			return u, local
		}
	}
	return "", local
}

// stdFuncAvailable answers fn:function-available for a resolved (uri, local)
// name against the XSLT-extras catalog and package xpath's F&O/map/array/xs
// catalog — no user-defined xsl:function lookup (callers with a compiled
// stylesheet check eng.sheet.functions first).
func stdFuncAvailable(uri, local string, arity int, hasArity bool) bool {
	if uri == exslNS {
		return hostExtension(uri, local, -1) && (!hasArity || arity == 1)
	}
	if uri == xpathFunctionsNS {
		if r, ok := xsltExtraArity()[local]; ok {
			return !hasArity || (arity >= r[0] && arity <= r[1])
		}
	}
	if uri == xsNS {
		// Abstract XSD types have no constructor function, even though
		// AtomTypeByName recognizes them for casting/instance-of purposes
		// (function-available-1016).
		switch local {
		case "anyType", "anySimpleType", "anyAtomicType", "NOTATION":
			return false
		}
	}
	if !hasArity {
		_, _, known := xpath.StdFuncArity(uri, local)
		return known
	}
	return xpath.StdArityOK(uri, local, arity)
}

// funcAvailable implements fn:function-available($name) and
// fn:function-available($name, $arity) (XSLT 3.0 §18.1.1): whether a
// function of that name — user-declared xsl:function (each arity an
// independent overload, function-1002), or standard — can be called, at any
// arity or (if $arity is given) at exactly that arity.
func (eng *engine) funcAvailable(env *evalEnv, name string, arity int, hasArity bool) bool {
	var el *xmltree.Node
	if env != nil {
		el = env.el
	}
	uri, local := funcAvailableName(el, name)
	if uri == NS {
		return false // xsl:original has no name at run time (§3.5.3.4)
	}
	if uri != xsNS && (!hasArity || arity == 1) && schemaConstructor(el, uri, local) {
		return true
	}
	p := eng.sheet.pkgAt(el)
	if hasArity {
		fd, ok := eng.sheet.funcFor(el, uri, local, arity)
		if p != nil && p.id != "" {
			// What a using package overrides is not considered, as for function-lookup.
			fd = p.lookupFunc[funcRef{uri, local, arity}]
			ok = fd != nil
		}
		if ok {
			return fd.visibility != "abstract" // (§3.5.3.6)
		}
	} else if p != nil {
		funcs := p.funcs
		if p.id != "" {
			funcs = p.lookupFunc
		}
		for ref, fd := range funcs {
			if ref.uri == uri && ref.local == local && fd.visibility != "abstract" {
				return true
			}
		}
	} else {
		want := clark(uri, local)
		for _, fd := range eng.sheet.functions {
			if clarkName(fd.name) == want {
				return true
			}
		}
	}
	return stdFuncAvailable(uri, local, arity, hasArity)
}

// schemaConstructor reports whether a simple type of the schemas imported for el has
// that name: it has a constructor function of one argument (XPath 3.1 §3.18.5).
func schemaConstructor(el *xmltree.Node, uri, local string) bool {
	is := schemaForElement(el)
	if is == nil {
		return false
	}
	t, ok := is.sch.TypeByName(uri, local)
	return ok && !t.Complex
}

// nodeInSubtree reports whether n is top or a descendant of top (attributes
// count via their owner element).
// keyScopeMin is the length of an entry list from which key() searches it for
// the part below its third argument.
const keyScopeMin = 32

// keyScope returns the nodes of list, an entry list of a key's index, that
// are top or below it; ok is false when the list cannot be searched.
func (eng *engine) keyScope(list []*xmltree.Node, top *xmltree.Node) (part xpath.NodeSet, ok bool) {
	ks := eng.keyState()
	ascending, seen := ks.ascending[&list[0]]
	if !seen {
		if ks.ascending == nil {
			ks.ascending = map[**xmltree.Node]bool{}
		}
		ascending = xmltree.Ascending(list)
		ks.ascending[&list[0]] = ascending
	}
	if !ascending || top.Tree() != list[0].Tree() {
		return nil, false
	}
	lo := sort.Search(len(list), func(i int) bool { return list[i].Order() >= top.Order() })
	// (The search for the end asks each node it looks at for its ancestors:
	// those below top come first.)
	n := sort.Search(len(list)-lo, func(i int) bool { return !nodeInSubtree(list[lo+i], top) })
	return xpath.NodeSet(list[lo : lo+n : lo+n]), true
}

func nodeInSubtree(n, top *xmltree.Node) bool {
	for cur := n; cur != nil; cur = cur.Parent {
		if cur == top {
			return true
		}
	}
	return false
}

// appendDocResult adds a document() result to out: the document node itself,
// or — when the URI carried a fragment identifier — the element that fragment
// identifies. An unresolvable fragment contributes nothing (it is not an
// error: id-001's document('#non-existent', /)).
// reSchemePointer matches an XPointer scheme-based pointer: one or more
// SchemeName(SchemeData) parts, such as element(/1/2) or xpointer(id('a')).
var reSchemePointer = lazyre.New(`^(\s*[\pL_][\pL\pN_.:\-]*\(.*\)\s*)+$`)

// checkXMLFragment implements the syntax half of XTDE1160 for the XML media
// types this processor reads: a fragment identifier of an XML resource is an
// XPointer (RFC 7303 §5), i.e. either a shorthand pointer — which must be an
// NCName — or scheme-based. Anything else "does not conform to the rules for
// fragment identifiers for that media type" (XSLT 3.0 §20.1): error-1160a's
// #123456789 starts with a digit. A well-formed pointer that selects nothing
// is not an error; the REC lets a fragment select "zero or more nodes".
func checkXMLFragment(frag string) error {
	if frag == "" || isNCName(frag) || reSchemePointer().MatchString(frag) {
		return nil
	}
	return errAt(nil, "err:XTDE1160: the fragment identifier %q is not a valid XPointer for an XML resource", frag)
}

func appendDocResult(out xpath.NodeSet, d *xmltree.Node, frag string) xpath.NodeSet {
	if frag == "" {
		return append(out, d)
	}
	if el := elementWithID(d, frag); el != nil {
		return append(out, el)
	}
	return out
}

// elementWithID finds the element in a tree whose ID-typed attribute (a DTD
// ATTLIST ID, or xml:id, or — for schema-less documents — one literally named
// "id") has the given value.
func elementWithID(n *xmltree.Node, id string) *xmltree.Node {
	if n.Kind == xmltree.KindElement {
		for _, a := range n.Attrs {
			if a.Value != id {
				continue
			}
			if a.IDKind() == xmltree.IDKindID ||
				(a.Space() == xmlURI && a.Local() == "id") ||
				(a.Space() == "" && a.Local() == "id") {
				return n
			}
		}
	}
	for _, ch := range n.Children {
		if m := elementWithID(ch, id); m != nil {
			return m
		}
	}
	return nil
}

// typeAvailable implements fn:type-available: true exactly for the names in the
// in-scope schema components.
//
// XSLT 3.0 §3.15 makes EVERY processor — basic or schema-aware — carry all of
// XSD part 2's built-in types, so the schema-awareness claim does not narrow
// this set; that is a change from XSLT 2.0 §3.13, where a basic processor had
// only the primitives (minus xs:NOTATION) plus xs:integer, and it is why the
// case pinning the 2.0 rule (type-available-0148: xs:int/xs:NCName/xs:ID/...
// false) is declared spec="XSLT20" exactly rather than "XSLT20+". What the
// claim adds is the other half of §3.15: the user-defined types an
// xsl:import-schema brings in, consulted last — after every built-in has been
// tried — through the components in scope for el's own module.
//
// xs:dateTimeStamp is XSD 1.1-only and this processor reports XSD 1.1
// (type-available-0151a).
func typeAvailable(el *xmltree.Node, uri, local string) bool {
	if uri != "http://www.w3.org/2001/XMLSchema" {
		if is := schemaForElement(el); is != nil {
			_, ok := is.sch.TypeByName(uri, local)
			return ok
		}
		return false
	}
	switch local {
	case "anyType", "untyped", "anySimpleType", "anyAtomicType":
		return true
	case "dateTimeStamp", "error":
		// Both XSD 1.1 additions are implemented (XSdateTimeStamp; the
		// xs:error constructor), and XSD 1.1 is what this processor
		// declares (type-available-0151a).
		return true
	}
	if _, ok := xpath.AtomTypeByName(local); ok {
		return true
	}
	// The built-in list types are types, too (XSLT 3.0 §3.14), of which
	// AtomTypeByName knows the atomic ones only.
	switch local {
	case "NMTOKENS", "IDREFS", "ENTITIES":
		return true
	}
	return false
}

// xsltSystemProperty returns the value of a standard XSLT system property
// (XSLT 3.0 §18.1.1), reflecting this engine's actual capabilities:
// backwards-compatibility, schema-awareness and streaming all report what the
// HOST says it is presenting (SetBackwardsCompatible / SetSchemaAware /
// SetStreamingClaim); everything else in the XSLT 3.0 / XPath 3.1 feature set
// (HOF, dynamic evaluation via xsl:evaluate, serialization, the namespace::
// axis) is implemented. An unknown name is the zero-length string.
func xsltSystemProperty(local string, f Features) string {
	switch local {
	case "version":
		return "3.0"
	case "vendor", "product-name":
		return "go-xslt"
	case "vendor-url":
		return "https://github.com/"
	case "product-version":
		return "1.0"
	case "is-schema-aware":
		// What the HOST says it is presenting — see SetSchemaAware
		// (schema_property.go). Default "no", which is also what the engine
		// can back up today.
		if f.SchemaAware {
			return "yes"
		}
		return "no"
	case "supports-serialization", "supports-namespace-axis",
		"supports-dynamic-evaluation", "supports-higher-order-functions":
		return "yes"
	case "supports-backwards-compatibility":
		// What the HOST says it is presenting — see SetBackwardsCompatible
		// (backcompat_property.go). Default "no" (system-property-019a);
		// "yes" once a run claims it (system-property-019).
		if f.BackwardsCompatible {
			return "yes"
		}
		return "no"
	case "supports-streaming":
		// "yes" unless the HOST says it is presenting a non-streaming
		// processor — see SetStreamingClaim (stream_property.go) for why this
		// is not tied to strmEnforce.
		if f.StreamingClaim {
			return "yes"
		}
		return "no"
	case "xpath-version":
		return "3.1"
	case "xsd-version":
		// The built-in datatypes (xs:dateTimeStamp among them) and the
		// schemas of xsl:import-schema are those of XSD 1.1.
		return "1.1"
	}
	return ""
}

// xdmRoot is rootOfNode restricted to the XDM tree a node actually belongs to.
// An @as-typed variable/function body collects its items under a synthetic
// document node (NoAtomicMerge) that is an implementation artifact, not part
// of any XDM tree: a parentless element constructed there has ITSELF as the
// root of its tree, so unparsed-entity-uri() over it is XTDE1370/1380
// (error-1370b/1380b) rather than a lookup in a non-existent document.
func xdmRoot(n *xmltree.Node) *xmltree.Node {
	for n != nil && n.Parent != nil {
		if n.Parent.Kind == xmltree.KindDocument && n.Parent.NoAtomicMerge() {
			return n
		}
		n = n.Parent
	}
	return n
}

// copyForFunc is the copy fn:copy-of or fn:snapshot (fn) makes of one node.
func (eng *engine) copyForFunc(nd *xmltree.Node, fn string) (*xmltree.Node, error) {
	// XTTE0950: copying an ATTRIBUTE with namespace-sensitive content
	// (a typed value of xs:QName/xs:NOTATION, or a type derived from
	// one) without its parent element loses the very bindings the
	// value's prefix resolves through. fn:copy-of preserves types, so
	// the rule's "validation='preserve'" precondition always holds
	// here (copy-of-009).
	if nd.Kind == xmltree.KindAttribute && nsSensitiveNode(nd) {
		return nil, errAt(nil,
			"err:XTTE0950: fn:%s cannot copy the attribute %s, whose content is namespace-sensitive, without its parent element",
			fn, nd.Local())
	}
	var cp *xmltree.Node
	if fn == "snapshot" {
		cp = snapshotNode(nd)
	} else {
		cp = cloneNode(nd)
	}
	materializeInScopeNS(cp, nd)
	if fn != "snapshot" {
		// A detached fn:copy-of copy is a tree of its own, and until it
		// is stamped it has none: every node in it keeps the zero order
		// and the zero tree id, so two unrelated copies compare EQUAL in
		// document order and all of them sort ahead of every real tree
		// (whose ids start at 1). That is what put the copies before the
		// variable's nodes in "$insertion union copy-of(...)". Stamping
		// it as a constructed tree puts it after every retrieved one
		// and, among constructed trees, in creation order — the ordering
		// xmltree's ephemeralTreeBit already defines. Marking the root
		// Ephemeral is what selects that half: the only other reader of
		// the flag, fn:document-uri, returns early for anything but a
		// document node, and a copied DOCUMENT node is already marked by
		// cloneNode.
		//
		// fn:snapshot is excluded because snapshotNode numbers the whole
		// snapshot — the copied node PLUS the ancestor spine it rebuilds
		// — from that spine's own root. Re-stamping from the returned
		// node would renumber its subtree alone and split one tree in
		// two, which snapshot-0112 catches by checking that every node
		// in a snapshot has a distinct generate-id().
		cp.SetEphemeral(true)
		xmltree.AssignOrder(cp)
	}
	// fn:copy-of and fn:snapshot both PRESERVE accumulator values
	// (XSLT 3.0 §18.2.4, accumulator-046/047).
	eng.recordAccOrigin(cp, nd)
	return cp, nil
}

// snapshotNode implements fn:snapshot for a single node: a deep copy of the
// node (attributes, namespaces, descendants) that is ALSO re-attached under
// shallow copies of its ancestors — each ancestor copied with its own
// attributes and namespace declarations but none of its other children. The
// result therefore keeps a usable ancestor/root axis, which is exactly what
// distinguishes fn:snapshot from fn:copy-of (snapshot-0101b: snapshot(/*) has
// a parent; snapshot-0108: the snapshot of a grandchild has 2 ancestors).
//
// The walk stops at the node's effective root: a scratch NoAtomicMerge
// document collector holding an @as-typed sequence is not part of the tree in
// the XSLT data model, so it never appears in the spine.
// materializeInScopeNS writes onto an element COPY the namespace bindings it
// used to inherit from ancestors it no longer has. In XDM every element carries
// a namespace node per IN-SCOPE binding, not just per declaration, so a copy
// that keeps only the source's own xmlns attributes has silently lost part of
// the node it claims to be a copy of (sf-copy-of-021, sf-snapshot-0321: the
// copied gml:description must still report all 8 prefixes of the CityGML root).
// The node's own declarations win, and a prefix rebound to "" by the source is
// not resurrected.
func materializeInScopeNS(cp, src *xmltree.Node) {
	if cp == nil || src == nil || cp.Kind != xmltree.KindElement || src.Kind != xmltree.KindElement {
		return
	}
	declared := false
	for p := src; p != nil && !declared; p = p.Parent {
		declared = p.NSAbove() || len(p.NSDecls()) > 0
	}
	if !declared {
		return
	}
	// Only the copy's OWN declarations count as present. fn:snapshot rebuilds
	// the ancestor spine, so most bindings are also reachable through it — but
	// the copy is a value that can be emitted on its own (xsl:sequence copies
	// the node, not its ancestors), and then only what it declares itself
	// survives (sf-snapshot-0321).
	have := map[string]string{}
	for _, ns := range cp.NSDecls() {
		have[ns.Local()] = ns.Value
	}
	want := src.InScopeNamespaces()
	prefixes := make([]string, 0, len(want))
	for prefix := range want {
		prefixes = append(prefixes, prefix)
	}
	sort.Strings(prefixes) // a map's order would make the output non-deterministic
	for _, prefix := range prefixes {
		uri := want[prefix]
		if uri == "" || have[prefix] == uri {
			continue
		}
		if _, bound := have[prefix]; bound {
			continue // the copy rebinds this prefix itself; that binding wins
		}
		cp.AddNS(&xmltree.Node{Kind: xmltree.KindNamespace, NameRef: &xmltree.Name{Local: prefix}, Value: uri, Parent: cp})
	}
}

func snapshotNode(n *xmltree.Node) *xmltree.Node {
	var room [16]*xmltree.Node
	anc := room[:0]
	size := copySizeHint(n, 64)
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Kind == xmltree.KindDocument && p.NoAtomicMerge() {
			break
		}
		anc = append(anc, p)
		size += 1 + len(p.Attrs)
		if p.Kind != xmltree.KindElement && p.Kind != xmltree.KindDocument {
			break
		}
	}
	// anc is innermost-first; build outermost-first. snapRoot keeps the
	// OUTERMOST copy so the finished snapshot tree can be numbered in document
	// order: every node in it is freshly built (cloneNode/NewElement/SetAttr),
	// so without that they all share index 0 and generate-id() — which is
	// (tree identity, document order) — reports the same id for every node in
	// the snapshot (snapshot-0112 checks exactly that they are all distinct).
	var parent, snapRoot *xmltree.Node
	var alloc xmltree.NodeAlloc
	alloc.Reserve(size)
	for i := len(anc) - 1; i >= 0; i-- {
		a := anc[i]
		var c *xmltree.Node
		switch a.Kind {
		case xmltree.KindDocument:
			c = alloc.New()
			c.Kind = xmltree.KindDocument
			c.SetBase(xpath.NodeBaseURI(a, ""))
			c.SetEphemeral(true)
			mergeUnparsed(c, a)
		case xmltree.KindElement:
			c = alloc.New()
			c.Kind, c.NameRef = xmltree.KindElement, a.NameRef
			xmltree.CopyTypeInfo(c, a)
			if !c.ShareNSOf(a) {
				for _, ns := range a.NSDecls() {
					c.AddNS(&xmltree.Node{Kind: xmltree.KindNamespace, NameRef: ns.NameRef, Value: ns.Value, Parent: c})
				}
			}
			c.Attrs = alloc.List(len(a.Attrs))
			for _, at := range a.Attrs {
				xmltree.CopyTypeInfo(c.SetAttrFrom(&alloc, at.NameRef, at.Value), at)
			}
			c.SetBase(a.Base())
		default:
			continue
		}
		if parent != nil {
			parent.Children = alloc.List(1)
			parent.Append(c)
		}
		parent = c
		if snapRoot == nil {
			snapRoot = c
		}
	}
	copyN := cloneNodeIn(n, &alloc)
	if parent == nil {
		xmltree.AssignOrder(copyN)
		return copyN
	}
	defer xmltree.AssignOrder(snapRoot)
	switch copyN.Kind {
	case xmltree.KindAttribute:
		// copyN is cloneNode's copy, so it already carries the source's type
		// information; the node that ends up IN the snapshot is the one SetAttr
		// owns, which has to carry it too.
		xmltree.CopyTypeInfo(parent.SetAttrRef(copyN.NameRef, copyN.Value), copyN)
		for _, at := range parent.Attrs {
			if at.QName() == copyN.QName() {
				return at
			}
		}
		return copyN
	case xmltree.KindNamespace:
		// The copied parent already carries its own namespace declarations;
		// a prefix among them is that node, not a second declaration
		// (snapshot-0102a deep-equals the snapshot's root against the spec's
		// own graft-based implementation, which declares each prefix once).
		for _, ns := range parent.OwnNSDecls() {
			if ns.Local() == copyN.Local() {
				return ns
			}
		}
		nsn := &xmltree.Node{Kind: xmltree.KindNamespace, NameRef: copyN.NameRef, Value: copyN.Value, Parent: parent}
		parent.AddNS(nsn)
		return nsn
	default:
		parent.Children = alloc.List(1)
		parent.Append(copyN)
		return copyN
	}
}

// memoResult is one cached xsl:function result (see FuncDef.memoize).
type memoResult struct {
	val       xpath.Object
	confident bool
	held      []*xmltree.Node // the nodes its key names (memoKey.held)
}

// memoKey builds the cache key for one call of a memoizable function: the
// declaration's identity plus every argument's value, so that two calls have
// one key only where their arguments are identical in the sense of F&O 3.1
// §1.7.4 — atomic values by type and value, nodes by identity, and maps and
// arrays entry by entry. The last two are written out only for a function
// that must be deterministic (new-each-time="no"): cache="yes" alone is a
// hint, and the key of a large map costs more than it may save. ok=false
// means "do not memoize this call".
type memoKey struct {
	b    strings.Builder
	deep bool
	// held are the nodes the key names by address: whoever stores the key
	// keeps them, so that no other node can get one of the addresses.
	held []*xmltree.Node
}

func funcMemoKey(fd *FuncDef, args []xpath.Object) (key string, held []*xmltree.Node, ok bool) {
	k := memoKey{deep: fd.deterministic}
	fmt.Fprintf(&k.b, "%p", fd)
	for _, a := range args {
		if !k.value(a) {
			return "", nil, false
		}
	}
	return k.b.String(), k.held, true
}

func (k *memoKey) value(o xpath.Object) bool {
	k.b.WriteByte('(')
	for _, it := range xpath.Items(o) {
		if !k.item(it) {
			return false
		}
	}
	k.b.WriteByte(')')
	return true
}

func (k *memoKey) item(it xpath.Item) bool {
	switch v := it.(type) {
	case *xmltree.Node:
		if v.Atomic() || v.RealItem() != nil || v.Root().Streamed() {
			return false // no node of a finished tree
		}
		if v.Kind == xmltree.KindNamespace && v.Parent != nil {
			// A namespace node is made each time it is selected.
			k.held = append(k.held, v.Parent)
			fmt.Fprintf(&k.b, "n%p:%d:%s", v.Parent, len(v.Local()), v.Local())
			return true
		}
		k.held = append(k.held, v)
		fmt.Fprintf(&k.b, "@%p", v)
	case *xpath.Map:
		if !k.deep {
			return false
		}
		// The order of the entries says nothing.
		entries := make([]string, 0, v.Size())
		ok := true
		v.Range(func(key xpath.Item, val xpath.Object) bool {
			e := memoKey{deep: true}
			ok = e.item(key) && e.value(val)
			entries = append(entries, e.b.String())
			k.held = append(k.held, e.held...)
			return ok
		})
		if !ok {
			return false
		}
		sort.Strings(entries)
		k.b.WriteString("{" + strings.Join(entries, "") + "}")
	case *xpath.Array:
		if !k.deep {
			return false
		}
		k.b.WriteByte('[')
		for _, m := range v.Members() {
			if !k.value(m) {
				return false
			}
		}
		k.b.WriteByte(']')
	case *xpath.Function:
		return false // whether two are equivalent is not known
	default:
		tag, _ := xpath.ItemAtomTypeTag(it)
		// The value as it is written, not as eq compares it: a function may
		// tell two equal dates with other timezones apart.
		s := xpath.ToString(it)
		if a, ok := it.(*xpath.Atomic); ok && (a.T == xpath.XSqname || a.T == xpath.XSnotation) {
			s += " " + xpath.KeyString(it)
		}
		fmt.Fprintf(&k.b, "%d:%d:%s", tag, len(s), s)
	}
	return true
}

// fnUntypeAtomics restores the real atomic value of every item a construction
// recorded as a type-annotated text node. A body that ALSO built markup returns
// a node set, so without this an atomic item keeps travelling as a node — and a
// node's effective boolean value is unconditionally true, which hides the
// FORG0006 a mixed atomic-then-node sequence owes (sf-boolean-120/sf-not-120).
// The single-item and multi-item no-markup paths below already do this; only
// the markup path did not.
func fnUntypeAtomics(o xpath.Object) xpath.Object {
	if ns, ok := o.(xpath.NodeSet); ok {
		// Only a text node can stand for an atomic value.
		i := 0
		for i < len(ns) && ns[i] != nil && ns[i].Kind != xmltree.KindText {
			i++
		}
		if i == len(ns) {
			return o
		}
	}
	items := xpath.Items(o)
	out := make([]xpath.Item, 0, len(items))
	changed := false
	for _, it := range items {
		if n, ok := it.(*xmltree.Node); ok {
			if a, ok := xpath.TypedTextItem(n); ok {
				out = append(out, a)
				changed = true
				continue
			}
		}
		out = append(out, it)
	}
	if !changed {
		return o
	}
	return xpath.FromItems(out)
}

package xslt

import (
	"fmt"
	"strings"
	"time"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// This file implements XSLT 3.0 conditional inclusion: static parameters
// (xsl:param static="yes") and the use-when attribute. use-when expressions are
// evaluated at compile time in the *static context* — static parameters,
// in-scope namespaces, and a few static functions; there is no source document
// or context item. An element whose use-when is false is removed from the
// stylesheet tree before compilation, exactly as if it had not been written.

// staticEnv resolves variables/namespaces/functions for a static expression.
type staticEnv struct {
	el     *xmltree.Node
	params map[string]xpath.Object
	// resolver serves fn:doc/fn:unparsed-text in a static expression — a
	// shadow attribute may read the stylesheet back with doc('')
	// (package-version-011). nil is fine: fn:doc then reports FODC0002.
	resolver xpath.ResourceResolver
	// interrupt ends an evaluation when the compile is cancelled; may be nil.
	interrupt func() error
	// now is the current time of all static expressions (§9.7: one execution scope).
	now time.Time
	// unset, when non-nil, names static parameters with no known value: they
	// resolve as UNBOUND (an error) rather than as the empty string, so a
	// shadow attribute that depends on one is left unexpanded instead of
	// silently collapsing to "" (see evalStaticAVT).
	unset map[string]bool
	// sawUnset records that an unset static parameter was actually referenced.
	sawUnset bool
}

func (e *staticEnv) ResolveNS(prefix string) (string, bool) {
	if prefix == "" {
		return "", true
	}
	return e.el.LookupPrefix(prefix)
}

func (e *staticEnv) ResolveVar(prefix, local string) (xpath.Object, bool) {
	uri := ""
	if strings.HasPrefix(prefix, "Q{") && strings.HasSuffix(prefix, "}") {
		uri = prefix[2 : len(prefix)-1] // $Q{uri}local, as in evalEnv.ResolveVar
	} else if prefix != "" {
		uri, _ = e.el.LookupPrefix(prefix)
	}
	key := clark(uri, local)
	if e.unset != nil && e.unset[key] {
		e.sawUnset = true
		return nil, false
	}
	v, ok := e.params[key]
	return v, ok
}

func (e *staticEnv) ResolveFunc(prefix, local string, args []xpath.Object, _ *xpath.Context) (xpath.Object, bool, error) {
	if prefix != "" {
		return nil, false, nil
	}
	switch local {
	case "system-property":
		name := xpath.ToString(arg0(args))
		if err := checkQNameArg(&evalEnv{el: e.el}, name, "XTDE1390"); err != nil {
			return nil, true, err
		}
		uri, local := resolveAvailableName(e.el, name, "")
		return staticSystemProperty(uri, local, featuresAt(e.el)), true, nil
	case "function-available":
		name := xpath.ToString(arg0(args))
		if err := checkQNameArg(&evalEnv{el: e.el}, name, "XTDE1400"); err != nil {
			return nil, true, err
		}
		hasArity := len(args) > 1
		arity := 0
		if hasArity {
			arity = int(xpath.ToNumber(args[1]))
		}
		uri, local := funcAvailableName(e.el, name)
		if uri == xpathFunctionsNS && !staticContextXSLTFuncs[local] {
			// The STATIC context of a use-when expression contains the F&O
			// function library plus exactly four XSLT-defined functions
			// (XSLT 3.0 §3.9.1). Every other XSLT-defined function needs a
			// dynamic XSLT context that does not exist yet at this point, so
			// it is NOT available — use-when-0407a expects current(), key(),
			// unparsed-entity-uri() and unparsed-entity-public-id() to report
			// false here while still being available at run time (fn:generate-id
			// reports true because it is a genuine F&O 3.0 function, which is
			// what the StdFuncArity check below distinguishes).
			if _, xsltOnly := xsltExtraArity()[local]; xsltOnly {
				if _, _, known := xpath.StdFuncArity(uri, local); !known {
					return false, true, nil
				}
			}
		}
		return stdFuncAvailable(uri, local, arity, hasArity), true, nil
	case "element-available":
		// Only the XSLT instructions this processor implements are
		// available; an extension namespace it knows nothing about is not
		// (use-when-0108's vendor extension instruction, use-when-0214's t:values-of).
		name := xpath.ToString(arg0(args))
		if err := checkQNameArg(&evalEnv{el: e.el}, name, "XTDE1440"); err != nil {
			return nil, true, err
		}
		uri, local := elementAvailableName(e.el, name)
		return xsltElementAvailable(e.el, uri, local), true, nil
	case "type-available":
		name := xpath.ToString(arg0(args))
		if err := checkQNameArg(&evalEnv{el: e.el}, name, "XTDE1428"); err != nil {
			return nil, true, err
		}
		uri, local := resolveAvailableName(e.el, name, defaultNamespace(e.el))
		// A static expression is evaluated before any xsl:import-schema has been
		// compiled, so only the built-in types can be in scope here.
		return typeAvailable(e.el, uri, local), true, nil
	case "available-system-properties":
		return availableSystemProperties(), true, nil
	case "transform":
		// fn:transform is available in the static context too: a static
		// variable may run a transformation to decide what the stylesheet
		// should contain (transform-004).
		// The static context has no compiled stylesheet to carry the host's
		// package registry, so package-based invocation is unavailable here.
		opts, oerr := xfOptsArg(args)
		if oerr != nil {
			return nil, true, oerr
		}
		v, err := xfRun(opts, xfHost{baseURI: xpath.NodeBaseURI(e.el, ""), resolver: e.resolver})
		return v, true, err
	}
	return nil, false, nil
}

// checkNames reports the first name of a static expression that is not in its
// static context (XSLT 3.0 §9.7), also in a part that is never evaluated: a
// variable that is not static or is declared later, a function that is neither
// XPath's nor one of the five of XSLT's, an unbound prefix. In forwards compatible
// processing it is an error only where it is evaluated (§3.10).
func (e *staticEnv) checkNames(uses []xpath.NameUse) error {
	if len(uses) == 0 || inForwardsCompatScope(e.el) {
		return nil
	}
	for _, u := range uses {
		uri := ""
		switch {
		case u.Prefix == "":
			if u.Kind == xpath.UseFunc {
				uri = xpathFunctionsNS
			}
		case strings.HasPrefix(u.Prefix, "Q{"):
			uri = u.Prefix[2 : len(u.Prefix)-1]
		case u.Prefix == "xml":
			uri = "http://www.w3.org/XML/1998/namespace"
		default:
			var ok bool
			if uri, ok = e.el.LookupPrefix(u.Prefix); !ok && (u.Kind == xpath.UseFunc || u.Kind == xpath.UseType || u.Kind == xpath.UseNodeType) {
				uri, ok = xpath.FunctionNamespace(u.Prefix)
			}
			if !ok {
				return fmt.Errorf("err:XPST0081: the prefix %q has no namespace binding", u.Prefix)
			}
		}
		switch u.Kind {
		case xpath.UseNodeType:
			if u.Prefix == "" {
				uri = xpathDefaultNS(e.el)
			}
			if err := xpath.NodeTypeError(u, uri); err != nil {
				return err
			}
		case xpath.UseType:
			if uri != xsNS {
				return fmt.Errorf("err:XPST0051: there is no type %s in a static expression", u)
			}
		case xpath.UseVar:
			key := clark(uri, u.Local)
			if _, ok := e.params[key]; !ok && !e.unset[key] {
				return fmt.Errorf("err:XPST0008: there is no static variable $%s before this expression", u)
			}
		case xpath.UseFunc:
			u.Rebind(uri)
			if _, _, ok := xpath.StandardFunction(uri, u.Local, u.Arity); ok {
				continue
			}
			if _, ok := xsltSigs.Has(u.Local, u.Arity); !ok || uri != xpathFunctionsNS || !staticContextXSLTFuncs[u.Local] {
				return fmt.Errorf("err:XPST0017: there is no function %s#%d in the context of a static expression", u, u.Arity)
			}
		}
	}
	return nil
}

// evalBool is the effective boolean value of expr, a use-when expression.
func (e *staticEnv) evalBool(expr string) (bool, error) {
	v, err := e.eval(expr)
	if err != nil {
		return false, err
	}
	return xpath.EffectiveBoolErr(v)
}

func (e *staticEnv) eval(expr string) (xpath.Object, error) {
	var u xpath.NameUses
	p, err := xpath.ParseNames(expr, nil, &u)
	if err != nil {
		return nil, err
	}
	if err := e.checkNames(u.List); err != nil {
		return nil, err
	}
	// A static expression has NO context item at all — referring to "."
	// (or position()/last()) is an error, not a silent empty sequence
	// (use-when-0123) — and its static base URI is that of the module the
	// attribute appears in (use-when-0119's static-base-uri()).
	return p.Eval(&xpath.Context{
		Vars: e, NS: e, Funcs: e,
		DefaultElemNS: xpathDefaultNS(e.el),
		BaseURI:       xpath.NodeBaseURI(e.el, ""),
		Resolver:      e.resolver,
		// doc('')/document('') in a static expression names the module the
		// expression is written in, exactly as at run time. Without this the
		// resolver is asked to RETRIEVE the stylesheet from disk, which fails
		// for a module compiled from text and is wrong even when it succeeds
		// (package-version-011 reads its own xsl:package/@version through a
		// _package-version shadow attribute).
		HomeDoc:   staticHomeDoc(e.el),
		NoFocus:   true,
		Interrupt: e.interrupt,
		Now:       e.now,
	})
}

// HostFuncArity implements xpath.HostFuncCatalog: the functions of XSLT that a static
// expression has (§9.7), for fn:function-lookup and named function references.
func (e *staticEnv) HostFuncArity(uri, local string) (int, int, bool) {
	if uri != xpathFunctionsNS || !staticContextXSLTFuncs[local] {
		return 0, 0, false
	}
	r, ok := xsltExtraArity()[local]
	return r[0], r[1], ok
}

// now is the current time for the static expressions of the stylesheet.
func (c *compiler) now() time.Time {
	if c.started.IsZero() {
		c.started = time.Now().UTC()
	}
	return c.started
}

// staticSystemProperty answers fn:system-property in the static context, with
// the same values the runtime implementation reports.
func staticSystemProperty(uri, local string, f Features) string {
	if uri != NS {
		return ""
	}
	return xsltSystemProperty(local, f)
}

// settleStaticDecl records the value of a static declaration of a stylesheet of one module
// in c.staticDecls, which bindSettledStatic (compile.go) reads: the run then has the value
// the static expressions had. resolveStaticDecls does it for several modules.
func (c *compiler) settleStaticDecl(key string, value xpath.Object, unset bool) {
	if c.staticDecls == nil {
		c.staticDecls = map[string]staticDecl{}
	}
	c.staticDecls[key] = staticDecl{value: value, unset: unset}
}

// applyStatic collects the static parameters declared in root and removes any
// use-when="false" subtree. It is applied to every module (principal + included).
func (c *compiler) applyStatic(root *xmltree.Node, principal bool) error {
	if c.staticParams == nil {
		c.staticParams = map[string]xpath.Object{}
	}
	// Shadow attributes on the module root itself (_version, _package-version,
	// _default-collation, …) cannot depend on static parameters declared inside
	// the module, so they are expanded first; every other element's are
	// expanded just before that element is looked at (below, and in
	// pruneUseWhen), so a shadow AVT may use any static parameter declared
	// EARLIER in document order.
	if err := c.expandShadowAttrs(root); err != nil {
		return err
	}
	// use-when="false" on the PRINCIPAL module's root excludes its children
	// but not the element itself or its attributes (XSLT 3.0 §3.13.1: "If
	// the xsl:package, xsl:stylesheet or xsl:transform element itself is
	// effectively excluded, the effect is to exclude all the children ...
	// but not the xsl:stylesheet or xsl:transform element or its
	// attributes"), so a static error in those attributes is still reported
	// (use-when-0227). Nothing is declared before the root, so no static
	// variable of the module is in scope for its use-when.
	if uw, ok := useWhenAttr(root); ok && principal {
		env := &staticEnv{el: root, params: c.staticParams, resolver: c.staticResolver(), interrupt: c.interrupt, now: c.now()}
		use, err := env.evalBool(uw)
		if err != nil {
			return errAt(root, "use-when: %v", err)
		}
		if !use {
			root.Children = nil
			// The module list compile validates is reached through a
			// module's children, of which there are none now: check the
			// element itself here.
			return validateTree(root)
		}
	}
	// In the principal module every other top-level element's use-when (and
	// its subtree) is decided as the walk reaches it, so it sees only the
	// static variables declared BEFORE it: "The static context for evaluation
	// of a static expression only contains those static variables visible
	// within the containing package whose declarations occur prior to the
	// element containing the static expression in stylesheet tree order"
	// (XSLT 3.0 §9.6). A forward reference is then XPST0008 like any other
	// undeclared variable. (When the stylesheet has several modules the
	// cross-module pass, staticdecl.go, has already bound every name, so
	// this only narrows the single-module case.)
	var excluded map[*xmltree.Node]bool
	exclude := func(ch *xmltree.Node) {
		if excluded == nil {
			excluded = map[*xmltree.Node]bool{}
		}
		excluded[ch] = true
	}
	pruneNow := func(ch *xmltree.Node) error {
		if !principal {
			return nil
		}
		keep, err := c.pruneChild(ch)
		if err != nil {
			return err
		}
		if !keep {
			exclude(ch)
		}
		return nil
	}
	for _, ch := range elementChildren(root) {
		if err := c.expandShadowAttrs(ch); err != nil {
			return err
		}
		// Both static parameters and static variables enter the static context.
		if ch.Space() != NS || (ch.Local() != "param" && ch.Local() != "variable") {
			if err := pruneNow(ch); err != nil {
				return err
			}
			continue
		}
		// @static is an XSLT boolean: "yes"/"true"/"1", with surrounding
		// whitespace allowed (use-when-0140 writes static=" 1 ").
		st, _ := ch.AttrLocal("static")
		if !isXSLTTrue(xmltree.TrimSpace(st)) {
			if err := pruneNow(ch); err != nil {
				return err
			}
			continue
		}
		// A static param/variable's own use-when (if present) is evaluated
		// in the static context established by EARLIER declarations only —
		// this element's own binding is NOT yet in c.staticParams at this
		// point, so a self-reference (static-019: use-when="$static-param"
		// on that very declaration) sees it as undefined -> XPST0008,
		// matching the ordinary declaration-order restriction static params
		// already enforce for @select below. A false use-when excludes the
		// declaration entirely (never added to c.staticParams), same as an
		// ordinary element use-when-pruned elsewhere in the tree.
		if uw, ok := useWhenAttr(ch); ok {
			env := &staticEnv{el: ch, params: c.staticParams, resolver: c.staticResolver(), interrupt: c.interrupt, now: c.now()}
			use, err := env.evalBool(uw)
			if err != nil {
				return errAt(ch, "use-when: %v", err)
			}
			if !use {
				exclude(ch)
				continue
			}
		}
		if principal {
			// Its content (use-when-0421: an element excluded by its own
			// use-when) is pruned before the declaration is bound, since a
			// static variable is not in scope within its own declaration.
			if err := c.pruneUseWhen(ch); err != nil {
				return err
			}
		}
		name, _ := ch.AttrLocal("name")
		qn := resolveQName(ch, name)
		key := clark(qn.Space, qn.Local)
		var val xpath.Object = ""
		// A static param/variable with no @select must have EMPTY content
		// (XTSE0010) — see the fuller note at the else branch below. It is a
		// property of the DECLARATION, so it holds whether or not the host
		// supplies a value for it (static-006/006a supply one and still
		// expect XTSE0010).
		if _, hasSel := ch.AttrLocal("select"); !hasSel {
			for _, cc := range ch.Children {
				bad := cc.Kind == xmltree.KindElement ||
					(cc.Kind == xmltree.KindText && xmltree.TrimSpace(cc.Value) != "")
				if bad {
					return errAt(ch, "err:XTSE0010: static xsl:%s %q must not have non-empty content", ch.Local(), name)
				}
			}
		}
		// A host-supplied static parameter value (CompileAtWithStatic)
		// overrides the declaration's own @select — only for xsl:param; a
		// static xsl:variable is never externally settable.
		// A name the cross-module tree-order pass already settled keeps the
		// value (and import precedence) it decided; this per-module walk must
		// not re-bind it out of order (staticdecl.go).
		_, settled := c.staticDecls[key]
		if sel, ok := c.hostStaticSelect(ch, key); ok {
			env := &staticEnv{el: ch, params: c.staticParams, resolver: c.staticResolver(), interrupt: c.interrupt, now: c.now()}
			v, err := env.eval(sel)
			if err != nil {
				return errAt(ch, "static param %s: %v", name, err)
			}
			if !settled {
				cv, cerr := coerceStaticValue(ch, name, v)
				if cerr != nil {
					return cerr
				}
				c.staticParams[key] = cv
				// A single-module stylesheet never runs the cross-module
				// resolveStaticDecls pass (compile.go only calls it when
				// hasSecondaryModules), which is the ONLY other place that
				// populates c.staticDecls — the map bindSettledStatic reads
				// to bind a static="yes" xsl:param's RUNTIME value. Without
				// this, a host-supplied override was seen correctly by every
				// static (use-when/shadow-attribute) evaluation but silently
				// ignored at run time, where $static-param still evaluated
				// the declaration's own @select from scratch
				// (fn-transform-50/51/52).
				c.settleStaticDecl(key, cv, false)
			}
			continue
		}
		if sel, ok := ch.AttrLocal("select"); ok {
			env := &staticEnv{el: ch, params: c.staticParams, resolver: c.staticResolver(), interrupt: c.interrupt, now: c.now()}
			v, err := env.eval(sel)
			if err != nil {
				return errAt(ch, "static %s %s: %v", ch.Local(), name, err)
			}
			cv, cerr := coerceStaticValue(ch, name, v)
			if cerr != nil {
				return cerr
			}
			val = cv
			if !settled {
				// The value is the one of the static expressions also when the
				// stylesheet runs, where the same expression may give another
				// (function-available of a function of the stylesheet, §9.7).
				c.settleStaticDecl(key, cv, false)
			}
		} else {
			// The XTSE0010 "no @select means empty content" check for a
			// static param/variable (unlike a dynamic xsl:param/xsl:variable,
			// its default can only be a static expression — there is no
			// document or context to run a sequence constructor against at
			// compile time; static-006/006a/007/007a) now runs ABOVE, before
			// the host-supplied-value branch, so a host value cannot mask it.
			//
			// No host-supplied value and no declared default: the parameter
			// is UNBOUND rather than the empty string, so a shadow attribute
			// that depends on it is left unexpanded instead of silently
			// collapsing to "" (see evalStaticAVT/staticEnv.unset).
			if !settled {
				if c.staticUnset == nil {
					c.staticUnset = map[string]bool{}
				}
				c.staticUnset[key] = true
			}
		}
		if !settled {
			c.staticParams[key] = val
		}
	}
	// A use-when on an INCLUDED/IMPORTED module's own root element excludes
	// the whole module (use-when-0116); the principal module's is handled
	// above.
	if uw, ok := useWhenAttr(root); ok && !principal {
		env := &staticEnv{el: root, params: c.staticParams, resolver: c.staticResolver(), interrupt: c.interrupt, now: c.now()}
		use, err := env.evalBool(uw)
		if err != nil {
			return errAt(root, "use-when: %v", err)
		}
		if !use {
			root.Children = nil
			return nil
		}
	}
	if principal {
		// Already pruned element by element above.
		if len(excluded) > 0 {
			kept := make([]*xmltree.Node, 0, len(root.Children))
			for _, ch := range root.Children {
				if !excluded[ch] {
					kept = append(kept, ch)
				}
			}
			root.Children = kept
		}
		return nil
	}
	return c.pruneUseWhen(root)
}

// hostStaticSelect returns the host-supplied XPath expression for the static
// parameter declared by el (whose expanded name is key), if any: by the names
// hostParam knows, or by a QName with a prefix that is in scope for el.
func (c *compiler) hostStaticSelect(el *xmltree.Node, key string) (string, bool) {
	if len(c.hostStatic) == 0 || el.Local() != "param" {
		return "", false
	}
	name, _ := el.AttrLocal("name")
	if expr, ok := hostParam(c.hostStatic, resolveQName(el, name)); ok {
		return expr, true
	}
	for hostName, expr := range c.hostStatic {
		if qn := resolveQName(el, hostName); clark(qn.Space, qn.Local) == key {
			return expr, true // written with a prefix
		}
	}
	return "", false
}

// expandShadowAttrs implements XSLT 3.0 §3.9 "shadow attributes" for a SINGLE
// element el (not its descendants — the caller, applyStatic/pruneUseWhen,
// recurses so that each element is expanded just before it is looked at,
// letting a shadow AVT reference any static parameter declared earlier in
// document order): an attribute whose name is an ordinary XSLT attribute name
// prefixed with an underscore (`_name` on an XSLT element, `xsl:_name` on a
// literal result element) holds an attribute value template evaluated in the
// STATIC context — static parameters, in-scope namespaces, the static
// function subset, no context item — whose result supplies the value of the
// corresponding real attribute `name`, replacing any statically-written
// value. It is idempotent (the shadow attribute is kept), so re-running it
// simply recomputes the same value.
func (c *compiler) expandShadowAttrs(el *xmltree.Node) error {
	if el.Kind != xmltree.KindElement {
		return nil
	}
	xsltElem := el.Space() == NS
	// Almost no element has a shadow attribute: find out before copying the
	// attribute list (SetAttr below may append to el.Attrs while it is
	// ranged over, so the copy is only needed when one exists).
	has := false
	for _, a := range el.Attrs {
		if len(a.Local()) >= 2 && a.Local()[0] == '_' {
			has = true
			break
		}
	}
	if !has {
		return nil
	}
	c.shadowSeen = true
	for _, a := range append([]*xmltree.Node(nil), el.Attrs...) {
		if !strings.HasPrefix(a.Local(), "_") || len(a.Local()) < 2 {
			continue
		}
		var target xmltree.Name
		switch {
		case xsltElem && a.Space() == "":
			target = xmltree.Name{Local: a.Local()[1:]}
		case !xsltElem && a.Space() == NS:
			target = xmltree.Name{Space: NS, Local: a.Local()[1:], Prefix: a.Prefix()}
		default:
			continue
		}
		val, expanded, err := c.evalStaticAVT(el, a.Value)
		if err != nil {
			return errAt(el, "shadow attribute %s: %v", a.Local(), err)
		}
		if !expanded {
			// The shadow attribute depends on a static parameter whose value
			// the host never supplied: leave whatever was written statically
			// in place rather than substituting "".
			continue
		}
		el.SetAttr(target, val)
	}
	return nil
}

// evalStaticAVT evaluates an attribute value template in the static context
// of element el (no context item, static parameters only). expanded is false
// only when the AVT references an UNSET static parameter (one with neither a
// host-supplied value nor a declared default) — see staticEnv.unset.
func (c *compiler) evalStaticAVT(el *xmltree.Node, value string) (result string, expanded bool, err error) {
	a, perr := parseAVTFor(el, value)
	if perr != nil {
		return "", false, perr
	}
	if lit, ok := a.isConstant(); ok {
		return lit, true, nil
	}
	env := &staticEnv{el: el, params: c.staticParams, unset: c.staticUnset, resolver: c.staticResolver(), interrupt: c.interrupt, now: c.now()}
	var b strings.Builder
	for _, part := range a.parts {
		if part.expr == nil {
			b.WriteString(part.literal)
			continue
		}
		v, everr := part.expr.Eval(&xpath.Context{
			Vars: env, NS: env, Funcs: env,
			DefaultElemNS: xpathDefaultNS(el),
			BaseURI:       xpath.NodeBaseURI(el, ""),
			Resolver:      env.resolver,
			// doc('') in a shadow attribute names this very module
			// (package-version-011 reads its own xsl:package/@version).
			HomeDoc:   staticHomeDoc(el),
			NoFocus:   true,
			Interrupt: env.interrupt,
			Now:       env.now,
		})
		if everr != nil {
			if env.sawUnset {
				return "", false, nil
			}
			return "", false, everr
		}
		b.WriteString(joinSeq(v, " "))
	}
	return b.String(), true, nil
}

// staticResolver lazily builds the fn:doc/fn:unparsed-text resolver used while
// evaluating static expressions (use-when, static variable selects, shadow
// attributes). It is rooted at the module directory being compiled, so fn:doc
// with an empty URI reads the stylesheet module itself.
func (c *compiler) staticResolver() xpath.ResourceResolver {
	if c.staticRes == nil {
		r := newFileResolver(c.baseDir, nil)
		r.files, r.net = c.files, c.files.Network()
		c.staticRes = r
	}
	return c.staticRes
}

// pruneUseWhen recursively removes element children whose use-when evaluates to
// false in the static context.
func (c *compiler) pruneUseWhen(node *xmltree.Node) error {
	// The survivors are compacted in place: a survivor's new index is never
	// above its old one, and the tree is this compilation's own, so nothing
	// else reads the slice meanwhile. A list no child leaves is untouched
	// (the common case — one allocation per element with children before).
	kept := node.Children[:0]
	for i, ch := range node.Children {
		// A text node (half of a stylesheet's nodes), comment or PI has no
		// use-when and no children: it survives without the two calls.
		keep := true
		if ch.Kind == xmltree.KindElement {
			var err error
			if keep, err = c.pruneChild(ch); err != nil {
				return err
			}
		}
		if keep {
			if len(kept) != i {
				kept = append(kept, ch)
			} else {
				kept = kept[:i+1]
			}
		}
	}
	if len(kept) != len(node.Children) {
		clear(node.Children[len(kept):]) // pruned subtrees become garbage
		node.Children = kept
	}
	return nil
}

// pruneChild is pruneUseWhen for one child: it reports whether ch survives
// its own use-when, and prunes ch's subtree when it does.
func (c *compiler) pruneChild(ch *xmltree.Node) (bool, error) {
	if ch.Kind == xmltree.KindElement {
		// Shadow attributes are expanded before use-when is consulted —
		// _use-when itself is a shadow attribute (shadow-005) — and only
		// for elements that survive, so a shadow AVT inside an excluded
		// subtree is never evaluated. One pass over the attributes finds
		// both whether there is a shadow attribute and the use-when; with
		// a shadow attribute present the use-when is read again after the
		// expansion, which may have produced it.
		hasShadow, ambient, excl, uw, ok := pruneAttrs(ch)
		c.ambientSeen, c.exclSeen = c.ambientSeen || ambient, c.exclSeen || excl || hasShadow
		if hasShadow {
			if err := c.expandShadowAttrs(ch); err != nil {
				return false, err
			}
			uw, ok = useWhenAttr(ch)
		}
		if ok {
			env := &staticEnv{el: ch, params: c.staticParams, resolver: c.staticResolver(), interrupt: c.interrupt, now: c.now()}
			use, err := env.evalBool(uw)
			if err != nil {
				// An XSLT element this version does not recognize, under
				// forwards-compatible processing, is ignored along with
				// its content — so a use-when on it that this version
				// cannot even evaluate (it may call a function only the
				// FUTURE version defines, forwards-008) simply excludes
				// the element instead of failing the compilation. The
				// expression is still evaluated first, since a use-when
				// this version CAN evaluate governs inclusion as usual
				// (version-030's element-available test).
				if ch.Space() == NS && inForwardsCompatScope(ch) {
					if _, known := xsltElemSpecs[ch.Local()]; !known {
						return false, nil
					}
				}
				return false, errAt(ch, "use-when: %v", err)
			}
			if !use {
				return false, nil // excluded from the stylesheet
			}
		}
	}
	if err := c.pruneUseWhen(ch); err != nil {
		return false, err
	}
	return true, nil
}

// evalStaticAVT evaluates s (an attribute's raw text, possibly a text value
// template with {…} sections) in the STATIC context — staticParams only, no
// document, no focus, exactly use-when's own context (staticEnv.eval) —
// reusing the ordinary AVT parser/part model (avt.go) so a shadow attribute
// gets identical {…}/literal-text/escaping handling to any other AVT. Each
// {expr} part's result is stringified the same way a normal (dynamic) AVT
// does (joinSeq with a single-space separator — XSLT 3.0 §5.6.2), so this
// only differs from evalAVT in WHERE the expression is evaluated (statically,
// with no document/focus) and in taking raw text rather than a pre-compiled
// *avt (a shadow attribute's text is read straight off the source tree,
// before the normal compiler ever sees it).
func evalStaticAVT(s string, el *xmltree.Node, staticParams map[string]xpath.Object, res xpath.ResourceResolver) (string, error) {
	a, err := parseAVTFor(el, s)
	if err != nil {
		return "", err
	}
	if lit, ok := a.isConstant(); ok {
		return lit, nil
	}
	env := &staticEnv{el: el, params: staticParams, resolver: res}
	var b strings.Builder
	for _, part := range a.parts {
		if part.expr == nil {
			b.WriteString(part.literal)
			continue
		}
		v, err := part.expr.Eval(&xpath.Context{
			Vars: env, NS: env, Funcs: env,
			DefaultElemNS: xpathDefaultNS(el),
			BaseURI:       xpath.NodeBaseURI(el, ""),
			Resolver:      res,
			HomeDoc:       staticHomeDoc(el),
			NoFocus:       true,
		})
		if err != nil {
			return "", err
		}
		b.WriteString(joinSeq(v, " "))
	}
	return b.String(), nil
}

// resolveShadowAttrs walks the WHOLE subtree rooted at node, resolving every
// "shadow attribute" — XSLT 3.0's mechanism for computing an attribute's
// value from static params where a literal text value template is not
// otherwise permitted (e.g. xsl:value-of/@select is a plain XPath
// expression, never a TVT, so "_select" lets a stylesheet compute that
// expression's TEXT itself, from a static param, instead — the W3C
// xslt30-test suite's own maps-901..907 and date-094/095 test-case
// generators are built entirely on this: one stylesheet, one shadow
// attribute, a different static-param-supplied expression string per test
// case). An unprefixed, no-namespace attribute whose name starts with "_"
// (and is more than just "_") is evaluated as a text value template via
// evalStaticAVT, and its result REPLACES the real attribute (the same name
// with the leading "_" stripped, overwriting any literal same-named
// attribute also present — the two are meant to be mutually exclusive in
// practice); the shadow attribute itself is then removed so ordinary
// static validation/compilation never sees an attribute name it doesn't
// recognize. Must run AFTER every module's static params (staticParams,
// i.e. compiler.staticParams) are fully populated (every module's own
// applyStatic call has already run) but BEFORE static validation
// (validateTree) or normal compilation reads the real attributes.
func resolveShadowAttrs(node *xmltree.Node, staticParams map[string]xpath.Object, res xpath.ResourceResolver) error {
	// Shadow attributes are an XSLT-INSTRUCTION mechanism only — an
	// underscore-prefixed attribute on a literal result element is just an
	// ordinary (if unusually spelled) OUTPUT attribute name, left completely
	// alone (shadow-007: <out _one="1.0" _two="two"/> must serialize with
	// those exact literal names, not have them silently promoted/stripped).
	if node.Kind == xmltree.KindElement && node.Space() == NS {
		var shadows []*xmltree.Node
		isShadow := func(a *xmltree.Node) bool {
			nm := a.NameRef
			return nm != nil && len(nm.Local) > 1 && nm.Local[0] == '_' && nm.Space == ""
		}
		for i, a := range node.Attrs {
			if !isShadow(a) {
				continue
			}
			kept := append(node.Attrs[:0:0], node.Attrs[:i]...)
			for _, a := range node.Attrs[i:] {
				if isShadow(a) {
					shadows = append(shadows, a)
				} else {
					kept = append(kept, a)
				}
			}
			node.Attrs = kept
			break
		}
		for _, a := range shadows {
			real := a.Local()[1:]
			s, err := evalStaticAVT(a.Value, node, staticParams, res)
			if err != nil {
				return errAt(node, "shadow attribute _%s: %v", real, err)
			}
			node.SetAttr(xmltree.Name{Local: real}, s)
		}
	}
	for _, ch := range node.Children {
		if ch.Kind != xmltree.KindElement {
			continue
		}
		if err := resolveShadowAttrs(ch, staticParams, res); err != nil {
			return err
		}
	}
	return nil
}

// useWhenAttr returns the use-when expression of an element: the no-namespace
// "use-when" on XSLT elements, or "xsl:use-when" on literal result elements.
// pruneAttrs reports, in one pass over el's attributes, whether one is a
// shadow attribute (expandShadowAttrs' test), whether one may be of those that
// scanStaticAttrs looks for, or names prefixes (excl), and the use-when attribute (useWhenAttr's: the
// first of its name).
func pruneAttrs(el *xmltree.Node) (hasShadow, ambient, excl bool, useWhen string, ok bool) {
	xsltElem := el.Space() == NS
	for _, a := range el.Attrs {
		nm := a.NameRef
		if nm == nil || len(nm.Local) < 2 {
			continue
		}
		switch nm.Local[0] {
		case '_':
			hasShadow = true
		case 'u':
			if !ok && nm.Local == "use-when" && (xsltElem && nm.Space == "" || !xsltElem && nm.Space == NS) {
				useWhen, ok = a.Value, true
			}
		case 'e':
			excl = excl || nm.Local == "exclude-result-prefixes" || nm.Local == "extension-element-prefixes"
		case 'x', 'd', 'v', 'b':
			ambient = ambient || isAmbientName(nm.Local)
		}
	}
	return
}

// isAmbientName reports whether local is the name of an attribute that
// scanStaticAttrs looks for.
func isAmbientName(local string) bool {
	switch local {
	case "xpath-default-namespace", "base", "default-collation", "version":
		return true
	}
	return false
}

func useWhenAttr(el *xmltree.Node) (string, bool) {
	if el.Space() == NS {
		return el.AttrLocal("use-when")
	}
	return el.Attr(NS, "use-when")
}

// staticContextXSLTFuncs are the XSLT-defined functions that ARE part of the
// static context of a use-when expression (XSLT 3.0 §9.7) — the five whose
// result depends only on the processor and the stylesheet, not on a source
// document or an evaluation focus.
var staticContextXSLTFuncs = map[string]bool{
	"element-available":  true,
	"function-available": true,
	"type-available":     true,
	"system-property":    true,

	"available-system-properties": true,
}

// staticHomeDoc returns the document node of the module el belongs to, for
// doc(”)/document(”) in a static expression. Nil when el is detached.
func staticHomeDoc(el *xmltree.Node) *xmltree.Node {
	for cur := el; cur != nil; cur = cur.Parent {
		if cur.Kind == xmltree.KindDocument {
			return cur
		}
	}
	return nil
}

// coerceStaticValue applies a static xsl:param/xsl:variable's own declared @as
// to the value bound to it, under the function-conversion rules. A value that
// cannot be reconciled with the declared type is XTTE0590 (XTTE0570 for a
// variable), exactly as for a runtime one — it is simply detected at compile time here because a
// static parameter is bound at compile time (static-013c supplies the STRING
// "111" to a parameter declared as="xs:integer").
func coerceStaticValue(el *xmltree.Node, name string, v xpath.Object) (xpath.Object, error) {
	as, ok := el.AttrLocal("as")
	if !ok || xmltree.TrimSpace(as) == "" {
		return v, nil
	}
	cv, ok := coerceAs(as, v, el)
	if !ok {
		code := "XTTE0590"
		if el.Local() == "variable" {
			code = "XTTE0570"
		}
		return nil, errAt(el, "err:%s: value of static xsl:%s %q does not match declared type %q", code, el.Local(), name, as)
	}
	return cv, nil
}

package xslt

import (
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// ---------------------------------------------------------------------------
// Static checks on xsl:use-package / xsl:accept / xsl:override (XSLT 3.0 §3.5).
//
// These need a COMPONENT MODEL of the used package — which components it
// exposes and with what visibility — even though execution itself uses the
// flattened import-precedence model (packages.go). The model built here is
// deliberately limited to what the static rules need: the package's own
// top-level declarations plus whatever its own xsl:use-package/xsl:accept
// children explicitly re-expose.
// ---------------------------------------------------------------------------

// pkgComponent is one component in a package's manifest. kind is the
// declaration's local name ("template", "function", "variable",
// "attribute-set", "mode"); name is its expanded QName in Clark notation ("" is
// the unnamed mode); arity distinguishes overloaded functions.
type pkgComponent struct {
	kind       string
	name       string
	arity      int
	visibility string
	el         *xmltree.Node // the declaration, for signature comparison
}

// symbolic is the component's symbolic name: two components are HOMONYMOUS
// when these match.
func (c pkgComponent) symbolic() string {
	if c.kind == "function" {
		return c.kind + "#" + c.name + "#" + itoa(c.arity)
	}
	return c.kind + "#" + c.name
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// componentDeclKinds are the top-level declarations that declare a component
// with a symbolic name (a template rule — xsl:template with @match and no
// @name — declares no named component; it contributes to a MODE instead).
var componentDeclKinds = map[string]bool{
	"template": true, "function": true, "variable": true,
	"param": true, "attribute-set": true, "mode": true,
}

// declVisibility returns a component declaration's effective visibility. The
// default for every component declaration is "private" (XSLT 3.0 §3.5.1).
func declVisibility(el *xmltree.Node) string {
	if v, ok := el.AttrLocal("visibility"); ok {
		if v = xmltree.TrimSpace(v); v != "" {
			return v
		}
	}
	return "private"
}

// componentOf builds the pkgComponent a top-level declaration declares, or
// ok=false when it declares none (a template rule, or a non-component element).
func componentOf(el *xmltree.Node) (pkgComponent, bool) {
	if el.Space() != NS || !componentDeclKinds[el.Local()] {
		return pkgComponent{}, false
	}
	kind := el.Local()
	if kind == "param" {
		// A global xsl:param is a variable component.
		kind = "variable"
	}
	name, has := el.AttrLocal("name")
	if !has {
		// An xsl:mode with no name declares the UNNAMED mode; any other
		// nameless declaration (a template rule) is not a named component.
		if el.Local() != "mode" {
			return pkgComponent{}, false
		}
		name = ""
	}
	comp := pkgComponent{kind: kind, visibility: declVisibility(el), el: el}
	if name != "" {
		comp.name = clarkName(resolveQName(el, xmltree.TrimSpace(name)))
	}
	if kind == "function" {
		for _, ch := range elementChildren(el) {
			if ch.Space() == NS && ch.Local() == "param" {
				comp.arity++
			}
		}
	}
	if el.Local() == "mode" && name == "" {
		// The unnamed mode is always private and cannot be exposed.
		comp.visibility = "private"
	}
	if el.Local() == "param" {
		// A global xsl:param has no @visibility; it is always public.
		comp.visibility = "public"
	}
	return comp, true
}

// exposedVisibilities are the visibilities with which a component is part of a
// package's manifest, i.e. can be seen by a package that uses it.
func isExposed(vis string) bool {
	switch vis {
	case "public", "final", "abstract":
		return true
	}
	return false
}

// packageExports returns the components package module abs exposes: its own
// public/final/abstract declarations, plus components it explicitly re-exposes
// from packages IT uses via an xsl:accept with an exposed visibility. Results
// are cached per compile because a package graph is commonly a diamond
// (use-package-160 reaches generalVariables by four distinct routes).
func (c *compiler) packageExports(abs string, root *xmltree.Node, stack map[string]bool) ([]pkgComponent, error) {
	if c.pkgExports == nil {
		c.pkgExports = map[string][]pkgComponent{}
	}
	if got, ok := c.pkgExports[abs]; ok {
		return got, nil
	}
	if stack[abs] {
		return nil, nil // recursive use; the cycle itself is reported elsewhere
	}
	stack[abs] = true
	defer delete(stack, abs)

	exposure, _, err := packageExposure(root)
	if err != nil {
		return nil, err
	}
	var out, private []pkgComponent
	for _, ch := range elementChildren(root) {
		if ch.Space() != NS {
			continue
		}
		if ch.Local() == "use-package" {
			sub, subAbs, err := c.usedPackageExports(ch, stack)
			if err != nil {
				return nil, err
			}
			_ = subAbs
			// A component declared in an xsl:override is this package's own, with
			// the visibility it states, else private (§3.5.3.3).
			overridden := map[string]bool{}
			for _, ov := range elementChildren(ch) {
				if ov.Space() != NS || ov.Local() != "override" {
					continue
				}
				for _, d := range elementChildren(ov) {
					comp, ok := componentOf(d)
					if !ok {
						continue
					}
					overridden[comp.symbolic()] = true
					if isExposed(comp.visibility) {
						out = append(out, comp)
					} else {
						comp.visibility = "private"
						private = append(private, comp)
					}
				}
			}
			// Only an explicit xsl:accept re-exposes a used component further;
			// without one the component is usable here but not part of THIS
			// package's manifest.
			for _, ac := range elementChildren(ch) {
				if ac.Space() != NS || ac.Local() != "accept" {
					continue
				}
				vis := xmltree.TrimSpace(attrOr(ac, "visibility", ""))
				if !isExposed(vis) {
					continue
				}
				for _, comp := range sub {
					if !overridden[comp.symbolic()] && acceptMatches(ac, comp) {
						comp.visibility = vis
						out = append(out, comp)
					}
				}
			}
			continue
		}
		comp, ok := componentOf(ch)
		if !ok {
			continue
		}
		if v, has := exposure[ch]; has {
			comp.visibility = v // xsl:expose decided (expose.go)
		}
		if !isExposed(comp.visibility) {
			if ch.Local() != "param" {
				comp.visibility = "private"
				private = append(private, comp)
			}
			continue
		}
		out = append(out, comp)
	}
	c.pkgExports[abs] = out
	if len(private) > 0 {
		if c.pkgPrivate == nil {
			c.pkgPrivate = map[string][]pkgComponent{}
		}
		c.pkgPrivate[abs] = private
	}
	return out, nil
}

// usedPackageExports resolves one xsl:use-package element to the component
// manifest of the package it names.
func (c *compiler) usedPackageExports(el *xmltree.Node, stack map[string]bool) ([]pkgComponent, string, error) {
	name := xmltree.TrimSpace(attrOr(el, "name", ""))
	verSpec := "*"
	if v, ok := el.AttrLocal("package-version"); ok {
		verSpec = xmltree.TrimSpace(v)
	}
	src, err := c.resolvePackage(name, verSpec)
	if err != nil {
		return nil, "", errAt(el, "%v", err)
	}
	abs, err := filepath.Abs(src.Path)
	if err != nil {
		return nil, "", errAt(el, "%v", err)
	}
	if got, ok := c.pkgExports[abs]; ok {
		return got, abs, nil
	}
	root, err := c.loadPackageRoot(abs)
	if err != nil {
		return nil, "", errAt(el, "%v", err)
	}
	comps, err := c.packageExports(abs, root, stack)
	return comps, abs, err
}

func attrOr(el *xmltree.Node, name, def string) string {
	if v, ok := el.AttrLocal(name); ok {
		return v
	}
	return def
}

// isWildcardToken reports whether an xsl:accept/@names token is a wildcard
// form ("*", "p:*", "*:local", "Q{uri}*") rather than a specific name.
func isWildcardToken(tok string) bool { return strings.Contains(tok, "*") }

// acceptMatches reports whether an xsl:accept element selects comp, i.e. its
// @component covers the component's kind and one of its @names tokens matches
// the component's name.
func acceptMatches(ac *xmltree.Node, comp pkgComponent) bool {
	kinds := xmltree.TrimSpace(attrOr(ac, "component", ""))
	if kinds != "*" {
		found := false
		for _, k := range xmltree.Fields(kinds) {
			if k == comp.kind || k == "*" {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	for _, tok := range xmltree.Fields(attrOr(ac, "names", "")) {
		if acceptTokenMatches(ac, tok, comp) {
			return true
		}
	}
	return false
}

// acceptTokenMatches matches one @names token against comp's expanded name
// (Clark notation) and, for a function, its arity. Supported forms: "*",
// "prefix:*", "*:local", "Q{uri}*", "Q{uri}local", a lexical QName, and — for
// a function component only — any of those exact-name forms followed by
// "#" and an integer arity (package-017: names="pkg:function1#0" must match
// only the zero-arity pkg:function1, the same EQName#arity suffix
// xsl:override's own function matching and F&O's named-function-reference
// syntax both use).
func acceptTokenMatches(ac *xmltree.Node, tok string, comp pkgComponent) bool {
	clark := comp.name
	wantArity := -1
	if comp.kind == "function" {
		if i := strings.LastIndexByte(tok, '#'); i >= 0 {
			if n, ok := parseArityDigits(tok[i+1:]); ok {
				wantArity, tok = n, tok[:i]
			}
		}
	}
	if wantArity >= 0 && wantArity != comp.arity {
		return false
	}
	switch {
	case tok == "*":
		return true
	case strings.HasSuffix(tok, ":*"):
		pfx := strings.TrimSuffix(tok, ":*")
		uri, _ := ac.LookupPrefix(pfx)
		return strings.HasPrefix(clark, "{"+uri+"}")
	case strings.HasPrefix(tok, "*:"):
		local := strings.TrimPrefix(tok, "*:")
		if i := strings.LastIndexByte(clark, '}'); i >= 0 {
			return clark[i+1:] == local
		}
		return clark == local
	case strings.HasPrefix(tok, "Q{") && strings.HasSuffix(tok, "}*"):
		if uri := tok[2 : len(tok)-2]; uri == "" {
			return !strings.HasPrefix(clark, "{") // Q{}* : names in no namespace
		}
		return strings.HasPrefix(clark, "{"+tok[2:len(tok)-2]+"}")
	}
	return clarkName(resolveQName(ac, tok)) == clark
}

// parseArityDigits parses a non-empty run of ASCII digits (the "#N" arity
// suffix of a function name token) as a non-negative int. Anything else
// (empty, a sign, non-digits) is not an arity suffix at all — the "#" was
// part of something else — so the caller leaves tok untouched.
func parseArityDigits(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
	}
	return n, true
}

// checkUsePackage applies the static rules that govern one xsl:use-package
// element against the manifest of the package it uses (usedAbs is that used
// package's own resolved abs path — its identity for XTSE3050 purposes).
// accepted accumulates the symbolic names already accepted, keyed by the abs
// path of the used package they came from, from EARLIER xsl:use-package
// elements of the same package manifest.
func checkUsePackage(el *xmltree.Node, usedAbs string, exports, private []pkgComponent, accepted map[string]string) error {
	byName := map[string]pkgComponent{}
	for _, comp := range private {
		byName[comp.symbolic()] = comp // so that naming one is told from naming none
	}
	for _, comp := range exports {
		byName[comp.symbolic()] = comp
	}

	// --- xsl:override children -------------------------------------------
	overridden := map[string]bool{}
	for _, ov := range elementChildren(el) {
		if ov.Space() != NS || ov.Local() != "override" {
			continue
		}
		for _, d := range elementChildren(ov) {
			if d.Space() != NS {
				continue
			}
			if err := checkOverrideDecl(d, byName, overridden); err != nil {
				return err
			}
		}
	}

	// --- xsl:accept children ---------------------------------------------
	for _, ac := range elementChildren(el) {
		if ac.Space() != NS || ac.Local() != "accept" {
			continue
		}
		vis := xmltree.TrimSpace(attrOr(ac, "visibility", ""))
		toks := xmltree.Fields(attrOr(ac, "names", ""))
		allWild := true
		matchedAny := false
		for _, tok := range toks {
			if isWildcardToken(tok) {
				for _, comp := range exports {
					if acceptMatches(ac, comp) {
						matchedAny = true
						break
					}
				}
				continue
			}
			allWild = false
			if xmltree.TrimSpace(attrOr(ac, "component", "")) == "*" {
				return errAt(ac, "err:XTSE3032: xsl:accept component=\"*\" requires a wildcard in @names, not %q", tok)
			}
			// XTSE3051: a non-wildcard token naming a component that this same
			// xsl:use-package overrides.
			hit := false
			for _, comp := range exports {
				if !acceptTokenMatches(ac, tok, comp) {
					continue
				}
				if kinds := xmltree.TrimSpace(attrOr(ac, "component", "")); kinds != "*" {
					ok := false
					for _, k := range xmltree.Fields(kinds) {
						if k == comp.kind || k == "*" {
							ok = true
							break
						}
					}
					if !ok {
						continue
					}
				}
				hit, matchedAny = true, true
				if overridden[comp.symbolic()] {
					return errAt(ac, "err:XTSE3051: xsl:accept names %q, a component overridden by the same xsl:use-package", tok)
				}
				// XTSE3040: the accepted visibility must be compatible with
				// the component's visibility in the used package.
				if !visibilityCompatible(comp.visibility, vis) {
					return errAt(ac, "err:XTSE3040: cannot accept %s %q (visibility %s) with visibility %q", comp.kind, tok, comp.visibility, vis)
				}
			}
			if !hit {
				// A token that names a private component of the used package
				// asks for a visibility it cannot have (§3.5.3.2); one that
				// names nothing is left to the XTSE3030 test below.
				for _, comp := range private {
					if acceptTokenMatches(ac, tok, comp) && acceptMatches(ac, comp) {
						return errAt(ac, "err:XTSE3040: cannot accept %s %q (private in the used package) with visibility %q", comp.kind, tok, vis)
					}
				}
			}
		}
		// XTSE3030: the xsl:accept matched no component at all, and not every
		// token was a wildcard.
		if !matchedAny && !allWild {
			return errAt(ac, "err:XTSE3030: xsl:accept matches no component of the used package")
		}
	}

	// --- XTSE3050: homonymous components accepted from two used packages ---
	for _, comp := range exports {
		sym := comp.symbolic()
		if final, _ := acceptFinal(el, comp); final == "hidden" {
			continue // not part of what this package accepts, so no homonym
		}
		if prev, dup := accepted[sym]; dup && prev != usedAbs {
			return errAt(el, "err:XTSE3050: %s %q is accepted from more than one used package", comp.kind, comp.name)
		}
		accepted[sym] = usedAbs
	}
	return nil
}

// visibilityCompatible implements the xsl:accept visibility table (XSLT 3.0
// §3.5.3.2): a public component may be accepted as anything but abstract; a
// final one may not be made public either; an abstract one stays abstract or is
// hidden; a private component is not in the manifest at all.
func visibilityCompatible(declared, accepted string) bool {
	if accepted == "" {
		return true
	}
	switch declared {
	case "public":
		switch accepted {
		case "public", "private", "final", "hidden":
			return true
		}
		return false
	case "abstract":
		return accepted == "abstract" || accepted == "hidden"
	case "final":
		switch accepted {
		case "private", "final", "hidden":
			return true
		}
		return false
	}
	return false
}

// checkOverrideDecl applies the rules governing one declaration inside an
// xsl:override: XTSE3058 (must override something), XTSE3060 (the overridden
// component must be public or abstract), XTSE3070 (compatible signature),
// XTSE3440 (a template rule's mode) and XTSE3460 (no xsl:apply-imports).
func checkOverrideDecl(d *xmltree.Node, byName map[string]pkgComponent, overridden map[string]bool) error {
	name, hasName := d.AttrLocal("name")
	_, hasMatch := d.AttrLocal("match")

	if d.Local() == "template" && hasMatch && !hasName {
		// A TEMPLATE RULE inside xsl:override overrides a MODE, not a named
		// component.
		if err := checkOverrideRuleMode(d); err != nil {
			return err
		}
		// XTSE3060: the mode a template rule is added to must be public or
		// abstract in the used package — not final, not private (byName holds
		// only what the used package exposes at all). The default mode is one
		// that checkOverrideRuleMode has found to have a name.
		for _, tok := range xmltree.Fields(attrOr(d, "mode", "#default")) {
			sym := "mode#" + defaultModeWalk(d)
			if tok != "#default" {
				sym = "mode#" + clarkName(resolveQName(d, tok))
			}
			if target, found := byName[sym]; !found || (target.visibility != "public" && target.visibility != "abstract") {
				return errAt(d, "err:XTSE3060: mode %q cannot be overridden: it is not public or abstract in the used package", tok)
			}
		}
		return checkNoApplyImports(d)
	}
	if !hasName || !componentDeclKinds[d.Local()] {
		return nil
	}
	comp, ok := componentOf(d)
	if !ok {
		return nil
	}
	sym := comp.symbolic()
	target, found := byName[sym]
	if !found {
		return errAt(d, "err:XTSE3058: xsl:override declares %s %q, which is not a component of the used package", d.Local(), xmltree.TrimSpace(name))
	}
	if target.visibility != "public" && target.visibility != "abstract" {
		return errAt(d, "err:XTSE3060: %s %q has visibility %q in the used package and cannot be overridden", d.Local(), xmltree.TrimSpace(name), target.visibility)
	}
	overridden[sym] = true
	if err := checkOverrideSignature(d, target); err != nil {
		return err
	}
	if target.visibility == "abstract" && refersToOriginal(d) {
		return errAt(d, "err:XTSE3075: xsl:original refers to %s %q, which is abstract in the used package", d.Local(), xmltree.TrimSpace(name))
	}
	return checkNoApplyImports(d)
}

// xpathStrings matches the string literals of an XPath expression.
var xpathStrings = regexp.MustCompile(`"[^"]*"|'[^']*'`)

// refersToOriginal reports whether an attribute at or below el names the
// component xsl:original.
func refersToOriginal(el *xmltree.Node) bool {
	for _, a := range el.Attrs {
		v := a.Value
		if !strings.Contains(v, "original") {
			continue
		}
		for prefix, uri := range el.InScopeNamespaces() {
			if uri != NS || prefix == "" {
				continue
			}
			for _, w := range strings.FieldsFunc(xpathStrings.ReplaceAllString(v, " "), func(r rune) bool {
				return r != ':' && !xmltree.IsNameChar(r)
			}) {
				if w == prefix+":original" {
					return true
				}
			}
		}
	}
	for _, ch := range elementChildren(el) {
		if refersToOriginal(ch) {
			return true
		}
	}
	return false
}

// declaredAs is the declared type of a component or parameter as it is written,
// without white space; an absent one is item()* (XSLT 3.0 §3.5.3.3).
func declaredAs(el *xmltree.Node) string {
	return strings.Join(xmltree.Fields(attrOr(el, "as", "item()*")), "")
}

// checkOverrideSignature implements XTSE3070: an overriding component's
// signature must be compatible with the overridden one's. Compared here are
// the declared result type (@as) and, for a function, its parameter types —
// the parts of the signature written in the stylesheet. A type written
// differently but equivalently (a rare case in practice) is deliberately NOT
// resolved: only a DIFFERENT declared type is reported, so the check cannot
// fire on a component whose signature was simply repeated verbatim.
func checkOverrideSignature(d *xmltree.Node, target pkgComponent) error {
	if target.el == nil {
		return nil
	}
	if a, b := declaredAs(d), declaredAs(target.el); a != b && typesDiffer(d, a, target.el, b) {
		return errAt(d, "err:XTSE3070: overriding %s %q declares as=%q but the overridden component declares as=%q",
			d.Local(), target.name, a, b)
	}
	if d.Local() == "template" {
		return checkTemplateOverrideSignature(d, target)
	}
	if d.Local() == "attribute-set" {
		if xsltBool(attrOr(target.el, "streamable", "no")) && !xsltBool(attrOr(d, "streamable", "no")) {
			return errAt(d, "err:XTSE3070: the overridden attribute set %q is streamable, the overriding one is not", target.name)
		}
		return nil
	}
	if d.Local() != "function" {
		return nil
	}
	// An overriding function must promise the same determinism as the one it
	// replaces: new-each-time yes / no / maybe (the default) must agree.
	nonDet := func(n *xmltree.Node) string {
		switch xmltree.TrimSpace(attrOr(n, "new-each-time", "maybe")) {
		case "yes", "true", "1":
			return "yes"
		case "no", "false", "0":
			return "no"
		}
		return "maybe"
	}
	if nonDet(d) != nonDet(target.el) {
		return errAt(d, "err:XTSE3070: overriding function %q declares new-each-time=%q but the overridden function declares %q", target.name, nonDet(d), nonDet(target.el))
	}
	params := func(n *xmltree.Node) []*xmltree.Node {
		var out []*xmltree.Node
		for _, ch := range elementChildren(n) {
			if ch.Space() == NS && ch.Local() == "param" {
				out = append(out, ch)
			}
		}
		return out
	}
	pa, pb := params(d), params(target.el)
	if len(pa) != len(pb) {
		return errAt(d, "err:XTSE3070: overriding function %q has a different arity", target.name)
	}
	for i := range pa {
		a, b := declaredAs(pa[i]), declaredAs(pb[i])
		if a != b && !typesSame(pa[i], a, pb[i], b) {
			return errAt(d, "err:XTSE3070: overriding function %q declares parameter %d as %q but the overridden component declares %q",
				target.name, i+1, a, b)
		}
	}
	return nil
}

// checkOverrideRuleMode implements XTSE3440: a template rule inside
// xsl:override must name a specific, non-unnamed mode — #all and #unnamed are
// never allowed, and #default (or an omitted @mode) is an error when the
// default mode in scope is the unnamed mode.
func checkOverrideRuleMode(d *xmltree.Node) error {
	mode, has := d.AttrLocal("mode")
	defUnnamed := defaultModeWalk(d) == ""
	if !has {
		if defUnnamed {
			return errAt(d, "err:XTSE3440: a template rule in xsl:override must specify a named mode")
		}
		return nil
	}
	for _, tok := range xmltree.Fields(mode) {
		switch tok {
		case "#all", "#unnamed":
			return errAt(d, "err:XTSE3440: mode=%q is not allowed on a template rule in xsl:override", tok)
		case "#default":
			if defUnnamed {
				return errAt(d, "err:XTSE3440: mode=\"#default\" in xsl:override resolves to the unnamed mode")
			}
		}
	}
	return nil
}

// checkNoApplyImports implements XTSE3460: xsl:apply-imports may not appear in
// a template rule declared within xsl:override (xsl:next-match is the way to
// reach the overridden rule).
func checkNoApplyImports(d *xmltree.Node) error {
	var walk func(n *xmltree.Node) error
	walk = func(n *xmltree.Node) error {
		if n.Kind == xmltree.KindElement && n.Space() == NS && n.Local() == "apply-imports" {
			return errAt(n, "err:XTSE3460: xsl:apply-imports is not allowed in a template rule declared in xsl:override")
		}
		for _, ch := range n.Children {
			if err := walk(ch); err != nil {
				return err
			}
		}
		return nil
	}
	for _, ch := range d.Children {
		if err := walk(ch); err != nil {
			return err
		}
	}
	return nil
}

// checkTemplateOverrideSignature is XTSE3070 for a named template: every
// parameter of the overridden template must reappear with the same tunnel flag,
// the same declared type and the same required-ness; any additional parameter
// must be optional; and the context-item declaration (use, as) must agree.
func checkTemplateOverrideSignature(d *xmltree.Node, target pkgComponent) error {
	flag := func(n *xmltree.Node, name string) bool {
		v, ok := n.AttrLocal(name)
		return ok && isXSLTTrue(xmltree.TrimSpace(v))
	}
	params := func(n *xmltree.Node) map[string]*xmltree.Node {
		out := map[string]*xmltree.Node{}
		for _, ch := range elementChildren(n) {
			if ch.Space() == NS && ch.Local() == "param" {
				out[clarkName(resolveQName(ch, attrOr(ch, "name", "")))] = ch
			}
		}
		return out
	}
	newP, oldP := params(d), params(target.el)
	for name, op := range oldP {
		np, ok := newP[name]
		if !ok && flag(op, "tunnel") {
			continue // a tunnel parameter need not be redeclared; if it is, it must agree
		}
		if !ok {
			return errAt(d, "err:XTSE3070: overriding template %q lacks the parameter %q of the overridden template", target.name, name)
		}
		if flag(np, "tunnel") != flag(op, "tunnel") {
			return errAt(np, "err:XTSE3070: parameter %q of overriding template %q differs in tunnel", name, target.name)
		}
		if declaredAs(np) != declaredAs(op) {
			return errAt(np, "err:XTSE3070: parameter %q of overriding template %q is declared as=%q, overridden as=%q", name, target.name, declaredAs(np), declaredAs(op))
		}
		if flag(np, "required") != flag(op, "required") {
			return errAt(np, "err:XTSE3070: parameter %q of overriding template %q differs in required", name, target.name)
		}
	}
	for name, np := range newP {
		if _, ok := oldP[name]; !ok && flag(np, "required") {
			return errAt(np, "err:XTSE3070: overriding template %q adds the required parameter %q", target.name, name)
		}
	}
	ctx := func(n *xmltree.Node) (use, as string) {
		use, as = "optional", "item()"
		for _, ch := range elementChildren(n) {
			if ch.Space() == NS && ch.Local() == "context-item" {
				if v, ok := ch.AttrLocal("use"); ok {
					use = xmltree.TrimSpace(v)
				}
				if v, ok := ch.AttrLocal("as"); ok {
					as = strings.Join(xmltree.Fields(v), " ")
				}
			}
		}
		return
	}
	nu, na := ctx(d)
	ou, oa := ctx(target.el)
	if nu != ou || strings.ReplaceAll(na, " ", "") != strings.ReplaceAll(oa, " ", "") {
		return errAt(d, "err:XTSE3070: overriding template %q declares a different context item (use/as)", target.name)
	}
	return nil
}

// bothBuiltinTypes reports whether two declared sequence types are written
// only with built-in names (xs:*), kind tests and item()/node() style tests —
// the only ones whose textual difference proves a real difference. A type
// named by a user schema (override-v-005: two union types with the same
// members) may be equivalent to the other however it is spelled, and this
// check cannot resolve it, so it stays silent rather than raise XTSE3070
// wrongly.
func bothBuiltinTypes(types ...string) bool {
	for _, t := range types {
		for _, tok := range typeNameTokens(t) {
			if !strings.HasPrefix(tok, "xs:") {
				return false
			}
		}
	}
	return true
}

// typeNameTokens lists the QNames in a sequence type that are used as type
// names (a name directly followed by "(" is a kind/item test, not a type).
func typeNameTokens(t string) []string {
	var out []string
	rs := []rune(t)
	for i := 0; i < len(rs); {
		r := rs[i]
		if xmltree.IsNCNameStartChar(r) {
			j := i
			for j < len(rs) && xmltree.IsNameChar(rs[j]) {
				j++
			}
			if j >= len(rs) || rs[j] != '(' {
				out = append(out, string(rs[i:j]))
			}
			i = j
			continue
		}
		i++
	}
	return out
}

// typesDiffer decides whether two declared types, written at elements ea and
// eb, are provably different. Built-in types differ when spelled differently;
// a type from an inline xs:schema (xsl:import-schema) is resolved to the set of
// built-in types it is a union of, so two differently NAMED unions with the same
// members are compatible (override-v-005, f-031) and unions with different
// members are not (override-v-006). Anything that cannot be resolved this way
// is given the benefit of the doubt.
func typesDiffer(ea *xmltree.Node, a string, eb *xmltree.Node, b string) bool {
	if bothBuiltinTypes(a, b) {
		return true
	}
	ra, oka := resolveTypeSet(ea, a)
	rb, okb := resolveTypeSet(eb, b)
	return oka && okb && ra != rb
}

// typesSame is the strict counterpart of typesDiffer, for parameter types: two
// differently written types count as the same only when both resolve to the
// same member set. XSLT 3.0 §3.5.3.3 makes types identical when each is a
// subtype of the other, so two plain unions with the same members are
// identical whatever their names or member order (override-f-031); a pair that
// cannot be resolved stays an error, as it was before unions were considered.
func typesSame(ea *xmltree.Node, a string, eb *xmltree.Node, b string) bool {
	if bothBuiltinTypes(a, b) {
		return false
	}
	ra, oka := resolveTypeSet(ea, a)
	rb, okb := resolveTypeSet(eb, b)
	return oka && okb && ra == rb
}

// resolveTypeSet maps a sequence type to a canonical string in which a user
// union type is replaced by its sorted, flattened member list.
func resolveTypeSet(el *xmltree.Node, t string) (string, bool) {
	t = xmltree.TrimSpace(t)
	occ := ""
	if n := len(t); n > 0 && strings.ContainsRune("?*+", rune(t[n-1])) {
		occ, t = t[n-1:], xmltree.TrimSpace(t[:n-1])
	}
	if strings.HasPrefix(t, "xs:") {
		return t + occ, true
	}
	if strings.ContainsAny(t, "() |,") {
		return "", false
	}
	members, ok := inlineUnionMembers(el, t, 0)
	if !ok {
		return "", false
	}
	sort.Strings(members)
	return "union(" + strings.Join(members, ",") + ")" + occ, true
}

// inlineUnionMembers finds the xs:simpleType named name among the inline
// schemas visible from el and flattens its xs:union memberTypes to built-in
// type names. ok is false when it is not found or is not such a union.
func inlineUnionMembers(el *xmltree.Node, name string, depth int) ([]string, bool) {
	if depth > 8 {
		return nil, false
	}
	local := name
	if i := strings.IndexByte(name, ':'); i >= 0 {
		local = name[i+1:]
	}
	root := topElement(el)
	var decl *xmltree.Node
	var find func(n *xmltree.Node)
	find = func(n *xmltree.Node) {
		for _, ch := range elementChildren(n) {
			if ch.Space() == xsdNS && ch.Local() == "simpleType" {
				if v, _ := ch.AttrLocal("name"); v == local {
					decl = ch
				}
			}
			if decl == nil && (ch.Local() == "import-schema" || ch.Local() == "schema") {
				find(ch)
			}
		}
	}
	find(root)
	if decl == nil {
		return nil, false
	}
	for _, ch := range elementChildren(decl) {
		if ch.Space() == xsdNS && ch.Local() == "union" {
			var out []string
			for _, m := range xmltree.Fields(attrOr(ch, "memberTypes", "")) {
				if strings.HasPrefix(m, "xs:") {
					out = append(out, m)
					continue
				}
				sub, ok := inlineUnionMembers(el, m, depth+1)
				if !ok {
					return nil, false
				}
				out = append(out, sub...)
			}
			return out, len(out) > 0
		}
	}
	return nil, false
}

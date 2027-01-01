package xslt

import (
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// ---------------------------------------------------------------------------
// xsl:expose (XSLT 3.0 §3.5.3.1): the package manifest's rules for the
// visibility of the package's own components.
//
// The visibility of a named template, function, variable, attribute set or
// mode is the first of these that applies:
//
//  1. the LAST xsl:expose that names the component explicitly (an EQName or a
//     NamedFunctionRef, not a wildcard);
//  2. the component's own @visibility;
//  3. the last xsl:expose that matches it by a partial wildcard (p:*, *:local,
//     Q{uri}*);
//  4. the last xsl:expose whose names is the bare wildcard *;
//  5. private.
//
// An explicit xsl:expose together with an explicit @visibility must agree
// (XTSE3010) according to the §3.5.3.1 table: an xsl:expose can lower a
// component's visibility but never raise it.
// ---------------------------------------------------------------------------

// exposeVisibilityKinds are the legal xsl:expose/@component values.
var exposeKinds = map[string]bool{
	"template": true, "function": true, "attribute-set": true,
	"variable": true, "mode": true, "*": true,
}

// exposeVisibilities are the legal xsl:expose/@visibility values.
var exposeVisibilities = map[string]bool{
	"public": true, "private": true, "final": true, "abstract": true,
}

// exposePermitted implements the consistency table: may an xsl:expose that
// explicitly names a component with exposed visibility `exposed` be combined
// with a declaration whose own @visibility is `declared`?
func exposePermitted(exposed, declared string) bool {
	switch exposed {
	case "public":
		return declared == "public"
	case "private":
		return declared == "public" || declared == "private" || declared == "final"
	case "final":
		return declared == "public" || declared == "final"
	case "abstract":
		return declared == "abstract"
	}
	return false
}

// exposeToken is one parsed token of xsl:expose/@names.
type exposeToken struct {
	text     string
	wildcard int // 0 explicit name, 1 partial wildcard (p:*, *:l, Q{u}*), 2 bare *
}

func classifyExposeToken(tok string) exposeToken {
	switch {
	case tok == "*":
		return exposeToken{tok, 2}
	case strings.Contains(tok, "*"):
		return exposeToken{tok, 1}
	}
	return exposeToken{tok, 0}
}

// packageExposure computes the effective visibility of every named component
// among the declarations decls of a package, those in an xsl:override (which
// overrides holds) apart, as a map keyed by the declaration element. It returns nil (no override: declared visibility, else
// private, stands) when the package has no xsl:expose. xsl:param components and
// the unnamed mode are never touched by an xsl:expose.
func packageExposure(decls []*xmltree.Node, overrides map[*xmltree.Node]bool) (map[*xmltree.Node]string, map[string]string, error) {
	var exposes []*xmltree.Node
	var comps []pkgComponent
	for _, ch := range decls {
		if ch.Space() != NS || overrides[ch] {
			continue
		}
		if ch.Local() == "expose" {
			exposes = append(exposes, ch)
			continue
		}
		comp, ok := componentOf(ch)
		if !ok || ch.Local() == "param" {
			continue // an xsl:param is always public; no xsl:expose matches it
		}
		if comp.kind == "mode" && comp.name == "" {
			continue // the unnamed mode is always private
		}
		comps = append(comps, comp)
	}
	if len(exposes) == 0 {
		return nil, nil, nil
	}
	// Modes used only implicitly (a template's @mode, no xsl:mode element) are
	// components too as far as xsl:expose is concerned (package-001j): the
	// result for them is reported by name, since there is no declaration to
	// key it by.
	declaredModes := map[string]bool{}
	for _, comp := range comps {
		if comp.kind == "mode" {
			declaredModes[comp.name] = true
		}
	}
	var implicit []pkgComponent
	seenImplicit := map[string]bool{}
	for _, ch := range decls {
		if ch.Space() != NS || ch.Local() != "template" || overrides[ch] {
			continue
		}
		m, ok := ch.AttrLocal("mode")
		if !ok {
			continue
		}
		for _, tok := range xmltree.Fields(m) {
			if tok == "#all" || tok == "#default" || tok == "#unnamed" || tok == "#current" {
				continue
			}
			name := clarkName(resolveQName(ch, tok))
			if declaredModes[name] || seenImplicit[name] {
				continue
			}
			seenImplicit[name] = true
			implicit = append(implicit, pkgComponent{kind: "mode", name: name, el: &xmltree.Node{Kind: xmltree.KindElement}})
		}
	}
	comps = append(comps, implicit...)

	type rule struct {
		el     *xmltree.Node
		kind   string
		vis    string
		tokens []exposeToken
	}
	var rules []rule
	for _, ex := range exposes {
		kind := xmltree.TrimSpace(attrOr(ex, "component", ""))
		vis := xmltree.TrimSpace(attrOr(ex, "visibility", ""))
		if !exposeKinds[kind] {
			return nil, nil, errAt(ex, "err:XTSE0020: invalid xsl:expose/@component %q", kind)
		}
		if !exposeVisibilities[vis] {
			return nil, nil, errAt(ex, "err:XTSE0020: invalid xsl:expose/@visibility %q", vis)
		}
		r := rule{el: ex, kind: kind, vis: vis}
		for _, tok := range xmltree.Fields(attrOr(ex, "names", "")) {
			if strings.HasPrefix(tok, "#") {
				// "#unnamed" is not an EQName: the unnamed mode cannot be named.
				return nil, nil, errAt(ex, "err:XTSE0020: %q is not a valid name in xsl:expose/@names", tok)
			}
			if i := strings.IndexByte(tok, ':'); i > 0 && !strings.HasPrefix(tok, "Q{") && !strings.HasPrefix(tok, "*:") {
				if _, ok := ex.LookupPrefix(tok[:i]); !ok {
					return nil, nil, errAt(ex, "err:XTSE0020: no namespace is declared for the prefix of %q in xsl:expose/@names", tok)
				}
			}
			t := classifyExposeToken(tok)
			if kind == "*" && t.wildcard == 0 {
				return nil, nil, errAt(ex, "err:XTSE3022: xsl:expose component=\"*\" requires a wildcard in @names, not %q", tok)
			}
			r.tokens = append(r.tokens, t)
		}
		rules = append(rules, r)
	}

	// matches reports whether a rule's token selects comp.
	matches := func(r rule, t exposeToken, comp pkgComponent) bool {
		if r.kind != "*" && r.kind != comp.kind {
			return false
		}
		if t.wildcard == 0 && comp.kind == "function" && !strings.Contains(t.text, "#") {
			return false // an explicit function name must carry its arity
		}
		if t.wildcard == 0 && comp.kind != "function" && strings.Contains(t.text, "#") {
			return false
		}
		return acceptTokenMatches(r.el, t.text, comp)
	}

	names := byLocal(comps)
	// What names no wildcard, by the local part of the name; in document order.
	type namedRule struct {
		r rule
		t exposeToken
	}
	named, wild := map[string][]namedRule{}, []namedRule(nil)
	for _, r := range rules {
		for _, t := range r.tokens {
			if t.wildcard != 0 {
				wild = append(wild, namedRule{r, t})
			} else {
				k := tokenLocal(t.text)
				named[k] = append(named[k], namedRule{r, t})
			}
		}
	}

	// XTSE3020: every explicit token must select at least one component.
	for _, r := range rules {
		for _, t := range r.tokens {
			if t.wildcard != 0 {
				continue
			}
			found := false
			for _, comp := range names[tokenLocal(t.text)] {
				if matches(r, t, *comp) {
					found = true
					break
				}
			}
			if !found {
				return nil, nil, errAt(r.el, "err:XTSE3020: xsl:expose names %q, which matches no %s in the package", t.text, kindLabel(r.kind))
			}
		}
	}

	out := make(map[*xmltree.Node]string, len(comps))
	implicitOut := map[string]string{}
	for _, comp := range comps {
		var explicit, partial, all string
		// Document order: the last match wins.
		for _, n := range named[comp.local()] {
			if matches(n.r, n.t, comp) {
				explicit = n.r.vis
			}
		}
		for _, n := range wild {
			switch {
			case !matches(n.r, n.t, comp):
			case n.t.wildcard == 1:
				partial = n.r.vis
			default:
				all = n.r.vis
			}
		}
		declared := ""
		if v, ok := comp.el.AttrLocal("visibility"); ok {
			declared = xmltree.TrimSpace(v)
		}
		if explicit != "" && declared != "" && !exposePermitted(explicit, declared) {
			return nil, nil, errAt(comp.el, "err:XTSE3010: xsl:expose makes this %s %s, which is inconsistent with its declared visibility %q", comp.kind, explicit, declared)
		}
		vis := "private"
		switch {
		case explicit != "":
			vis = explicit
		case declared != "":
			vis = declared
		case partial != "":
			vis = partial
		case all != "":
			vis = all
		}
		if vis == "abstract" && declared != "abstract" {
			return nil, nil, errAt(comp.el, "err:XTSE3025: xsl:expose cannot make this %s abstract; it was not declared with visibility=\"abstract\"", comp.kind)
		}
		if seenImplicit[comp.name] && comp.kind == "mode" && len(comp.el.Children) == 0 && comp.el.Parent == nil {
			implicitOut[comp.name] = vis
			continue
		}
		out[comp.el] = vis
	}
	return out, implicitOut, nil
}

func kindLabel(kind string) string {
	if kind == "*" {
		return "component"
	}
	return kind
}

// applyExposure writes the effective visibilities packageExposure computed
// onto the compiled templates, functions and modes, which is where the
// entry-point checks (initial template, initial mode, xsl:evaluate) read them.
func applyExposure(ss *Stylesheet, decls []*xmltree.Node, overrides map[*xmltree.Node]bool) error {
	vis, implicit, err := packageExposure(decls, overrides)
	if err != nil || vis == nil {
		return err
	}
	for name, v := range implicit {
		if v == "private" {
			if ss.implicitPrivateModes == nil {
				ss.implicitPrivateModes = map[string]bool{}
			}
			ss.implicitPrivateModes[name] = true
		}
	}
	for _, t := range ss.templates {
		if v, ok := vis[t.el]; ok && t.name != "" {
			t.visibility = v
		}
	}
	for _, fd := range ss.functions {
		if v, ok := vis[fd.el]; ok {
			fd.visibility = v
		}
	}
	for _, md := range ss.modes {
		if v, ok := vis[md.el]; ok {
			md.visibility = v
		}
	}
	return nil
}

// pkgRootOf returns the root of the package el is written in.
func pkgRootOf(pkgOf map[*xmltree.Node]*xmltree.Node, el *xmltree.Node) *xmltree.Node {
	top := topElement(el)
	if p, ok := pkgOf[top]; ok {
		return p
	}
	return top
}

// templateFor resolves the expanded name key of a named template for code
// written at el; nil if there is none.
func (ss *Stylesheet) templateFor(el *xmltree.Node, key string) *Template {
	if ss.pkgs != nil {
		var ok bool
		if key == clark(NS, "original") {
			key, ok = ss.original(el, "template")
		} else {
			key, ok = ss.refKey(el, "template", key)
		}
		if !ok {
			return nil
		}
	}
	return ss.named[key]
}

// funcFor resolves a call of a stylesheet function written at el.
func (ss *Stylesheet) funcFor(el *xmltree.Node, uri, local string, arity int) (*FuncDef, bool) {
	if p := ss.pkgAt(el); p != nil {
		if uri == NS && local == "original" {
			if fd := ss.originalFunc(el, arity); fd != nil {
				return fd, true
			}
		}
		fd := p.funcs[funcRef{uri, local, arity}]
		return fd, fd != nil
	}
	fd, ok := ss.functions[funcKey(uri, local, arity)]
	return fd, ok
}

// globalCtxDecl is one xsl:global-context-item seen while compiling the
// principal package: the module it sits in and what it says.
type globalCtxDecl struct {
	top     *xmltree.Node
	use, as string
}

// originalFunc resolves xsl:original(...) written at el: the function that the
// enclosing overriding xsl:function replaces, or nil when el is not inside one.
func (ss *Stylesheet) originalFunc(el *xmltree.Node, arity int) *FuncDef {
	if key, ok := ss.original(el, "function"); ok {
		if fd := ss.functions[key]; fd != nil && len(fd.params) == arity {
			return fd
		}
	}
	return nil
}

// checkOwnAbstract is XTSE3080 for the components the principal package declares
// itself: it may not declare one abstract, referenced or not.
func checkOwnAbstract(roots []*xmltree.Node) error {
	for _, r := range roots {
		for _, ch := range elementChildren(r) {
			if comp, ok := componentOf(ch); ok && ch.Local() != "param" {
				if v, has := ch.AttrLocal("visibility"); has && xmltree.TrimSpace(v) == "abstract" {
					return errAt(ch, "err:XTSE3080: a top-level package cannot declare the abstract %s %q", comp.kind, comp.name)
				}
			}
		}
	}
	return nil
}

// acceptFinal is the visibility a used package's exported component ends up
// with under the xsl:accept children of use ("" = the component's own, kept):
// as with xsl:expose an accept naming the component explicitly beats a wildcard
// one, and the last of equals wins. An abstract component is only accepted as
// abstract — any other accepted visibility is an invalid combination that
// counts as no match (accept-911) — and with no usable accept it becomes
// hidden (accept-910). stated reports whether an accept applied.
func acceptFinal(rules *acceptRules, comp pkgComponent) (final string, stated bool) {
	explicit, partial, all := "", "", ""
	for _, t := range rules.named[comp.local()] {
		if acceptKindMatches(t.ac, comp) && acceptTokenMatches(t.ac, t.tok, comp) {
			explicit = t.vis
		}
	}
	for _, t := range rules.wild {
		// (a wildcard that would give a visibility the component cannot have is
		// taken not to match, XTSE3040)
		if !acceptKindMatches(t.ac, comp) || !acceptTokenMatches(t.ac, t.tok, comp) || !visibilityCompatible(comp.visibility, t.vis) {
			continue
		}
		if t.tok == "*" {
			all = t.vis
		} else {
			partial = t.vis
		}
	}
	final = explicit
	if final == "" {
		final = partial
	}
	if final == "" {
		final = all
	}
	if comp.visibility == "abstract" && final != "abstract" {
		return "hidden", false
	}
	return final, final != ""
}

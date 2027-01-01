package xslt

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// ---------------------------------------------------------------------------
// Packages (XSLT 3.0 §3.5). Every xsl:use-package gets a copy of the package it
// names, so a package graph is a tree of instances, and each copy is a set of
// module trees of its own. All of them are compiled into one Stylesheet, where
// a component is filed under its name qualified by the instance that declares
// it (pkgKey, scope.go; the names of the principal package stay plain). What a
// reference written in an instance means is settled once, when the instances
// are linked (linkPackages): "the containing package" of a component and the
// rebinding of §3.5.3.5 come out of two walks,
//
//   - down: the component of a name in an instance is the one it declares, its
//     own xsl:override included, else the one it accepts from an instance it
//     uses;
//   - up: that component gives way to the xsl:override of a package that uses
//     it, as long as the packages on the way expose it.
//
// With a single package there is nothing to link and every name is plain.
// ---------------------------------------------------------------------------

// pkgInst is one copy of a package.
type pkgInst struct {
	path   string // the file it was read from, "" for the principal package
	id     string // the qualifier of its components' names, "" for the principal package
	root   *xmltree.Node
	parent *pkgInst
	via    *usedPkg        // the xsl:use-package of parent that made it
	uses   []*usedPkg      // its own, in document order
	decls  []*xmltree.Node // the declarations of its modules, by ascending precedence, with those of xsl:override
	comps  []pkgComponent  // the components decls declare, one for one (el nil: none)
	// own holds the symbolic names of the components it declares, those in an
	// xsl:override included.
	own map[string]bool
	// exports are the components it shows to the package using it, private
	// those it declares and keeps to itself.
	exports, private []pkgComponent
	// refs is what a name means in the code of this copy (symbolic name to
	// qualified name). lookup is the same for fn:function-lookup, which does
	// not see what other packages override.
	refs, lookup map[string]string
	// The same for the names expressions use, ready for a run.
	vars              map[xmltree.Name]string
	funcs, lookupFunc map[funcRef]*FuncDef
}

// usedPkg is one xsl:use-package: what it takes from the package it names.
type usedPkg struct {
	accept *acceptRules
	use    *xmltree.Node
	child  *pkgInst
	// visible holds the components the used package exports and no xsl:accept
	// hides, abstract those accepted as abstract.
	visible, abstract map[string]bool
	// over holds the symbolic names of the components declared in its
	// xsl:override children, and of the modes they add rules to.
	over map[string]bool
}

// newUsedPkg records the xsl:use-package element use, for which the copy child
// was made.
func (c *compiler) newUsedPkg(use *xmltree.Node, child *pkgInst) {
	u := &usedPkg{use: use, child: child, visible: make(map[string]bool, len(child.exports)), abstract: map[string]bool{}, over: map[string]bool{}}
	u.accept = acceptRulesOf(use)
	for _, comp := range child.exports {
		sym := comp.symbolic()
		final, _ := acceptFinal(u.accept, comp)
		if final == "abstract" {
			u.abstract[sym] = true
		}
		if final != "hidden" {
			u.visible[sym] = true
		}
	}
	for _, d := range overridingDecls(use) {
		if comp, ok := componentOf(d); ok {
			u.over[comp.symbolic()] = true
		}
		if _, isRule := d.AttrLocal("match"); isRule && d.Local() == "template" {
			for _, m := range templateModeNames(d) {
				u.over["mode#"+m] = true
			}
		}
	}
	if c.uses == nil {
		c.uses = map[*xmltree.Node][]*usedPkg{}
	}
	c.uses[use.Parent] = append(c.uses[use.Parent], u)
}

// overridingDecls are the declarations in the xsl:override children of an
// xsl:use-package element.
func overridingDecls(use *xmltree.Node) []*xmltree.Node {
	var out []*xmltree.Node
	for _, ov := range elementChildren(use) {
		if ov.Space() == NS && ov.Local() == "override" {
			for _, d := range elementChildren(ov) {
				if d.Space() == NS {
					out = append(out, d)
				}
			}
		}
	}
	return out
}

// templateModeNames are the names of the modes a template rule states or takes
// from default-mode; "" is the unnamed mode, and "#all" is left out.
func templateModeNames(d *xmltree.Node) []string {
	m, ok := d.AttrLocal("mode")
	if !ok {
		return []string{defaultModeWalk(d)}
	}
	var out []string
	for _, tok := range xmltree.Fields(m) {
		switch tok {
		case "#all", "#current":
		case "#default":
			out = append(out, defaultModeWalk(d))
		case "#unnamed":
			out = append(out, "")
		default:
			out = append(out, resolveModeName(d, tok))
		}
	}
	return out
}

// newPackage makes the copy of the package whose modules gatherModules has just
// put together: mods holds them, among those of the packages it uses.
func (c *compiler) newPackage(path string, root *xmltree.Node, mods []modChildren) (*pkgInst, error) {
	p := &pkgInst{path: path, root: root, uses: c.uses[root], own: map[string]bool{}}
	if root != c.principalRoot {
		p.id = strconv.Itoa(len(c.pkgOrder) + 1)
	}
	for _, mod := range mods {
		for _, ch := range mod.children {
			if pkgRootOf(c.pkgOf, ch) == root {
				p.decls = append(p.decls, ch)
			}
		}
	}
	for _, u := range p.uses {
		u.child.parent, u.child.via = p, u
	}
	p.comps, p.own = make([]pkgComponent, len(p.decls)), make(map[string]bool, len(p.decls))
	for i, d := range p.decls {
		if comp, ok := componentOf(d); ok {
			p.comps[i] = comp
			p.own[comp.sym] = true
		}
	}
	if err := c.checkPackage(p); err != nil {
		return nil, err
	}
	if err := c.findExports(p); err != nil {
		return nil, err
	}
	if c.insts == nil {
		c.insts = map[*xmltree.Node]*pkgInst{}
	}
	c.insts[root] = p
	c.pkgOrder = append(c.pkgOrder, p)
	return p, nil
}

// findExports works out what p shows to a package that uses it (§3.5.3.1 to
// §3.5.3.3): its own components as xsl:expose or their declaration says, those
// of its xsl:override elements as declared there, and the accepted ones as the
// xsl:accept says; without one these are private to p, an xsl:param apart.
func (c *compiler) findExports(p *pkgInst) error {
	exposure, implicit, err := packageExposure(p.decls, c.overrideNodes)
	if err != nil {
		return err
	}
	at := make(map[string]int, len(p.decls))
	all := make([]pkgComponent, 0, len(p.decls))
	for i, d := range p.decls {
		comp := p.comps[i]
		if comp.el == nil {
			continue
		}
		if v, has := exposure[d]; has {
			comp.visibility = v
		}
		sym := comp.symbolic()
		if k, dup := at[sym]; dup {
			all[k] = comp // of higher import precedence
			continue
		}
		at[sym] = len(all)
		all = append(all, comp)
	}
	for _, name := range slices.Sorted(maps.Keys(implicit)) {
		all = append(all, pkgComponent{kind: "mode", name: name, visibility: implicit[name]})
	}
	for _, comp := range all {
		if isExposed(comp.visibility) {
			p.exports = append(p.exports, comp)
		} else {
			comp.visibility = "private"
			p.private = append(p.private, comp)
		}
	}
	for _, u := range p.uses {
		for _, comp := range u.child.exports {
			sym := comp.symbolic()
			if p.own[sym] || !u.visible[sym] {
				continue
			}
			vis, _ := acceptFinal(u.accept, comp)
			if vis == "" && comp.isParam() {
				vis = "public"
			}
			if isExposed(vis) {
				comp.visibility = vis
				p.exports = append(p.exports, comp)
			}
		}
	}
	return nil
}

// checkPackage applies the rules on the names of the components of p:
// XTSE3080, XTSE3055 and XTSE3050.
func (c *compiler) checkPackage(p *pkgInst) error {
	if len(p.uses) == 0 {
		return nil
	}
	if p.root == c.principalRoot {
		// A top-level package may not contain an abstract component, whether
		// referenced or not: here, one accepted as abstract and not overridden.
		for _, u := range p.uses {
			for _, comp := range u.child.exports {
				if sym := comp.symbolic(); u.abstract[sym] && !p.own[sym] {
					return errAt(p.root, "err:XTSE3080: a top-level package cannot contain the abstract %s %q", comp.kind, comp.name)
				}
			}
		}
	}
	// A component declared in an xsl:override has the name of no other
	// declaration in the package, whatever its import precedence, another
	// override included.
	overriding := map[string]bool{}
	for i, d := range p.decls {
		if comp := &p.comps[i]; comp.el != nil && c.overrideNodes[d] {
			sym := comp.symbolic()
			if overriding[sym] {
				return errAt(d, "err:XTSE3055: %s %q is overridden twice", comp.kind, comp.name)
			}
			overriding[sym] = true
		}
	}
	// Nor may two xsl:use-package elements give it components of one name, not
	// even those of the same package.
	n := 0
	for _, u := range p.uses {
		n += len(u.child.exports)
	}
	visible, from := make(map[string]bool, n), make(map[string]*usedPkg, n)
	for _, u := range p.uses {
		for _, comp := range u.child.exports {
			sym := comp.symbolic()
			if !u.visible[sym] && !(u.over[sym] && overriding[sym]) {
				continue
			}
			if prev := from[sym]; prev != nil {
				return errAt(u.use, "err:XTSE3050: %s %q is accepted from more than one used package", comp.kind, comp.name)
			}
			from[sym] = u
			visible[sym] = visible[sym] || u.visible[sym]
		}
	}
	// Overriding is only done with xsl:override. A template rule joins a mode
	// the same way.
	for i, d := range p.decls {
		if c.overrideNodes[d] {
			continue
		}
		if comp := &p.comps[i]; comp.el != nil {
			sym := comp.symbolic()
			if overriding[sym] {
				return errAt(d, "err:XTSE3055: %s %q is also declared in an xsl:override", comp.kind, comp.name)
			}
			if visible[sym] {
				return errAt(d, "err:XTSE3050: %s %q is accepted from a used package and cannot be redeclared outside xsl:override", comp.kind, comp.name)
			}
		}
		if _, isRule := d.AttrLocal("match"); isRule && d.Space() == NS && d.Local() == "template" {
			for _, m := range templateModeNames(d) {
				if m != "" && visible["mode#"+m] {
					return errAt(d, "err:XTSE3050: mode %q comes from a used package; template rules are added to it with xsl:override", m)
				}
			}
		}
	}
	return nil
}

// linkPackages settles what every name means in every package.
func (c *compiler) linkPackages(ss *Stylesheet) {
	if len(c.insts) < 2 {
		return
	}
	ss.pkgs = make(map[*xmltree.Node]*pkgInst, len(c.pkgOf))
	for mod, root := range c.pkgOf {
		if p := c.insts[root]; p != nil {
			ss.pkgs[mod] = p
		}
	}
	c.pkgs = ss.pkgs
	for _, p := range c.pkgOrder {
		n := len(p.own)
		for _, u := range p.uses {
			n += len(u.visible)
		}
		p.refs, p.lookup = make(map[string]string, n), make(map[string]string, n)
		link := func(sym string) {
			if _, done := p.refs[sym]; done {
				return
			}
			if from := p.down(sym); from != nil {
				p.lookup[sym] = from.qualify(sym)
				p.refs[sym] = p.up(sym, from).qualify(sym)
			}
		}
		for sym := range p.own {
			link(sym)
		}
		for _, u := range p.uses {
			for sym := range u.visible {
				link(sym)
			}
			for sym := range u.over {
				link(sym)
			}
		}
	}
}

// qualify is the name under which p's component sym is filed.
func (p *pkgInst) qualify(sym string) string {
	for i := 0; i < len(sym); i++ {
		if sym[i] == '#' {
			return scopedName(p.id, sym[i+1:])
		}
	}
	return sym
}

// down finds the copy that declares the component sym of p, nil if p has none.
func (p *pkgInst) down(sym string) *pkgInst {
	if p.own[sym] {
		return p
	}
	for _, u := range p.uses {
		if u.visible[sym] || u.over[sym] {
			if q := u.child.down(sym); q != nil {
				return q
			}
			return u.child // a mode without a declaration
		}
	}
	return nil
}

// up finds what a reference in p to its component sym, declared in from, means
// in the stylesheet as a whole.
func (p *pkgInst) up(sym string, from *pkgInst) *pkgInst {
	for ; p.via != nil; p = p.parent {
		if p.parent.own[sym] && p.via.over[sym] {
			from = p.parent
		} else if !p.via.visible[sym] {
			break
		}
	}
	return from
}

// finish turns the links into what a run asks for, once all is compiled.
func (ss *Stylesheet) finishLinks() {
	seen := map[*pkgInst]bool{}
	for _, p := range ss.pkgs {
		if seen[p] {
			continue
		}
		seen[p] = true
		p.vars, p.funcs, p.lookupFunc = map[xmltree.Name]string{}, map[funcRef]*FuncDef{}, map[funcRef]*FuncDef{}
		for _, d := range ss.globals {
			name := xmltree.Name{Space: d.name.Space, Local: d.name.Local}
			if key, ok := p.refs["variable#"+clarkName(name)]; ok {
				p.vars[name] = key
			}
		}
		for _, fd := range ss.functions {
			ref := funcRef{fd.name.Space, fd.name.Local, len(fd.params)}
			sym := "function#" + funcKey(ref.uri, ref.local, ref.arity)
			if key, ok := p.refs[sym]; ok {
				p.funcs[ref] = ss.functions[key]
			}
			if key, ok := p.lookup[sym]; ok {
				p.lookupFunc[ref] = ss.functions[key]
			}
		}
	}
}

// shows reports whether the component sym of a used package is one that the
// top-level package makes available, and so an entry point of the stylesheet
// (§2.3): only if an xsl:accept said so.
func (ss *Stylesheet) shows(sym string) bool { return ss.pkgAt(ss.principalRoot).shows(sym) }

// shows reports whether p has a component sym that is neither hidden nor private.
func (p *pkgInst) shows(sym string) bool {
	return p != nil && slices.ContainsFunc(p.exports, func(comp pkgComponent) bool { return comp.symbolic() == sym })
}

// initialTemplate is the template xsl:initial-template, of a used package if the
// principal one accepts it so that it may be named from outside.
func (ss *Stylesheet) initialTemplate() *Template {
	name := clark(NS, "initial-template")
	if key, ok := ss.refKey(ss.principalRoot, "template", name); ok {
		if t := ss.named[key]; t != nil && (t.pkg == "" || ss.shows("template#"+name)) {
			return t
		}
	}
	return ss.named[name]
}

// pkgAt is the copy the code at el is written in: the principal package for an
// element of another tree. Nil with a single package.
func (ss *Stylesheet) pkgAt(el *xmltree.Node) *pkgInst {
	if ss.pkgs == nil {
		return nil
	}
	if el != nil {
		if p := ss.pkgs[topElement(el)]; p != nil {
			return p
		}
	}
	return ss.pkgs[ss.principalRoot]
}

// refKey is the key of the component a reference at el with the expanded name
// key means, for a kind of component whose table goes by such keys (named,
// attrSets). ok is false where a package has no component of that name.
func (ss *Stylesheet) refKey(el *xmltree.Node, kind, key string) (string, bool) {
	p := ss.pkgAt(el)
	if p == nil {
		return key, true
	}
	k, ok := p.refs[kind+"#"+key]
	return k, ok
}

// modeKey is the key of the mode that name, "" for the unnamed one, means at el.
// A mode that is not declared belongs to the package that names it.
func modeKey(p *pkgInst, name string) string {
	if p == nil || name == "#current" || name == "#all" {
		return name
	}
	if name == "#unnamed" || name == "#default" {
		name = ""
	}
	if k, ok := p.refs["mode#"+name]; ok && name != "" {
		return k
	}
	return scopedName(p.id, name)
}

func (c *compiler) modeKey(el *xmltree.Node, name string) string {
	if c.pkgs == nil {
		return name
	}
	return modeKey(c.pkgs[topElement(el)], name)
}

// showName is a component's key as a message shows it.
func showName(key string) string {
	_, name := splitScoped(key)
	return name
}

// original is the key of the component that the xsl:override declaration around
// el replaces, for xsl:original (§3.5.3.3); ok is false outside of one. local is
// the name of the declaring element.
func (ss *Stylesheet) original(el *xmltree.Node, locals ...string) (key string, ok bool) {
	if ss.pkgs == nil {
		return "", false
	}
	for n := el; n != nil; n = n.Parent {
		if n.Parent == nil || n.Parent.Kind != xmltree.KindElement || n.Parent.Space() != NS || n.Parent.Local() != "override" {
			continue
		}
		for _, l := range locals {
			if n.Space() == NS && n.Local() == l {
				comp, has := componentOf(n)
				p := ss.pkgAt(n)
				if !has || p == nil {
					return "", false
				}
				for _, u := range p.uses {
					if u.use == n.Parent.Parent {
						key, ok = u.child.lookup[comp.symbolic()]
					}
				}
				return key, ok
			}
		}
	}
	return "", false
}

// modesDeclared is the declared-modes attribute of an xsl:package.
func modesDeclared(root *xmltree.Node) bool {
	v, ok := root.AttrLocal("declared-modes")
	return !ok || isXSLTTrue(xmltree.TrimSpace(v))
}

// checkLinkedModes is XTSE3085 where several packages take part: every package
// that has its modes declared may use those it declares and those it accepts.
func (c *compiler) checkLinkedModes() error {
	for _, p := range c.pkgOrder {
		if c.pkgs == nil || p.root.Local() != "package" || !modesDeclared(p.root) {
			continue
		}
		known := func(name string) bool { return p.refs["mode#"+name] != "" || p.own["mode#"+name] }
		seen := map[*xmltree.Node]bool{}
		for _, d := range p.decls {
			if top := topElement(d); !seen[top] {
				seen[top] = true
				if err := checkModeNames(top, known); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// scopedMode reports whether a mode's key is that of another package than the
// principal one.
func scopedMode(key string) bool { return key != "" && strings.IndexByte(key, pkgSep[0]) >= 0 }

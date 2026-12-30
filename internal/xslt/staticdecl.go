package xslt

import (
	"fmt"
	"github.com/tim-riep/go-xslt/internal/fileuri"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// ---------------------------------------------------------------------------
// Static variables and parameters across modules (XSLT 3.0 §3.6).
//
// A static variable/parameter is in scope for every use-when expression and
// shadow attribute that FOLLOWS it in "stylesheet tree order" — the order the
// declarations appear in when each xsl:include/xsl:import is replaced, in
// place, by the declarations of the module it names. That is a cross-module
// order, so it cannot be established one module at a time: applyStatic on the
// principal module alone runs before any included module has been loaded, and
// would leave a variable declared in an included module undefined for the rest
// of the including module (use-when-0133).
//
// This pass therefore walks the whole include/import graph in tree order ONCE,
// before any module is pruned, recording each static declaration's value with
// the IMPORT PRECEDENCE of the module that made it. applyStatic then keeps its
// per-module validation but no longer decides the value of a name this pass
// already settled.
// ---------------------------------------------------------------------------

// staticModule is one stylesheet module's slot in the import-precedence order.
// prec mirrors gatherModules' numbering exactly: a module is numbered AFTER
// every module it imports, so a higher number is a higher import precedence,
// and two sibling xsl:import elements get distinct, increasing numbers (which
// is what makes importing the SAME module twice with different static values a
// conflict — use-when-0137, W3C bug 24478). xsl:include contributes no slot of
// its own: the included module's declarations belong to the includer.
type staticModule struct {
	prec int
	done bool // numbered: a module still open imports the one being read
}

// pkgStatics is what the static variables and parameters of ONE package are: their scope
// is the package (XSLT 3.0 §9.7, "static variables and parameters are private").
type pkgStatics struct {
	// staticDecls records the effective binding of each static variable/param
	// established by the cross-module tree-order pass (staticdecl.go), with
	// the import precedence that set it. A name present here is already
	// settled: applyStatic must not overwrite it while walking one module.
	staticDecls map[string]staticDecl
	// staticRecs is every static declaration the cross-module pass met, in
	// stylesheet tree order.
	staticRecs []staticDeclRec
	staticBy   map[string]*staticModule // whose declaration of a static name is in scope during that pass
	// staticUnset names static parameters that were declared with neither a
	// @select default nor a host-supplied value. Their value is genuinely
	// UNKNOWN; use-when keeps the historical "" behaviour, but shadow-
	// attribute expansion (expandShadowAttrs) leaves the written attribute
	// alone rather than substituting an empty string.
	staticUnset  map[string]bool
	staticParams map[string]xpath.Object // static="yes" parameters, for use-when (clark name -> value)
}

// ownStatics runs load, which reads the modules of a used package, with static names of
// their own.
func (c *compiler) ownStatics(load func() error) error {
	outer, first := c.pkgStatics, len(c.moduleRoots)
	c.pkgStatics = pkgStatics{}
	err := load()
	own := c.pkgStatics
	c.pkgStatics = outer
	if c.pkgStaticsOf == nil {
		c.pkgStaticsOf = map[*xmltree.Node]*pkgStatics{}
	}
	for _, r := range c.moduleRoots[first:] {
		if top := topElement(r); c.pkgStaticsOf[top] == nil { // (else one of a package it uses itself)
			c.pkgStaticsOf[top] = &own
		}
	}
	return err
}

// staticsOf gives the static names of the package el is written in.
func (c *compiler) staticsOf(el *xmltree.Node) *pkgStatics {
	if c.pkgStaticsOf != nil {
		if s := c.pkgStaticsOf[topElement(el)]; s != nil {
			return s
		}
	}
	return &c.pkgStatics
}

// staticDeclRec is one static variable/parameter declaration, in the order the
// cross-module walk met it.
type staticDeclRec struct {
	key   string
	value xpath.Object
	unset bool
	mod   *staticModule
	el    *xmltree.Node
	kind  string
	name  string
}

// collectStaticsTreeOrder establishes every static variable/parameter in the
// include/import graph rooted at root, then applies the import-precedence
// rules to decide each name's effective value and to report XTSE3450.
func (c *compiler) collectStaticsTreeOrder(root *xmltree.Node, baseDir string) error {
	if c.staticParams == nil {
		c.staticParams = map[string]xpath.Object{}
	}
	counter := 0
	c.staticBy = map[string]*staticModule{}
	principal := &staticModule{}
	if err := c.walkStatics(root, baseDir, principal, true, &counter, map[string]bool{}, true); err != nil {
		return err
	}
	return c.resolveStaticDecls()
}

// walkStatics visits one module in stylesheet tree order. owner is the module
// whose import precedence the declarations found here belong to; owns is true
// when this call is responsible for numbering it (false for an xsl:include,
// which merges into its includer).
func (c *compiler) walkStatics(root *xmltree.Node, baseDir string, owner *staticModule, owns bool, counter *int, seen map[string]bool, isPrincipal bool) error {
	if err := c.expandShadowAttrs(root); err != nil {
		return err
	}
	// use-when="false" on a module's root excludes the whole module's
	// declarations (use-when-0116; on the principal module XSLT 3.0 §3.13.1
	// excludes all its children too, see applyStatic).
	{
		if uw, ok := useWhenAttr(root); ok {
			env := &staticEnv{el: root, params: c.staticParams, resolver: c.staticResolver(), interrupt: c.interrupt, now: c.now()}
			use, err := env.evalBool(uw)
			if err != nil {
				return errAt(root, "use-when: %v", err)
			}
			if !use {
				if owns {
					owner.prec, owner.done = *counter, true
					*counter++
				}
				return nil
			}
		}
	}
	for _, ch := range elementChildren(root) {
		if ch.Space() != NS {
			continue
		}
		if err := c.expandShadowAttrs(ch); err != nil {
			return err
		}
		switch ch.Local() {
		case "include", "import":
			if uw, ok := useWhenAttr(ch); ok {
				env := &staticEnv{el: ch, params: c.staticParams, resolver: c.staticResolver(), interrupt: c.interrupt, now: c.now()}
				use, err := env.evalBool(uw)
				if err != nil {
					return errAt(ch, "use-when: %v", err)
				}
				if !use {
					continue // as if it were not there (§3.13.1)
				}
			}
			sub, subBase, abs, ok := c.loadStaticModule(ch, baseDir, seen)
			if !ok {
				// Unloadable/embedded/cyclic: gatherModules produces the real
				// diagnostic; this pass gathers only what it can see.
				continue
			}
			var err error
			if ch.Local() == "import" {
				m := &staticModule{}
				err = c.walkStatics(sub, subBase, m, true, counter, seen, false)
			} else {
				err = c.walkStatics(sub, subBase, owner, false, counter, seen, false)
			}
			delete(seen, abs)
			if err != nil {
				return err
			}
		case "param", "variable":
			if err := c.recordStaticDecl(ch, owner); err != nil {
				return err
			}
		}
	}
	if owns {
		owner.prec, owner.done = *counter, true
		*counter++
	}
	return nil
}

// recordStaticDecl evaluates one static declaration and appends it to the
// tree-ordered list. Its @select sees the bindings made so far IN TREE ORDER
// (use-when-0137 reads $flip-flop back between three imports of the module
// that sets it), so the binding is applied immediately; precedence is settled
// afterwards by resolveStaticDecls.
func (c *compiler) recordStaticDecl(ch *xmltree.Node, owner *staticModule) error {
	st, _ := ch.AttrLocal("static")
	if !isXSLTTrue(xmltree.TrimSpace(st)) {
		return nil
	}
	if uw, ok := useWhenAttr(ch); ok {
		env := &staticEnv{el: ch, params: c.staticParams, resolver: c.staticResolver(), interrupt: c.interrupt, now: c.now()}
		use, err := env.evalBool(uw)
		if err != nil {
			return errAt(ch, "use-when: %v", err)
		}
		if !use {
			return nil
		}
	}
	name, _ := ch.AttrLocal("name")
	qn := resolveQName(ch, name)
	key := clark(qn.Space, qn.Local)

	rec := staticDeclRec{key: key, mod: owner, el: ch, kind: ch.Local(), name: name}
	if sel, ok := c.hostStaticSelect(ch, key); ok {
		env := &staticEnv{el: ch, params: c.staticParams, resolver: c.staticResolver(), interrupt: c.interrupt, now: c.now()}
		v, err := env.eval(sel)
		if err != nil {
			return errAt(ch, "static param %s: %v", name, err)
		}
		rec.value = v
	} else if sel, ok := ch.AttrLocal("select"); ok {
		env := &staticEnv{el: ch, params: c.staticParams, resolver: c.staticResolver(), interrupt: c.interrupt, now: c.now()}
		v, err := env.eval(sel)
		if err != nil {
			return errAt(ch, "static %s %s: %v", ch.Local(), name, err)
		}
		rec.value = v
	} else {
		rec.unset = true
		rec.value = ""
	}
	c.staticRecs = append(c.staticRecs, rec)
	// The declaration of the highest import precedence so far is the one in
	// scope (XSLT 3.0 §9.6): one before an xsl:import stays it after the
	// declarations of the imported module, whose precedence is lower.
	if by := c.staticBy[key]; by == nil || by == owner || by.done {
		c.staticBy[key] = owner
		c.staticParams[key] = rec.value
	}
	return nil
}

// resolveStaticDecls applies the import-precedence rules to the declarations
// collected in tree order: the HIGHEST-precedence declaration of each name
// supplies its value, and it is a static error (XTSE3450) for a declaration to
// disagree with one of the SAME name that appears EARLIER in tree order and
// has LOWER import precedence.
func (c *compiler) resolveStaticDecls() error {
	if c.staticDecls == nil {
		c.staticDecls = map[string]staticDecl{}
	}
	seenByKey := map[string][]staticDeclRec{}
	for _, rec := range c.staticRecs {
		for _, prev := range seenByKey[rec.key] {
			if prev.mod.prec < rec.mod.prec && !sameStaticValue(prev, rec) {
				return errAt(rec.el, "err:XTSE3450: static %s %q is inconsistent with a declaration of lower import precedence earlier in the stylesheet", rec.kind, rec.name)
			}
		}
		seenByKey[rec.key] = append(seenByKey[rec.key], rec)
	}
	for key, recs := range seenByKey {
		best := recs[0]
		for _, r := range recs[1:] {
			// Ties (the same module, or two modules at the same precedence)
			// go to the later declaration in tree order.
			if r.mod.prec >= best.mod.prec {
				best = r
			}
		}
		c.staticDecls[key] = staticDecl{value: best.value, unset: best.unset}
		c.staticParams[key] = best.value
		if best.unset {
			if c.staticUnset == nil {
				c.staticUnset = map[string]bool{}
			}
			c.staticUnset[key] = true
		} else if c.staticUnset != nil {
			delete(c.staticUnset, key)
		}
	}
	return nil
}

// staticDecl is the settled binding of one static variable/parameter.
type staticDecl struct {
	value xpath.Object
	unset bool
}

// sameStaticValue reports whether two declarations of the same name agree.
// They must agree in KIND as well as in value: declaring a name as a static
// xsl:variable in one module and a static xsl:param in another is inconsistent
// however the two values compare (static-023 declares both as 1).
func sameStaticValue(a, b staticDeclRec) bool {
	if a.kind != b.kind {
		return false
	}
	if a.unset != b.unset {
		return false
	}
	if a.unset {
		return true
	}
	return identicalValues(a.value, b.value)
}

// identicalValues reports whether two values are the same items (F&O's
// "identical": of the same type too, so that 1 and '1' are not), function items
// apart, which never are.
func identicalValues(a, b xpath.Object) bool {
	x, y := xpath.Items(a), xpath.Items(b)
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if !identicalItems(x[i], y[i]) {
			return false
		}
	}
	return true
}

func identicalItems(a, b xpath.Item) bool {
	switch v := a.(type) {
	case *xmltree.Node:
		return a == b
	case *xpath.Function:
		return false
	case *xpath.Array:
		w, ok := b.(*xpath.Array)
		if !ok || len(v.Members()) != len(w.Members()) {
			return false
		}
		for i, m := range v.Members() {
			if !identicalValues(m, w.Members()[i]) {
				return false
			}
		}
		return true
	case *xpath.Map:
		w, ok := b.(*xpath.Map)
		if !ok || v.Size() != w.Size() {
			return false
		}
		same := true
		v.Range(func(k xpath.Item, m xpath.Object) bool {
			o := w.Get(k)
			same = o != nil && identicalValues(m, o)
			return same
		})
		return same
	}
	x, errX := xpath.Atomize(a)
	y, errY := xpath.Atomize(b)
	if errX != nil || errY != nil || len(x) != 1 || len(y) != 1 {
		return false
	}
	p, okP := x[0].(*xpath.Atomic)
	q, okQ := y[0].(*xpath.Atomic)
	if !okP || !okQ {
		return fmt.Sprintf("%T%v", x[0], x[0]) == fmt.Sprintf("%T%v", y[0], y[0])
	}
	return p.T == q.T && p.Lexical() == q.Lexical()
}

// loadStaticModule parses the module an xsl:include/xsl:import names, without
// the binding/pruning loadFile performs (this pass IS what establishes the
// static context, so it must not recurse through that path).
func (c *compiler) loadStaticModule(el *xmltree.Node, baseDir string, seen map[string]bool) (*xmltree.Node, string, string, bool) {
	href, ok := el.AttrLocal("href")
	if !ok {
		return nil, "", "", false
	}
	hrefBase := baseDir
	if ent := el.EntityBase(); ent != "" { // as gatherModules
		hrefBase = fileuri.Dir(fileuri.StripFile(ent))
	}
	path := href
	if strings.IndexByte(path, '#') >= 0 {
		// An embedded module addressed by fragment; left to loadFile.
		return nil, "", "", false
	}
	if hrefBase != "" || c.files.Network() != nil {
		hrefBase = embeddedBaseDir(el, hrefBase, c.files.Network() != nil)
	}
	if hrefBase == "" && c.files.NoFile(path) {
		return nil, "", "", false
	}
	path = c.files.Resolve(hrefBase, xmltree.TrimSpace(path))
	if c.files.Unread(path) {
		return nil, "", "", false // loadFile reports it
	}
	abs, err := fileuri.Abs(path)
	if err != nil {
		return nil, "", "", false
	}
	if seen[abs] {
		return nil, "", "", false
	}
	data, err := c.files.ReadText(abs)
	if err != nil {
		return nil, "", "", false
	}
	doc, err := c.parseModule(data, abs)
	if err != nil {
		return nil, "", "", false
	}
	registerModule(doc, c.feat, abs)
	doc.SetBase(fileURI(abs))
	sub := xmltree.RootElement(doc)
	if sub == nil || sub.Space() != NS {
		return nil, "", "", false
	}
	seen[abs] = true
	// loadFile parses this same file again for the compile proper, from
	// the same text with the same base, and this pass changes the tree
	// only as applyStatic will again (shadow attributes, idempotent) — the
	// principal module is already shared between the two passes this way.
	// So the document is kept for it (see compiler.staticParsed).
	if c.staticParsed == nil {
		c.staticParsed = map[string][]*xmltree.Node{}
	}
	c.staticParsed[abs] = append(c.staticParsed[abs], doc)
	return sub, fileuri.Dir(abs), abs, true
}

// hasSecondaryModules reports whether root has any xsl:include/xsl:import
// child. The cross-module static pass is only needed — and only pays for its
// extra parse — when there is more than one module.
func hasSecondaryModules(root *xmltree.Node) bool {
	for _, ch := range elementChildren(root) {
		if ch.Space() == NS && (ch.Local() == "include" || ch.Local() == "import") {
			return true
		}
	}
	return false
}

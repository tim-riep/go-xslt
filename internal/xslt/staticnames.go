package xslt

import (
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// The names an expression uses are resolved when the stylesheet is compiled: a
// variable, a function or a prefix that is not declared is a static error (XPath
// 3.1 §2.3.1: XPST0008, XPST0017, XPST0081), also in a branch that is never
// evaluated. What the element an expression is written on and its ancestors
// answer is decided as it is parsed (checkNames); what may be declared anywhere
// in the stylesheet waits for the last module (checkOpenNames).

// openName is a variable or function no declaration around el settles.
type openName struct {
	el   *xmltree.Node
	uri  string
	name xpath.NameUse
}

// parseXPathFor is the function parseXPathFor for an expression of the
// stylesheet being compiled, whose names it checks.
func (c *compiler) parseXPathFor(el *xmltree.Node, src string) (*xpath.Parsed, error) {
	c.names.Reset()
	p, err := xpath.ParseNames(src, schemaLookupFor(el), &c.names)
	if err == nil && len(c.names.List) > 0 {
		err = c.checkNames(el)
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

// parsePatternFor is parseXPathFor for a pattern.
func (c *compiler) parsePatternFor(el *xmltree.Node, src string) (*xpath.Pattern, error) {
	c.names.Reset()
	p, err := xpath.ParsePatternNames(src, schemaLookupFor(el), &c.names)
	if err != nil {
		return nil, patternError(err)
	}
	if len(c.names.List) > 0 {
		if err := c.checkNames(el); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// parseAVTFor is parseXPathFor for an attribute value template.
func (c *compiler) parseAVTFor(el *xmltree.Node, src string) (*avt, error) {
	return parseAVTWith(src, el, c)
}

// checkNames checks the names c.names holds for an expression written on el.
func (c *compiler) checkNames(el *xmltree.Node) error {
	for _, u := range c.names.List {
		uri := ""
		switch {
		case u.Prefix == "":
			if u.Kind == xpath.UseFunc {
				if c.memo.isFunc(u.Local, u.Arity) {
					continue
				}
				uri = xpathFunctionsNS // the default function namespace
			} else if u.Kind == xpath.UseNodeType {
				uri = xpathDefaultNS(el)
			}
		case strings.HasPrefix(u.Prefix, "Q{"):
			uri = u.Prefix[2 : len(u.Prefix)-1]
		default:
			var ok bool
			if uri, ok = el.LookupPrefix(u.Prefix); !ok {
				switch known, isKnown := xpath.FunctionNamespace(u.Prefix); {
				case u.Kind == xpath.UseFunc && isKnown:
					uri = known
				case (u.Kind == xpath.UseType || u.Kind == xpath.UseNodeType) && isKnown:
					uri = known
				case u.Prefix == "xml" || inForwardsCompatScope(el):
					continue
				default:
					return errAt(el, "err:XPST0081: the prefix %q has no namespace binding", u.Prefix)
				}
			}
		}
		switch u.Kind {
		case xpath.UsePrefix:
			u.Rebind(uri)
		case xpath.UseType:
			if uri != xsNS && !inForwardsCompatScope(el) {
				return errAt(el, "err:XPST0051: there is no type %s", u)
			}
		case xpath.UseNodeType:
			if !inForwardsCompatScope(el) {
				if err := xpath.NodeTypeError(u, uri); err != nil {
					return errAt(el, "%v", err)
				}
			}
		case xpath.UseVar:
			if uri == NS || uri == tcErrNS {
				continue
			}
			if v := c.memo.seesLocal(el, uri, u.Local); v == nil {
				c.openNames = append(c.openNames, openName{el, uri, u})
			} else if v.hidden != "" {
				u.Ref.Local = v.hidden
			}
		case xpath.UseFunc:
			u.Rebind(uri)
			standard, _, arityOK := xpath.StandardFunction(uri, u.Local, u.Arity)
			if !standard {
				if uri == NS {
					if (u.Local != "original" || !overridesFunction(el)) && !inForwardsCompatScope(el) && !inBackwardsCompatScope(el) {
						return errAt(el, "err:XPST0017: there is no function %s() with %d arguments (xsl:original is one within an xsl:function in an xsl:override)", u, u.Arity)
					}
				} else if !hostExtension(uri, u.Local, u.Arity) {
					c.openNames = append(c.openNames, openName{el, uri, u})
				}
				continue
			}
			if arityOK {
				if u.Prefix == "" {
					c.memo.addFunc(u.Local, u.Arity)
				}
				continue
			}
			if uri == xpathFunctionsNS {
				k, ok := xsltSigs.Has(u.Local, u.Arity)
				if ok || xsltFuncs[u.Local] != nil && !k {
					continue
				}
			}
			if inForwardsCompatScope(el) {
				continue
			}
			return errAt(el, "%v", xpath.NoSuchFunction(u, uri, xsltSigs))
		}
	}
	return nil
}

// markUnread finds the global variables no expression refers to but, perhaps,
// one in the declaration of another such variable (VarDef.unread).
func (c *compiler) markUnread(ss *Stylesheet) {
	if len(ss.globals) == 0 {
		return
	}
	decls := make(map[*xmltree.Node]*VarDef, len(ss.globals))
	byName := make(map[xmltree.Name][]*VarDef, len(ss.globals))
	for _, g := range ss.globals {
		g.unread = true
		decls[g.el] = g
		name := xmltree.Name{Space: g.name.Space, Local: g.name.Local}
		byName[name] = append(byName[name], g)
	}
	reads := map[*VarDef][]xmltree.Name{} // by the variables that are unread so far
	var read func(name xmltree.Name)
	read = func(name xmltree.Name) {
		for _, g := range byName[name] {
			if g.unread {
				g.unread = false
				for _, n := range reads[g] {
					read(n)
				}
			}
		}
	}
	for _, o := range c.openNames {
		if o.name.Kind != xpath.UseVar {
			continue
		}
		name := xmltree.Name{Space: o.uri, Local: o.name.Local}
		if g := decls[topDecl(o.el)]; g != nil && g.unread {
			reads[g] = append(reads[g], name)
		} else {
			read(name)
		}
	}
}

// checkOpenNames checks the names that were left open, now that every
// declaration of ss is known.
func (c *compiler) checkOpenNames(ss *Stylesheet) error {
	c.markUnread(ss)
	if len(c.openNames) == 0 {
		return nil
	}
	globals := make(map[xmltree.Name]bool, len(ss.globals))
	for _, g := range ss.globals {
		globals[xmltree.Name{Space: g.name.Space, Local: g.name.Local}] = true
	}
	var funcs map[funcRef]bool
	var locals map[declVar]bool
	for _, o := range c.openNames {
		if o.name.Kind == xpath.UseVar {
			// A reference to a global variable must not find a local one of the
			// same name that is declared elsewhere in the same declaration.
			if locals == nil {
				locals = make(map[declVar]bool, len(c.memo.all))
				for _, v := range c.memo.all {
					locals[v] = true
				}
			}
			if locals[declVar{topDecl(o.el), o.uri, o.name.Local}] {
				if v := declAround(o.el, o.uri, o.name.Local); v == nil {
					o.name.Ref.Prefix = xpath.GlobalPrefix(o.uri)
				} else if h := c.memo.hidden[v]; h != "" {
					o.name.Ref.Local = h
				}
			}
			name := xmltree.Name{Space: o.uri, Local: o.name.Local}
			if p := ss.pkgAt(o.el); p != nil && p.vars[name] != "" || p == nil && globals[name] || inForwardsCompatScope(o.el) {
				continue
			}
			if declAround(o.el, o.uri, o.name.Local) == nil {
				err := errAt(o.el, "err:XPST0008: the variable $%s is not declared%s", o.name, c.nearVar(o, ss))
				if !c.found.openName(o, err) {
					return err
				}
			}
			continue
		}
		ref := funcRef{o.uri, o.name.Local, o.name.Arity}
		if funcs == nil {
			funcs = map[funcRef]bool{}
		}
		ok, seen := funcs[ref]
		if ss.pkgs != nil {
			_, ok = ss.funcFor(o.el, o.uri, o.name.Local, o.name.Arity)
		} else if !seen {
			_, ok = ss.functions[funcKey(o.uri, o.name.Local, o.name.Arity)]
			funcs[ref] = ok
		}
		if ok || schemaForElement(o.el) != nil || inBackwardsCompatScope(o.el) || inForwardsCompatScope(o.el) {
			// With XSLT 1.0 behavior a function that is not there is an error
			// only when it is called (§3.9.1); a constructor function of an
			// imported type is looked for then, too.
			continue
		}
		err := errAt(o.el, "err:XPST0017: there is no function %s() with %d arguments%s", o.name, o.name.Arity, nearFunc(o, ss))
		if !c.found.openName(o, err) {
			return err
		}
	}
	return nil
}

// nameMemo remembers answers of the checks above: a stylesheet uses the same
// few functions, variables and types over and over.
type nameMemo struct {
	funcs [32]struct { // functions with no prefix that exist, by funcSlot
		local string
		arity int
	}
	// locals are the local variables compiled so far in the declaration being
	// compiled. A reference that sees none of them is taken for one to a global
	// variable, and looked for around it only when there is none.
	locals []memoVar
	all    []declVar                // the local xsl:variables of the stylesheet
	hidden map[*xmltree.Node]string // the memoVar.hidden of their declarations
	types  [4]memoType              // the @as found correct last
	typeAt uint8
}

// memoVar is a declaration of a local variable.
type memoVar struct {
	uri, local string
	decl       *xmltree.Node
	hidden     string // the name it is bound as, if not local (keyOf)
}

// declVar is a local variable and the top-level declaration it is in.
type declVar struct {
	top        *xmltree.Node
	uri, local string
}

// overridesFunction reports whether el is an xsl:function in an xsl:override, or in one.
func overridesFunction(el *xmltree.Node) bool {
	for ; el != nil && el.Parent != nil; el = el.Parent {
		if p := el.Parent; p.Kind == xmltree.KindElement && p.Space() == NS && p.Local() == "override" {
			return el.Space() == NS && el.Local() == "function"
		}
	}
	return false
}

// topDecl is the top-level declaration el is in, or el.
func topDecl(el *xmltree.Node) *xmltree.Node {
	for p := el.Parent; p != nil && p.Parent != nil && p.Parent.Kind == xmltree.KindElement; p = p.Parent {
		el = p
	}
	return el
}

// startDecl begins a new top-level declaration.
func (m *nameMemo) startDecl() { m.locals = m.locals[:0] }

// keyOf is what the variable name that the xsl:variable el declares is bound as.
// The variables of a template are bound by name in one frame, whatever the
// sequence constructor they are declared in. So where the declaration has
// another variable of that name, which may be meant again after the end of the
// sequence constructor of this one (or by a function item made before), this one
// is bound, and referred to, under a name of its own.
func (m *nameMemo) keyOf(el *xmltree.Node, name xmltree.Name) string {
	top := topDecl(el)
	m.all = append(m.all, declVar{top, name.Space, name.Local})
	other := name.Space == "" && name.Local == "value" && top.Local() == "accumulator"
	number := 0
	var self *memoVar
	for i := range m.locals {
		if v := &m.locals[i]; v.decl == el {
			self, number = v, i
		} else if v.local == name.Local && v.uri == name.Space {
			other = true
		}
	}
	if !other || self == nil {
		return clark(name.Space, name.Local)
	}
	self.hidden = xpath.Hidden(name.Local, number)
	if m.hidden == nil {
		m.hidden = map[*xmltree.Node]string{}
	}
	m.hidden[el] = self.hidden
	return clark(name.Space, self.hidden)
}

// memoType is an @as and the element whose namespace declarations it was read
// under.
type memoType struct {
	as    string
	scope *xmltree.Node
}

func funcSlot(local string) int {
	if local == "" {
		return 0
	}
	return (int(local[0])*7 + int(local[len(local)-1])*3 + len(local)) & 31
}

func (m *nameMemo) isFunc(local string, arity int) bool {
	f := &m.funcs[funcSlot(local)]
	return f.arity == arity && f.local == local && local != ""
}

func (m *nameMemo) addFunc(local string, arity int) {
	f := &m.funcs[funcSlot(local)]
	f.local, f.arity = local, arity
}

// addLocal notes the variable or parameter el declares, if it is a local one.
func (m *nameMemo) addLocal(el *xmltree.Node, name xmltree.Name) {
	if p := el.Parent; p != nil && p.Parent != nil && p.Parent.Kind == xmltree.KindElement && el.Local() != "with-param" {
		m.locals = append(m.locals, memoVar{name.Space, name.Local, el, ""})
	}
}

// seesLocal returns the one of m.locals that is seen from el, or nil: it comes
// before el, and its parent is an ancestor of el (XSLT 3.0 §9.8).
func (m *nameMemo) seesLocal(el *xmltree.Node, uri, local string) *memoVar {
	for i := len(m.locals) - 1; i >= 0; i-- {
		v := &m.locals[i]
		if v.local != local || v.uri != uri || !v.decl.Before(el) || v.decl.Tree() != el.Tree() {
			continue
		}
		for e := el; e != nil && e != v.decl; e = e.Parent {
			if e.Parent == v.decl.Parent {
				if isCatch(e) {
					break
				}
				return v
			}
		}
	}
	return nil
}

// isCatch: what an xsl:try declares is not visible in its xsl:catch elements
// (XSLT 3.0 §8.3, §9.7).
func isCatch(el *xmltree.Node) bool { return el.Local() == "catch" && el.Space() == NS }

// nsScope returns the innermost element around el, or el, that declares a
// namespace (or keeps out those of its ancestors): what el.LookupPrefix
// answers depends on it alone.
func nsScope(el *xmltree.Node) *xmltree.Node {
	for ; el != nil; el = el.Parent {
		if len(el.NSDecls()) > 0 || el.NSBarrier() {
			return el
		}
	}
	return nil
}

// checkAs is the function checkAs. The answer for the name of an atomic type
// depends on the namespaces in scope alone, or on the imported schema.
func (c *compiler) checkAs(el *xmltree.Node, as string) error {
	plain := strings.HasPrefix(as, "xs:") && !strings.Contains(as, "(")
	if plain {
		scope := nsScope(el)
		for i := range c.memo.types {
			if t := &c.memo.types[i]; t.as == as && t.scope == scope && scope != nil {
				return nil
			}
		}
	}
	err := checkAs(el, as)
	if err == nil && strings.Contains(as, "(") && strings.Contains(as, ",") && !inForwardsCompatScope(el) {
		// The type an element or attribute test names must exist, too.
		_, err = c.parseXPathFor(el, "() instance of "+as)
	}
	if err == nil && plain && schemaForElement(el) == nil {
		c.memo.types[c.memo.typeAt&3] = memoType{as, nsScope(el)}
		c.memo.typeAt++
	}
	return err
}

// declAround returns the declaration of a variable that an expression on el
// sees: an xsl:variable or xsl:param before el or before one of its ancestors
// (XSLT 3.0 §9.8), or the xsl:accumulator-rule for its $value.
func declAround(el *xmltree.Node, uri, local string) *xmltree.Node {
	for e := el; e.Parent != nil; e = e.Parent {
		if e.Space() == NS {
			if e.Local() == "accumulator-rule" && uri == "" && local == "value" {
				return e
			}
		}
		if p := e.Parent; p.Space() == NS {
			switch p.Local() {
			case "stylesheet", "transform", "package", "override":
				return nil // e is a declaration of its own
			}
		}
		if isCatch(e) {
			continue
		}
		var last *xmltree.Node
		for _, s := range e.Parent.Children {
			if s == e {
				break
			}
			if s.Kind != xmltree.KindElement || s.Space() != NS || s.Local() != "variable" && s.Local() != "param" {
				continue
			}
			name, _ := s.AttrLocal("name")
			if name == local && uri == "" {
				last = s
			}
			if len(name) > len(local) && strings.Contains(name, local) {
				if n := resolveQName(s, xmltree.TrimSpace(name)); n.Local == local && n.Space == uri {
					last = s
				}
			}
		}
		if last != nil {
			return last
		}
	}
	return nil
}

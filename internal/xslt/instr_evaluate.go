package xslt

import (
	"slices"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// evEvaluate implements xsl:evaluate (XSLT 3.0): dynamically evaluate an XPath
// expression supplied as a string at run time.
//
//	@xpath          required; expression producing the XPath STRING to evaluate
//	@context-item   optional; expression for the context item
//	xsl:with-param  optional children (name + select) binding variables visible
//	                to the evaluated expression
type evEvaluate struct {
	xpath  *xpath.Parsed // expression yielding the XPath string
	ctx    *xpath.Parsed // optional context-item expression
	params []*VarDef     // xsl:with-param children
	el     *xmltree.Node // for namespace context + diagnostics
	// nsCtx is @namespace-context: an expression yielding a NODE whose
	// in-scope namespaces resolve the prefixes of the dynamic expression,
	// replacing those of the xsl:evaluate element itself (evaluate-015/027).
	nsCtx *xpath.Parsed
	// withParams is @with-params: an expression yielding a map from xs:QName
	// to value, binding additional variables for the dynamic expression
	// (evaluate-018a/b/c). It is merged with the xsl:with-param children.
	withParams  *xpath.Parsed
	baseURI     *avt   // @base-uri (an AVT): the static base URI of the dynamic expression
	schemaAware *avt   // @schema-aware (an AVT)
	as          string // @as: sequence type the result is checked/converted against
}

func (*evEvaluate) instr() {}

func init() {
	instrRegistry["evaluate"] = evCompile
}

func evCompile(c *compiler, el *xmltree.Node) (instruction, error) {
	xp, err := c.requireExpr(el, "xpath")
	if err != nil {
		return nil, err
	}
	n := &evEvaluate{xpath: xp, el: el}
	if v, ok := el.AttrLocal("context-item"); ok {
		p, perr := c.parseXPathFor(el, v)
		if perr != nil {
			return nil, errAt(el, "bad context-item %q: %v", v, perr)
		}
		n.ctx = p
	}
	if v, ok := el.AttrLocal("namespace-context"); ok {
		p, perr := c.parseXPathFor(el, v)
		if perr != nil {
			return nil, errAt(el, "bad namespace-context %q: %v", v, perr)
		}
		n.nsCtx = p
	}
	if v, ok := el.AttrLocal("with-params"); ok {
		p, perr := c.parseXPathFor(el, v)
		if perr != nil {
			return nil, errAt(el, "bad with-params %q: %v", v, perr)
		}
		n.withParams = p
	}
	if v, ok := el.AttrLocal("base-uri"); ok {
		a, perr := c.parseAVTFor(el, v)
		if perr != nil {
			return nil, errAt(el, "bad base-uri %q: %v", v, perr)
		}
		n.baseURI = a
	}
	if v, ok := el.AttrLocal("schema-aware"); ok {
		a, perr := c.parseAVTFor(el, v)
		if perr != nil {
			return nil, errAt(el, "bad schema-aware %q: %v", v, perr)
		}
		n.schemaAware = a
	}
	if v, ok := el.AttrLocal("as"); ok {
		if err := c.checkAs(el, v); err != nil {
			return nil, err
		}
		n.as = v
	}
	_, params, err := c.compileSortsAndParams(el)
	if err != nil {
		return nil, err
	}
	n.params = params
	return n, nil
}

func (n *evEvaluate) exec(eng *engine, r rt, out *xmltree.Node) error {
	v, err := n.value(eng, r)
	if err != nil {
		return err
	}
	return eng.emitSequenceValueRef(v, out) // as xsl:sequence would
}

// value computes the sequence xsl:evaluate produces, without appending it.
// evalFuncBody calls it directly so a function whose whole body is one
// xsl:evaluate returns the real sequence rather than its constructed-content
// projection (evaluate-028/029: a boolean false must stay a boolean, not
// become a truthy text node).
func (n *evEvaluate) value(eng *engine, r rt) (xpath.Object, error) {
	// 1. The target expression: the value of @xpath under the function
	// conversion rules for xs:string.
	xv, err := eng.eval(n.xpath, n.el, r)
	if err != nil {
		return nil, err
	}
	xv, ok := eng.coerceAs("xs:string", xv, n.el)
	if !ok {
		return nil, errAt(n.el, "err:XPTY0004: the value of xsl:evaluate/@xpath is not a single string")
	}
	exprStr := xpath.ToString(xv)

	// 2. The context item, position and size are absent without @context-item
	// and for an empty sequence (§10.4.2): nothing is inherited.
	er := rt{noFocus: true}
	if n.ctx != nil {
		cv, err := eng.eval(n.ctx, n.el, r)
		if err != nil {
			return nil, err
		}
		switch items := xpath.Items(cv); len(items) {
		case 0:
		case 1:
			er = rt{node: evContextNode(items[0]), pos: 1, size: 1}
		default:
			return nil, errAt(n.el, "err:XTTE3210: xsl:evaluate/@context-item selects %d items", len(items))
		}
	}

	// 3. The static context (§10.4.1): the namespaces are those of the
	// xsl:evaluate element unless @namespace-context names a node, whose
	// default namespace is then also the one for elements and types.
	nsEl := n.el
	ov := evalOverride{dynamic: true}
	if n.nsCtx != nil {
		nv, err := eng.eval(n.nsCtx, n.el, r)
		if err != nil {
			return nil, err
		}
		nitems := xpath.Items(nv)
		if len(nitems) == 1 {
			nsEl, ok = nitems[0].(*xmltree.Node)
		}
		if len(nitems) != 1 || !ok {
			return nil, errAt(n.el, "err:XTTE3170: the value of xsl:evaluate/@namespace-context is not a single node")
		}
		ov.dns, _ = nsEl.LookupPrefix("")
		ov.hasDNS = true
	}
	if n.baseURI != nil {
		base, err := eng.evalAVT(n.baseURI, n.el, r)
		if err != nil {
			return nil, err
		}
		ov.base, ov.hasBase = base, true
	}
	ov.noSchema = true
	if n.schemaAware != nil {
		v, err := eng.evalAVT(n.schemaAware, n.el, r)
		if err != nil {
			return nil, err
		}
		switch v = xmltree.TrimSpace(v); v {
		case "yes", "true", "1":
			// (Without an imported schema there is nothing more to see.)
			ov.noSchema = schemaForElement(n.el) == nil
		case "no", "false", "0":
		default:
			return nil, errAt(n.el, "err:XTDE0030: %q is not a permitted value of xsl:evaluate/@schema-aware", v)
		}
	}

	// 4. The variables. All of them are evaluated before the first is bound,
	// for they are none of the stylesheet's.
	vals := make([]xpath.Object, len(n.params))
	for i, p := range n.params {
		if vals[i], err = eng.evalVarDef(p, r); err != nil {
			return nil, err
		}
	}
	var dyn []xmltree.Name
	var withParams *xpath.Map
	if n.withParams != nil {
		wv, err := eng.eval(n.withParams, n.el, r)
		if err != nil {
			return nil, err
		}
		if items := xpath.Items(wv); len(items) == 1 {
			withParams, _ = items[0].(*xpath.Map)
		}
		if withParams == nil {
			return nil, errAt(n.el, "err:XTTE3165: xsl:evaluate/@with-params must be a map")
		}
		for _, k := range withParams.Keys() {
			a, isAtomic := k.(*xpath.Atomic)
			if isAtomic {
				var qn xmltree.Name
				if qn, isAtomic = a.QNameValue(); isAtomic {
					dyn = append(dyn, qn)
				}
			}
			if !isAtomic {
				return nil, errAt(n.el, "err:XTTE3165: the keys of xsl:evaluate/@with-params must be xs:QName values")
			}
		}
	}

	parsed, err := eng.evParse(n, exprStr, nsEl, dyn, !ov.noSchema)
	if err != nil {
		return nil, evStaticError(n.el, err)
	}

	// 5. Evaluation.
	eng.pushScope()
	defer eng.popScope()
	for i, p := range n.params {
		eng.bindVar(p.name, vals[i])
	}
	if withParams != nil {
		for i, k := range withParams.Keys() {
			eng.bindVar(dyn[i], withParams.Get(k))
		}
	}
	home := eng.evalHome
	eng.evalHome = n.el
	v, err := eng.evalWith(parsed, nsEl, er, ov)
	eng.evalHome = home
	if err != nil {
		if strings.HasPrefix(tcExtractCode(err.Error()), "XPST") {
			// A name that means nothing is found out only now.
			return nil, evStaticError(n.el, err)
		}
		return nil, err
	}
	if n.as != "" {
		if v, ok = eng.coerceAs(n.as, v, n.el); !ok {
			return nil, errAt(n.el, "err:XPTY0004: the result of xsl:evaluate does not match its type %q", n.as)
		}
	}
	return v, nil
}

// evStaticError is XTDE3160, the dynamic error of an xsl:evaluate whose target
// expression has the static error err (XSLT 3.0 §10.4.1).
func evStaticError(el *xmltree.Node, err error) error {
	return errAt(el, "err:XTDE3160: the target expression of xsl:evaluate is not valid: %s",
		strings.Replace(err.Error(), "err:", "", 1))
}

// maxEvParsed bounds the expressions kept for one instruction.
const maxEvParsed = 256

// evText is the text of a target expression with the element of
// @namespace-context whose namespaces it is read with (nil: those of the
// instruction): what an expression remembers of itself depends on them.
type evText struct {
	text  string
	scope *xmltree.Node
	dns   string // the default namespace, which an element without one ends
}

// evScope returns the element el has its namespaces from: the nearest one that
// declares any, or el itself where that does not say it all (NSBarrier).
func evScope(el *xmltree.Node) *xmltree.Node {
	for n := el; n != nil && n.Kind == xmltree.KindElement; n = n.Parent {
		switch {
		case n.NSBarrier():
			return el
		case len(n.NSDecls()) > 0:
			return n
		}
	}
	return el
}

// evParsed is a target expression an instruction has parsed.
type evParsed struct {
	p       *xpath.Parsed
	uses    []xpath.NameUse
	checked bool // the names mean something in the context of the instruction alone
}

// evParse parses text for instruction n, or returns what it parsed before (a
// loop mostly evaluates a few expressions over and over), and reports the static
// errors of its names, with the namespaces of nsEl and the variables dyn besides
// those of the xsl:with-param children.
func (eng *engine) evParse(n *evEvaluate, text string, nsEl *xmltree.Node, dyn []xmltree.Name, schemaAware bool) (*xpath.Parsed, error) {
	const key = "evaluate-parsed"
	all, _ := eng.scratch[key].(map[*evEvaluate]map[evText]*evParsed)
	own := nsEl == n.el
	at := evText{text: text}
	if !own {
		at.scope = evScope(nsEl)
		at.dns, _ = nsEl.LookupPrefix("")
	}
	if e := all[n][at]; e != nil && !schemaAware {
		if !e.checked || dyn != nil {
			return e.p, eng.evCheckNames(n, e.uses, nsEl, dyn, false)
		}
		return e.p, nil
	}
	var u xpath.NameUses
	var p *xpath.Parsed
	var err error
	if schemaAware {
		p, err = xpath.ParseNames(text, schemaLookupFor(n.el), &u)
	} else {
		p, err = xpath.ParseWithheldSchema(text, &u)
	}
	if err != nil {
		return nil, err
	}
	err = eng.evCheckNames(n, u.List, nsEl, dyn, schemaAware)
	if schemaAware || !own && nsEl.Root().Streamed() {
		return p, err // (the memo would keep a streamed record)
	}
	if all == nil {
		all = map[*evEvaluate]map[evText]*evParsed{}
		if eng.scratch == nil {
			eng.scratch = map[string]any{}
		}
		eng.scratch[key] = all
	}
	if len(all[n]) >= maxEvParsed || all[n] == nil {
		all[n] = map[evText]*evParsed{}
	}
	all[n][at] = &evParsed{p: p, uses: u.List, checked: err == nil && dyn == nil}
	return p, err
}

// evCheckNames reports the first name of a target expression that is not in its
// static context (XSLT 3.0 §10.4.1): a variable that is no parameter of the
// instruction, whatever the stylesheet declares, a function that is neither a
// standard one nor a public one of the containing package, an unbound prefix.
func (eng *engine) evCheckNames(n *evEvaluate, uses []xpath.NameUse, nsEl *xmltree.Node, dyn []xmltree.Name, schemaAware bool) error {
	for _, u := range uses {
		uri := ""
		switch {
		case u.Prefix == "":
			if u.Kind == xpath.UseFunc {
				uri = xpathFunctionsNS
			}
		case strings.HasPrefix(u.Prefix, "Q{"):
			uri = u.Prefix[2 : len(u.Prefix)-1]
		default:
			var ok bool
			if uri, ok = nsEl.LookupPrefix(u.Prefix); ok || u.Prefix == "xml" {
				break
			}
			if u.Kind == xpath.UseFunc || u.Kind == xpath.UseType || u.Kind == xpath.UseNodeType {
				uri, ok = xpath.FunctionNamespace(u.Prefix)
			}
			if !ok {
				return errAt(n.el, "err:XPST0081: the prefix %q has no namespace binding", u.Prefix)
			}
		}
		switch u.Kind {
		case xpath.UseNodeType:
			if u.Prefix == "" {
				uri = xpathDefaultNS(nsEl)
			}
			if err := xpath.NodeTypeError(u, uri); err != nil && !schemaAware {
				return errAt(n.el, "%v", err)
			}
		case xpath.UseType:
			if uri != xsNS && !schemaAware {
				return errAt(n.el, "err:XPST0051: there is no type %s", u)
			}
		case xpath.UseVar:
			is := func(name xmltree.Name) bool { return name.Space == uri && name.Local == u.Local }
			if !slices.ContainsFunc(dyn, is) && !slices.ContainsFunc(n.params, func(p *VarDef) bool { return is(p.name) }) {
				return errAt(n.el, "err:XPST0008: $%s is no parameter of the xsl:evaluate instruction", u)
			}
		case xpath.UseFunc:
			u.Rebind(uri)
			if standard, _, ok := xpath.StandardFunction(uri, u.Local, u.Arity); standard {
				if !ok || uri == xpathFunctionsNS && evNotAvailable[u.Local] {
					return errAt(n.el, "err:XPST0017: there is no function %s#%d in the static context of xsl:evaluate", u, u.Arity)
				}
				continue
			}
			fd, ok := eng.userFunc(n.el, uri, u.Local, u.Arity)
			if !ok && schemaAware {
				continue // perhaps the constructor function of an imported type
			}
			visible := ok && funcPubliclyVisible(fd)
			if p := eng.sheet.pkgAt(n.el); ok && p != nil {
				// An accepted function has the visibility the package gave it.
				visible = p.shows("function#" + clark(uri, u.Local) + "#" + itoa(u.Arity))
			}
			if !visible {
				return errAt(n.el, "err:XPST0017: there is no public function %s#%d", u, u.Arity)
			}
		}
	}
	return nil
}

// evContextNode is the node that stands for an item given as @context-item: the
// node itself, or a text node standing for another item, as in xsl:for-each.
func evContextNode(it xpath.Item) *xmltree.Node {
	if nd, ok := it.(*xmltree.Node); ok {
		return nd
	}
	return itemText(it, true)
}

// evNotAvailable lists the functions XSLT defines itself, those that XPath 3.1
// has as well left out: the static context of a target expression does not have
// them (XSLT 3.0 §10.4.1, §G.2).
var evNotAvailable = map[string]bool{
	"accumulator-after": true, "accumulator-before": true, "available-system-properties": true,
	"copy-of": true, "current": true, "current-group": true, "current-grouping-key": true,
	"current-merge-group": true, "current-merge-key": true, "current-output-uri": true,
	"document": true, "element-available": true, "function-available": true, "key": true,
	"regex-group": true, "snapshot": true, "stream-available": true, "system-property": true,
	"type-available": true, "unparsed-entity-public-id": true, "unparsed-entity-uri": true,
}

// funcPubliclyVisible reports whether a stylesheet function's visibility makes
// it reachable from OUTSIDE the code of its own package — which is what both
// the static context of xsl:evaluate and the choice of an initial entry
// function require. The default visibility of a component declaration is
// private (XSLT 3.0 §3.5.1), so a function that says nothing is not reachable.
func funcPubliclyVisible(fd *FuncDef) bool {
	switch fd.visibility {
	case "public", "final":
		return true
	}
	return false
}

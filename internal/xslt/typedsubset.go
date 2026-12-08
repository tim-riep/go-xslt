package xslt

import (
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// A typed parameter's check skipped for a value known to pass it.
//
// A template typed element(order)* that walks a list by calling itself with
// subsequence($nodes, 2) has every node of the shrinking list tested against
// the type on every call: 500 nodes at the first level, 499 at the next, a
// comparison of kind and expanded name per node, for a value whose items are
// all items of a variable that was itself bound to that very type. The check
// is skipped when the with-param's select is a subset shape over a variable
// reference (xpath.Parsed.SubsetOfVar) that lexically resolves to a local
// xsl:variable or a template's or function's xsl:param whose declared type
// has the same plain node item type (xpath.PlainNodeSeqType) read under the
// same default element namespace, and the receiving parameter's type admits
// any number of them ('*'). Such a declaration's value always passed its own
// check when it was bound — a with-param's or tunnel value, a function's
// argument, a select's value (evalVarDef) — except for a value built from a
// sequence-constructor BODY, which evalVarDef does not check: so the variable
// must have a select, and the param no content (an unsupplied one without a
// default is bound to the empty sequence, a subset of anything). The
// reference is resolved the way the stylesheet's own scoping rules do, to
// the nearest preceding declaration of the name walking up from the
// with-param, never past the template or function; a path that leaves an
// xsl:catch, xsl:fallback or xsl:on-completion declines, since the scope of
// a variable declared beside those is not what the walk would find. Only an
// unprefixed name is resolved (the clark key of both the reference and the
// declaration is then the local name). The decision depends only on the
// stylesheet and is made once per run for each (with-param, param) pair,
// in eng.scratch.
type typedSubsetMemo struct {
	m map[[2]*VarDef]bool
}

const typedSubsetKey = "typedSubset"

// suppliedKnownToMatch reports whether the value cp supplies to the typed
// parameter p is known to match p.as without testing it.
func (eng *engine) suppliedKnownToMatch(cp, p *VarDef) bool {
	if eng.scratch == nil {
		eng.scratch = map[string]any{}
	}
	memo, ok := eng.scratch[typedSubsetKey].(*typedSubsetMemo)
	if !ok {
		memo = &typedSubsetMemo{m: map[[2]*VarDef]bool{}}
		eng.scratch[typedSubsetKey] = memo
	}
	key := [2]*VarDef{cp, p}
	if v, ok := memo.m[key]; ok {
		return v
	}
	v := suppliedSubsetOfTyped(cp, p)
	memo.m[key] = v
	return v
}

// suppliedSubsetOfTyped is the decision suppliedKnownToMatch memoizes.
func suppliedSubsetOfTyped(cp, p *VarDef) bool {
	if cp == nil || p == nil || cp.sel == nil || cp.el == nil || p.el == nil || p.as == "" || cp.hasStatic {
		return false
	}
	if schemaForElement(p.el) != nil || schemaForElement(cp.el) != nil {
		return false // a type test may read annotations: the general check answers
	}
	want, occur, ok := xpath.PlainNodeSeqType(p.as)
	if !ok || occur != '*' {
		return false
	}
	prefix, local, ok := cp.sel.SubsetOfVar()
	if !ok || prefix != "" {
		return false
	}
	decl := lexicalLocalDecl(cp.el, local)
	if decl == nil {
		return false
	}
	as, ok := decl.AttrLocal("as")
	if !ok {
		return false
	}
	have, _, ok := xpath.PlainNodeSeqType(as)
	if !ok || have != want {
		return false
	}
	if want.NeedsDefaultElemNS() && xpathDefaultNS(decl) != xpathDefaultNS(p.el) {
		return false
	}
	return true
}

// lexicalLocalDecl finds the local xsl:variable or xsl:param declaring the
// unprefixed name that a reference written on el resolves to: the nearest
// preceding sibling of el or of one of its ancestors, up to the enclosing
// xsl:template or xsl:function. It declines (nil) for a global, a static
// variable, a variable without a select, a param of anything but a template
// or function or with content, and a path through xsl:catch, xsl:fallback or
// xsl:on-completion.
func lexicalLocalDecl(el *xmltree.Node, local string) *xmltree.Node {
	for e := el; e != nil && e.Parent != nil; e = e.Parent {
		if e.Name.Space == NS {
			switch e.Name.Local {
			case "template", "function", "stylesheet", "transform", "package", "override":
				return nil
			case "catch", "fallback", "on-completion":
				return nil
			}
		}
		sibs := e.Parent.Children
		i := len(sibs) - 1
		for ; i >= 0 && sibs[i] != e; i-- {
		}
		for i--; i >= 0; i-- {
			s := sibs[i]
			if s.Kind != xmltree.KindElement || s.Name.Space != NS || (s.Name.Local != "variable" && s.Name.Local != "param") {
				continue
			}
			name, _ := s.AttrLocal("name")
			name = strings.TrimSpace(name)
			if name != local {
				if strings.ContainsAny(name, ":{") {
					// A prefixed or braced name may denote the same expanded
					// name, or a different one: not resolved here.
					if strings.HasSuffix(name, ":"+local) || strings.HasSuffix(name, "}"+local) {
						return nil
					}
				}
				continue
			}
			if v, ok := s.AttrLocal("static"); ok && isXSLTTrue(strings.TrimSpace(v)) {
				return nil
			}
			_, hasSelect := s.AttrLocal("select")
			if s.Name.Local == "variable" {
				if hasSelect {
					return s
				}
				return nil
			}
			if s.Parent != nil && s.Parent.Name.Space == NS &&
				(s.Parent.Name.Local == "template" || s.Parent.Name.Local == "function") && (hasSelect || noContent(s)) {
				return s
			}
			return nil
		}
	}
	return nil
}

// noContent reports whether el has no content but white space.
func noContent(el *xmltree.Node) bool {
	for _, c := range el.Children {
		switch c.Kind {
		case xmltree.KindText:
			if strings.TrimSpace(c.Value) != "" {
				return false
			}
		case xmltree.KindComment, xmltree.KindPI:
		default:
			return false
		}
	}
	return true
}

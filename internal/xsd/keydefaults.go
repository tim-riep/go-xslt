package xsd

import (
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// An attribute that an element does not have, but whose use gives it a default
// or fixed value, is an attribute of that element for an identity constraint:
// a key-sequence holds [schema actual value]s, and "default or fixed value
// constraints may play a part in key-sequences" (Structures 1.1 §3.11.4 clause
// 3 and its Note; 1.0 says the same of its [schema normalized value]). The text
// makes no difference between key, unique and keyref, nor between the ways a
// field can be written, so such an attribute also counts for "at most one node".

// fieldAttrs lists the attributes a field's XPath can select, one entry for
// each of its alternatives that ends in an attribute step.
type fieldAttrs struct {
	alts []fieldAttr
	// one: the field is one attribute of the target, by name. An instance that
	// has it leaves nothing to look for.
	one bool
}

// fieldAttr is one alternative of a field that ends in an attribute step.
type fieldAttr struct {
	owner *xpath.Parsed // the elements the attribute is one of; nil: the target
	name  xname
	// any is "*" and anyLocal is "p:*".
	any, anyLocal bool
}

func (a *fieldAttr) matches(n xname) bool {
	switch {
	case a.any:
		return true
	case a.anyLocal:
		return n.Space == a.name.Space
	}
	return n == a.name
}

// value is the use's default or fixed value.
func (u *attrUse) value() string {
	if u.hasFixed {
		return u.fixed
	}
	return u.def
}

// fieldAttrsOf reads the attribute steps of a field's XPath, which
// validateIdentityXPath has accepted.
func fieldAttrsOf(expr string, node *xmltree.Node) fieldAttrs {
	var out fieldAttrs
	paths := strings.Split(strings.Join(xmlFields(expr), ""), "|")
	for _, p := range paths {
		i := strings.LastIndexByte(p, '/')
		last := p[i+1:]
		name, ok := strings.CutPrefix(last, "@")
		if !ok {
			if name, ok = strings.CutPrefix(last, "attribute::"); !ok {
				continue
			}
		}
		var a fieldAttr
		prefix, local, prefixed := strings.Cut(name, ":")
		if !prefixed {
			local = name
			a.any = name == "*"
		} else {
			a.name.Space, _ = node.LookupPrefix(prefix)
			a.anyLocal = local == "*"
		}
		a.name.Local = local
		owner := ""
		if i >= 0 {
			owner = p[:i]
		}
		if owner == "./" { // ".//@a": the target and everything below it
			owner = "descendant-or-self::*"
		}
		if owner != "" && owner != "." {
			parsed, err := xpath.Parse(owner)
			if err != nil {
				continue
			}
			a.owner = parsed
		}
		out.alts = append(out.alts, a)
	}
	out.one = len(paths) == 1 && len(out.alts) == 1 && out.alts[0].owner == nil && !out.alts[0].any && !out.alts[0].anyLocal
	return out
}

// defaultedAttrs finds the absent attributes with a default or fixed value that
// a field selects from target: how many there are, and one of them.
func (s *Schema) defaultedAttrs(ic *identityConstraint, a *fieldAttrs, target *xmltree.Node, defNS string) (use *attrUse, n int, err error) {
	if !s.attrDefaults {
		return nil, 0, nil
	}
	type found struct {
		el *xmltree.Node
		u  *attrUse
	}
	var buf [4]found
	seen := buf[:0]
	look := func(el *xmltree.Node, alt *fieldAttr) {
		if el.Kind != xmltree.KindElement {
			return
		}
		ct, ok := s.elementTypeOf(el).(*ComplexType)
		if !ok {
			return
		}
		uses, _ := s.effectiveAttrs(ct)
	next:
		for _, u := range uses {
			if u.prohibited || !u.hasDefault && !u.hasFixed || !alt.matches(u.decl.name) {
				continue
			}
			for _, at := range el.Attrs {
				if nameOf(at) == u.decl.name {
					continue next
				}
			}
			for _, f := range seen { // two alternatives may select one attribute
				if f.el == el && f.u == u {
					continue next
				}
			}
			seen = append(seen, found{el, u})
		}
	}
	for i := range a.alts {
		alt := &a.alts[i]
		if alt.owner == nil {
			look(target, alt)
			continue
		}
		owners, err := s.evalNodes(ic, alt.owner, target, defNS, false) // the field's own nodes are still in the scratch array
		if err != nil {
			return nil, 0, ErrUnsupported
		}
		for _, el := range owners {
			look(el, alt)
		}
	}
	if len(seen) == 0 {
		return nil, 0, nil
	}
	return seen[0].u, len(seen), nil
}

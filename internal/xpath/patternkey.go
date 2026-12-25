package xpath

import (
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// What a pattern asks of a node at least, so that a host with many patterns
// files them by it and matches a node against the few it may match.

// LastNames calls yield with the node kind and the local name each
// alternative of p requires of a node. It returns false, having called
// yield or not, when some alternative does not require a name.
func (p *Pattern) LastNames(yield func(kind xmltree.Kind, local string)) bool {
	if len(p.exprAlts) > 0 || len(p.alts) == 0 {
		return false
	}
	for _, alt := range p.alts {
		if len(alt.Steps) == 0 {
			return false
		}
		st := alt.Steps[len(alt.Steps)-1]
		t := &st.Test
		if st.Postfix != nil || t.Kind != testName || t.AnyName || t.Local == "" || t.TypedElem || t.SchemaType != nil {
			return false
		}
		switch st.Axis {
		case "child":
			yield(xmltree.KindElement, t.Local)
		case "attribute":
			yield(xmltree.KindAttribute, t.Local)
		default:
			return false
		}
	}
	return true
}

// AttrNeed is a condition on one attribute in no namespace that a node must
// meet to match a pattern: [@type = 'a'], [contains(@class, ' x ')].
type AttrNeed struct {
	Name  string
	op    byte // '=', 'c' contains, 's' starts-with
	value string
}

// Met reports whether an untyped attribute of value v, or none, meets n.
func (n *AttrNeed) Met(v string, has bool) bool {
	switch n.op {
	case '=':
		return has && v == n.value
	case 'c':
		return strings.Contains(v, n.value)
	}
	return strings.HasPrefix(v, n.value)
}

// AttrNeeds appends to dst the conditions p's one alternative puts on the
// attributes of the node itself; none for a pattern of several.
func (p *Pattern) AttrNeeds(dst []AttrNeed) []AttrNeed {
	if len(p.exprAlts) > 0 || len(p.alts) != 1 || len(p.alts[0].Steps) == 0 {
		return dst
	}
	st := p.alts[0].Steps[len(p.alts[0].Steps)-1]
	if st.Axis != "child" || st.Postfix != nil {
		return dst
	}
	for _, pr := range st.Preds {
		dst = attrNeeds(dst, pr)
	}
	return dst
}

func attrNeeds(dst []AttrNeed, e Expr) []AttrNeed {
	switch v := e.(type) {
	case *BinaryExpr:
		if v.Op == "and" {
			return attrNeeds(attrNeeds(dst, v.L), v.R)
		}
	case *CompareExpr:
		if v.Kind != compGeneral || v.Op != "=" {
			return dst
		}
		a, ok := ownAttr(v.L)
		lit := v.R
		if !ok {
			a, ok = ownAttr(v.R)
			lit = v.L
		}
		if s, isStr := stringLiteral(lit); ok && isStr {
			return append(dst, AttrNeed{a, '=', s})
		}
	case *FuncCall:
		if v.Prefix != "" || len(v.Args) != 2 || v.Local != "contains" && v.Local != "starts-with" {
			return dst
		}
		a, ok := ownAttr(v.Args[0])
		if s, isStr := stringLiteral(v.Args[1]); ok && isStr && s != "" {
			return append(dst, AttrNeed{a, v.Local[0], s})
		}
	}
	return dst
}

// ownAttr is the name of an expression @name.
func ownAttr(e Expr) (string, bool) {
	p, ok := e.(*PathExpr)
	if !ok || p.Start != nil || p.Absolute || len(p.Steps) != 1 {
		return "", false
	}
	st := p.Steps[0]
	t := &st.Test
	if st.Axis != "attribute" || len(st.Preds) > 0 || st.Postfix != nil || t.Kind != testName || t.AnyName || t.WildNS ||
		t.Prefix != "" || t.URI != "" || t.Local == "" || t.TypedElem || t.SchemaType != nil {
		return "", false
	}
	return t.Local, true
}

func stringLiteral(e Expr) (string, bool) {
	l, ok := e.(*LiteralExpr)
	if !ok {
		return "", false
	}
	switch v := l.Val.(type) {
	case string:
		return v, true
	case *Atomic:
		if v.T == XSstring {
			return v.s, true
		}
	}
	return "", false
}

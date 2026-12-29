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
	for _, alt := range p.alts {
		if !lastNames(alt, yield) {
			return false
		}
	}
	for _, ex := range p.exprAlts {
		if !lastNames(ex, yield) {
			return false
		}
	}
	return len(p.alts)+len(p.exprAlts) > 0
}

func lastNames(ex Expr, yield func(kind xmltree.Kind, local string)) bool {
	switch e := ex.(type) {
	case *SequenceExpr:
		return len(e.Items) == 1 && lastNames(e.Items[0], yield)
	case *FilterExpr:
		return lastNames(e.Primary, yield)
	case *UnionExpr:
		return lastNames(e.L, yield) && lastNames(e.R, yield)
	case *IntersectExceptExpr:
		return lastNames(e.L, yield)
	case *PathExpr:
		if len(e.Steps) == 0 {
			return e.Start != nil && lastNames(e.Start, yield)
		}
		st := e.Steps[len(e.Steps)-1]
		if st.Postfix != nil {
			return lastNames(st.Postfix, yield)
		}
		t := &st.Test
		if t.Kind != testName || t.AnyName || t.Local == "" || t.TypedElem || t.SchemaType != nil {
			return false
		}
		switch st.Axis {
		case "child", "descendant":
			yield(xmltree.KindElement, t.Local)
			return true
		case "attribute":
			yield(xmltree.KindAttribute, t.Local)
			return true
		}
	}
	return false
}

// NeedKey names what a ValueNeed is about: an attribute in no namespace, or a
// child element, by its local name alone.
type NeedKey struct {
	Child bool
	Name  string
}

// ValueNeed is a condition on the value of one attribute or child element that a
// node must meet to match a pattern: [@type = 'a'], [contains(@class, ' x ')],
// [p:code = 'a'].
type ValueNeed struct {
	NeedKey
	op    byte // '=', 'c' contains, 's' starts-with
	value string
}

// Met reports whether the need is met by an untyped attribute of value v, by v
// as the value of the one child element of that name (whatever its namespace:
// a need met in this way says nothing, one not met says the pattern does not
// match), or by neither being there.
func (n *ValueNeed) Met(v string, has bool) bool {
	switch n.op {
	case '=':
		return has && v == n.value
	case 'c':
		return strings.Contains(v, n.value)
	}
	return strings.HasPrefix(v, n.value)
}

// ValueNeeds appends to dst the conditions p's one alternative puts on the
// attributes and children of the node itself; none for a pattern of several.
func (p *Pattern) ValueNeeds(dst []ValueNeed) []ValueNeed {
	if len(p.exprAlts) > 0 || len(p.alts) != 1 || len(p.alts[0].Steps) == 0 {
		return dst
	}
	st := p.alts[0].Steps[len(p.alts[0].Steps)-1]
	if st.Axis != "child" || st.Postfix != nil {
		return dst
	}
	for _, pr := range st.Preds {
		dst = valueNeeds(dst, pr)
	}
	return dst
}

func valueNeeds(dst []ValueNeed, e Expr) []ValueNeed {
	switch v := e.(type) {
	case *BinaryExpr:
		if v.Op == "and" {
			return valueNeeds(valueNeeds(dst, v.L), v.R)
		}
	case *CompareExpr:
		if v.Kind != compGeneral || v.Op != "=" {
			return dst
		}
		k, ok := ownValue(v.L)
		lit := v.R
		if !ok {
			k, ok = ownValue(v.R)
			lit = v.L
		}
		if s, isStr := stringLiteral(lit); ok && isStr {
			return append(dst, ValueNeed{k, '=', s})
		}
	case *FuncCall:
		if v.Prefix != "" || len(v.Args) != 2 || v.Local != "contains" && v.Local != "starts-with" {
			return dst
		}
		k, ok := ownValue(v.Args[0])
		if s, isStr := stringLiteral(v.Args[1]); ok && isStr && s != "" {
			return append(dst, ValueNeed{k, v.Local[0], s})
		}
	}
	return dst
}

// ownValue is what an expression @name or p:name reads.
func ownValue(e Expr) (NeedKey, bool) {
	p, ok := e.(*PathExpr)
	if !ok || p.Start != nil || p.Absolute || len(p.Steps) != 1 {
		return NeedKey{}, false
	}
	st := p.Steps[0]
	t := &st.Test
	if len(st.Preds) > 0 || st.Postfix != nil || t.Kind != testName || t.AnyName || t.Local == "" || t.TypedElem || t.SchemaType != nil {
		return NeedKey{}, false
	}
	switch st.Axis {
	case "attribute":
		if !t.WildNS && t.Prefix == "" && t.URI == "" {
			return NeedKey{Name: t.Local}, true
		}
	case "child":
		return NeedKey{Child: true, Name: t.Local}, true
	}
	return NeedKey{}, false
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

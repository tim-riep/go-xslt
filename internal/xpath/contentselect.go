package xpath

import "github.com/tim-riep/go-xslt/internal/xmltree"

// ContentPart says which part of an element an expression selects, evaluated with
// the element as its context item.
type ContentPart uint8

const (
	ContentAttrs    ContentPart = 1 << iota // every attribute
	ContentChildren                         // every child, whatever its kind
)

// ContentOf reports what p selects when it is @*, node() or both, in document
// order: "@*|node()", "@*, node()", "@*|*|text()|comment()|processing-instruction()".
// It is 0 for anything else. For a node without attributes and children each of
// them is empty.
func (p *Parsed) ContentOf() ContentPart {
	if s, ok := p.root.(*SequenceExpr); ok {
		var all ContentPart
		for _, it := range s.Items {
			c := contentOf(it)
			if c == 0 || all&c != 0 || all&ContentChildren != 0 {
				return 0
			}
			all |= c
		}
		return all
	}
	return contentOf(p.root)
}

const childKinds = 1<<xmltree.KindElement | 1<<xmltree.KindText | 1<<xmltree.KindComment | 1<<xmltree.KindPI

func contentOf(e Expr) ContentPart {
	kinds, ok := stepKinds(e)
	if !ok {
		return 0
	}
	var c ContentPart
	if kinds&(1<<xmltree.KindAttribute) != 0 {
		c = ContentAttrs
	}
	switch kinds & childKinds {
	case childKinds:
		return c | ContentChildren
	case 0:
		return c
	}
	return 0
}

// stepKinds is the set of kinds, as bits 1<<Kind, of which e, a union of steps
// without predicates, selects every attribute or child.
func stepKinds(e Expr) (kinds uint8, ok bool) {
	switch e := e.(type) {
	case *SequenceExpr:
		if len(e.Items) == 1 {
			return stepKinds(e.Items[0])
		}
	case *UnionExpr:
		l, okL := stepKinds(e.L)
		r, okR := stepKinds(e.R)
		return l | r, okL && okR
	case *PathExpr:
		if e.Start != nil || e.Absolute || len(e.Steps) != 1 {
			return 0, false
		}
		st := e.Steps[0]
		if t := &st.Test; st.Postfix != nil || len(st.Preds) > 0 || t.TypedElem || t.SchemaType != nil || t.TypeName != "" || t.PITarget != "" {
			return 0, false
		}
		switch st.Axis {
		case "attribute":
			if st.Test.Kind == testNode || isStar(&st.Test) {
				return 1 << xmltree.KindAttribute, true
			}
		case "child":
			switch st.Test.Kind {
			case testNode:
				return childKinds, true
			case testText:
				return 1 << xmltree.KindText, true
			case testComment:
				return 1 << xmltree.KindComment, true
			case testPI:
				return 1 << xmltree.KindPI, true
			case testName:
				if isStar(&st.Test) {
					return 1 << xmltree.KindElement, true
				}
			}
		}
	}
	return 0, false
}

// isStar reports whether t is the name test "*".
func isStar(t *NodeTest) bool {
	return t.Kind == testName && t.AnyName && t.Prefix == "" && !t.Braced && !t.WildNS
}

// MayKinds is the set of node kinds, as bits 1<<Kind, that p may match: it never
// leaves out one that p does match.
func (p *Pattern) MayKinds() uint8 {
	if p.kindOnly {
		return p.kinds
	}
	if len(p.exprAlts) > 0 {
		return 0xFF
	}
	var kinds uint8
	for _, pe := range p.alts {
		if len(pe.Steps) == 0 {
			if pe.Start != nil {
				return 0xFF
			}
			kinds |= 1 << xmltree.KindDocument
			continue
		}
		st := pe.Steps[len(pe.Steps)-1]
		switch {
		case st.Postfix != nil:
			return 0xFF
		case st.Axis == "attribute":
			kinds |= 1 << xmltree.KindAttribute
		case st.Axis != "child" && st.Axis != "descendant":
			return 0xFF
		case st.Test.Kind == testName:
			kinds |= 1 << xmltree.KindElement
		case st.Test.Kind == testText:
			kinds |= 1 << xmltree.KindText
		case st.Test.Kind == testComment:
			kinds |= 1 << xmltree.KindComment
		case st.Test.Kind == testPI:
			kinds |= 1 << xmltree.KindPI
		default:
			return 0xFF
		}
	}
	return kinds
}

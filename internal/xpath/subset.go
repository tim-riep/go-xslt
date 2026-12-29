package xpath

import (
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// SubsetOfVar reports whether every item of the expression's value is an
// item of the variable $prefix:local's value — the expression is the
// reference itself, the reference under predicates ($v[...]), or a call of
// one of the sequence functions that only select from their first argument
// (subsequence, head, tail, reverse, remove), written without a prefix, no
// partial application, over such a shape again. A host that knows the
// variable's value to consist of items of a type may then take a value of
// this expression as items of that type without testing each (an XSLT
// parameter typed T* supplied from subsequence($v, 2) where $v is bound as
// T*). Only the shape is reported: which declaration the reference resolves
// to is the host's question.
func (p *Parsed) SubsetOfVar() (prefix, local string, ok bool) {
	return subsetOfVar(p.root)
}

// OfNode reports whether the expression's value is a function of the context node
// alone: of no variable, not of the position, and of nothing else of the context.
func (p *Parsed) OfNode() bool {
	return exprPosUse(p.root)&(posReads|posLast) == 0 && focusOnly(p.root)
}

// IsContextItem reports whether the expression is ".".
func (p *Parsed) IsContextItem() bool {
	_, is := p.root.(*ContextItemExpr)
	return is
}

func subsetOfVar(e Expr) (prefix, local string, ok bool) {
	for {
		switch x := e.(type) {
		case *VarRef:
			local, _, _ = strings.Cut(x.Local, "\x01") // Hidden: as written
			return x.Prefix, local, true
		case *FilterExpr:
			e = x.Primary
		case *FuncCall:
			if x.Prefix != "" || x.Holes != 0 || len(x.Args) == 0 {
				return "", "", false
			}
			switch x.Local {
			case "subsequence":
				if len(x.Args) != 2 && len(x.Args) != 3 {
					return "", "", false
				}
			case "head", "tail", "reverse":
				if len(x.Args) != 1 {
					return "", "", false
				}
			case "remove":
				if len(x.Args) != 2 {
					return "", "", false
				}
			default:
				return "", "", false
			}
			e = x.Args[0]
		default:
			return "", "", false
		}
	}
}

// PlainNodeType is the node item type of a declared sequence type that
// tests a node by kind and name alone: node(), element(N|*) or
// attribute(N|*) without a type name, schema component or typed-mode
// binding, N written without a prefix (unprefixed, or braced Q{uri}local).
// Two equal values denote the same test wherever the default element
// namespace is the same, which is the one piece of static context an
// unprefixed, unbraced element name reads (XPath 3.1 §2.5.5.3).
type PlainNodeType struct {
	AnyKind bool         // node()
	Kind    xmltree.Kind // KindElement or KindAttribute otherwise
	AnyName bool
	WildNS  bool
	Local   string
	URI     string
	Braced  bool
}

// NeedsDefaultElemNS reports whether the test's name is resolved against
// the default element namespace: an unprefixed, unbraced element name.
func (t PlainNodeType) NeedsDefaultElemNS() bool {
	return !t.AnyKind && t.Kind == xmltree.KindElement && !t.AnyName && !t.Braced
}

// PlainNodeSeqType parses the declared sequence type as (the schema-less
// context) and reports its item type when that is a PlainNodeType, with the
// occurrence indicator (0 for exactly one, '?', '*', '+'). ok is false for
// any other type, empty-sequence() included, and for a type that does not
// parse.
func PlainNodeSeqType(as string) (t PlainNodeType, occur byte, ok bool) {
	st := declaredType(as, nil)
	if st == nil || st.Empty || st.List || st.Item.Kind != itNode {
		return t, 0, false
	}
	nt := st.Item.Node
	if nt == nil || nt.SchemaType != nil || nt.TypeName != "" || nt.TypedElem || nt.Inner != nil || nt.Prefix != "" {
		return t, 0, false
	}
	switch nt.Kind {
	case testNode:
		t.AnyKind = true
		return t, st.Occur, true
	case testElement:
		t.Kind = xmltree.KindElement
	case testAttribute:
		t.Kind = xmltree.KindAttribute
	default:
		return t, 0, false
	}
	if nt.AnyName || nt.Local == "" {
		t.AnyName = true
		return t, st.Occur, true
	}
	t.WildNS, t.Local, t.URI, t.Braced = nt.WildNS, nt.Local, nt.URI, nt.Braced
	return t, st.Occur, true
}

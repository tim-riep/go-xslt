package xpath

import (
	"strconv"
	"strings"
)

// TypeScope is what the names in a written sequence type mean where it stands.
type TypeScope struct {
	NS            NamespaceResolver
	DefaultElemNS string
}

// SameSeqType says whether two sequence types, each written in a scope of its own, are
// identical: each is a subtype of the other (XPath 3.1 §2.5.6). known is false where that
// depends on a schema, or one of them is no type.
func SameSeqType(a string, inA TypeScope, b string, inB TypeScope) (same, known bool) {
	ca, okA := inA.canonical(a)
	cb, okB := inB.canonical(b)
	if ca == "" || cb == "" {
		return false, false
	}
	return ca == cb, okA && okB || ca == cb
}

// canonical writes a type so that identical types give one text; ok is false where another
// text may be the same type, for it names one of a schema. "" is no type.
func (sc TypeScope) canonical(src string) (text string, ok bool) {
	tp, err := lex(src)
	if err != nil {
		return "", false
	}
	defer releaseTokens(tp)
	p := &parser{toks: *tp}
	st, err := p.parseSequenceType()
	if err != nil || p.cur().kind != tEOF {
		return "", false
	}
	w := typeWriter{TypeScope: sc, ok: true}
	w.seq(st)
	if w.bad {
		return "", false
	}
	return w.b.String(), w.ok
}

type typeWriter struct {
	TypeScope
	b   strings.Builder
	ok  bool
	bad bool // a name whose meaning is not known
}

func (w *typeWriter) seq(st *SeqType) {
	switch {
	case st == nil:
		w.b.WriteString("item()*")
	case st.Empty:
		w.b.WriteString("empty-sequence()")
	default:
		w.item(st.Item)
		if st.Occur != 0 {
			w.b.WriteByte(st.Occur)
		}
	}
}

func (w *typeWriter) atom(t AtomType, bare bool, prefix string) {
	uri, bound := nsXS, true
	switch {
	case bare:
		uri = w.DefaultElemNS
	case prefix != "" && w.NS != nil:
		uri, bound = w.NS.ResolveNS(prefix)
	}
	if !bound || uri != nsXS {
		w.bad = true // (a type of a schema: the parser does not say which)
	}
	w.b.WriteString(t.String())
}

func (w *typeWriter) name(prefix, uri, local string, braced, element bool) {
	switch {
	case braced:
	case prefix != "":
		if w.NS == nil {
			w.bad = true
			return
		}
		var ok bool
		if uri, ok = w.NS.ResolveNS(prefix); !ok {
			w.bad = true
			return
		}
	case element:
		uri = w.DefaultElemNS
	}
	w.b.WriteString(strconv.Quote(uri))
	w.b.WriteString(local)
}

func (w *typeWriter) item(it ItemType) {
	switch it.Kind {
	case itItem:
		w.b.WriteString("item()")
	case itAtomic:
		if it.SchemaType != nil {
			w.bad = true
		}
		w.atom(it.Atom, it.BareAtom, it.AtomPrefix)
	case itNode:
		w.node(it.Node)
	case itFunction:
		w.b.WriteString("function(")
		if it.Wild || it.FuncReturn == nil {
			w.b.WriteString("*)")
			return
		}
		for i, p := range it.FuncParams {
			if i > 0 {
				w.b.WriteByte(',')
			}
			w.seq(p)
		}
		w.b.WriteString(")as(")
		w.seq(it.FuncReturn)
		w.b.WriteByte(')')
	case itMap:
		w.b.WriteString("map(")
		if it.Wild || it.MapVal == nil {
			w.b.WriteString("xs:anyAtomicType,item()*)") // (what map(*) is, §2.5.6.2 rules 27, 28)
			return
		}
		w.atom(it.MapKey, it.BareKey, it.AtomPrefix)
		w.b.WriteByte(',')
		w.seq(it.MapVal)
		w.b.WriteByte(')')
	case itArray:
		w.b.WriteString("array(")
		if it.Wild || it.ArrayItem == nil {
			w.b.WriteString("item()*)")
			return
		}
		w.seq(it.ArrayItem)
		w.b.WriteByte(')')
	default:
		w.bad = true
	}
}

func (w *typeWriter) node(n *NodeTest) {
	switch n.Kind {
	case testNode:
		w.b.WriteString("node()")
	case testText:
		w.b.WriteString("text()")
	case testComment:
		w.b.WriteString("comment()")
	case testNamespace:
		w.b.WriteString("namespace-node()")
	case testPI:
		w.b.WriteString("processing-instruction(")
		w.b.WriteString(n.PITarget)
		w.b.WriteByte(')')
	case testDocument:
		w.b.WriteString("document-node(")
		if n.Inner != nil {
			w.node(n.Inner)
		}
		w.b.WriteByte(')')
	case testElement, testAttribute:
		element := n.Kind == testElement
		if element {
			w.b.WriteString("element(")
		} else {
			w.b.WriteString("attribute(")
		}
		if n.AnyName || n.Local == "" {
			w.b.WriteByte('*')
		} else {
			w.name(n.Prefix, n.URI, n.Local, n.Braced, element)
		}
		if n.TypeName != "" {
			w.typeName(n, element)
		}
		w.b.WriteByte(')')
	default:
		w.bad = true
	}
}

// typeName writes the type of an element or attribute test, unless it is the one every
// element or attribute has.
func (w *typeWriter) typeName(n *NodeTest, element bool) {
	uri, local, braced := parseBracedName(n.TypeName)
	prefix := ""
	if !braced {
		prefix, local = splitQName(n.TypeName)
		uri = w.DefaultElemNS
		if prefix != "" {
			bound := false
			if w.NS != nil {
				uri, bound = w.NS.ResolveNS(prefix)
			}
			if !bound {
				w.bad = true
			}
		}
	}
	if uri != nsXS {
		w.ok = false
	}
	if uri == nsXS && local == "anyType" && (n.Nillable || !element) {
		return
	}
	w.b.WriteByte(',')
	w.name("", uri, local, true, false)
	if n.Nillable && element {
		w.b.WriteByte('?')
	}
}

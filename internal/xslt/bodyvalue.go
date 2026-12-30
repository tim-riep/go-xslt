package xslt

import (
	"fmt"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// The value of a sequence constructor whose parts are values: variables and
// then an xsl:sequence — perhaps in the branch an xsl:if or xsl:choose takes
// — need no temporary tree to be collected in (bodyValue); and where one part
// of a longer body is a long sequence of nodes selected by an xsl:sequence,
// as in the with-param of a loop that adds one element to what it has,
//
//	<xsl:sequence select="$done"/><row n="{@id}"/>
//
// that part is kept out of the tree, and joined to what is constructed before
// and after it as "$done, $row" would be.

// isStringType reports whether the declared type as, written on el, is xs:string
// with or without an occurrence indicator.
func isStringType(el *xmltree.Node, as string) bool {
	prefix, local, ok := strings.Cut(strings.TrimRight(xmltree.TrimSpace(as), "?*+"), ":")
	if !ok || local != "string" {
		return false
	}
	uri, _ := el.LookupPrefix(prefix)
	return uri == xmltree.XSDNS
}

// isSequenceSelect reports whether in is an xsl:sequence with a select.
func isSequenceSelect(in instruction) bool {
	s, ok := in.(*sequenceInstr)
	return ok && s.sel != nil
}

// valueShaped reports whether every way through body is variables and then no
// more than one xsl:sequence with a select or, with text, one instruction that
// makes a text node (textOf); the body of an xsl:for-each is such a way too.
func valueShaped(body []instruction, text bool) bool {
	for i, in := range body {
		switch n := in.(type) {
		case *localVar:
			continue
		case *sequenceInstr:
			if n.sel == nil {
				return false
			}
		case *ifInstr:
			if !valueShaped(n.body, text) {
				return false
			}
		case *forEach:
			if !valueShaped(n.body, text) {
				return false
			}
		case *chooseInstr:
			for _, w := range n.whens {
				if !valueShaped(w.body, text) {
					return false
				}
			}
			if !valueShaped(n.otherwise, text) {
				return false
			}
		default:
			if !text || !makesText(in) {
				return false
			}
		}
		return i == len(body)-1
	}
	return true
}

// makesText reports whether in makes one text node, and textValue evaluates it.
func makesText(in instruction) bool {
	switch n := in.(type) {
	case *litText, *textInstr:
		return true
	case *valueOf:
		return n.sel != nil
	}
	return false
}

// textValue is the text node in makes, on its own: the item an @as-typed body
// that is this instruction returns, without a tree to collect it in. With str
// the declared type is xs:string, and the value the node would be converted to.
func (eng *engine) textValue(in instruction, r rt, str bool) (xpath.Object, error) {
	var s string
	doe := false
	switch n := in.(type) {
	case *litText:
		s = n.text
	case *textInstr:
		s, doe = n.text, n.doe
	case *valueOf:
		var err error
		if s, err = eng.valueOfString(n, r); err != nil {
			return nil, err
		}
		doe = n.doe
	}
	if str {
		return xpath.NewString(s), nil
	}
	t := textNode(s, doe)
	xmltree.AssignOrder(t)
	return xpath.NodeSet{t}, nil
}

// textOnly reports whether body makes nothing but text nodes, itself or in the
// branches of an xsl:if or xsl:choose.
func textOnly(body []instruction) bool {
	for _, in := range body {
		switch n := in.(type) {
		case *localVar:
		case *ifInstr:
			if !textOnly(n.body) {
				return false
			}
		case *chooseInstr:
			for _, w := range n.whens {
				if !textOnly(w.body) {
					return false
				}
			}
			if !textOnly(n.otherwise) {
				return false
			}
		default:
			if !makesText(in) {
				return false
			}
		}
	}
	return true
}

// plainText reports whether body is textOnly and none of it is written with
// disable-output-escaping, which a node of the text would have to remember.
func plainText(body []instruction) bool {
	for _, in := range body {
		switch n := in.(type) {
		case *textInstr:
			if n.doe {
				return false
			}
		case *valueOf:
			if n.doe {
				return false
			}
		case *ifInstr:
			if !plainText(n.body) {
				return false
			}
		case *chooseInstr:
			for _, w := range n.whens {
				if !plainText(w.body) {
					return false
				}
			}
			if !plainText(n.otherwise) {
				return false
			}
		}
	}
	return len(body) > 0 && textOnly(body)
}

// textOfBody is the string of a textOnly body: its text nodes, all adjacent, are
// one (XSLT 3.0 §5.7.2, step 2), so that no separator comes between them.
func (eng *engine) textOfBody(body []instruction, r rt) (string, error) {
	whole := ""
	var b []byte // the text once there are two parts
	for _, in := range body {
		if _, isVar := in.(*localVar); isVar {
			if err := eng.execInstr(in, r, nil); err != nil {
				return "", err
			}
			continue
		}
		eng.depth++
		s, err := eng.textOfInstr(in, r)
		eng.depth--
		if err != nil {
			if !sameErr(eng.errSite.err, err) {
				eng.errSite = errSite{err: err, in: in}
			}
			return "", err
		}
		switch {
		case b != nil:
			xmltree.CheckString(len(b) + len(s))
			b = append(b, s...)
		case whole == "":
			whole = s
		case s != "":
			xmltree.CheckString(2 * (len(whole) + len(s)))
			b = append(append(make([]byte, 0, 2*(len(whole)+len(s))), whole...), s...)
		}
	}
	if b != nil {
		return string(b), nil
	}
	return whole, nil
}

// textOfInstr is textOfBody of one instruction, counted like an executed one.
func (eng *engine) textOfInstr(in instruction, r rt) (string, error) {
	if err := eng.enterInstr(); err != nil {
		return "", err
	}
	switch n := in.(type) {
	case *litText:
		return n.text, nil
	case *textInstr:
		return n.text, nil
	case *valueOf:
		return eng.valueOfString(n, r)
	case *ifInstr:
		ok, err := eng.evalTest(n.test, n.el, r)
		if err != nil || !ok {
			return "", err
		}
		return eng.textOfBody(n.body, r)
	case *chooseInstr:
		for _, w := range n.whens {
			ok, err := eng.evalTest(w.test, w.el, r)
			if err != nil {
				eng.errAtElement(err, w.el)
				return "", err
			}
			if ok {
				return eng.textOfBody(w.body, r)
			}
		}
		return eng.textOfBody(n.otherwise, r)
	}
	return "", fmt.Errorf("unknown instruction %T", in)
}

// valueOfString is the string an xsl:value-of with a select computes: that of the
// selected SEQUENCE, joined by the separator (use-package-101).
func (eng *engine) valueOfString(n *valueOf, r rt) (string, error) {
	sep := " "
	if n.sep != nil {
		var err error
		if sep, err = eng.evalAVT(n.sep, n.el, r); err != nil {
			return "", err
		}
	}
	v, err := eng.eval(n.sel, n.el, r)
	if err != nil {
		return "", err
	}
	ns, isNodes := v.(xpath.NodeSet)
	switch v.(type) {
	case string, float64, bool, *xpath.Atomic:
	default:
		if isNodes && !hasCarrier(ns) {
			break // (nodes have string values)
		}
		for _, it := range xpath.Flatten(xpath.Items(v)) {
			switch it.(type) {
			case *xpath.Map, *xpath.Function:
				return "", errAt(n.el, "err:FOTY0013: xsl:value-of cannot compute the string value of a map or function item")
			}
		}
	}
	if n.sep == nil && eng.bc10At(n.el) {
		return firstString(n.el, v, "xsl:value-of")
	}
	return joinSeq(v, sep), nil
}

// allTreeNodes reports whether v is a set of nodes none of which is a text
// node: what a function declared to return nodes gives back as it is.
func allTreeNodes(v xpath.Object) bool {
	switch v := v.(type) {
	case xpath.NodeSet:
		for _, n := range v {
			if n == nil || n.Kind == xmltree.KindText {
				return false
			}
		}
		return true
	case xpath.Sequence:
		return len(v) == 0
	}
	return false
}

// disableValueBody sends every body through the tree; tests compare both ways.
var disableValueBody bool

// longValueMin is the number of nodes from which a part of a body is kept out
// of the tree.
const longValueMin = 32

// execValueBody executes body into frag, a discrete-sequence collector. When
// an xsl:sequence of it selects a long sequence of nodes, that is long, frag
// holds what comes before it and after, of frag's kind, what follows.
func (eng *engine) execValueBody(body []instruction, r rt, frag *xmltree.Node) (long xpath.Object, after *xmltree.Node, err error) {
	for _, in := range body {
		if long != nil || disableValueBody || !isSequenceSelect(in) {
			if err := eng.execInstr(in, r, frag); err != nil {
				return nil, nil, err
			}
			continue
		}
		n := in.(*sequenceInstr)
		eng.depth++
		v, err := eng.instrValue(n, r, false)
		if err == nil {
			if ns, isNodes := v.(xpath.NodeSet); isNodes && len(ns) >= longValueMin && allTreeNodes(ns) {
				base := frag.Base()
				long, frag = v, newValueFrag()
				frag.SetBase(base)
				after = frag
			} else if err = eng.checkSerializableItems(v, frag); err == nil {
				err = eng.emitSequenceValueRef(v, frag)
			}
		}
		eng.depth--
		if err != nil {
			if !sameErr(eng.errSite.err, err) {
				eng.errSite = errSite{err: err, in: in}
			}
			return nil, nil, err
		}
	}
	return long, after, nil
}

// joinValue is the sequence execValueBody's parts make up.
func (eng *engine) joinValue(frag *xmltree.Node, long xpath.Object, after *xmltree.Node) xpath.Object {
	if long == nil {
		return fragAsSequence(frag)
	}
	xmltree.AssignOrder(after)
	return eng.argStack.Join(xpath.Items(fragAsSequence(frag)), long, xpath.Items(fragAsSequence(after)))
}

// A listShape says whether the value of a sequence constructor can be gathered in a
// valueList, part after part, in place of a temporary tree.
type listShape uint8

const (
	listNone   listShape = iota // no
	listValues                  // yes: it consists of values
	listText                    // yes, and there are text nodes among them
)

// shapeOf is the shape of body: every part of it is a variable, an xsl:message or
// xsl:assert, an xsl:sequence with a
// select, one instruction that makes a text node, or an xsl:if, xsl:choose, xsl:for-each,
// xsl:for-each-group or xsl:iterate of such parts.
func shapeOf(body []instruction) listShape {
	shape := listValues
	for _, in := range body {
		s := listNone
		switch n := in.(type) {
		case *localVar, *itrNextInstr, *msgMessage, *msgAssert:
			s = listValues
		case *sequenceInstr:
			if n.sel != nil {
				s = listValues
			}
		case *ifInstr:
			s = n.shape
		case *chooseInstr:
			// (No xsl:otherwise is an empty one.)
			if s = n.shape; n.otherwise == nil {
				s = listValues
			}
			for i := range n.whens {
				s = s.and(n.whens[i].shape)
			}
		case *forEach:
			s = n.shape
		case *itrIterate:
			s = n.shape
		case *fegInstr:
			s = n.shape
		case *itrBreakInstr:
			s = listValues
			if n.sel == nil {
				s = shapeOf(n.body)
			}
		default:
			if makesText(in) {
				s = listText
			}
		}
		if shape = shape.and(s); shape == listNone {
			return listNone
		}
	}
	return shape
}

// and is the shape of two parts together.
func (s listShape) and(t listShape) listShape {
	if s == listNone || t == listNone {
		return listNone
	}
	return max(s, t)
}

// listValue is the value of body, which has a listShape.
func (eng *engine) listValue(body []instruction, r rt, str bool) (xpath.Object, error) {
	l := valueList{str: str}
	if err := eng.gather(body, r, &l); err != nil {
		return nil, err
	}
	eng.patState().made = nil
	return l.object(eng.argStack), nil
}

// gather adds the value of body, which has a listShape, to l. An instruction is counted
// like an executed one, and leaves an xsl:iterate the same way.
func (eng *engine) gather(body []instruction, r rt, l *valueList) error {
	for _, in := range body {
		switch in.(type) {
		case *localVar, *itrNextInstr, *msgMessage, *msgAssert: // (they write nothing)
			if err := eng.execInstr(in, r, nil); err != nil {
				return err
			}
			continue
		}
		eng.depth++
		err := eng.gatherInstr(in, r, l)
		eng.depth--
		if err != nil {
			if !sameErr(eng.errSite.err, err) {
				eng.errSite = errSite{err: err, in: in}
			}
			return err
		}
	}
	return nil
}

func (eng *engine) gatherInstr(in instruction, r rt, l *valueList) error {
	if err := eng.enterInstr(); err != nil {
		return err
	}
	switch n := in.(type) {
	case *sequenceInstr:
		v, err := eng.eval(n.sel, n.el, r)
		if err == nil {
			l.add(v)
		}
		return err
	case *ifInstr:
		ok, err := eng.evalTest(n.test, n.el, r)
		if err != nil || !ok {
			return err
		}
		return eng.gather(n.body, r, l)
	case *chooseInstr:
		for i := range n.whens {
			w := &n.whens[i]
			ok, err := eng.evalTest(w.test, w.el, r)
			if err != nil {
				eng.errAtElement(err, w.el)
				return err
			}
			if ok {
				return eng.gather(w.body, r, l)
			}
		}
		return eng.gather(n.otherwise, r, l)
	case *forEach:
		return eng.execForEach(n, r, nil, l)
	case *itrIterate:
		return n.carryOut(eng, r, nil, l)
	case *fegInstr:
		return n.carryOut(eng, r, nil, l)
	case *itrBreakInstr:
		if n.sel == nil {
			if err := eng.gather(n.body, r, l); err != nil {
				return err
			}
			return itrBreak{}
		}
		v, err := eng.eval(n.sel, n.el, r)
		if err != nil {
			return err
		}
		l.add(v)
		return itrBreak{}
	}
	v, err := eng.textValue(in, r, l.str)
	if err == nil {
		l.add(v)
	}
	return err
}

// A valueList gathers values, one after the other, into a sequence.
type valueList struct {
	str   bool // see textValue
	room  int  // the number of items to expect
	nodes xpath.NodeSet
	items xpath.Sequence // instead of nodes, once there is something else
	// long is the first long part, as it is, and front what came before it: what is
	// joined to it need not be a copy of it (ArgStack.Join).
	long  xpath.Object
	front []xpath.Item
}

func (l *valueList) add(v xpath.Object) {
	if l.long == nil && isLong(v) {
		l.front = xpath.Items(l.short())
		l.long, l.nodes, l.items = v, nil, nil
		return
	}
	if ns, ok := v.(xpath.NodeSet); ok && l.items == nil && !hasCarrier(ns) {
		if l.nodes == nil {
			l.nodes = ns[:len(ns):len(ns)] // (copied when something is added)
		} else {
			l.nodes = append(l.nodes, ns...)
		}
		return
	}
	switch v := v.(type) {
	case nil:
	case xpath.Sequence:
		if len(v) == 0 {
			return
		}
		if l.items == nil && len(l.nodes) == 0 {
			l.items = v[:len(v):len(v)]
			return
		}
		l.toItems()
		l.items = append(l.items, v...)
	case *xpath.Atomic:
		l.toItems()
		l.items = append(l.items, v)
	default:
		l.toItems()
		l.items = append(l.items, xpath.Items(v)...)
	}
}

func isLong(v xpath.Object) bool {
	switch v := v.(type) {
	case xpath.NodeSet:
		return len(v) >= longValueMin
	case xpath.Sequence:
		return len(v) >= longValueMin
	}
	return false
}

func (l *valueList) toItems() {
	if l.items == nil {
		l.items = make(xpath.Sequence, len(l.nodes), len(l.nodes)+min(max(l.room, 4), 1<<12))
		for i, n := range l.nodes {
			l.items[i] = n
		}
		l.nodes = nil
	}
}

// object is the value of the parts.
func (l *valueList) object(args *xpath.ArgStack) xpath.Object {
	if l.long == nil {
		return l.short()
	}
	return args.Join(l.front, l.long, xpath.Items(l.short()))
}

// short is the value of the parts, but for a long one and what came before it.
func (l *valueList) short() xpath.Object {
	switch {
	case len(l.items) > 0:
		return xpath.FromItems(l.items)
	case len(l.nodes) > 0:
		return l.nodes
	}
	return xpath.EmptySequence
}

// isContextItem reports whether body is <xsl:sequence select="."/>.
func isContextItem(body []instruction) bool {
	if len(body) != 1 {
		return false
	}
	s, ok := body[0].(*sequenceInstr)
	return ok && s.sel != nil && s.tail == 0 && s.sel.IsContextItem()
}

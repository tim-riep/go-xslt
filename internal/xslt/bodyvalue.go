package xslt

import (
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

// isSequenceSelect reports whether in is an xsl:sequence with a select.
func isSequenceSelect(in instruction) bool {
	s, ok := in.(*sequenceInstr)
	return ok && s.sel != nil
}

// valueShaped reports whether every way through body is variables and then no
// more than one xsl:sequence with a select.
func valueShaped(body []instruction) bool {
	for i, in := range body {
		switch n := in.(type) {
		case *localVar:
			continue
		case *sequenceInstr:
			if n.sel == nil {
				return false
			}
		case *ifInstr:
			if !valueShaped(n.body) {
				return false
			}
		case *chooseInstr:
			for _, w := range n.whens {
				if !valueShaped(w.body) {
					return false
				}
			}
			if !valueShaped(n.otherwise) {
				return false
			}
		default:
			return false
		}
		return i == len(body)-1
	}
	return true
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
		v, err := eng.instrValue(n, r)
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

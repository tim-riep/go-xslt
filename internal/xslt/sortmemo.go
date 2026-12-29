package xslt

import (
	"unsafe"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// A sortMemo is the last long list of nodes an xsl:for-each sorted by keys that
// depend on nothing but the node, with the result. The same list sorted again gives
// the same, and a part of the result is sorted already: a recursion that sorts what
// is left, takes the first and hands on the others does so once.
//
//	<xsl:variable name="sorted" as="element()*"><xsl:for-each select="$params">
//	  <xsl:sort select="string-length(@name)"/><xsl:sequence select="."/> …
//	<xsl:sequence select="f:apply($text, $sorted[position() > 1])"/>
//
// Both lists are ones a variable may hold, so nobody writes to them.
type sortMemo struct {
	by      *sortKey // the first key of the instruction
	in, out []*xmltree.Node
	// asPart: the columns compare alike in a part of the list, whatever types
	// the keys that are left out have.
	asPart bool
}

const sortMemoMin = 4

// fixedOrder reports whether the order by sorts depends on the nodes sorted alone.
func fixedOrder(sorts []sortKey) bool {
	for i := range sorts {
		sk := &sorts[i]
		if sk.sel == nil || !sk.sel.OfNode() || sk.collation != nil || sk.lang != nil || sk.caseOrder != nil {
			return false
		}
		for _, a := range []*avt{sk.dataType, sk.order} {
			if a == nil {
				continue
			}
			if _, constant := a.isConstant(); !constant {
				return false
			}
		}
	}
	return len(sorts) > 0
}

// sortForEach is sortNodes for n's list.
func (eng *engine) sortForEach(n *forEach, nodes []*xmltree.Node, r rt) ([]*xmltree.Node, error) {
	if !n.fixed || len(nodes) < 2 || disableValueBody || eng.ambientDefaultCollation(n.el) != nil {
		return eng.sortNodes(nodes, n.sorts, n.el, r)
	}
	st := eng.patState()
	if m := &st.sorted; m.by == &n.sorts[0] {
		switch {
		case len(m.in) == len(nodes) && &m.in[0] == &nodes[0]:
			return m.out, nil
		case m.asPart && partOf(m.out, nodes):
			return nodes, nil
		}
	}
	out, err := eng.sortNodes(nodes, n.sorts, n.el, r)
	if err == nil && len(nodes) >= sortMemoMin && !nodes[0].Root().Streamed() {
		st.sorted = sortMemo{by: &n.sorts[0], in: nodes, out: out, asPart: st.orderAsPart}
	}
	return out, err
}

// partOf reports whether part is a part of the array whole is a slice of.
func partOf(whole, part []*xmltree.Node) bool {
	if len(part) == 0 || len(part) > len(whole) {
		return false
	}
	at := uintptr(unsafe.Pointer(&part[0]))
	return at >= uintptr(unsafe.Pointer(&whole[0])) && uintptr(unsafe.Pointer(&part[len(part)-1])) <= uintptr(unsafe.Pointer(&whole[len(whole)-1]))
}

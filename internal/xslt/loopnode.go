package xslt

import (
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// loopNode makes the context nodes of a loop's items. The text node that stands
// for an atomic value (itemText) is made once and serves the next item too, as
// long as no function item was made in between that may hold the context
// (engine.captureGen, as for a scope frame): nothing else keeps it, for "." is the
// value it stands for, never the node.
type loopNode struct {
	nd  *xmltree.Node
	gen uint64
}

// spoilLoopNodes (for tests, GO_XSLT_POISON=1) gives every item a node of its own and spoils the
// one before, which shows who still reads it.
var spoilLoopNodes = xmltree.Poisoned()

func (l *loopNode) of(eng *engine, it xpath.Item) *xmltree.Node {
	if nd, ok := it.(*xmltree.Node); ok {
		return nd
	}
	switch it.(type) {
	case *xpath.Map, *xpath.Array, *xpath.Function:
		return itemText(it, true)
	}
	if l.nd == nil || l.gen != eng.captureGen {
		l.nd, l.gen = itemText(it, true), eng.captureGen
		return l.nd
	}
	if spoilLoopNodes {
		xmltree.ResetItemText(l.nd, "\x00spoilt", -1, xpath.NewString("spoilt"))
		l.nd = itemText(it, true)
		return l.nd
	}
	tag, _ := xpath.ItemAtomTypeTag(it)
	xmltree.ResetItemText(l.nd, xpath.ToString(it), tag, it)
	return l.nd
}

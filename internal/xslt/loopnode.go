package xslt

import (
	"strconv"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// loopNode makes the context nodes of a loop's items. The text node that stands
// for an atomic value (itemText) is made once and serves the next item too, as
// long as no function item was made in between that may hold the context
// (engine.captureGen, as for a scope frame): nothing else keeps it, for "." is the
// value it stands for, never the node.
type loopNode struct {
	nd   *xmltree.Node
	gen  uint64
	text strings.Builder // the digits of the last integers, block by block
}

const loopTextBlock = 256

// textOf is xpath.ToString(it); those of integers share a block of text.
func (l *loopNode) textOf(it xpath.Item) string {
	a, ok := it.(*xpath.Atomic)
	if !ok {
		return xpath.ToString(it)
	}
	n, ok := a.Int64()
	if !ok || n > -10 && n < 100 { // (short ones are no allocation)
		return xpath.ToString(it)
	}
	var room [20]byte
	digits := strconv.AppendInt(room[:0], n, 10)
	if l.text.Cap()-l.text.Len() < len(digits) {
		l.text = strings.Builder{}
		l.text.Grow(loopTextBlock)
	}
	at := l.text.Len()
	l.text.Write(digits)
	return l.text.String()[at:]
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
	xmltree.ResetItemText(l.nd, l.textOf(it), tag, it)
	return l.nd
}

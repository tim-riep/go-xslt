package xslt

import "github.com/tim-riep/go-xslt/internal/xmltree"

// Where only texts leave a run (Entry.SourceMemory), its result trees are written
// out and never looked at: no expression sees a node of a final result, for what a
// stylesheet can read is made in temporary output state (tempOutputDepth). A copy
// of a source element in such a tree is a node with the attributes and children of
// the original (xmltree.Node.Borrow).

// disableBorrow makes real copies, for the differential tests.
var disableBorrow = false

// lendSource says that elements of doc, the source of the run, may be borrowed.
func (eng *engine) lendSource(doc *xmltree.Node, e *Entry) {
	if doc == nil || e.SourceMemory == nil || e.SourceStreamed || eng.sheet.feat.SchemaAware || disableBorrow || doc.Streamed() {
		return
	}
	eng.patState().lent = doc.Tree()
}

// borrow is emitNode for nd, a node of the source, if it can do without a copy.
func (eng *engine) borrow(nd, out *xmltree.Node) bool {
	if out.NoAtomicMerge() || out.KeepDocItems() {
		return false // a list of items, which are looked at
	}
	switch nd.Kind {
	case xmltree.KindElement:
		el := eng.borrowed(nd)
		out.Append(el)
		eng.copyScope(el, nd, out, true)
		return true
	case xmltree.KindDocument:
		if len(nd.Children) == 0 {
			return false
		}
		mergeUnparsed(out, nd)
		for _, c := range nd.Children {
			if c.Kind == xmltree.KindElement {
				out.Append(eng.borrowed(c))
			} else {
				deepCopyNodes(c, out, &eng.nodes)
			}
		}
		return true
	}
	return false
}

// borrowed is a copy of nd with its content, declaring what nd declares.
func (eng *engine) borrowed(nd *xmltree.Node) *xmltree.Node {
	el := eng.nodes.New()
	el.Kind, el.NameRef = xmltree.KindElement, nd.NameRef
	if !nd.Bare() {
		xmltree.CopyTypeInfo(el, nd)
		if nd.SharesNS() {
			el.ShareNSOf(nd)
		} else {
			for _, ns := range nd.NSDecls() {
				nn := eng.nodes.New()
				nn.Kind, nn.NameRef, nn.Value, nn.Parent = xmltree.KindNamespace, ns.NameRef, ns.Value, el
				el.AddNS(nn)
			}
		}
	}
	el.Borrow(nd)
	return el
}

// execOwn is execSequence for content an expression will see although the output
// state is final (what xsl:perform-sort sorts, $err:value of a message): its nodes
// are its own, never borrowed ones.
func (eng *engine) execOwn(body []instruction, r rt, out *xmltree.Node) error {
	p := eng.patState()
	lent := p.lent
	p.lent = 0
	err := eng.execSequence(body, r, out)
	p.lent = lent
	return err
}

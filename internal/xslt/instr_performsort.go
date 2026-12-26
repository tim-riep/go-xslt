package xslt

import (
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// performSort implements xsl:perform-sort. The instruction sorts an input
// sequence according to its child xsl:sort keys and emits the sorted nodes.
//
// The input sequence is obtained from the optional @select attribute. When
// @select is absent the contained sequence-constructor body is executed into a
// temporary fragment and its children form the input node sequence. The sorted
// nodes are appended (deep-copied) to the result tree.
type performSort struct {
	sel   *xpath.Parsed // optional @select
	sorts []sortKey
	body  []instruction
	el    *xmltree.Node
}

func (*performSort) instr() {}

func init() {
	instrRegistry["perform-sort"] = psCompile
}

func psCompile(c *compiler, el *xmltree.Node) (instruction, error) {
	n := &performSort{el: el}
	if s, ok := el.AttrLocal("select"); ok {
		p, err := c.parseXPathFor(el, s)
		if err != nil {
			return nil, errAt(el, "bad select %q: %v", s, err)
		}
		n.sel = p
	}
	sorts, _, err := c.compileSortsAndParams(el)
	if err != nil {
		return nil, err
	}
	n.sorts = sorts
	// The body (sequence constructor) supplies the input when @select is absent.
	// It contains only non-sort children.
	body, err := c.compileSequence(nonSortChildren(el))
	if err != nil {
		return nil, err
	}
	n.body = body
	return n, nil
}

func (n *performSort) exec(eng *engine, r rt, out *xmltree.Node) error {
	nodes, err := psInput(n, eng, r)
	if err != nil {
		return err
	}
	if len(n.sorts) > 0 {
		nodes, err = eng.sortNodes(nodes, n.sorts, n.el, r)
		if err != nil {
			return err
		}
	}
	// The result is the sorted sequence itself (§13.2): its nodes are handed on
	// as xsl:sequence does, its atomic values keep their type.
	return emitSequenceValueRef(xpath.NodeSet(nodes), out)
}

// psInput resolves the input node sequence: either by evaluating @select (with
// atomic items modelled as synthetic text nodes, matching for-each semantics),
// or by executing the body into a temporary fragment and taking its children.
func psInput(n *performSort, eng *engine, r rt) ([]*xmltree.Node, error) {
	if n.sel != nil {
		ns, v, isNodes, err := eng.evalNodes(n.sel, n.el, r)
		if err != nil {
			return nil, err
		}
		if isNodes {
			if !hasCarrier(ns) {
				return ns, nil
			}
			v = ns
		}
		return psNodes(xpath.Items(v)), nil
	}
	frag := newValueFrag()
	if err := eng.execSequence(n.body, r, frag); err != nil {
		return nil, err
	}
	xmltree.AssignOrder(frag)
	return psNodes(xpath.Items(fragAsSequence(frag))), nil
}

// psNodes is items as nodes, an atomic value as the text node that stands for it.
func psNodes(items []xpath.Item) []*xmltree.Node {
	nodes := make([]*xmltree.Node, len(items))
	for i, it := range items {
		if nd, ok := it.(*xmltree.Node); ok {
			nodes[i] = nd
			continue
		}
		nd := itemText(it, false)
		nodes[i] = nd
	}
	return nodes
}

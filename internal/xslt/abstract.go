package xslt

import "github.com/tim-riep/go-xslt/internal/xmltree"

// abstractBody stands for the content of an abstract template or variable:
// evaluating one that no xsl:override replaced is XTDE3052 (XSLT 3.0 §3.5.3.3),
// whatever parameters and types the declaration has.
type abstractBody struct {
	el         *xmltree.Node
	what, name string
}

func (*abstractBody) instr() {}

func (n *abstractBody) exec(*engine, rt, *xmltree.Node) error {
	return errAt(n.el, "err:XTDE3052: the abstract %s %q has no implementation", n.what, n.name)
}

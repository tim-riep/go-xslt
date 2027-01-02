package xslt

import (
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// The part of EXSLT (exslt.org, a specification of the XSLT community, not of the W3C)
// that stylesheets for XSLT 1.0 cannot do without, in its module "Common": the function
// exsl:node-set and the element exsl:document. XSLT has had both under other names since
// 2.0: a variable with a tree is a node, and there is xsl:result-document.

const exslNS = "http://exslt.org/common"

// hostExtension reports whether there is an extension function of that name; arity is -1
// for any number of arguments.
func hostExtension(uri, local string, arity int) bool {
	return uri == exslNS && local == "node-set" && (arity == 1 || arity < 0)
}

// callExtension calls a function of hostExtension.
//
// exsl:node-set(object): a node-set is returned as it is, and so is a result tree
// fragment as the root node it has; any other object is converted to a string, and the
// result is a text node with that value. In the terms of XPath 3.1, nodes and the empty
// sequence are returned, and a single atomic value becomes the text node.
func callExtension(args []xpath.Object) (xpath.Object, error) {
	if n, ok := args[0].(*xmltree.Node); ok { // (see evalHostCall)
		return xpath.NodeSet{n}, nil
	}
	items := xpath.Items(args[0])
	nodes := true
	for _, it := range items {
		_, isNode := it.(*xmltree.Node)
		nodes = nodes && isNode
	}
	if nodes {
		return args[0], nil
	}
	if len(items) > 1 {
		return nil, errAt(nil, "err:XPTY0004: exsl:node-set() takes nodes or one value, not %d items with values among them", len(items))
	}
	vals, err := xpath.Atomize(args[0]) // (a map or a function has no string value)
	if err != nil {
		return nil, err
	}
	if len(vals) != 1 {
		return nil, errAt(nil, "err:XPTY0004: exsl:node-set() takes nodes or one value, not an array of %d", len(vals))
	}
	t := &xmltree.Node{Kind: xmltree.KindText, Value: xpath.ToString(xpath.Sequence{vals[0]})}
	xmltree.AssignOrder(t)
	return xpath.NodeSet{t}, nil
}

// compileExsltDocument compiles exsl:document. Its attributes are attribute value
// templates and a subset of those of xsl:result-document, under the same names (version
// is that of the output method); href is required. It is the instruction only where its
// namespace is one of extension elements; elsewhere it is a literal result element.
func (c *compiler) compileExsltDocument(el *xmltree.Node) (instruction, error) {
	if _, ok := el.AttrLocal("href"); !ok {
		return nil, errAt(el, "%s:document needs the attribute href", el.Prefix())
	}
	return rdCompile(c, el)
}

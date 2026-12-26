package engine

import (
	"iter"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// Node is a node of a Document, to read only: the document node, an element,
// an attribute, a text node, a comment or a processing instruction. It is a
// small value to pass and copy; two of them are equal (==) when they are the
// same node, so it can be the key of a map. It keeps its document in memory and
// is, like it, safe for concurrent use.
//
// The zero Node stands for "no such node": its Kind is NodeNone, its name and
// value are empty and it has no children.
type Node struct {
	n *xmltree.Node
}

// NodeKind says what a Node is.
type NodeKind uint8

const (
	// NodeNone is the kind of the zero Node.
	NodeNone NodeKind = iota
	NodeDocument
	NodeElement
	NodeAttribute
	NodeText
	NodeComment
	// NodePI is a processing instruction.
	NodePI
)

var kindNames = [...]string{"none", "document", "element", "attribute", "text", "comment", "processing-instruction"}

// String returns the kind as a word: "element", "processing-instruction", …
func (k NodeKind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return "unknown"
}

// Name is the name of an element or an attribute.
type Name struct {
	// Space is the namespace URI, "" for a name in no namespace.
	Space string
	// Local is the local part; the target of a processing instruction.
	Local string
	// Prefix is the prefix the name was written with. It has no meaning of its
	// own: compare Space and Local.
	Prefix string
}

// Root returns the document node. Its children are what stands at the top of
// the document: the document element, comments and processing instructions, and
// in the result of a transformation perhaps text and several elements.
func (d *Document) Root() Node {
	if d == nil {
		return Node{}
	}
	return Node{d.d.Root()}
}

// SourceURI returns where the document comes from (DocumentRequest.SourceURI),
// a file path as a file: URI, or "" if that is not known, as for the result of
// a transformation.
func (d *Document) SourceURI() string {
	if d == nil {
		return ""
	}
	return d.d.URI()
}

// Kind returns the kind of the node.
func (n Node) Kind() NodeKind {
	if n.n == nil {
		return NodeNone
	}
	switch n.n.Kind {
	case xmltree.KindDocument:
		return NodeDocument
	case xmltree.KindElement:
		return NodeElement
	case xmltree.KindAttribute:
		return NodeAttribute
	case xmltree.KindText:
		return NodeText
	case xmltree.KindComment:
		return NodeComment
	case xmltree.KindPI:
		return NodePI
	}
	return NodeNone
}

// Name returns the name of an element or an attribute; for a processing
// instruction its target as Local, and an empty Name for any other node.
func (n Node) Name() Name {
	if n.n == nil || n.n.NameRef == nil {
		return Name{}
	}
	nm := n.n.NameRef
	return Name{Space: nm.Space, Local: nm.Local, Prefix: nm.Prefix}
}

// Is reports whether the node is an element or an attribute with this
// namespace URI ("" for none) and local name.
func (n Node) Is(space, local string) bool {
	if n.n == nil || n.n.Kind != xmltree.KindElement && n.n.Kind != xmltree.KindAttribute {
		return false
	}
	return n.n.Local() == local && n.n.Space() == space
}

// Value returns the string value of the node, as XPath's string() does: the
// text of an attribute, a text node or a comment, what follows the target of a
// processing instruction, and for an element or the document all text within
// it, joined.
func (n Node) Value() string {
	if n.n == nil {
		return ""
	}
	return n.n.StringValue()
}

// Parent returns the element or document the node stands in, for an attribute
// its element, and the zero Node for the document node.
func (n Node) Parent() Node {
	if n.n == nil {
		return Node{}
	}
	return Node{n.n.Parent}
}

// Attr returns the value of the element's attribute with this namespace URI
// ("" for an attribute without a prefix) and local name; ok is false if it has
// none.
func (n Node) Attr(space, local string) (value string, ok bool) {
	if n.n == nil {
		return "", false
	}
	for _, a := range n.n.Attrs {
		if a.Local() == local && a.Space() == space {
			return a.Value, true
		}
	}
	return "", false
}

// Attrs returns the attributes of an element, in the order they were written.
// Namespace declarations are not among them; see Namespaces.
func (n Node) Attrs() iter.Seq[Node] {
	return func(yield func(Node) bool) {
		if n.n == nil {
			return
		}
		for _, a := range n.n.Attrs {
			if !yield(Node{a}) {
				return
			}
		}
	}
}

// Children returns the children of the node in document order: elements, text,
// comments and processing instructions. Adjacent text, CDATA sections and
// entity references are one text node.
func (n Node) Children() iter.Seq[Node] {
	return func(yield func(Node) bool) {
		if n.n == nil {
			return
		}
		for _, c := range n.n.Children {
			if !yield(Node{c}) {
				return
			}
		}
	}
}

// Elements returns the children of the node that are elements.
func (n Node) Elements() iter.Seq[Node] {
	return func(yield func(Node) bool) {
		if n.n == nil {
			return
		}
		for _, c := range n.n.Children {
			if c.Kind == xmltree.KindElement && !yield(Node{c}) {
				return
			}
		}
	}
}

// Descendants returns the children of the node, their children and so on, in
// document order, without the node itself and without attributes.
func (n Node) Descendants() iter.Seq[Node] {
	return func(yield func(Node) bool) {
		if n.n != nil {
			descend(n.n, yield)
		}
	}
}

// descend goes no deeper than xmltree.MaxDepth, which holds for every Document.
func descend(n *xmltree.Node, yield func(Node) bool) bool {
	for _, c := range n.Children {
		if !yield(Node{c}) || len(c.Children) > 0 && !descend(c, yield) {
			return false
		}
	}
	return true
}

// Namespaces returns the namespace declarations written on an element, prefix
// and URI: the prefix "" is the default namespace, and an empty URI takes the
// default namespace back (xmlns=""). Those of its ancestors are not repeated;
// LookupPrefix finds them too.
func (n Node) Namespaces() iter.Seq2[string, string] {
	return func(yield func(prefix, uri string) bool) {
		if n.n == nil {
			return
		}
		for _, d := range n.n.NSDecls() {
			if !yield(d.Local(), d.Value) {
				return
			}
		}
	}
}

// LookupPrefix returns the namespace URI that prefix stands for at this node,
// for reading names in a value, such as the paths in a Schematron report. The
// prefix "" asks for the default namespace. ok is false if it stands for none.
func (n Node) LookupPrefix(prefix string) (uri string, ok bool) {
	if n.n == nil {
		return "", false
	}
	uri, _ = n.n.LookupPrefix(prefix)
	return uri, uri != ""
}

// Position returns the line and the column of the node in the text it was
// parsed from, counted from 1; those of an attribute are its element's. Both are 0 for the document node, and for every
// node of a transformation's result.
func (n Node) Position() (line, col int) {
	if n.n == nil {
		return 0, 0
	}
	return int(n.n.Line), int(n.n.Col)
}

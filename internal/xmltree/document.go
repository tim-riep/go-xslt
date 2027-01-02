package xmltree

import (
	"strings"

	"github.com/tim-riep/go-xslt/internal/fsaccess"
)

// A Document is a finished tree that any number of runs read at the same time:
// nobody may write to a node of it. A user that has to (xsl:strip-space, type
// annotations) takes a tree of its own (Private).
type Document struct {
	root *Node
	// What the tree was parsed from; a document made from a result tree
	// (NewDocument) has no text.
	parsed        bool
	text, baseDir string
	files         *fsaccess.Guard
	dtd           bool // the text has a DOCTYPE
	wrapped       bool // the text is one element, whose content is the document's

	uri  string
	size int
}

// ParseDocument reads a document as the source of a transformation is read:
// uri, if not empty, is where it comes from, baseDir the place of relative
// references in its DTD. files checks the files such a DTD names (nil: no
// check).
func ParseDocument(src, baseDir, uri string, files *fsaccess.Guard) (*Document, error) {
	d := &Document{parsed: true, text: decodeBOM(src), baseDir: baseDir, files: files, uri: uri}
	d.dtd = indexDoctype(d.text) >= 0
	d.size = len(d.text)
	var err error
	if d.root, err = d.Private(nil); err != nil {
		return nil, err
	}
	return d, nil
}

// ParseResult reads what a result tree was serialized to. Such a tree may have
// several elements at the top, or text, or none, which a document may not (XML
// 1.0 §2.1).
func ParseResult(out string) (*Document, error) {
	d, err := ParseDocument(out, "", "", nil)
	if err == nil {
		return d, nil
	}
	d = &Document{parsed: true, wrapped: true, text: "<r>" + out + "</r>", size: len(out)}
	var werr error
	if d.root, werr = d.Private(nil); werr != nil {
		return nil, err
	}
	return d, nil
}

// Root returns the document node, to read only.
func (d *Document) Root() *Node { return d.root }

// URI returns where the document comes from, or "".
func (d *Document) URI() string { return d.uri }

// Size returns the length of the document's text, or for a result tree that of
// its names and values.
func (d *Document) Size() int { return d.size }

// WellFormed reports whether the document has exactly one document element and
// no text outside it: a result tree may be otherwise.
func (d *Document) WellFormed() bool {
	elems := 0
	for _, c := range d.root.Children {
		if c.Kind == KindElement {
			elems++
		} else if c.Kind == KindText && TrimSpace(c.Value) != "" {
			return false
		}
	}
	return elems == 1
}

// Source returns the text of a document whose DTD matters to the reader; ok is
// false for one without a DOCTYPE, whose tree says everything, and where the tree has
// what other documents contribute (Include).
func (d *Document) Source() (text string, ok bool) { return d.text, d.dtd && !d.files.Includes() }

// Private returns a tree of the document that belongs to the caller. A white
// space text node that strip refuses may be missing from it already.
func (d *Document) Private(strip StripSpaceHook) (*Node, error) {
	if !d.parsed {
		c := treeCopier{}
		return c.document(d.root), nil // a copy of a copy: always possible
	}
	root, err := parseLenient11WithBaseStrip(d.text, d.baseDir, d.files, strip)
	if err != nil {
		return nil, err
	}
	if d.wrapped {
		doc := &Node{Kind: KindDocument}
		if r := RootElement(root); r != nil {
			for _, c := range r.Children {
				c.Parent = doc
			}
			doc.Children = r.Children
		}
		root = doc
		assignOrder(root)
	}
	if root == nil { // nothing but white space
		root = &Node{Kind: KindDocument}
	}
	if err := Include(root, d.text, d.uri, d.baseDir, d.files); err != nil {
		return nil, err
	}
	setPlace(root, d.uri)
	return root, nil
}

func setPlace(root *Node, uri string) {
	if uri != "" {
		root.SetBase(uri)
	} else {
		root.SetNoDocURI(true)
	}
}

// NewDocument makes a document of the result tree root: the tree that parsing
// its serialization as XML would give, without a place in a text; it may have
// text or several elements at the top, as any result, and a name keeps its prefix
// where the serializer would choose another one. nil says that
// this is not a plain copy (text written without escaping, an item that is no
// node, a namespace without a prefix, a character XML has not): the caller
// serializes the tree and parses it.
func NewDocument(root *Node) *Document {
	c := treeCopier{}
	if root = c.document(root); root == nil {
		return nil
	}
	return &Document{root: root, size: c.size}
}

// treeCopier copies a tree and nothing but what its serialization says of it.
type treeCopier struct {
	alloc TreeAlloc
	scope []Name // the namespace declarations in scope: Local the prefix, Space the URI
	size  int
	xsi   bool // the namespace XSINS is in the tree
	bad   bool
}

func (c *treeCopier) document(root *Node) *Node {
	nodes, ptrs := countTree(root)
	c.alloc.Init(nodes, ptrs)
	doc := c.alloc.Node()
	doc.Kind = KindDocument
	c.scope = append(c.scope, Name{}, Name{Local: "xml", Space: xmlNS})
	c.children(doc, root, 0)
	if c.bad {
		return nil
	}
	if !c.xsi {
		doc.flags |= nodeFlagNoXSI
	}
	setPlace(doc, "")
	assignOrder(doc)
	return doc
}

// countTree returns the number of nodes under and including n, and that of
// their places in lists; namespace nodes are not counted.
func countTree(n *Node) (nodes, ptrs int) {
	nodes, ptrs = 1+len(n.Attrs), len(n.Attrs)+len(n.Children)
	for _, ch := range n.Children {
		if ch.Kind != KindElement {
			nodes++
			continue
		}
		a, b := countTree(ch)
		nodes, ptrs = nodes+a, ptrs+b
	}
	return nodes, ptrs
}

func (c *treeCopier) node(src, parent *Node) *Node {
	n := c.alloc.Node()
	n.Kind, n.NameRef, n.Value, n.Parent = src.Kind, src.NameRef, src.Value, parent
	c.size += len(src.Value) + len(src.Local())
	c.bad = c.bad || src.RealItem() != nil || src.Raw() || !plainChars(src.Value)
	return n
}

// plainChars reports whether s is without the control characters that XML 1.0
// cannot carry.
func plainChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if b := s[i]; b < ' ' && b != '\t' && b != '\n' && b != '\r' {
			return false
		}
	}
	return true
}

func (c *treeCopier) children(dst, src *Node, depth int) {
	c.bad = c.bad || depth > MaxDepth
	if c.bad || len(src.Children) == 0 {
		return
	}
	dst.Children = c.alloc.Ptrs(len(src.Children))
	var text *Node // the text node before
	for _, ch := range src.Children {
		if ch.Kind != KindText {
			text = nil
		}
		switch ch.Kind {
		case KindText:
			if ch.RealItem() == nil && ch.Value == "" {
				continue
			}
			n := c.node(ch, dst)
			if text != nil {
				text.Value += n.Value
				continue
			}
			text = n
			dst.Children = append(dst.Children, n)
		case KindElement:
			dst.Children = append(dst.Children, c.element(ch, dst, depth+1))
		case KindComment:
			// (No reference can stand here, so parsing makes a line feed of a CR.)
			c.bad = c.bad || strings.Contains(ch.Value, "--") || strings.HasSuffix(ch.Value, "-") || strings.Contains(ch.Value, "\r")
			dst.Children = append(dst.Children, c.node(ch, dst))
		case KindPI:
			c.bad = c.bad || strings.Contains(ch.Value, "?>") || strings.Contains(ch.Value, "\r")
			dst.Children = append(dst.Children, c.node(ch, dst))
		default:
			c.bad = true
		}
		if c.bad {
			return
		}
	}
}

func (c *treeCopier) element(src, parent *Node, depth int) *Node {
	el := c.node(src, parent)
	outer := len(c.scope)
	c.bad = c.bad || src.NSBarrier() || src.Local() == ""
	for _, d := range src.NSDecls() {
		c.declare(d.Local(), d.Value, outer)
	}
	if src.Prefix() == "" && src.Space() == "" {
		c.declare("", "", outer)
	} else {
		c.use(src)
		// (The serializer leaves xmlns="" out where nothing needs it.)
		c.bad = c.bad || src.Prefix() != "" && c.undeclares(outer)
	}
	if len(src.Attrs) > 0 {
		el.Attrs = c.alloc.Ptrs(len(src.Attrs))
		for _, a := range src.Attrs {
			n := c.node(a, el)
			if a.Space() != "" {
				c.bad = c.bad || a.Prefix() == ""
				c.use(a)
				normalizeIDAttr(n)
			}
			el.Attrs = append(el.Attrs, n)
		}
	}
	if decls := c.scope[outer:]; len(decls) > 0 {
		list := make([]*Node, len(decls))
		for i := range decls {
			d := c.alloc.Node()
			// (scope is written over: the node needs a name that stays.)
			d.Kind, d.NameRef, d.Value, d.Parent = KindNamespace, &Name{Local: decls[i].Local}, decls[i].Space, el
			list[i] = d
		}
		el.SetNSDecls(list)
	}
	c.children(el, src, depth)
	c.scope = c.scope[:outer]
	return el
}

// lookup returns the place in c.scope of what prefix stands for, or -1.
func (c *treeCopier) lookup(prefix string) int {
	for i := len(c.scope) - 1; i >= 0; i-- {
		if c.scope[i].Local == prefix {
			return i
		}
	}
	return -1
}

// declare notes a declaration of the element whose own ones are
// c.scope[outer:], unless it says what is so already.
func (c *treeCopier) declare(prefix, uri string, outer int) {
	c.xsi = c.xsi || uri == XSINS
	if i := c.lookup(prefix); i >= 0 {
		if c.scope[i].Space == uri {
			return
		}
		c.bad = c.bad || i >= outer // two meanings in one tag
	}
	c.bad = c.bad || prefix != "" && uri == ""
	c.scope = append(c.scope, Name{Local: prefix, Space: uri})
}

// undeclares reports whether c.scope[outer:] takes the default namespace back.
func (c *treeCopier) undeclares(outer int) bool {
	for _, d := range c.scope[outer:] {
		if d.Local == "" && d.Space == "" {
			return true
		}
	}
	return false
}

// use checks that the prefix of n stands for the namespace of n. Where it does
// not the serializer finds a prefix.
func (c *treeCopier) use(n *Node) {
	i := c.lookup(n.Prefix())
	c.bad = c.bad || i < 0 || c.scope[i].Space != n.Space()
}

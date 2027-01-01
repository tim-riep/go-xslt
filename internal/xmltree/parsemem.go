package xmltree

import (
	"encoding/xml"
	"os"
	"strings"
	"sync"

	"github.com/tim-riep/go-xslt/internal/fsaccess"
)

// ParseMemory is what the trees of documents are made of that nobody keeps: a
// validation reads its instance, and once the verdict is there no node of it can
// be reached any more. Its slabs serve the next document instead of becoming
// garbage. A document parsed in it (ParseLenient11In) must not be used after
// Release: whoever hands out a node of one, or keeps one in anything that lives
// longer, must not parse with a ParseMemory.
type ParseMemory struct {
	nodes []Node
	ptrs  []*Node
	used  int // how many of both the document was given

	uris *URIs // see SetURIs

	child []*Node // the stack children are collected on

	attrs    []xml.Attr // of the tokenizer
	tagAttrs []*knownName
	buf      []byte

	// The first slabs of names, and the table for them. A document with more
	// names gets the rest as every other one does.
	known     []knownName
	shared    []sharedName
	slots     []*knownName
	usedKnown bool
	usedShare bool
	usedSlots bool
	// How many of known and shared, at their ends, no document has touched.
	leftKnown, leftShared int

	// made is what a NodeAlloc takes (NodeAlloc.In): the nodes of a result tree
	// of which only the text is wanted.
	made struct {
		nodes keptSlabs[Node]
		lists keptSlabs[*Node]
	}
}

// URIs holds one string for each namespace URI, so that comparing the names of the
// documents parsed with it ends at the pointer.
type URIs struct {
	known  map[string]string
	frozen bool // read by several documents at a time: nothing is added any more
}

// Intern returns the one string for uri; a frozen set gives one it does not know back.
func (u *URIs) Intern(uri string) string {
	if v, ok := u.known[uri]; ok {
		return v
	}
	uri = wellKnownURI(uri)
	if !u.frozen {
		if u.known == nil {
			u.known = map[string]string{}
		}
		u.known[uri] = uri
	}
	return uri
}

// Freeze ends the additions.
func (u *URIs) Freeze() { u.frozen = true }

// SetURIs has the namespace URIs of the next document taken from u, until Release.
func (m *ParseMemory) SetURIs(u *URIs) { m.uris = u }

func (t *nameTable) declared(uri string) string {
	if t.mem != nil && t.mem.uris != nil {
		return t.mem.uris.Intern(uri)
	}
	return wellKnownURI(uri)
}

// keptSlabs are slabs used again in the order they were made in.
type keptSlabs[T any] struct {
	slabs [][]T
	used  int
}

// maxKeptSlabs bounds the slabs of one kind: 1 MB of nodes. The rest of a large
// result is garbage as ever, rather than cleared for a next one.
const maxKeptSlabs = 128

// take returns a slab of n zero values or more.
func (s *keptSlabs[T]) take(n int) []T {
	if s.used < len(s.slabs) && len(s.slabs[s.used]) >= n {
		s.used++
		return s.slabs[s.used-1]
	}
	slab := make([]T, n)
	if s.used < len(s.slabs) {
		s.slabs[s.used] = slab
		s.used++
	} else if s.used < maxKeptSlabs {
		s.slabs = append(s.slabs, slab)
		s.used++
	}
	return slab
}

func (s *keptSlabs[T]) release() {
	for _, slab := range s.slabs[:s.used] {
		clear(slab)
	}
	s.used = 0
}

// maxKeptNodes bounds what one ParseMemory holds: 4 MB of nodes and a fourteenth of
// that for the pointers to them, a document of some 400 KB. A larger one gets the
// rest of its nodes as every other document does.
const maxKeptNodes = 1 << 15

var parseMemory = sync.Pool{New: func() any { return new(ParseMemory) }}

// poisonParseMemory makes Release spoil the nodes and give up the memory, so
// that a use after it shows (GO_XSLT_POISON=1, for the test suites).
var poisonParseMemory = os.Getenv("GO_XSLT_POISON") == "1"

// Poisoned reports whether memory used again is to be spoilt first (GO_XSLT_POISON=1).
func Poisoned() bool { return poisonParseMemory }

// NewParseMemory returns a ParseMemory for one document at a time.
func NewParseMemory() *ParseMemory { return parseMemory.Get().(*ParseMemory) }

// ParseLenient11In is ParseLenient11 with the nodes in m.
func ParseLenient11In(m *ParseMemory, src string) (*Node, error) {
	src = decodeBOM(src)
	return parseRepairing(src, "", nil, nil, declaresXML11(src), m)
}

// ParseIn is ParseLenient11WithBaseStripSpaceFS with the nodes in m, if there is one.
func ParseIn(m *ParseMemory, src, baseDir string, files *fsaccess.Guard, strip StripSpaceHook) (*Node, error) {
	src = decodeBOM(src)
	return parseRepairing(src, baseDir, files, strip, declaresXML11(src), m)
}

// markupNodes is about the number of nodes of src: one for a tag, an attribute,
// an indented line.
func markupNodes(src string) int {
	return strings.Count(src, "<") + strings.Count(src, "=") + strings.Count(src, "\n") + 1
}

// lend gives tz the buffers of m and returns the stack for children.
//
//go:noinline
func (m *ParseMemory) lend(tz *tokenizer) []*Node {
	if m == nil {
		return nil
	}
	tz.attrs, tz.tagAttrs, tz.buf, tz.names.mem = m.attrs, m.tagAttrs, m.buf, m
	return m.child
}

// takeBack gets the buffers back when the document is complete.
//
//go:noinline
func (m *ParseMemory) takeBack(tz *tokenizer, child []*Node) {
	if m == nil {
		return
	}
	m.attrs, m.tagAttrs, m.buf, m.child = tz.attrs, tz.tagAttrs, tz.buf, child
	m.leftKnown, m.leftShared = restOf(m.known, tz.names.known), restOf(m.shared, tz.names.shared)
}

// restOf returns the length of rest if it is the end of slab, else 0.
func restOf[T any](slab, rest []T) int {
	if len(rest) == 0 || len(rest) > len(slab) || &rest[0] != &slab[len(slab)-len(rest)] {
		return 0
	}
	return len(rest)
}

// slabs sets the first slabs for the document src: zero nodes, and room for
// pointers to them, of m as far as it may hold them. (One function for both
// cases, and calls kept as calls: parseDecoded's loop pays for every value that
// is decided in it, by the registers.)
//
//go:noinline
func (m *ParseMemory) slabs(src string, nodes *[]Node, ptrs *[]*Node) {
	if m == nil {
		if len(src) >= 16*nodeSlabSize {
			return
		}
		n := markupNodes(src)
		*nodes, *ptrs = make([]Node, min(n, nodeSlabSize)), make([]*Node, min(n, ptrSlabSize))
		return
	}
	n := maxKeptNodes
	if len(src) < 32*maxKeptNodes {
		n = min(n, markupNodes(src))
	}
	if m.used > 0 {
		return // a document read once more (parseRepairing)
	}
	if n > len(m.nodes) {
		size := min(max(n, 2*len(m.nodes), nodeSlabSize), maxKeptNodes)
		m.nodes, m.ptrs = make([]Node, size), make([]*Node, size)
	}
	m.used = n
	*nodes, *ptrs = m.nodes[:n:n], m.ptrs[:n:n]
}

// Release lets go of every document parsed in m and gives m back.
func (m *ParseMemory) Release() {
	m.uris = nil
	if poisonParseMemory {
		for i := range m.nodes {
			m.nodes[i] = Node{Kind: 99, NameRef: &Name{Space: "released", Local: "released"}, Value: "released"}
		}
		for _, slab := range m.made.nodes.slabs {
			for i := range slab {
				slab[i] = Node{Kind: 99, NameRef: &Name{Space: "released", Local: "released"}, Value: "released"}
			}
		}
		return
	}
	clear(m.nodes[:m.used])
	clear(m.ptrs[:m.used])
	m.used = 0
	m.made.nodes.release()
	m.made.lists.release()
	m.child = emptied(m.child)
	if m.usedKnown {
		clear(m.known[:len(m.known)-m.leftKnown])
	}
	if m.usedShare {
		clear(m.shared[:len(m.shared)-m.leftShared])
	}
	if m.usedSlots {
		clear(m.slots)
	}
	m.usedKnown, m.usedShare, m.usedSlots = false, false, false
	m.leftKnown, m.leftShared = 0, 0
	m.attrs, m.tagAttrs, m.buf = emptied(m.attrs), emptied(m.tagAttrs), emptied(m.buf)
	parseMemory.Put(m)
}

// maxKeptStack bounds the stacks a ParseMemory keeps, which are emptied to their
// capacity.
const maxKeptStack = 1 << 12

// emptied returns s without elements, and without a trace of those it had.
func emptied[T any](s []T) []T {
	if cap(s) > maxKeptStack {
		return nil
	}
	clear(s[:cap(s)])
	return s[:0]
}

// The slabs of names and the table for them, as make gives them (nil for m too).
//
//go:noinline
func (m *ParseMemory) knownSlab(n int) []knownName {
	if m == nil || m.usedKnown {
		return make([]knownName, n)
	}
	if m.known == nil {
		m.known = make([]knownName, nameSlabSize)
	}
	m.usedKnown = true
	return m.known
}

//go:noinline
func (m *ParseMemory) sharedSlab(n int) []sharedName {
	if m == nil || m.usedShare {
		return make([]sharedName, n)
	}
	if m.shared == nil {
		m.shared = make([]sharedName, nameSlabSize)
	}
	m.usedShare = true
	return m.shared
}

//go:noinline
func (m *ParseMemory) slotTable(n int) []*knownName {
	if m == nil || m.usedSlots {
		return make([]*knownName, n)
	}
	if m.slots == nil {
		m.slots = make([]*knownName, 2*nameSlabSize)
	}
	m.usedSlots = true
	return m.slots
}

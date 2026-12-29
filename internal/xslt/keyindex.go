package xslt

import (
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// keyIndex is the index of an xsl:key over one tree: the nodes of each key value,
// in document order and without duplicates once finish has run. After that nothing
// in it changes but made.
type keyIndex struct {
	at    map[string]int32 // key value → its number
	lists [][]xpath.NodeSet
	n     int
	chunk []*xmltree.Node // room for lists of one node
	// made holds the lists as values: a list looked up again and again is boxed
	// once. It is there from the time enough lookups were made.
	made []xpath.Object
	uses int
}

const (
	keyPage       = 256  // lists in a page, a power of two
	keyChunkFrom  = 1024 // keys whose first list is made singly
	keyChunkSlots = 64   // pointers per chunk (512 bytes: above it a header is added)
)

func newKeyIndex() *keyIndex { return &keyIndex{at: map[string]int32{}} }

func (ix *keyIndex) slot(i int32) *xpath.NodeSet { return &ix.lists[i/keyPage][i%keyPage] }

// add files node under the key value k.
func (ix *keyIndex) add(k string, node *xmltree.Node) {
	if i, ok := ix.at[k]; ok {
		l := ix.slot(i)
		*l = append(*l, node)
		return
	}
	ix.at[k] = int32(ix.n)
	p := ix.n / keyPage
	if p == len(ix.lists) {
		var page []xpath.NodeSet // the first page grows, so that a small index stays small
		if p > 0 {
			page = make([]xpath.NodeSet, 0, keyPage)
		}
		ix.lists = append(ix.lists, page)
	}
	ix.lists[p] = append(ix.lists[p], ix.one(node))
	ix.n++
}

// one is a list of one node. The first node of each key costs no allocation of
// its own in a large index (most of its keys have one or two); a second one moves
// the list, as it would any list of capacity one.
func (ix *keyIndex) one(node *xmltree.Node) xpath.NodeSet {
	if ix.n < keyChunkFrom {
		return xpath.NodeSet{node}
	}
	if len(ix.chunk) == 0 {
		ix.chunk = make([]*xmltree.Node, keyChunkSlots)
	}
	l := ix.chunk[:1:1]
	ix.chunk = ix.chunk[1:]
	l[0] = node
	return l
}

// finish puts each list in document order without duplicates, once, rather than
// each lookup doing it for what it hands out. The walk visits a tree in document
// order, so nearly every list stays as it is.
func (ix *keyIndex) finish() {
	ix.chunk = nil
	for _, page := range ix.lists {
		for i, l := range page {
			page[i] = xpath.NormalizeNodes(l)
		}
	}
}

// list returns the nodes of k: the index's own list, to be read only, with its
// capacity cut, so that an append copies.
func (ix *keyIndex) list(k string) xpath.NodeSet {
	i, ok := ix.at[k]
	if !ok {
		return nil
	}
	l := *ix.slot(i)
	return l[:len(l):len(l)]
}

// value is list as a value.
func (ix *keyIndex) value(k string) xpath.Object {
	i, ok := ix.at[k]
	if !ok {
		return noNodes
	}
	if ix.made == nil {
		if ix.uses++; ix.uses <= ix.n/4 {
			l := *ix.slot(i)
			return l[:len(l):len(l)]
		}
		ix.made = make([]xpath.Object, ix.n)
	}
	v := ix.made[i]
	if v == nil {
		l := *ix.slot(i)
		v = l[:len(l):len(l)]
		ix.made[i] = v
	}
	return v
}

// noNodes is the empty node set as a value.
var noNodes xpath.Object = xpath.NodeSet{}

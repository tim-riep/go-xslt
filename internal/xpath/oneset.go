package xpath

import (
	"unsafe"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// A set of one node is the most frequent value of a path, of "." and of a variable,
// and as an Object it is two allocations: its array, and the slice header the
// interface points to. oneSet is both.
type oneSet struct {
	set  NodeSet
	node [1]*xmltree.Node
}

// setOf is NodeSet{n} as an Object, in one allocation.
func setOf(n *xmltree.Node) Object {
	b := &oneSet{node: [1]*xmltree.Node{n}}
	b.set = b.node[:]
	// An interface that holds a slice is the type and a pointer to the slice's header,
	// which is never written to: here it is the one at the beginning of b.
	var o Object = NodeSet(nil)
	(*[2]unsafe.Pointer)(unsafe.Pointer(&o))[1] = unsafe.Pointer(b)
	return o
}

// SetOf is setOf for the host.
func SetOf(n *xmltree.Node) Object { return setOf(n) }

// detached is detachNodes(ns) as an Object.
func detached(ns NodeSet) Object {
	if len(ns) == 1 {
		return setOf(ns[0])
	}
	return detachNodes(ns)
}

// asObject is the destination of a caller of evalPathInto that wants the set as an
// Object: one node may then come as v (setOf).
var asObject = new(NodeSet)

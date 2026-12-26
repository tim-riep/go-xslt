package xmltree

import (
	"testing"
	"unsafe"
)

// TestNodeSizeStaysInItsAllocatorClass pins sizeof(Node) so a stray int field
// (or a reordering that reintroduces padding) can't silently push every node
// back into the next Go allocator size class: 112 bytes is a size class of its
// own, 128 is the next one — each byte over a class boundary costs
// the whole next step, on every node in every tree.
func TestNodeSizeStaysInItsAllocatorClass(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("layout budget is for 64-bit targets")
	}
	if got := unsafe.Sizeof(Node{}); got > 112 {
		t.Errorf("sizeof(Node) = %d, want <= 112", got)
	}
	// The streaming reader's element shapes (streamElementSlab) carry their
	// attribute pointers and the slot for the first child in the element's
	// own allocation because, at 112 bytes a node, each shape ends at
	// or close below a size class (128, 240, 384, 480); a node that grew would push
	// every one of them into the next class.
	for _, c := range []struct {
		name string
		size uintptr
		max  uintptr
	}{
		{"streamElem0", unsafe.Sizeof(streamElem0{}), 128},
		{"streamElem1", unsafe.Sizeof(streamElem1{}), 240},
		{"streamElem2", unsafe.Sizeof(streamElem2{}), 384},
		{"streamElem3", unsafe.Sizeof(streamElem3{}), 480},
		// With the node for a first text child: the class the element's
		// shape and a text node's own 112-byte allocation took together.
		{"streamElem0T", unsafe.Sizeof(streamElem0T{}), 240},
		{"streamElem1T", unsafe.Sizeof(streamElem1T{}), 352},
		{"streamElem2T", unsafe.Sizeof(streamElem2T{}), 480},
	} {
		if c.size > c.max {
			t.Errorf("sizeof(%s) = %d, want <= %d", c.name, c.size, c.max)
		}
	}
}

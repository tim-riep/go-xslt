package xpath

import (
	"strconv"
	"unsafe"
	"weak"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TreeIDs numbers the trees whose nodes fn:generate-id is asked about, in the
// order it meets them, so that the ids of a run are the same every time it runs. The address
// of the root says neither that nor, once the memory of a tree serves another one,
// which of the two it was: two nodes would get one id. A transformation shares
// the numbers with those it starts itself (fn:transform), whose results come
// back into it. The trees are not kept alive.
type TreeIDs struct {
	ids  map[weak.Pointer[xmltree.Node]]int
	last [4]struct {
		root weak.Pointer[xmltree.Node]
		id   int
	}
	turn int
}

// of returns the number of the tree with this root, from 1.
func (t *TreeIDs) of(root *xmltree.Node) int {
	for i := range t.last {
		if l := &t.last[i]; l.id != 0 && l.root.Value() == root {
			return l.id
		}
	}
	w := weak.Make(root)
	id := t.ids[w]
	if id == 0 {
		if t.ids == nil {
			t.ids = map[weak.Pointer[xmltree.Node]]int{}
		}
		id = len(t.ids) + 1
		t.ids[w] = id
	}
	l := &t.last[t.turn&3]
	t.turn++
	l.root, l.id = w, id
	return id
}

// ShareTreeIDs makes the calls that use this stack take their numbers from t.
func (s *ArgStack) ShareTreeIDs(t *TreeIDs) { s.trees = t }

// treeIDs is the numbering of the run c belongs to, nil for a context by itself.
func (c *Context) treeIDs() *TreeIDs {
	if c.ArgStack == nil {
		return nil
	}
	if c.ArgStack.trees == nil {
		c.ArgStack.trees = new(TreeIDs)
	}
	return c.ArgStack.trees
}

// appendNodeID appends what fn:generate-id gives for n: letters and digits, the
// first a letter (F&O 3.1 §14.5.4). sameGenerateID must stay its equal.
func (t *TreeIDs) appendNodeID(b []byte, n *xmltree.Node) []byte {
	b = append(b, 'd')
	if root := n.Root(); t != nil {
		b = strconv.AppendInt(b, int64(t.of(root)), 10)
	} else { // no run to number it in: its address
		b = strconv.AppendUint(append(b, "t0x"...), uint64(uintptr(unsafe.Pointer(root))), 16)
	}
	b = append(b, 'n')
	b = strconv.AppendInt(b, int64(n.Order()), 10)
	if n.Kind != xmltree.KindNamespace {
		return b
	}
	// An inherited namespace node has the place of its element
	// (xmltree.NewInheritedNamespace): the prefix tells them apart
	// (generate-id-011).
	b = append(b, "ns"...)
	for _, c := range []byte(n.Local()) {
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Y' {
			b = append(b, c)
		} else {
			b = append(b, 'Z', "0123456789abcdef"[c>>4], "0123456789abcdef"[c&15])
		}
	}
	return b
}

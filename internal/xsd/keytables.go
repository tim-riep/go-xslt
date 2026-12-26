package xsd

import (
	"slices"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// icTable is the node table that the element host has for the key or unique
// constraint name, from its own declaration.
type icTable struct {
	host *xmltree.Node
	name xname
	tbl  *keyTable
}

// handedUp is what the elements below an element contribute to its node table
// for one key or unique constraint (Structures §3.11.5): a table holds the
// entries of the element's own constraint and those of its children's tables,
// but no entry of the children's that has a key-sequence in common with
// another entry. A keyref looks up there, so the key it refers to may be
// declared on an element below its own.
type handedUp struct {
	el    *xmltree.Node
	hosts map[string][]*xmltree.Node // the elements whose own table has the key-sequence
}

func newHandedUp(name xname, el *xmltree.Node, below []icTable) *handedUp {
	h := &handedUp{el: el}
	for _, t := range below {
		if t.name != name || t.host == el {
			continue
		}
		if h.hosts == nil {
			h.hosts = map[string][]*xmltree.Node{}
		}
		for k := range t.tbl.tuples {
			h.hosts[k] = append(h.hosts[k], t.host)
		}
	}
	return h
}

// has reports whether the table has an entry with this key-sequence.
func (h *handedUp) has(tuple []byte) bool {
	hosts := h.hosts[string(tuple)]
	if len(hosts) < 2 {
		return len(hosts) == 1
	}
	// Entries of different elements are different nodes, unless one element is
	// above the other, whose own entry then stands. Below an element where two
	// meet, there is none; further up another may come from a different child.
	own := make(map[*xmltree.Node]bool, len(hosts))
	kids := map[*xmltree.Node][]*xmltree.Node{} // what leads from an ancestor to the hosts
	for _, n := range hosts {
		own[n] = true
		for n != h.el && n.Parent != nil {
			p := n.Parent
			seen := kids[p]
			if !slices.Contains(seen[max(0, len(seen)-1):], n) { // the hosts are in document order
				kids[p] = append(seen, n)
			}
			if len(seen) > 0 {
				break
			}
			n = p
		}
	}
	ok := h.entry(h.el, own, kids)
	if ok { // the answer, for the next time
		h.hosts[string(tuple)] = hosts[:1]
	} else {
		h.hosts[string(tuple)] = nil
	}
	return ok
}

// entry reports whether n's table has an entry, given the elements with one of
// their own and the way down to them.
func (h *handedUp) entry(n *xmltree.Node, own map[*xmltree.Node]bool, kids map[*xmltree.Node][]*xmltree.Node) bool {
	if own[n] {
		return true
	}
	found := 0
	for _, c := range kids[n] {
		if h.entry(c, own, kids) {
			found++
		}
	}
	return found == 1
}

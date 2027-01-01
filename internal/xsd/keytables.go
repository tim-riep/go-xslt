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
	el      *xmltree.Node
	index   *icIndex
	tables  []icTable
	from    int             // the first table below el
	answers map[string]bool // for key-sequences of several elements
}

// icIndex finds the tables of Schema.icTables for one constraint that have a
// key-sequence: by its text, their places in ascending order. It covers the first
// upto tables; the ones that come later are added when it is asked again, so each
// is read once, however many keyrefs up the tree ask.
type icIndex struct {
	places map[string][]int
	upto   int
}

func (s *Schema) newHandedUp(name xname, el *xmltree.Node, from int) *handedUp {
	ix := s.icIndexes[name]
	if ix == nil {
		ix = &icIndex{places: map[string][]int{}}
		if s.icIndexes == nil {
			s.icIndexes = map[xname]*icIndex{}
		}
		s.icIndexes[name] = ix
	}
	for ; ix.upto < len(s.icTables); ix.upto++ {
		if t := &s.icTables[ix.upto]; t.name == name {
			for k := range t.tbl.tuples {
				ix.places[k] = append(ix.places[k], ix.upto)
			}
		}
	}
	return &handedUp{el: el, index: ix, tables: s.icTables, from: from}
}

// has reports whether the table has an entry with this key-sequence.
func (h *handedUp) has(tuple []byte) bool {
	places := h.index.places[string(tuple)]
	first, _ := slices.BinarySearch(places, h.from)
	places = places[first:]
	if len(places) > 0 && h.tables[places[0]].host == h.el {
		places = places[1:] // its own table has been asked
	}
	if len(places) < 2 {
		return len(places) == 1
	}
	if ok, known := h.answers[string(tuple)]; known {
		return ok
	}
	hosts := make([]*xmltree.Node, len(places))
	for i, p := range places {
		hosts[i] = h.tables[p].host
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
	if h.answers == nil {
		h.answers = map[string]bool{}
	}
	h.answers[string(tuple)] = ok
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

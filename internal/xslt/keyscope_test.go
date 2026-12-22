package xslt

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// key()'s search of an entry list for the part below its third argument,
// against asking every entry for its ancestors.
func TestKeyScopeMatchesFilter(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	for round := 0; round < 40; round++ {
		src := ""
		var build func(depth int)
		build = func(depth int) {
			name := string(rune('a' + r.Intn(3)))
			src += fmt.Sprintf(`<%s i="%d" j="x">t`, name, r.Intn(5))
			for n := r.Intn(4); n > 0 && depth < 7; n-- {
				build(depth + 1)
			}
			src += "</" + name + ">"
		}
		src += "<r>"
		for i := 0; i < 8; i++ {
			build(0)
		}
		doc, err := xmltree.Parse(src + "</r>")
		if err != nil {
			t.Fatal(err)
		}
		var all, list []*xmltree.Node
		var walk func(n *xmltree.Node)
		walk = func(n *xmltree.Node) {
			all = append(all, n)
			all = append(all, n.Attrs...)
			for _, c := range n.Children {
				walk(c)
			}
		}
		walk(doc)
		for _, n := range all {
			if r.Intn(3) > 0 {
				list = append(list, n)
			}
		}
		eng := &engine{}
		for _, top := range all {
			got, ok := eng.keyScope(list, top)
			if !ok {
				t.Fatal("a numbered list was not searched")
			}
			var want xpath.NodeSet
			for _, n := range list {
				if nodeInSubtree(n, top) {
					want = append(want, n)
				}
			}
			if len(got) != len(want) || len(got) > 0 && got[0] != want[0] {
				t.Fatalf("round %d: %d nodes, want %d", round, len(got), len(want))
			}
		}
	}
}

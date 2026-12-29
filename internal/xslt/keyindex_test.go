package xslt

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// The index gives the nodes a plain map of lists gives, in document order and
// once each, however often and in whatever form they are asked for.
func TestKeyIndexMatchesMap(t *testing.T) {
	rnd := rand.New(rand.NewSource(7))
	for _, keys := range []int{1, 3, 255, 256, 257, 3000} {
		root := &xmltree.Node{Kind: xmltree.KindDocument}
		for i := 0; i < 2*keys+5; i++ {
			n := xmltree.NewElement(xmltree.Name{Local: "a"})
			n.Parent = root
			root.Children = append(root.Children, n)
		}
		xmltree.AssignOrder(root)
		ix, ref := newKeyIndex(), map[string]map[*xmltree.Node]bool{}
		for i := 0; i < 3*keys; i++ { // out of order, with duplicates
			k, n := fmt.Sprint(rnd.Intn(keys)), root.Children[rnd.Intn(len(root.Children))]
			ix.add(k, n)
			if ref[k] == nil {
				ref[k] = map[*xmltree.Node]bool{}
			}
			ref[k][n] = true
		}
		ix.finish()
		for round := 0; round < 3; round++ {
			for i := 0; i <= keys; i++ { // (the last is no key)
				k := fmt.Sprint(i)
				var want xpath.NodeSet
				for _, n := range root.Children {
					if ref[k][n] {
						want = append(want, n)
					}
				}
				for _, got := range []xpath.NodeSet{ix.list(k), ix.value(k).(xpath.NodeSet)} {
					if len(got) != len(want) || cap(got) != len(got) {
						t.Fatalf("%d keys, key %s: %d nodes (capacity %d), want %d", keys, k, len(got), cap(got), len(want))
					}
					for j := range got {
						if got[j] != want[j] {
							t.Fatalf("%d keys, key %s: node %d differs", keys, k, j)
						}
					}
				}
			}
		}
	}
}

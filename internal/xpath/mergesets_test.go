package xpath

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

func TestMergeSetsMatchesMap(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	docs := [2][]*xmltree.Node{lazyAllNodes(lazyTrees(t, r, 40)[0]), lazyAllNodes(lazyTrees(t, r, 40)[0])}
	pick := func() NodeSet {
		all := docs[min(r.Intn(8), 1)]
		lo := r.Intn(len(all))
		hi := lo + 1 + r.Intn(len(all)-lo)
		p := []int{1, 2, 10}[r.Intn(3)]
		var ns NodeSet
		for _, n := range all[lo:hi] {
			if r.Intn(p) == 0 {
				ns = append(ns, n)
			}
		}
		if len(ns) == 0 || !xmltree.Ascending(ns) {
			ns = NodeSet{all[lo]}
		}
		return ns
	}
	cut := 0
	for i := range 30000 {
		l, rs := pick(), pick()
		before := fmt.Sprintf("%p %p", l, rs)
		in := map[*xmltree.Node]bool{}
		for _, n := range rs {
			in[n] = true
		}
		for _, op := range []bool{true, false} {
			var want NodeSet
			for _, n := range l {
				if in[n] == op {
					want = append(want, n)
				}
			}
			got := mergeSets(l, rs, op)
			if len(got) != len(want) || fmt.Sprintf("%p", got) != fmt.Sprintf("%p", want) && len(want) > 0 && !sameNodes(got, want) {
				t.Fatalf("%d, intersect %v: %d nodes, want %d", i, op, len(got), len(want))
			}
			if len(got) > 0 && within(l, got) {
				cut++
				if cap(got) != len(got) {
					t.Fatal("a part of an operand with room behind it")
				}
			}
		}
		if l[0].Tree() == rs[0].Tree() {
			want := append(append(NodeSet(nil), l...), rs...).normalize()
			if got := uniteSets(l, rs); !sameNodes(got, want) {
				t.Fatalf("%d, union: %d nodes, want %d", i, len(got), len(want))
			}
		}
		if fmt.Sprintf("%p %p", l, rs) != before {
			t.Fatal("an operand changed")
		}
	}
	t.Log(cut, "results in place")
}

func sameNodes(a, b NodeSet) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

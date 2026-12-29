package slab

import "testing"

func TestSlab(t *testing.T) {
	var s Of[int]
	seen := map[*int]bool{}
	take := func(p *int) {
		if *p != 0 || seen[p] {
			t.Fatalf("%p is not a new object", p)
		}
		*p, seen[p] = 1, true
	}
	for i := range 500 {
		take(s.New())
		l := s.List(i % 40)
		if len(l) != i%40 || cap(l) != len(l) {
			t.Fatalf("list of %d: len %d, cap %d", i%40, len(l), cap(l))
		}
		for j := range l {
			take(&l[j])
		}
	}
}

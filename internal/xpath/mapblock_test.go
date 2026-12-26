package xpath

import (
	"fmt"
	"math/rand"
	"testing"
)

// refMap is what a map must hold: its keys in order and their values.
type refMap struct {
	keys []string
	vals map[string]int
}

func (r refMap) with(k string, v int) refMap {
	n := refMap{keys: r.keys[:len(r.keys):len(r.keys)], vals: map[string]int{}}
	for k, v := range r.vals {
		n.vals[k] = v
	}
	if _, ok := n.vals[k]; !ok {
		n.keys = append(n.keys, k)
	}
	n.vals[k] = v
	return n
}

func (r refMap) without(k string) refMap {
	n := refMap{vals: map[string]int{}}
	for _, x := range r.keys {
		if x != k {
			n.keys = append(n.keys, x)
			n.vals[x] = r.vals[x]
		}
	}
	return n
}

// TestSmallMapsMatchReference: maps made in one block (newMapBlock) and what
// is derived from them hold what they should, whatever is done to the others.
func TestSmallMapsMatchReference(t *testing.T) {
	rnd := rand.New(rand.NewSource(40))
	key := func() string { return fmt.Sprintf("k%d", rnd.Intn(14)) }
	call := func(name string, args ...Object) *Map {
		v, err := mapFuncs[name](nil, args)
		if err != nil {
			t.Fatal(err)
		}
		return v.(*Map)
	}
	for round := 0; round < 400; round++ {
		var maps []*Map
		var refs []refMap
		add := func(m *Map, r refMap) { maps, refs = append(maps, m), append(refs, r) }
		for i := 0; i < 3; i++ {
			b, r := NewMapBuilder(rnd.Intn(11)), refMap{}
			for n := rnd.Intn(11); n > 0; n-- {
				k, v := key(), rnd.Intn(1000)
				_, had := r.vals[k]
				if b.Add(NewString(k), NewInteger(int64(v))) == had {
					t.Fatalf("Add(%s) reports new = %v", k, had)
				}
				r = r.with(k, v)
			}
			add(b.M, r)
		}
		for i := 0; i < 20; i++ {
			at, k, v := rnd.Intn(len(maps)), key(), rnd.Intn(1000)
			m, r := maps[at], refs[at]
			switch rnd.Intn(4) {
			case 0:
				add(call("put", m, NewString(k), NewInteger(int64(v))), r.with(k, v))
			case 1:
				add(call("remove", m, NewString(k)), r.without(k))
			case 2:
				o := rnd.Intn(len(maps))
				for _, k := range refs[o].keys {
					if _, ok := r.vals[k]; !ok {
						r = r.with(k, refs[o].vals[k])
					}
				}
				add(call("merge", Sequence{m, maps[o]}), r)
			case 3:
				o := rnd.Intn(len(maps))
				for _, k := range refs[o].keys {
					r = r.with(k, refs[o].vals[k])
				}
				opt := call("entry", NewString("duplicates"), NewString("use-last"))
				add(call("merge", Sequence{m, maps[o]}, opt), r)
			}
		}
		for i, m := range maps {
			if m.Size() != len(refs[i].keys) {
				t.Fatalf("round %d, map %d: %d entries, want %d", round, i, m.Size(), len(refs[i].keys))
			}
			n := 0
			m.Range(func(k Item, v Object) bool {
				want := refs[i].keys[n]
				if itemString(k) != want || itemString(v) != fmt.Sprint(refs[i].vals[want]) {
					t.Fatalf("round %d, map %d, entry %d: %s = %s, want %s = %d", round, i, n, itemString(k), itemString(v), want, refs[i].vals[want])
				}
				n++
				return true
			})
		}
	}
}

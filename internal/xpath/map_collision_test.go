package xpath

import (
	"fmt"
	"testing"
)

// TestHashTrieCollisions: keys whose hashes are equal, or differ in the last
// bits only, are found, replaced and removed one by one, and removing gives the
// trie without the key while the one it was made from keeps it.
func TestHashTrieCollisions(t *testing.T) {
	for name, hash := range map[string]func(i int) uint64{
		"one hash":     func(int) uint64 { return 0xDEADBEEF },
		"two hashes":   func(i int) uint64 { return uint64(i%2) << 63 },
		"last digit":   func(i int) uint64 { return uint64(i%16) << 60 },
		"first digit":  func(i int) uint64 { return uint64(i % 32) },
		"some collide": func(i int) uint64 { return uint64(i / 3) },
	} {
		const n = 12
		key := func(i int) mkey { return mkey{'s', fmt.Sprint(i)} }
		m := NewMap()
		var root *hnode
		for i := 0; i < n; i++ {
			var old *hentry
			if root, old = root.assoc(m, 0, &hentry{h: hash(i), k: key(i)}); old != nil {
				t.Errorf("%s: a new key %d replaced %v", name, i, old.k)
			}
		}
		again := &hentry{h: hash(3), k: key(3)}
		var old *hentry
		if root, old = root.assoc(m, 0, again); old == nil || old.k != again.k || root.find(hash(3), key(3)) != again {
			t.Errorf("%s: the key was not replaced", name)
		}
		for i := 0; i < n; i++ {
			before := root
			root = root.dissoc(NewMap(), 0, hash(i), key(i))
			for j := 0; j < n; j++ {
				if got := before.find(hash(j), key(j)) != nil; got != (j >= i) {
					t.Errorf("%s: before removing %d, key %d is there: %v", name, i, j, got)
				}
				if got := root.find(hash(j), key(j)) != nil; got != (j > i) {
					t.Errorf("%s: after removing %d, key %d is there: %v", name, i, j, got)
				}
			}
		}
		if root != nil {
			t.Errorf("%s: something is left", name)
		}
	}
}

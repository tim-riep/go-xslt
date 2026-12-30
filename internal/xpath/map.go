package xpath

import (
	"hash/maphash"
	"math/bits"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
)

// Map is an XPath 3.1 map: an ordered set of key/value entries. Keys are
// atomic items compared by the op:same-key rule (a value-and-category
// canonical form, mapKey). Values are arbitrary Objects (sequences).
//
// A map is a persistent hash trie, so map:put (With) shares everything but
// the path to the changed entry with the map it was made from: accumulating
// n entries one map:put at a time (xsl:iterate, fold-left) used to copy the
// whole map every time, n²/2 entry copies in all.
//
// Entries keep their insertion order: order lists every key once, where it
// was first put. Replacing an entry's value keeps its place (and replaces
// its key item, as before); there is no removal in place — map:remove
// (Without) makes a new map that shares the rest of the trie.
//
// Put changes the map itself, as a builder does before the map is handed
// out. It may change trie nodes this map made in place, until the map is
// frozen: With freezes its source, whose nodes are shared from then on, so a
// Put on that source later copies the path instead. A frozen map's nodes are
// never changed again, which is what lets maps be read from any goroutine.
type Map struct {
	root   *hnode
	order  []mapSlot // the keys in insertion order (len = number of entries)
	log    *mapLog   // claims on order's backing array, shared with derived maps
	frozen atomic.Bool

	// A summary of the entries for map(K, V) tests (matchesItemType): when
	// keysOne, every key is of the atomic type kt; when valsOne, every value
	// is a single atomic item of type vt. Put keeps it sound (an entry that
	// does not fit clears the flag for good); a cleared flag only means the
	// test looks at every entry.
	kt, vt           AtomType
	keysOne, valsOne bool
}

// mapSlot is one key in a map's insertion order: its canonical form and
// that form's hash.
type mapSlot struct {
	h uint64
	k mkey
}

// mapLog guards the append-only use of a backing array that several maps'
// order slices share: a map may append in place only while no other map has
// appended past its end (n is the length claimed so far). Elements below a
// claim are never written again, so readers need no lock.
type mapLog struct {
	mu sync.Mutex
	n  int
	// An array's log also remembers that its backing array's first typedN
	// slots were each found to hold one atomic item of type typedAtom (see
	// Array.membersAreAtomic). A slot below n is never written again, so the
	// finding stays true for every array sharing the log.
	typedN    int
	typedAtom AtomType
}

// hentry is one entry. It is never changed after it is made.
type hentry struct {
	h   uint64
	k   mkey // mapKey(key)
	key Item
	val Object
}

// hnode is a trie node: a 32-way bitmap-compressed branch over five bits of
// the hash per level, or — when two different keys have the same 64-bit
// hash — a collision list (coll non-nil). owner is the map that made the
// node and may still change it in place (see Map).
type hnode struct {
	owner  *Map
	bitmap uint32
	kids   []hkid
	coll   []*hentry
}

// hkid is a branch slot: an entry, or a subtree (sub non-nil).
type hkid struct {
	e   *hentry
	sub *hnode
}

var mapSeed = maphash.MakeSeed()

// mapHash hashes a canonical key: the hash of its string, with the
// category folded in so "1" the number and "1" the string hash apart.
func mapHash(k mkey) uint64 {
	return maphash.String(mapSeed, k.s) ^ (uint64(k.cat) * 0x9E3779B97F4A7C15)
}

// NewMap returns an empty map.
func NewMap() *Map { return &Map{} }

// NewMapSized returns an empty map that a builder will Put about n entries
// into: its insertion-order list and its root node have room for n, and the
// list's log is allocated with the map, so the n Puts grow nothing — a map
// built by appending from nothing allocated the list four times for five
// entries, the root's slots twice, and the log once more. A map of no
// entries is NewMap's.
func NewMapSized(n int) *Map {
	if n <= 0 {
		return &Map{}
	}
	x := &mapWithLog{}
	x.m.log = &x.log
	x.m.order = make([]mapSlot, 0, n)
	x.m.root = newHnode(&x.m, 0, nil, n)
	return &x.m
}

// mapWithLog is a map and its log in one allocation (NewMapSized). A map
// derived from it shares the log, as any derived map does, and so keeps
// this allocation alive with it.
type mapWithLog struct {
	m   Map
	log mapLog
}

// newMapBlock is NewMapSized with the room for the n entries as well, one for
// each fill the builder makes. A small map is ONE allocation with all it
// holds. That keeps nothing alive that was not kept before: a derived map
// shares the log, and through it always held the map and its first entries.
func newMapBlock(n int) (*Map, []hentry) {
	switch {
	case n <= 0:
		return &Map{}, nil
	case n == 1:
		x := &mapBlock1{}
		return x.init(x.slots[:0], x.kids[:0]), x.ents[:]
	case n == 2:
		x := &mapBlock2{}
		return x.init(x.slots[:0], x.kids[:0]), x.ents[:]
	case n == 3:
		x := &mapBlock3{}
		return x.init(x.slots[:0], x.kids[:0]), x.ents[:]
	case n == 4:
		x := &mapBlock4{}
		return x.init(x.slots[:0], x.kids[:0]), x.ents[:]
	case n <= 6:
		x := &mapBlock6{}
		return x.init(x.slots[:0], x.kids[:0]), x.ents[:]
	case n <= 8:
		x := &mapBlock8{}
		return x.init(x.slots[:0], x.kids[:0]), x.ents[:]
	}
	return NewMapSized(n), make([]hentry, n)
}

// MapBuilder fills a new map for a host. The map is M.
type MapBuilder struct {
	M    *Map
	room []hentry
}

// NewMapBuilder returns a builder with room for about n entries.
func NewMapBuilder(n int) MapBuilder {
	m, room := newMapBlock(n)
	return MapBuilder{M: m, room: room}
}

// Add puts the entry key→val into the map; it reports whether the key is new
// to it (an entry of the same key is replaced).
func (b *MapBuilder) Add(key Item, val Object) bool {
	var e *hentry
	if len(b.room) > 0 {
		e, b.room = &b.room[0], b.room[1:]
	} else {
		e = new(hentry)
	}
	return b.M.fill(e, key, val)
}

// MapEntry returns the map of one entry.
func MapEntry(key Item, val Object) *Map {
	m, room := newMapBlock(1)
	m.fill(&room[0], key, val)
	return m
}

// mapHead is what every block starts with; the arrays behind it are the
// order list, the entries and the root's slots.
type mapHead struct {
	mapWithLog
	root hnode
}

func (x *mapHead) init(order []mapSlot, kids []hkid) *Map {
	x.root.owner, x.root.kids = &x.m, kids
	x.m.log, x.m.order, x.m.root = &x.log, order, &x.root
	return &x.m
}

type (
	mapBlock1 struct {
		mapHead
		slots [1]mapSlot
		ents  [1]hentry
		kids  [1]hkid
	}
	mapBlock2 struct {
		mapHead
		slots [2]mapSlot
		ents  [2]hentry
		kids  [2]hkid
	}
	mapBlock3 struct {
		mapHead
		slots [3]mapSlot
		ents  [3]hentry
		kids  [3]hkid
	}
	mapBlock4 struct {
		mapHead
		slots [4]mapSlot
		ents  [4]hentry
		kids  [4]hkid
	}
	mapBlock6 struct {
		mapHead
		slots [6]mapSlot
		ents  [6]hentry
		kids  [6]hkid
	}
	mapBlock8 struct {
		mapHead
		slots [8]mapSlot
		ents  [8]hentry
		kids  [8]hkid
	}
)

// find returns the entry with canonical key k (hash h), or nil.
func (n *hnode) find(h uint64, k mkey) *hentry {
	for shift := uint(0); n != nil; shift += 5 {
		if n.coll != nil {
			for _, e := range n.coll {
				if e.k == k {
					return e
				}
			}
			return nil
		}
		bit := uint32(1) << ((h >> shift) & 31)
		if n.bitmap&bit == 0 {
			return nil
		}
		kid := n.kids[bits.OnesCount32(n.bitmap&(bit-1))]
		if kid.sub == nil {
			if kid.e.h == h && kid.e.k == k {
				return kid.e
			}
			return nil
		}
		n = kid.sub
	}
	return nil
}

// A branch node and its slots are ONE allocation: the slots live in an
// array behind the node (hnode2 … hnode32, by the slot count the node is
// made with), so copying a node for a new map version, which happens at
// every level of the key's path, allocates once instead of twice. A slice
// that outgrows its array moves to the heap as any slice would.
type (
	hnode2 struct {
		hnode
		arr [2]hkid
	}
	hnode4 struct {
		hnode
		arr [4]hkid
	}
	hnode8 struct {
		hnode
		arr [8]hkid
	}
	hnode16 struct {
		hnode
		arr [16]hkid
	}
	hnode32 struct {
		hnode
		arr [32]hkid
	}
)

// newHnode returns a node owned by own with bitmap, whose slots are a copy
// of kids with room for extra more: the next insertion usually follows.
func newHnode(own *Map, bitmap uint32, kids []hkid, extra int) *hnode {
	var c *hnode
	var arr []hkid
	switch want := len(kids) + extra; {
	case want <= 2:
		x := &hnode2{}
		c, arr = &x.hnode, x.arr[:]
	case want <= 4:
		x := &hnode4{}
		c, arr = &x.hnode, x.arr[:]
	case want <= 8:
		x := &hnode8{}
		c, arr = &x.hnode, x.arr[:]
	case want <= 16:
		x := &hnode16{}
		c, arr = &x.hnode, x.arr[:]
	default:
		x := &hnode32{}
		c, arr = &x.hnode, x.arr[:]
	}
	c.owner, c.bitmap = own, bitmap
	c.kids = arr[:len(kids)]
	copy(c.kids, kids)
	return c
}

// editable returns n itself when own may change it in place, else a copy
// owned by own (nil: by nobody).
func (n *hnode) editable(own *Map) *hnode {
	if own != nil && n.owner == own {
		return n
	}
	if n.kids == nil {
		return &hnode{owner: own, bitmap: n.bitmap, coll: slices.Clone(n.coll)}
	}
	return newHnode(own, n.bitmap, n.kids, 1)
}

// assoc returns the node with e in place of any entry of the same key, and
// the entry it replaced (nil when e is a new key). The recursion is at most
// 14 levels deep: thirteen five-bit levels exhaust the 64-bit hash, and a
// collision list ends it.
func (n *hnode) assoc(own *Map, shift uint, e *hentry) (*hnode, *hentry) {
	if n == nil {
		return newHnode(own, 1<<((e.h>>shift)&31), []hkid{{e: e}}, 1), nil
	}
	if n.coll != nil {
		for i, c := range n.coll {
			if c.k == e.k {
				nn := n.editable(own)
				nn.coll[i] = e
				return nn, c
			}
		}
		nn := n.editable(own)
		nn.coll = append(nn.coll, e)
		return nn, nil
	}
	bit := uint32(1) << ((e.h >> shift) & 31)
	idx := bits.OnesCount32(n.bitmap & (bit - 1))
	if n.bitmap&bit == 0 {
		nn := n.editable(own)
		nn.kids = slices.Insert(nn.kids, idx, hkid{e: e})
		nn.bitmap |= bit
		return nn, nil
	}
	kid := n.kids[idx]
	if kid.sub != nil {
		sub, old := kid.sub.assoc(own, shift+5, e)
		if sub == kid.sub {
			return n, old // changed in place below; n is own's too
		}
		nn := n.editable(own)
		nn.kids[idx].sub = sub
		return nn, old
	}
	old := kid.e
	if old.k == e.k {
		nn := n.editable(own)
		nn.kids[idx].e = e
		return nn, old
	}
	var sub *hnode
	if old.h == e.h {
		sub = &hnode{owner: own, coll: []*hentry{old, e}}
	} else {
		sub = splitEntries(own, shift+5, old, e)
	}
	nn := n.editable(own)
	nn.kids[idx] = hkid{sub: sub}
	return nn, nil
}

// splitEntries makes the subtree holding two entries whose hashes differ.
// They differ in some bit below 64, so this ends by shift 60 at the latest.
func splitEntries(own *Map, shift uint, a, b *hentry) *hnode {
	ia, ib := (a.h>>shift)&31, (b.h>>shift)&31
	if ia == ib {
		return newHnode(own, 1<<ia, []hkid{{sub: splitEntries(own, shift+5, a, b)}}, 1)
	}
	if ia > ib {
		a, b = b, a
		ia, ib = ib, ia
	}
	return newHnode(own, 1<<ia|1<<ib, []hkid{{e: a}, {e: b}}, 0)
}

// Put sets a key/value entry in m itself. Replacing an entry replaces its
// KEY item too: map:put(map{3:..}, xs:float('3.0'), ..) is map(xs:float, ..)
// (map-put-011, map-merge-011 use-last, same-key-004 keys become xs:float+).
func (m *Map) Put(key Item, val Object) { m.fill(new(hentry), key, val) }

// fill is Put with the entry's room e, which must be a new one; it reports
// whether the key is new to the map.
func (m *Map) fill(e *hentry, key Item, val Object) bool {
	k := mapKey(key)
	*e = hentry{h: mapHash(k), k: k, key: key, val: val}
	return m.place(e)
}

// place is fill with an entry that has been filled in.
func (m *Map) place(e *hentry) bool {
	var own *Map
	if !m.frozen.Load() {
		own = m
	}
	root, old := m.root.assoc(own, 0, e)
	m.root = root
	if old == nil {
		m.appendSlot(mapSlot{h: e.h, k: e.k})
	}
	m.summarize(e.key, e.val, len(m.order) == 1 && old == nil)
	return old == nil
}

// appendSlot adds a new key at the end of m's insertion order, in the shared
// backing array when no other map has claimed that place, else in a copy.
func (m *Map) appendSlot(s mapSlot) {
	if m.log != nil {
		m.log.mu.Lock()
		if m.log.n == len(m.order) {
			m.order = append(m.order, s)
			m.log.n++
			m.log.mu.Unlock()
			return
		}
		m.log.mu.Unlock()
		order := make([]mapSlot, len(m.order), len(m.order)+len(m.order)/2+1)
		copy(order, m.order)
		m.order = order
	}
	m.order = append(m.order, s)
	m.log = &mapLog{n: len(m.order)}
}

// summarize folds one entry into the map(K, V) summary; first says it is
// the only entry.
func (m *Map) summarize(key Item, val Object, first bool) {
	kt, kok := itemAtomType(key)
	vt, vok := singleAtomType(val)
	if first {
		m.kt, m.keysOne = kt, kok
		m.vt, m.valsOne = vt, vok
		return
	}
	if m.keysOne && (!kok || kt != m.kt) {
		m.keysOne = false
	}
	if m.valsOne && (!vok || vt != m.vt) {
		m.valsOne = false
	}
}

// singleAtomType returns the atomic type of a value that is exactly one
// atomic item.
func singleAtomType(o Object) (AtomType, bool) {
	if s, ok := o.(Sequence); ok {
		if len(s) != 1 {
			return 0, false
		}
		o = s[0]
	}
	return itemAtomType(o)
}

// With returns a new map: m with the entry key→val set, sharing all of m it
// can. m is frozen from now on (see Map).
func (m *Map) With(key Item, val Object) *Map {
	nm := m.share()
	nm.Put(key, val)
	return nm
}

// behind is front with the entries of m, the larger map, whose keys front has
// not: map:merge((front, m)). m is frozen from now on.
func (m *Map) behind(front *Map, own bool) *Map {
	nm := m.share()
	nm.log = &mapLog{}
	nm.order = make([]mapSlot, 0, len(m.order)+len(front.order))
	nm.order = append(nm.order, front.order...)
	replaced := false
	for _, s := range front.order {
		if own && m.root.find(s.h, s.k) != nil {
			replaced = true
			continue
		}
		e := front.root.find(s.h, s.k)
		var old *hentry
		nm.root, old = nm.root.assoc(nm, 0, &hentry{h: e.h, k: e.k, key: e.key, val: e.val})
		replaced = replaced || old != nil
		nm.summarize(e.key, e.val, false)
	}
	if !replaced {
		nm.order = append(nm.order, m.order...)
	} else {
		for _, s := range m.order {
			if front.root.find(s.h, s.k) == nil {
				nm.order = append(nm.order, s)
			}
		}
	}
	nm.log.n = len(nm.order)
	return nm
}

// share is a new map with m's entries, for its maker to Put into. m is frozen
// from now on.
func (m *Map) share() *Map {
	if !m.frozen.Load() {
		m.frozen.Store(true)
	}
	return &Map{root: m.root, order: m.order, log: m.log,
		kt: m.kt, vt: m.vt, keysOne: m.keysOne, valsOne: m.valsOne}
}

// Without returns m without the entries of the given keys, sharing all of m
// it can; m itself when it has none of them. m is frozen from now on. The
// first or the last key leaves the insertion order by a cut; a key between
// them, or several, by one copy of it.
func (m *Map) Without(keys []mkey) *Map {
	nm := m
	for _, k := range keys {
		h := mapHash(k)
		if nm.root.find(h, k) == nil {
			continue
		}
		if nm == m {
			if !m.frozen.Load() {
				m.frozen.Store(true)
			}
			nm = &Map{root: m.root, order: m.order, log: m.log,
				kt: m.kt, vt: m.vt, keysOne: m.keysOne, valsOne: m.valsOne}
		}
		nm.root = nm.root.dissoc(nm, 0, h, k)
	}
	if nm == m {
		return m
	}
	n := len(m.order)
	if nm.root == nil {
		return NewMap()
	}
	if len(keys) == 1 {
		switch keys[0] {
		case m.order[0].k:
			// The room behind the list goes to the new map, which counts
			// from its own first slot; a map that shared the old count
			// finds the place after its end taken and copies.
			nm.order = m.order[1:n:n]
			if m.log != nil {
				m.log.mu.Lock()
				if m.log.n == n {
					m.log.n++
					nm.order = m.order[1:]
				}
				m.log.mu.Unlock()
			}
			nm.log = &mapLog{n: n - 1}
			return nm
		case m.order[n-1].k:
			nm.order = m.order[:n-1]
			return nm
		}
	}
	order := make([]mapSlot, 0, n)
	for _, s := range m.order {
		if !slices.Contains(keys, s.k) {
			order = append(order, s)
		}
	}
	nm.order, nm.log = order, &mapLog{n: len(order)}
	return nm
}

// dissoc returns the node without the entry of key k (hash h), which it has;
// nil when nothing is left.
func (n *hnode) dissoc(own *Map, shift uint, h uint64, k mkey) *hnode {
	if n.coll != nil {
		nn := &hnode{owner: own}
		for _, e := range n.coll {
			if e.k != k {
				nn.coll = append(nn.coll, e)
			}
		}
		if nn.coll == nil {
			return nil
		}
		return nn
	}
	bit := uint32(1) << ((h >> shift) & 31)
	idx := bits.OnesCount32(n.bitmap & (bit - 1))
	if sub := n.kids[idx].sub; sub != nil {
		if sub = sub.dissoc(own, shift+5, h, k); sub != nil {
			nn := n.editable(own)
			nn.kids[idx] = hkid{sub: sub}
			if len(sub.kids) == 1 && sub.kids[0].sub == nil {
				nn.kids[idx] = sub.kids[0] // an entry alone needs no subtree
			} else if len(sub.coll) == 1 {
				nn.kids[idx] = hkid{e: sub.coll[0]}
			}
			return nn
		}
	}
	if len(n.kids) == 1 {
		return nil
	}
	nn := n.editable(own)
	nn.kids = slices.Delete(nn.kids, idx, idx+1)
	nn.bitmap &^= bit
	return nn
}

// smallKey is the value of an integer key: its canonical form (mapKey) are the digits.
func smallKey(key Item) (int64, bool) {
	if a, ok := key.(*Atomic); ok {
		return a.intFast()
	}
	return 0, false
}

// Get returns the value for key (empty sequence if absent).
func (m *Map) Get(key Item) Object {
	if n, ok := smallKey(key); ok {
		return m.getInt(n)
	}
	k := mapKey(key)
	if e := m.root.find(mapHash(k), k); e != nil {
		return e.val
	}
	return emptySeq
}

// getInt is Get for the xs:integer n.
func (m *Map) getInt(n int64) Object {
	var room [20]byte
	// (A string that does not escape: no allocation.)
	k := mkey{'n', string(strconv.AppendInt(room[:0], n, 10))}
	if e := m.root.find(mapHash(k), k); e != nil {
		return e.val
	}
	return emptySeq
}

// hasStringKey reports whether the xs:string key s is present: the key of
// NewString(s) is mkey{'s', s} (mapKey), without the atom.
func (m *Map) hasStringKey(s string) bool {
	k := mkey{'s', s}
	return m.root.find(mapHash(k), k) != nil
}

// Contains reports whether key is present.
func (m *Map) Contains(key Item) bool {
	if n, ok := smallKey(key); ok {
		var room [20]byte
		k := mkey{'n', string(strconv.AppendInt(room[:0], n, 10))}
		return m.root.find(mapHash(k), k) != nil
	}
	k := mapKey(key)
	return m.root.find(mapHash(k), k) != nil
}

// Keys returns the keys in insertion order, in a new slice.
func (m *Map) Keys() []Item {
	if len(m.order) == 0 {
		return nil
	}
	out := make([]Item, len(m.order))
	for i, s := range m.order {
		out[i] = m.root.find(s.h, s.k).key
	}
	return out
}

// Range calls f for every entry in insertion order, until f returns false.
func (m *Map) Range(f func(key Item, val Object) bool) {
	for _, s := range m.order {
		e := m.root.find(s.h, s.k)
		if !f(e.key, e.val) {
			return
		}
	}
}

// Size returns the number of entries.
func (m *Map) Size() int { return len(m.order) }

// stringKeys reports whether every key is a string, an xs:anyURI or untyped, so
// that no two of them have the same string.
func (m *Map) stringKeys() bool {
	return m.keysOne && (m.kt == XSuntypedAtomic || m.kt == XSanyURI || isStringType(m.kt))
}

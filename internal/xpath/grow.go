package xpath

import (
	"unsafe"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// A loop that builds its result by lengthening a sequence or a string each
// time round — fold-left($s, (), function($r, $x) {$r, f($x)}), an
// xsl:iterate parameter bound to ($seen, .) or concat($text, .), a recursion
// passing (head($rest), $done) — copied all of it on every turn. The values
// are immutable, but the room behind one is nobody's: a run remembers the
// arrays its last long results live in, and where a result ends at the end
// of the used part of one, what is appended to it is written behind it (as
// Array.Append does for arrays). Appending twice to one value finds the
// room taken the second time and copies. What was once handed out is never
// written again, and its capacity is cut, so no append can.
//
// A long sequence or string made for the first time gets an array of just
// its size: room is only made for one that is being lengthened.

// growMin is the number of items, growMinStr the number of bytes from which
// a sequence and a string are remembered.
const (
	growMin    = 32
	growMinStr = 256
)

// growSlots is how many arrays of each kind a run remembers: a map whose entries are
// lengthened in turns, map:put($groups, $k, ($groups($k), .)), has one for each key. From
// growFew arrays on only while all of them together have at most growRoom places.
const (
	growSlots = 64
	growFew   = 4
	growRoom  = 1 << 15
)

// growBuf is an array of which [lo, hi) is in use by values handed out.
type growBuf[T any] struct {
	full   []T
	lo, hi int
	plain  bool // nodes none of which is a carrier (noCarriers)
}

type growBufs[T any] struct {
	slots []growBuf[T]
	next  int // the slot to give up next
	last  int // the slot of the last result
}

// join is front, base and back in one slice.
func (g *growBufs[T]) join(front, base, back []T) []T {
	n := len(base)
	total := len(front) + n + len(back)
	for i := range g.slots {
		s := &g.slots[i]
		if s.hi-s.lo < n {
			continue
		}
		atEnd := &s.full[s.hi-1] == &base[n-1]
		atStart := &s.full[s.lo] == &base[0]
		if !atEnd && len(back) > 0 || !atStart && len(front) > 0 || !atEnd && !atStart {
			continue
		}
		g.last, s.plain = i, false
		if g.next == i { // the slot in use is not the next to go
			g.next = (i + 1) % len(g.slots)
		}
		if s.lo >= len(front) && len(s.full)-s.hi >= len(back) {
			lo, hi := s.lo, s.hi
			if len(front) > 0 {
				lo -= len(front)
				copy(s.full[lo:], front)
				s.lo = lo
			} else {
				lo = s.hi - n
			}
			if len(back) > 0 {
				copy(s.full[hi:], back)
				hi += len(back)
				s.hi = hi
			} else {
				hi = lo + total
			}
			return s.full[lo:hi:hi]
		}
		// No room left: a new array, with room on the side that grows.
		before, after := 0, 0
		if len(front) > 0 {
			before = total/2 + growMin
		}
		if len(back) > 0 {
			after = total/2 + growMin
		}
		full := make([]T, before+total+after)
		k := before
		k += copy(full[k:], front)
		k += copy(full[k:], base)
		copy(full[k:], back)
		*s = growBuf[T]{full: full, lo: before, hi: before + total}
		return full[before : before+total : before+total]
	}
	full := make([]T, 0, total)
	full = append(append(append(full, front...), base...), back...)
	g.keep(growBuf[T]{full: full, hi: total})
	return full
}

// keep remembers b, in place of another one if there are enough of them.
func (g *growBufs[T]) keep(b growBuf[T]) {
	if n := len(g.slots); n < growSlots {
		room := len(b.full)
		for i := range g.slots {
			room += len(g.slots[i].full)
		}
		if n < growFew || room <= growRoom {
			g.last = n
			g.slots = append(g.slots, b)
			return
		}
	}
	if g.next >= len(g.slots) {
		g.next = 0
	}
	g.slots[g.next], g.last = b, g.next
	g.next = (g.next + 1) % len(g.slots)
}

// withRoom is front, base and back in an array of their own with room for what is going
// to be added on the side something was added to (behind, if none was).
func (s *ArgStack) withRoom(front, base, back []Item) Sequence {
	if s.growItems == nil {
		s.growItems = new(growBufs[Item])
	}
	g := s.growItems
	total := len(front) + len(base) + len(back)
	before, after := 0, total/4+growMin
	if len(front) > 0 {
		before, after = after, 0
	}
	full := make([]Item, before+total+after)
	k := before
	k += copy(full[k:], front)
	k += copy(full[k:], base)
	copy(full[k:], back)
	g.keep(growBuf[Item]{full: full, lo: before, hi: before + total})
	return full[before : before+total : before+total]
}

// Join is the value of (front, long, back).
func (s *ArgStack) Join(front []Item, long Object, back []Item) Object {
	if s != nil {
		if v, ok := s.joinSequence(front, long, back); ok {
			return v
		}
	}
	items := append(make([]Item, 0, len(front)+itemCount(long)+len(back)), front...)
	return FromItems(append(appendItems(items, long), back...))
}

// joinSequence is the value of (front, base, back), base being the longest
// part; ok is false when the general construction must make it.
func (s *ArgStack) joinSequence(front []Item, base Object, back []Item) (Object, bool) {
	alone := len(front) == 0 && len(back) == 0
	switch b := base.(type) {
	case Sequence:
		// A sequence with an item that is no node stays one.
		mixed := false
		for _, it := range b {
			if _, isNode := it.(*xmltree.Node); !isNode {
				mixed = true
				break
			}
		}
		if !mixed || disableLazy {
			return nil, false
		}
		if alone {
			return b[:len(b):len(b)], true
		}
		if s.growItems == nil {
			s.growItems = new(growBufs[Item])
		}
		return Sequence(s.growItems.join(front, b, back)), true
	case NodeSet:
		if disableLazy {
			return nil, false
		}
		// (Short parts: their items are few.)
		nodes := make([]*xmltree.Node, 0, len(front)+len(back))
		for _, part := range [2][]Item{front, back} {
			for _, it := range part {
				n, isNode := it.(*xmltree.Node)
				if !isNode || n == nil || n.RealItem() != nil {
					return nil, false
				}
				nodes = append(nodes, n)
			}
		}
		if !s.noCarriers(b) {
			return nil, false
		}
		if alone {
			return b[:len(b):len(b)], true
		}
		joined := s.joinNodes(nodes[:len(front)], b, nodes[len(front):])
		s.growNodes.slots[s.growNodes.last].plain = true
		return joined, true
	}
	return nil, false
}

// grownPlain reports whether ns lies in an array that holds no carrier.
func (s *ArgStack) grownPlain(ns NodeSet) bool {
	if s.growNodes != nil {
		for i := range s.growNodes.slots {
			if b := &s.growNodes.slots[i]; b.plain && within(b.full[b.lo:b.hi], ns) {
				return true
			}
		}
	}
	return false
}

func (s *ArgStack) joinNodes(front, base, back NodeSet) NodeSet {
	if s.growNodes == nil {
		s.growNodes = new(growBufs[*xmltree.Node])
	}
	return s.growNodes.join(front, base, back)
}

// joinOrdered is the union of two sets when one, long, lies before all of the
// other in document order and both are in order themselves.
func (s *ArgStack) joinOrdered(l, r NodeSet) (NodeSet, bool) {
	if s == nil || disableLazy || len(l) == 0 || len(r) == 0 || max(len(l), len(r)) < growMin {
		return nil, false
	}
	if !docOrderBefore(l[len(l)-1], r[0]) {
		if !docOrderBefore(r[len(r)-1], l[0]) {
			return nil, false
		}
		l, r = r, l
	}
	if !s.inOrder(l) || !s.inOrder(r) {
		return nil, false
	}
	var u NodeSet
	if len(l) >= len(r) {
		u = s.joinNodes(nil, l, r)
	} else {
		u = s.joinNodes(l, r, nil)
	}
	s.ordered = u
	return u, true
}

// inOrder is alreadyNormalized, remembering the long set it held for last.
func (s *ArgStack) inOrder(ns NodeSet) bool {
	if within(s.ordered, ns) {
		return true
	}
	if !alreadyNormalized(ns) {
		return false
	}
	if len(ns) >= growMin {
		s.ordered = ns
	}
	return true
}

// noCarriers reports whether no node of ns stands for another item
// (xmltree.Node.RealItem). The set found so last is remembered: a set grown
// from it, or a part of it, is not read again.
func (s *ArgStack) noCarriers(ns NodeSet) bool {
	if len(ns) == 0 {
		return true
	}
	if s != nil && (within(s.plain, ns) || s.grownPlain(ns)) {
		return true
	}
	for _, n := range ns {
		// (A carrier is always a text node.)
		if n != nil && n.Kind == xmltree.KindText && n.RealItem() != nil {
			return false
		}
	}
	if s != nil && len(ns) >= growMin {
		s.plain = ns
	}
	return true
}

// within reports whether part is a part of the array whole is a slice of,
// inside whole.
func within(whole, part NodeSet) bool {
	if len(part) > len(whole) || len(part) == 0 {
		return false
	}
	lo := uintptr(unsafe.Pointer(&whole[0]))
	hi := uintptr(unsafe.Pointer(&whole[len(whole)-1]))
	return uintptr(unsafe.Pointer(&part[0])) >= lo && uintptr(unsafe.Pointer(&part[len(part)-1])) <= hi
}

// strBuf is a string whose bytes are the first ones of an array of size
// bytes that this run made.
type strBuf struct {
	s    string
	size int
}

type strBufs struct {
	slots [growFew]strBuf
	next  int
}

// appendString is base followed by rest.
func (s *ArgStack) appendString(base, rest string) string {
	checkString(len(base) + len(rest))
	if s == nil || disableLazy || len(base) < growMinStr || len(rest) == 0 {
		return base + rest
	}
	g := s.growStrs
	if g == nil {
		g = new(strBufs)
		s.growStrs = g
	}
	total := len(base) + len(rest)
	for i := range g.slots {
		b := &g.slots[i]
		if len(b.s) != len(base) || unsafe.StringData(b.s) != unsafe.StringData(base) {
			continue
		}
		g.next = i ^ 1
		if b.size < total {
			full := make([]byte, total+total/2)
			copy(full, base)
			copy(full[len(base):], rest)
			b.s, b.size = unsafe.String(&full[0], total), len(full)
			return b.s
		}
		copy(unsafe.Slice(unsafe.StringData(b.s), b.size)[len(base):], rest)
		b.s = unsafe.String(unsafe.StringData(b.s), total)
		return b.s
	}
	joined := base + rest
	g.slots[g.next] = strBuf{s: joined, size: total}
	g.next = (g.next + 1) % growFew
	return joined
}

// argStackOf is ctx's ArgStack, nil without one.
func argStackOf(ctx *Context) *ArgStack {
	if ctx == nil {
		return nil
	}
	return ctx.ArgStack
}

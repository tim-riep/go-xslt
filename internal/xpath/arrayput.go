package xpath

import (
	"math/bits"
	"sync/atomic"
	"unsafe"
)

// An array used like a vector: array:put($a, $i, $v) once per step, array:append and
// array:remove at its end. A copy of the members for each was quadratic, so from arrayPutMin
// members on the new array has the members of the old one (base) and a tree of what differs
// from them. Neither is ever written once made: a change copies the nodes on its path.

const arrayPutMin = 64

// arrayLog is what the arrays grown from one another share (see Array.Append); of an array
// with changes it is its own, and holds them.
type arrayLog struct {
	mapLog
	over *arrayOver
}

type arrayOver struct {
	base  []Object  // Array.members is a prefix of it
	log   *arrayLog // of base; nil: nothing may be appended to it
	root  unsafe.Pointer
	shift uint // of the root: 0 for an *overLeaf, else an *overNode
	flat  atomic.Pointer[[]Object]
}

const (
	overBits = 3
	overSize = 1 << overBits
)

type overNode struct{ kids [overSize]unsafe.Pointer }

type overLeaf struct {
	set uint8 // which are changed
	v   [overSize]Object
}

// find returns the changed member i (from 0), if it is one.
func (o *arrayOver) find(i int) (Object, bool) {
	p := o.root
	if i>>o.shift >= overSize {
		return nil, false
	}
	for s := o.shift; p != nil; s -= overBits {
		if s == 0 {
			l := (*overLeaf)(p)
			k := i & (overSize - 1)
			return l.v[k], l.set&(1<<k) != 0
		}
		p = (*overNode)(p).kids[i>>s&(overSize-1)]
	}
	return nil, false
}

// with is o with member i changed to v.
func (o *arrayOver) with(i int, v Object) *arrayOver {
	out := &arrayOver{base: o.base, log: o.log, root: o.root, shift: o.shift}
	for i>>out.shift >= overSize {
		if out.root != nil {
			out.root = unsafe.Pointer(&overNode{kids: [overSize]unsafe.Pointer{out.root}})
		}
		out.shift += overBits
	}
	out.root = overSet(out.root, out.shift, i, v)
	return out
}

func overSet(p unsafe.Pointer, shift uint, i int, v Object) unsafe.Pointer {
	k := i >> shift & (overSize - 1)
	if shift == 0 {
		l := new(overLeaf)
		if p != nil {
			*l = *(*overLeaf)(p)
		}
		l.set |= 1 << k
		l.v[k] = v
		return unsafe.Pointer(l)
	}
	n := new(overNode)
	if p != nil {
		*n = *(*overNode)(p)
	}
	n.kids[k] = overSet(n.kids[k], shift-overBits, i, v)
	return unsafe.Pointer(n)
}

// walkOver calls f for the changes below p that are not the ones below old: a node both have
// is passed over whole.
func walkOver(p, old unsafe.Pointer, shift uint, at int, f func(i int, v Object)) {
	if p == nil || p == old {
		return
	}
	if shift == 0 {
		l := (*overLeaf)(p)
		for set := l.set; set != 0; set &= set - 1 {
			k := bits.TrailingZeros8(set)
			f(at+k, l.v[k])
		}
		return
	}
	n := (*overNode)(p)
	for k, kid := range n.kids {
		var was unsafe.Pointer
		if old != nil {
			was = (*overNode)(old).kids[k]
		}
		walkOver(kid, was, shift-overBits, at+k<<shift, f)
	}
}

func (a *Array) over() *arrayOver {
	if a.claim == nil {
		return nil
	}
	return a.claim.over
}

// changed returns member i (from 0) of an array with changes.
func (a *Array) changed(i int) Object {
	if v, ok := a.claim.over.find(i); ok {
		return v
	}
	return a.members[i]
}

// flat returns the members of an array with changes as a list, made once.
func (a *Array) flat() []Object {
	o, n := a.claim.over, len(a.members)
	if f := o.flat.Load(); f != nil {
		return *f
	}
	if o.root == nil {
		return a.members[:n:n]
	}
	ms := make([]Object, n)
	copy(ms, a.members)
	walkOver(o.root, nil, o.shift, 0, func(i int, v Object) {
		if i < n {
			ms[i] = v
		}
	})
	if !o.flat.CompareAndSwap(nil, &ms) {
		ms = *o.flat.Load()
	}
	return ms
}

// changes returns the arrayOver to change a member of a in; nil: copy the members.
func (a *Array) changes() *arrayOver {
	if len(a.members) < arrayPutMin || disableLazy {
		return nil
	}
	if o := a.over(); o != nil {
		return o // (also where its members were listed: a MatchMemo goes by the base)
	}
	return &arrayOver{base: a.members, log: a.claim}
}

// Put is a with member i (from 1, within it) replaced by v.
func (a *Array) Put(i int, v Object) *Array {
	if o := a.changes(); o != nil {
		return &Array{members: o.base[:len(a.members)], claim: &arrayLog{over: o.with(i-1, v)}}
	}
	m := a.Members()
	out := newArray(len(m))
	copy(out.members, m)
	out.members[i-1] = v
	return out
}

// first is the first n members of a, to which others may be appended.
func (a *Array) first(n int) *Array {
	if o := a.changes(); o != nil && 2*n >= len(o.base) {
		return &Array{members: o.base[:n], claim: &arrayLog{over: &arrayOver{base: o.base, log: o.log, root: o.root, shift: o.shift}}}
	}
	return NewArray(a.Members()[:n:n])
}

// appended is a, an array with changes, followed by m; nil: copy the members.
func (a *Array) appended(m Object) *Array {
	o, n := a.claim.over, len(a.members)
	if n < len(o.base) {
		return &Array{members: o.base[:n+1], claim: &arrayLog{over: o.with(n, m)}}
	}
	base := &Array{members: o.base, claim: o.log}
	if !base.roomBehind() {
		return nil
	}
	base = base.Append(m)
	next := &arrayOver{base: base.members, log: base.claim, root: o.root, shift: o.shift}
	if _, ok := o.find(n); ok { // (left by an array this one is the front of)
		next = next.with(n, m)
	}
	return &Array{members: base.members, claim: &arrayLog{over: next}}
}

// roomBehind reports whether Append finds the place behind a's members free.
func (a *Array) roomBehind() bool {
	c := a.claim
	if c == nil || cap(a.members) == len(a.members) {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n == len(a.members)
}

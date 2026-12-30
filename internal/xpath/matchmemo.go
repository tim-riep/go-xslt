package xpath

import "unsafe"

// MatchMemo remembers the last long value a host found to match one declared
// type as it is. A recursion that hands on the rest of a list, or a loop
// that passes the same list to a function, had each of its items tested
// against the parameter's type again on every call. A sequence, a node set
// and an array's members are never written to once made, so what was tested
// need not be tested again, nor a part of it.
type MatchMemo struct {
	seq   Sequence
	nodes NodeSet
	arr   []Object   // an array's members
	over  *arrayOver // and what is changed in them (arrayput.go)
	m     *Map
}

// The lengths a value is remembered from: an array or a map mostly answers
// from a summary of its members.
const (
	matchMemoMin    = 64
	matchMemoStruct = 512
)

// LongValue reports whether v is long enough for a MatchMemo.
func LongValue(v Object) bool {
	switch x := v.(type) {
	case NodeSet:
		return len(x) >= matchMemoMin
	case Sequence:
		return len(x) >= matchMemoMin
	case *Array:
		return len(x.members) >= matchMemoStruct
	case *Map:
		return len(x.order) >= matchMemoStruct
	}
	return false
}

// Holds reports whether v is known to match st, the type the memo is kept for.
func (m *MatchMemo) Holds(st *SeqType, v Object) bool {
	many := !st.Empty && (st.Occur == '*' || st.Occur == '+')
	switch x := v.(type) {
	case Sequence:
		return many && len(x) >= matchMemoMin && partOf(m.seq, x)
	case NodeSet:
		return many && len(x) >= matchMemoMin && partOf(m.nodes, x)
	case *Array:
		return !disableLazy && len(x.members) >= matchMemoStruct && x.over() == m.over && partOf(m.arr, x.members)
	case *Map:
		return x == m.m && x != nil
	}
	return false
}

// Added returns what v has before or behind the value known to match st; it
// is nil when v is not that value with something added to it. A list grown by
// one item per step then has only that item tested.
func (m *MatchMemo) Added(st *SeqType, v Object) Object {
	if x, isArray := v.(*Array); isArray {
		if x.over() == nil && m.over == nil && st.Item.atomicMembers() {
			return nil // (membersAreAtomic remembers how far it has looked)
		}
		return m.addedMembers(x)
	}
	if st.Empty || st.Occur != '*' && st.Occur != '+' {
		return nil
	}
	switch x := v.(type) {
	case Sequence:
		if rest := addedTo(m.seq, x); rest != nil {
			return rest
		}
	case NodeSet:
		if rest := addedTo(m.nodes, x); rest != nil {
			return rest
		}
	}
	return nil
}

// addedMembers returns an array of the members x has and the known one had not, where x is
// the known one with members put or appended: nil elsewhere.
func (m *MatchMemo) addedMembers(x *Array) Object {
	n, known := len(x.members), len(m.arr)
	if n < matchMemoStruct || known == 0 || disableLazy || &x.members[0] != &m.arr[0] {
		return nil
	}
	added := &Array{}
	is, was := x.over(), m.over
	if n > known && is == nil {
		added.members = append(added.members, x.members[known:]...)
	}
	for i := known; i < n && is != nil; i++ {
		added.members = append(added.members, x.Get(i+1)) // (a tree kept from a longer array may have them)
	}
	if is == nil {
		if was != nil {
			return nil // (the members were known as changed, not as they are)
		}
		return added
	}
	add := func(i int, _ Object) {
		if i < n {
			added.members = append(added.members, x.Get(i+1))
		}
	}
	if was == nil || was.root == nil {
		walkOver(is.root, nil, is.shift, 0, add)
	} else if is.shift == was.shift {
		walkOver(is.root, was.root, is.shift, 0, add)
		walkOver(was.root, is.root, is.shift, 0, add) // (what is as it was before a change)
	} else {
		return nil
	}
	return added
}

// Grown is v converted to st where v is the value known to match st with something
// added that has to be converted: ($seen, @id) for a list of strings. Only what was added is
// converted. It is nil where v is no such value, or does not convert.
func (m *MatchMemo) Grown(st *SeqType, v Object, ctx *Context, stack *ArgStack) Object {
	x, isSeq := v.(Sequence)
	if !isSeq || stack == nil {
		return nil
	}
	rest, _ := m.Added(st, v).(Sequence)
	if rest == nil {
		return nil // (x[:len(x)-len(rest)] or what follows rest is known)
	}
	cv, _, ok := CoerceToSeqTypeSame(st, FromItems(rest), ctx)
	if !ok {
		return nil
	}
	conv := Items(cv)
	var out Sequence
	if &rest[0] == &x[0] {
		out = stack.withRoom(conv, x[len(rest):], nil)
	} else {
		out = stack.withRoom(nil, x[:len(x)-len(rest)], conv)
	}
	m.seq = out
	return out
}

// Converted remembers out, what a value was converted to, and gives it with room to grow.
func (m *MatchMemo) Converted(out Object, stack *ArgStack) Object {
	if x, isSeq := out.(Sequence); isSeq && len(x) >= matchMemoMin && stack != nil && !disableLazy {
		out = stack.withRoom(nil, x, nil)
	}
	m.Record(out)
	return out
}

// Record remembers v, which matched as it is.
func (m *MatchMemo) Record(v Object) {
	switch x := v.(type) {
	case Sequence:
		if len(x) >= matchMemoMin && !partOf(m.seq, x) {
			m.seq = x
		}
	case NodeSet:
		if len(x) >= matchMemoMin && !partOf(m.nodes, x) {
			m.nodes = x
		}
	case *Array:
		if len(x.members) >= matchMemoStruct {
			m.arr, m.over = x.members, x.over()
		}
	case *Map:
		if x.Size() >= matchMemoStruct {
			m.m = x
		}
	}
}

// addedTo returns what whole has before or behind known, when it is known
// with something added in place (growBufs); else nil.
func addedTo[T any, S ~[]T](known, whole S) S {
	n := len(whole) - len(known)
	switch {
	case len(known) == 0 || len(whole) == 0 || disableLazy:
	case len(whole) >= matchMemoMin && partOf(known, whole[:1]) && &whole[0] != &known[0]:
		// A queue: what is left of known, and more behind it.
		off := int((uintptr(unsafe.Pointer(&whole[0])) - uintptr(unsafe.Pointer(&known[0]))) / unsafe.Sizeof(known[0]))
		if left := len(known) - off; left < len(whole) && &whole[left-1] == &known[len(known)-1] {
			return whole[left:]
		}
	case n <= 0:
	case &whole[0] == &known[0]:
		return whole[len(known):]
	case &whole[n] == &known[0]:
		return whole[:n:n]
	}
	return nil
}

// partOf reports whether the array of part lies within whole's.
func partOf[T any, S ~[]T](whole, part S) bool {
	if len(part) == 0 || len(whole) < len(part) || disableLazy {
		return false
	}
	p, q := uintptr(unsafe.Pointer(&part[0])), uintptr(unsafe.Pointer(&whole[0]))
	size := unsafe.Sizeof(part[0])
	return p >= q && p+uintptr(len(part))*size <= q+uintptr(len(whole))*size
}

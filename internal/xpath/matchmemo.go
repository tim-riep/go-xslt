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
	arr   []Object // an array's members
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
		return !disableLazy && len(x.members) >= matchMemoStruct && partOf(m.arr, x.members)
	case *Map:
		return x == m.m && x != nil
	}
	return false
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
			m.arr = x.members
		}
	case *Map:
		if x.Size() >= matchMemoStruct {
			m.m = x
		}
	}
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

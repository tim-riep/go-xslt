package xpath

import (
	"fmt"
	"math"
)

// This file implements the "maparray" family: additional map: and array:
// functions from XPath 3.1 Functions & Operators. All private helpers are
// prefixed with "ma" to avoid clashes with sibling files.

func init() {
	// map: namespace additions
	mapFuncs["find"] = maMapFind

	// array: namespace additions
	arrayFuncs["subarray"] = maArraySubarray
	arrayFuncs["remove"] = maArrayRemove
	arrayFuncs["insert-before"] = maArrayInsertBefore
	arrayFuncs["put"] = maArrayPut
	arrayFuncs["head"] = maArrayHead
	arrayFuncs["tail"] = maArrayTail
	arrayFuncs["reverse"] = maArrayReverse
	arrayFuncs["filter"] = maArrayFilter
	arrayFuncs["fold-left"] = maArrayFoldLeft
	arrayFuncs["fold-right"] = maArrayFoldRight
	arrayFuncs["for-each-pair"] = maArrayForEachPair
	arrayFuncs["sort"] = maArraySort
}

// arrayParam is argument i of a parameter declared array(*): one array, or the
// argument check (checkSig) would have refused the call.
func arrayParam(a []Object, i int) *Array {
	o := arg(a, i)
	if ar, ok := o.(*Array); ok {
		return ar
	}
	ar, _ := firstItem(o).(*Array)
	return ar
}

// maFuncArg returns the *Function from argument i, or an error.
func maFuncArg(args []Object, i, arity int) (*Function, error) {
	return hofFuncArg(fmt.Sprintf("array function argument %d", i+1), arg(args, i), arity)
}

// maMapFind searches the maps (and arrays) reachable in $input and collects,
// into a single array, every value associated with the given key. This is a
// pragmatic flattening of the spec's recursive descent.
func maMapFind(c *Context, a []Object) (Object, error) {
	key := firstItem(arg(a, 1))
	var found []Object
	var walk func(o Object)
	walk = func(o Object) {
		for _, it := range Items(o) {
			switch v := it.(type) {
			case *Map:
				if v.Contains(key) {
					found = append(found, v.Get(key))
				}
				for _, k := range v.Keys() {
					walk(v.Get(k))
				}
			case *Array:
				for _, m := range v.Members() {
					walk(m)
				}
			}
		}
	}
	walk(arg(a, 0))
	return NewArray(found), nil
}

// maArraySubarray implements array:subarray($a, $start [, $length]).
// 1-based; $start in 1..size+1; $length defaults to size-start+1.
func maArraySubarray(c *Context, a []Object) (Object, error) {
	ar := arrayParam(a, 0)
	size := ar.Size()
	start := sqToInt(arg(a, 1))
	length := size - start + 1
	if arg(a, 2) != nil {
		length = sqToInt(arg(a, 2))
	}
	if start == 1 && size >= arrayPutMin && length <= size && 2*length >= size {
		return ar.first(length), nil
	}
	m := ar.Members()
	if start < 1 || start > len(m)+1 {
		return nil, fmt.Errorf("err:FOAY0001: subarray start %d out of bounds", start)
	}
	if length < 0 {
		return nil, fmt.Errorf("err:FOAY0002: subarray length %d is negative", length)
	}
	if start+length > len(m)+1 {
		return nil, fmt.Errorf("err:FOAY0001: subarray range out of bounds")
	}
	part := m[start-1 : start-1+length : start-1+length]
	if length <= arrayShareMin || 8*length < len(m) {
		// (A small part of a large array does not keep it alive.)
		out := newArray(length)
		copy(out.members, part)
		return out, nil
	}
	return NewArray(part), nil
}

// arrayShareMin is the size up to which a part of an array is a copy.
const arrayShareMin = 8

// maArrayRemove implements array:remove($a, $positions). $positions may be a
// sequence of integer positions to drop (1-based).
func maArrayRemove(c *Context, a []Object) (Object, error) {
	ar := arrayParam(a, 0)
	if one, ok := arg(a, 1).(*Atomic); ok && ar.Size() >= arrayPutMin && sqToInt(one) == ar.Size() {
		return ar.first(ar.Size() - 1), nil
	}
	m := ar.Members()
	drop := map[int]bool{}
	if one, ok := arg(a, 1).(*Atomic); ok {
		if p := sqToInt(one); p >= 1 && p <= len(m) {
			switch {
			case len(m) <= arrayShareMin:
			case p == 1: // (as array:tail)
				return NewArray(m[1:]), nil
			case p == len(m):
				return NewArray(m[: p-1 : p-1]), nil
			}
			out := newArray(len(m) - 1)
			copy(out.members, m[:p-1])
			copy(out.members[p-1:], m[p:])
			return out, nil
		}
	}
	for _, it := range Items(arg(a, 1)) {
		p := sqToInt(it)
		if p < 1 || p > len(m) {
			return nil, fmt.Errorf("err:FOAY0001: remove position %d out of bounds", p)
		}
		drop[p] = true
	}
	var out []Object
	for i, member := range m {
		if !drop[i+1] {
			out = append(out, member)
		}
	}
	return NewArray(out), nil
}

// maArrayPut implements array:put($array, $position, $member): a new array with
// the member at $position (1..size) replaced by $member (a whole new member,
// which may itself be a sequence). $position out of range is FOAY0001.
func maArrayPut(c *Context, a []Object) (Object, error) {
	ar := arrayParam(a, 0)
	p := sqToInt(firstItem(arg(a, 1)))
	if p < 1 || p > ar.Size() {
		return nil, fmt.Errorf("err:FOAY0001: put position %d out of bounds (1..%d)", p, ar.Size())
	}
	return ar.Put(p, arg(a, 2)), nil
}

// maArrayInsertBefore implements array:insert-before($a, $position, $member).
// $position in 1..size+1; the new member is inserted before that position.
func maArrayInsertBefore(c *Context, a []Object) (Object, error) {
	ar := arrayParam(a, 0)
	pos := sqToInt(arg(a, 1))
	if pos == ar.Size()+1 {
		return ar.Append(arg(a, 2)), nil
	}
	m := ar.Members()
	if pos < 1 || pos > len(m) {
		return nil, fmt.Errorf("err:FOAY0001: insert position %d out of bounds", pos)
	}
	out := newArray(len(m) + 1)
	copy(out.members, m[:pos-1])
	out.members[pos-1] = arg(a, 2)
	copy(out.members[pos:], m[pos-1:])
	return out, nil
}

// maArrayHead implements array:head($a) -> the first member.
func maArrayHead(c *Context, a []Object) (Object, error) {
	ar := arrayParam(a, 0)
	if ar.Size() == 0 {
		return nil, fmt.Errorf("err:FOAY0001: array:head of empty array")
	}
	return ar.Get(1), nil
}

// maArrayTail implements array:tail($a) -> the array without its first member.
func maArrayTail(c *Context, a []Object) (Object, error) {
	ar := arrayParam(a, 0)
	if ar.Size() == 0 {
		return nil, fmt.Errorf("err:FOAY0001: array:tail of empty array")
	}
	// The members are never written once handed out: the tail shares them.
	return NewArray(ar.Members()[1:]), nil
}

// maArrayReverse implements array:reverse($a).
func maArrayReverse(c *Context, a []Object) (Object, error) {
	ar := arrayParam(a, 0)
	m := ar.Members()
	out := newArray(len(m))
	for i := range m {
		out.members[len(m)-1-i] = m[i]
	}
	return out, nil
}

// maArrayFilter implements array:filter($a, $f) keeping members for which the
// supplied function returns an effective boolean true.
func maArrayFilter(c *Context, a []Object) (Object, error) {
	ar := arrayParam(a, 0)
	fn, err := maFuncArg(a, 1, 1)
	if err != nil {
		return nil, err
	}
	var out []Object
	call := callArgs{fn: fn}
	for _, m := range ar.Members() {
		r, err := call.call(m)
		if err != nil {
			return nil, err
		}
		// function(item()*) as xs:boolean: the result must be exactly one
		// boolean, not an EBV (array-filter-007/009: substring-after(?, "e")
		// returns a string).
		b, ok := singleBoolean(r)
		if !ok {
			if b, err = convertedBoolean(r, "array:filter"); err != nil {
				return nil, err
			}
		}
		if b {
			out = append(out, m)
		}
	}
	return NewArray(out), nil
}

// maArrayFoldLeft implements array:fold-left($a, $zero, $f).
func maArrayFoldLeft(c *Context, a []Object) (Object, error) {
	ar := arrayParam(a, 0)
	fn, err := maFuncArg(a, 2, 2)
	if err != nil {
		return nil, err
	}
	acc, call := arg(a, 1), callArgs{fn: fn}
	for _, m := range ar.Members() {
		acc, err = call.call2(acc, m)
		if err != nil {
			return nil, err
		}
	}
	return acc, nil
}

// maArrayFoldRight implements array:fold-right($a, $zero, $f).
func maArrayFoldRight(c *Context, a []Object) (Object, error) {
	ar := arrayParam(a, 0)
	fn, err := maFuncArg(a, 2, 2)
	if err != nil {
		return nil, err
	}
	acc, call := arg(a, 1), callArgs{fn: fn}
	m := ar.Members()
	for i := len(m) - 1; i >= 0; i-- {
		acc, err = call.call2(m[i], acc)
		if err != nil {
			return nil, err
		}
	}
	return acc, nil
}

// maArrayForEachPair implements array:for-each-pair($a, $b, $f). It applies $f
// to corresponding members and returns an array of the results, stopping at
// the shorter array.
func maArrayForEachPair(c *Context, a []Object) (Object, error) {
	ar := arrayParam(a, 0)
	br := arrayParam(a, 1)
	fn, err := maFuncArg(a, 2, 2)
	if err != nil {
		return nil, err
	}
	n := ar.Size()
	if br.Size() < n {
		n = br.Size()
	}
	out := make([]Object, 0, n)
	call := callArgs{fn: fn}
	for i := 0; i < n; i++ {
		r, err := call.call2(ar.Members()[i], br.Members()[i])
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return NewArray(out), nil
}

// maArraySort implements array:sort($a [, $collation [, $key]]). The collation
// argument is accepted and ignored; the optional key function maps each member
// to a sort key.
func maArraySort(c *Context, a []Object) (Object, error) {
	ar := arrayParam(a, 0)
	var keyFn *Function
	if len(a) > 2 && arg(a, 2) != nil {
		var err error
		if keyFn, err = maFuncArg(a, 2, 1); err != nil {
			return nil, err
		}
	}
	// $collation (2nd argument) orders string-family keys; nil keeps the
	// codepoint comparison (fn-function-lookup-800: array:sort#2 caseblind).
	var uri Object
	if len(a) > 1 {
		uri = arg(a, 1)
	}
	coll, collKeys, err := sortCollation(c, uri)
	if err != nil {
		return nil, err
	}
	members := ar.Members()
	// Precompute each member's atomized sort key, propagating any key-function
	// error (array-sort-005/009).
	keys := make([][]Item, len(members))
	call := callArgs{fn: keyFn}
	for i, m := range members {
		k := Object(m)
		if keyFn != nil {
			r, err := call.call(m)
			if err != nil {
				return nil, err
			}
			k = r
		}
		atoms, err := Atomize(k)
		if err != nil {
			return nil, err
		}
		keys[i] = atoms
	}
	idx, err := sortedPlaces(keys, coll, collKeys)
	if err != nil {
		return nil, err
	}
	out := make([]Object, len(members))
	for i, k := range idx {
		out[i] = members[k]
	}
	return NewArray(out), nil
}

// maKeySeqCompareColl orders two atomized sort keys item-by-item; a shorter key
// that is a prefix of the other sorts first, and an incomparable pair is a
// type error (array-sort-003/007). An optional collation is applied
// to string-family key pairs.
func maKeySeqCompareColl(a, b []Item, coll func(x, y string) int) (int, error) {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for k := 0; k < n; k++ {
		var cmp int
		var err error
		if ax, ok := a[k].(*Atomic); ok && coll != nil && qnStringy(ax) {
			if ay, ok := b[k].(*Atomic); ok && qnStringy(ay) {
				cmp = coll(ax.Lexical(), ay.Lexical())
				if cmp != 0 {
					return cmp, nil
				}
				continue
			}
		}
		cmp, err = maKeyCompare(a[k], b[k])
		if err != nil {
			return 0, err
		}
		if cmp != 0 {
			return cmp, nil
		}
	}
	return len(a) - len(b), nil
}

// maKeyCompare orders two atomic sort-key items with fn:sort semantics: NaN
// (and the empty sequence, handled by the caller) sorts least, numeric keys
// compare numerically, string-family keys by codepoint, and a pair the
// operator lt does not compare is XPTY0004.
func maKeyCompare(x, y Item) (int, error) {
	ax, okx := x.(*Atomic)
	ay, oky := y.(*Atomic)
	if !okx || !oky {
		return 0, fmt.Errorf("err:XPTY0004: sort key must be atomic")
	}
	xn := (ax.T == XSdouble || ax.T == XSfloat) && math.IsNaN(ax.Float())
	yn := (ay.T == XSdouble || ay.T == XSfloat) && math.IsNaN(ay.Float())
	if xn || yn {
		switch {
		case xn && yn:
			return 0, nil
		case xn:
			return -1, nil
		default:
			return 1, nil
		}
	}
	if same := ax.T == ay.T && (ax.T == XSstring || ax.T == XSuntypedAtomic || ax.T == XSinteger); !same && cmpTypeError("<", ax, ay) != nil {
		return 0, fmt.Errorf("err:XPTY0004: incomparable sort keys")
	}
	cmp, ok := atomicCompare(ax, ay)
	if !ok {
		return 0, fmt.Errorf("err:XPTY0004: incomparable sort keys")
	}
	return cmp, nil
}

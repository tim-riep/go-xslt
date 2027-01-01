package xpath

import (
	"cmp"
	"slices"
	"sort"
	"strings"
)

// sortedPlaces returns the places of the items of fn:sort and array:sort in
// the order of their keys (F&O 3.1 §16.2.7); equal ones stay as they are.
func sortedPlaces(keys [][]Item, coll func(a, b string) int, made CollationKeys) ([]int, error) {
	idx := make([]int, len(keys))
	for i := range idx {
		idx[i] = i
	}
	if cols, ok := sortColumnsOf(keys, coll, made); ok {
		slices.SortFunc(idx, func(a, b int) int {
			for i := range cols {
				if r := cols[i].compare(a, b); r != 0 {
					return r
				}
			}
			return a - b // (a total order: what a stable sort gives)
		})
		return idx, nil
	}
	var sortErr error
	sort.SliceStable(idx, func(i, j int) bool {
		r, err := maKeySeqCompareColl(keys[idx[i]], keys[idx[j]], coll)
		if err != nil {
			if sortErr == nil {
				sortErr = err
			}
			return false
		}
		return r < 0
	})
	return idx, sortErr
}

// keyColumn holds the i-th value of every key where all of them are strings,
// or numbers that are exact as doubles (or doubles).
type keyColumn struct {
	strs []string
	nums []float64
}

func (k *keyColumn) compare(a, b int) int {
	if k.strs != nil {
		return strings.Compare(k.strs[a], k.strs[b])
	}
	return cmp.Compare(k.nums[a], k.nums[b]) // (NaN is the least, and equal to itself)
}

// maxKeyColumns bounds the values of a key sorted by columns.
const maxKeyColumns = 4

// sortColumnsOf takes the keys apart into columns; false when they are not all
// of one length and each column of one kind.
func sortColumnsOf(keys [][]Item, coll func(a, b string) int, made CollationKeys) ([]keyColumn, bool) {
	if len(keys) < 6 || len(keys[0]) == 0 || len(keys[0]) > maxKeyColumns || disableLazy {
		return nil, false
	}
	if coll != nil && made == nil {
		return nil, false
	}
	width := len(keys[0])
	cols := make([]keyColumn, width)
	for i := range cols {
		first, isAtom := keys[0][i].(*Atomic)
		if !isAtom {
			return nil, false
		}
		if isComparableAsString(first) {
			cols[i].strs = make([]string, len(keys))
		} else {
			cols[i].nums = make([]float64, len(keys))
		}
	}
	for n, key := range keys {
		if len(key) != width {
			return nil, false
		}
		for i := range cols {
			a, isAtom := key[i].(*Atomic)
			if !isAtom || isComparableAsString(a) != (cols[i].strs != nil) {
				return nil, false
			}
			if cols[i].strs != nil {
				cols[i].strs[n] = a.Lexical()
			} else if f, exact := exactDouble(a); exact {
				cols[i].nums[n] = f
			} else {
				return nil, false
			}
		}
	}
	if made != nil {
		for i := range cols {
			if cols[i].strs != nil {
				made(cols[i].strs)
			}
		}
	}
	return cols, true
}

// sortCollation is the collation fn:sort and array:sort compare strings by,
// with its keys where it has some: the one named by uri, else (also for an empty
// $collation) the default one. A nil compare is the codepoint collation.
func sortCollation(c *Context, uri Object) (compare func(a, b string) int, keys CollationKeys, err error) {
	if uri == nil || numIsEmpty(uri) {
		if compare = ctxCollation(c); compare != nil && c.DefaultCollationURI != "" {
			keys = namedCollation(c, c.DefaultCollationURI).sortKeys()
		}
		return compare, keys, nil
	}
	name, err := collationURI(c, uri)
	if err != nil || name == collCodepoint {
		return nil, nil, err
	}
	nc := namedCollation(c, name)
	if nc.err != nil {
		return nil, nil, nc.err
	}
	return nc.cmp, nc.sortKeys(), nil
}

func (nc *collNamed) sortKeys() CollationKeys {
	if !nc.keysDone && nc.err == nil {
		_, nc.keys, _ = ResolveCollatorKeys(nc.uri)
		nc.keysDone = true
	}
	return nc.keys
}

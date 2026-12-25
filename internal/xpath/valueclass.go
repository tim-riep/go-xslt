package xpath

import (
	"encoding/binary"
	"math"
	"slices"
	"sort"
	"time"
)

// otherBucketKey is dvBucketClass's key for a value that is neither a number
// nor a string: what atomicCompare compares of a date or time, a duration, a
// boolean, a QName and a binary value, after the family of types within which
// cmpTypeError lets it be compared.
func otherBucketKey(x *Atomic) (string, bool) {
	var buf [32]byte
	b := buf[:0]
	switch {
	case x.T == XSboolean:
		if x.b {
			return "bt", true
		}
		return "bf", true
	case isDateTimeType(x.T):
		t := x.tmv()
		b = append(b, 'd')
		b = append(b, byte(dtPrim(x.T)))
		return string(appendInstant(b, t)), true
	case isDurationType(x.T):
		d := x.durv()
		secs := d.Secs
		if secs == 0 {
			secs = 0 // -0.0 equals 0.0
		}
		b = append(b, 'p')
		b = binary.BigEndian.AppendUint64(b, uint64(d.Months))
		return string(binary.BigEndian.AppendUint64(b, math.Float64bits(secs))), true
	case x.T == XSqname || x.T == XSnotation:
		q := x.qnv()
		b = append(b, 'q')
		if x.T == XSnotation {
			b[0] = 'o'
		}
		return string(b) + q.Space + "\x00" + q.Local, true
	case x.T == XShexBinary:
		return "x" + string(x.binv()), true
	case x.T == XSbase64Binary:
		return "y" + string(x.binv()), true
	}
	return "", false
}

func appendInstant(b []byte, t time.Time) []byte {
	b = binary.BigEndian.AppendUint64(b, uint64(t.Unix()))
	return binary.BigEndian.AppendUint32(b, uint32(t.Nanosecond()))
}

// ComparableClass is a class of values CompareAtomic finds comparable with
// one another and with no value of another class; ok is false for a value it
// finds comparable with none (NaN).
func ComparableClass(x *Atomic) (class byte, ok bool) {
	switch {
	case x.IsNumeric():
		return 'n', !math.IsNaN(x.Float())
	case x.T == XSboolean:
		return 'b', true
	case isDateTimeType(x.T):
		return 'd', true
	case isDurationType(x.T):
		return 'p', true
	case x.T == XSqname:
		return 'q', true
	case x.T == XSnotation:
		return 'o', true
	case x.T == XShexBinary:
		return 'x', true
	case x.T == XSbase64Binary:
		return 'y', true
	case isComparableAsString(x):
		return 's', true
	}
	return 0, false
}

// CollatedIndex files values by strings that a collation compares: the
// strings are kept in the collation's order and searched there.
type CollatedIndex[T any] struct {
	coll func(a, b string) int
	keys []string
	vals []T
	seen map[string]T // the strings found or added before, as written
}

// NewCollatedIndex returns an empty index under coll.
func NewCollatedIndex[T any](coll func(a, b string) int) *CollatedIndex[T] {
	return &CollatedIndex[T]{coll: coll, seen: map[string]T{}}
}

// Find returns the value filed under a string the collation finds equal to s;
// at is where Add would put s.
func (x *CollatedIndex[T]) Find(s string) (v T, at int, ok bool) {
	if v, ok := x.seen[s]; ok {
		return v, 0, true
	}
	at = sort.Search(len(x.keys), func(i int) bool { return x.coll(x.keys[i], s) >= 0 })
	if at < len(x.keys) && x.coll(x.keys[at], s) == 0 {
		x.seen[s] = x.vals[at]
		return x.vals[at], at, true
	}
	return v, at, false
}

// Add files v under s at the place Find gave for s.
func (x *CollatedIndex[T]) Add(s string, at int, v T) {
	x.keys = slices.Insert(x.keys, at, s)
	x.vals = slices.Insert(x.vals, at, v)
	x.seen[s] = v
}

// GroupedAsString reports whether SameGroupingKey compares x as a string,
// under the collation if there is one.
func GroupedAsString(x *Atomic) bool { return !x.IsNumeric() && isComparableAsString(x) }

package xsd

import (
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// enumIndexMin is the number of enumeration values from which they are
// prepared: a code list has hundreds, a yes or no is compared as fast.
const enumIndexMin = 8

// enumIndex is an enumeration facet prepared for a type of one primitive.
// check gives the answer of the comparison with one value after the other
// in checkPatternEnumIn (TestEnumIndexMatchesScan).
type enumIndex struct {
	prim xpath.AtomType
	set  map[string]struct{} // the values as written
	// values files their casts, where values of prim are compared by value,
	// under a key that equal ones share; rest are those without a key.
	values map[string][]*xpath.Atomic
	rest   []*xpath.Atomic
}

// indexEnum prepares f's enumeration for prim, the primitive type of the
// type f belongs to, which is what checkPatternEnumIn is called with (or
// xs:string, for a list or a union).
func (f *facetSet) indexEnum(prim xpath.AtomType) {
	if len(f.enumeration) < enumIndexMin {
		return
	}
	x := &enumIndex{prim: prim, set: make(map[string]struct{}, len(f.enumeration))}
	for _, e := range f.enumeration {
		x.set[e] = struct{}{}
	}
	if comparesByValue(prim) {
		x.values = make(map[string][]*xpath.Atomic, len(x.set))
		for _, e := range f.enumeration {
			a, err := xpath.CastTo(xpath.NewString(e), prim)
			if err != nil {
				continue // equal to the same string only
			}
			if key, ok := x.key(a, e); ok {
				x.values[key] = append(x.values[key], a)
			} else {
				x.rest = append(x.rest, a)
			}
		}
	}
	f.enum = x
}

// indexEnums prepares the enumerations a value of st is compared with, before
// cacheSimpleTypes does: a restriction has many literals to be checked. st is complete.
func (st *SimpleType) indexEnums() {
	seen := map[*SimpleType]bool{}
	var walk func(t *SimpleType)
	walk = func(t *SimpleType) {
		for ; t != nil && !seen[t]; t = t.base {
			seen[t] = true
			if t.facets.enum == nil {
				if t.variety == vAtomic {
					t.facets.indexEnum(t.resolvePrim())
				} else {
					t.facets.indexEnum(xpath.XSstring)
				}
			}
			walk(t.item)
			for _, m := range t.members {
				walk(m)
			}
		}
	}
	walk(st)
}

// key is a's, written lex. A date or time with a timezone never equals one
// without (zoneDiffers).
func (x *enumIndex) key(a *xpath.Atomic, lex string) (string, bool) {
	_, key, ok := xpath.GroupingBucketClass(a, nil, x.prim == xpath.XSfloat)
	if isDateLike(x.prim) && lexicalHasTZ(lex) {
		key = "z" + key
	}
	return key, ok
}

func (x *enumIndex) check(f *facetSet, v string, at *xmltree.Node) error {
	names := at != nil && (x.prim == xpath.XSqname || x.prim == xpath.XSnotation)
	if _, ok := x.set[v]; ok && !names {
		// As valueEqual: every value it can compare is equal to itself, and
		// one it cannot (NaN) is taken as written.
		return nil
	}
	if x.values != nil {
		if a, err := xpath.CastTo(xpath.NewString(v), x.prim); err == nil {
			in, ok := x.key(a, v)
			if ok && x.has(a, x.values[in]) || x.has(a, x.rest) {
				return nil
			}
		}
	} else if names {
		// (See checkPatternEnumIn for the names.)
		name := resolveQName(at, v)
		for _, q := range f.enumQName {
			if !q.zero() && q == name {
				return nil
			}
		}
	}
	return errEnumeration(f, v)
}

func (x *enumIndex) has(a *xpath.Atomic, list []*xpath.Atomic) bool {
	for _, b := range list {
		if c, ok := xpath.CompareAtomic(a, b); ok && c == 0 {
			return true
		}
	}
	return false
}

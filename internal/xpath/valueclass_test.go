package xpath

import (
	"strings"
	"testing"
)

func valueClassAtoms(t *testing.T) []*Atomic {
	var out []*Atomic
	for _, src := range []string{
		"1, 1.0, 1e0, xs:float(1), xs:float(1.1), 1.1, 1.1e0, 0, -0e0, xs:float('-0'), xs:double('NaN'), xs:float('NaN'), xs:double('INF'), 9007199254740993, 9007199254740992, 9007199254740992e0, xs:byte(1)",
		"'a', 'A', 'b', '1', '', xs:untypedAtomic('a'), xs:anyURI('a'), xs:token('b'), 'ä', 'a ', 'résumé', 'resume', 'Resume', xs:untypedAtomic('1')",
		"true(), false(), xs:hexBinary('41'), xs:base64Binary('QQ=='), xs:hexBinary(''), xs:hexBinary('42'), xs:QName('xs:a'), xs:QName('fn:a'), xs:QName('a')",
		"xs:date('2020-01-01'), xs:date('2020-01-01Z'), xs:date('2020-01-01+01:00'), xs:dateTime('2020-01-01T00:00:00'), xs:dateTime('2020-01-01T01:00:00+01:00'), xs:dateTime('2020-01-01T00:00:00Z'), xs:dateTime('2020-01-01T00:00:00.5Z'), xs:time('00:00:00Z'), xs:time('01:00:00+01:00'), xs:gYear('2020'), xs:gYear('2020Z'), xs:gYearMonth('2020-01'), xs:gMonth('--01'), xs:gDay('---01'), xs:gMonthDay('--01-01'), xs:dateTimeStamp('2020-01-01T00:00:00Z')",
		"xs:duration('P1Y'), xs:duration('P12M'), xs:yearMonthDuration('P12M'), xs:dayTimeDuration('PT0S'), xs:duration('P0Y'), xs:yearMonthDuration('P0M'), xs:dayTimeDuration('P1D'), xs:duration('PT24H'), xs:dayTimeDuration('-PT0S'), xs:yearMonthDuration('P1M'), xs:dayTimeDuration('PT2629746S'), xs:dayTimeDuration('PT0.1S')",
	} {
		p, err := Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		v, err := p.Eval(&Context{NS: mapNS{"xs": nsXS, "fn": "http://www.w3.org/2005/xpath-functions"}})
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		for _, it := range Items(v) {
			switch x := it.(type) {
			case *Atomic:
				out = append(out, x)
			case string:
				out = append(out, NewString(x))
			case bool:
				out = append(out, NewBool(x))
			case float64:
				out = append(out, NewDouble(x))
			}
		}
	}
	return out
}

type mapNS map[string]string

func (m mapNS) ResolveNS(p string) (string, bool) { u, ok := m[p]; return u, ok }

// Two values dvEqual finds equal share their bucket key, two values
// CompareAtomic finds comparable their class and no others do.
func TestValueClasses(t *testing.T) {
	atoms := valueClassAtoms(t)
	if len(atoms) < 60 {
		t.Fatalf("%d values", len(atoms))
	}
	uca, err := ResolveCollator("http://www.w3.org/2013/collation/UCA?strength=primary")
	if err != nil {
		t.Fatal(err)
	}
	for _, coll := range []func(a, b string) int{nil, uca} {
		for _, a := range atoms {
			for _, b := range atoms {
				if dvEqual(a, b, coll) {
					ca, ka, oka := dvBucketClass(a, coll, true)
					cb, kb, okb := dvBucketClass(b, coll, true)
					if ca != cb || ka != kb || oka != okb {
						t.Errorf("%s %s and %s %s are equal, filed under %c %q and %c %q", a.T, a.Lexical(), b.T, b.Lexical(), ca, ka, cb, kb)
					}
				}
				_, want := CompareAtomic(a, b)
				ca, oka := ComparableClass(a)
				cb, okb := ComparableClass(b)
				if got := oka && okb && ca == cb; got != want {
					t.Errorf("%s %s and %s %s: comparable %v, want %v", a.T, a.Lexical(), b.T, b.Lexical(), got, want)
				}
			}
		}
	}
}

// The index under a collation finds what a scan with the collation finds.
func TestCollatedIndexMatchesScan(t *testing.T) {
	var words []string
	for _, a := range []string{"", "a", "A", "ä", "Ä", "b", "e", "é", "ß", "ss", "-", " ", "1", "2", "10", "ﬁ", "z", "\u0301", "\u200b"} {
		for _, b := range []string{"", "a", "Á", "b", "-", "1", "0", "\u0301"} {
			words = append(words, a+b, b+"c"+a)
		}
	}
	for _, q := range []string{"", "strength=primary", "strength=secondary", "strength=identical", "numeric=yes", "caseFirst=upper", "caseLevel=yes;strength=primary", "alternate=shifted", "backwards=yes;strength=secondary", "lang=sv", "lang=de;strength=primary;numeric=yes"} {
		coll, err := ResolveCollator("http://www.w3.org/2013/collation/UCA?" + q)
		if err != nil {
			t.Fatal(err)
		}
		x := NewCollatedIndex[string](coll)
		var kept []string
		for _, w := range words {
			want, has := "", false
			for _, k := range kept {
				if coll(k, w) == 0 {
					want, has = k, true
					break
				}
			}
			got, at, ok := x.Find(w)
			if ok != has || got != want {
				t.Fatalf("%q: %q filed with %q (%v), scanned %q (%v)", q, w, got, ok, want, has)
			}
			if !ok {
				kept = append(kept, w)
				x.Add(w, at, w)
			}
		}
	}
	if !strings.Contains(strings.Join(words, "|"), "ßa") {
		t.Fatal("words")
	}
}

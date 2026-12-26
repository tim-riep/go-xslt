package xsd

import (
	"fmt"
	"testing"
)

// algebraWildcards are the namespace constraints there are over the absent
// namespace, t and u.
func algebraWildcards() []*wildcard {
	sets := [][]string{nil}
	for _, ns := range []string{"", "t", "u"} {
		for _, s := range sets[:len(sets):len(sets)] {
			sets = append(sets, append(append([]string{}, s...), ns))
		}
	}
	var out []*wildcard
	for _, s := range sets {
		out = append(out, &wildcard{nsMode: "list", namespaces: s}, &wildcard{nsMode: "any", notNS: s})
	}
	for _, tns := range []string{"", "t", "u"} {
		out = append(out, &wildcard{nsMode: "other", targetNS: tns})
	}
	return out
}

func showWildcard(w *wildcard) string {
	return fmt.Sprintf("%s%q not %q tns %q names %v", w.nsMode, w.namespaces, w.notNS, w.targetNS, w.notNames)
}

// TestWildcardAlgebraMatchesNames checks what is said about two wildcards
// (Wildcard Subset §3.10.6.2, Attribute Wildcard Intersection §3.10.6.4, and
// the overlap of Unique Particle Attribution) against the names they admit.
func TestWildcardAlgebraMatchesNames(t *testing.T) {
	names := []xname{{"", "x"}, {"t", "x"}, {"u", "x"}, {"elsewhere", "x"}}
	ws := algebraWildcards()
	v10, v11 := &Schema{version: Version10}, &Schema{version: Version11}
	for _, a := range ws {
		for _, b := range ws {
			subset, overlap := true, false
			both := intersectWildcards(a, b)
			for _, n := range names {
				in, inB := wildcardMatches(a, n), wildcardMatches(b, n)
				subset = subset && (!in || inB)
				overlap = overlap || in && inB
				if got := wildcardMatches(both, n); got != (in && inB) {
					t.Errorf("%s and %s: %v admitted: %v", showWildcard(a), showWildcard(b), n, got)
				}
			}
			if got := v11.nsSubset(a, b); got != subset {
				t.Errorf("%s within %s: %v", showWildcard(a), showWildcard(b), got)
			}
			// 1.0, clause 2: of two negations only the same is a subset.
			if a.nsMode == "other" && b.nsMode == "other" {
				subset = a.targetNS == b.targetNS
			}
			if got := v10.nsSubset(a, b); got != subset {
				t.Errorf("1.0: %s within %s: %v", showWildcard(a), showWildcard(b), got)
			}
			union := &wildcard{parts: []*wildcard{a, b}}
			for _, c := range ws {
				within, around := true, true
				for _, n := range names {
					inU, inC := wildcardMatches(union, n), wildcardMatches(c, n)
					within, around = within && (!inU || inC), around && (!inC || inU)
				}
				if v11.nsSubset(union, c) != within || v11.nsSubset(c, union) != around {
					t.Errorf("%s or %s compared with %s", showWildcard(a), showWildcard(b), showWildcard(c))
				}
			}
			if got := wildcardsOverlap(a, b); got != overlap {
				t.Errorf("%s and %s overlap: %v", showWildcard(a), showWildcard(b), got)
			}
		}
	}
}

// TestAttributeWildcardRules has the wildcards of schemas in it: which one a
// type ends up with (1.0 §3.4.2, 1.1 §3.4.2.5 and §3.6.2.2).
func TestAttributeWildcardRules(t *testing.T) {
	group := func(name, wc string) string { return `<attributeGroup name="` + name + `">` + wc + `</attributeGroup>` }
	ref := func(names ...string) (s string) {
		for _, n := range names {
			s += `<attributeGroup ref="` + n + `"/>`
		}
		return s
	}
	lax, skip, strict := `<anyAttribute processContents="lax"/>`, `<anyAttribute processContents="skip"/>`, `<anyAttribute/>`
	known := `<attribute name="n" type="xs:int"/>`
	base := ruleCT("B", `<anyAttribute namespace="urn:x" processContents="lax"/>`) +
		ruleCT("E", ruleExt("t:B", `<anyAttribute namespace="urn:y" processContents="lax"/>`))
	restr := func(ns string) string {
		return base + ruleCT("D", ruleRestr("t:E", `<anyAttribute namespace="`+ns+`" processContents="lax"/>`))
	}
	runSchemaRules(t, []schemaRule{
		{"process-local", verBoth, known + group("g", skip) + ruleRoot(ref("t:g")+lax), "",
			[]string{`+<t:r u:q="1" t:n="1"/>`, `-<t:r t:n="x"/>`}},
		{"process-local-skip", verBoth, known + group("g", strict) + ruleRoot(ref("t:g")+skip), "",
			[]string{`+<t:r u:q="1" t:n="x"/>`}},
		{"process-first-group", verBoth, known + group("g", lax) + group("h", strict) + ruleRoot(ref("t:g", "t:h")), "",
			[]string{`+<t:r u:q="1" t:n="1"/>`, `-<t:r t:n="x"/>`}},
		{"process-first-group-strict", verBoth, known + group("g", strict) + group("h", lax) + ruleRoot(ref("t:g", "t:h")), "",
			[]string{`-<t:r u:q="1"/>`, `+<t:r t:n="1"/>`}},
		{"union-restricted", verBoth, restr("urn:x urn:y"), "", nil},
		{"union-restricted-part", verBoth, restr("urn:y"), "", nil},
		{"union-exceeded", verBoth, restr("urn:x urn:z"), "!", nil},
		{"union-exceeded-any", verBoth, restr("##any"), "!", nil},
	})
	defined := `<attribute name="n"/>`
	wc := func(ns, not string) string {
		return `<anyAttribute namespace="` + ns + `" notQName="` + not + `" processContents="skip"/>`
	}
	chain := func(b, e, f string) string {
		return defined + ruleCT("B", b) + ruleCT("E", ruleExt("t:B", e)) + ruleCT("F", ruleExt("t:E", f)) + `<element name="r" type="t:F"/>`
	}
	runSchemaRules(t, []schemaRule{
		{"defined-in-all-parts", ver11, chain(wc("##any", "##defined"), wc("##any", "##defined"), wc("##any", "##defined")), "",
			[]string{`+<t:r t:other="1"/>`, `-<t:r t:n="1"/>`}},
		{"defined-in-two-parts", ver11, chain(wc("##any", "##defined"), wc("##any", "##defined"), wc("urn:x", "")), "",
			[]string{`+<t:r t:other="1"/>`, `+<t:r t:n="1"/>`}},
		{"union-name-excluded", ver11, defined + ruleCT("B", wc("##any", "t:n")) + ruleCT("E", ruleExt("t:B", wc("##any", "t:n"))) +
			ruleCT("D", ruleRestr("t:E", `<anyAttribute processContents="skip"/>`)), "!", nil},
		{"union-name-taken-by-one", ver11, defined + ruleCT("B", wc("##any", "t:n")) + ruleCT("E", ruleExt("t:B", wc("##any", "t:m"))) +
			ruleCT("D", ruleRestr("t:E", `<anyAttribute processContents="skip"/>`)), "", nil},
	})
	// Groups of two schemas, each with ##other.
	other := `<anyAttribute namespace="##other" processContents="skip"/>`
	for _, tc := range []struct {
		name, file, ref string
		ver             int
		want            string
		docs            []string
	}{
		{"other-other", "u:u.xsd", "u:g", ver10, "src-ct.4", nil},
		{"other-other", "u:u.xsd", "u:g", ver11, "",
			[]string{`+<t:r xmlns:z="urn:z" z:a="1"/>`, `-<t:r u:a="1"/>`, `-<t:r t:a="1"/>`, `-<t:r a="1"/>`}},
	} {
		dir, main := ruleFiles(t, []string{"a.xsd", `<import namespace="u" schemaLocation="u.xsd"/>` + ruleRoot(ref(tc.ref)+other),
			tc.file, group("g", other)})
		runSchemaRule(t, schemaRule{tc.name, tc.ver, "", tc.want, tc.docs}, main, dir)
	}
}

// TestWildcardUnionCoverMatchesNames does the same for one wildcard within
// several (coveredByWildcardUnion), names excluded by notQName included.
func TestWildcardUnionCoverMatchesNames(t *testing.T) {
	ws := algebraWildcards()
	for _, w := range ws[:len(ws):len(ws)] {
		v := *w
		v.notNames = []xname{{"t", "x"}, {"", "y"}}
		ws = append(ws, &v)
	}
	names := []xname{}
	for _, ns := range []string{"", "t", "u", "elsewhere"} {
		for _, l := range []string{"x", "y", "z"} {
			names = append(names, xname{ns, l})
		}
	}
	covered := 0
	for _, r := range ws {
		for _, a := range ws {
			for _, b := range ws {
				want := true
				for _, n := range names {
					want = want && (!wildcardMatches(r, n) || wildcardMatches(a, n) || wildcardMatches(b, n))
				}
				got := coveredByWildcardUnion(&particle{term: r}, []*particle{{term: a}, {term: ruleElement}, {term: b}})
				if got != want {
					t.Fatalf("%s within %s or %s: %v", showWildcard(r), showWildcard(a), showWildcard(b), got)
				}
				if got {
					covered++
				}
			}
		}
		if coveredByWildcardUnion(&particle{term: r}, []*particle{{term: r}}) {
			t.Error("one wildcard is no union")
		}
	}
	if covered == 0 || coveredByWildcardUnion(&particle{term: ruleElement}, nil) {
		t.Error("nothing covered, or an element")
	}
}

var ruleElement = &ElementDecl{name: xname{"", "x"}}

package xsd

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// A content model may declare one name in several particles: a child is
// validated against the declaration of the particle it matched (1.0 §3.9.4
// clause 2.3, 1.1 §3.9.4.2), not against the last one of its name.
func TestChildGovernedByItsParticle(t *testing.T) {
	const (
		el   = `<xs:element name="a" type="xs:string"`
		nilA = `<a xsi:nil="true"/>`
		lt   = `<xs:element name="L" type="xs:string"/><xs:element name="R" type="xs:string"/>`
		big  = ` minOccurs="0" maxOccurs="200"/>`
	)
	seq := func(s ...string) string { return `<xs:sequence>` + strings.Join(s, "") + `</xs:sequence>` }
	b := `<xs:element name="b" minOccurs="0"/>`
	nilFirst := seq(el+` nillable="true"/>`, b, `<xs:element name="c"/>`, el+`/>`)
	// Counters a greedy run splits wrongly, so that the automaton decides.
	group := func(first, last string) string {
		return seq(`<xs:sequence minOccurs="2" maxOccurs="3"><xs:element name="e" maxOccurs="2"/></xs:sequence>`, first, `<xs:element name="c"/>`, last)
	}
	for _, c := range []struct {
		name, model, body string
		ok10, ok11        bool
	}{
		{"nillable-first", nilFirst, nilA + `<c/><a/>`, true, true},
		{"nil-on-last", nilFirst, `<a/><c/>` + nilA, false, false},
		{"nillable-last", seq(el+`/>`, `<xs:element name="c"/>`, el+` nillable="true"/>`), `<a/><c/>` + nilA, true, true},
		{"nil-on-first", seq(el+`/>`, `<xs:element name="c"/>`, el+` nillable="true"/>`), nilA + `<c/><a/>`, false, false},
		{"choice", `<xs:choice>` + seq(lt[:strings.Index(lt, "/>")+2], el+` nillable="true"/>`) + seq(`<xs:element name="R" type="xs:string"/>`, el+`/>`) + `</xs:choice>`, `<L/>` + nilA, true, true},
		{"choice-other", `<xs:choice>` + seq(lt[:strings.Index(lt, "/>")+2], el+` nillable="true"/>`) + seq(`<xs:element name="R" type="xs:string"/>`, el+`/>`) + `</xs:choice>`, `<R/>` + nilA, false, false},
		{"fixed-first", seq(el+` fixed="1"/>`, `<xs:element name="c"/>`, el+` fixed="2"/>`), `<a>1</a><c/><a>2</a>`, true, true},
		{"fixed-swapped", seq(el+` fixed="1"/>`, `<xs:element name="c"/>`, el+` fixed="2"/>`), `<a>2</a><c/><a>1</a>`, false, false},
		{"fixed-then-free", seq(el+` fixed="1"/>`, `<xs:element name="c"/>`, el+`/>`), `<a>1</a><c/><a>x</a>`, true, true},
		{"fixed-then-free-bad", seq(el+` fixed="1"/>`, `<xs:element name="c"/>`, el+`/>`), `<a>x</a><c/><a>x</a>`, false, false},
		{"automaton", group(el+` nillable="true"/>`, el+`/>`), `<e/><e/>` + nilA + `<c/><a/>`, true, true},
		{"automaton-bad", group(el+` nillable="true"/>`, el+`/>`), `<e/><e/><a/><c/>` + nilA, false, false},
		{"large-bounds", seq(`<xs:sequence minOccurs="2" maxOccurs="300"><xs:element name="e" maxOccurs="2"/></xs:sequence>`, el+` nillable="true"`+big, `<xs:element name="c"/>`, el+`/>`), `<e/><e/>` + nilA + nilA + `<c/><a/>`, true, true},
		{"prohibited", seq(el+` nillable="true"/>`, `<xs:element name="c"/>`, el+` minOccurs="0" maxOccurs="0"/>`), nilA + `<c/>`, true, true},
		{"prohibited-all", `<xs:all>` + el + ` nillable="true"/>` + el + ` maxOccurs="0" minOccurs="0"/></xs:all>`, nilA, true, true},
		{"same", seq(el+` nillable="true"/>`, `<xs:element name="c"/>`, el+` nillable="true"/>`), nilA + `<c/>` + nilA, true, true},
	} {
		sch := `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="r"><xs:complexType>` + c.model + `</xs:complexType></xs:element></xs:schema>`
		doc := `<r xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">` + c.body + `</r>`
		for v, want := range map[Version]bool{Version10: c.ok10, Version11: c.ok11} {
			s, err := Compile([]string{sch}, "", v)
			if err != nil {
				t.Errorf("%s %v: compile: %v", c.name, v, err)
				continue
			}
			if err := validErr(s, doc); (err == nil) != want {
				t.Errorf("%s %v: got %v, want valid=%v", c.name, v, err, want)
			}
		}
	}
}

// Under 1.1 an element particle may compete with a wildcard and open content
// may stand between the children; both leave the match to the automaton.
func TestChildGovernedByItsParticle11(t *testing.T) {
	const nilA = `<a xsi:nil="true"/>`
	const a, an = `<xs:element name="a" type="xs:string"/>`, `<xs:element name="a" type="xs:string" nillable="true"/>`
	const c = `<xs:element name="c"/>`
	const open = `<xs:openContent mode="interleave"><xs:any namespace="##any" processContents="lax"/></xs:openContent>`
	const wild = `<xs:any minOccurs="0" processContents="lax"/>`
	for _, tc := range []struct {
		name, model, body string
		ok                bool
	}{
		{"wildcard", `<xs:sequence>` + an + wild + c + a + `</xs:sequence>`, nilA + `<c/><a/>`, true},
		{"wildcard-bad", `<xs:sequence>` + an + wild + c + a + `</xs:sequence>`, `<a/><c/>` + nilA, false},
		{"open", open + `<xs:sequence>` + an + c + a + `</xs:sequence>`, `<x/>` + nilA + `<x/><c/><a/>`, true},
		{"open-bad", open + `<xs:sequence>` + an + c + a + `</xs:sequence>`, `<x/><a/><x/><c/>` + nilA, false},
	} {
		s, err := Compile([]string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="r"><xs:complexType>` + tc.model + `</xs:complexType></xs:element></xs:schema>`}, "", Version11)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if err := validErr(s, `<r xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">`+tc.body+`</r>`); (err == nil) != tc.ok {
			t.Errorf("%s: got %v, want valid=%v", tc.name, err, tc.ok)
		}
	}
}

// A member of a substitution group is governed by its own declaration, also
// where a local element beside the head has the same name.
func TestSubstitutionMemberBesideLocalOfItsName(t *testing.T) {
	const sch = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="u" xmlns="u" elementFormDefault="qualified">
	<xs:element name="h" type="xs:string"/><xs:element name="m" type="xs:string" substitutionGroup="h" nillable="true"/>
	<xs:element name="r"><xs:complexType><xs:sequence><xs:element ref="h"/><xs:element name="c"/><xs:element name="m" type="xs:string"/></xs:sequence></xs:complexType></xs:element></xs:schema>`
	for _, v := range []Version{Version10, Version11} {
		s, err := Compile([]string{sch}, "", v)
		if err != nil {
			t.Fatal(err)
		}
		const open = `<r xmlns="u" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">`
		if err := validErr(s, open+`<m xsi:nil="true"/><c/><m/></r>`); err != nil {
			t.Errorf("%v: member: %v", v, err)
		}
		if err := validErr(s, open+`<m/><c/><m xsi:nil="true"/></r>`); err == nil {
			t.Errorf("%v: the local element is not nillable", v)
		}
	}
}

// The automaton and the counting matcher must attribute alike: every
// sequence of up to six children over some models with two declarations of a
// name, wherever the counting matcher finds a parse.
func TestAttributionMatchesCounting(t *testing.T) {
	for _, m := range []string{
		`<xs:sequence><xs:element name="a" type="xs:string" nillable="true" minOccurs="0" maxOccurs="2"/><xs:element name="b"/><xs:element name="a" type="xs:string" maxOccurs="unbounded"/></xs:sequence>`,
		`<xs:choice maxOccurs="3"><xs:sequence><xs:element name="b"/><xs:element name="a" type="xs:string"/></xs:sequence><xs:sequence><xs:element name="c"/><xs:element name="a" type="xs:string" default="x" minOccurs="0"/></xs:sequence></xs:choice>`,
		`<xs:sequence><xs:choice minOccurs="0" maxOccurs="unbounded"><xs:element name="a" type="xs:string"/><xs:element name="b"/></xs:choice><xs:element name="c"/><xs:element name="a" type="xs:string" fixed="1" minOccurs="0"/></xs:sequence>`,
	} {
		s, err := Compile([]string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="r"><xs:complexType>` + m + `</xs:complexType></xs:element></xs:schema>`}, "", Version10)
		if err != nil {
			t.Fatal(err)
		}
		cm := s.childModelOf(s.elements[xname{"", "r"}].typ.(*ComplexType))
		if !cm.split[xname{"", "a"}] {
			t.Fatalf("not split: %s", m)
		}
		seen := 0
		var try func(names string)
		try = func(names string) {
			kids := make([]*xmltree.Node, len(names))
			for i := range kids {
				kids[i] = &xmltree.Node{Kind: xmltree.KindElement, NameRef: &xmltree.Name{Local: names[i : i+1]}}
			}
			r := &bigRun{s: s, kids: kids, decls: make([]*ElementDecl, len(kids))}
			if pos, ok := r.particle(cm.p, 0); ok && pos == len(kids) {
				got := make([]*ElementDecl, len(kids))
				s.attributeDecls(cm, kids, got)
				for i := range kids {
					if names[i] == 'a' {
						seen++
						if got[i] != r.decls[i] {
							t.Errorf("%s, child %d: automaton and counting matcher differ", names, i)
						}
					}
				}
			}
			if len(names) < 6 {
				for _, n := range []string{"a", "b", "c"} {
					try(names + n)
				}
			}
		}
		try("")
		if seen == 0 {
			t.Errorf("no case reached: %s", m)
		}
	}
}

func validErr(s *Schema, doc string) error {
	res, err := s.Validate(doc)
	if err == nil && !res.Valid {
		err = fmt.Errorf("invalid: %v", res)
	}
	return err
}

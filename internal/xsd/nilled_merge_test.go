package xsd

import "testing"

// Particles of one name that differ in {nillable} or in their default, as
// fields of identity constraints, and nilled elements beside value constraints:
// the declaration at the child's place decides (XSD 1.0 §3.9.4, 1.1 §3.8.6.4).
func TestIdentityFieldGovernedByItsParticle(t *testing.T) {
	const (
		plain = `<xs:element name="i" type="xs:string"/>`
		nill  = `<xs:element name="i" type="xs:string" nillable="true"/>`
		defN  = `<xs:element name="i" type="xs:string" nillable="true" default="x"/>`
		b     = `<xs:element name="b"/>`
		uni   = `<xs:unique name="u"><xs:selector xpath="i"/><xs:field xpath="."/></xs:unique>`
		ref   = `<xs:key name="k"><xs:selector xpath="b"/><xs:field xpath="@a"/></xs:key><xs:keyref name="f" refer="k"><xs:selector xpath="i"/><xs:field xpath="."/></xs:keyref>`
		bA    = `<xs:element name="b"><xs:complexType><xs:attribute name="a" type="xs:string"/></xs:complexType></xs:element>`
		isNil = ` xsi:nil="true"`
	)
	cases := []struct {
		name, content, ic, body string
		ok10, ok11              bool
	}{
		{"unique-nilled-in-the-middle", nill + b + nill + b + plain, uni, `<i` + isNil + `/><b/><i` + isNil + `/><b/><i/>`, true, true},
		{"unique-nilled-at-plain", nill + b + plain, uni, `<i/><b/><i` + isNil + `/>`, false, false},
		{"unique-default-second", plain + b + defN, uni, `<i>x</i><b/><i/>`, false, false},
		{"unique-default-second-nilled", plain + b + defN, uni, `<i>x</i><b/><i` + isNil + `/>`, true, true},
		{"unique-no-default-first", plain + b + defN, uni, `<i/><b/><i>x</i>`, true, true},
		{"keyref-default", plain + bA + defN, ref, `<i>x</i><b a="x"/><i/>`, true, true},
		{"keyref-nilled", plain + bA + defN, ref, `<i>x</i><b a="x"/><i` + isNil + `/>`, false, true},
	}
	for _, tc := range cases {
		for _, v := range []Version{Version10, Version11} {
			schema := `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="r"><xs:complexType><xs:sequence>` +
				tc.content + `</xs:sequence></xs:complexType>` + tc.ic + `</xs:element></xs:schema>`
			want := tc.ok10
			if v == Version11 {
				want = tc.ok11
			}
			inst := `<r xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">` + tc.body + `</r>`
			if got := instanceVerdict(t, schema, inst, v); got != want {
				t.Errorf("%s, XSD %s: valid=%v, want %v", tc.name, v, got, want)
			}
		}
	}
}

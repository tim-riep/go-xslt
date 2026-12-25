package xsd

import "testing"

// A field that selects an element without content takes the default or fixed
// value of the element's declaration into the key-sequence: XSD 1.1 Part 1
// §3.11.4 is defined by the [schema actual value], 1.0 by the [schema
// normalized value], both with the note that "default or fixed value
// constraints may play a part in key sequences". For keyref as well.
func TestIdentityConstraintElementDefaults(t *testing.T) {
	const (
		self = `<xs:selector xpath="i"/><xs:field xpath="."/>`
		uni  = `<xs:unique name="u">` + self + `</xs:unique>`
		key  = `<xs:key name="k">` + self + `</xs:key>`
		ref  = `<xs:keyref name="f" refer="k"><xs:selector xpath="j"/><xs:field xpath="."/></xs:keyref>`
	)
	// r's content is model; ic is inserted into r's declaration.
	r := func(model, ic, globals string) string {
		return `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:p="urn:p">
		  <xs:element name="r"><xs:complexType>` + model + `</xs:complexType>` + ic + `</xs:element>` + globals + `
		</xs:schema>`
	}
	seq := func(items string) string { return `<xs:sequence>` + items + `</xs:sequence>` }
	i := func(attrs string) string { return seq(`<xs:element name="i" maxOccurs="9" ` + attrs + `/>`) }
	str := i(`type="xs:string" default="x"`)
	ij := seq(`<xs:element name="i" type="xs:string" default="x" maxOccurs="9"/><xs:element name="j" type="xs:string" default="x" minOccurs="0" maxOccurs="9"/>`)
	ijy := seq(`<xs:element name="i" type="xs:string" maxOccurs="9"/><xs:element name="j" type="xs:string" fixed="y" minOccurs="0" maxOccurs="9"/>`)
	// Two particles of one name (and type) with different defaults.
	twice := seq(`<xs:element name="i" type="xs:string" default="x"/><xs:element name="b"/><xs:element name="i" type="xs:string" default="y" maxOccurs="9"/>`)
	const (
		xsi   = ` xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"`
		small = `<xs:simpleType name="small"><xs:restriction base="xs:decimal"><xs:maxInclusive value="9"/></xs:restriction></xs:simpleType>`
		sc    = `<xs:complexType name="sc"><xs:simpleContent><xs:extension base="xs:string"><xs:attribute name="a"/></xs:extension></xs:simpleContent></xs:complexType>`
		head  = `<xs:element name="h" type="xs:string"/><xs:element name="m" type="xs:string" substitutionGroup="h" default="x"/>`
	)
	cases := []struct {
		name, schema, inst string
		valid              bool
	}{
		{"default-dup", r(str, uni, ""), `<r><i/><i>x</i></r>`, false},
		{"default-dup-both-empty", r(str, uni, ""), `<r><i/><i></i></r>`, false},
		{"default-distinct", r(str, uni, ""), `<r><i/><i>y</i></r>`, true},
		{"no-default", r(i(`type="xs:string"`), uni, ""), `<r><i/><i>x</i></r>`, true},
		{"no-default-dup", r(i(`type="xs:string"`), uni, ""), `<r><i/><i/></r>`, false},
		{"comment-is-no-content", r(str, uni, ""), `<r><i><!--c--></i><i>x</i></r>`, false},
		{"white-space-is-content", r(str, uni, ""), `<r><i> </i><i>x</i></r>`, true},
		{"fixed-dup", r(i(`type="xs:string" fixed="x"`), uni, ""), `<r><i/><i>x</i></r>`, false},
		{"fixed-once", r(i(`type="xs:string" fixed="x"`), uni, ""), `<r><i/></r>`, true},
		{"key-dup", r(str, key, ""), `<r><i/><i>x</i></r>`, false},
		{"key-distinct", r(str, key, ""), `<r><i/><i>y</i></r>`, true},
		// The value space and the white space of the governing type.
		{"decimal-dup", r(i(`type="xs:decimal" default="1.0"`), uni, ""), `<r><i/><i>01</i></r>`, false},
		{"decimal-distinct", r(i(`type="xs:decimal" default="1.0"`), uni, ""), `<r><i/><i>10</i></r>`, true},
		{"token-dup", r(i(`type="xs:token" default=" x  y "`), uni, ""), `<r><i/><i>x y</i></r>`, false},
		{"list-dup", r(i(`type="xs:NMTOKENS" default="a  b"`), uni, ""), `<r><i/><i>a b</i></r>`, false},
		{"list-distinct", r(i(`type="xs:NMTOKENS" default="a  b"`), uni, ""), `<r><i/><i>ab</i></r>`, true},
		{"xsi-type-dup", r(i(`type="xs:decimal" default="1.0"`), uni, small), `<r` + xsi + `><i xsi:type="small"/><i>1</i></r>`, false},
		{"xsi-type-distinct", r(i(`type="xs:decimal" default="1.0"`), uni, small), `<r` + xsi + `><i xsi:type="small"/><i>2</i></r>`, true},
		// A QName default is read with the schema's prefixes.
		{"qname-dup", r(i(`type="xs:QName" default="p:n"`), uni, ""), `<r xmlns:p="urn:other"><i/><i xmlns:q="urn:p">q:n</i></r>`, false},
		{"qname-distinct", r(i(`type="xs:QName" default="p:n"`), uni, ""), `<r xmlns:p="urn:other"><i/><i>p:n</i></r>`, true},
		// Complex type with simple content; a nilled element has no value.
		{"simple-content-dup", r(i(`type="sc" default="x"`), uni, sc), `<r><i a="1"/><i a="2">x</i></r>`, false},
		{"simple-content-distinct", r(i(`type="sc" default="x"`), uni, sc), `<r><i a="1"/><i a="2">y</i></r>`, true},
		{"nilled", r(i(`type="xs:string" default="x" nillable="true"`), uni, ""), `<r` + xsi + `><i xsi:nil="true"/><i>x</i></r>`, true},
		{"nillable-not-nilled", r(i(`type="xs:string" default="x" nillable="true"`), uni, ""), `<r` + xsi + `><i xsi:nil="false"/><i>x</i></r>`, false},
		// The declaration: a child of the target, a substitution-group member,
		// one of several particles of the same name.
		{"child-field-dup", r(seq(`<xs:element name="t" maxOccurs="9"><xs:complexType>`+str+`</xs:complexType></xs:element>`), `<xs:unique name="u"><xs:selector xpath="t"/><xs:field xpath="i"/></xs:unique>`, ""), `<r><t><i/></t><t><i>x</i></t></r>`, false},
		{"child-field-absent", r(seq(`<xs:element name="t" maxOccurs="9"><xs:complexType>`+seq(`<xs:element name="i" type="xs:string" default="x" minOccurs="0"/>`)+`</xs:complexType></xs:element>`), `<xs:unique name="u"><xs:selector xpath="t"/><xs:field xpath="i"/></xs:unique>`, ""), `<r><t/><t/><t><i/></t></r>`, true},
		{"member-dup", r(seq(`<xs:element ref="h" maxOccurs="9"/>`), `<xs:unique name="u"><xs:selector xpath="*"/><xs:field xpath="."/></xs:unique>`, head), `<r><h>x</h><m/></r>`, false},
		{"member-distinct", r(seq(`<xs:element ref="h" maxOccurs="9"/>`), `<xs:unique name="u"><xs:selector xpath="*"/><xs:field xpath="."/></xs:unique>`, head), `<r><h/><m/></r>`, true},
		{"same-name-distinct", r(twice, uni, ""), `<r><i/><b/><i/></r>`, true},
		{"same-name-first", r(twice, uni, ""), `<r><i/><b/><i>x</i></r>`, false},
		{"same-name-first-distinct", r(twice, uni, ""), `<r><i/><b/><i>y</i></r>`, true},
		{"same-name-second", r(twice, uni, ""), `<r><i>y</i><b/><i/></r>`, false},
		// keyref: the default counts on both sides.
		{"keyref-both-default", r(ij, key+ref, ""), `<r><i/><j/></r>`, true},
		{"keyref-key-default", r(ij, key+ref, ""), `<r><i/><j>x</j></r>`, true},
		{"keyref-ref-default", r(ij, key+ref, ""), `<r><i>x</i><j/></r>`, true},
		{"keyref-ref-default-dangling", r(ij, key+ref, ""), `<r><i>z</i><j/></r>`, false},
		{"keyref-key-default-dangling", r(ij, key+ref, ""), `<r><i/><j>z</j></r>`, false},
		{"keyref-fixed", r(ijy, key+ref, ""), `<r><i>y</i><j/></r>`, true},
		{"keyref-fixed-not-empty-text", r(ijy, key+ref, ""), `<r><i/><j/></r>`, false},
	}
	for _, tc := range cases {
		for _, v := range []Version{Version10, Version11} {
			t.Run(tc.name+"/"+v.String(), func(t *testing.T) {
				if got := instanceVerdict(t, tc.schema, tc.inst, v); got != tc.valid {
					t.Fatalf("valid=%v, want %v", got, tc.valid)
				}
			})
		}
	}
}

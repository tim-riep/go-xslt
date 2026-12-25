package xsd

import "testing"

// What else survives xsi:nil="true", in 1.0 and 1.1 alike: cvc-type clause 2
// (the type must not be abstract) and cvc-elt clause 6 (the element's own
// identity constraints). A nilled FIELD has no value: a key fails and a unique
// leaves the node out; so does a keyref in 1.1, while in 1.0 the node stays in
// the qualified node set and no key equals it (§3.11.4, see tupleNilled).
const nilledElementSchema = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">
  <xs:complexType name="Abs" abstract="true"><xs:sequence><xs:element name="c"/></xs:sequence></xs:complexType>
  <xs:complexType name="Conc"><xs:complexContent><xs:extension base="Abs"/></xs:complexContent></xs:complexType>
  <xs:element name="abs" type="Abs" nillable="true"/>

  <xs:complexType name="K"><xs:simpleContent><xs:extension base="xs:int">
    <xs:attribute name="k" type="xs:int"/><xs:attribute name="r" type="xs:int"/>
  </xs:extension></xs:simpleContent></xs:complexType>
  <xs:element name="key" type="K" nillable="true">
    <xs:key name="k1"><xs:selector xpath="."/><xs:field xpath="@k"/></xs:key></xs:element>
  <xs:element name="unique" type="K" nillable="true">
    <xs:unique name="u1"><xs:selector xpath="."/><xs:field xpath="@k"/></xs:unique></xs:element>
  <xs:element name="ref" type="K" nillable="true">
    <xs:key name="k2"><xs:selector xpath="."/><xs:field xpath="@k"/></xs:key>
    <xs:keyref name="r2" refer="k2"><xs:selector xpath="."/><xs:field xpath="@r"/></xs:keyref></xs:element>
  <xs:element name="selfkey" type="K" nillable="true">
    <xs:key name="k3"><xs:selector xpath="."/><xs:field xpath="."/></xs:key></xs:element>
  <xs:element name="selfref" type="K" nillable="true">
    <xs:key name="k4"><xs:selector xpath="."/><xs:field xpath="@k"/></xs:key>
    <xs:keyref name="r4" refer="k4"><xs:selector xpath="."/><xs:field xpath="."/></xs:keyref></xs:element>

  <xs:element name="list"><xs:complexType><xs:sequence>
      <xs:element name="s" type="xs:string" nillable="true" maxOccurs="unbounded"/></xs:sequence></xs:complexType>
    <xs:unique name="u5"><xs:selector xpath="s"/><xs:field xpath="."/></xs:unique></xs:element>
</xs:schema>`

func TestNilledElementTypeAndIdentity(t *testing.T) {
	const xsi = ` xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"`
	const nilled = xsi + ` xsi:nil="true"`
	cases := []struct {
		name, doc string
		valid     bool
	}{
		{"abstract", `<abs` + nilled + `/>`, false},
		{"abstract-concrete-xsi-type", `<abs` + nilled + ` xsi:type="Conc"/>`, true},

		{"key-missing-field", `<key` + nilled + `/>`, false},
		{"key-present-field", `<key` + nilled + ` k="1"/>`, true},
		{"unique-missing-field", `<unique` + nilled + `/>`, true},
		{"keyref-matched", `<ref` + nilled + ` k="1" r="01"/>`, true},
		{"keyref-unmatched", `<ref` + nilled + ` k="1" r="2"/>`, false},
		{"keyref-absent", `<ref` + nilled + ` k="1"/>`, true},

		{"nilled-key-field", `<selfkey` + nilled + `/>`, false},
		{"nilled-keyref-field", `<selfref` + nilled + ` k="1"/>`, true},
		{"valued-keyref-field", `<selfref k="1">2</selfref>`, false},
		{"two-nilled-unique-fields", `<list` + xsi + `><s xsi:nil="true"/><s xsi:nil="1"/></list>`, true},
		{"nilled-and-empty-unique-fields", `<list` + xsi + `><s xsi:nil="true"/><s/></list>`, true},
		{"two-empty-unique-fields", `<list` + xsi + `><s xsi:nil="false"/><s/></list>`, false},
	}
	for _, ver := range []Version{Version10, Version11} {
		s, err := Compile([]string{nilledElementSchema}, "", ver)
		if err != nil {
			t.Fatalf("compile: %v", err)
		}
		for _, c := range cases {
			if c.name == "nilled-keyref-field" && ver == Version10 {
				c.valid = false
			}
			res, err := s.Validate(c.doc)
			if err != nil {
				t.Fatalf("%v %s: Validate: %v", ver, c.name, err)
			}
			if res.Valid != c.valid {
				t.Errorf("%v %s: Validate: valid = %v, want %v (%v)", ver, c.name, res.Valid, c.valid, res.Errors)
			}
			nodeErr := s.ValidateNode(bridgeParse(t, c.doc), NodeValidateOptions{Strict: true, Document: true})
			if (nodeErr == nil) != c.valid {
				t.Errorf("%v %s: ValidateNode: %v, want valid = %v", ver, c.name, nodeErr, c.valid)
			}
		}
	}
}

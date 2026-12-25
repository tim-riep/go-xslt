package xsd

import (
	"strings"
	"testing"
)

// XSD 1.1 cvc-complex-type (Structures §3.4.4.2) waives only clause 1, the
// content, for a nilled element: clause 6, the assertions, still applies, and
// cvc-assertion 2.3.2 (§3.13.4.1) makes $value the empty sequence.
const nilledAssertSchema = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">
  <xs:element name="n" nillable="true"><xs:complexType><xs:simpleContent>
    <xs:extension base="xs:int"><xs:attribute name="k"/><xs:assert test="@k = '1'"/></xs:extension>
  </xs:simpleContent></xs:complexType></xs:element>

  <xs:element name="empty" nillable="true"><xs:complexType><xs:simpleContent>
    <xs:extension base="xs:int"><xs:assert test="empty($value)"/></xs:extension>
  </xs:simpleContent></xs:complexType></xs:element>
  <xs:element name="value" nillable="true"><xs:complexType><xs:simpleContent>
    <xs:extension base="xs:int"><xs:assert test="$value gt 0"/></xs:extension>
  </xs:simpleContent></xs:complexType></xs:element>

  <xs:complexType name="Range"><xs:sequence><xs:element name="c"/></xs:sequence>
    <xs:attribute name="min" type="xs:int"/><xs:attribute name="max" type="xs:int"/>
    <xs:assert test="@min le @max"/></xs:complexType>
  <xs:complexType name="Sub"><xs:complexContent><xs:extension base="Range">
    <xs:attribute name="unit" default="mm"/></xs:extension></xs:complexContent></xs:complexType>
  <xs:element name="range" type="Range" nillable="true"/>
  <xs:element name="sub" type="Sub" nillable="true"/>
  <xs:element name="any" nillable="true"/>
  <xs:element name="dflt" nillable="true"><xs:complexType>
    <xs:attribute name="unit" default="mm"/><xs:assert test="@unit = 'mm'"/></xs:complexType></xs:element>
  <xs:element name="list" nillable="true"><xs:complexType>
    <xs:attribute name="v" type="xs:NMTOKENS"/><xs:assert test="count(data(@v)) = 2"/></xs:complexType></xs:element>

  <!-- the asserting parent reads what is recorded under a nilled child -->
  <xs:element name="outer"><xs:complexType>
    <xs:sequence><xs:element ref="range" maxOccurs="unbounded"/><xs:element name="last" type="xs:int"/></xs:sequence>
    <xs:attribute name="n" type="xs:int"/>
    <xs:assert test="@n lt last and range[1]/@min lt last"/></xs:complexType></xs:element>
  <!-- a parent without assertions: each nilled child opens and closes alone -->
  <xs:element name="plain"><xs:complexType>
    <xs:sequence><xs:element ref="range" maxOccurs="unbounded"/></xs:sequence></xs:complexType></xs:element>
</xs:schema>`

func TestAssertionsOnNilledElement(t *testing.T) {
	const xsi = ` xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"`
	const nil_ = xsi + ` xsi:nil="true"`
	cases := []struct {
		name, doc string
		valid     bool
	}{
		{"issue", `<n` + nil_ + `/>`, false},
		{"issue-wrong-value", `<n` + nil_ + ` k="2"/>`, false},
		{"issue-satisfied", `<n` + nil_ + ` k="1"/>`, true},
		{"issue-nil-false", `<n` + xsi + ` xsi:nil="false" k="1">3</n>`, true},
		{"issue-not-nilled", `<n>3</n>`, false},

		{"value-is-empty", `<empty` + nil_ + `/>`, true},
		{"value-not-empty-without-nil", `<empty>3</empty>`, false},
		{"value-compared", `<value` + nil_ + `/>`, false}, // () gt 0 is ()
		{"value-compared-without-nil", `<value>3</value>`, true},

		// 9 le 10 holds for numbers only: the attributes must be typed.
		{"typed-attributes", `<range` + nil_ + ` min="9" max="10"/>`, true},
		{"typed-attributes-violated", `<range` + nil_ + ` min="10" max="9"/>`, false},
		{"inherited", `<sub` + nil_ + ` min="9" max="10"/>`, true},
		{"inherited-violated", `<sub` + nil_ + ` min="10" max="9"/>`, false},
		{"xsi-type", `<any` + nil_ + ` xsi:type="Range" min="9" max="10"/>`, true},
		{"xsi-type-violated", `<any` + nil_ + ` xsi:type="Range" min="10" max="9"/>`, false},
		{"defaulted-attribute", `<dflt` + nil_ + `/>`, true},
		{"defaulted-attribute-overridden", `<dflt` + nil_ + ` unit="cm"/>`, false},
		{"list-attribute", `<list` + nil_ + ` v="a b"/>`, true},
		{"list-attribute-violated", `<list` + nil_ + ` v="a"/>`, false},
		{"bad-attribute", `<range` + nil_ + ` min="x" max="10"/>`, false},

		{"nested", `<outer` + xsi + ` n="9"><range xsi:nil="true" min="9" max="10"/><range xsi:nil="true" min="1" max="2"/><last>10</last></outer>`, true},
		{"nested-inner-violated", `<outer` + xsi + ` n="9"><range xsi:nil="true" min="9" max="10"/><range xsi:nil="true" min="2" max="1"/><last>10</last></outer>`, false},
		{"nested-outer-violated", `<outer` + xsi + ` n="9"><range xsi:nil="true" min="10" max="11"/><last>10</last></outer>`, false},
		{"siblings", `<plain` + xsi + `><range xsi:nil="true" min="9" max="10"/><range min="9" max="10"><c/></range><range xsi:nil="true" min="9" max="10"/></plain>`, true},
		{"siblings-last-violated", `<plain` + xsi + `><range xsi:nil="true" min="9" max="10"/><range min="9" max="10"><c/></range><range xsi:nil="true" min="10" max="9"/></plain>`, false},
	}
	s, err := Compile([]string{nilledAssertSchema}, "", Version11)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := s.Validate(c.doc)
			if err != nil {
				t.Fatalf("Validate: %v", err)
			}
			if res.Valid != c.valid {
				t.Errorf("Validate: valid = %v, want %v (%v)", res.Valid, c.valid, res.Errors)
			}
			nodeErr := s.ValidateNode(bridgeParse(t, c.doc), NodeValidateOptions{Strict: true, Document: true})
			if (nodeErr == nil) != c.valid {
				t.Errorf("ValidateNode: %v, want valid = %v", nodeErr, c.valid)
			}
		})
	}
}

// Validate collects: an invalid attribute of a nilled element does not hide
// its failed assertion, as on an element that is not nilled.
func TestNilledElementReportsAllErrors(t *testing.T) {
	s, err := Compile([]string{nilledAssertSchema}, "", Version11)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	res, err := s.Validate(`<n xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:nil="true" undeclared="1"/>`)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if res.Valid || len(res.Errors) != 2 {
		t.Fatalf("got %d errors (%v), want the attribute's and the assertion's", len(res.Errors), res.Errors)
	}
	if msg := res.Errors[0].Error(); !strings.Contains(msg, "undeclared") {
		t.Errorf("first error = %q, want the undeclared attribute", msg)
	}
	if msg := res.Errors[1].Error(); !strings.Contains(msg, "assert") {
		t.Errorf("second error = %q, want the assertion", msg)
	}
}

package xsd

import (
	"strings"
	"testing"
)

// TestOnlyXMLWhiteSpace is issue 62: in element-only and empty content
// (cvc-complex-type 2.1 and 2.3, in XSD 1.1 1.1 and 1.3), in nilled elements and
// around the lexical form of a value (the whiteSpace facet), only space, tab, CR
// and LF are white space. A no-break space, NEL, an em space or an ideographic
// space is character data.
func TestOnlyXMLWhiteSpace(t *testing.T) {
	schema := `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">
  <xs:element name="r"><xs:complexType><xs:sequence><xs:element name="a" type="xs:string"/></xs:sequence></xs:complexType></xs:element>
  <xs:element name="e"><xs:complexType/></xs:element>
  <xs:element name="n" type="xs:string" nillable="true"/>
  <xs:element name="f" type="xs:string" fixed="x"/>
  <xs:element name="m" fixed="x"><xs:complexType mixed="true"><xs:sequence><xs:element name="a" minOccurs="0"/></xs:sequence></xs:complexType></xs:element>
  <xs:element name="integer" type="xs:integer"/><xs:element name="date" type="xs:date"/><xs:element name="boolean" type="xs:boolean"/>
  <xs:element name="double" type="xs:double"/><xs:element name="duration" type="xs:duration"/><xs:element name="hex" type="xs:hexBinary"/>
  <xs:element name="qname" type="xs:QName"/><xs:element name="ints"><xs:simpleType><xs:list itemType="xs:int"/></xs:simpleType></xs:element>
</xs:schema>`
	const xsi = ` xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:nil="true"`
	for _, v := range []Version{Version10, Version11} {
		s, err := Compile([]string{schema}, "", v)
		if err != nil {
			t.Fatal(err)
		}
		check := func(inst string, valid bool) {
			t.Helper()
			res, err := s.Validate(inst)
			if err != nil {
				t.Fatalf("%q: %v", inst, err)
			}
			if res.Valid != valid {
				t.Errorf("version %v %q: valid=%v, want %v", v, inst, res.Valid, valid)
			}
		}
		check("<r> &#x9;&#xA;&#xD;<a>x</a> </r>", true)
		for _, c := range []string{"&#xA0;", "&#x3000;", "&#x85;", "&#x2003;", "&#x2028;"} {
			for _, inst := range []string{"<r>C<a>x</a></r>", "<r><a>x</a> C </r>", "<e>C</e>", "<n" + xsi + ">C</n>", "<f>C</f>", "<m>C</m>",
				"<integer>C1</integer>", "<date>C2020-01-01</date>", "<date>2020-01-01C</date>", "<boolean>Ctrue</boolean>", "<double>1.5C</double>",
				"<duration>CP1D</duration>", "<hex>Cff</hex>", "<qname>Ca</qname>", "<ints>1C2</ints>"} {
				check(strings.ReplaceAll(inst, "C", c), false)
				if strings.HasPrefix(inst, "<integer") || strings.HasPrefix(inst, "<date") || strings.HasPrefix(inst, "<ints") {
					check(strings.ReplaceAll(inst, "C", "&#x9;&#xA; "), true)
				}
			}
		}
	}
}

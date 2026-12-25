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

// TestWhiteSpaceIsContentForValueConstraint: cvc-elt 5.1 supplies a default or
// fixed value only to an element with "neither element nor character
// [children]" (XSD 1.0 Part 1 §3.3.4, XSD 1.1 Part 1 §3.3.4.3). White space is
// character children, so clause 5.2 applies: the content is validated, and
// compared with a fixed value, as written.
func TestWhiteSpaceIsContentForValueConstraint(t *testing.T) {
	schema := `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">
  <xs:complexType name="Mixed" mixed="true"><xs:sequence><xs:element name="a" minOccurs="0"/></xs:sequence></xs:complexType>
  <xs:complexType name="ElementOnly"><xs:complexContent><xs:restriction base="Mixed"><xs:sequence><xs:element name="a" minOccurs="0"/></xs:sequence></xs:restriction></xs:complexContent></xs:complexType>
  <xs:complexType name="IntContent"><xs:simpleContent><xs:extension base="xs:integer"><xs:attribute name="u"/></xs:extension></xs:simpleContent></xs:complexType>
  <xs:element name="intDef" type="xs:integer" default="5"/>
  <xs:element name="intFix" type="xs:integer" fixed="5"/>
  <xs:element name="scDef" type="IntContent" default="5"/>
  <xs:element name="scFix" type="IntContent" fixed="5"/>
  <xs:element name="strDef" type="xs:string" default="x"/>
  <xs:element name="strFix" type="xs:string" fixed="x"/>
  <xs:element name="strFixSpace" type="xs:string" fixed=" "/>
  <xs:element name="strFixEmpty" type="xs:string" fixed=""/>
  <xs:element name="tokFix" type="xs:token" fixed="x"/>
  <xs:element name="tokFixEmpty" type="xs:token" fixed=""/>
  <xs:element name="mixDef" type="Mixed" default="x"/>
  <xs:element name="mixFix" type="Mixed" fixed="x"/>
  <xs:element name="mixFixSpace" type="Mixed" fixed=" "/>
  <xs:element name="mixFixEmpty" type="Mixed" fixed=""/>
</xs:schema>`
	const (
		typeCode  = "cvc-datatype-valid"
		fixedCode = "cvc-elt.5.2.2.2"
		eo        = ` xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="ElementOnly"`
	)
	for _, v := range []Version{Version10, Version11} {
		s, err := Compile([]string{schema}, "", v)
		if err != nil {
			t.Fatal(err)
		}
		check := func(inst, code string) { // code "" = valid
			t.Helper()
			res, err := s.Validate(inst)
			if err != nil {
				t.Fatalf("%q: %v", inst, err)
			}
			if res.Valid != (code == "") {
				t.Errorf("version %v %q: valid=%v, want %v", v, inst, res.Valid, code == "")
			} else if code != "" && !strings.HasPrefix(res.Errors[0].Code, code) {
				t.Errorf("version %v %q: code %q, want %s", v, inst, res.Errors[0].Code, code)
			}
		}
		// Neither element nor character children: the constraint applies.
		for _, name := range []string{"intDef", "intFix", "scDef", "scFix", "strDef", "strFix", "strFixSpace", "strFixEmpty",
			"tokFix", "tokFixEmpty", "mixDef", "mixFix", "mixFixSpace", "mixFixEmpty"} {
			for _, content := range []string{"", "<!-- c -->", "<?p i?>", "<![CDATA[]]>"} {
				check("<"+name+">"+content+"</"+name+">", "")
			}
		}
		for _, ws := range []string{" ", "\n  ", "&#x9;", "<![CDATA[ ]]>", "<!-- c --> "} {
			in := func(name string) string { return "<" + name + ">" + ws + "</" + name + ">" }
			for _, name := range []string{"intDef", "intFix", "scDef", "scFix"} {
				check(in(name), typeCode)
			}
			for _, name := range []string{"strFix", "strFixEmpty", "tokFix", "mixFix", "mixFixEmpty"} {
				check(in(name), fixedCode)
			}
			// White space is a value of these, or collapses to the fixed one.
			for _, name := range []string{"strDef", "tokFixEmpty", "mixDef"} {
				check(in(name), "")
			}
		}
		check("<strFixSpace> </strFixSpace>", "")
		check("<strFixSpace>  </strFixSpace>", fixedCode)
		check("<mixFixSpace> </mixFixSpace>", "")
		check("<mixFixSpace>  </mixFixSpace>", fixedCode)
		// Around a value, white space is the type's whiteSpace facet's matter.
		check("<intDef> 7 </intDef>", "")
		check("<intFix> 5 </intFix>", "")
		check("<intFix>6</intFix>", fixedCode)
		check("<tokFix> x </tokFix>", "")
		// Clause 5.2.2.2 compares mixed and simple content only.
		check("<mixFix"+eo+"> </mixFix>", "")
		check("<mixFix"+eo+"> x </mixFix>", "cvc-complex-type.2.3")
	}
}

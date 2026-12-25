package xsd

import (
	"strings"
	"testing"
)

const wsXSI = ` xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"`

// wsCheck validates inst in both versions; the two texts agree on everything
// tested here.
func wsCheck(t *testing.T, schema string, cases []wsCase) {
	t.Helper()
	for _, v := range []Version{Version10, Version11} {
		s, err := Compile([]string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">` + schema + `</xs:schema>`}, "", v)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cases {
			res, err := s.Validate(c.inst)
			if err != nil {
				t.Fatalf("XSD %v %q: %v", v, c.inst, err)
			}
			switch {
			case res.Valid != (c.rule == ""):
				t.Errorf("XSD %v %q: valid=%v, want %v %v", v, c.inst, res.Valid, c.rule == "", res.Errors)
			case !res.Valid && !strings.Contains(res.Errors[0].Code, c.rule):
				t.Errorf("XSD %v %q: rule %q, want %q", v, c.inst, res.Errors[0].Code, c.rule)
			}
		}
	}
}

// wsCase is an instance and the rule it violates ("" when it is valid).
type wsCase struct{ inst, rule string }

// TestValueConstraintWhiteSpace: a default or fixed value applies only to an
// element with "neither element nor character [children]" (cvc-elt 5.1), and
// white space is character children. Otherwise the element's own content is
// validated and, under fixed, compared: by value for simple content, as written
// for mixed content (5.2.2.2).
func TestValueConstraintWhiteSpace(t *testing.T) {
	const opt = `<xs:sequence><xs:element name="a" minOccurs="0"/></xs:sequence>`
	wsCheck(t, `
  <xs:element name="f" type="xs:string" fixed="x"/>
  <xs:element name="f0" type="xs:string" fixed=""/>
  <xs:element name="f1" type="xs:string" fixed=" "/>
  <xs:element name="tok" type="xs:token" fixed="x"/>
  <xs:element name="tok0" type="xs:token" fixed=""/>
  <xs:element name="int" type="xs:int" fixed="1"/>
  <xs:element name="dint" type="xs:int" default="1"/>
  <xs:element name="dstr" default="abc"><xs:simpleType><xs:restriction base="xs:string"><xs:minLength value="3"/></xs:restriction></xs:simpleType></xs:element>
  <xs:element name="sc" fixed="x"><xs:complexType><xs:simpleContent><xs:extension base="xs:string"><xs:attribute name="k"/></xs:extension></xs:simpleContent></xs:complexType></xs:element>
  <xs:element name="scd" default="1"><xs:complexType><xs:simpleContent><xs:extension base="xs:int"/></xs:simpleContent></xs:complexType></xs:element>
  <xs:complexType name="mixed" mixed="true">`+opt+`</xs:complexType>
  <xs:complexType name="only"><xs:complexContent><xs:restriction base="mixed">`+opt+`</xs:restriction></xs:complexContent></xs:complexType>
  <xs:element name="m" type="mixed" fixed="x"/>
  <xs:element name="ms" type="mixed" fixed="a  b"/>
  <xs:element name="md" type="mixed" default="x"/>
  <xs:element name="any" fixed="x"/>`, []wsCase{
		// No children: the constraint is the value. Comments and processing
		// instructions are no character children.
		{"<f/>", ""}, {"<f><!-- --></f>", ""}, {"<f><?p ?></f>", ""}, {"<int/>", ""}, {"<dint/>", ""}, {"<dstr/>", ""},
		{"<sc/>", ""}, {"<scd/>", ""}, {"<m/>", ""}, {"<md/>", ""}, {"<any/>", ""},
		{"<f>x</f>", ""}, {"<int> 01 </int>", ""}, {"<m>x</m>", ""}, {"<any>x</any>", ""},
		// White space with xs:string (preserve) is a value of its own.
		{"<f> </f>", "cvc-elt.5.2.2.2"}, {"<f>\n\t</f>", "cvc-elt.5.2.2.2"}, {"<f> <!-- --></f>", "cvc-elt.5.2.2.2"},
		{"<f><![CDATA[ ]]></f>", "cvc-elt.5.2.2.2"}, {"<f> x</f>", "cvc-elt.5.2.2.2"},
		{"<f0> </f0>", "cvc-elt.5.2.2.2"}, {"<f1> </f1>", ""}, {"<f1/>", ""}, {"<f1>  </f1>", "cvc-elt.5.2.2.2"},
		{"<sc> </sc>", "cvc-elt.5.2.2.2"},
		// Collapsed, it is the empty string.
		{"<tok> </tok>", "cvc-elt.5.2.2.2"}, {"<tok> x </tok>", ""}, {"<tok0> </tok0>", ""},
		{"<int> </int>", "cvc-"}, {"<dint> </dint>", "cvc-"}, {"<scd>\n</scd>", "cvc-"},
		{"<dstr> </dstr>", "cvc-"}, {"<dstr>   </dstr>", ""},
		// Mixed: the initial value, without normalization.
		{"<m> </m>", "cvc-elt.5.2.2.2"}, {"<m> x </m>", "cvc-elt.5.2.2.2"}, {"<m><!-- -->x</m>", ""}, {"<any> </any>", "cvc-elt.5.2.2.2"},
		{"<ms>a  b</ms>", ""}, {"<ms>a b</ms>", "cvc-elt.5.2.2.2"},
		{"<m> <a/></m>", "cvc-elt.5.2.2.1"}, {"<md> </md>", ""}, {"<md> <a/> </md>", ""},
		// Element-only by xsi:type: neither case of 5.2.2.2 applies.
		{"<m" + wsXSI + " xsi:type='only'> </m>", ""},
	})
}

// TestEmptyContentWhiteSpace: empty content has "no character or element
// information item [children]" (cvc-complex-type 2.1; 1.1: 1.1), nor has a
// nilled element (cvc-elt 3.2.1; 1.1: 3.2.3.1). Which content is empty is said
// by the XML mapping (§3.4.2); element-only content admits white space even
// when nothing else matches.
func TestEmptyContentWhiteSpace(t *testing.T) {
	ct := func(name, body string) string {
		return `<xs:element name="` + name + `" type="T` + name + `"/><xs:complexType name="T` + name + `">` + body + `</xs:complexType>`
	}
	ext := func(name, base, body string) string {
		return ct(name, `<xs:complexContent><xs:extension base="T`+base+`">`+body+`</xs:extension></xs:complexContent>`)
	}
	schema := `<xs:group name="g"><xs:sequence/></xs:group><xs:element name="n" type="xs:string" nillable="true"/>` +
		ct("none", ``) + ct("attr", `<xs:attribute name="k"/>`) + ct("seq", `<xs:sequence/>`) + ct("all", `<xs:all/>`) +
		ct("choice", `<xs:choice minOccurs="0"/>`) +
		ct("max0", `<xs:sequence minOccurs="0" maxOccurs="0"><xs:element name="a"/></xs:sequence>`) +
		ct("rest", `<xs:complexContent><xs:restriction base="xs:anyType"/></xs:complexContent>`) +
		ext("extnone", "none", `<xs:attribute name="k"/>`) + ext("extseq", "seq", `<xs:sequence/>`) +
		ct("group", `<xs:group ref="g"/>`) + ct("nested", `<xs:sequence><xs:sequence/></xs:sequence>`) +
		ct("opt", `<xs:sequence><xs:element name="a" minOccurs="0"/></xs:sequence>`) +
		ext("extopt", "opt", `<xs:sequence/>`) + ext("addopt", "none", `<xs:sequence><xs:element name="a" minOccurs="0"/></xs:sequence>`) +
		`<xs:element name="mix"><xs:complexType mixed="true"/></xs:element>`
	var cases []wsCase
	for _, n := range []string{"none", "attr", "seq", "all", "choice", "max0", "rest", "extnone", "extseq"} {
		cases = append(cases, wsCase{"<" + n + "/>", ""}, wsCase{"<" + n + "><!-- --></" + n + ">", ""},
			wsCase{"<" + n + "> </" + n + ">", "cvc-complex-type.2.1"}, wsCase{"<" + n + ">\n</" + n + ">", "cvc-complex-type.2.1"},
			wsCase{"<" + n + ">x</" + n + ">", "cvc-complex-type.2"}, wsCase{"<" + n + "> <a/> </" + n + ">", "cvc-complex-type.2"})
	}
	for _, n := range []string{"group", "nested", "opt", "extopt", "addopt"} {
		cases = append(cases, wsCase{"<" + n + "/>", ""}, wsCase{"<" + n + "> </" + n + ">", ""}, wsCase{"<" + n + ">x</" + n + ">", "cvc-complex-type.2.3"})
	}
	const nil_ = wsXSI + ` xsi:nil="true"`
	cases = append(cases, wsCase{"<mix> </mix>", ""},
		wsCase{"<n" + nil_ + "/>", ""}, wsCase{"<n" + nil_ + "><!-- --></n>", ""}, wsCase{"<n" + nil_ + "> </n>", "cvc-elt.3.2.1"})
	wsCheck(t, schema, cases)
}

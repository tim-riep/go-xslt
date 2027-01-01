package xsd

import (
	"fmt"
	"strings"
	"testing"
)

// Verdicts of small schemas under XSD 1.0 and 1.1, by the text of Structures: v valid,
// i invalid, x the schema is in error, - it is not. No case of the W3C suite has them.
func TestStructuresVerdicts(t *testing.T) {
	const ns = ` xmlns="http://www.w3.org/2001/XMLSchema" xmlns:t="urn:t"`
	type inst struct{ want, xml string }
	for _, c := range []struct {
		name, attrs, body string
		insts             []inst
	}{
		{"block-all-same-type", ``, `<complexType name="b" block="#all"><attribute name="q"/></complexType><element name="h" type="t:b"/><element name="m" type="t:b" substitutionGroup="t:h"/><element name="m2" substitutionGroup="t:h"/><element name="r"><complexType><choice><element ref="t:h"/></choice></complexType></element>`, []inst{{"vv", `<r><m/></r>`}, {"vv", `<r><m2/></r>`}}},
		{"blockdef", `blockDefault="substitution extension"`, `<complexType name="b"/><complexType name="e"><complexContent><extension base="t:b"/></complexContent></complexType><element name="h" type="t:b"/><element name="h2" type="t:b" block=""/><element name="m" type="t:b" substitutionGroup="t:h"/><element name="m2" type="t:b" substitutionGroup="t:h2"/><element name="r"><complexType><choice><element ref="t:h"/><element ref="t:h2"/></choice></complexType></element>`, []inst{{"ii", `<r><m/></r>`}, {"vv", `<r><m2/></r>`}, {"ii", `<r><h2 xsi:type="t:e"/></r>`}}},
		{"blockdef-all-elem", `blockDefault="#all"`, `<complexType name="b"><attribute name="q"/></complexType><element name="h" type="t:b" block=""/><element name="m" type="t:b" substitutionGroup="t:h"/><element name="r"><complexType><choice><element ref="t:h"/></choice></complexType></element>`, []inst{{"vv", `<r><m/></r>`}}},
		{"subst-mid-type-block", ``, `<complexType name="b"><sequence/></complexType><complexType name="m" block="extension"><complexContent><restriction base="t:b"><sequence/></restriction></complexContent></complexType><complexType name="e"><complexContent><extension base="t:m"><sequence/></extension></complexContent></complexType><element name="h" type="t:b"/><element name="s" type="t:e" substitutionGroup="t:h"/><element name="r"><complexType><sequence><element ref="t:h"/></sequence></complexType></element>`, []inst{{"ii", `<r><s/></r>`}, {"vv", `<r><h xsi:type="t:e"/></r>`}, {"vv", `<r><h xsi:type="t:m"/></r>`}}},
		{"bool-ws", ``, `<element name="r" nillable=" 1 " abstract="0" type="int"/>`, []inst{{"vv", `<r xsi:nil="1"/>`}}},
		{"tns-ws", `targetNamespace=" urn:t "`, `<element name="r" type="int"/>`, []inst{{"vv", `<r>1</r>`}}},
		{"ws-efd", `elementFormDefault=" unqualified " attributeFormDefault=" qualified "`, `<element name="r"><complexType><sequence><element name="a"/></sequence><attribute name="k"/></complexType></element>`, []inst{{"vv", `<r t:k=""><a xmlns=""/></r>`}}},
		{"ws-efd2", `elementFormDefault=" qualified "`, `<element name="r"><complexType><sequence><element name="a"/></sequence></complexType></element>`, []inst{{"vv", `<r><a/></r>`}}},
		{"ws-many", ``, `<complexType name=" c "><sequence><element name="u" form=" unqualified " type=" int " nillable=" true "/><any namespace=" ##other " processContents=" skip " minOccurs=" 0 "/></sequence><attribute name="k" use=" required " form=" qualified "/><anyAttribute namespace=" ##local " processContents=" skip "/></complexType><complexType name="abs" abstract=" true "/><element name="ab" abstract=" true "/><element name="r" type=" t:c "/><element name="a" type="t:abs"/>`, []inst{{"vv", `<r t:k="" z=""><u xmlns="">1</u></r>`}, {"ii", `<r z=""><u xmlns="">1</u></r>`}, {"vv", `<r t:k=""><u xmlns="" xsi:nil="true"/></r>`}, {"ii", `<a/>`}, {"ii", `<ab/>`}}},
		{"ws-proh", ``, `<complexType name="c"><attribute name="k" use=" prohibited "/></complexType><element name="r" type="t:c"/>`, []inst{{"ii", `<r k=""/>`}}},
		{"st-final-all-list", ``, `<simpleType name="a" final="#all"><restriction base="int"/></simpleType><simpleType name="b"><list itemType="t:a"/></simpleType>`, []inst{{"xx", ``}}},
		{"st-final-all-union", ``, `<simpleType name="a" final="#all"><restriction base="int"/></simpleType><simpleType name="b"><union memberTypes="t:a"/></simpleType>`, []inst{{"xx", ``}}},
		{"st-finaldef-all-list", `finalDefault="#all"`, `<simpleType name="a"><restriction base="int"/></simpleType><simpleType name="b"><list itemType="t:a"/></simpleType>`, []inst{{"xx", ``}}},
		{"da-prohibited", `defaultAttributes="t:g"`, `<attributeGroup name="g"><attribute name="d" type="int"/></attributeGroup><complexType name="a"><attribute name="d" use="prohibited"/></complexType><element name="a" type="t:a"/>`, []inst{{"xv", `<a d="1"/>`}}},
		{"prohib-dup", ``, `<complexType name="b"><attribute name="a" type="int"/><attribute name="a" use="prohibited"/></complexType><element name="r" type="t:b"/>`, []inst{{"vv", `<r a="1"/>`}}},
		{"prohib-dup-group", ``, `<attributeGroup name="g"><attribute name="a" type="int"/></attributeGroup><complexType name="b"><attribute name="a" use="prohibited"/><attributeGroup ref="t:g"/></complexType><element name="r" type="t:b"/>`, []inst{{"vv", `<r a="1"/>`}}},
		{"prohib-ext", ``, `<complexType name="b"><attribute name="a" type="int"/></complexType><complexType name="d"><complexContent><extension base="t:b"><attribute name="a" use="prohibited"/></extension></complexContent></complexType><element name="r" type="t:d"/>`, []inst{{"vv", `<r a="1"/>`}}},
		{"prohib-restr-group", ``, `<attributeGroup name="g"><attribute name="a" type="int"/></attributeGroup><complexType name="b"><attribute name="a" type="int"/></complexType><complexType name="d"><complexContent><restriction base="t:b"><attribute name="a" use="prohibited"/><attributeGroup ref="t:g"/></restriction></complexContent></complexType><element name="r" type="t:d"/>`, []inst{{"vv", `<r a="1"/>`}}},
		{"sub-elem-lax-global", ``, `<element name="a" type="int"/><complexType name="b"><sequence><any namespace="##any" processContents="lax"/></sequence></complexType><complexType name="d"><complexContent><restriction base="t:b"><sequence><element name="a" type="string"/></sequence></restriction></complexContent></complexType>`, []inst{{"-x", ``}}},
		{"sub-elem-strict-global", ``, `<element name="a" type="int"/><complexType name="b"><sequence><any namespace="##any" processContents="strict"/></sequence></complexType><complexType name="d"><complexContent><restriction base="t:b"><sequence><element name="a" type="string"/></sequence></restriction></complexContent></complexType>`, []inst{{"-x", ``}}},
		{"ldt-ext-attr", ``, `<complexType name="b"><attribute name="a" type="int"/></complexType><complexType name="m"><complexContent><restriction base="t:b"><attribute name="a" use="prohibited"/></restriction></complexContent></complexType><complexType name="d"><complexContent><extension base="t:m"><attribute name="a" type="string"/></extension></complexContent></complexType><element name="r" type="t:b"/>`, []inst{{"xx", `<r xsi:type="t:d" a="x"/>`}}},
		{"ldt-ext-elem", ``, `<complexType name="b"><sequence><element name="a" type="int" minOccurs="0"/></sequence></complexType><complexType name="m"><complexContent><restriction base="t:b"><sequence/></restriction></complexContent></complexType><complexType name="d"><complexContent><extension base="t:m"><sequence><element name="a" type="string"/></sequence></extension></complexContent></complexType>`, []inst{{"xx", ``}}},
		{"ct-sc-restr-mixed-notype", ``, `<complexType name="b" mixed="true"><sequence><element name="a" minOccurs="0"/></sequence></complexType><complexType name="d"><simpleContent><restriction base="t:b"/></simpleContent></complexType>`, []inst{{"xx", ``}}},
		{"edc-subst-block", ``, `<element name="h" type="integer" block="substitution"/><element name="a" type="int" substitutionGroup="t:h"/><complexType name="b"><sequence><element name="a" type="string"/><element name="z"/><element ref="t:h"/></sequence></complexType>`, []inst{{"--", ``}}},
		{"all-seqgroup-in-all", ``, `<group name="g"><sequence><element name="a"/></sequence></group><complexType name="b"><all><group ref="t:g"/><element name="z"/></all></complexType>`, []inst{{"xx", ``}}},
		{"ctd-anyattr-pc-anytype", ``, `<complexType name="d"><complexContent><restriction base="anyType"><anyAttribute namespace="##any" processContents="skip"/></restriction></complexContent></complexType>`, []inst{{"-x", ``}}},
		{"meth-inst", ``, `<complexType name="c"><simpleContent><extension base="short"/></simpleContent></complexType><simpleType name="s"><restriction base="int"/></simpleType><complexType name="d"><simpleContent><extension base="t:s"/></simpleContent></complexType><complexType name="z"><simpleContent><extension base="int"/></simpleContent></complexType><element name="hr" type="int" block="restriction"/><element name="he" type="int" block="extension"/><element name="s" type="anySimpleType" block="restriction"/>`, []inst{{"ii", `<hr xsi:type="t:c">1</hr>`}, {"ii", `<hr xsi:type="t:d">1</hr>`}, {"vv", `<hr xsi:type="t:z">1</hr>`}, {"ii", `<he xsi:type="t:z">1</he>`}, {"vv", `<he xsi:type="t:s">1</he>`}, {"ii", `<s xsi:type="xs:NMTOKENS">1</s>`}, {"ii", `<s xsi:type="xs:string">1</s>`}, {"vv", `<hr xsi:type="xs:int">1</hr>`}, {"ii", `<hr xsi:type="xs:short">1</hr>`}}},
		{"subst-final-list-any", ``, `<simpleType name="l"><list itemType="int"/></simpleType><element name="h" type="anySimpleType" final="restriction"/><element name="m" type="t:l" substitutionGroup="t:h"/>`, []inst{{"xx", ``}}},
		{"st-final-sc-restr", ``, `<simpleType name="a" final="restriction"><restriction base="int"/></simpleType><complexType name="b"><simpleContent><extension base="t:a"/></simpleContent></complexType><complexType name="c"><simpleContent><restriction base="t:b"><maxInclusive value="4"/></restriction></simpleContent></complexType>`, []inst{{"xx", ``}}},
		{"ext-anytype-nomixed", ``, `<complexType name="ae"><complexContent><extension base="anyType"><sequence><element name="z"/></sequence></extension></complexContent></complexType>`, []inst{{"xx", ``}}},
		{"ext-ref-same", ``, `<attribute name="a"/><complexType name="b"><attribute ref="t:a"/></complexType><complexType name="d"><complexContent><extension base="t:b"><attribute ref="t:a"/></extension></complexContent></complexType>`, []inst{{"-x", ``}}},
		{"mixed-sc", ``, `<complexType name="r" mixed="true"><simpleContent><extension base="int"/></simpleContent></complexType>`, []inst{{"-x", ``}}},
		{"union pattern", ``, `<simpleType name="U"><union memberTypes="NMTOKEN int"/></simpleType><simpleType name="P"><restriction base="t:U"><pattern value=".."/></restriction></simpleType><element name="p" type="t:P"/>`,
			[]inst{{"ii", `<p> a</p>`}, {"vv", `<p> ab</p>`}}},
		{"unbound prefix of a value", ``, `<simpleType name="A"><restriction base="QName"><enumeration value="z:a"/></restriction></simpleType>`, []inst{{"xx", ``}}},
		{"hyphen behind an escape", ``, `<simpleType name="A"><restriction base="string"><pattern value="[A-Za-z\s-.]+"/></restriction></simpleType><element name="e" type="t:A"/>`,
			[]inst{{"xv", `<e>A b-c.</e>`}, {"xi", `<e>A!(%)*</e>`}}},
	} {
		attrs := c.attrs
		if !strings.Contains(attrs, "targetNamespace") {
			attrs += ` targetNamespace="urn:t"`
		}
		if !strings.Contains(attrs, "elementFormDefault") {
			attrs += ` elementFormDefault="qualified"`
		}
		for v, version := range []Version{Version10, Version11} {
			s, err := Compile([]string{"<schema" + ns + " " + attrs + ">" + c.body + "</schema>"}, "", version)
			for _, in := range c.insts {
				got := "x"
				if err == nil && in.xml == "" {
					got = "-"
				} else if err == nil {
					end := strings.IndexAny(in.xml, " />")
					doc := in.xml[:end] + ` xmlns="urn:t" xmlns:t="urn:t" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"` + in.xml[end:]
					res, verr := s.Validate(doc)
					if verr != nil {
						t.Fatalf("%s: %v", c.name, verr)
					}
					if got = "i"; res.Valid {
						got = "v"
					}
				}
				if got != in.want[v:v+1] {
					t.Errorf("%s, version %v, %s: %s, want %s (%v)", c.name, version, in.xml, got, in.want[v:v+1], err)
				}
			}
		}
	}
}

// A chain of derivations may have any length.
func TestLongDerivationChains(t *testing.T) {
	const n = 90
	var b strings.Builder
	b.WriteString(`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:complexType name="c0" block="extension"/>
<xs:simpleType name="s0"><xs:restriction base="xs:string"><xs:whiteSpace value="collapse"/><xs:maxLength value="3" fixed="true"/></xs:restriction></xs:simpleType>`)
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, `<xs:complexType name="c%d"><xs:complexContent><xs:extension base="c%d"/></xs:complexContent></xs:complexType>
<xs:simpleType name="s%d"><xs:restriction base="s%d"/></xs:simpleType>`, i, i-1, i, i-1)
	}
	fmt.Fprintf(&b, `<xs:element name="h" type="c1"/><xs:element name="m" type="c%d" substitutionGroup="h"/><xs:element name="b" type="c0"/><xs:element name="s" type="s%d"/>
<xs:element name="r"><xs:complexType><xs:sequence><xs:element ref="h"/></xs:sequence></xs:complexType></xs:element>`, n, n)
	for _, version := range []Version{Version10, Version11} {
		s, err := Compile([]string{b.String() + "</xs:schema>"}, "", version)
		if err != nil {
			t.Fatal(err)
		}
		for xml, want := range map[string]bool{
			"<r><m/></r>": true, "<s> abc </s>": true, "<s>abcd</s>": false,
			fmt.Sprintf(`<b xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="c%d"/>`, n): false,
		} {
			if res, err := s.Validate(xml); err != nil || res.Valid != want {
				t.Errorf("version %v: %s: valid %v (%v)", version, xml, !want, err)
			}
		}
		if _, err := Compile([]string{b.String() + fmt.Sprintf(`<xs:simpleType name="l"><xs:restriction base="s%d"><xs:maxLength value="2"/></xs:restriction></xs:simpleType></xs:schema>`, n)}, "", version); err == nil {
			t.Error("a fixed facet changed")
		}
	}
}

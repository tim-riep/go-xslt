package gendata

import (
	"fmt"
	"strings"
)

// Schema returns a schema of n complex types as the schemas of documents are
// written: shared attribute groups, an inline group with a repeated choice,
// extensions, restrictions, code lists and a substitution group.
func Schema(n int) string {
	var b strings.Builder
	b.WriteString(`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:t="urn:example:types" targetNamespace="urn:example:types" elementFormDefault="qualified">
 <xs:attributeGroup name="core"><xs:attribute name="id" type="xs:ID"/><xs:attribute name="class" type="xs:NMTOKENS"/><xs:attribute name="title" type="xs:string"/></xs:attributeGroup>
 <xs:attributeGroup name="events"><xs:attribute name="onclick" type="xs:string"/><xs:attribute name="onkey" type="xs:string"/><xs:attribute name="onload" type="xs:string"/></xs:attributeGroup>
 <xs:attributeGroup name="all"><xs:attributeGroup ref="t:core"/><xs:attributeGroup ref="t:events"/></xs:attributeGroup>
 <xs:element name="block" abstract="true" type="xs:string"/>
`)
	for i := range 12 {
		fmt.Fprintf(&b, " <xs:element name=\"block%d\" type=\"xs:string\" substitutionGroup=\"t:block\"/>\n", i)
	}
	b.WriteString(" <xs:group name=\"inline\"><xs:choice>\n")
	for i := range 20 {
		fmt.Fprintf(&b, "  <xs:element name=\"in%d\" type=\"xs:token\"/>\n", i)
	}
	b.WriteString(" </xs:choice></xs:group>\n")
	for i := range n {
		fmt.Fprintf(&b, " <xs:simpleType name=\"Code%d\"><xs:restriction base=\"xs:token\">", i)
		for j := range 5 {
			fmt.Fprintf(&b, "<xs:enumeration value=\"C%d-%d\"/>", i, j)
		}
		b.WriteString("</xs:restriction></xs:simpleType>\n")
		seq := fmt.Sprintf(`<xs:sequence><xs:element name="ID" type="xs:string"/><xs:element name="Code" type="t:Code%d"/><xs:element name="Amount" type="xs:decimal" minOccurs="0" maxOccurs="unbounded"/>`, i)
		attrs := `<xs:attributeGroup ref="t:all"/><xs:attribute name="unit" type="xs:NCName" use="required"/>`
		switch {
		case i%5 == 1: // more members than the type before
			fmt.Fprintf(&b, ` <xs:complexType name="T%d"><xs:complexContent><xs:extension base="t:T%d"><xs:sequence><xs:element name="More" type="xs:date" minOccurs="0"/><xs:element ref="t:block" minOccurs="0"/></xs:sequence><xs:attribute name="more" type="xs:boolean" default="false"/></xs:extension></xs:complexContent></xs:complexType>`+"\n", i, i-1)
		case i%5 == 2: // fewer than the first of them
			fmt.Fprintf(&b, ` <xs:complexType name="T%d"><xs:complexContent><xs:restriction base="t:T%d"><xs:sequence><xs:element name="ID" type="xs:token"/><xs:element name="Code" type="t:Code%d"/></xs:sequence></xs:restriction></xs:complexContent></xs:complexType>`+"\n", i, i-2, i-2)
		case i%5 == 3: // text with elements in it
			fmt.Fprintf(&b, ` <xs:complexType name="T%d" mixed="true"><xs:choice minOccurs="0" maxOccurs="unbounded"><xs:group ref="t:inline"/><xs:element ref="t:block"/><xs:element name="Child" type="t:T%d"/></xs:choice>%s</xs:complexType>`+"\n", i, i-1, attrs)
		default:
			fmt.Fprintf(&b, ` <xs:complexType name="T%d">%s<xs:choice minOccurs="0"><xs:element name="Party" type="xs:string"/><xs:sequence><xs:element name="Name" type="xs:string"/><xs:element name="City" type="xs:string" minOccurs="0"/></xs:sequence></xs:choice></xs:sequence>%s</xs:complexType>`+"\n", i, seq, attrs)
		}
		fmt.Fprintf(&b, " <xs:element name=\"E%d\" type=\"t:T%d\"/>\n", i, i)
	}
	b.WriteString("</xs:schema>\n")
	return b.String()
}

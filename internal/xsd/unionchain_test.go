package xsd

import (
	"fmt"
	"strings"
	"testing"
)

// Unions that name the next one twice: neither the checks of the schema nor the
// validation of a value may walk every way through them, 2^60 here.
func TestChainOfUnions(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">`)
	const n = 60
	for i := range n {
		fmt.Fprintf(&b, `<xs:simpleType name="t%d"><xs:union memberTypes="t%d u%d"/></xs:simpleType><xs:simpleType name="u%d"><xs:union memberTypes="u%d t%d"/></xs:simpleType>`, i, i+1, i+1, i, i+1, i+1)
	}
	fmt.Fprintf(&b, `<xs:simpleType name="t%d"><xs:restriction base="xs:integer"/></xs:simpleType><xs:simpleType name="u%d"><xs:restriction base="xs:date"/></xs:simpleType>
		<xs:simpleType name="l"><xs:list itemType="t0"/></xs:simpleType>
		<xs:simpleType name="r"><xs:restriction base="t0"><xs:enumeration value="5"/><xs:enumeration value="2024-01-01"/></xs:restriction></xs:simpleType>
		<xs:element name="v" type="t0"/><xs:element name="l" type="l"/><xs:element name="r" type="r"/><xs:element name="d" type="t0" default="7"/>
		<xs:complexType name="b"><xs:sequence><xs:element name="v" type="t0"/></xs:sequence><xs:attribute name="a" type="t0"/></xs:complexType>
		<xs:complexType name="c"><xs:complexContent><xs:restriction base="b"><xs:sequence><xs:element name="v" type="xs:date"/></xs:sequence><xs:attribute name="a" type="t%d"/></xs:restriction></xs:complexContent></xs:complexType>
		<xs:element name="k"><xs:complexType><xs:sequence><xs:element name="v" type="t0" maxOccurs="unbounded"/></xs:sequence></xs:complexType><xs:unique name="q"><xs:selector xpath="v"/><xs:field xpath="."/></xs:unique></xs:element>
		</xs:schema>`, n, n, n)
	text := strings.Replace(b.String(), `type="xs:date"/></xs:sequence><xs:attribute`, `type="u60"/></xs:sequence><xs:attribute`, 1)
	for _, v := range []Version{Version10, Version11} {
		s, err := Compile([]string{text}, "", v)
		if err != nil {
			t.Fatal(err)
		}
		for in, want := range map[string]bool{
			"<v> 12 </v>": true, "<v>2024-01-01</v>": true, "<v>x</v>": false,
			"<l>1 2024-01-01 2</l>": true, "<l>1 x</l>": false,
			"<r>05</r>": true, "<r>6</r>": false, "<d/>": true,
			"<k><v>1</v><v>2</v></k>": true, "<k><v>1</v><v>01</v></k>": false,
		} {
			r, err := s.Validate(in)
			if err != nil {
				t.Fatal(in, err)
			}
			if r.Valid != want {
				t.Errorf("%s: %v", in, r.Errors)
			}
		}
	}
}

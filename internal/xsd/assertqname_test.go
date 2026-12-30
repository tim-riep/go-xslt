package xsd

import (
	"strings"
	"testing"
)

// The copy an assertion is evaluated on has the prefixes a QName value needs, also where
// they are declared further up, whether the attribute is written or supplied by its default.
func TestAssertionQNameScope(t *testing.T) {
	for _, c := range []struct{ typ, extra, attr, test string }{
		{"xs:QName", ` default="p:x"`, "", "@q = xs:QName('p:x')"},
		{"xs:QName", "", ` q="p:x"`, "@q = xs:QName('p:x')"},
		{"LQ", ` default="p:x p:y"`, "", "@q = xs:QName('p:y')"},
		{"LQ", "", ` q="p:x p:y"`, "@q = xs:QName('p:x')"},
		{"LQ", "", ` q="p:x p:y"`, "count(data(@q)) = 2 and namespace-uri-from-QName(data(@q)[2]) = 'urn:p'"},
		{"UQ", ` default="p:x"`, "", "@q = xs:QName('p:x')"},
		{"UQ", "", ` q="p:x"`, "@q = xs:QName('p:x')"},
	} {
		schema := `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:p="urn:p">
<xs:simpleType name="LQ"><xs:list itemType="xs:QName"/></xs:simpleType><xs:simpleType name="UQ"><xs:union memberTypes="xs:integer xs:QName"/></xs:simpleType>
<xs:element name="root"><xs:complexType><xs:sequence><xs:element name="d"><xs:complexType><xs:attribute name="q" type="` + c.typ + `"` + c.extra + `/><xs:assert test="` + c.test + `"/></xs:complexType></xs:element></xs:sequence></xs:complexType></xs:element></xs:schema>`
		s, err := Compile([]string{schema}, "", Version11)
		if err != nil {
			t.Fatal(err)
		}
		doc := `<root xmlns:p="urn:p"><d` + c.attr + `/></root>`
		if res, err := s.Validate(doc); err != nil || !res.Valid {
			t.Errorf("%s%s, %s: %v %v", c.typ, c.extra, doc, res, err)
		}
		if c.attr == "" {
			if res, err := s.Validate("<root><d/></root>"); err != nil || !res.Valid {
				t.Errorf("%s%s, no prefix: %v %v", c.typ, c.extra, res, err)
			}
			continue // (a prefix bound otherwise in the instance is read there)
		}
		if res, err := s.Validate(strings.Replace(doc, "urn:p", "urn:other", 1)); err != nil || res.Valid {
			t.Errorf("%s%s, another namespace: %v %v", c.typ, c.extra, res, err)
		}
	}
}

// The typed value of a union within a union is that of the basic member that takes it.
func TestAssertionNestedUnion(t *testing.T) {
	schema := `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">
<xs:simpleType name="I"><xs:union memberTypes="xs:int xs:date"/></xs:simpleType><xs:simpleType name="R"><xs:restriction base="I"><xs:pattern value=".+"/></xs:restriction></xs:simpleType>
<xs:simpleType name="O"><xs:union memberTypes="R xs:NCName"/></xs:simpleType>
<xs:element name="r"><xs:complexType><xs:attribute name="a" type="O"/><xs:attribute name="t" type="xs:NCName"/>
<xs:assert test="if (@t = 'int') then data(@a) instance of xs:int else if (@t = 'date') then data(@a) instance of xs:date else data(@a) instance of xs:NCName"/></xs:complexType></xs:element></xs:schema>`
	s, err := Compile([]string{schema}, "", Version11)
	if err != nil {
		t.Fatal(err)
	}
	for doc, want := range map[string]bool{`<r a="5" t="int"/>`: true, `<r a="2020-01-01" t="date"/>`: true, `<r a="x" t="name"/>`: true, `<r a="x" t="int"/>`: false, `<r a="5" t="date"/>`: false} {
		if res, err := s.Validate(doc); err != nil || res.Valid != want {
			t.Errorf("%s: %v %v", doc, res, err)
		}
	}
}

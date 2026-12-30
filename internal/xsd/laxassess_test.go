package xsd

import (
	"strings"
	"testing"
)

// An element that nothing declares is laxly assessed under a lax wildcard: its attributes
// and children are held against the global declarations of their names (Structures 1.1
// §3.3.4.6, 1.0 §3.3.4 "Schema-Validity Assessment (Element)" clause 2).
func TestLaxAssessment(t *testing.T) {
	const schema = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:t" xmlns:t="urn:t" elementFormDefault="qualified">
<xs:attribute name="n" type="xs:integer"/><xs:attribute name="f" type="xs:string" fixed="x"/><xs:attribute name="id" type="xs:ID"/>
<xs:element name="i" type="xs:integer"/>
<xs:element name="r"><xs:complexType><xs:sequence><xs:any processContents="lax" maxOccurs="unbounded"/></xs:sequence></xs:complexType></xs:element></xs:schema>`
	for _, c := range []struct {
		in   string
		errs int
	}{
		{`<u/>`, 0},
		{`<u n="a" t:other="b" t:n="5" t:f="x"/>`, 0},
		{`<u t:n="a"/>`, 1},
		{`<u t:f="y"/>`, 1},
		{`<u><v t:n="a"/></u>`, 1},
		{`<u><v><t:i>5</t:i></v></u>`, 0},
		{`<u t:n="a"><v t:f="y"><t:i>a</t:i><t:i>b</t:i></v><w t:n="q"/></u>`, 5},
		{`<u t:id="a"/><u t:id="b"/>`, 0},
		{`<u t:id="a"/><u t:id="a"/>`, 1},
	} {
		for _, v := range []Version{Version10, Version11} {
			s, err := Compile([]string{schema}, "", v)
			if err != nil {
				t.Fatal(err)
			}
			res, err := s.Validate(`<t:r xmlns:t="urn:t">` + c.in + `</t:r>`)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Errors) != c.errs {
				var all []string
				for _, e := range res.Errors {
					all = append(all, e.Error())
				}
				t.Errorf("%v %s: %d errors, want %d\n%s", v, c.in, len(res.Errors), c.errs, strings.Join(all, "\n"))
			}
		}
	}
}

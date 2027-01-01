package xsd

import (
	"fmt"
	"testing"
)

// TestAbstractDeclarationTakesItsName: in XSD 1.1 a particle accepts an element
// that has the name of its declaration, abstract or not (Structures 1.1 §3.9.4.3
// clause 2.3), so that a wildcard beside it does not get the element, which is
// then invalid (cvc-elt.2). In 1.0 an abstract declaration accepts none (§3.9.4).
func TestAbstractDeclarationTakesItsName(t *testing.T) {
	const schema = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:t="t" targetNamespace="t">
<xs:element name="a" abstract="true"/><xs:element name="b" substitutionGroup="t:a"/><xs:element name="c" abstract="true" substitutionGroup="t:a"/>
<xs:element name="r"><xs:complexType>%s</xs:complexType></xs:element></xs:schema>`
	open := func(mode, model string) string {
		return `<xs:openContent mode="` + mode + `"><xs:any processContents="skip"/></xs:openContent>` + model
	}
	const seq = `<xs:sequence><xs:element ref="t:a" minOccurs="0"/></xs:sequence>`
	for _, c := range []struct {
		v     Version
		model string
		kids  string
		rule  string
	}{
		{Version11, open("interleave", seq), "<t:b/>", ""},
		{Version11, open("interleave", seq), "<t:x/><t:b/><t:x/>", ""},
		{Version11, open("interleave", seq), "<t:a/>", "cvc-elt.2"},
		{Version11, open("suffix", seq), "<t:a/>", "cvc-elt.2"},
		{Version11, open("suffix", seq), "<t:c/>", "cvc-elt.2"},
		{Version11, open("suffix", seq), "<t:b/><t:a/>", ""}, // the particle has its one element
		{Version11, `<xs:sequence><xs:element ref="t:a" minOccurs="0"/><xs:any processContents="skip" minOccurs="0"/></xs:sequence>`, "<t:a/>", "cvc-elt.2"},
		{Version11, `<xs:sequence><xs:element ref="t:a" minOccurs="0"/><xs:any processContents="skip" minOccurs="0"/></xs:sequence>`, "<t:c/>", "cvc-elt.2"},
		{Version11, `<xs:choice><xs:any processContents="skip"/><xs:element ref="t:a"/></xs:choice>`, "<t:a/>", "cvc-elt.2"},
		{Version11, `<xs:all><xs:any processContents="skip"/><xs:element ref="t:a" minOccurs="0"/></xs:all>`, "<t:a/>", "cvc-complex-type.2.4"},
		{Version11, seq, "<t:a/>", "cvc-elt.2"},
		{Version10, seq, "<t:b/>", ""},
		{Version10, seq, "<t:a/>", "cvc-complex-type.2.4"},
		{Version10, seq, "<t:c/>", "cvc-complex-type.2.4"},
	} {
		sch, err := Compile([]string{fmt.Sprintf(schema, c.model)}, "", c.v)
		if err != nil {
			t.Fatalf("%s: %v", c.model, err)
		}
		res, err := sch.Validate(`<t:r xmlns:t="t">` + c.kids + `</t:r>`)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if len(res.Errors) > 0 {
			got = res.Errors[0].Code
		}
		if got != c.rule {
			t.Errorf("%v %s with %s: %q, want %q (%v)", c.v, c.model, c.kids, got, c.rule, res.Errors)
		}
	}
}

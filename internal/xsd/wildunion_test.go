package xsd

import (
	"strings"
	"testing"
)

// TestAttributeWildcardUnion10: a type derived by extension more than once unites
// the attribute wildcards of all its bases, and in XSD 1.0 each union must be
// expressible (Part 1 §3.10.6), as must be the subset a restriction asks for.
func TestAttributeWildcardUnion10(t *testing.T) {
	// B, C extends B, D derives from C: the namespaces of their xs:anyAttribute.
	for _, c := range []struct{ b, c, how, d, rule string }{
		{"u", "##other", "extension", "##local u", "cos-aw-union"},
		{"##other", "u", "extension", "##local v", "cos-aw-union"},
		{"##other", "##targetNamespace", "extension", "##local v", ""}, // not(absent) and absent: any
		{"##other", "##targetNamespace ##local", "extension", "##local v", ""},
		{"##other", "##any", "extension", "##local v", ""},
		{"u", "##local", "extension", "##other", "cos-aw-union"},
		{"u", "##local ##targetNamespace", "extension", "##other", ""},
		{"u", "v", "extension", "##other", ""},
		{"##targetNamespace", "##other", "restriction", "##other", "derivation-ok-restriction.4"}, // not(t), not(absent)
		{"##targetNamespace", "##other", "restriction", "##targetNamespace u", ""},
		{"u", "##other", "restriction", "##other", ""},
		{"##local ##targetNamespace", "##other", "restriction", "##other", ""},
	} {
		x := `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:t="t" targetNamespace="t">
<xs:complexType name="B"><xs:anyAttribute namespace="` + c.b + `"/></xs:complexType>
<xs:complexType name="C"><xs:complexContent><xs:extension base="t:B"><xs:anyAttribute namespace="` + c.c + `"/></xs:extension></xs:complexContent></xs:complexType>
<xs:complexType name="D"><xs:complexContent><xs:` + c.how + ` base="t:C"><xs:anyAttribute namespace="` + c.d + `"/></xs:` + c.how + `></xs:complexContent></xs:complexType></xs:schema>`
		_, err := Compile([]string{x}, "", Version10)
		got := ""
		if e, ok := err.(*Error); ok {
			got = e.Code
		} else if err != nil {
			got = err.Error()
		}
		if got != c.rule {
			t.Errorf("%s | %s, %s %s: %q, want %q (%v)", c.b, c.c, c.how, c.d, got, c.rule, err)
		}
		if _, err := Compile([]string{x}, "", Version11); err != nil && !strings.Contains(c.how, "restriction") {
			t.Errorf("%s | %s | %s in 1.1: %v", c.b, c.c, c.d, err) // which can express every union
		}
	}
}

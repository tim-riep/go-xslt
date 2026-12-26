package xsd_test

import (
	"testing"

	"github.com/tim-riep/go-xslt/xsd"
)

// xs:assert is a component of XSD 1.1 (Part 1 §3.13); a 1.0 schema
// has none.
func TestCompileVersion(t *testing.T) {
	const s = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="a"><xs:complexType><xs:attribute name="k"/><xs:assert test="@k"/></xs:complexType></xs:element></xs:schema>`
	for v, want := range map[xsd.Version]bool{xsd.V11: true, xsd.V10: false} {
		sch, diags := xsd.Compile(xsd.Request{Schemas: []string{s}, Version: v})
		if (sch != nil) != want || (len(diags) == 0) != want {
			t.Errorf("version %q: %v", v, diags)
		}
	}
}

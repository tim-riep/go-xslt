package xsd_test

import (
	"testing"

	"github.com/tim-riep/go-xslt/xsd"
)

// Request.Version selects the version of the language: xs:assert is an element
// of XSD 1.1 only, and 1.0 is the default.
func TestCompileVersionRules(t *testing.T) {
	const schema = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="e"><xs:complexType><xs:attribute name="a"/><xs:assert test="@a"/></xs:complexType></xs:element></xs:schema>`
	s, diags := xsd.Compile(xsd.Request{Schemas: []string{schema}, Version: xsd.V11})
	if s == nil || len(diags) != 0 {
		t.Errorf("1.1: %v", diags)
	}
	s, diags = xsd.Compile(xsd.Request{Schemas: []string{schema}})
	if s != nil || len(diags) == 0 {
		t.Error("xs:assert in a schema of 1.0")
	}
}

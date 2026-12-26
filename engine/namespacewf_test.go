package engine_test

import (
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

// A document that is not namespace-well-formed is refused by every entry
// point, with its position.
func TestNamespaceWellFormedSources(t *testing.T) {
	const (
		sheet = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:template match="/">ok</xsl:template></xsl:stylesheet>`
		xsd   = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="a"><xs:complexType><xs:anyAttribute processContents="lax"/></xs:complexType></xs:element></xs:schema>`
	)
	compiled, res := engine.Compile(engine.Request{Stylesheet: sheet})
	if compiled == nil {
		t.Fatal(res)
	}
	schema, diags := engine.CompileSchema(engine.ValidateRequest{Schemas: []string{xsd}})
	if schema == nil {
		t.Fatal(diags)
	}
	entries := map[string]func(src string) []engine.Diagnostic{
		"Transform": func(src string) []engine.Diagnostic {
			return engine.Transform(engine.Request{Stylesheet: sheet, Source: src}).Diagnostics
		},
		"Stylesheet.Transform": func(src string) []engine.Diagnostic {
			return compiled.Transform(engine.TransformRequest{Source: src}).Diagnostics
		},
		"EvalXPath": func(src string) []engine.Diagnostic {
			return engine.EvalXPath(engine.XPathRequest{Expression: "1", Source: src}).Diagnostics
		},
		"Schema.Validate": func(src string) []engine.Diagnostic {
			return schema.Validate(engine.InstanceRequest{Instance: src}).Diagnostics
		},
	}
	for name, run := range entries {
		if d := run("<a b='1'/>"); len(d) != 0 {
			t.Errorf("%s: a well-formed document: %+v", name, d)
		}
		for _, c := range []struct {
			src, msg string
			col      int
		}{
			{"\n<x:a/>", "prefix x is not declared", 1},
			{"\n <a x:b='1'/>", "prefix x is not declared", 2},
			{"\n <a b='1' b='2'/>", "attribute b appears twice", 2},
		} {
			d := run(c.src)
			if len(d) != 1 || d[0].Line != 2 || d[0].Col != c.col || !strings.Contains(d[0].Message, c.msg) {
				t.Errorf("%s: %q: want %q at 2:%d, got %+v", name, c.src, c.msg, c.col, d)
			}
		}
	}
	if s, d := engine.CompileSchema(engine.ValidateRequest{Schemas: []string{"<x:schema/>"}}); s != nil || len(d) == 0 || !strings.Contains(d[0].Message, "not declared") {
		t.Errorf("schema: %+v", d)
	}
	if s, d := engine.Compile(engine.Request{Stylesheet: "\n<x:stylesheet version='3.0'/>"}); s != nil || len(d) == 0 || d[0].Line != 2 {
		t.Errorf("stylesheet: %+v", d)
	}
}

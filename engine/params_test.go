package engine_test

import (
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

// The host names a parameter by its local name or by its expanded name, and a value
// for a static one counts in use-when, in shadow attributes and at run time.
func TestParameterNames(t *testing.T) {
	const sheet = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:p="urn:p" xmlns:q="urn:q">
<xsl:param name="s" static="yes" select="1"/><xsl:param name="p:s" static="yes" select="1"/>
<xsl:param name="p:a" select="1"/><xsl:param name="q:a" select="1"/><xsl:param name="a" select="1"/><xsl:output method="text"/>
<xsl:template name="t"><xsl:value-of select="$s, $p:s, $p:a, $q:a, $a"/><xsl:text use-when="$s = 5"> five</xsl:text><xsl:text use-when="$p:s = 5"> p:five</xsl:text>
<xsl:value-of _select="'{$s}'"/></xsl:template></xsl:stylesheet>`
	type m = map[string]string
	for _, c := range []struct {
		params, exprs m
		want          string
	}{
		{nil, nil, "1 1 1 1 11"},
		{m{"a": "2"}, nil, "1 1 2 2 21"},
		{m{"{urn:p}a": "2"}, nil, "1 1 2 1 11"},
		{m{"Q{urn:q}a": "2", "{}a": "3"}, nil, "1 1 1 2 31"},
		{m{"a": "2", "{urn:q}a": "it's"}, nil, "1 1 2 it's 21"},
		{nil, m{"{urn:p}a": "6*7", "a": "0"}, "1 1 42 0 01"},
		{m{"s": "5"}, nil, "5 5 1 1 1 five p:five5"},
		{m{"{}s": "5"}, nil, "5 1 1 1 1 five5"},
		{nil, m{"{urn:p}s": "2+3"}, "1 5 1 1 1 p:five1"},
		{m{"{urn:x}a": "2"}, nil, "1 1 1 1 11"},
	} {
		req := engine.Request{Stylesheet: sheet, InitialTemplate: "t", Params: c.params, ParamExprs: c.exprs}
		if r := engine.Transform(req); r.HasErrors() || r.Output != c.want {
			t.Errorf("%v %v: %q %v, want %q", c.params, c.exprs, r.Output, r.Diagnostics, c.want)
		}
		ss, diags := engine.Compile(req)
		if ss == nil {
			t.Fatal(diags)
		}
		if r := ss.Transform(engine.TransformRequest{InitialTemplate: "t", Params: c.params, ParamExprs: c.exprs}); r.Output != c.want {
			t.Errorf("compiled, %v %v: %q %v, want %q", c.params, c.exprs, r.Output, r.Diagnostics, c.want)
		}
	}
	r := engine.Transform(engine.Request{Stylesheet: `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema">
<xsl:param name="s" static="yes" as="xs:integer" select="1"/><xsl:template name="t"/></xsl:stylesheet>`, InitialTemplate: "t", Params: m{"s": "x"}})
	if len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "XTTE0590" {
		t.Errorf("a value of the wrong type: %v", r.Diagnostics)
	}
}

package xslt

import (
	"strings"
	"testing"
)

// TestConventionalFunctionPrefixes: a prefix such as math: or map: means the
// namespace it is bound to (XPath 3.1 §2.1.1, statically known namespaces); what it
// usually stands for counts only where nothing binds it.
func TestConventionalFunctionPrefixes(t *testing.T) {
	const own = `<xsl:function name="math:sqrt"><xsl:param name="x"/>mine</xsl:function>
<xsl:function name="map:size"><xsl:param name="x"/>mine</xsl:function>
<xsl:function name="fn:abs"><xsl:param name="x"/>mine</xsl:function>
<xsl:function name="array:size" visibility="public"><xsl:param name="x"/>mine</xsl:function>`
	run := func(head, expr string) string {
		sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"
 xmlns:xs="http://www.w3.org/2001/XMLSchema" ` + head + `<xsl:output method="text"/>` + `<xsl:template match="/"><xsl:value-of select="` + expr + `"/></xsl:template></xsl:stylesheet>`
		out, err := specRun(sheet, "<z/>")
		if err != nil {
			return err.Error()
		}
		return out
	}
	bound := `xmlns:math="urn:my" xmlns:map="urn:map" xmlns:fn="urn:fn" xmlns:array="urn:array">` + own
	for expr, want := range map[string]string{
		"math:sqrt(4)":          "mine",
		"map:size(4)":           "mine",
		"fn:abs(-4)":            "mine",
		"abs(-4)":               "4",
		"math:sqrt#1(4)":        "mine",
		"fn:abs#1(-1)":          "mine",
		"-4 => fn:abs()":        "mine",
		"math:sqrt(?)(4)":       "mine",
		"for-each(4, fn:abs#1)": "mine",
		"if (map:size(1) = 'mine') then 1 else 2":               "1",
		"function-lookup(xs:QName('map:size'), 1)(3)":           "mine",
		"namespace-uri-from-QName(xs:QName('map:x'))":           "urn:map",
		"namespace-uri-from-QName('map:x' cast as xs:QName)":    "urn:map",
		"Q{http://www.w3.org/2005/xpath-functions/math}sqrt(4)": "2",
		"math:sin(4)": "XPST0017",
	} {
		if got := run(bound, expr); got != want && (len(want) < 8 || !strings.Contains(got, want)) {
			t.Errorf("%s: %q, want %s", expr, got, want)
		}
	}
	for expr, want := range map[string]string{
		"math:sqrt(4)":      "2",
		"map:size(map{})":   "0",
		"fn:abs#1(-1)":      "1",
		"array:size([1,2])": "2",
	} {
		if got := run(">", expr); got != want {
			t.Errorf("%s, nothing bound: %q, want %s", expr, got, want)
		}
	}
	if got := run(`xmlns:math="http://exslt.org/math">`, "math:sqrt(4)"); !strings.Contains(got, "XPST0017") {
		t.Errorf("math bound to a namespace without functions: %q", got)
	}
	// Bound to another one of the standard namespaces.
	if got := run(`xmlns:math="http://www.w3.org/2005/xpath-functions/map">`, "math:size(map{1: 2})"); got != "1" {
		t.Errorf("math bound to the namespace of map functions: %q", got)
	}
}

// TestAvailabilityOfUnprefixedNames: element-available and type-available take an
// unprefixed name in the default namespace (XSLT 3.0 §24.2.2, §24.3.1), without white
// space around it; document() atomizes what is no node.
func TestAvailabilityOfUnprefixedNames(t *testing.T) {
	for _, c := range [][3]string{
		{"", "element-available('if')", "false"},
		{`xmlns="http://www.w3.org/1999/XSL/Transform"`, "element-available('if')", "true"},
		{"", "element-available(' xsl:if ')", "true"},
		{"", "element-available('xsl:merge-source')", "true"},
		{"", "element-available('xsl:import-schema')", "false"},
		{"", "type-available('integer')", "false"},
		{`xmlns="http://www.w3.org/2001/XMLSchema"`, "type-available('integer')", "true"},
		{"", "system-property(' xsl:version ')", "3.0"},
		{"", "document(map{})", "FOTY0013"},
		{"", "count(document([]))", "0"},
		{"", "accumulator-before('u:x')", "XTDE3340"},
	} {
		static := ""
		if strings.HasSuffix(c[2], "e") { // the same in a static expression
			static = `<xsl:value-of select="'!'" use-when="` + c[1] + ` != ` + c[2] + `()"/>`
		}
		out, err := specRun(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" `+c[0]+
			`><xsl:output method="text"/><xsl:template match="/"><xsl:value-of select="`+c[1]+`"/>`+static+`</xsl:template></xsl:stylesheet>`, "<z/>")
		if err != nil {
			out = err.Error()
		}
		if out != c[2] && !(len(c[2]) == 8 && strings.Contains(out, c[2])) {
			t.Errorf("%s with %s: %q, want %s", c[1], c[0], out, c[2])
		}
	}
}

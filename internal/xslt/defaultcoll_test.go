package xslt

import "testing"

// TestDefaultCollationEverywhere: every function with an optional collation takes
// the default one of the static context (F&O 3.1 §5.3.5), and fn:default-collation
// names it (XSLT 3.0 §5.1.1.2).
func TestDefaultCollationEverywhere(t *testing.T) {
	const ci = "http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive"
	for _, c := range [][2]string{
		{`default-collation()`, ci},
		{`sort(('b','A','a','B'))`, "A a b B"},
		{`sort(('b','A','a','B'), ())`, "A a b B"},
		{`sort(('b','A','a','B'), 'http://www.w3.org/2005/xpath-functions/collation/codepoint')`, "A B a b"},
		{`array:sort(['b','A','a','B'])`, "A a b B"},
		{`contains-token('A b', 'a')`, "true"},
		{`collation-key('a') = collation-key('A')`, "true"},
		{`compare('a', 'A')`, "0"},
		{`index-of(('a','B'), 'b')`, "2"},
		{`contains('xAy', 'ay')`, "true"},
		{`max(('a','B','b'))`, "B"},
		{`distinct-values(('a','A'))`, "a"},
		{`deep-equal('a', 'A')`, "true"},
		{`map:contains(map{'a':1}, 'A')`, "false"},
	} {
		sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:array="http://www.w3.org/2005/xpath-functions/array" xmlns:map="http://www.w3.org/2005/xpath-functions/map" default-collation="urn:unknown ` + ci + `">
			<xsl:output method="text"/><xsl:template match="/"><xsl:value-of select="` + c[0] + `"/></xsl:template></xsl:stylesheet>`
		if got := crRun(t, sheet, `<a/>`, false); got != c[1] {
			t.Errorf("%s: %q, want %q", c[0], got, c[1])
		}
	}
}

// TestFirstItemUnder10: 1.0 behavior keeps the first item of an attribute value
// template and of xsl:value-of, an array counting by its members, and changes
// nothing about a text value template (XSLT 3.0 §5.6.1). The value of an
// xsl:namespace is simple content like any other (§5.7.2).
func TestFirstItemUnder10(t *testing.T) {
	sheet := `<xsl:stylesheet version="1.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output omit-xml-declaration="yes"/>
		<xsl:template match="/"><r a="{[5, 6]}" b="{(7, 8)}" xsl:expand-text="yes"><xsl:namespace name="n" select="'x', 'y'"/>{(1, 2)}|<xsl:value-of select="[3, 4]"/></r></xsl:template></xsl:stylesheet>`
	if got, want := crRun(t, sheet, `<a/>`, true), `<r xmlns:n="x y" a="5" b="7">1 2|3</r>`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// The first item is the first of the sequence, not of the document: reverse()
// and sort() give nodes in an order of their own.
func TestFirstItemOfOrderedNodes(t *testing.T) {
	sheet := `<xsl:stylesheet version="1.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output omit-xml-declaration="yes"/>
		<xsl:template match="/"><r a="{reverse(//b/@x)}" b="{sort(//b/@x)}" c="{(//b/@y, //b/@x)}"><xsl:value-of select="reverse(//b)"/>|<xsl:value-of select="name((//b/@y, //b/@x))"/>|<xsl:value-of select="reverse(//b)/@x"/>|<xsl:value-of select="concat(sort(//b/@x), '')"/></r></xsl:template></xsl:stylesheet>`
	if got, want := crRun(t, sheet, `<a><b x="q">1</b><b x="p" y="7">2</b></a>`, true), `<r a="p" b="p" c="7">2|y|q|p</r>`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

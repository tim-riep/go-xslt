package xslt

import (
	"strings"
	"testing"
)

// Maps, arrays and functions in places where most items are nodes and strings
// (XSLT 3.0 §5.7.1, §5.7.2, §6.7, §11.9.1; Serialization 3.1 §2).
func TestItemsThatAreNoNodes(t *testing.T) {
	const h = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output omit-xml-declaration="yes" OUT/>
		<xsl:mode name="sc" on-no-match="shallow-copy"/><xsl:mode name="dc" on-no-match="deep-copy"/><xsl:template match="/">`
	const e = `</xsl:template></xsl:stylesheet>`
	for _, c := range []struct{ out, body, want string }{
		// Simple content atomizes an array and has no string for a function.
		{"", `<e><xsl:attribute name="w"><xsl:sequence select="[1, 2], 3"/></xsl:attribute></e>`, `<e w="123"/>`},
		{"", `<e><xsl:attribute name="w" separator="-"><xsl:sequence select="[1, (2, 3)], 'x'"/></xsl:attribute></e>`, `<e w="1-2-3-x"/>`},
		{"", `<xsl:comment><xsl:sequence select="[1, 2]"/></xsl:comment>`, `<!--1 2-->`},
		{"", `<e><xsl:attribute name="w"><xsl:sequence select="map{'k': 1}"/></xsl:attribute></e>`, "FOTY0013"},
		{"", `<xsl:value-of><xsl:sequence select="[1, upper-case#1]"/></xsl:value-of>`, "FOTY0013"},
		// xsl:copy returns such an item as it is.
		{"", `<xsl:variable name="v" as="item()*"><xsl:for-each select="map{'k': 5}, [6]"><xsl:copy>no</xsl:copy></xsl:for-each></xsl:variable><e a="{$v[1]?k, $v[2]?1}"/>`, `<e a="5 6"/>`},
		{"", `<e><xsl:for-each select="[1, 2]"><xsl:copy/></xsl:for-each><xsl:copy select="[3, 4]"/></e>`, `<e>1 2 3 4</e>`},
		{"", `<e><xsl:for-each select="map{}"><xsl:copy/></xsl:for-each></e>`, "XTDE0450"},
		// So do the built-in rules that copy.
		{"", `<e><xsl:apply-templates select="[1, 2]" mode="sc"/></e>`, `<e>1 2</e>`},
		{"", `<e><xsl:apply-templates select="[1, 2]" mode="dc"/></e>`, `<e>1 2</e>`},
		{"", `<e><xsl:apply-templates select="map{}" mode="sc"/></e>`, "XTDE0450"},
		{"", `<e><xsl:apply-templates select="map{}" mode="dc"/></e>`, "XTDE0450"},
		{"", `<xsl:variable name="v" as="item()*"><xsl:apply-templates select="map{'k': 5}" mode="sc"/><xsl:apply-templates select="map{'k': 6}" mode="dc"/></xsl:variable><e a="{$v?k}"/>`, `<e a="5 6"/>`},
		// A result with an item-separator is a tree like any other.
		{`item-separator="|"`, `<xsl:sequence select="[1, 2], 3"/>`, `1|2|3`},
		{`item-separator="|" method="text"`, `<xsl:sequence select="[1, 2], 3"/>`, `1|2|3`},
		{`item-separator="|"`, `<xsl:sequence select="1, map{'k': 1}"/>`, "SENR0001"},
		{`method="json" item-separator="|"`, `<xsl:sequence select="[1, 2]"/>`, `[1,2]`},
		// A function has no string value, given or not.
		{"", `<xsl:for-each select="map{}"><xsl:value-of select="string()"/></xsl:for-each>`, "FOTY0014"},
		{"", `<xsl:for-each select="[1]"><xsl:value-of select="string-length()"/></xsl:for-each>`, "FOTY0014"},
		{"", `<xsl:for-each select="upper-case#1"><xsl:value-of select="normalize-space()"/></xsl:for-each>`, "FOTY0014"},
		// xsl:number counts any node, also one without a parent.
		{"", `<xsl:variable name="v" as="text()">t</xsl:variable><xsl:for-each select="$v"><xsl:number/></xsl:for-each>`, `1`},
		{"", `<xsl:variable name="v" as="element()"><e xmlns:n="u"/></xsl:variable><xsl:for-each select="$v/namespace::n"><xsl:number level="any"/></xsl:for-each>`, `1`},
		{"", `<xsl:for-each select="1"><xsl:number/></xsl:for-each>`, "XTTE0990"},
		{"", `<xsl:for-each select="[1]"><xsl:number/></xsl:for-each>`, "XTTE0990"},
		{"", `<xsl:variable name="v" as="item()*"><xsl:number level="multiple" count="x"/></xsl:variable><e n="{count($v)}"/>`, `<e n="1"/>`},
	} {
		crCheck(t, c.out+" "+c.body, crRun(t, strings.Replace(h, "OUT", c.out, 1)+c.body+e, `<a/>`, false), c.want)
	}
}

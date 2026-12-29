package xslt

import (
	"strings"
	"testing"
)

// TestTextBodiesMatchTree compares the string of a body that makes only text,
// put together without a tree, with that of the general way.
func TestTextBodiesMatchTree(t *testing.T) {
	parts := []string{
		`abc`, `<xsl:text>x</xsl:text>`, `<xsl:text/>`, `<xsl:value-of select="@id"/>`, `<xsl:value-of select="*, @id"/>`,
		`<xsl:value-of select="()"/>`, `<xsl:value-of select="1 to 3" separator="{@s}"/>`,
		`<xsl:variable name="v" select="@id"/><xsl:value-of select="$v, $v"/>`,
		`<xsl:if test="@id = 1">one<xsl:value-of select="."/></xsl:if>`,
		`<xsl:choose><xsl:when test="@id = 2"/><xsl:when test="@id = 3">3<xsl:text> </xsl:text></xsl:when><xsl:otherwise>o<xsl:if test="*">c</xsl:if></xsl:otherwise></xsl:choose>`,
		`<xsl:value-of select="text()"/>`, `<xsl:value-of select="1 div @z"/>`, `<xsl:value-of select="xs:integer('a')"/>`, `<xsl:value-of select="map{}"/>`,
		`<xsl:sequence select="@id"/>`, `<xsl:value-of select="'&lt;'" disable-output-escaping="yes"/>`,
	}
	holders := []string{
		`<e><xsl:attribute name="a">BODY</xsl:attribute></e>`, `<e><xsl:attribute name="a" separator="-">BODY</xsl:attribute></e>`,
		`<xsl:comment>BODY</xsl:comment>`, `<xsl:value-of>BODY</xsl:value-of>`, `<xsl:value-of separator=",">BODY</xsl:value-of>`,
		`<xsl:processing-instruction name="p">BODY</xsl:processing-instruction>`,
		`<xsl:variable name="q" as="xs:string">BODY</xsl:variable><xsl:value-of select="$q"/>`,
		`<xsl:variable name="q">BODY</xsl:variable><q n="{count($q/node())}" u="{count($q/..)}" d="{$q instance of document-node()}" o="{$q &lt;&lt; $q/text()[1]}" b="{base-uri($q) = base-uri($q/text()[1])}"><xsl:copy-of select="$q"/></q>`,
	}
	src := `<r><i id="1" s="," z="4">t<b>u</b>v</i><i id="2" s="" z="1"/><i id="3" s=" " z="2"><b/></i></r>`
	for _, holder := range holders {
		for _, a := range parts {
			for _, b := range parts {
				sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" exclude-result-prefixes="xs">
				<xsl:template match="/"><o><xsl:for-each select="r/i"><xsl:try>` + strings.Replace(holder, "BODY", a+strings.ReplaceAll(b, `"v"`, `"v"`), 1) + `<xsl:catch select="'error', local-name-from-QName($err:code)" xmlns:err="http://www.w3.org/2005/xqt-errors"/></xsl:try></xsl:for-each></o></xsl:template></xsl:stylesheet>`
				got, err := mtERun(t, sheet, src)
				disableValueBody = true
				want, err2 := mtERun(t, sheet, src)
				disableValueBody = false
				if got != want || (err == nil) != (err2 == nil) {
					t.Fatalf("%s with %s%s:\n got %s %v\nwant %s %v", holder, a, b, got, err, want, err2)
				}
			}
		}
	}
}

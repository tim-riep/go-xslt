package xslt

import "testing"

// What the stylesheet tree looks like before it is compiled (§4.3), and what
// a variable nobody reads may contain.
func TestCoreStylesheetText(t *testing.T) {
	coreRun(t, []coreCase{
		{body: `<e xml:space="preserve"><xsl:choose> <xsl:when test="true()">a</xsl:when> </xsl:choose></e>`, want: `<e xml:space="preserve">a</e>`},
		{body: `<xsl:template match="/" xml:space="preserve"> <!-- c --><?p?> <xsl:param name="p" select="1"/><xsl:value-of select="$p"/> </xsl:template>`, want: "1 "},
		{body: `<e><xsl:for-each select="1 to 2" xml:space="preserve"> <!-- c --> <xsl:sort select="-."/>,<xsl:value-of select="."/></xsl:for-each></e>`, want: "<e>,2,1</e>"},
		{body: `<xsl:try xml:space="preserve"><xsl:sequence select="error()"/><xsl:catch>c</xsl:catch> <!-- c --> </xsl:try>`, want: "c"},
		// The error in a variable's content stays an error or is never looked
		// at, but a name nothing declares is reported (XPath 3.1 §2.3.1).
		{body: `<xsl:variable name="p" select="1"/><xsl:variable name="q"><a expand-text="yes">{$p} { $Q{}p }<b>{$p}</b></a><xsl:value-of select="$p"/></xsl:variable><xsl:variable name="r" select="$Q{}p"/>ok`, want: "ok"},
		{body: `<xsl:variable name="q"><a xsl:expand-text="yes"><b>{$none}</b></a></xsl:variable>ok`, code: "XPST0008"},
		{body: `<xsl:sequence><xsl:value-of select="1 +"/></xsl:sequence>`, code: "XPST0003"},
		// §27.1: [xsl:]type is for a schema-aware processor.
		{body: `<xsl:copy type="xs:date"/>`, code: "XTSE1660"},
		{body: `<xsl:copy-of select="." type="xs:date"/>`, code: "XTSE1660"},
		{body: `<e><xsl:attribute name="a" type="xs:date"/></e>`, code: "XTSE1660"},
		{body: `<xsl:document type="xs:date"/>`, code: "XTSE1660"},
		{body: `<xsl:param name="p" select="$p"/><xsl:template match="/"/>`, code: "XPST0008"},
		{body: `<xsl:function name="f:f" xmlns:f="urn:f"><xsl:param name="a" as="xs:none"/></xsl:function><xsl:template match="/"/>`, code: "XPST0051"},
		// §3.3, §13: a literal result element has no xsl:sort or xsl:with-param.
		{body: `<e><xsl:sort select="1"/></e>`, code: "XTSE0010"},
		{body: `<e>1<xsl:with-param name="a"/></e>`, code: "XTSE0010"},
		{body: `<x:e xmlns:x="urn:x" xsl:extension-element-prefixes="x"><xsl:sort/><xsl:with-param name="a"/><xsl:fallback>1</xsl:fallback></x:e>`, want: "1"},
		{body: `<e xsl:extension-element-prefixes="#default"/>`, code: "XTSE1430"},
		{body: `<e xmlns="urn:e" xsl:extension-element-prefixes="#default"/>`, code: "XTDE1450"},
		{body: `<xsl:text extension-element-prefixes="#default"/>`, code: "XTSE1430"},
		{body: `<e xsl:extension-element-prefixes="xs"/>`, code: "XTSE0085"},
		{body: `<xsl:text extension-element-prefixes="xs"/>`, code: "XTSE0085"},
		{body: `<e xsl:extension-element-prefixes="none"/>`, code: "XTSE1430"},
		{body: `<xsl:text extension-element-prefixes="none"/>`, code: "XTSE1430"},
	})
}

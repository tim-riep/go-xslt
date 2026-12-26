package xslt

import "testing"

// Former BUG: entries, now checked against the REC.
func TestSpecFixedBugs(t *testing.T) {
	specRunAll(t, "", []specCase{
		// §23.2: a failed assertion is xsl:message terminate="yes" with a code of
		// its own, and an error in its test makes it fail.
		{name: "assert caught by its own code", want: `X1 m:X1 <b>v</b>`, sheet: `
<xsl:template match="/"><xsl:variable name="r" as="item()*"><xsl:try><xsl:assert test="false()" error-code="{'m'}:X1" xmlns:m="urn:m"><b>v</b></xsl:assert>
<xsl:catch errors="n:X1" xmlns:n="urn:m" xmlns:err="http://www.w3.org/2005/xqt-errors"><xsl:sequence select="local-name-from-QName($err:code), string($err:code), serialize($err:value)"/></xsl:catch></xsl:try></xsl:variable><xsl:value-of select="$r[1], $r[2], replace($r[3], '(b) [^&gt;]*', '$1')"/></xsl:template>`},
		{name: "assert whose test is an error", want: "XTMM9001", sheet: `
<xsl:template match="/"><xsl:try><xsl:assert test="1 idiv 0"/><xsl:catch errors="err:XTMM9001" xmlns:err="http://www.w3.org/2005/xqt-errors"><xsl:value-of select="local-name-from-QName($err:code)"/></xsl:catch></xsl:try></xsl:template>`},
		// Errors whose code or time the specification names.
		{name: "@as that is no sequence type", code: "XPST0003", sheet: `
<xsl:template match="/">x<xsl:if test="false()"><xsl:variable name="v" as="function(xs:integer)"/></xsl:if></xsl:template>`},
		{name: "@as with an unknown type", code: "XPST0051", sheet: `
<xsl:template match="/">x</xsl:template><xsl:template name="u" as="xs:nosuch"/>`},
		{name: "@as with an unbound prefix", code: "XPST0081", sheet: `
<xsl:template match="/">x</xsl:template><xsl:template name="u" as="nope:date"/>`},
		{name: "@as with another prefix for the XML Schema namespace", want: "1", sheet: `
<xsl:template match="/"><xsl:variable name="v" as="xsd:anyAtomicType" xmlns:xsd="http://www.w3.org/2001/XMLSchema" select="1"/><xsl:value-of select="$v"/></xsl:template>`},
		{name: "abstract mode", code: "XTSE0020", sheet: `
<xsl:mode name="m" visibility="abstract"/><xsl:template match="/">x</xsl:template>`},
		{name: "result-document in a sort key", code: "XTDE1480", sheet: `
<xsl:template match="/"><xsl:perform-sort select="1 to 2"><xsl:sort><xsl:result-document href="o{.}">1</xsl:result-document></xsl:sort></xsl:perform-sort></xsl:template>`},
		{name: "pattern with a PI name that is no NCName", code: "XTSE0340", sheet: `
<xsl:template match="processing-instruction(a:b)">x</xsl:template>`},
		{name: "relative reference in a parentless node", code: "XTDE1162", sheet: `
<xsl:template match="/"><xsl:variable name="t" as="text()"><xsl:text>a.xml</xsl:text></xsl:variable><xsl:copy-of select="document($t)"/></xsl:template>`},
		{name: "required parameter with content", code: "XTSE0010", sheet: `
<xsl:template match="/"><xsl:call-template name="t"><xsl:with-param name="p" select="1"/></xsl:call-template></xsl:template>
<xsl:template name="t"><xsl:param name="p" required="yes">x</xsl:param></xsl:template>`},
		{name: "sort-before-merge vocabulary", code: "XTSE0020", sheet: `
<xsl:template match="/"><xsl:merge><xsl:merge-source select="()" sort-before-merge="maybe"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-action/></xsl:merge></xsl:template>`},
		{name: "context-item of a rule", code: "XTSE0020", sheet: `
<xsl:template match="/"><xsl:context-item use="absent"/>x</xsl:template>`},
		{name: "context-item required in a rule", want: "x", sheet: `
<xsl:template match="/"><xsl:context-item use="required"/>x</xsl:template>`},
		{name: "implicitly mandatory iterate parameter", code: "XTSE3520", sheet: `
<xsl:template match="/"><xsl:iterate select="()"><xsl:param name="p" as="xs:integer"/></xsl:iterate></xsl:template>`},
		{name: "iterate parameter that may be empty", want: "", sheet: `
<xsl:template match="/"><xsl:iterate select="()"><xsl:param name="p" as="xs:integer?"/></xsl:iterate></xsl:template>`},
		{name: "namespace-alias without a prefix", code: "XTSE0010", sheet: `
<xsl:namespace-alias result-prefix="xsl"/><xsl:template match="/">x</xsl:template>`},
		{name: "reserved extension namespace", code: "XTSE0085", sheet: `
<xsl:template match="/"><xsl:sequence select="1" extension-element-prefixes="xs"/></xsl:template>`},
		{name: "function with an unbound prefix", code: "XPST0081", sheet: `
<xsl:template match="/"><xsl:value-of select="nope:f()"/></xsl:template>`},
		{name: "year out of range", code: "FODT0001", sheet: `
<xsl:template match="/"><xsl:value-of select="xs:date(concat('99999999999', '-01-01'))"/></xsl:template>`},
		// §5.3.4: the global context item must match
		// xsl:global-context-item/@as (XTTE0590), whichever entry point runs.
		{name: "global-context-item via TransformFull", code: "XTTE0590", sheet: `
<xsl:global-context-item as="element()"/><xsl:template match="/">x</xsl:template>`},
		{name: "global-context-item matching via TransformFull", want: "x", sheet: `
<xsl:global-context-item as="document-node()"/><xsl:template match="/">x</xsl:template>`},
		// §11.9.1: xsl:copy of a namespace node returns a copy of it.
		{name: "copy namespace node", src: `<p:a xmlns:p="urn:p" xmlns:q="urn:q"/>`, want: `<e xmlns:q="urn:q"/>`, sheet: specXML(`
<xsl:template match="/*"><e><xsl:for-each select="namespace::q"><xsl:copy/></xsl:for-each></e></xsl:template>`)},
		// §11.3: "If the attribute is in a non-null namespace and no prefix is
		// specified, then the namespace fixup process will invent a prefix."
		{name: "attribute prefix fixup", want: `true`, sheet: `
<xsl:template match="/"><xsl:variable name="e"><e><xsl:attribute name="a" namespace="urn:x">v</xsl:attribute></e></xsl:variable><xsl:value-of select="contains(name($e/e/@*), ':')"/></xsl:template>`},
		{name: "attribute prefix fixup reuses a bound prefix", want: `x:a`, sheet: `
<xsl:template match="/"><xsl:variable name="e"><e xmlns:x="urn:x"><xsl:attribute name="a" namespace="urn:x">v</xsl:attribute></e></xsl:variable><xsl:value-of select="name($e/e/@*)"/></xsl:template>`},
		{name: "evaluate syntax error", code: "XTDE3160", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'1 +'"/></xsl:template>`},
		{name: "result-document escape-uri-attributes AVT", code: "SEPM0016", sheet: `
<xsl:template match="/"><xsl:result-document href="a" escape-uri-attributes="{'sometimes'}">1</xsl:result-document></xsl:template>`},
		{name: "unknown instruction", code: "XTSE0010", sheet: `
<xsl:template match="/"><xsl:future-thing><xsl:fallback>fb</xsl:fallback></xsl:future-thing></xsl:template>`},
		{name: "required stylesheet parameter", code: "XTDE0050", sheet: `
<xsl:param name="p" required="yes"/>
<xsl:template match="/"><xsl:value-of select="$p"/></xsl:template>`},
		{name: "attribute after child", code: "XTDE0410", sheet: specXML(`
<xsl:template match="/"><e><c/><xsl:attribute name="a">v</xsl:attribute></e></xsl:template>`)},
		{name: "strip-space invalid name test", code: "XTSE0020", sheet: `<xsl:strip-space elements="1bad"/><xsl:template match="/">x</xsl:template>`},
		{name: "unknown function", code: "XPST0017", sheet: `<xsl:template match="/"><xsl:value-of select="f:nope()"/></xsl:template>`},
		{name: "result-document encoding AVT", want: `<?xml version="1.0" encoding="iso-8859-1"?><e/>`, sheet: specXML(`
<xsl:param name="enc" select="'iso-8859-1'"/>
<xsl:template match="/"><xsl:result-document encoding="{$enc}" omit-xml-declaration="no"><e/></xsl:result-document></xsl:template>`)},
		{name: "result-document takes back a yes of xsl:output", want: `<?xml version="1.0" encoding="UTF-8"?><e><f/></e>`, sheet: `<xsl:output omit-xml-declaration="yes" indent="yes"/>
<xsl:template match="/"><xsl:result-document method="xml" omit-xml-declaration="no" indent="no"><e><f/></e></xsl:result-document></xsl:template>`},
		{name: "text as the result of a typed function", code: "XTTE0780", sheet: `<xsl:function name="f:a" as="xs:integer">x</xsl:function><xsl:template match="/"><xsl:value-of select="f:a()"/></xsl:template>`},
		{name: "strip-space with Q{uri}*", src: `<a xmlns="urn:a"> <b/> </a>`, want: "0", sheet: `
<xsl:strip-space elements="Q{urn:a}*"/><xsl:template match="/"><xsl:value-of select="count(*/text())"/></xsl:template>`},
		{name: "undeclared variable in xsl:evaluate", code: "XTDE3160", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'$nope'"/></xsl:template>`},
		{name: "unknown function in xsl:evaluate", code: "XTDE3160", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'nope()'"/></xsl:template>`},
		{name: "syntax error in a select", code: "XPST0003", sheet: `<xsl:template match="/"><xsl:value-of select="1 +"/></xsl:template>`},
		{name: "operator names as element names", src: `<div><eq/></div>`, want: "true 1 0", sheet: `
<xsl:template match="/div"><xsl:value-of select="every $x in eq satisfies eq, if (eq) then count(eq) else 7, count(for $x in div return div)"/></xsl:template>`},
	})
}

package xslt

import "testing"

// A local variable is seen by what follows it in its own sequence constructor and
// by nothing after the end of it, whatever the instruction around: a variable of
// the same name declared further out, or a global one, is meant again from there on
// (XSLT 3.0 §9.8). A function item goes on seeing the variables it was made with.
func TestLocalVariableScopes(t *testing.T) {
	const src = `<a xmlns:p="urn:p" p:x="1" y="2"><b/>t<c xmlns="urn:d"/></a>`
	for _, c := range [][2]string{
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:document><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:document><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:document><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:document><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:comment><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:comment><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<!--i--><e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:comment><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:comment><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<!--i--><e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:where-populated><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:where-populated><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:where-populated><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:where-populated><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:value-of><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:value-of><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:value-of><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:value-of><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:for-each select="1 to 2"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:for-each><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`ii<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:for-each select="1 to 2"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:for-each><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`ii<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:try><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/><xsl:catch/></xsl:try><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:try><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/><xsl:catch/></xsl:try><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:if test="1"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:if><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:if test="1"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:if><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:choose><xsl:when test="1"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:when></xsl:choose><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:choose><xsl:when test="1"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:when></xsl:choose><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:choose><xsl:when test="0"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:when><xsl:otherwise><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:otherwise></xsl:choose><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:choose><xsl:when test="0"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:when><xsl:otherwise><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:otherwise></xsl:choose><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:message><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:message><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:message><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:message><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:copy><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:copy><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:copy><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:copy><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:variable name="z"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:variable><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:variable name="z"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:variable><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:variable name="z" as="map(*)"><xsl:map><xsl:map-entry key="1"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:map-entry></xsl:map></xsl:variable><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:variable name="z" as="map(*)"><xsl:map><xsl:map-entry key="1"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:map-entry></xsl:map></xsl:variable><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:for-each select="1"><xsl:sort><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:sort></xsl:for-each><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:for-each select="1"><xsl:sort><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:sort></xsl:for-each><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:processing-instruction name="z"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:processing-instruction><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<?z i?><e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:processing-instruction name="z"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:processing-instruction><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<?z i?><e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:element name="z"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:element><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<z>i</z><e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:element name="z"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:element><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<z>i</z><e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><l><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></l><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<l>i</l><e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><l><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></l><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<l>i</l><e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:for-each-group select="*" group-by="1"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:for-each-group><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:for-each-group select="*" group-by="1"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:for-each-group><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:iterate select="1"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:iterate><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:iterate select="1"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:iterate><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:iterate select="1"><xsl:on-completion><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:on-completion></xsl:iterate><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:iterate select="1"><xsl:on-completion><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:on-completion></xsl:iterate><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:iterate select="1"><xsl:break><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:break></xsl:iterate><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:iterate select="1"><xsl:break><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:break></xsl:iterate><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:merge><xsl:merge-source select="*"><xsl:merge-key><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:merge-key></xsl:merge-source><xsl:merge-action><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:merge-action></xsl:merge><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:merge><xsl:merge-source select="*"><xsl:merge-key><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:merge-key></xsl:merge-source><xsl:merge-action><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:merge-action></xsl:merge><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:try select="error()"><xsl:catch><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:catch></xsl:try><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:try select="error()"><xsl:catch><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:catch></xsl:try><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:analyze-string select="'aa'" regex="b"><xsl:matching-substring/><xsl:non-matching-substring><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:non-matching-substring></xsl:analyze-string><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:analyze-string select="'aa'" regex="b"><xsl:matching-substring/><xsl:non-matching-substring><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:non-matching-substring></xsl:analyze-string><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:perform-sort select="1"><xsl:sort><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:sort></xsl:perform-sort><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`1<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:perform-sort select="1"><xsl:sort><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:sort></xsl:perform-sort><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`1<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:apply-templates select="()"><xsl:with-param name="t"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:with-param></xsl:apply-templates><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:apply-templates select="()"><xsl:with-param name="t"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:with-param></xsl:apply-templates><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:fork><xsl:sequence><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:sequence></xsl:fork><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:fork><xsl:sequence><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:sequence></xsl:fork><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:assert test="1"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:assert><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:assert test="1"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:assert><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:sequence><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:sequence><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><xsl:sequence><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:sequence><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`i<e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><e><xsl:attribute name="z"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:attribute></e><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e z="i"/><e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><e><xsl:attribute name="z"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:attribute></e><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e z="i"/><e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><e><xsl:namespace name="z"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:namespace></e><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e xmlns:z="i"/><e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><e><xsl:namespace name="z"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:namespace></e><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e xmlns:z="i"/><e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><e><xsl:on-non-empty><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:on-non-empty>k</e><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e>ik</e><e>o</e>`},
		{`<xsl:variable name="q" select="'g'"/><xsl:template match="/"><e><xsl:on-non-empty><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:on-non-empty>k</e><e><xsl:value-of select="$q"/></e></xsl:template>`,
			`<e>ik</e><e>g</e>`},
		{`<xsl:template match="/"><xsl:variable name="q" select="1"/><xsl:variable name="f" select="function(){$q}"/><xsl:variable name="q" select="2"/><xsl:value-of select="$f(),$q"/></xsl:template>`,
			`1 2`},
		{`<xsl:variable name="q" select="1"/><xsl:template match="/"><xsl:variable name="f" select="function(){$q}"/><xsl:variable name="q" select="$q+1"/><xsl:value-of select="$f(),$q"/></xsl:template>`,
			`1 2`},
		{`<xsl:template match="/"><xsl:variable name="q" select="1"/><xsl:variable name="q" select="$q+1"/><xsl:variable name="q" select="for $q in $q return ($q,let $q:=$q+5 return $q)"/><xsl:value-of select="$q"/><xsl:if test="$q=2"><xsl:variable name="q" select="$q!(.+1)"/><k a="{$q}"><xsl:value-of select="$q[.=$q[2]]"/></k></xsl:if></xsl:template>`,
			`2 7<k a="3 8">8</k>`},
		{`<xsl:template match="/"><xsl:analyze-string select="'abc'" regex="."><xsl:matching-substring><xsl:value-of select="$q"/><xsl:variable name="q" select="."/><xsl:value-of select="$q"/></xsl:matching-substring></xsl:analyze-string></xsl:template><xsl:variable name="q" select="'g'"/>`,
			`gagbgc`},
		{`<xsl:template match="/"><xsl:variable name="m" as="item()*"><xsl:analyze-string select="'abc'" regex="."><xsl:matching-substring><xsl:variable name="q" select="string(.)"/><xsl:sequence select="function(){$q}"/></xsl:matching-substring></xsl:analyze-string></xsl:variable><xsl:value-of select="$m!.()"/></xsl:template>`,
			`a b c`},
		{`<xsl:template match="/"><xsl:variable name="m" as="item()*"><xsl:merge><xsl:merge-source select="1,2"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-action><xsl:variable name="q" select="string(.)"/><xsl:sequence select="function(){$q}"/></xsl:merge-action></xsl:merge></xsl:variable><xsl:value-of select="$m!.()"/></xsl:template>`,
			`1 2`},
		{`<xsl:template match="/"><xsl:param name="q" select="5"/><xsl:if test="1"><xsl:variable name="q" select="6"/><xsl:call-template name="t"><xsl:with-param name="q" select="$q"/></xsl:call-template></xsl:if><xsl:call-template name="t"><xsl:with-param name="q" select="$q"/></xsl:call-template></xsl:template><xsl:template name="t"><xsl:param name="q"/><xsl:value-of select="$q"/></xsl:template>`,
			`65`},
		{`<xsl:template match="/" xmlns:v="urn:v"><xsl:variable name="v:q" select="1"/><xsl:if test="1"><xsl:variable name="v:q" select="2"/><xsl:value-of select="$v:q"/></xsl:if><xsl:value-of select="$v:q,$Q{urn:v}q"/></xsl:template>`,
			`21 1`},
		{`<xsl:variable name="w:q" select="1" xmlns:w="urn:v"/><xsl:template match="/" xmlns:v="urn:v"><xsl:if test="1"><xsl:variable name="v:q" select="2"/><xsl:value-of select="$v:q"/></xsl:if><xsl:value-of select="$v:q,$Q{urn:v}q"/></xsl:template>`,
			`21 1`},
		{`<xsl:template match="/"><xsl:variable name="q" select="1"/><xsl:variable name="q"><xsl:variable name="q" select="$q+1"/><xsl:value-of select="$q"/></xsl:variable><xsl:variable name="r"><xsl:variable name="q" select="$q+1"/><xsl:value-of select="$q"/></xsl:variable><xsl:value-of select="$q,$r"/></xsl:template>`,
			`2 3`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'zz'"/><xsl:if test="1"><xsl:variable name="q" select="name((//*)[last()])"/><xsl:for-each select="(//*)[last()]"><xsl:number level="any" count="*[name()=$q]"/>,<xsl:number level="multiple" count="*[name()=$q]|*[name()=$q][1]"/></xsl:for-each></xsl:if>.<xsl:for-each select="(//*)[last()]"><xsl:number level="any" count="*[name()=$q]"/></xsl:for-each></xsl:template>`,
			`1,1.`},
		{`<xsl:variable name="q" select="'g'"/><xsl:function name="f:x" xmlns:f="f"><xsl:param name="a"/><xsl:if test="$a"><xsl:variable name="q" select="'i'"/><xsl:sequence select="$q"/></xsl:if><xsl:sequence select="$q"/></xsl:function><xsl:template match="/"><xsl:value-of select="f:x(1),f:x(0)" xmlns:f="f"/></xsl:template>`,
			`i g g`},
		{`<xsl:variable name="q" select="'g'"/><xsl:variable name="h"><xsl:if test="1"><xsl:variable name="q" select="'i'"/><xsl:value-of select="$q"/></xsl:if><xsl:value-of select="$q"/></xsl:variable><xsl:template match="/"><xsl:value-of select="$h"/></xsl:template>`,
			`ig`},
		{`<xsl:template match="/"><xsl:variable name="q" select="'o'"/><xsl:if test="1"><xsl:variable name="q" select="'i'"/></xsl:if><xsl:text expand-text="yes">{$q}</xsl:text><k a="{$q}-{let $q:=1 return $q}-{for $z in 1 return $q}-{function($q){$q}(4)}-{(1 to 2)!$q}"/></xsl:template>`,
			`o<k a="o-1-o-4-o o"/>`},
	} {
		sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="` + NS + `" xmlns:p="urn:p" exclude-result-prefixes="#all">` +
			`<xsl:output omit-xml-declaration="yes"/>` + c[0] + `</xsl:stylesheet>`
		rr, err := insEnv{}.run(sheet, src)
		if err != nil {
			t.Errorf("%s: %v", c[0], err)
		} else if rr.Output != c[1] {
			t.Errorf("%s:\n got %q\nwant %q", c[0], rr.Output, c[1])
		}
	}
}

// TestVarKeys: a name in a namespace has the key clark gives it, also where the memo
// held another name in its place.
func TestVarKeys(t *testing.T) {
	eng := &engine{}
	names := []string{"a", "ab", "ba", "aa", "bb", "abc", "acb", "x-1", "x-2", "é", ""}
	for range 2 {
		for _, uri := range []string{"", "u", "v", "http://example.com/ns"} {
			for _, a := range names {
				for _, b := range names {
					if got, want := eng.varKey(uri, a+b), clark(uri, a+b); got != want && a+b != "" {
						t.Errorf("varKey(%q, %q) = %q, want %q", uri, a+b, got, want)
					}
				}
			}
		}
	}
}

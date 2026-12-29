package xslt

import "testing"

// TestLoopNodes: the context node of an atomic value is used again for the next
// item. Whatever a loop's body keeps of an item must be that item's own afterwards;
// with the nodes spoilt, whoever still reads one shows it.
func TestLoopNodes(t *testing.T) {
	defer func(v bool) { spoilLoopNodes = v }(spoilLoopNodes)
	const head = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="f" exclude-result-prefixes="#all"><xsl:output omit-xml-declaration="yes"/>`
	for _, c := range []struct{ body, want string }{
		{`<xsl:for-each select="1 to 3"><xsl:sequence select="."/></xsl:for-each>`, `1 2 3`},
		{`<xsl:variable name="v" as="item()*"><xsl:for-each select="1, 'a', 2.5, xs:date('2020-01-01')"><xsl:sequence select="., current()"/></xsl:for-each></xsl:variable><xsl:value-of select="$v, count($v[. instance of xs:integer])"/>`, `1 1 a a 2.5 2.5 2020-01-01 2020-01-01 2`},
		{`<xsl:variable name="fs" as="function(*)*"><xsl:for-each select="1 to 4"><xsl:choose><xsl:when test=". mod 2 = 0"><xsl:sequence select="function() {.}, name#0, current#0"/></xsl:when><xsl:otherwise><xsl:variable name="x" select="."/><xsl:sequence select="function() {$x}"/></xsl:otherwise></xsl:choose></xsl:for-each></xsl:variable><xsl:value-of select="$fs[1](), $fs[5]()"/>`, `1 3`},
		{`<xsl:variable name="fs" as="function(*)*"><xsl:for-each select="1 to 4"><xsl:sequence select="string-length#0, string#0"/></xsl:for-each></xsl:variable><xsl:value-of select="$fs ! .()"/>`, `1 1 1 2 1 3 1 4`},
		{`<xsl:for-each select="1 to 2"><xsl:variable name="o" select="."/><xsl:for-each select="'a', 'b'"><xsl:value-of select="$o, ., current(), position()"/>;</xsl:for-each><xsl:value-of select="."/>.</xsl:for-each>`, `1 a a 1;1 b b 2;1.2 a a 1;2 b b 2;2.`},
		{`<xsl:for-each select="1, /a/b, 'x'"><e><xsl:copy-of select="."/><xsl:copy/></e></xsl:for-each>`, `<e>1 1</e><e><b>k</b><b/></e><e>x x</e>`},
		{`<xsl:for-each select="3 to 5"><xsl:apply-templates select="., 'q'"/></xsl:for-each>`, `[3][q][4][q][5][q]`},
		{`<xsl:iterate select="1 to 3"><xsl:param name="p" select="()"/><xsl:on-completion select="$p"/><xsl:next-iteration><xsl:with-param name="p" select="$p, ."/></xsl:next-iteration></xsl:iterate>`, `1 2 3`},
		{`<xsl:iterate select="'a', 7"><xsl:variable name="g" as="item()*"><xsl:for-each-group select="1 to 2" group-by="."><xsl:sequence select="current-group()"/></xsl:for-each-group></xsl:variable><xsl:value-of select="., $g"/>;</xsl:iterate>`, `a 1 2;7 1 2;`},
		{`<xsl:analyze-string select="'a1b22'" regex="[0-9]+"><xsl:matching-substring><xsl:sequence select="."/></xsl:matching-substring><xsl:non-matching-substring><xsl:sequence select="upper-case(.)"/></xsl:non-matching-substring></xsl:analyze-string>`, `A 1 B 22`},
		{`<xsl:for-each select="/a/b, 'k', map{}"><xsl:value-of select=". instance of node(), . instance of map(*)"/>;</xsl:for-each>`, `true false;false false;false true;`},
		{`<xsl:for-each select="1 to 2"><xsl:value-of select="f:tail(.)"/>,</xsl:for-each>`, `9,9,`},
	} {
		for _, spoil := range []bool{false, true} {
			spoilLoopNodes = spoil
			ss, err := CompileFrom(head+`<xsl:template match=".[. instance of xs:anyAtomicType]">[<xsl:value-of select="."/>]</xsl:template><xsl:function name="f:tail"><xsl:param name="n"/><xsl:sequence select="if ($n ge 9) then $n else f:tail($n + 1)"/></xsl:function><xsl:template match="/">`+c.body+`</xsl:template></xsl:stylesheet>`, "")
			if err != nil {
				t.Errorf("%s: %v", c.body, err)
				continue
			}
			res, err := ss.TransformFull("<a><b>k</b></a>", nil, "")
			if err != nil || res.Output != c.want {
				t.Errorf("%s (spoilt: %v): %v %v, want %s", c.body, spoil, res, err, c.want)
			}
		}
	}
}

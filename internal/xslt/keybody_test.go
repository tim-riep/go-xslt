package xslt

import "testing"

// A sort or merge key given by a sequence constructor is the sequence that
// constructor returns (XSLT 3.0 §13.1.1, §15.5): its values keep their types, and
// several of them are an error, not one string.
func TestKeysFromSequenceConstructors(t *testing.T) {
	const src = `<r><a n="9">1</a><a n="10">2</a></r>`
	merge := func(body string) string {
		return `<xsl:merge><xsl:merge-source select="r/a"><xsl:merge-key>` + body +
			`</xsl:merge-key></xsl:merge-source><xsl:merge-action><m><xsl:value-of select="current-merge-key() instance of xs:integer, string(current-merge-key())"/></m></xsl:merge-action></xsl:merge>`
	}
	sorted := func(body string) string {
		return `<xsl:for-each select="r/a"><xsl:sort>` + body + `</xsl:sort><xsl:value-of select="."/></xsl:for-each>`
	}
	for _, c := range []struct{ body, want string }{
		{merge(`<xsl:sequence select="xs:integer(@n)"/>`), `<m>true 9</m><m>true 10</m>`},
		{merge(`<xsl:variable name="q" select="xs:integer(@n)"/><xsl:sequence select="$q"/>`), `<m>true 9</m><m>true 10</m>`},
		{merge(`<xsl:sequence select="string(@n)"/>`), `XTDE2220`},
		{merge(`<xsl:value-of select="."/>`), `<m>false 1</m><m>false 2</m>`},
		{merge(`<xsl:copy-of select="."/>`), `<m>false 1</m><m>false 2</m>`},
		{merge(`<xsl:sequence select="()"/>`), `<m>false </m>`},
		{merge(`<xsl:sequence select="., ."/>`), `XTTE2230`},
		{merge(`<xsl:value-of select="."/>-<xsl:value-of select="@n"/>`), `XTTE2230`},
		{sorted(`<xsl:sequence select="-xs:integer(@n)"/>`), `21`},
		{sorted(`<xsl:if test="@n = 9">x</xsl:if>`), `21`},
		{sorted(`<xsl:value-of select="."/>-<xsl:value-of select="@n"/>`), `XTTE1020`},
	} {
		crCheck(t, c.body, crRun(t, crHead+`<xsl:template match="/">`+c.body+`</xsl:template></xsl:stylesheet>`, src, false), c.want)
	}
	// With 1.0 behavior the first of several counts (§13.1.2).
	one := `<xsl:stylesheet version="1.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output omit-xml-declaration="yes"/><xsl:template match="/">` +
		sorted(`<xsl:sequence select="-@n, 1"/>`) + `</xsl:template></xsl:stylesheet>`
	crCheck(t, "1.0", crRun(t, one, src, true), `21`)
}

// A variable with an "as" attribute, no select and no content is the empty
// sequence, which its type must allow (XSLT 3.0 §9.3, XTTE0570).
func TestEmptyVariableOfDeclaredType(t *testing.T) {
	const x = "XTTE0570"
	for _, c := range []struct{ top, body, want string }{
		{"", `<xsl:variable name="v" as="xs:string"/><o><xsl:value-of select="count($v)"/></o>`, x},
		{"", `<xsl:variable name="v" as="xs:string"> </xsl:variable><o><xsl:value-of select="count($v)"/></o>`, x},
		{"", `<xsl:variable name="v" as="element()+"/><o><xsl:value-of select="count($v)"/></o>`, x},
		{"", `<xsl:variable name="v" as="xs:string?"/><o><xsl:value-of select="count($v)"/></o>`, `<o>0</o>`},
		{"", `<xsl:variable name="v" as="empty-sequence()"/><o><xsl:value-of select="count($v)"/></o>`, `<o>0</o>`},
		{"", `<xsl:variable name="v"/><o><xsl:value-of select="count($v)"/></o>`, `<o>1</o>`},
		{`<xsl:variable name="v" as="xs:integer"/>`, `<o><xsl:value-of select="count($v)"/></o>`, x},
		{`<xsl:template name="t"><xsl:param name="v"/><xsl:value-of select="count($v)"/></xsl:template>`,
			`<xsl:call-template name="t"><xsl:with-param name="v" as="xs:string"/></xsl:call-template>`, x},
		{`<xsl:template name="t"><xsl:param name="v"/><xsl:value-of select="count($v)"/></xsl:template>`,
			`<xsl:call-template name="t"><xsl:with-param name="v" as="xs:string*"/></xsl:call-template>`, `0`},
	} {
		crCheck(t, c.top+c.body, crRun(t, crHead+c.top+`<xsl:template match="/">`+c.body+`</xsl:template></xsl:stylesheet>`, `<r/>`, false), c.want)
	}
}

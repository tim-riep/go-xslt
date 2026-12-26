package xslt

import "testing"

// A dynamic error raised while an instruction is evaluated — in its
// expressions, its attribute value templates or its content — ends the
// transformation with that error (XSLT 3.0 §2.14, §8.3), wherever it occurs.
// Each case has the failing expression in another place.
func TestCoreDynamicErrorsEverywhere(t *testing.T) {
	const (
		E  = `1 idiv 0` // FOAR0001
		ES = `<xsl:sequence select="1 idiv 0"/>`
		A  = `{1 idiv 0}`
	)
	var cases []coreCase
	add := func(bodies ...string) {
		for _, b := range bodies {
			cases = append(cases, coreCase{body: b, code: "FOAR0001"})
		}
	}
	// Expressions and templates in attributes.
	add(
		`<xsl:value-of select="`+E+`"/>`,
		`<xsl:value-of select="1" separator="`+A+`"/>`,
		`<xsl:value-of select="1, 2" separator="`+A+`"/>`,
		`<xsl:value-of separator="`+A+`">a</xsl:value-of>`,
		`<xsl:if test="`+E+`"/>`,
		`<xsl:choose><xsl:when test="`+E+`"/></xsl:choose>`,
		`<xsl:for-each select="`+E+`"/>`,
		`<xsl:for-each select="*"><xsl:sort select="`+E+`"/></xsl:for-each>`,
		`<xsl:for-each select="1, 2"><xsl:sort select="`+E+`"/></xsl:for-each>`,
		`<xsl:for-each select="1, 2"><xsl:sort select="." order="`+A+`"/></xsl:for-each>`,
		`<xsl:for-each select="1, 2"><xsl:sort select="." data-type="`+A+`"/></xsl:for-each>`,
		`<xsl:for-each select="1, 2"><xsl:sort select="." case-order="`+A+`"/></xsl:for-each>`,
		`<xsl:for-each select="1, 2"><xsl:sort select="." lang="`+A+`"/></xsl:for-each>`,
		`<xsl:for-each select="1, 2"><xsl:sort select="." collation="`+A+`"/></xsl:for-each>`,
		`<xsl:for-each select="1, 2"><xsl:sort>`+ES+`</xsl:sort></xsl:for-each>`,
		`<xsl:apply-templates select="`+E+`"/>`,
		`<xsl:apply-templates select="//a"><xsl:sort select="`+E+`"/></xsl:apply-templates>`,
		`<e a="`+A+`"/>`,
		`<e a="b`+A+`c"/>`,
		`<e><xsl:attribute name="`+A+`"/></e>`,
		`<e><xsl:attribute name="a" namespace="`+A+`"/></e>`,
		`<e><xsl:attribute name="a" select="`+E+`"/></e>`,
		`<e><xsl:attribute name="a" select="1, 2" separator="`+A+`"/></e>`,
		`<xsl:element name="`+A+`"/>`,
		`<xsl:element name="a" namespace="`+A+`"/>`,
		`<xsl:copy select="`+E+`"/>`,
		`<xsl:copy-of select="`+E+`"/>`,
		`<xsl:comment select="`+E+`"/>`,
		`<xsl:processing-instruction name="`+A+`"/>`,
		`<xsl:processing-instruction name="p" select="`+E+`"/>`,
		`<xsl:variable name="v" select="`+E+`"/><xsl:value-of select="$v"/>`,
		`<xsl:analyze-string select="string(`+E+`)" regex="a"><xsl:matching-substring/></xsl:analyze-string>`,
		`<xsl:analyze-string select="'a'" regex="`+A+`"><xsl:matching-substring/></xsl:analyze-string>`,
		`<xsl:analyze-string select="'a'" regex="a" flags="`+A+`"><xsl:matching-substring/></xsl:analyze-string>`,
		`<xsl:text expand-text="yes">`+A+`</xsl:text>`,
	)
	// Content.
	add(
		`<xsl:value-of>`+ES+`</xsl:value-of>`,
		`<e>`+ES+`</e>`,
		`<e><xsl:attribute name="a">`+ES+`</xsl:attribute></e>`,
		`<xsl:element name="a">`+ES+`</xsl:element>`,
		`<xsl:comment>`+ES+`</xsl:comment>`,
		`<xsl:processing-instruction name="p">`+ES+`</xsl:processing-instruction>`,
		`<xsl:copy>`+ES+`</xsl:copy>`,
		`<xsl:for-each select="*"><xsl:copy>`+ES+`</xsl:copy></xsl:for-each>`,
		`<xsl:variable name="d" as="document-node()"><xsl:copy>`+ES+`</xsl:copy></xsl:variable><xsl:value-of select="$d"/>`,
		`<xsl:choose><xsl:when test="1">`+ES+`</xsl:when></xsl:choose>`,
		`<xsl:choose><xsl:when test="0"/><xsl:otherwise>`+ES+`</xsl:otherwise></xsl:choose>`,
		`<xsl:for-each select="1">`+ES+`</xsl:for-each>`,
		`<xsl:for-each select="map{}">`+ES+`</xsl:for-each>`,
		`<xsl:variable name="v">`+ES+`</xsl:variable><xsl:value-of select="$v"/>`,
		`<xsl:variable name="v" as="item()*">`+ES+`</xsl:variable><xsl:value-of select="$v"/>`,
		`<xsl:variable name="v" as="item()*">x`+ES+`</xsl:variable><xsl:value-of select="$v"/>`,
		`<xsl:analyze-string select="'a'" regex="a"><xsl:matching-substring>`+ES+`</xsl:matching-substring></xsl:analyze-string>`,
		`<xsl:analyze-string select="'b'" regex="a"><xsl:non-matching-substring>`+ES+`</xsl:non-matching-substring></xsl:analyze-string>`,
	)
	// Parameters, attribute sets, keys, globals, functions and typed bodies.
	add(
		`<xsl:apply-templates select="*"><xsl:with-param name="p" select="`+E+`" tunnel="yes"/></xsl:apply-templates>`,
		`<xsl:template match="/"><xsl:apply-templates select="*"><xsl:with-param name="p" select="`+E+`"/></xsl:apply-templates></xsl:template><xsl:template match="*"><xsl:param name="p"/><xsl:value-of select="$p"/></xsl:template>`,
		`<xsl:template match="/"><xsl:call-template name="t"><xsl:with-param name="p" select="`+E+`"/></xsl:call-template></xsl:template><xsl:template name="t"><xsl:param name="p"/><xsl:value-of select="$p"/></xsl:template>`,
		`<xsl:template match="/"><xsl:call-template name="t"><xsl:with-param name="p" tunnel="yes" select="`+E+`"/></xsl:call-template></xsl:template><xsl:template name="t"><xsl:param name="p" tunnel="yes"/><xsl:value-of select="$p"/></xsl:template>`,
		`<xsl:template match="/"><xsl:call-template name="t"/></xsl:template><xsl:template name="t"><xsl:param name="p" select="`+E+`"/><xsl:value-of select="$p"/></xsl:template>`,
		`<xsl:template match="/"><xsl:call-template name="t"/></xsl:template><xsl:template name="t">`+ES+`</xsl:template>`,
		`<xsl:template match="/"><xsl:call-template name="t"/></xsl:template><xsl:template name="t" as="item()">`+ES+`</xsl:template>`,
		`<xsl:template match="/"><xsl:call-template name="t"/></xsl:template><xsl:template name="t" as="item()"><xsl:if test="`+E+`">a</xsl:if></xsl:template>`,
		`<xsl:template match="/"><xsl:call-template name="t"/></xsl:template><xsl:template name="t" as="item()"><xsl:choose><xsl:when test="`+E+`">a</xsl:when></xsl:choose></xsl:template>`,
		`<xsl:template match="/"><xsl:call-template name="t"/></xsl:template><xsl:template name="t" as="item()"><xsl:call-template name="u"/></xsl:template><xsl:template name="u">`+ES+`</xsl:template>`,
		`<xsl:template match="/"><xsl:call-template name="t"/></xsl:template><xsl:template name="t" as="item()"><xsl:call-template name="u"><xsl:with-param name="p" tunnel="yes" select="`+E+`"/></xsl:call-template></xsl:template><xsl:template name="u"/>`,
		`<xsl:template match="/"><xsl:call-template name="t"/></xsl:template><xsl:template name="t" as="item()*"><x/>`+ES+`</xsl:template>`,
		`<xsl:template match="/"><e xsl:use-attribute-sets="s"/></xsl:template><xsl:attribute-set name="s"><xsl:attribute name="a" select="`+E+`"/></xsl:attribute-set>`,
		`<xsl:template match="/"><xsl:element name="e" use-attribute-sets="s"/></xsl:template><xsl:attribute-set name="s"><xsl:attribute name="a" select="`+E+`"/></xsl:attribute-set>`,
		`<xsl:template match="/*"><xsl:copy use-attribute-sets="s"/></xsl:template><xsl:attribute-set name="s"><xsl:attribute name="a" select="`+E+`"/></xsl:attribute-set>`,
		`<xsl:variable name="g" select="`+E+`"/><xsl:template match="/"><xsl:value-of select="$g"/></xsl:template>`,
		`<xsl:variable name="g" as="item()">`+ES+`</xsl:variable><xsl:template match="/"><xsl:value-of select="$g"/></xsl:template>`,
	)
	for _, body := range []string{
		`<xsl:sequence select="1 idiv count($n[2])"/>`,
		`<xsl:variable name="v" select="1 idiv count($n[2])"/><xsl:sequence select="$v"/>`,
		`<xsl:value-of select="1 idiv count($n[2])"/>`,
		`<xsl:value-of select="1, 2" separator="{1 idiv count($n[2])}"/>`,
		`<xsl:for-each select="1 idiv count($n[2])">a</xsl:for-each>`,
		`<xsl:for-each select="1, 2"><xsl:sort select="1 idiv count($n[2])"/>a</xsl:for-each>`,
		`<xsl:for-each select="1, 2"><xsl:sequence select="1 idiv count($n[2])"/></xsl:for-each>`,
		`<xsl:if test="1 idiv count($n[2])">a</xsl:if>`,
		`<xsl:choose><xsl:when test="1 idiv count($n[2])">a</xsl:when></xsl:choose>`,
		`<xsl:choose><xsl:when test="0"/><xsl:otherwise><xsl:sequence select="1 idiv count($n[2])"/></xsl:otherwise></xsl:choose>`,
		`<xsl:iterate select="1, 2"><xsl:sequence select="1 idiv count($n[2])"/></xsl:iterate>`,
		`<xsl:for-each-group select="1, 2" group-by="1 idiv count($n[2])">a</xsl:for-each-group>`,
	} {
		add(`<xsl:function name="f:x"><xsl:param name="n"/>` + body + `</xsl:function><xsl:template match="/"><xsl:value-of select="f:x(1)"/></xsl:template>`)
	}
	for i := range cases {
		cases[i].src = `<r><a/><a/></r>`
	}
	coreRun(t, cases)
}

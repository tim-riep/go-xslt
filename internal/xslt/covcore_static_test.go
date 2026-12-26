package xslt

import (
	"strings"
	"testing"
)

// coreCase is one stylesheet of this file's tables: body is the content of
// the stylesheet element (or a whole module), with want or code as result.
type coreCase struct {
	name, body, src, want, code string
}

// coreRun runs the cases with XML output; a body that does not hold an
// xsl:template is the content of <xsl:template match="/">.
func coreRun(t *testing.T, cases []coreCase) {
	t.Helper()
	for _, c := range cases {
		sheet := c.body
		if !strings.HasPrefix(sheet, "<xsl:stylesheet") && !strings.HasPrefix(sheet, "<xsl:package") {
			if !strings.Contains(sheet, "<xsl:template") {
				sheet = `<xsl:template match="/">` + sheet + `</xsl:template>`
			}
			sheet = specXML(sheet)
		}
		name := c.name
		if name == "" {
			name = c.body
		}
		specCheck(t, "", specCase{name: name, sheet: sheet, src: c.src, want: c.want, code: c.code})
	}
}

// A static error in the content of an instruction, or in one of its
// expressions, is an error of the stylesheet (XSLT 3.0 §2.14: XPST0003 for
// the grammar of an expression, XTSE0350/XTSE0370 for an attribute value
// template), wherever the expression is written.
func TestCoreStaticErrorsEverywhere(t *testing.T) {
	const bad = `<xsl:value-of select="1 +"/>` // XPST0003
	var cases []coreCase
	add := func(code string, bodies ...string) {
		for _, b := range bodies {
			cases = append(cases, coreCase{body: b, code: code})
		}
	}
	// In the content of each instruction.
	add("XPST0003",
		`<xsl:if test="1">`+bad+`</xsl:if>`,
		`<xsl:for-each select="1">`+bad+`</xsl:for-each>`,
		`<xsl:choose><xsl:when test="1">`+bad+`</xsl:when></xsl:choose>`,
		`<xsl:choose><xsl:when test="1"/><xsl:otherwise>`+bad+`</xsl:otherwise></xsl:choose>`,
		`<xsl:value-of>`+bad+`</xsl:value-of>`,
		`<xsl:variable name="v">`+bad+`</xsl:variable><xsl:sequence select="$v"/>`,
		`<xsl:element name="e">`+bad+`</xsl:element>`,
		`<e><xsl:attribute name="a">`+bad+`</xsl:attribute></e>`,
		`<e>`+bad+`</e>`,
		`<xsl:copy>`+bad+`</xsl:copy>`,
		`<xsl:comment>`+bad+`</xsl:comment>`,
		`<xsl:processing-instruction name="p">`+bad+`</xsl:processing-instruction>`,
		`<xsl:analyze-string select="'a'" regex="a"><xsl:matching-substring>`+bad+`</xsl:matching-substring></xsl:analyze-string>`,
		`<xsl:analyze-string select="'a'" regex="a"><xsl:non-matching-substring>`+bad+`</xsl:non-matching-substring></xsl:analyze-string>`,
		`<xsl:for-each select="1"><xsl:sort>`+bad+`</xsl:sort></xsl:for-each>`,
		`<xsl:apply-templates><xsl:with-param name="p">`+bad+`</xsl:with-param></xsl:apply-templates>`,
		`<xsl:template match="/"><xsl:call-template name="t"><xsl:with-param name="p">`+bad+`</xsl:with-param></xsl:call-template></xsl:template><xsl:template name="t"><xsl:param name="p"/></xsl:template>`,
		`<xsl:template match="/"/><xsl:key name="k" match="a">`+bad+`</xsl:key>`,
		`<xsl:template match="/"/><xsl:function name="f:x">`+bad+`</xsl:function>`,
		`<xsl:template match="/"/><xsl:function name="f:x"><xsl:param name="p"/>`+bad+`</xsl:function>`,
		`<xsl:template match="/"/><xsl:variable name="g">`+bad+`</xsl:variable>`,
		`<xsl:template match="/"/><xsl:attribute-set name="s"><xsl:attribute name="a">`+bad+`</xsl:attribute></xsl:attribute-set>`,
		`<xsl:template match="/"><xsl:param name="p">`+bad+`</xsl:param></xsl:template>`,
	)
	// In the expression of each attribute.
	add("XPST0003",
		`<xsl:if test="1 +"/>`,
		`<xsl:for-each select="1 +"/>`,
		`<xsl:choose><xsl:when test="1 +"/></xsl:choose>`,
		`<xsl:apply-templates select="1 +"/>`,
		`<xsl:variable name="v" select="1 +"/>`,
		`<e><xsl:attribute name="a" select="1 +"/></e>`,
		`<xsl:copy select="1 +"/>`,
		`<xsl:copy-of select="1 +"/>`,
		`<xsl:sequence select="1 +"/>`,
		`<xsl:comment select="1 +"/>`,
		`<xsl:processing-instruction name="p" select="1 +"/>`,
		`<xsl:namespace name="p" select="1 +"/>`,
		`<xsl:analyze-string select="1 +" regex="a"><xsl:matching-substring/></xsl:analyze-string>`,
		`<xsl:for-each select="1"><xsl:sort select="1 +"/></xsl:for-each>`,
		`<xsl:template match="/"/><xsl:key name="k" match="a" use="1 +"/>`,
		`<xsl:apply-templates><xsl:with-param name="p" select="1 +"/></xsl:apply-templates>`,
		`<e a="{1 +}"/>`,
	)
	// A right curly bracket on its own in an attribute value template.
	add("XTSE0370",
		`<xsl:value-of select="1" separator="}"/>`,
		`<e><xsl:attribute name="a" select="1" separator="}"/></e>`,
		`<e><xsl:attribute name="}"/></e>`,
		`<e><xsl:attribute name="a" namespace="}"/></e>`,
		`<xsl:element name="}"/>`,
		`<xsl:element name="a" namespace="}"/>`,
		`<xsl:processing-instruction name="}"/>`,
		`<xsl:namespace name="}">urn:x</xsl:namespace>`,
		`<xsl:analyze-string select="1" regex="}"><xsl:matching-substring/></xsl:analyze-string>`,
		`<xsl:analyze-string select="1" regex="a" flags="}"><xsl:matching-substring/></xsl:analyze-string>`,
		`<xsl:for-each select="1"><xsl:sort data-type="}"/></xsl:for-each>`,
		`<xsl:for-each select="1"><xsl:sort order="}"/></xsl:for-each>`,
		`<xsl:for-each select="1"><xsl:sort case-order="}"/></xsl:for-each>`,
		`<xsl:for-each select="1"><xsl:sort collation="}"/></xsl:for-each>`,
		`<xsl:for-each select="1"><xsl:sort lang="}"/></xsl:for-each>`,
		`<xsl:for-each select="1"><xsl:sort stable="}"/></xsl:for-each>`,
		`<xsl:text expand-text="yes">}</xsl:text>`,
		`<e a="}"/>`,
	)
	// An expression that is not finished before the value ends.
	add("XTSE0350",
		`<e a="{1"/>`,
		`<e a="{'x"/>`,
		`<e a="{(: x"/>`,
		`<xsl:text expand-text="yes">{1</xsl:text>`,
	)
	// Patterns (XTSE0340).
	add("XTSE0340",
		`<xsl:template match="a["/>`,
		`<xsl:template match="/"/><xsl:key name="k" match="a[" use="1"/>`,
	)
	coreRun(t, cases)
}

// The attributes and the content each XSLT element requires or refuses
// (XSLT 3.0 §2.14 and the element's own section).
func TestCoreStaticContentModel(t *testing.T) {
	const T = `<xsl:template match="/"/>`
	coreRun(t, []coreCase{
		{body: `<xsl:call-template/>`, code: "XTSE0010"},
		{body: `<xsl:element/>`, code: "XTSE0010"},
		{body: `<xsl:if/>`, code: "XTSE0010"},
		{body: `<xsl:for-each/>`, code: "XTSE0010"},
		{body: `<xsl:copy-of/>`, code: "XTSE0010"},
		{body: `<xsl:variable/>`, code: "XTSE0010"},
		{body: `<xsl:analyze-string select="1"/>`, code: "XTSE0010"},
		{body: `<xsl:analyze-string select="1" regex="a"/>`, code: "XTSE1130"},
		{body: T + `<xsl:key match="a" use="1"/>`, code: "XTSE0010"},
		{body: T + `<xsl:key name="k" use="1"/>`, code: "XTSE0010"},
		{body: T + `<xsl:function/>`, code: "XTSE0010"},
		{body: T + `<xsl:function name="x"/>`, code: "XTSE0740"},
		{body: T + `<xsl:function name="f:x" as="xs:nothing"/>`, code: "XPST0051"},
		{body: T + `<xsl:template/>`, code: "XTSE0500"},
		{body: T + `<xsl:template match="a" priority="high"/>`, code: "XTSE0530"},
		{body: `<xsl:variable name="v" select="1">x</xsl:variable>`, code: "XTSE0620"},
		{body: `<xsl:if test="1"><xsl:context-item use="optional"/></xsl:if>`, code: "XTSE0010"},
		{body: `<xsl:break/>`, code: "XTSE0010"},
		{body: `<xsl:next-iteration/>`, code: "XTSE0010"},
		{body: `<xsl:when test="1"/>`, code: "XTSE0010"},
		// §3.11: the unnamed mode is private, a static or function parameter
		// takes no such attributes.
		{body: T + `<xsl:mode visibility="public"/>`, code: "XTSE0020"},
		{body: T + `<xsl:param name="p" tunnel="yes"/>`, code: "XTSE0020"},
		{body: T + `<xsl:function name="f:x"><xsl:param name="p" tunnel="yes"/></xsl:function>`, code: "XTSE0020"},
		{body: T + `<xsl:function name="f:x"><xsl:param name="p" required="no"/></xsl:function>`, code: "XTSE0020"},
		{body: T + `<xsl:variable name="p" static="yes" visibility="public" select="1"/>`, code: "XTSE0020"},
		{body: T + `<xsl:function name="f:x" override="yes" override-extension-function="no"/>`, code: "XTSE0020"},
		// §10.1.1, §4.3.
		{body: T + `<xsl:strip-space elements="1a"/>`, code: "XTSE0020"},
		{body: T + `<xsl:preserve-space elements="q:a"/>`, code: "XTSE0280"},
		{body: `<e xsl:extension-element-prefixes="zz"/>`, code: "XTSE1430"},
		// §2.4: use-when and import must be where they are allowed.
		{body: `<xsl:include href="x.xsl"/>`, code: "XTSE0170"},
		{body: `<xsl:import href="x.xsl"/>`, code: "XTSE0190"},
	})
}

// Conflicts between declarations (XSLT 3.0 §10.1, §10.3, §20.1, §25.2).
func TestCoreDeclarationConflicts(t *testing.T) {
	const T = `<xsl:template match="/"/>`
	coreRun(t, []coreCase{
		{body: T + `<xsl:template name="f:t"/><xsl:template name="f:t"/>`, code: "XTSE0660"},
		{body: T + `<xsl:template name="f:t"/><xsl:template xmlns:g="urn:f" name="g:t"/>`, code: "XTSE0660"},
		{body: T + `<xsl:key name="k" match="a" use="1" collation="http://www.w3.org/2005/xpath-functions/collation/codepoint"/><xsl:key name="k" match="b" use="1" collation="http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive"/>`, code: "XTSE1220"},
		{body: T + `<xsl:decimal-format digit="#"/><xsl:decimal-format digit="@"/>`, code: "XTSE1290"},
		{body: T + `<xsl:decimal-format digit="!" pattern-separator="!"/>`, code: "XTSE1300"},
		{body: T + `<xsl:strip-space elements="a"/><xsl:preserve-space elements="a"/>`, code: "XTSE0270"},
		{body: T + `<xsl:output use-character-maps="none"/>`, code: "XTSE1590"},
		{body: T + `<xsl:character-map name="m" use-character-maps="m"/>`, code: "XTSE1600"},
	})
}

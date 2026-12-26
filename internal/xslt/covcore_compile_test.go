package xslt

import (
	"strings"
	"testing"
)

const coreT = `<xsl:template match="/"/>`

// Rules of the stylesheet's structure that only show at compile time.
func TestCoreCompileRules(t *testing.T) {
	long := `<e xmlns:x="urn:f"`
	for i := 0; i < 20; i++ {
		long += ` xmlns:n` + string(rune('a'+i)) + `="urn:` + string(rune('a'+i)) + `"`
	}
	coreRun(t, []coreCase{
		// §5.6.1, §5.6.2: a text value template without an expression is text.
		{name: "constant TVT", body: `<e expand-text="yes" xsl:expand-text="yes">a{{b}}</e>`, want: `<e expand-text="yes">a{b}</e>`},
		{name: "constant TVT in xsl:text", body: `<e><xsl:text expand-text="yes">a{{b}}</xsl:text></e>`, want: `<e>a{b}</e>`},
		{name: "TVT in xsl:text", body: `<e><xsl:text expand-text="yes">a{1+1}</xsl:text></e>`, want: `<e>a2</e>`},
		{name: "TVT with only a comment", body: `<e a="x{(: nothing :)}y{ }z"/>`, want: `<e a="xyz"/>`},
		{name: "TVT split by a comment", body: `<e xsl:expand-text="yes">a{1<!--c-->+1}<b/>c<?p?>d</e>`, want: `<e>a2<b/>cd</e>`},
		// §6.5: mode="#default" is the default mode in scope.
		{name: "mode #default", body: `<xsl:template match="/"><xsl:apply-templates select="*" mode="#default" default-mode="m"/></xsl:template><xsl:template match="*" mode="m"><m/></xsl:template><xsl:template match="*"><unnamed/></xsl:template>`, want: `<m/>`},
		// §4.3: comments and processing instructions do not separate the
		// white space of a stylesheet from the element beside it.
		{name: "xml:space and xsl:param", body: `<xsl:template match="/"><e xml:space="preserve"><xsl:call-template name="t" xml:space="default"/></e></xsl:template><xsl:template name="t" xml:space="preserve">
  <!--c--><xsl:param name="p" select="1"/><?q?>
  <!--c--><xsl:param name="q" select="2"/><x/></xsl:template>`, want: `<e xml:space="preserve"><x/></e>`},
		{name: "xml:space in xsl:choose", body: `<e><xsl:choose xml:space="preserve"> <xsl:when test="1" xml:space="default">a</xsl:when> </xsl:choose></e>`, want: `<e>a</e>`},
		// §9.5: a variable is not in scope in its own declaration.
		{name: "global self reference", body: coreT + `<xsl:variable name="v" select="function(){$v}"/>`, code: "XPST0008"},
		{name: "global self reference, prefixed", body: coreT + `<xsl:variable name="f:v" select="function(){$f:v}"/>`, code: "XPST0008"},
		// §25.1: xsl:sort/@stable literal and dynamic.
		{name: "stable", body: `<xsl:for-each select="2, 1"><xsl:sort select="." stable="yes"/><xsl:value-of select="."/></xsl:for-each>`, want: "12"},
		{name: "stable not a boolean", body: `<xsl:for-each select="2, 1"><xsl:sort select="." stable="maybe"/></xsl:for-each>`, code: "XTSE0020"},
		// §11.1.4: namespace aliases.
		{name: "alias of element and attributes", body: `<xsl:stylesheet version="3.0" ` + specNS + ` xmlns:a="urn:alias" xmlns:o="http://o/"><xsl:output omit-xml-declaration="yes"/><xsl:namespace-alias stylesheet-prefix="a" result-prefix="xsl"/><xsl:namespace-alias stylesheet-prefix="f" result-prefix="o"/><xsl:template match="/"><a:if xmlns:a="urn:alias" test="1" f:x="2"/></xsl:template></xsl:stylesheet>`,
			want: `<xsl:if xmlns:o="http://o/" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" test="1" o:x="2"/>`},
		{name: "default namespace excluded", body: `<xsl:stylesheet version="3.0" ` + specNS + ` xmlns="urn:d" xpath-default-namespace="urn:d"><xsl:output omit-xml-declaration="yes"/><xsl:template match="/"><p:e xmlns:p="urn:p" xsl:exclude-result-prefixes="#default"/></xsl:template></xsl:stylesheet>`, want: `<p:e xmlns:p="urn:p"/>`},
		{name: "exclude all with an undeclared default", body: `<x xmlns="urn:x"><y xmlns="" xsl:exclude-result-prefixes="#all"/></x>`, want: `<x xmlns="urn:x"><y xmlns=""/></x>`},
		{name: "twenty namespaces in scope, two of them excluded", body: long + `><xsl:sequence select="count(/*)"/><i/></e>`, want: strings.NewReplacer(` xmlns:x="urn:f"`, "", ` xmlns:nf="urn:f"`, "").Replace(long) + `>1<i/></e>`},
		{name: "default namespace is an extension namespace", body: `<z xmlns="urn:ext" xsl:extension-element-prefixes="#default"><xsl:fallback><ok xmlns=""/></xsl:fallback></z>`, want: `<ok/>`},
		// §13.1.
		{name: "foreign element in xsl:choose", body: `<xsl:choose><xsl:when test="0"/><z/></xsl:choose>`, code: "XTSE0010"},
		// §5.5.3 pattern grammar.
		{name: "pattern that is not one", body: `<xsl:template match="a + 1"/>`, code: "XTSE0340"},
		{name: "key pattern that is not one", body: coreT + `<xsl:key name="k" match="1 to 3" use="."/>`, code: "XTSE0340"},
		{name: "key pattern with current-group", body: coreT + `<xsl:key name="k" match="a[current-group()]" use="."/>`, code: "XTSE1060"},
		// Grouping functions are refused in all patterns.
		{name: "function body in XSLT namespace", body: coreT + `<xsl:function name="xsl:x"/>`, code: "XTSE0080"},
		// A Q{} name in a variable reference.
		{name: "EQName references", body: `<xsl:template match="/"><xsl:variable name="Q{urn:v}a" select="1"/><xsl:variable name="b" select="$Q{urn:v}a"/><xsl:value-of select="$b + $Q{urn:v}a"/></xsl:template>`, want: "2"},
	})
	for _, c := range []coreCase{
		{name: "not well-formed", body: `<a><b></a>`, code: "b"},
		{name: "simplified, attribute not allowed", body: `<e xsl:version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:if test="1" bogus="2"/></e>`, code: "XTSE0090"},
		{name: "simplified, bad expression", body: `<e xsl:version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:if test="1 +"/></e>`, code: "XPST0003"},
		{name: "simplified, undeclared variable", body: `<e xsl:version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:if test="$x"/></e>`, code: "XPST0008"},
		{name: "simplified without version", body: `<e/>`, code: "XTSE0150"},
		{name: "root is no stylesheet", body: `<xsl:template xmlns:xsl="http://www.w3.org/1999/XSL/Transform" version="3.0"/>`, code: "XTSE0010"},
	} {
		if _, err := Compile(c.body); err == nil || !strings.Contains(err.Error(), c.code) {
			t.Errorf("%s: want error %s, got %v", c.name, c.code, err)
		}
	}
}

// xsl:decimal-format: each property reaches format-number (F&O 3.1 §4.7.2),
// and of two declarations the one of higher import precedence wins property
// by property (XSLT 3.0 §20.1).
func TestCoreDecimalFormatProperties(t *testing.T) {
	coreRun(t, []coreCase{
		{name: "percent, per-mille", body: `<xsl:decimal-format percent="p" per-mille="m"/><xsl:template match="/"><xsl:value-of select="format-number(0.5, '0p'), format-number(0.5, '0m')"/></xsl:template>`, want: "50p 500m"},
		{name: "NaN, infinity, minus-sign", body: `<xsl:decimal-format NaN="nix" infinity="viel" minus-sign="~"/><xsl:template match="/"><xsl:value-of select="format-number(number('x'), '0'), format-number(-1 div 0e0, '0')"/></xsl:template>`, want: "nix ~viel"},
		{name: "exponent-separator", body: `<xsl:decimal-format exponent-separator="E"/><xsl:template match="/"><xsl:value-of select="format-number(1234, '0.0E0')"/></xsl:template>`, want: "1.2E3"},
		{name: "zero-digit", body: `<xsl:decimal-format zero-digit="&#x660;"/><xsl:template match="/"><xsl:value-of select="format-number(12, '&#x660;')"/></xsl:template>`, want: "\u0661\u0662"},
		{name: "zero-digit that is not a zero", body: `<xsl:decimal-format zero-digit="9"/>` + coreT, code: "XTSE1295"},
		{name: "zero-digit that is a letter", body: `<xsl:decimal-format zero-digit="x"/>` + coreT, code: "XTSE1295"},
	})
	dir := t.TempDir()
	specWrite(t, dir, "imp.xsl", specXML(`<xsl:decimal-format name="d" decimal-separator="," grouping-separator="."/>`))
	specRunAll(t, dir, []specCase{{name: "import precedence per property", want: "1.234,5 x", sheet: specXML(`<xsl:import href="imp.xsl"/><xsl:decimal-format name="d" decimal-separator="," NaN="x"/>
<xsl:template match="/"><xsl:value-of select="format-number(1234.5, '#.##0,0', 'd'), format-number(number('x'), '0', 'd')"/></xsl:template>`)}})
}

// xsl:strip-space and xsl:preserve-space (XSLT 3.0 §4.4.1): each form of a
// name test, and the more specific one deciding.
func TestCoreStripSpaceTests(t *testing.T) {
	const src = `<r xmlns:p="urn:f"><a> </a><p:a> </p:a><p:b> </p:b><c> </c></r>`
	show := `<xsl:template match="/"><xsl:value-of select="for $e in /*/* return string-length($e)"/></xsl:template>`
	run := func(decls, want string) coreCase {
		return coreCase{name: decls, body: decls + show, src: src, want: want}
	}
	coreRun(t, []coreCase{
		run(``, "1 1 1 1"),
		run(`<xsl:strip-space elements="*"/>`, "0 0 0 0"),
		run(`<xsl:strip-space elements="*:a"/>`, "0 0 1 1"),
		run(`<xsl:strip-space elements="f:*"/>`, "1 0 0 1"),
		run(`<xsl:strip-space elements="Q{urn:f}*"/>`, "1 0 0 1"),
		run(`<xsl:strip-space elements="Q{urn:f}b c"/>`, "1 1 0 0"),
		run(`<xsl:strip-space elements="*"/><xsl:preserve-space elements="*:a"/>`, "1 1 0 0"),
		run(`<xsl:strip-space elements="f:a"/><xsl:preserve-space elements="f:*"/>`, "1 0 1 1"),
		run(`<xsl:strip-space elements="*:a"/><xsl:preserve-space elements="*"/>`, "0 0 1 1"),
	})
	coreRun(t, []coreCase{
		{name: "Q{} without a name", body: `<xsl:strip-space elements="Q{urn:f"/>` + coreT, code: "XTSE0020"},
		{name: "no elements", body: `<xsl:strip-space/>` + coreT, code: "XTSE0010"},
	})
	// Import precedence comes before the specificity of the test.
	dir := t.TempDir()
	specWrite(t, dir, "imp.xsl", specXML(`<xsl:preserve-space elements="a"/>`))
	specRunAll(t, dir, []specCase{{name: "precedence first", src: src, want: "0 0 0 0", sheet: specXML(`<xsl:import href="imp.xsl"/><xsl:strip-space elements="*"/>` + show)}})
}

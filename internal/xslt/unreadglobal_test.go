package xslt

import (
	"strings"
	"testing"
)

// TestUnreadGlobals: a global variable or parameter that nothing refers to is
// not evaluated to find out whether that fails (XSLT 3.0 §2.14); one that is
// read, by whatever way, is.
func TestUnreadGlobals(t *testing.T) {
	const ns = `xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="f"`
	for _, c := range []struct{ name, decls, body, params, want string }{
		{"variable", `<xsl:variable name="v" select="xs:integer('x')"/>`, `ok`, "", "ok"},
		{"parameter", `<xsl:param name="v" select="normalize-space(/a/b)"/>`, `ok`, "", "ok"},
		{"variable that reads another", `<xsl:variable name="v" select="1 to 3"/><xsl:variable name="w" select="1 div ($v[2] - 2)"/>`, `ok`, "", "ok"},
		{"read by an expression", `<xsl:variable name="v" select="xs:integer('x')"/>`, `<xsl:value-of select="$v"/>`, "", "FORG0001"},
		{"read where it is not needed", `<xsl:variable name="v" select="xs:integer('x')"/>`, `<xsl:if test="/a/c"><xsl:value-of select="$v"/></xsl:if>ok`, "", "ok"},
		{"of a wrong type, not needed", `<xsl:variable name="v" as="xs:integer" select="'x'"/>`, `<xsl:if test="/a/c"><xsl:value-of select="$v"/></xsl:if>ok`, "", "ok"},
		{"of a wrong type", `<xsl:variable name="v" as="xs:integer" select="'x'"/>`, `<xsl:value-of select="$v"/>`, "", "XTTE0570"},
		{"read by another", `<xsl:variable name="v" select="xs:integer('x')"/><xsl:variable name="w" select="$v + 1"/>`, `<xsl:value-of select="$w"/>`, "", "FORG0001"},
		{"read within xsl:try", `<xsl:variable name="v" select="xs:integer('x')"/>`, `<xsl:try select="$v + 1"><xsl:catch select="'no'"/></xsl:try>`, "", "FORG0001"},
		{"the same error within xsl:try", `<xsl:variable name="v" select="xs:integer('x')"/>`, `<xsl:try select="xs:integer('x')"><xsl:catch select="'no'"/></xsl:try>`, "", "no"},
		{"bc: an unknown extension function, not needed", `<xsl:variable name="v" version="1.0"><xsl:value-of select="f:no()"/></xsl:variable>`, `<xsl:if test="/a/c"><xsl:value-of select="$v"/></xsl:if>ok`, "", "ok"},
		{"circular", `<xsl:variable name="v" select="$w"/><xsl:variable name="w" select="$v"/>`, `<xsl:value-of select="$w"/>`, "", "XTDE0640"},
		{"read by a pattern", `<xsl:variable name="v" select="xs:integer('x')"/><xsl:template match="b[$v = 1]">no</xsl:template>`, `<xsl:apply-templates select="a/b"/>`, "", "12"},
		{"read by the pattern of a key", `<xsl:variable name="v" select="xs:integer('x')"/><xsl:key name="k" match="b[$v = 1]" use="1"/>`, `<xsl:value-of select="count(key('k', 1))"/>`, "", "0"},
		{"raised on purpose", `<xsl:variable name="v" select="error()"/>`, `<xsl:if test="/a/c"><xsl:value-of select="$v"/></xsl:if>ok`, "", "FOER0000"},
		{"read by a value template", `<xsl:variable name="v" select="xs:integer('x')"/>`, `<e a="{$v}"/>`, "", "FORG0001"},
		{"read by a function", `<xsl:variable name="v" select="xs:integer('x')"/><xsl:function name="f:g"><xsl:sequence select="$v"/></xsl:function>`, `<xsl:value-of select="f:g()"/>`, "", "FORG0001"},
		{"read by a pattern's key", `<xsl:variable name="v" select="'1'"/><xsl:key name="k" match="b[. = $v]" use="1"/>`, `<xsl:value-of select="count(key('k', 1))"/>`, "", "1"},
		{"read under an EQName", `<xsl:variable name="f:v" select="7"/>`, `<xsl:value-of select="$Q{f}v"/>`, "", "7"},
		{"required", `<xsl:param name="v" required="yes"/>`, `ok`, "", "XTDE0050"},
		{"a value that does not fit", `<xsl:param name="v" as="xs:integer"/>`, `ok`, "x", "XTTE0590"},
	} {
		ss, err := CompileWith(`<xsl:stylesheet version="3.0" `+ns+` exclude-result-prefixes="#all">
<xsl:output omit-xml-declaration="yes"/>`+c.decls+`
<xsl:template match="/">`+c.body+`</xsl:template></xsl:stylesheet>`, "", CompileOptions{Features: &Features{BackwardsCompatible: strings.HasPrefix(c.name, "bc:")}})
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		e := Entry{}
		if c.params != "" {
			e.Params = map[string]string{"v": c.params}
		}
		res, err := ss.TransformEntry("<a><b>1</b><b>2</b></a>", e, "")
		got := ""
		if err != nil {
			got = err.Error()
		} else {
			got = res.Output
		}
		if err == nil && got != c.want || err != nil && !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestErrorPlaces: an error in the test of an xsl:when and one in a global
// variable say where they arose.
func TestErrorPlaces(t *testing.T) {
	for _, c := range []struct {
		sheet string
		line  int
	}{
		{`<xsl:template match="/"><a>
<xsl:choose>
<xsl:when test="false()"/>
<xsl:when test="xs:integer('x')"/>
</xsl:choose></a></xsl:template>`, 5},
		{`<xsl:template match="/"><xsl:value-of select="f:g()"/></xsl:template>
<xsl:function name="f:g" as="xs:string">
<xsl:choose>
<xsl:when test="xs:integer('x')"><xsl:sequence select="'1'"/></xsl:when>
<xsl:otherwise>x</xsl:otherwise></xsl:choose></xsl:function>`, 5},
		{`<xsl:variable name="v" as="xs:integer"
 select="'x'"/>
<xsl:template match="/">
<xsl:value-of select="$v"/></xsl:template>`, 2},
	} {
		ss, err := CompileFrom(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="f">
`+c.sheet+`</xsl:stylesheet>`, "")
		if err != nil {
			t.Fatal(err)
		}
		_, err = ss.TransformEntry("<a/>", Entry{}, "")
		ce, ok := err.(*CompileError)
		if !ok || ce.Line != c.line {
			t.Errorf("%v (%+v), want line %d: %s", err, ce, c.line, c.sheet)
		}
	}
}

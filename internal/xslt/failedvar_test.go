package xslt

import (
	"strings"
	"testing"
)

// A local variable that fails is an error where it is read, and only there; the
// type error of one that nothing refers to, where it is declared.
func TestFailingLocalVariables(t *testing.T) {
	const bad = `<xsl:variable name="v" select="xs:integer(@no)"/>`
	const try = `<xsl:try select="$v + 1"><xsl:catch select="'caught'"/></xsl:try>`
	for _, c := range []struct{ name, body, want string }{
		{"not needed", `<xsl:variable name="v" select="xs:integer('x')"/><xsl:if test="c">{$v}</xsl:if>ok`, "ok"},
		{"needed", `<xsl:variable name="v" select="xs:integer('x')"/><xsl:if test="b">{$v}</xsl:if>ok`, "FORG0001"},
		{"never read", `<xsl:variable name="v" select="xs:integer('x')"/>ok`, "ok"},
		{"never read, a type error", `<xsl:variable name="v" select="1 + 'x'"/>ok`, "XPTY0004"},
		{"of a wrong type", `<xsl:variable name="v" as="xs:integer" select="'x'"/><xsl:if test="c">{$v}</xsl:if>ok`, "ok"},
		{"of a wrong type, needed", `<xsl:variable name="v" as="xs:integer" select="'x'"/>{$v}`, "XTTE0570"},
		{"with a body", `<xsl:variable name="v" as="element()"><xsl:for-each select="b"><xsl:element name="{xs:integer('x')}"/></xsl:for-each></xsl:variable><xsl:if test="c">{$v}</xsl:if>ok`, "ok"},
		{"read by another", `<xsl:variable name="v" select="xs:integer('x')"/><xsl:variable name="w" select="$v + 1"/><xsl:if test="c">{$w}</xsl:if>ok`, "ok"},
		{"read by another that is needed", `<xsl:variable name="v" select="xs:integer('x')"/><xsl:variable name="w" select="$v + 1"/>{$w}`, "FORG0001"},
		{"raised on purpose", `<xsl:variable name="v" select="error()"/><xsl:if test="c">{$v}</xsl:if>ok`, "FOER0000"},
		{"xsl:try around the reader", `<xsl:variable name="v" select="xs:integer('x')"/>` + try, "FORG0001"},
		{"xsl:try around both", `<xsl:try><xsl:variable name="v" select="xs:integer('x')"/>{$v}<xsl:catch>caught</xsl:catch></xsl:try>`, "caught"},
		{"xsl:try within xsl:try", `<xsl:try><xsl:variable name="v" select="xs:integer('x')"/>` + try + `<xsl:catch>outer</xsl:catch></xsl:try>`, "outer"},
		{"the same error within xsl:try", `<xsl:variable name="v" select="xs:integer('x')"/><xsl:try select="xs:integer('x')"><xsl:catch select="'caught'"/></xsl:try><xsl:if test="c">{$v}</xsl:if>`, "caught"},
		{"in a function called in xsl:try", `<xsl:try select="f:f(.)"><xsl:catch select="'caught'"/></xsl:try>`, "caught"},
		{"for some items", `<xsl:for-each select="b"><xsl:variable name="v" select="xs:integer(.)"/><xsl:if test=". castable as xs:integer">{$v + 1};</xsl:if></xsl:for-each>`, "2;3;"},
		{"by a function item", `<xsl:variable name="v" select="xs:integer('x')"/><xsl:variable name="g" select="function() { $v }"/><xsl:if test="c">{$g()}</xsl:if>ok`, "ok"},
		{"by a function item that is called", `<xsl:variable name="v" select="xs:integer('x')"/><xsl:variable name="g" select="function() { $v }"/>{$g()}`, "FORG0001"},
		{"handed on", `<xsl:variable name="v" select="xs:integer('x')"/><xsl:call-template name="t"><xsl:with-param name="p" select="$v"/></xsl:call-template>`, "FORG0001"},
		{"hiding another", `<xsl:variable name="v" select="1"/><xsl:variable name="v" select="xs:integer('x')"/>{$v}`, "FORG0001"},
	} {
		ss, err := CompileFrom(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="f" exclude-result-prefixes="#all" expand-text="yes">
<xsl:output method="text"/>
<xsl:function name="f:f"><xsl:param name="n"/>`+strings.Replace(bad, "@no", "'x'", 1)+`<xsl:sequence select="$n, $v"/></xsl:function>
<xsl:template name="t"><xsl:param name="p"/>t</xsl:template>
<xsl:template match="/a">`+c.body+`</xsl:template></xsl:stylesheet>`, "")
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		out := ""
		if res, rerr := ss.TransformEntry("<a><b>1</b><b>x</b><b>2</b></a>", Entry{}, ""); rerr != nil {
			err, out = rerr, rerr.Error()
		} else {
			out = res.Output
		}
		if err == nil && out != c.want || err != nil && !strings.Contains(out, c.want) {
			t.Errorf("%s: %q, want %q", c.name, out, c.want)
		}
	}
}

package xslt

import (
	"strings"
	"testing"
)

// The value of an xsl:with-param belongs to the instruction it is written in: it
// is evaluated in the mode, with the template rule, group and merge group of that
// one, not of the template invoked.
func TestWithParamContext(t *testing.T) {
	const h = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output omit-xml-declaration="yes"/>
		<xsl:template match="b"><xsl:param name="p"/>[<xsl:sequence select="$p"/>]</xsl:template>
		<xsl:template match="b" priority="-1">wrong</xsl:template>
		<xsl:template match="b" mode="m"><xsl:param name="p"/>[<xsl:sequence select="$p"/>]</xsl:template>
		<xsl:template match="a" priority="-1" mode="#all">low</xsl:template>
		<xsl:template match="c" mode="n">n</xsl:template><xsl:template match="c" mode="m">m</xsl:template><xsl:template match="c">d</xsl:template>
		<xsl:template name="t"><xsl:param name="p"/>[<xsl:sequence select="$p"/>]</xsl:template>`
	for _, c := range []struct{ rules, want string }{
		{`<xsl:template match="a"><xsl:apply-templates select="b"><xsl:with-param name="p"><xsl:next-match/></xsl:with-param></xsl:apply-templates></xsl:template>`, "[low]"},
		{`<xsl:template match="a"><xsl:call-template name="t"><xsl:with-param name="p"><xsl:next-match/></xsl:with-param></xsl:call-template></xsl:template>`, "[low]"},
		{`<xsl:template match="a"><xsl:apply-templates select="." mode="n"/></xsl:template><xsl:template match="a" mode="n">
			<xsl:apply-templates select="b" mode="m"><xsl:with-param name="p"><xsl:apply-templates select="../a/c" mode="#current"/></xsl:with-param></xsl:apply-templates></xsl:template>`, "[n]"},
		{`<xsl:template match="a"><xsl:for-each-group select="c" group-by="7"><xsl:apply-templates select="../b"><xsl:with-param name="p" select="current-grouping-key()"/></xsl:apply-templates></xsl:for-each-group></xsl:template>`, "[7]"},
		{`<xsl:template match="a"><xsl:merge><xsl:merge-source select="c"><xsl:merge-key select="8"/></xsl:merge-source><xsl:merge-action>
			<xsl:call-template name="t"><xsl:with-param name="p" select="current-merge-key(), count(current-merge-group())"/></xsl:call-template>
			<xsl:apply-templates select="../b"><xsl:with-param name="p"><xsl:sequence select="current-merge-key()"/></xsl:with-param></xsl:apply-templates></xsl:merge-action></xsl:merge></xsl:template>`, "[8 1][8]"},
		// Once, however many nodes there are, also through the built-in rules.
		{`<xsl:template match="a"><xsl:variable name="x"><b/><q><b/><b/></q></xsl:variable><xsl:apply-templates select="$x"><xsl:with-param name="p" as="element()"><z/></xsl:with-param></xsl:apply-templates></xsl:template>
			<xsl:template match="b" priority="3"><xsl:param name="p"/><xsl:value-of select="generate-id($p), ''"/></xsl:template>`, "same"},
	} {
		got := crRun(t, h+c.rules+`</xsl:stylesheet>`, `<a><b/><c/></a>`, false)
		if c.want == "same" {
			if f := strings.Fields(got); len(f) != 3 || f[0] != f[1] || f[1] != f[2] {
				t.Errorf("evaluated more than once: %s", got)
			}
		} else if got != c.want {
			t.Errorf("%s\ngave %s, want %s", c.rules, got, c.want)
		}
	}
}

// What xsl:non-matching-substring, xsl:sort and xsl:merge-key clear, and what not.
func TestClearedContext(t *testing.T) {
	const h = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output omit-xml-declaration="yes"/>
		<xsl:template match="c" mode="n">n</xsl:template><xsl:template match="c">d</xsl:template>
		<xsl:template match="/"><xsl:apply-templates select="a" mode="n"/></xsl:template>`
	for _, c := range []struct{ body, want string }{
		{`<xsl:analyze-string select="'a'" regex="a"><xsl:matching-substring><xsl:analyze-string select="'xyx'" regex="y"><xsl:non-matching-substring>(<xsl:value-of select="regex-group(0)"/>)</xsl:non-matching-substring></xsl:analyze-string><xsl:value-of select="regex-group(0)"/></xsl:matching-substring></xsl:analyze-string>`, "()()a"},
		{`<xsl:merge><xsl:merge-source select="c"><xsl:merge-key><xsl:apply-templates select="." mode="#current"/></xsl:merge-key></xsl:merge-source><xsl:merge-action><xsl:value-of select="current-merge-key()"/></xsl:merge-action></xsl:merge>`, "n"},
		{`<xsl:perform-sort select="'n', 'c'"><xsl:sort><xsl:variable name="v"><xsl:apply-templates select="$c" mode="#current"/></xsl:variable><xsl:sequence select="if ($v = .) then 1 else 2"/></xsl:sort></xsl:perform-sort>`, "n c"},
	} {
		if got := crRun(t, h+`<xsl:variable name="c" select="/a/c"/><xsl:template match="a" mode="n">`+c.body+`</xsl:template></xsl:stylesheet>`, `<a><c/></a>`, false); got != c.want {
			t.Errorf("%s\ngave %s, want %s", c.body, got, c.want)
		}
	}
}

// A function called dynamically has nothing of the XSLT part of the dynamic
// context (XSLT 3.0 §5.3.4), be it an inline function, a named function reference
// or a partial application.
func TestDynamicCallsClearContext(t *testing.T) {
	const h = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output omit-xml-declaration="yes"/><xsl:template match="a">`
	group := func(e string) string {
		return `<xsl:for-each-group select="b" group-by="@k"><xsl:value-of select="` + e + `"/></xsl:for-each-group>`
	}
	merge := func(e string) string {
		return `<xsl:merge><xsl:merge-source name="s" select="b" sort-before-merge="yes"><xsl:merge-key select="@k"/></xsl:merge-source><xsl:merge-action><xsl:value-of select="` + e + `"/></xsl:merge-action></xsl:merge>`
	}
	regex := func(e string) string {
		return `<xsl:analyze-string select="'x'" regex="(x)"><xsl:matching-substring>[<xsl:value-of select="` + e + `"/>]</xsl:matching-substring></xsl:analyze-string>`
	}
	for _, c := range []struct{ body, want string }{
		{group("let $g := current-group() return (function() { count($g) })()"), "2"},
		{group("(function() { count(current-group()) })()"), "XTDE1061"},
		{group("for-each(1, function($i) { current-grouping-key() })"), "XTDE1071"},
		{group("current-group#0()"), "XTDE1061"},
		{merge("(function() { count(current-merge-group()) })()"), "XTDE3480"},
		{merge("count(current-merge-group#1('s'))"), "XTDE3480"},
		{merge("(let $f := current-merge-group(?) return $f('s'))"), "XTDE3480"},
		{merge("for-each(1, function($i) { current-merge-key() })"), "XTDE3510"},
		{merge("count(current-merge-group('s')), current-merge-key()"), "2 1"},
		{regex("regex-group(1)"), "[x]"},
		{regex("(function() { regex-group(1) })()"), "[]"},
		{regex("(let $f := regex-group(?) return $f(1))"), "[]"},
		{regex("generate-id() = generate-id()"), "XPTY0004"},
	} {
		xsl := h + c.body + `</xsl:template></xsl:stylesheet>`
		const src = `<a><b k="1"/><b k="1"/></a>`
		if got := crRun(t, xsl, src, false); got != c.want && !(c.want[0] == 'X' && strings.Contains(got, c.want)) {
			t.Errorf("%s\ngave %s, want %s", c.body, got, c.want)
		}
	}
}

// An argument of a stylesheet function that cannot be converted: the error of the
// atomization or cast that failed, else XPTY0004 (XPath 3.1 §3.1.5.2).
func TestStylesheetFunctionArgumentErrors(t *testing.T) {
	for _, c := range []struct{ as, arg, want string }{
		{"xs:integer", "xs:untypedAtomic('zz')", "FORG0001"},
		{"xs:integer", "/a", "FORG0001"},
		{"xs:integer", "'1'", "XPTY0004"},
		{"xs:integer", "1, 2", "XPTY0004"},
		{"xs:string", "map{}", "FOTY0013"},
		{"xs:QName", "/a", "XPTY0117"},
		{"map(*)", "1", "XPTY0004"},
	} {
		got := crRun(t, `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="f">
			<xsl:function name="f:f"><xsl:param name="p" as="`+c.as+`"/>ok</xsl:function>
			<xsl:template match="/"><xsl:value-of select="f:f((`+c.arg+`))"/></xsl:template></xsl:stylesheet>`, `<a>x</a>`, false)
		if !strings.Contains(got, c.want) {
			t.Errorf("%s as %s: %s, want %s", c.arg, c.as, got, c.want)
		}
	}
}

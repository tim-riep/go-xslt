package xslt

import (
	"strings"
	"testing"
)

// An element a function or a typed template has just made is put into the content it is
// given to, where otherwise a copy of it is: nothing may tell the two apart.
func TestGraftedElementsAreLikeCopies(t *testing.T) {
	makers := []string{
		`<e a="{$i}"/>`,
		`<e xmlns=""><f/></e>`,
		`<e xmlns="u:d" xmlns:q="u:q"><q:f q:a="1"/>text</e>`,
		`<p:e xmlns:p="u:p2"><e/></p:e>`,
		`<xsl:element name="p:e" namespace="u:p3"><xsl:namespace name="z" select="'u:z'"/><g xmlns="u:d"/></xsl:element>`,
		`<e xml:base="http://b/"><f/></e><e xml:id="i{$i}"/>`,
		`<e xsl:inherit-namespaces="no" xmlns:n="u:n"><f xmlns=""/></e>`,
		`<xsl:attribute name="at" select="$i"/><e/>`,
		`<xsl:for-each select="1 to 3"><e n="{.}"/>-</xsl:for-each><xsl:comment>c</xsl:comment>`,
		`<xsl:copy select="$doc/*/*[1]" copy-namespaces="yes"><xsl:sequence select="$doc/*/@*"/><x/></xsl:copy>`,
		`<xsl:if test="$i gt 1"><e><xsl:sequence select="f:make($i - 1)"/></e></xsl:if>`,
		`<xsl:choose><xsl:when test="$i = 2"><e><xsl:sequence select="for $k in 1 to 2 return f:make($k * 2 - 1), f:make(1)"/></e></xsl:when><xsl:otherwise><d/></xsl:otherwise></xsl:choose>`,
		`<xsl:variable name="v" as="element()*"><e/><e/></xsl:variable><xsl:sequence select="$v, $v[1]"/>`,
		`<xsl:sequence select="$kept"/>`,
		`<e/><xsl:sequence select="$kept, $kept"/>`,
		`<xsl:sequence select="f:id($kept)"/>`,
		`<e><xsl:sequence select="f:id(f:one())"/></e>`,
	}
	uses := []string{
		`<xsl:sequence select="f:make($i)"/>`,
		`<xsl:sequence select="for $k in 1 to 3 return f:make($k)"/>`,
		`<xsl:sequence select="(1 to 3) ! f:make(.), f:make(2)"/>`,
		`<xsl:sequence select="let $m := f:make(2) return ($m, $m)"/>`,
		`<xsl:sequence select="if ($i = 2) then f:make(2) else ()"/>`,
		`<xsl:variable name="v" select="f:make(2)"/><xsl:sequence select="$v"/><xsl:sequence select="$v"/>`,
		`<xsl:call-template name="t"><xsl:with-param name="i" select="$i"/></xsl:call-template>`,
		`<xsl:call-template name="t2"><xsl:with-param name="i" select="$i"/></xsl:call-template>`,
		`<xsl:apply-templates select="$doc/*/*"><xsl:with-param name="i" select="$i"/></xsl:apply-templates>`,
		`<xsl:call-template name="t3"><xsl:with-param name="i" select="$i"/></xsl:call-template>`,
		`<xsl:call-template name="t4"><xsl:with-param name="i" select="$i"/></xsl:call-template>`,
		`<xsl:call-template name="t5"><xsl:with-param name="i" select="$i"/></xsl:call-template>`,
		`<xsl:call-template name="t6"><xsl:with-param name="i" select="$i"/></xsl:call-template>`,
		`<xsl:call-template name="t7"><xsl:with-param name="i" select="$i"/></xsl:call-template>`,
		`<xsl:call-template name="t8"><xsl:with-param name="i" select="$i"/></xsl:call-template>`,
		`<xsl:call-template name="t10"/>`,
		`<xsl:call-template name="t9"><xsl:with-param name="i" select="$i"/></xsl:call-template>`,
	}
	places := []string{
		`<o xmlns:o1="u:1">USE</o>`,
		`<o xmlns="u:o">USE<z/></o>`,
		`<o xsl:inherit-namespaces="no" xmlns:o1="u:1"><i>USE</i>USE</o>`,
		`<xsl:element name="p:o" namespace="u:pp"><xsl:namespace name="q" select="'u:other'"/>USE</xsl:element>`,
		`<xsl:document>USE</xsl:document>`,
		`<o xml:base="http://o/a/">USE</o>`,
	}
	n, moved := 0, 0
	for _, maker := range makers {
		for _, use := range uses {
			for _, place := range places {
				sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:f="f" xmlns:s="u:s" exclude-result-prefixes="f">
<xsl:variable name="doc" select="/"/>
<xsl:variable name="kept" as="element()*" select="f:one()"/>
<xsl:function name="f:one"><k xmlns:k="u:k"><l/></k></xsl:function>
<xsl:function name="f:id"><xsl:param name="x"/><xsl:sequence select="$x"/></xsl:function>
<xsl:function name="f:make" as="node()*"><xsl:param name="i"/>MAKER</xsl:function>
<xsl:template name="t" as="node()*"><xsl:param name="i"/>MAKER</xsl:template>
<xsl:template name="t2" as="node()*"><xsl:param name="i"/><xsl:call-template name="t"><xsl:with-param name="i" select="$i"/></xsl:call-template></xsl:template>
<xsl:template name="t3" as="node()*"><xsl:param name="i"/><xsl:call-template name="t"><xsl:with-param name="i" select="$i"/></xsl:call-template><y/><xsl:apply-templates select="$doc/*/*[1]"><xsl:with-param name="i" select="$i"/></xsl:apply-templates><xsl:call-template name="t"><xsl:with-param name="i" select="$i"/></xsl:call-template></xsl:template>
<xsl:template name="t4" as="element()*"><xsl:param name="i"/><xsl:apply-templates select="$doc/*/*" mode="m"><xsl:with-param name="i" select="$i"/></xsl:apply-templates></xsl:template>
<xsl:template match="*" mode="m"><xsl:param name="i"/><xsl:variable name="v" as="node()*"><xsl:call-template name="t"><xsl:with-param name="i" select="$i"/></xsl:call-template></xsl:variable><xsl:sequence select="$v[. instance of element()], $v[. instance of element()][1]"/></xsl:template>
<xsl:template name="t5" as="node()*"><xsl:param name="i"/><xsl:variable name="v" as="node()*"><xsl:call-template name="t"><xsl:with-param name="i" select="$i"/></xsl:call-template></xsl:variable><xsl:if test="$i"><xsl:sequence select="$v, f:two()"/></xsl:if></xsl:template>
<xsl:template name="t6" as="node()*"><xsl:param name="i"/><xsl:sequence select="f:two(), $twice"/></xsl:template>
<xsl:template name="t7" as="node()*"><xsl:param name="i"/><xsl:try><xsl:call-template name="t"><xsl:with-param name="i" select="$i"/></xsl:call-template><xsl:catch/></xsl:try><xsl:where-populated><xsl:call-template name="t"><xsl:with-param name="i" select="$i"/></xsl:call-template></xsl:where-populated></xsl:template>
<xsl:template name="t8" as="node()*"><xsl:param name="i"/><xsl:choose><xsl:when test="empty((f:two(), 1))"/><xsl:otherwise><xsl:call-template name="t2"><xsl:with-param name="i" select="$i"/></xsl:call-template></xsl:otherwise></xsl:choose></xsl:template>
<xsl:template name="t9" as="node()*"><xsl:param name="i"/><xsl:for-each select="1 to 2"><xsl:sort select="-."/><xsl:call-template name="t8"><xsl:with-param name="i" select="$i"/></xsl:call-template></xsl:for-each></xsl:template>
<xsl:template name="t10" as="node()*"><xsl:call-template name="t11"/><xsl:call-template name="t11"/></xsl:template>
<xsl:template name="t11" as="node()*"><xsl:call-template name="t12"/></xsl:template>
<xsl:template name="t12" as="node()*"><xsl:sequence select="f:cached(2)"/></xsl:template>
<xsl:function name="f:cached" as="node()*" cache="yes" new-each-time="no"><xsl:param name="i"/><xsl:call-template name="t"><xsl:with-param name="i" select="$i"/></xsl:call-template></xsl:function>
<xsl:variable name="twice" as="node()*"><xsl:call-template name="t"><xsl:with-param name="i" select="2"/></xsl:call-template></xsl:variable>
<xsl:function name="f:two" as="node()*"><xsl:call-template name="t"><xsl:with-param name="i" select="2"/></xsl:call-template></xsl:function>
<xsl:template match="*" as="node()*"><xsl:param name="i"/>MAKER</xsl:template>
<xsl:template match="/"><xsl:variable name="i" select="2"/><xsl:variable name="r">` + place + `</xsl:variable>
<r><xsl:copy-of select="$r"/><xsl:copy-of select="$kept"/><xsl:for-each select="$r//node(), $kept/descendant-or-self::*"><n in="{sort(in-scope-prefixes(.) ! (. || '=' || namespace-uri-for-prefix(., current()))) ! string()}" base="{base-uri(.)}" up="{count(ancestor::node())}" at="{count(preceding::node())}" same="{count(. | $r//node())}" kids="{*/name()}" id="{count(id('i2', .))}"/></xsl:for-each></r></xsl:template>
</xsl:stylesheet>`
				sheet = strings.ReplaceAll(strings.ReplaceAll(sheet, "USE", use), "MAKER", maker)
				sheet = strings.ReplaceAll(sheet, `in="{sort(in-scope-prefixes(.) ! (. || '=' || namespace-uri-for-prefix(., current()))) ! string()}"`, `in="{if (. instance of element()) then for $e in ., $p in sort(in-scope-prefixes($e)) return $p || '=' || namespace-uri-for-prefix($p, $e) else ()}"`)
				ss, err := Compile(sheet)
				if err != nil {
					t.Fatalf("%s: %v", maker, err)
				}
				run := func() string {
					out, _, err := ss.Transform(`<d a="1" xmlns:sd="u:sd"><c b="2"/><c/></d>`, nil)
					if err != nil {
						return "error " + err.Error()
					}
					return out
				}
				noteGraft = func() { moved++ }
				got := run()
				noteGraft = nil
				disableGraft = true
				want := run()
				disableGraft = false
				if got != want {
					at := 0
					for at < len(got) && at < len(want) && got[at] == want[at] {
						at++
					}
					at = max(0, at-100)
					t.Errorf("%s\n in %s\n through %s:\n grafted %.300s\n copied  %.300s", maker, place, use, got[at:], want[at:])
				}
				n++
			}
		}
	}
	t.Log(n, "compared,", moved, "elements grafted")
	if moved < 1000 {
		t.Error("too few elements were grafted")
	}
}

package xslt

import (
	"strings"
	"testing"
)

// After an error is caught nothing of what the failed instructions had set in the
// dynamic context is left.
func TestTryRestoresTheContext(t *testing.T) {
	const fail = `<xsl:sequence select="error()"/>`
	inner := []string{
		`<xsl:for-each-group select="1 to 6" group-by=". mod 2">` + fail + `</xsl:for-each-group>`,
		`<xsl:for-each-group select="1 to 6" group-by=". mod 2"><xsl:sort select="error()"/></xsl:for-each-group>`,
		`<xsl:for-each-group select="1 to 6" group-adjacent="error()">x</xsl:for-each-group>`,
		`<xsl:for-each select="1 to 6">` + fail + `</xsl:for-each>`,
		`<xsl:for-each select="1 to 6"><xsl:sort select="error()"/></xsl:for-each>`,
		`<xsl:iterate select="1 to 6"><xsl:param name="v" select="7"/>` + fail + `</xsl:iterate>`,
		`<xsl:iterate select="1 to 6"><xsl:param name="v" select="7"/><xsl:on-completion>` + fail + `</xsl:on-completion></xsl:iterate>`,
		`<xsl:analyze-string select="'xyz'" regex="(y)"><xsl:matching-substring>` + fail + `</xsl:matching-substring></xsl:analyze-string>`,
		`<xsl:analyze-string select="'xyz'" regex="(y)"><xsl:non-matching-substring>` + fail + `</xsl:non-matching-substring></xsl:analyze-string>`,
		`<xsl:merge><xsl:merge-source select="1 to 3"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-action>` + fail + `</xsl:merge-action></xsl:merge>`,
		`<xsl:merge><xsl:merge-source for-each-item="1 to 3" select="."><xsl:merge-key select="error()"/></xsl:merge-source><xsl:merge-action/></xsl:merge>`,
		`<xsl:apply-templates select="." mode="bad"><xsl:with-param name="tun" select="'no'" tunnel="yes"/></xsl:apply-templates>`,
		`<xsl:call-template name="bad"><xsl:with-param name="tun" select="'no'" tunnel="yes"/></xsl:call-template>`,
		`<xsl:next-match><xsl:with-param name="fail" select="true()"/><xsl:with-param name="tun" select="'no'" tunnel="yes"/></xsl:next-match>`,
		`<xsl:variable name="v" as="xs:integer"><xsl:sequence select="error()"/></xsl:variable><xsl:value-of select="$v"/>`,
		`<xsl:variable name="v"><a><b>` + fail + `</b></a></xsl:variable><xsl:value-of select="$v"/>`,
		`<xsl:variable name="v" select="1"/><xsl:value-of select="f:bad($v)"/>`,
		`<xsl:value-of select="f:deep(20)"/>`,
		`<xsl:value-of select="(1 to 5) ! f:bad(.)"/>`,
		`<xsl:value-of select="for-each(1 to 5, f:bad#1)"/>`,
		`<xsl:value-of select="sort(1 to 5, (), function($x) { error() })"/>`,
		`<xsl:value-of select="key('badkey', 'x')"/>`,
		`<xsl:value-of select="count(key('typekey', 'x'))"/>`,
		`<xsl:value-of select="/r/a/accumulator-before('badacc')"/>`,
		`<xsl:evaluate xpath="'error()'"/>`,
		`<xsl:evaluate xpath="'f:bad(1)'"/>`,
		`<xsl:result-document href="n">` + fail + `</xsl:result-document>`,
		`<xsl:result-document href="n"><xsl:for-each select="1 to 2"><xsl:result-document href="m{.}">` + fail + `</xsl:result-document></xsl:for-each></xsl:result-document>`,
		`<xsl:source-document href="nowhere.xml">x</xsl:source-document>`,
		`<xsl:document>` + fail + `</xsl:document>`,
		`<xsl:copy><xsl:attribute name="a">` + fail + `</xsl:attribute></xsl:copy>`,
		`<xsl:where-populated><a>` + fail + `</a></xsl:where-populated>`,
		`<a><xsl:on-empty>` + fail + `</xsl:on-empty></a>`,
		`<xsl:fork><xsl:sequence>x</xsl:sequence><xsl:sequence>` + fail + `</xsl:sequence></xsl:fork>`,
		`<xsl:map><xsl:map-entry key="1"><xsl:map><xsl:map-entry key="error()"/></xsl:map></xsl:map-entry></xsl:map>`,
		`<xsl:number value="error()"/>`,
		`<xsl:number select="error()"/>`,
		`<xsl:message terminate="yes">x</xsl:message>`,
		`<xsl:assert test="false()">x</xsl:assert>`,
		`<xsl:perform-sort select="1 to 3"><xsl:sort select="error()"/></xsl:perform-sort>`,
		`<xsl:value-of select="transform(map{'stylesheet-text': '&lt;x/>'})"/>`,
	}
	const state = `[<xsl:value-of select="'V', $v, 'P', position(), last(), 'C', name(), 'R', regex-group(1), 'O', substring-after(current-output-uri(), 'out/'), 'K', count(key('k', 'x')), accumulator-before('acc'), 'M'" separator=","/>NEXT<xsl:try select="'G', current-group(), current-grouping-key()"><xsl:catch select="string($err:code)" xmlns:err="http://www.w3.org/2005/xqt-errors"/></xsl:try><xsl:try select="'E', current-merge-key()"><xsl:catch select="0"/></xsl:try><xsl:apply-templates select="b" mode="#current"/><xsl:iterate select="1 to 2"><xsl:param name="q" select="0"/><xsl:on-completion select="$q"/><xsl:next-iteration><xsl:with-param name="q" select="$q + ."/></xsl:next-iteration></xsl:iterate><xsl:sequence select="fold-left(1 to 3, 0, function($a, $b) { $a + $b + $v })"/>]`
	places := []string{
		`BODY`,
		`<xsl:for-each-group select="1 to 5" group-by=". mod 2"><xsl:variable name="g" select="current-group()"/><xsl:for-each select="$n">BODY</xsl:for-each></xsl:for-each-group>`,
		`<xsl:for-each select="$n, $n"><xsl:sort select="name()"/>BODY</xsl:for-each>`,
		`<xsl:result-document href="sec{position()}">BODY</xsl:result-document>BODY`,
		`<xsl:variable name="tree"><t>BODY</t></xsl:variable><xsl:copy-of select="$tree"/>`,
	}
	run := func(place, body string) string {
		t.Helper()
		next := `<xsl:next-match/>`
		if strings.Contains(place, "<xsl:for-each") {
			next = "Nyes" // there is no current template rule in it
		}
		rr, err := coreEntry(t, `<xsl:stylesheet version="3.0" xmlns:xsl="`+NS+`" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="urn:f" exclude-result-prefixes="#all">
<xsl:output omit-xml-declaration="yes"/>
<xsl:key name="k" match="a" use="'x'"/><xsl:key name="badkey" match="a" use="error()"/><xsl:key name="typekey" match="a" use="@none + xs:date('2000-01-01')"/><xsl:key name="typekey" match="b" use="1 + 'x'"/>
<xsl:accumulator name="acc" initial-value="0"><xsl:accumulator-rule match="*" select="$value + 1"/></xsl:accumulator>
<xsl:accumulator name="badacc" initial-value="0"><xsl:accumulator-rule match="a" select="error()"/></xsl:accumulator>
<xsl:function name="f:bad"><xsl:param name="x"/><xsl:variable name="v" select="99"/><xsl:sequence select="$x, error()"/></xsl:function>
<xsl:function name="f:deep"><xsl:param name="x"/><xsl:sequence select="if ($x = 0) then error() else (f:deep($x - 1), $x)"/></xsl:function>
<xsl:mode use-accumulators="#all"/>
<xsl:template match="b" mode="#all"><xsl:param name="tun" tunnel="yes"/><xsl:value-of select="'B', $tun"/></xsl:template>
<xsl:template match="*" mode="bad"><xsl:variable name="v" select="99"/>`+fail+`</xsl:template>
<xsl:template name="bad"><xsl:param name="v" select="99"/>`+fail+`</xsl:template>
<xsl:template match="a" priority="-9"><xsl:param name="fail" select="false()"/><xsl:param name="tun" tunnel="yes"/>N<xsl:value-of select="$tun"/><xsl:if test="$fail">`+fail+`</xsl:if></xsl:template>
<xsl:template match="/"><o><xsl:apply-templates select="r/a"><xsl:with-param name="tun" select="'yes'" tunnel="yes"/></xsl:apply-templates></o></xsl:template>
<xsl:template match="a"><xsl:variable name="v" select="7"/><xsl:variable name="n" select="."/>`+strings.NewReplacer("BODY", strings.ReplaceAll(body, "NEXT", next)).Replace(place)+`</xsl:template></xsl:stylesheet>`, `<r><a><b/></a><a/></r>`, Entry{BaseOutputURI: "file:///out/main"})
		if err != nil {
			t.Fatalf("%v: %s", err, body)
		}
		got := rr.Output
		for _, d := range rr.Secondary {
			got += "|" + d.Href + "=" + d.Content
		}
		return got
	}
	for _, place := range places {
		want := run(place, state)
		if !strings.Contains(want, "Nyes") {
			t.Fatalf("no state: %s", want)
		}
		for _, in := range inner {
			for _, body := range []string{
				`<xsl:try>x` + in + `<xsl:catch/></xsl:try>` + state,
				`<xsl:try>x` + in + `<xsl:catch>` + state + `</xsl:catch></xsl:try>`,
				// The same with nothing wrong, for what an instruction leaves behind.
				`<xsl:variable name="unused"><xsl:try>` + strings.ReplaceAll(in, "error()", "()") + `<xsl:catch/></xsl:try></xsl:variable><xsl:value-of select="string($unused)[. = '-']"/>` + state,
			} {
				if got := run(place, body); got != want {
					t.Errorf("%s in %s\n got %s\nwant %s", in, place, got, want)
				}
			}
		}
	}
}

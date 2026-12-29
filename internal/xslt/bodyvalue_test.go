package xslt

import (
	"fmt"
	"strings"
	"testing"
)

// A body's value computed without a tree, or with its long part kept out of
// one, against the value collected in the tree.
func TestBodyValueMatchesTree(t *testing.T) {
	bodies := []string{
		`<xsl:variable name="v" select="@id"/><xsl:sequence select="$v"/>`,
		`<xsl:variable name="v" select="1 to $n"/><xsl:variable name="w">x</xsl:variable><xsl:sequence select="$v, string($w)"/>`,
		`<xsl:variable name="v" select="$n"/><xsl:if test="$v = 3"><xsl:variable name="w" select="*"/><xsl:sequence select="$w"/></xsl:if>`,
		`<xsl:choose><xsl:when test="$n = 1"/><xsl:when test="$n = 2"><xsl:sequence select="1.5"/></xsl:when><xsl:otherwise><xsl:variable name="z" select="a"/><xsl:sequence select="$z/text(), $z/@id"/></xsl:otherwise></xsl:choose>`,
		`<xsl:if test="$n = 2"><xsl:sequence select="'a', 'b'"/></xsl:if>`,
		`<xsl:variable name="v" select="$n"/>`,
		`<xsl:if test="$n = 2"><xsl:sequence select="@id"/></xsl:if>`,
		`<xsl:sequence select="$many"/><x n="{$n}"/>`,
		`<y/><xsl:sequence select="$many"/>`,
		`<y/>t<xsl:sequence select="$many"/><xsl:sequence select="$many[1]"/>u<x/>`,
		`<xsl:attribute name="q" select="1"/><xsl:sequence select="$many"/><xsl:attribute name="r" select="2"/><xsl:sequence select="$many/@id"/>`,
		`<xsl:sequence select="$many/@id"/><xsl:sequence select="5"/>`,
		`<xsl:sequence select="$many"/><xsl:copy-of select="$many[position() lt 3]"/>`,
		`<xsl:sequence select="$many/text()"/><xsl:text>z</xsl:text>`,
		`<xsl:sequence select="$many"/><xsl:for-each select="1 to 3"><xsl:sequence select="."/></xsl:for-each>`,
		`<xsl:variable name="v" select="1 to 40"/><xsl:sequence select="$v"/><x/>`,
		`<xsl:sequence select="map{'a': 1}"/><xsl:sequence select="[1, 2]"/>`,
		`<xsl:variable name="v" select="map{'a': 1}, [1, 2]"/><xsl:sequence select="$v"/>`,
		`<xsl:sequence select="$many"/><xsl:sequence select="1 div 0"/>`,
		`<xsl:variable name="v" select="/"/><xsl:sequence select="$v"/>`,
		`<xsl:if test="$n = 2">text</xsl:if>`,
		`<xsl:variable name="v" select="$n"/><xsl:value-of select="$v, @id"/>`,
		`<xsl:choose><xsl:when test="$n = 1"><xsl:text>5</xsl:text></xsl:when><xsl:when test="$n = 2"><xsl:value-of select="()"/></xsl:when><xsl:otherwise><xsl:value-of select="$n, $n" separator=""/></xsl:otherwise></xsl:choose>`,
		`<xsl:value-of select="map{}"/>`,
		`<xsl:for-each select="$many"><xsl:sequence select="."/></xsl:for-each>`,
		`<xsl:for-each select="$many"><xsl:sort select="string-length(@id)" order="descending"/><xsl:sort select="@id"/><xsl:sequence select="."/></xsl:for-each>`,
		`<xsl:for-each select="$many/a"><xsl:sort select="number(substring(@id, 2)) mod 7" data-type="number"/><xsl:variable name="v" select=".."/><xsl:sequence select="$v/@id, $v"/></xsl:for-each>`,
		`<xsl:for-each select="1 to $n"><xsl:sequence select="."/></xsl:for-each>`,
		`<xsl:for-each select="3, 'b', 2.5"><xsl:if test="position() ne $n"><xsl:sequence select="., position(), last()"/></xsl:if></xsl:for-each>`,
		`<xsl:for-each select="1 to $n"><xsl:sort select="-."/><xsl:value-of select="."/></xsl:for-each>`,
		`<xsl:for-each select="$many[position() le $n]"><xsl:variable name="i" select="."/><xsl:for-each select="1 to 2"><xsl:choose><xsl:when test=". = 1"><xsl:sequence select="$i"/></xsl:when><xsl:otherwise>x</xsl:otherwise></xsl:choose></xsl:for-each></xsl:for-each>`,
		`<xsl:for-each select="map{'a': 1}, [1, 2], 3"><xsl:sequence select="."/></xsl:for-each>`,
		`<xsl:for-each select="$many/text(), $many/a/text()"><xsl:sequence select="."/></xsl:for-each>`,
		`<xsl:for-each select="$many"><xsl:sequence select="1 div 0"/></xsl:for-each>`,
		`<xsl:for-each select="()"><xsl:sequence select="."/></xsl:for-each>`,
		`<xsl:variable name="v" select="2"/><xsl:for-each select="$many[@id = $v]/@id"><xsl:sequence select="."/></xsl:for-each>`,
		`<xsl:sequence select="$n"/><xsl:sequence select="@id, 'b'"/>`,
		`<xsl:sequence select="1"/>t<xsl:sequence select="2, 3"/><xsl:value-of select="$n"/><xsl:text>u</xsl:text>`,
		`<xsl:sequence select="$many[1]"/><xsl:variable name="v" select="$many"/><xsl:sequence select="$v"/><xsl:if test="$n = 2"><xsl:sequence select="$v[1]"/></xsl:if>`,
		`<xsl:sequence select="1 to 40"/><xsl:sequence select="$many"/><xsl:sequence select="7"/>`,
		`<xsl:sequence select="$many"/><xsl:sequence select="1 to 40"/><xsl:for-each select="1 to 3"><xsl:sequence select="."/></xsl:for-each>`,
		`<xsl:if test="$n = 2"><xsl:sequence select="'a'"/></xsl:if><xsl:choose><xsl:when test="$n = 1"><xsl:sequence select="5"/></xsl:when></xsl:choose><xsl:sequence select="6"/>`,
		`<xsl:iterate select="1 to 4"><xsl:param name="s" select="0"/><xsl:on-completion><xsl:sequence select="$s, 'end'"/></xsl:on-completion><xsl:sequence select="$s"/><xsl:next-iteration><xsl:with-param name="s" select="$s + ."/></xsl:next-iteration></xsl:iterate>`,
		`<xsl:iterate select="$many"><xsl:param name="k" select="()"/><xsl:param name="j" as="xs:integer" xmlns:xs="http://www.w3.org/2001/XMLSchema" select="1"/><xsl:choose><xsl:when test="count($k) gt $n"><xsl:break select="$k, $j"/></xsl:when><xsl:otherwise><xsl:sequence select="."/><xsl:next-iteration><xsl:with-param name="k" select="$k, a"/><xsl:with-param name="j" select="$j * 2"/></xsl:next-iteration></xsl:otherwise></xsl:choose></xsl:iterate>`,
		`<xsl:iterate select="$many"><xsl:if test="position() gt $n"><xsl:break><xsl:value-of select="@id"/><xsl:sequence select="a"/></xsl:break></xsl:if></xsl:iterate><xsl:sequence select="@id"/>`,
		`<xsl:iterate select="1 to 5"><xsl:variable name="i" select="."/><xsl:sequence select="$many[$i]"/><xsl:if test="$i = $n"><xsl:break/></xsl:if></xsl:iterate>`,
		`<xsl:iterate select="1 to 3"><xsl:variable name="i" select="."/><xsl:iterate select="1 to $i"><xsl:sequence select=". * $i"/><xsl:if test=". = $n"><xsl:break select="'stop'"/></xsl:if></xsl:iterate></xsl:iterate>`,
		`<xsl:iterate select="1 to 3"><xsl:sequence select=". div 0"/></xsl:iterate>`,
		`<xsl:iterate select="1 to 3"><xsl:on-completion select="position()"/><xsl:sequence select="."/></xsl:iterate>`,
		`<xsl:sequence select="map{'a': 1}"/><xsl:sequence select="$n, [1, 2]"/><xsl:sequence select="$many[1]/@id"/>`,
		`<xsl:sequence select="$many/a/text()"/><xsl:sequence select="$many[2]/a/text()"/>`,
		`<xsl:for-each-group select="$many" group-by="@id mod 3"><xsl:sort select="current-grouping-key()" order="descending"/><xsl:variable name="k" select="current-grouping-key()"/><xsl:sequence select="$k, current-group()[last()], count(current-group())"/></xsl:for-each-group>`,
		`<xsl:for-each-group select="1 to 9" group-adjacent=". idiv 4"><xsl:sequence select="current-group()[1]"/><xsl:if test="position() = $n">x<xsl:value-of select="."/></xsl:if></xsl:for-each-group>`,
		`<xsl:for-each-group select="'a', 'a', 1, 1.0, 'b', [2, 3]" group-adjacent="string(.[not(. instance of array(*))])"><xsl:sequence select="current-group()"/></xsl:for-each-group>`,
		`<xsl:for-each-group select="$many" group-starting-with="*[@id mod 9 = 0]"><xsl:sequence select="current-group()/a/text()[1]"/></xsl:for-each-group>`,
		`<xsl:message>at <xsl:value-of select="$n"/></xsl:message><xsl:sequence select="$many[1], $n"/><xsl:message select="1 div 0"/>`,
		`<xsl:choose><xsl:when test="$n = 2"><xsl:message terminate="yes">no <b/></xsl:message></xsl:when><xsl:otherwise><xsl:sequence select="$n"/></xsl:otherwise></xsl:choose>`,
		`<xsl:for-each select="1 to 3"><xsl:assert test=". ne $n" select="'at', ."/><xsl:sequence select=". + 1"/></xsl:for-each>`,
	}
	types := []string{"item()*", "xs:string", "xs:string?", "node()*", "element()*", "xs:string*", "xs:integer*", "xs:anyAtomicType*", "element()?", ""}
	holders := map[string]string{
		"map entry": `<xsl:variable name="m" as="map(*)"><xsl:map><xsl:map-entry key="1">BODY</xsl:map-entry></xsl:map></xsl:variable><xsl:variable name="r" select="$m(1)"/>`,
		"content":   `<xsl:variable name="r"><x n="{$n}"><xsl:value-of separator="-">BODY</xsl:value-of></x></xsl:variable>`,
		"attribute": `<xsl:variable name="r"><xsl:attribute name="q" separator="-">BODY</xsl:attribute></xsl:variable>`,
		"variable":  `<xsl:variable name="r"%s>BODY</xsl:variable>`,
		"function":  `<xsl:variable name="r" select="f:f(., $n, $many)"/>`,
		"template":  `<xsl:variable name="r" as="item()*"><xsl:call-template name="t"><xsl:with-param name="n" select="$n"/><xsl:with-param name="many" select="$many"/></xsl:call-template></xsl:variable>`,
		"iterate":   `<xsl:variable name="r" as="item()*"><xsl:variable name="c" select="."/><xsl:iterate select="1 to 2"><xsl:param name="p"%s select="()"/><xsl:on-completion select="$p"/><xsl:next-iteration><xsl:with-param name="p"%[1]s><xsl:for-each select="$c">BODY</xsl:for-each></xsl:with-param></xsl:next-iteration></xsl:iterate></xsl:variable>`,
	}
	var src strings.Builder
	src.WriteString("<r>")
	for i := range 40 {
		fmt.Fprintf(&src, `<i id="%d"><a id="a%d">t%d</a></i>`, i, i, i)
	}
	src.WriteString("</r>")
	// (A number or string that passed through the tree under as="item()*" came
	// out as a text node without a parent: what it says is compared, not that.)
	report := `<xsl:value-of select="count($r), for $x in $r return if ($x instance of node() and not($x instance of text() and empty($x/..))) then (name($x), string($x), generate-id($x) = $many/(.|@*|text())/generate-id(), count($x/..), if ($x instance of text()) then 'text' else if ($x instance of attribute()) then 'attribute' else if ($x instance of document-node()) then 'document' else 'other') else if ($x instance of function(*)) then 'function' else string($x)" separator="|"/>.<xsl:value-of select="for $e in $r[. instance of element()] return ($r[. instance of element()] | $e)/generate-id() = generate-id($e), ($r[. instance of element()] | ())/(@id, @n)" separator="|"/>`
	n := 0
	for _, body := range bodies {
		for _, as := range types {
			for name, holder := range holders {
				if as == "" && name == "function" && !strings.Contains(body, "$many") {
					// Without a declared type a function's atomic values come
					// out of the tree as the text they make up.
					continue
				}
				decl := ""
				if as != "" {
					decl = ` as="` + as + `"`
				}
				if strings.Contains(holder, "%s") {
					holder = fmt.Sprintf(holder, decl)
				}
				report := report
				if name == "template" {
					// A template's nodes were not numbered: where new nodes stand
					// among those of other trees is up to the implementation.
					report = strings.Replace(report, "$r[. instance of element()] | ", "$r[. instance of element()][empty(..)] | ", 2)
				}
				sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="f" exclude-result-prefixes="#all">
<xsl:output method="text"/>
<xsl:function name="f:f"` + decl + `><xsl:param name="c"/><xsl:param name="n"/><xsl:param name="many"/><xsl:for-each select="$c">BODY</xsl:for-each></xsl:function>
<xsl:function name="f:g"` + decl + `><xsl:param name="n"/><xsl:param name="many"/>` + strings.NewReplacer("select=\"@id\"", "select=\"$many[1]/@id\"", "select=\"*\"", "select=\"$many[1]/*\"", "select=\"a\"", "select=\"$many[1]/a\"", "select=\"/\"", "select=\"root($many[1])\"").Replace(body) + `</xsl:function>
<xsl:template name="t"` + decl + `><xsl:param name="n"/><xsl:param name="many"/>BODY</xsl:template>
<xsl:template match="/"><xsl:variable name="many" select="r/i"/><xsl:for-each select="r/i[position() lt 4]"><xsl:variable name="n" select="position()"/>` + holder + report + `;
</xsl:for-each></xsl:template></xsl:stylesheet>`
				sheet = strings.ReplaceAll(sheet, "BODY", body)
				if name == "function" {
					sheet = strings.ReplaceAll(sheet, "f:f(., $n, $many)", "f:g($n, $many)")
				}
				ss, err := Compile(sheet)
				if err != nil {
					t.Fatalf("%s %s: %v", name, body, err)
				}
				run := func() string {
					out, _, err := ss.Transform(src.String(), nil)
					if err != nil {
						msg, _, _ := strings.Cut(err.Error(), ": it is ") // (a text or its node)
						return "error " + msg
					}
					return out
				}
				got := run()
				disableValueBody = true
				want := run()
				disableValueBody = false
				if strings.Contains(got, "does not match declared type") && as != "xs:integer*" {
					continue // and the tree made text nodes of them
				}
				if got != want {
					for i := range got {
						if i >= len(want) || got[i] != want[i] {
							got, want = got[max(0, i-80):], want[max(0, min(i, len(want))-80):]
							break
						}
					}
					t.Errorf("%s as=%q %s:\n without a tree %.200s\n with one %.200s", name, as, body, got, want)
				}
				n++
			}
		}
	}
	t.Log(n, "compared")
}

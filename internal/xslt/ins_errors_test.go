package xslt

import (
	"strings"
	"testing"
)

// insHole is a stylesheet body in which @E@ stands for an XPath expression.
// TestInsExpressionErrors puts an expression that is not XPath there, which
// must be the static error XPST0003 (XSLT 3.0 §2.14, XPath 3.1 §2.3.1), and
// one that fails when it is evaluated, whose error must be the transformation's
// (XSLT 3.0 §2.14: a dynamic error that is not caught is fatal).
type insHole struct {
	name string
	body string
	mode string // "static": the static half only; "dynamic": the other only
}

const insRoot = `<xsl:template match="/">`

var insHoles = []insHole{
	{"message select", insRoot + `<xsl:message terminate="yes" select="@E@"/></xsl:template>`, "static"},
	{"message body", insRoot + `<xsl:message><xsl:value-of select="@E@"/></xsl:message></xsl:template>`, "static"},
	{"message terminate", insRoot + `<xsl:message terminate="{@E@}" select="1"/></xsl:template>`, ""},
	{"message error-code", insRoot + `<xsl:message error-code="{@E@}" terminate="yes" select="1"/></xsl:template>`, ""},
	{"assert test", insRoot + `<xsl:assert test="@E@"/></xsl:template>`, "static"},
	{"assert select", insRoot + `<xsl:assert test="false()" select="@E@"/></xsl:template>`, "static"},
	{"assert body", insRoot + `<xsl:assert test="false()"><xsl:value-of select="@E@"/></xsl:assert></xsl:template>`, "static"},
	{"assert error-code", insRoot + `<xsl:assert test="false()" error-code="{@E@}"/></xsl:template>`, ""},

	{"result-document href", insRoot + `<xsl:result-document href="{@E@}">x</xsl:result-document></xsl:template>`, ""},
	{"result-document method", insRoot + `<xsl:result-document href="a" method="{@E@}">x</xsl:result-document></xsl:template>`, ""},
	{"result-document format", insRoot + `<xsl:result-document href="a" format="{@E@}">x</xsl:result-document></xsl:template>`, ""},
	{"result-document parameter-document", insRoot + `<xsl:result-document href="a" parameter-document="{@E@}">x</xsl:result-document></xsl:template>`, ""},
	{"result-document indent", insRoot + `<xsl:result-document href="a" indent="{@E@}">x</xsl:result-document></xsl:template>`, ""},
	{"result-document body", insRoot + `<xsl:result-document href="a"><xsl:value-of select="@E@"/></xsl:result-document></xsl:template>`, ""},
	{"result-document principal body", insRoot + `<xsl:result-document><xsl:value-of select="@E@"/></xsl:result-document></xsl:template>`, ""},

	{"try select", insRoot + `<xsl:try select="@E@"><xsl:catch errors="none"/></xsl:try></xsl:template>`, ""},
	{"try body", insRoot + `<xsl:try><xsl:value-of select="@E@"/><xsl:catch errors="none"/></xsl:try></xsl:template>`, ""},
	{"catch select", insRoot + `<xsl:try select="1 + 'a'"><xsl:catch select="@E@"/></xsl:try></xsl:template>`, ""},
	{"catch body", insRoot + `<xsl:try select="1 + 'a'"><xsl:catch><xsl:value-of select="@E@"/></xsl:catch></xsl:try></xsl:template>`, ""},
	{"fork group", insRoot + `<xsl:fork><xsl:for-each-group select="1" group-by="@E@">1</xsl:for-each-group></xsl:fork></xsl:template>`, ""},
	{"fork branch", insRoot + `<xsl:fork><xsl:sequence select="@E@"/></xsl:fork></xsl:template>`, ""},

	{"iterate select", insRoot + `<xsl:iterate select="@E@">1</xsl:iterate></xsl:template>`, ""},
	{"iterate body", insRoot + `<xsl:iterate select="1"><xsl:value-of select="@E@"/></xsl:iterate></xsl:template>`, ""},
	{"iterate param", insRoot + `<xsl:iterate select="1"><xsl:param name="p" select="@E@"/><xsl:value-of select="$p"/></xsl:iterate></xsl:template>`, ""},
	{"on-completion select", insRoot + `<xsl:iterate select="1"><xsl:on-completion select="@E@"/>1</xsl:iterate></xsl:template>`, ""},
	{"on-completion body", insRoot + `<xsl:iterate select="1"><xsl:on-completion><xsl:value-of select="@E@"/></xsl:on-completion>1</xsl:iterate></xsl:template>`, ""},
	{"next-iteration with-param", insRoot + `<xsl:iterate select="1 to 2"><xsl:param name="p" select="1"/><xsl:value-of select="$p"/><xsl:next-iteration><xsl:with-param name="p" select="@E@"/></xsl:next-iteration></xsl:iterate></xsl:template>`, ""},
	{"break select", insRoot + `<xsl:iterate select="1"><xsl:break select="@E@"/></xsl:iterate></xsl:template>`, ""},
	{"break body", insRoot + `<xsl:iterate select="1"><xsl:break><xsl:value-of select="@E@"/></xsl:break></xsl:iterate></xsl:template>`, ""},

	{"group select", insRoot + `<xsl:for-each-group select="@E@" group-by=".">1</xsl:for-each-group></xsl:template>`, ""},
	{"group-by", insRoot + `<xsl:for-each-group select="1" group-by="@E@">1</xsl:for-each-group></xsl:template>`, ""},
	{"group-adjacent", insRoot + `<xsl:for-each-group select="1" group-adjacent="@E@">1</xsl:for-each-group></xsl:template>`, ""},
	{"group collation", insRoot + `<xsl:for-each-group select="1" group-by="1" collation="{@E@}">1</xsl:for-each-group></xsl:template>`, ""},
	{"group sort", insRoot + `<xsl:for-each-group select="1,2" group-by="."><xsl:sort select="@E@"/>1</xsl:for-each-group></xsl:template>`, ""},
	{"group body", insRoot + `<xsl:for-each-group select="1,2" group-by="."><xsl:value-of select="@E@"/></xsl:for-each-group></xsl:template>`, ""},

	{"perform-sort select", insRoot + `<xsl:perform-sort select="@E@"><xsl:sort/></xsl:perform-sort></xsl:template>`, ""},
	{"perform-sort body", insRoot + `<xsl:perform-sort><xsl:sort/><xsl:sequence select="@E@"/></xsl:perform-sort></xsl:template>`, ""},
	{"perform-sort sort", insRoot + `<xsl:perform-sort select="1,2"><xsl:sort select="@E@"/></xsl:perform-sort></xsl:template>`, ""},

	{"map-entry key", insRoot + `<xsl:sequence select="map:size($m)"/></xsl:template><xsl:variable name="m" as="map(*)"><xsl:map><xsl:map-entry key="@E@" select="1"/></xsl:map></xsl:variable>`, ""},
	{"map-entry select", insRoot + `<xsl:sequence select="map:size($m)"/></xsl:template><xsl:variable name="m" as="map(*)"><xsl:map><xsl:map-entry key="1" select="@E@"/></xsl:map></xsl:variable>`, ""},
	{"map-entry body", insRoot + `<xsl:sequence select="map:size($m)"/></xsl:template><xsl:variable name="m" as="map(*)"><xsl:map><xsl:map-entry key="1"><xsl:value-of select="@E@"/></xsl:map-entry></xsl:map></xsl:variable>`, ""},
	{"map body", insRoot + `<xsl:sequence select="map:size($m)"/></xsl:template><xsl:variable name="m" as="map(*)"><xsl:map><xsl:sequence select="@E@"/></xsl:map></xsl:variable>`, ""},

	{"merge for-each-item", insRoot + `<xsl:merge><xsl:merge-source for-each-item="@E@" select="."><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-action>1</xsl:merge-action></xsl:merge></xsl:template>`, ""},
	{"merge for-each-source", insRoot + `<xsl:merge><xsl:merge-source for-each-source="@E@" select="."><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-action>1</xsl:merge-action></xsl:merge></xsl:template>`, ""},
	{"merge select", insRoot + `<xsl:merge><xsl:merge-source select="@E@"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-action>1</xsl:merge-action></xsl:merge></xsl:template>`, ""},
	{"merge-key select", insRoot + `<xsl:merge><xsl:merge-source select="1"><xsl:merge-key select="@E@"/></xsl:merge-source><xsl:merge-action>1</xsl:merge-action></xsl:merge></xsl:template>`, ""},
	{"merge-key body", insRoot + `<xsl:merge><xsl:merge-source select="1"><xsl:merge-key><xsl:sequence select="@E@"/></xsl:merge-key></xsl:merge-source><xsl:merge-action>1</xsl:merge-action></xsl:merge></xsl:template>`, ""},
	{"merge-key order", insRoot + `<xsl:merge><xsl:merge-source select="1"><xsl:merge-key select="." order="{@E@}"/></xsl:merge-source><xsl:merge-action>1</xsl:merge-action></xsl:merge></xsl:template>`, ""},
	{"merge-key lang", insRoot + `<xsl:merge><xsl:merge-source select="1"><xsl:merge-key select="." lang="{@E@}"/></xsl:merge-source><xsl:merge-action>1</xsl:merge-action></xsl:merge></xsl:template>`, ""},
	{"merge-key collation", insRoot + `<xsl:merge><xsl:merge-source select="1"><xsl:merge-key select="." collation="{@E@}"/></xsl:merge-source><xsl:merge-action>1</xsl:merge-action></xsl:merge></xsl:template>`, ""},
	{"merge-key case-order", insRoot + `<xsl:merge><xsl:merge-source select="1"><xsl:merge-key select="." case-order="{@E@}"/></xsl:merge-source><xsl:merge-action>1</xsl:merge-action></xsl:merge></xsl:template>`, ""},
	{"merge-key data-type", insRoot + `<xsl:merge><xsl:merge-source select="1"><xsl:merge-key select="." data-type="{@E@}"/></xsl:merge-source><xsl:merge-action>1</xsl:merge-action></xsl:merge></xsl:template>`, ""},
	{"merge-action", insRoot + `<xsl:merge><xsl:merge-source select="1"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-action><xsl:value-of select="@E@"/></xsl:merge-action></xsl:merge></xsl:template>`, ""},

	{"number value", insRoot + `<xsl:number value="@E@"/></xsl:template>`, ""},
	{"number select", insRoot + `<xsl:number select="@E@"/></xsl:template>`, ""},
	{"number format", insRoot + `<xsl:number value="1" format="{@E@}"/></xsl:template>`, ""},
	{"number grouping-separator", insRoot + `<xsl:number value="1" grouping-size="3" grouping-separator="{@E@}"/></xsl:template>`, ""},
	{"number grouping-size", insRoot + `<xsl:number value="1" grouping-separator="," grouping-size="{@E@}"/></xsl:template>`, ""},
	{"number ordinal", insRoot + `<xsl:number value="1" ordinal="{@E@}"/></xsl:template>`, ""},
	{"number start-at", insRoot + `<xsl:number value="1" start-at="{@E@}"/></xsl:template>`, ""},
	{"number lang", insRoot + `<xsl:number value="1" lang="{@E@}"/></xsl:template>`, ""},

	{"text value template", insRoot + `<xsl:variable name="a" expand-text="yes">x{@E@}y</xsl:variable><xsl:value-of select="$a"/></xsl:template>`, ""},
	{"namespace select", insRoot + `<a><xsl:namespace name="p" select="@E@"/></a></xsl:template>`, ""},
	{"namespace name", insRoot + `<a><xsl:namespace name="{@E@}" select="'u'"/></a></xsl:template>`, ""},
	{"namespace body", insRoot + `<a><xsl:namespace name="p"><xsl:value-of select="@E@"/></xsl:namespace></a></xsl:template>`, ""},
	{"document body", insRoot + `<xsl:document><xsl:value-of select="@E@"/></xsl:document></xsl:template>`, ""},
	{"where-populated body", insRoot + `<xsl:where-populated><xsl:value-of select="@E@"/></xsl:where-populated></xsl:template>`, ""},
	{"on-empty select", insRoot + `<a><xsl:on-empty select="@E@"/></a></xsl:template>`, ""},
	{"on-empty body", insRoot + `<a><xsl:on-empty><xsl:value-of select="@E@"/></xsl:on-empty></a></xsl:template>`, ""},
	{"on-non-empty select", insRoot + `<a><xsl:on-non-empty select="@E@"/>x</a></xsl:template>`, ""},
	{"beside on-empty", insRoot + `<a><xsl:value-of select="@E@"/><xsl:on-empty select="1"/></a></xsl:template>`, ""},

	{"evaluate xpath", insRoot + `<xsl:evaluate xpath="@E@"/></xsl:template>`, ""},
	{"evaluate context-item", insRoot + `<xsl:evaluate xpath="'1'" context-item="@E@"/></xsl:template>`, ""},
	{"evaluate namespace-context", insRoot + `<xsl:evaluate xpath="'1'" namespace-context="@E@"/></xsl:template>`, ""},
	{"evaluate with-params", insRoot + `<xsl:evaluate xpath="'1'" with-params="@E@"/></xsl:template>`, ""},
	{"evaluate base-uri", insRoot + `<xsl:evaluate xpath="'1'" base-uri="{@E@}"/></xsl:template>`, ""},
	{"evaluate with-param", insRoot + `<xsl:evaluate xpath="'$p'"><xsl:with-param name="p" select="@E@"/></xsl:evaluate></xsl:template>`, ""},

	{"source-document href", insRoot + `<xsl:source-document href="{@E@}">1</xsl:source-document></xsl:template>`, ""},
	{"source-document body", insRoot + `<xsl:source-document href="a.xml"><xsl:value-of select="@E@"/></xsl:source-document></xsl:template>`, ""},

	{"attribute-set", insRoot + `<a xsl:use-attribute-sets="s"/></xsl:template><xsl:attribute-set name="s"><xsl:attribute name="x" select="@E@"/></xsl:attribute-set>`, ""},
	{"attribute-set of attribute-set", insRoot + `<a xsl:use-attribute-sets="t"/></xsl:template><xsl:attribute-set name="t" use-attribute-sets="s"/><xsl:attribute-set name="s"><xsl:attribute name="x" select="@E@"/></xsl:attribute-set>`, ""},

	{"apply-imports with-param", insRoot + `<xsl:apply-imports><xsl:with-param name="p" select="@E@"/></xsl:apply-imports></xsl:template>`, "static"},
	{"next-match with-param", insRoot + `<xsl:next-match><xsl:with-param name="p" select="@E@"/></xsl:next-match></xsl:template><xsl:template match="/" priority="-1"><xsl:param name="p"/><xsl:value-of select="$p"/></xsl:template>`, ""},

	{"accumulator initial-value", `<xsl:mode use-accumulators="#all"/>` + insRoot + `<xsl:value-of select="accumulator-after('c')"/></xsl:template><xsl:accumulator name="c" initial-value="@E@"><xsl:accumulator-rule match="doc" select="1"/></xsl:accumulator>`, ""},
	{"accumulator-rule select", `<xsl:mode use-accumulators="#all"/>` + insRoot + `<xsl:value-of select="accumulator-after('c')"/></xsl:template><xsl:accumulator name="c" initial-value="0"><xsl:accumulator-rule match="doc" select="@E@"/></xsl:accumulator>`, ""},
	{"accumulator-rule body", `<xsl:mode use-accumulators="#all"/>` + insRoot + `<xsl:value-of select="accumulator-after('c')"/></xsl:template><xsl:accumulator name="c" initial-value="0"><xsl:accumulator-rule match="doc"><xsl:value-of select="@E@"/></xsl:accumulator-rule></xsl:accumulator>`, ""},
	{"accumulator-rule sequence body", `<xsl:mode use-accumulators="#all"/>` + insRoot + `<xsl:value-of select="accumulator-after('c')"/></xsl:template><xsl:accumulator name="c" initial-value="0"><xsl:accumulator-rule match="doc"><xsl:sequence select="@E@"/></xsl:accumulator-rule></xsl:accumulator>`, ""},
	{"accumulator-rule two instructions", `<xsl:mode use-accumulators="#all"/>` + insRoot + `<xsl:value-of select="accumulator-after('c')"/></xsl:template><xsl:accumulator name="c" initial-value="0"><xsl:accumulator-rule match="doc"><xsl:text>a</xsl:text><xsl:sequence select="@E@"/></xsl:accumulator-rule></xsl:accumulator>`, ""},
	{"accumulator end phase", `<xsl:mode use-accumulators="#all"/>` + insRoot + `<xsl:value-of select="accumulator-after('c')"/></xsl:template><xsl:accumulator name="c" initial-value="0"><xsl:accumulator-rule match="doc" phase="end" select="@E@"/></xsl:accumulator>`, ""},

	{"built-in rule text-only", insRoot + `<xsl:apply-templates select="doc"/></xsl:template><xsl:template match="@a"><xsl:value-of select="@E@"/></xsl:template><xsl:template match="b"><xsl:apply-templates select="@*"/></xsl:template>`, ""},
	{"built-in rule shallow-copy attribute", `<xsl:mode on-no-match="shallow-copy"/><xsl:template match="@a"><xsl:value-of select="@E@"/></xsl:template>`, ""},
	{"built-in rule shallow-copy child", `<xsl:mode on-no-match="shallow-copy"/><xsl:template match="b"><xsl:value-of select="@E@"/></xsl:template>`, ""},
	{"built-in rule shallow-skip attribute", `<xsl:mode on-no-match="shallow-skip"/><xsl:template match="@a"><xsl:value-of select="@E@"/></xsl:template>`, ""},
	{"built-in rule shallow-skip child", `<xsl:mode on-no-match="shallow-skip"/><xsl:template match="b"><xsl:value-of select="@E@"/></xsl:template>`, ""},

	{"fn:transform source", insRoot + `<xsl:value-of select="transform(@E@)?output"/></xsl:template>`, ""},
}

func TestInsExpressionErrors(t *testing.T) {
	dir := t.TempDir()
	specWrite(t, dir, "a.xml", "<a/>")
	src := `<doc><b a="1">x</b></doc>`
	for _, h := range insHoles {
		if h.mode != "dynamic" {
			specCheck(t, dir, specCase{name: h.name + " (static)", sheet: strings.ReplaceAll(h.body, "@E@", "1 +"), src: src, code: "XPST0003"})
		}
		if h.mode != "static" {
			// xs:integer(...) of a string only the source holds: nothing a
			// compiler could work out beforehand.
			specCheck(t, dir, specCase{name: h.name + " (dynamic)", sheet: `<xsl:variable name="d" select="/"/>` + strings.ReplaceAll(h.body, "@E@", "xs:integer(string(($d//b)[1]))"), src: src, code: "FORG0001"})
		}
	}
}

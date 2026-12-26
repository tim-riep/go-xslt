package xslt

import (
	"strings"
	"testing"
)

const coreTypesXSD = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">
	<xs:simpleType name="code"><xs:restriction base="xs:string"/></xs:simpleType>
	<xs:element name="r"><xs:complexType><xs:sequence><xs:element name="i" maxOccurs="unbounded"><xs:complexType><xs:simpleContent>
		<xs:extension base="xs:integer"><xs:attribute name="t" type="code"/><xs:attribute name="n" type="xs:integer"/><xs:attribute name="l"><xs:simpleType><xs:list itemType="xs:integer"/></xs:simpleType></xs:attribute></xs:extension></xs:simpleContent></xs:complexType></xs:element></xs:sequence></xs:complexType></xs:element></xs:schema>`

// Validated sources: the values of their nodes keep their types in keys, sort
// keys, patterns and parameters (XSLT 3.0 §5.4, §13.1.2, §20.2).
func TestCoreTypedValues(t *testing.T) {
	schema := `<xsl:import-schema>` + coreTypesXSD + `</xsl:import-schema>`
	src := `<r>` + strings.Repeat(`<i t="a" n="1" l="1 2">10</i><i t="b" n="02">9</i><i t="c" n="3">010</i>`, 40) + `</r>`
	run := func(name, body, want string) {
		t.Helper()
		got, err := coreFeat("", "3.0", schema+body, src, Features{SchemaAware: true})
		if err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", name, got, err, want)
		}
	}
	const v = `<xsl:template match="/"><xsl:variable name="v"><xsl:copy-of select="r" validation="strict"/></xsl:variable>`
	run("key of integers", `<xsl:key name="k" match="i" use="."/>`+v+`<xsl:value-of select="count(key('k', 10, $v)), count(key('k', '10', $v)), count(key('k', $v/r/i[1], $v))"/></xsl:template>`, "80 0 80")
	run("key of a list", `<xsl:key name="k" match="i" use="@l"/>`+v+`<xsl:value-of select="count(key('k', 2, $v)), count(key('k', '1 2', $v)), count(key('k', $v/r/i[1]/@l, $v))"/></xsl:template>`, "40 0 40")
	run("sort by integer", v+`<xsl:for-each select="$v/r/i[position() le 3]"><xsl:sort select="."/><xsl:value-of select="@t"/></xsl:for-each></xsl:template>`, "bac")
	run("subset of a typed variable", `<xsl:template name="n"><xsl:param name="p" as="element()*"/><xsl:value-of select="count($p)"/></xsl:template>`+
		`<xsl:template match="/"><xsl:variable name="v" as="element()*"><xsl:copy-of select="r" validation="strict"/></xsl:variable><xsl:variable name="i" as="element()*" select="$v/i"/><xsl:call-template name="n"><xsl:with-param name="p" select="$i[@n = 2]"/></xsl:call-template></xsl:template>`, "40")
	rules := ``
	for _, c := range "abcdefgh" {
		rules += `<xsl:template match="i[@t = '` + string(c) + `']" mode="m">` + string(c) + `</xsl:template>`
	}
	run("rules on a typed attribute", rules+v+`<xsl:apply-templates select="$v/r/i[position() le 3]" mode="m"/></xsl:template>`, "abc")
	rules = ``
	for _, c := range "12345678" {
		rules += `<xsl:template match="i[@n = ` + string(c) + `]" mode="m">` + string(c) + `</xsl:template>`
	}
	run("rules on an integer attribute", rules+v+`<xsl:apply-templates select="$v/r/i[position() le 3]" mode="m"/></xsl:template>`, "123")
	run("values of a type of the schema", v+`<xsl:for-each select="data($v/r/i[1]/@t)"><xsl:value-of select=". instance of code, . instance of xs:string"/></xsl:for-each></xsl:template>`, "true true")
}

package xslt

import "testing"

// Results that hold maps where a tree is built, and characters the encoding
// lacks after the escaping (Serialization 3.1 §4, §9, §11).
func TestCoreJSONResults(t *testing.T) {
	js := func(attrs, body string) string {
		return coreSheetOut(`method="json" `+attrs, `<xsl:character-map name="m"><xsl:output-character character="a" string="&#228;"/></xsl:character-map><xsl:template match="/">`+body+`</xsl:template>`)
	}
	for _, c := range []specCase{
		{name: "map", sheet: js(``, `<xsl:sequence select="map{'k': 1}"/>`), want: `{"k":1}`},
		{name: "indented", sheet: js(`indent="yes"`, `<xsl:sequence select="map{'k': 1}"/>`), want: "{\n  \"k\": 1\n}"},
		{name: "nothing", sheet: js(``, ``), want: `null`},
		{name: "nothing but a secondary result", sheet: js(``, `<xsl:result-document href="a"/>`), want: ``},
		{name: "map in a document", sheet: js(``, `<xsl:document><xsl:sequence select="map{'k': 1}"/></xsl:document>`), code: "XTDE0450"},
		{name: "map in an element", sheet: js(``, `<e><xsl:sequence select="map{'k': 1}"/></e>`), code: "XTDE0450"},
		{name: "map in a variable", sheet: js(``, `<xsl:variable name="v"><xsl:sequence select="map{'k': 1}"/></xsl:variable><xsl:sequence select="$v"/>`), code: "XTDE0450"},
		{name: "map in a document, xml", sheet: specXML(`<xsl:template match="/"><xsl:document><xsl:copy-of select="map{}"/></xsl:document></xsl:template>`), code: "XTDE0450"},
		{name: "map in a variable, xml", sheet: specXML(`<xsl:template match="/"><xsl:variable name="v"><xsl:map/></xsl:variable><xsl:sequence select="$v"/></xsl:template>`), code: "XTDE0450"},
		{name: "map with build-tree", sheet: js(`build-tree="yes"`, `<xsl:sequence select="map{}"/>`), code: "SENR0001"},
		{name: "map in a secondary xml result", sheet: js(``, `<xsl:result-document href="a" method="xml"><xsl:sequence select="map{}"/></xsl:result-document>`), code: "SENR0001"},
		{name: "mapped character", sheet: js(`use-character-maps="m"`, `<xsl:sequence select="'a'"/>`), want: `"ä"`},
		{name: "mapped character the encoding lacks", sheet: js(`use-character-maps="m" encoding="us-ascii"`, `<xsl:sequence select="'a'"/>`), code: "SERE0008"},
	} {
		specCheck(t, "", c)
	}
}

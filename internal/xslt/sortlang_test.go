package xslt

import "testing"

// xsl:sort/@lang asks for the collation of a language, in which upper and lower
// case, and letters with and without an accent, stand together; case-order says
// which case comes first. A zero-length string or a language that is not known is
// as if there were none, and an explicit collation wins (XSLT 3.0 §13.1.3).
func TestSortLang(t *testing.T) {
	sorted := func(values, attrs string) string {
		return `<xsl:template match="/"><xsl:for-each select="` + values + `"><xsl:sort select="." ` + attrs +
			`/><xsl:value-of select=".,''"/></xsl:for-each></xsl:template>`
	}
	const words, letters = `'Zebra','Äpfel','apfel','Öl','oben','Strand','Apfel'`, `'b','a','B','ä','z'`
	for _, c := range [][3]string{
		{words, `lang="de"`, "apfel Apfel Äpfel oben Öl Strand Zebra "},
		{words, `lang="{'de'}"`, "apfel Apfel Äpfel oben Öl Strand Zebra "},
		{words, `lang="de" case-order="upper-first"`, "Apfel apfel Äpfel oben Öl Strand Zebra "},
		{words, `lang="sv" order="descending"`, "Öl Äpfel Zebra Strand oben Apfel apfel "},
		{letters, `lang="de-AT"`, "a ä b B z "},
		{letters, `lang="de-AT-qqqqqqqq"`, "a ä b B z "},
		{letters, `lang=""`, "B a b z ä "},
		{letters, `lang="{''}"`, "B a b z ä "},
		{letters, `lang="xx"`, "B a b z ä "},
		{letters, `lang="xx" case-order="lower-first"`, "a b B z ä "},
		{letters, `lang="de" collation="http://www.w3.org/2005/xpath-functions/collation/codepoint"`, "B a b z ä "},
		{`10,9,100`, `lang="de"`, "9 10 100 "},
		{`10,9,100`, `lang="de" data-type="text"`, "10 100 9 "},
	} {
		insEnv{}.check(t, []insCase{{c[0] + " " + c[1], sorted(c[0], c[1]), `<r/>`, c[2], ""}})
	}
	insEnv{}.check(t, []insCase{{"invalid", sorted(letters, `lang="d e"`), `<r/>`, "", "XTSE0020"},
		{"invalid", sorted(letters, `lang="{'d e'}"`), `<r/>`, "", "XTDE0030"},
		{"groups", `<xsl:template match="/"><xsl:for-each-group select="` + letters + `" group-by="."><xsl:sort select="." lang="de"/><xsl:value-of select="."/></xsl:for-each-group></xsl:template>`,
			`<r/>`, "aäbBz", ""}})
}

// An element with children is not deemed empty, whatever they are (§8.4.1).
func TestWherePopulatedChildren(t *testing.T) {
	for _, c := range [][2]string{
		{`<g><xsl:comment/></g>`, "1"},
		{`<g><xsl:processing-instruction name="x"/></g>`, "1"},
		{`<g><h/></g>`, "1"},
		{`<g a="1"><xsl:value-of select="''"/></g>`, "0"},
		{`<xsl:comment/>`, "0"},
		{`<xsl:document><g/></xsl:document>`, "1"},
		{`<xsl:document/>`, "0"},
	} {
		insEnv{}.check(t, []insCase{{c[0], `<xsl:template match="/"><xsl:variable name="v" as="item()*"><xsl:where-populated>` + c[0] +
			`</xsl:where-populated></xsl:variable><xsl:value-of select="count($v)"/></xsl:template>`, `<r/>`, c[1], ""}})
	}
}

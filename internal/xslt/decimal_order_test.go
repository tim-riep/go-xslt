package xslt

import "testing"

// TestDecimalKeysCompareByValue is issue 63 for the instructions: decimals
// that are the same double are sorted, merged, grouped and looked up by value.
// XSLT 3.0 §13.1.2: keys given no data-type compare by the lt operator, as
// xs:double when one of them is; data-type="number" converts them all. §14.3,
// §15.6 and §20.2: grouping, merge and xsl:key values compare by eq.
func TestDecimalKeysCompareByValue(t *testing.T) {
	// Of the four numbers a to d the first three are one double; b < a = c < d.
	src := `<r><i id="a">563.7857142857143</i><i id="b">563.7857142857142857</i><i id="c">563.7857142857143</i><i id="d">563.8</i></r>`
	sorted := func(sort string) string {
		return `<xsl:template match="/"><xsl:for-each select="reverse(r/i)">` + sort + `<xsl:value-of select="@id"/></xsl:for-each></xsl:template>`
	}
	merge := func(key string) string {
		return `<xsl:template match="/"><xsl:merge><xsl:merge-source select="r/i[@id = ('b', 'a', 'd')]" sort-before-merge="yes">` + key + `</xsl:merge-source>` +
			`<xsl:merge-source select="r/i[@id = 'c']">` + key + `</xsl:merge-source><xsl:merge-action>[<xsl:value-of select="current-merge-group()/@id"/>]</xsl:merge-action></xsl:merge></xsl:template>`
	}
	specRunAll(t, "", []specCase{
		{name: "decimal", src: src, want: "bcad", sheet: sorted(`<xsl:sort select="xs:decimal(.)"/>`)},
		{name: "decimal descending", src: src, want: "dcab", sheet: sorted(`<xsl:sort select="xs:decimal(.)" order="descending"/>`)},
		{name: "decimal then id", src: src, want: "bacd", sheet: sorted(`<xsl:sort select="xs:decimal(.)"/><xsl:sort select="@id"/>`)},
		{name: "an empty key first", src: src, want: "dbca", sheet: sorted(`<xsl:sort select="xs:decimal(.[. != '563.8'])"/>`)},
		{name: "integers", src: `<r><i id="a">9007199254740993</i><i id="b">9007199254740992</i></r>`, want: "ba", sheet: `<xsl:template match="/"><xsl:for-each select="r/i"><xsl:sort select="xs:integer(.)"/><xsl:value-of select="@id"/></xsl:for-each></xsl:template>`},
		// As doubles: a, b and c are equal and stay in the order they came in.
		{name: "data-type number", src: src, want: "cbad", sheet: sorted(`<xsl:sort select="xs:decimal(.)" data-type="number"/>`)},
		{name: "a double among them", src: src, want: "cbad", sheet: sorted(`<xsl:sort select="if (@id = 'd') then xs:double(.) else xs:decimal(.)"/>`)},
		{name: "merge", src: src, want: "[b][a c][d]", sheet: merge(`<xsl:merge-key select="xs:decimal(.)"/>`)},
		{name: "merge as numbers", src: src, want: "[a b c][d]", sheet: merge(`<xsl:merge-key select="xs:decimal(.)" data-type="number"/>`)},
		{name: "group-by", src: src, want: "[a c][b][d]", sheet: `<xsl:template match="/"><xsl:for-each-group select="r/i" group-by="xs:decimal(.)">[<xsl:value-of select="current-group()/@id"/>]</xsl:for-each-group></xsl:template>`},
		{name: "group-by a quotient", src: `<r/>`, want: "2", sheet: `<xsl:template match="/"><xsl:for-each-group select="1 div 3, 0.333333333333333333" group-by="."><xsl:value-of select="count(current-group())"/></xsl:for-each-group></xsl:template>`},
		{name: "key", src: src, want: "a c", sheet: `<xsl:key name="k" match="i" use="xs:decimal(.)"/><xsl:template match="/"><xsl:value-of select="key('k', 563.7857142857143)/@id"/></xsl:template>`},
		// PEPPOL-EN16931-R120: a quotient with the slack against its limit.
		{name: "slack", src: `<r/>`, want: "false", sheet: `<xsl:function name="u:slack" xmlns:u="urn:u" as="xs:boolean"><xsl:param name="exp" as="xs:decimal"/><xsl:param name="val" as="xs:decimal"/><xsl:param name="slack" as="xs:decimal"/><xsl:value-of select="xs:decimal($exp + $slack) >= $val and xs:decimal($exp - $slack) &lt;= $val"/></xsl:function><xsl:template match="/"><xsl:value-of xmlns:u="urn:u" select="u:slack(7893 div 14, 563.7657142857142857, 0.02)"/></xsl:template>`},
	})
}

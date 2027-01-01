package xslt

import "testing"

// A sort or merge key with no value comes before every value, the zero-length
// string and NaN included, and after them in descending order (XSLT 3.0
// §13.1.2); a data-type converts it, to one of the two.
func TestSortKeyWithoutValue(t *testing.T) {
	for _, c := range [][2]string{
		{`<xsl:for-each select="*/*"><xsl:sort select="@x"/><xsl:value-of select="name()"/></xsl:for-each>`, `acebfd`},
		{`<xsl:for-each select="*/*"><xsl:sort select="@x" order="descending"/><xsl:value-of select="name()"/></xsl:for-each>`, `dbface`},
		{`<xsl:for-each select="*/*"><xsl:sort select="@x" data-type="text"/><xsl:value-of select="name()"/></xsl:for-each>`, `abcefd`},
		{`<xsl:for-each select="*/*"><xsl:sort select="@x" lang="de"/><xsl:sort select="name()" order="descending"/><xsl:value-of select="name()"/></xsl:for-each>`, `ecafbd`},
		{`<xsl:for-each-group select="*/*" group-by="name()"><xsl:sort select="@x" case-order="upper-first"/><xsl:value-of select="name()"/></xsl:for-each-group>`, `acebfd`},
		{`<xsl:for-each select="*/*"><xsl:sort select="@x!number()"/><xsl:value-of select="name()"/></xsl:for-each>`, `acebfd`},
		{`<xsl:for-each select="*/*"><xsl:sort select="@x!number()" order="descending"/><xsl:value-of select="name()"/></xsl:for-each>`, `dbface`},
		{`<xsl:for-each select="*/*"><xsl:sort><xsl:sequence select="@x!string()"/></xsl:sort><xsl:value-of select="name()"/></xsl:for-each>`, `acebfd`},
		{`<xsl:for-each select="*/*"><xsl:sort select="@x[.!='']!xs:date('2020-01-01')"/><xsl:value-of select="name()"/></xsl:for-each>`, `abcefd`},
		{`<xsl:for-each select="*/*"><xsl:sort select="@x[.!='']!1.5"/><xsl:value-of select="name()"/></xsl:for-each>`, `abcefd`},
		{`<xsl:for-each select="*/*"><xsl:sort select="if (@x) then 1 div 3 else ()" order="descending"/><xsl:value-of select="name()"/></xsl:for-each>`, `bdface`},
		{`<xsl:merge><xsl:merge-source select="sort(*/*,(),function($a){$a/@x})"><xsl:merge-key select="@x"/></xsl:merge-source><xsl:merge-action><xsl:value-of select="current-merge-group()/name()"/>,</xsl:merge-action></xsl:merge>`, `a c e,b f,d,`},
		{`<xsl:merge><xsl:merge-source name="a" select="*/a,*/b"><xsl:merge-key select="@x"/></xsl:merge-source><xsl:merge-source name="b" select="*/b,*/d"><xsl:merge-key select="@x"/></xsl:merge-source><xsl:merge-action><xsl:value-of select="current-merge-group()/name()"/>,</xsl:merge-action></xsl:merge>`, `a,b b,d,`},
		{`<xsl:merge><xsl:merge-source name="a" select="*/a,*/b"><xsl:merge-key select="@x" data-type="text"/></xsl:merge-source><xsl:merge-source name="b" select="*/b,*/d"><xsl:merge-key select="@x" data-type="text"/></xsl:merge-source><xsl:merge-action><xsl:value-of select="current-merge-group()/name()"/>,</xsl:merge-action></xsl:merge>`, `a b b,d,`},
		{`<xsl:merge><xsl:merge-source name="a" select="*/d,*/b,*/a"><xsl:merge-key select="@x" order="descending"/></xsl:merge-source><xsl:merge-action><xsl:value-of select="current-merge-group()/name()"/>,</xsl:merge-action></xsl:merge>`, `d,b,a,`},
		{`<xsl:for-each select="*/*"><xsl:sort select="@x!number()"/><xsl:sort select="string(@x)" order="descending"/><xsl:value-of select="name()"/></xsl:for-each>`, `acebfd`},
	} {
		insEnv{}.check(t, []insCase{{c[0], `<xsl:template match="/">` + c[0] + `</xsl:template>`,
			`<r><a/><b x=""/><c/><d x="1"/><e/><f x=""/></r>`, c[1], ""}})
	}
}

// xsl:on-empty and xsl:on-non-empty are evaluated only where they are triggered
// (XSLT 3.0 §8.4.4), each with the variables in scope where it stands, and merge
// keys are compared after the conversion a data-type asks for, NaN as a number.
func TestMarkersAndMergeKeys(t *testing.T) {
	const m = `<xsl:merge><xsl:merge-source name="a" select="`
	for _, c := range [][3]string{
		{`x<xsl:on-empty select="error()"/>`, "x"},
		{`<xsl:value-of select="1"/><xsl:on-empty><xsl:for-each select="1.5"><xsl:sort select="string-length(.)"/></xsl:for-each></xsl:on-empty>`, "1"},
		{`<xsl:on-non-empty select="error()"/><xsl:value-of select="''"/>`, ""},
		{`<xsl:on-non-empty select="error()"/>x`, "", "FOER0000"},
		{`<xsl:value-of select="''"/><xsl:on-empty select="error()"/>`, "", "FOER0000"},
		{`<xsl:on-non-empty>A</xsl:on-non-empty><xsl:value-of select="''"/><xsl:on-non-empty>B</xsl:on-non-empty>x<xsl:on-non-empty>C</xsl:on-non-empty><xsl:on-empty>D</xsl:on-empty>`, "ABxC"},
		{`<xsl:variable name="v" select="1"/><xsl:on-non-empty select="$v"/><xsl:variable name="v" select="2"/>x<xsl:on-non-empty select="$v"/>`, "1x2"},
		{`<xsl:variable name="v" select="1"/><xsl:on-non-empty select="$v"/><xsl:variable name="w" select="2"/>x<xsl:on-non-empty select="$v + $w"/>`, "1x3"},
		{m + `r/a" sort-before-merge="yes"><xsl:merge-key select="number(@k)"/></xsl:merge-source><xsl:merge-source name="b" select="r"><xsl:merge-key select="number(@k)"/></xsl:merge-source>` +
			`<xsl:merge-action>[<xsl:value-of select="current-merge-group()/name(), current-merge-key()"/>]</xsl:merge-action></xsl:merge>`, "[a NaN][r 1][a 2]"},
		{m + `'2'"><xsl:merge-key select="." data-type="number"/></xsl:merge-source><xsl:merge-source name="b" select="1"><xsl:merge-key select="." data-type="number"/></xsl:merge-source>` +
			`<xsl:merge-action>[<xsl:value-of select="current-merge-key()"/>]</xsl:merge-action></xsl:merge>`, "[1][2]"},
		{m + `'2'"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-source name="b" select="1"><xsl:merge-key select="."/></xsl:merge-source>` +
			`<xsl:merge-action>[<xsl:value-of select="current-merge-key()"/>]</xsl:merge-action></xsl:merge>`, "", "XTTE2230"},
	} {
		insEnv{}.check(t, []insCase{{c[0], `<xsl:template match="/">` + c[0] + `</xsl:template>`, `<r k="1"><a k="2"/><a/></r>`, c[1], c[2]}})
	}
}

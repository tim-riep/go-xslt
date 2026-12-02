package xslt

import "testing"

// TestNoNextMatchFlag checks Stylesheet.NoNextMatch: set for a stylesheet
// without xsl:next-match/xsl:apply-imports, clear with either, anywhere.
func TestNoNextMatchFlag(t *testing.T) {
	const head = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">`
	cases := []struct {
		src  string
		want bool
	}{
		{head + `<xsl:template match="/"><r><xsl:apply-templates/></r></xsl:template></xsl:stylesheet>`, true},
		{head + `<xsl:template match="a"><xsl:next-match/></xsl:template></xsl:stylesheet>`, false},
		{head + `<xsl:template match="a"><b><xsl:if test="true()"><xsl:apply-imports/></xsl:if></b></xsl:template></xsl:stylesheet>`, false},
		{head + `<xsl:function name="f:g" xmlns:f="urn:f"><xsl:next-match/></xsl:function><xsl:template match="/"/></xsl:stylesheet>`, false},
		{`<r xsl:version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:value-of select="1"/></r>`, true},
	}
	for i, c := range cases {
		ss, err := Compile(c.src)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if ss.NoNextMatch != c.want {
			t.Errorf("case %d: NoNextMatch = %v, want %v", i, ss.NoNextMatch, c.want)
		}
	}
}

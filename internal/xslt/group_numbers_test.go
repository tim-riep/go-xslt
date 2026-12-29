package xslt

import "testing"

// XSLT 3.0 §14.3: two items are in one group if their grouping keys are equal by the
// operator eq, NaN being equal to itself: numbers of every type and other values, held
// against the comparison of each with each.
func TestNumericGroupingKeys(t *testing.T) {
	for _, keys := range []string{
		`1, 1.0, 1e0, xs:float(1), xs:untypedAtomic('1'), '1', 2, true()`,
		`0, -0e0, 0e0, xs:float('-0'), 0.0, 5e-324, -5e-324`,
		`xs:double('NaN'), xs:float('NaN'), 1, 'NaN', xs:double('INF'), xs:float('INF'), xs:double('-INF')`,
		`9007199254740992, 9007199254740993, 9007199254740993.0, 90071992547409930000000000000000000001, 90071992547409930000000000000000000002`,
		`0.1, 0.1e0, 1 div 3, 0.333333333333333333, 1e0 div 3, 0.10`,
		`(1 to 40) ! (. mod 7, (. mod 5) * 1.0, . idiv 9 * 1e0)`,
		`xs:date('2024-01-01'), 1, xs:duration('PT0S'), 0, xs:date('2024-01-01')`,
	} {
		sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" exclude-result-prefixes="#all">
<xsl:output method="text"/><xsl:variable name="k" select="` + keys + `"/>
<xsl:template match="/"><xsl:for-each-group select="1 to count($k)" group-by="$k[current()]"><xsl:value-of select="current-group()"/>;</xsl:for-each-group>
<xsl:text>#</xsl:text>
<xsl:for-each select="1 to count($k)"><xsl:variable name="same" select="for $i in 1 to count($k) return $i[deep-equal($k[$i], $k[current()])]"/><xsl:if test="$same[1] = ."><xsl:value-of select="$same"/>;</xsl:if></xsl:for-each></xsl:template></xsl:stylesheet>`
		ss, err := Compile(sheet)
		if err != nil {
			t.Fatal(err)
		}
		out, _, err := ss.Transform("<a/>", nil)
		if err != nil {
			t.Fatal(err)
		}
		i := 0
		for out[i] != '#' {
			i++
		}
		if got, want := out[:i], out[i+1:]; got != want {
			t.Errorf("%s:\n got %s\nwant %s", keys, got, want)
		}
	}
}

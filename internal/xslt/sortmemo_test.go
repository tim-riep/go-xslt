package xslt

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// TestSortMemo: a list sorted again, and a part of a sorted list sorted again, give what
// sorting them anew gives, whatever the keys and their types.
func TestSortMemo(t *testing.T) {
	rnd := rand.New(rand.NewSource(7))
	var src strings.Builder
	src.WriteString("<r>")
	vals := []string{"1", "2", "10", "1.0", "", "b", "B", "a", "1e0", "0.1", "x y", "NaN"}
	for i := range 30 {
		fmt.Fprintf(&src, `<p id="%d" k="%s"`, i, vals[rnd.Intn(len(vals))])
		if i%4 > 0 {
			fmt.Fprintf(&src, ` n="%s"`, []string{"3", "3.0", "0.30000000000000000001", "0.3", "7"}[rnd.Intn(5)])
		}
		src.WriteString("/>")
	}
	src.WriteString("</r>")
	sorts := []string{
		`<xsl:sort select="string-length(@k)" order="descending"/>`,
		`<xsl:sort select="@k"/>`,
		`<xsl:sort select="@n"/>`,
		`<xsl:sort select="@k" data-type="number"/><xsl:sort select="@n" order="descending"/>`,
		`<xsl:sort select="if (@id = '3') then xs:double(0.2) else @n ! xs:decimal(.)"/>`,
		`<xsl:sort select="@n ! xs:decimal(.)"/>`,
		// With the double gone the decimals are compared exactly.
		`<xsl:sort select="if (@id = '3') then 2e-1 else if (number(@id) mod 3 = 0) then 0.30000000000000000001 else 0.3"/>`,
		`<xsl:sort select="@n ! xs:float(.)"/>`,
		`<xsl:sort select="position() mod 5"/>`,
		`<xsl:sort select="last() - position()"/>`,
		`<xsl:sort select="string-length(@k) * $f"/>`,
		`<xsl:sort select="string-length(@k)" order="{$o}"/>`,
		`<xsl:sort select="@k" lang="de"/>`,
		`<xsl:sort select="@k" case-order="lower-first"/>`,
		`<xsl:sort select="@k" collation="http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive"/>`,
	}
	hits := 0
	for _, s := range sorts {
		for _, extra := range []string{"", ` default-collation="http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive"`} {
			sheet := `<xsl:stylesheet version="3.0"` + extra + ` xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="f">
<xsl:output method="text"/><xsl:param name="f" select="1"/>
<xsl:function name="f:sort" as="element()*"><xsl:param name="p" as="element()*"/><xsl:param name="f"/><xsl:param name="o"/><xsl:for-each select="$p">` + s + `<xsl:sequence select="."/></xsl:for-each></xsl:function>
<xsl:function name="f:walk" as="xs:string*"><xsl:param name="p" as="element()*"/><xsl:param name="n"/>
 <xsl:variable name="s" select="f:sort($p, if ($n mod 2 = 0) then 1 else -1, if ($n mod 3 = 0) then 'ascending' else 'descending')"/>
 <xsl:sequence select="string-join($s/@id, ' ')"/>
 <xsl:if test="exists($s[2])"><xsl:sequence select="if ($n mod 7 = 3) then f:walk($s[position() lt last()], $n + 1) else if ($n mod 7 = 5) then f:walk(reverse($s), $n + 1) else f:walk($s[position() gt 1], $n + 1)"/></xsl:if></xsl:function>
<xsl:template match="/"><xsl:variable name="all" select="r/p"/><xsl:value-of select="count(f:sort($all, 1, 'ascending')), string-join(f:sort($all[position() le 20], 1, 'ascending')/@id, ' '), f:walk(r/p, 0), f:walk(r/p, 1), f:walk(reverse(r/p), 2)" separator="&#10;"/></xsl:template></xsl:stylesheet>`
			var got [2]string
			for i := range got {
				disableValueBody = i == 1
				ss, err := Compile(sheet)
				if err != nil {
					t.Fatal(err)
				}
				res, _, err := ss.Transform(src.String(), nil)
				if err != nil {
					res = err.Error()
				}
				got[i] = res
			}
			disableValueBody = false
			if got[0] != got[1] {
				t.Errorf("%s%s:\n%s\nwant\n%s", s, extra, got[0], got[1])
			}
			if strings.Count(got[0], "\n") > 80 {
				hits++
			}
		}
	}
	if hits < 20 {
		t.Errorf("only %d runs without an error", hits)
	}
}

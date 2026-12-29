package xslt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPatternsHaveTheStaticContext: a predicate of a pattern means what the same
// expression means elsewhere on the element (XSLT 3.0 §5.5.4): the default
// collation, the decimal formats, the static base URI, the functions a
// function-lookup finds; and there are no captured substrings (§5.3.4).
func TestPatternsHaveTheStaticContext(t *testing.T) {
	const ci = "http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive"
	conds := []string{
		`@x = 'ABC'`,
		`(@x, 'q')[. = 'ABC'] = 'abc'`,
		`default-collation() = '` + ci + `'`,
		`format-number(1.5, '0,0') = '1,5'`,
		`format-number(1.5, '0!0', 'e') = '1!5'`,
		`exists(function-lookup(xs:QName('f:g'), 0))`,
		`(1 to 2)[exists(function-lookup(xs:QName('f:g'), 0))][2] = 2`,
		`ends-with(static-base-uri(), '/q')`,
		`current-dateTime() = $now`,
		`(1, 2) ! current-dateTime() = $now`,
		`regex-group(1) = ''`,
		`empty(current-output-uri())`,
		`current()/@x = 'abc'`,
	}
	var decl, body strings.Builder
	for i, c := range conds {
		m := string(rune('a' + i))
		decl.WriteString(`<xsl:template match="b[` + c + `]" mode="` + m + `">t</xsl:template><xsl:template match="b" mode="` + m + `" priority="-9">NO</xsl:template>
			<xsl:key name="` + m + `" match="b[` + c + `]" use="1"/>
			<xsl:accumulator name="` + m + `" initial-value="0"><xsl:accumulator-rule match="b[` + c + `]" select="1"/></xsl:accumulator>`)
		body.WriteString(`<xsl:apply-templates select="." mode="` + m + `"/><xsl:value-of select="count(key('` + m + `', 1)), accumulator-before('` + m + `')"/>
			<xsl:text> </xsl:text><xsl:number count="b[` + c + `]"/><xsl:for-each-group select="., ." group-starting-with="b[` + c + `]">g</xsl:for-each-group>;`)
	}
	sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="urn:f" xml:base="http://x.y/q" default-collation="` + ci + `">
		<xsl:output method="text"/><xsl:decimal-format decimal-separator="," grouping-separator="."/><xsl:decimal-format name="e" decimal-separator="!"/>
		<xsl:mode use-accumulators="#all"/>
		<xsl:function name="f:g" visibility="public">1</xsl:function><xsl:variable name="now" select="current-dateTime()"/>` + decl.String() +
		`<xsl:template match="/"><xsl:variable name="b" select="a/b"/><xsl:analyze-string select="'z'" regex="(z)"><xsl:matching-substring><xsl:for-each select="$b">` + body.String() + `</xsl:for-each></xsl:matching-substring></xsl:analyze-string></xsl:template></xsl:stylesheet>`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "s.xsl"), []byte(sheet), 0o600); err != nil {
		t.Fatal(err)
	}
	ss, err := CompileFrom(sheet, dir)
	if err != nil {
		t.Fatal(err)
	}
	rr, err := ss.TransformEntry(`<a><b x="abc"/></a>`, Entry{}, "")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSpace(rr.Output), ";")
	if len(got) != len(conds)+1 {
		t.Fatalf("%d parts: %s", len(got), rr.Output)
	}
	for i, c := range conds {
		if g := strings.Join(strings.Fields(got[i]), " "); g != "t1 1 1gg" {
			t.Errorf("[%s]: %q", c, g)
		}
	}
}

// TestPatternPredicatesHaveABooleanValue: a predicate without an effective boolean
// value is an error in patterns too, that is, the pattern does not match (XSLT 3.0
// §5.5.4), whichever way the step is matched.
func TestPatternPredicatesHaveABooleanValue(t *testing.T) {
	for pattern, want := range map[string]string{
		`b[(2, 3)]`:                              "NNN",
		`b[@x][(2, 3)]`:                          "NNN",
		`b[index-of((1, 2, 2), 2)]`:              "NNN",
		`a/b[(1 to 3)[. gt 1]]`:                  "NNN",
		`b[current-date()]`:                      "NNN",
		`b[('a', 'b')]`:                          "NNN",
		`b[(1 to 3)[. eq 2]]`:                    "NYN",
		`b['a']`:                                 "YYY",
		`b[(., 2)]`:                              "YYY",
		`a//b[(2, 3)]`:                           "NNN",
		`descendant::b[(2, 3)]`:                  "NNN",
		`b[@y = 1 or (2, 3)]`:                    "YNN",
		`b[if (@y = 2) then (1, 2) else true()]`: "YNY",
	} {
		sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output method="text"/>
			<xsl:template match="/"><xsl:apply-templates select="//b"/></xsl:template>
			<xsl:template match="b">N</xsl:template><xsl:template match="` + pattern + `" priority="5">Y</xsl:template></xsl:stylesheet>`
		if got := crRun(t, sheet, `<a><b x="1" y="1"/><b x="1" y="2"/><b x="1" y="3"/></a>`, false); got != want {
			t.Errorf("%s: %s, want %s", pattern, got, want)
		}
	}
}

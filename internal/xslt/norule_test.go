package xslt

import (
	"strings"
	"testing"
)

// There is no current template rule inside an instruction that changes the
// focus (XSLT 3.0 §6.7), nor in the content of an xsl:sort.
func TestNoCurrentTemplateRule(t *testing.T) {
	for _, body := range []string{
		`<xsl:for-each select="*">#</xsl:for-each>`,
		`<xsl:for-each select="1, [2]">#</xsl:for-each>`,
		`<xsl:for-each-group select="*" group-by="1">#</xsl:for-each-group>`,
		`<xsl:for-each-group select="*" group-starting-with="*">#</xsl:for-each-group>`,
		`<xsl:iterate select="*">#</xsl:iterate>`,
		`<xsl:iterate select="*"><xsl:on-completion>#</xsl:on-completion></xsl:iterate>`,
		`<xsl:analyze-string select="'a'" regex="a"><xsl:matching-substring>#</xsl:matching-substring></xsl:analyze-string>`,
		`<xsl:merge><xsl:merge-source select="*"><xsl:merge-key select="1"/></xsl:merge-source><xsl:merge-action>#</xsl:merge-action></xsl:merge>`,
		`<xsl:copy select="b">#</xsl:copy>`,
		`<xsl:for-each select="*"><xsl:sort>#</xsl:sort></xsl:for-each>`,
		`<xsl:apply-templates select="*"><xsl:sort>#</xsl:sort></xsl:apply-templates>`,
	} {
		for _, in := range []string{`<xsl:next-match/>`, `<xsl:apply-imports/>`} {
			sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
				<xsl:template match="a">` + strings.Replace(body, "#", in, 1) + `</xsl:template></xsl:stylesheet>`
			if got := crRun(t, sheet, `<a><b/></a>`, false); !strings.Contains(got, "XTDE0560") {
				t.Errorf("%s in %s: %s", in, body, got)
			}
		}
	}
	// After it, and where the focus stays, the rule is there.
	sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output omit-xml-declaration="yes"/>
		<xsl:template match="b" priority="-1">x</xsl:template>
		<xsl:template match="b"><r><xsl:iterate select="1 to 2">.</xsl:iterate><xsl:for-each-group select="1" group-by="1">.</xsl:for-each-group>
			<xsl:copy><xsl:next-match/></xsl:copy><xsl:where-populated><q><xsl:next-match/></q></xsl:where-populated></r></xsl:template></xsl:stylesheet>`
	if got, want := crRun(t, sheet, `<a><b/></a>`, false), `<r>...<b>x</b><q>x</q></r>`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// xsl:next-match and xsl:apply-imports choose by the usual criteria: two rules
// that tie are an error in a mode with on-multiple-match="fail".
func TestNextMatchAmbiguous(t *testing.T) {
	const h = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output omit-xml-declaration="yes"/>`
	const rules = `<xsl:template match="b" priority="2">[<xsl:next-match/>]</xsl:template>
		<xsl:template match="b[true()]">1</xsl:template><xsl:template match="a/b">2</xsl:template></xsl:stylesheet>`
	if got := crRun(t, h+`<xsl:mode on-multiple-match="fail"/>`+rules, `<a><b/></a>`, false); !strings.Contains(got, "XTDE0540") {
		t.Errorf("fail: %s", got)
	}
	if got := crRun(t, h+rules, `<a><b/></a>`, false); got != "[2]" {
		t.Errorf("use-last: %s", got)
	}
	// The alternatives of one pattern are no conflict.
	if got := crRun(t, h+`<xsl:mode on-multiple-match="fail"/><xsl:template match="b" priority="2">[<xsl:next-match/>]</xsl:template>
		<xsl:template match="b[true()]|a/b">1</xsl:template></xsl:stylesheet>`, `<a><b/></a>`, false); got != "[1]" {
		t.Errorf("union: %s", got)
	}
}

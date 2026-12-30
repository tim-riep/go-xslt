package xslt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What a stream reads and lets go of again must not change a result: copies keep
// the values of the accumulators (XSLT 3.0 §18.2.10), what is skipped is checked,
// and a predicate that is a number selects by position.
func TestStreamedCopiesAndSkips(t *testing.T) {
	dir := t.TempDir()
	doc := `<d><g k="1"><a/>x</g><g k="2"><a/><a/></g><h><i j="1"/></h><g k="3"/></d>`
	acc := `<xsl:accumulator name="n" streamable="yes" initial-value="0"><xsl:accumulator-rule match="g" select="$value + 1"/><xsl:accumulator-rule match="a" select="$value + 10" phase="end"/></xsl:accumulator>`
	source := func(body string) string {
		return `<xsl:source-document href="d.xml" streamable="@@" use-accumulators="n">` + body + `</xsl:source-document>`
	}
	for _, c := range []struct{ name, doc, body, want, err string }{
		{"copies that outlive the stream", doc, `<xsl:variable name="c" as="element()*">` + source(`<xsl:for-each select="d/g"><xsl:sequence select="copy-of(.)"/></xsl:for-each>`) + `</xsl:variable><xsl:value-of select="$c/accumulator-before('n'), $c/accumulator-after('n'), $c/a/accumulator-after('n')"/>`, "1 12 33 11 32 33 11 22 32", ""},
		{"copies of copies", doc, `<xsl:variable name="c" as="element()*">` + source(`<xsl:for-each select="d/g/copy-of()"><xsl:copy-of select="." copy-accumulators="yes"/></xsl:for-each>`) + `</xsl:variable><xsl:value-of select="$c/copy-of()/accumulator-after('n')"/>`, "11 32 33", ""},
		{"a numeric predicate", doc, source(`<xsl:for-each select="d/g[if (@k = '1') then 1 else 2]"><xsl:value-of select="@k"/>,</xsl:for-each>`), "1,2,", ""},
		{"a predicate that reads the root behind an operator", doc, source(`<xsl:for-each select="d/g[@x or /d/g[3]]"><xsl:value-of select="@k"/>,</xsl:for-each>`), "1,2,3,", ""},
		{"groups of adjacent records", doc, source(`<xsl:for-each-group select="d/*" group-adjacent="name()"><xsl:value-of select="current-grouping-key(), count(current-group())"/>,</xsl:for-each-group>`), "g 2,h 1,g 1,", ""},
		{"beside the loop", doc, source(`<xsl:element name="e"><xsl:attribute name="a" select="1"/><xsl:for-each select="d/g"><xsl:value-of select="@k"/></xsl:for-each>.</xsl:element>`), `<e a="1">123.</e>`, ""},
		{"skipped: tags", strings.Replace(doc, `<i j="1"/>`, `<i></j>`, 1), source(`<xsl:for-each select="d/g">.</xsl:for-each>`), "", "FODC0002"},
		{"skipped: a prefix", strings.Replace(doc, `<i j="1"/>`, `<p:i/>`, 1), source(`<xsl:for-each select="d/g">.</xsl:for-each>`), "", "FODC0002"},
		{"skipped: an attribute twice", strings.Replace(doc, `<i j="1"/>`, `<i j="1" j="2"/>`, 1), source(`<xsl:for-each select="d/g">.</xsl:for-each>`), "", "FODC0002"},
		{"skipped: one name by two prefixes", strings.Replace(doc, `<i j="1"/>`, `<i xmlns:p="u" xmlns:q="u" p:j="1" q:j="2"/>`, 1), source(`<xsl:for-each select="d/g">.</xsl:for-each>`), "", "FODC0002"},
		{"skipped: declarations", strings.Replace(doc, `<i j="1"/>`, `<p:i xmlns:p="u"><p:j p:k="1"/></p:i>`, 1), source(`<xsl:for-each select="d/g">.</xsl:for-each>`), "...", ""},
		{"skipped: a prefix of a sibling", strings.Replace(doc, `<i j="1"/>`, `<p:i xmlns:p="u"/><p:i/>`, 1), source(`<xsl:for-each select="d/g">.</xsl:for-each>`), "", "FODC0002"},
		{"written to what was read", doc, source(`<xsl:for-each select="d/g">.</xsl:for-each>`) + `<xsl:result-document href="d.xml"/>`, "", "XTDE1500"},
	} {
		if err := os.WriteFile(filepath.Join(dir, "d.xml"), []byte(c.doc), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, streamable := range []string{"yes", "no"} {
			ss, err := CompileFrom(`<xsl:stylesheet version="3.0" xmlns:xsl="`+NS+`"><xsl:output omit-xml-declaration="yes"/>`+acc+`<xsl:template name="main">`+strings.Replace(c.body, "@@", streamable, 1)+`</xsl:template></xsl:stylesheet>`, dir)
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
				break
			}
			res, err := ss.TransformEntry("", Entry{Template: "main"}, dir)
			switch {
			case c.err != "":
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Errorf("%s, streamable=%s: %v, want %s", c.name, streamable, err, c.err)
				}
			case err != nil:
				t.Errorf("%s, streamable=%s: %v", c.name, streamable, err)
			case res.Output != c.want:
				t.Errorf("%s, streamable=%s: got %q, want %q", c.name, streamable, res.Output, c.want)
			}
		}
	}
}

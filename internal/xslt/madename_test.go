package xslt

import (
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// The names xsl:element and xsl:attribute compute are remembered per run, and
// constant ones made when compiled: each value must give the name, or the error,
// that belongs to it, in any order.
func TestComputedNames(t *testing.T) {
	sheet := func(body string) string {
		return `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns="urn:d" xmlns:p="urn:p"><xsl:output omit-xml-declaration="yes"/>
		<xsl:template match="/"><r xmlns=""><xsl:for-each select="//i">` + body + `</xsl:for-each></r></xsl:template></xsl:stylesheet>`
	}
	run := func(body, src string) (string, error) {
		return mtERun(t, sheet(body), src)
	}
	src := `<l><i n="a" u="urn:x"/><i n=" a " u="urn:y"/><i n="p:a" u=""/><i n="a" u="urn:x"/></l>`
	cases := []struct{ body, want string }{
		{`<xsl:element name="{@n}"/>`, `<a/><a/><p:a/><a/>`},
		{`<xsl:element name="{@n}" namespace="{@u}"/>`, `<a xmlns="urn:x"/><a xmlns="urn:y"/><a/><a xmlns="urn:x"/>`},
		{`<xsl:element name="p:c"><xsl:attribute name="k" select="@n"/><xsl:attribute name="p:k" select="1, 2"/></xsl:element>`, ``},
		{`<e xmlns=""><xsl:attribute name="{@n}" select="position()"/></e>`, ``},
		{`<e xmlns=""><xsl:attribute name="k" namespace="{@u}" select="@n, @u" separator="-"/></e>`, ``},
	}
	for _, c := range cases {
		out, err := run(c.body, src)
		if err != nil {
			t.Fatalf("%s: %v", c.body, err)
		}
		if c.want != "" && !strings.Contains(strings.ReplaceAll(out, ` xmlns:p="urn:p"`, ``), strings.ReplaceAll(c.want, ` xmlns:p="urn:p"`, ``)) {
			t.Errorf("%s:\n got %s\nwant %s", c.body, out, c.want)
		}
		// One item at a time, nothing is remembered from one to the next.
		var alone strings.Builder
		doc, _ := xmltree.Parse(src)
		for _, i := range doc.Children[0].Children {
			n, _ := i.AttrLocal("n")
			u, _ := i.AttrLocal("u")
			one, err := run(c.body, `<l><i n="`+n+`" u="`+u+`"/></l>`)
			if err != nil {
				t.Fatal(err)
			}
			alone.WriteString(one)
		}
		if !strings.Contains(c.body, "position()") {
			strip := strings.NewReplacer("<r>", "", "</r>", "", ` xmlns:p="urn:p"`, "", "<r/>", "", "<r xmlns:p=\"urn:p\">", "")
			if a, b := strip.Replace(out), strip.Replace(alone.String()); a != b {
				t.Errorf("%s:\n together %s\n alone    %s", c.body, a, b)
			}
		}
	}
	for body, code := range map[string]string{
		`<xsl:element name="1a"/>`:                                                   "XTDE0820",
		`<xsl:element name="{@n}!"/>`:                                                "XTDE0820",
		`<xsl:element name="{'z'}:b"/>`:                                              "XTDE0830",
		`<xsl:element name="b" namespace="http://www.w3.org/2000/xmlns/"/>`:          "XTDE0835",
		`<e><xsl:attribute name="1a"/></e>`:                                          "XTDE0850",
		`<e><xsl:attribute name="xmlns"/></e>`:                                       "XTDE0855",
		`<e><xsl:attribute name="{'z:b'}"/></e>`:                                     "XTDE0860",
		`<e><xsl:attribute name="b" namespace="http://www.w3.org/2000/xmlns/"/></e>`: "XTDE0865",
	} {
		if _, err := run(body, src); err == nil || !strings.Contains(err.Error(), code) {
			t.Errorf("%s: %v, want %s", body, err, code)
		}
		if _, err := run(`<xsl:if test="false()">`+body+`</xsl:if>`, src); err != nil {
			t.Errorf("%s, never evaluated: %v", body, err)
		}
	}
}

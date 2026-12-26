package xslt

import (
	"strings"
	"testing"
)

// The default output method (XSLT 3.0 §26.1), of the principal result and of
// one an xsl:result-document writes.
func TestInsDefaultMethod(t *testing.T) {
	const xh = `xmlns="http://www.w3.org/1999/xhtml"`
	for _, c := range []struct{ name, body, want string }{
		{"html", `<html/>`, "html"},
		{"HTML", `<HTML/>`, "html"},
		{"xhtml", `<html ` + xh + `/>`, "xhtml"},
		{"upper case in the XHTML namespace", `<HTML ` + xh + `/>`, "xml"},
		{"another namespace", `<html xmlns="urn:x"/>`, "xml"},
		{"another element", `<body><html/></body>`, "xml"},
		{"the second element", `<a/><html/>`, "xml"},
		{"after white space and a comment", `<xsl:text> </xsl:text><xsl:comment/><html/>`, "html"},
		{"after text", `x<html/>`, "xml"},
		{"no element", `x`, "xml"},
	} {
		sheet := `<xsl:stylesheet version="3.0" ` + pkANS + `><xsl:template match="/">` + c.body + `<xsl:result-document href="two">` + c.body + `</xsl:result-document></xsl:template></xsl:stylesheet>`
		ss, err := CompileWith(sheet, "", CompileOptions{})
		if err != nil {
			t.Fatal(err)
		}
		res, err := ss.TransformFull(`<r/>`, nil, "")
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if res.Method != c.want || res.Secondary[0].Method != c.want {
			t.Errorf("%s: got %s and %s, want %s", c.name, res.Method, res.Secondary[0].Method, c.want)
		}
		if res.Secondary[0].Content != res.Output {
			t.Errorf("%s: the principal result is %q, the other %q", c.name, res.Output, res.Secondary[0].Content)
		}
	}
}

// XML 1.0 has no way to write a character such as #x1 (Serialization 3.1 §5.1,
// SERE0006); XML 1.1 has.
func TestInsControlCharacterInSecondaryResult(t *testing.T) {
	const src = `<?xml version="1.1"?><a>&#1;</a>`
	res := func(attrs string) string {
		return insOne(`<xsl:result-document href="o.xml" method="xml" ` + attrs + `><xsl:copy-of select="a"/></xsl:result-document>ok`)
	}
	insEnv{}.check(t, []insCase{
		{name: "version 1.0", src: src, sheet: res(``), code: "SERE0006"},
		{name: "version 1.0 without a tree", src: src, sheet: res(`build-tree="no"`), code: "SERE0006"},
		{name: "version 1.1", src: src, sheet: res(`output-version="1.1"`), want: "ok"},
		{name: "text", src: src, sheet: strings.Replace(res(``), `method="xml"`, `method="text"`, 1), want: "ok"},
	})
}

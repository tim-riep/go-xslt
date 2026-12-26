package xslt

import "testing"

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

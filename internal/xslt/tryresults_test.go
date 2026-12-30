package xslt

import (
	"strings"
	"testing"
)

// "Any output written to the result tree during the execution of xsl:try until the
// point where the error occurs must effectively be undone" (XSLT 3.0 §8.3.1), that
// of xsl:result-document included. A secondary result that is finished is a tree of its
// own and stays (W3C suite, try-022).
func TestTryUndoesResultDocuments(t *testing.T) {
	const fail = `<xsl:sequence select="error()"/>`
	cases := []struct{ name, body, want string }{
		{"principal result", `<xsl:try><xsl:result-document>a<b>` + fail + `</b></xsl:result-document><xsl:catch>c</xsl:catch></xsl:try>`, "c"},
		{"written again", `<xsl:try><xsl:result-document>a` + fail + `</xsl:result-document><xsl:catch><xsl:result-document>c</xsl:result-document></xsl:catch></xsl:try>`, "c"},
		{"after it was finished", `<xsl:try><xsl:result-document method="xml">a</xsl:result-document>` + fail + `<xsl:catch>c</xsl:catch></xsl:try>`, "c"},
		{"its output definition", `<xsl:try><xsl:result-document method="json">1</xsl:result-document>` + fail + `<xsl:catch><a/>c</xsl:catch></xsl:try>`, "<a/>c"},
		{"secondary result", `<xsl:try><xsl:result-document href="x">a</xsl:result-document>` + fail + `<xsl:catch>c</xsl:catch></xsl:try>`, "c|x=a"},
		{"unfinished secondary result written again", `<xsl:result-document href="w">w</xsl:result-document><xsl:try><xsl:result-document href="x">a` + fail + `</xsl:result-document><xsl:catch><xsl:result-document href="x">c</xsl:result-document></xsl:catch></xsl:try>`, "|w=w|x=c"},
		{"inner xsl:try", `<xsl:try><xsl:result-document href="x">a</xsl:result-document><xsl:try><xsl:result-document href="y">b</xsl:result-document>` + fail + `<xsl:catch>c</xsl:catch></xsl:try><xsl:catch>d</xsl:catch></xsl:try>`, "c|x=a|y=b"},
		{"no catch of the inner one", `<xsl:try><xsl:try><xsl:result-document href="y">b</xsl:result-document>` + fail + `<xsl:catch errors="Q{u}other">c</xsl:catch></xsl:try><xsl:catch>d</xsl:catch></xsl:try>`, "d|y=b"},
		{"no error", `<xsl:try><xsl:result-document href="x">a</xsl:result-document>b<xsl:catch>c</xsl:catch></xsl:try>`, "b|x=a"},
		{"within a result document", `<xsl:result-document href="x">a<xsl:try><xsl:result-document>p` + fail + `</xsl:result-document><xsl:catch>c</xsl:catch></xsl:try></xsl:result-document>`, "|x=ac"},
	}
	for _, c := range cases {
		rr, err := coreEntry(t, `<xsl:stylesheet version="3.0" xmlns:xsl="`+NS+`"><xsl:output omit-xml-declaration="yes"/><xsl:template match="/">`+c.body+`</xsl:template></xsl:stylesheet>`, "<r/>", Entry{})
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		got := rr.Output
		for _, d := range rr.Secondary {
			got += "|" + d.Href + "=" + d.Content
		}
		if got = strings.ReplaceAll(got, "\n", ""); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

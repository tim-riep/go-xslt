package engine

import (
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// The limit of a string's length is an ordinary error for the host, whatever puts the
// string together, and no xsl:try catches it.
func TestLongestStringDiagnostics(t *testing.T) {
	old := xmltree.MaxString
	defer func() { xmltree.MaxString = old }()
	xmltree.MaxString = 100_000
	loop := func(param, last string) string {
		return `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:template match="/"><xsl:try><xsl:iterate select="1 to 40">` +
			`<xsl:param name="s" select="'x'"/><xsl:on-completion select="string-length($s)"/><xsl:next-iteration>` + param +
			`</xsl:next-iteration></xsl:iterate><xsl:catch select="'caught'"/></xsl:try>` + last + `</xsl:template></xsl:stylesheet>`
	}
	const twice = `<xsl:value-of select="$s"/><xsl:value-of select="$s"/>`
	for _, sheet := range []string{
		loop(`<xsl:with-param name="s" select="$s || $s"/>`, ""),
		loop(`<xsl:with-param name="s">`+twice+`</xsl:with-param>`, ""),
		loop(`<xsl:with-param name="s"><xsl:copy-of select="."/>`+twice+`</xsl:with-param>`, ""),
		loop(`<xsl:with-param name="s" select="string-join(($s, $s), ' ')"/>`, ""),
	} {
		res := Transform(Request{Stylesheet: sheet, Source: "<a/>"})
		if len(res.Diagnostics) != 1 || res.Diagnostics[0].Code != "XPDY0130" || !strings.Contains(res.Diagnostics[0].Message, "a string of more than") {
			t.Errorf("%s: %+v, output %.40q", sheet, res.Diagnostics, res.Output)
		}
	}
	failed := Transform(Request{Stylesheet: `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:template match="/"><xsl:message>hello</xsl:message>
<xsl:value-of select="string-length(fold-left(1 to 40, 'x', function($s, $i) { $s || $s }))"/></xsl:template></xsl:stylesheet>`, Source: "<a/>"})
	if len(failed.Messages) != 1 || len(failed.Diagnostics) != 1 || failed.Diagnostics[0].Code != "XPDY0130" {
		t.Errorf("messages: %+v", failed)
	}
	res := EvalXPath(XPathRequest{Expression: `string-length(fold-left(1 to 40, "x", function($s, $i) { $s || $s }))`, Source: "<a/>"})
	if len(res.Diagnostics) != 1 || res.Diagnostics[0].Code != "XPDY0130" {
		t.Errorf("EvalXPath: %+v", res.Diagnostics)
	}
}

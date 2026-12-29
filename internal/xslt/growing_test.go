package xslt

import (
	"fmt"
	"strings"
	"testing"
)

// TestGrowingTypedLists: a list with a declared type that a loop or a
// recursion lengthens by one item per step has only the new item tested, and
// one of another type is still an error, at whichever end it is put.
func TestGrowingTypedLists(t *testing.T) {
	const n = 150
	for _, typ := range []struct{ as, good, bad string }{
		{"xs:integer*", "$i", "'x' || $i"},
		{"xs:string*", "'x' || $i", "$i"},
		{"element(a)*", "$d/r/a[$i]", "$d/r/b"},
		{"element()*", "$d/r/*[$i]", "$d/r/a[1]/@k"},
		{"map(*)*", "map{$i:1}", "[$i]"},
		{"xs:decimal*", "$i", "1e0"},
	} {
		for _, add := range []string{"$l, NEW", "NEW, $l"} {
			for _, bad := range []int{0, 1, 70, 149} {
				item := fmt.Sprintf("(if ($i = %d) then %s else %s)", bad, typ.bad, typ.good)
				list := strings.Replace(add, "NEW", item, 1)
				for form, body := range map[string]string{
					"iterate":  `<xsl:iterate select="1 to ` + fmt.Sprint(n) + `"><xsl:param name="l" as="` + typ.as + `"/><xsl:on-completion select="count($l)"/><xsl:variable name="i" select="."/><xsl:next-iteration><xsl:with-param name="l" select="` + list + `"/></xsl:next-iteration></xsl:iterate>`,
					"template": `<xsl:call-template name="t"/>`,
					"function": `<xsl:sequence select="f:f(1, ())"/>`,
				} {
					out, err := mtERun(t, `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="urn:f">
					<xsl:variable name="d"><r>`+strings.Repeat("<a k='1'/>", n)+`<b/></r></xsl:variable>
					<xsl:template match="/"><o>`+body+`</o></xsl:template>
					<xsl:template name="t"><xsl:param name="i" as="xs:integer" select="1"/><xsl:param name="l" as="`+typ.as+`"/>
					<xsl:choose><xsl:when test="$i gt `+fmt.Sprint(n)+`"><xsl:sequence select="count($l)"/></xsl:when><xsl:otherwise><xsl:call-template name="t"><xsl:with-param name="i" select="$i + 1"/><xsl:with-param name="l" select="`+list+`"/></xsl:call-template></xsl:otherwise></xsl:choose></xsl:template>
					<xsl:function name="f:f"><xsl:param name="i" as="xs:integer"/><xsl:param name="l" as="`+typ.as+`"/><xsl:sequence select="if ($i gt `+fmt.Sprint(n)+`) then count($l) else f:f($i + 1, (`+list+`))"/></xsl:function>
					</xsl:stylesheet>`, "<r/>")
					switch {
					case bad == 0 && (err != nil || !strings.Contains(out, ">150<")):
						t.Errorf("%s, %s, %s: %q, %v", typ.as, add, form, out, err)
					case bad > 0 && (err == nil || !strings.Contains(err.Error(), "XTTE0") && !strings.Contains(err.Error(), "XPTY0004")):
						t.Errorf("%s, %s, %s, wrong item %d: %q, %v", typ.as, add, form, bad, out, err)
					}
				}
			}
		}
	}
}

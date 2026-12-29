package engine_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

func sheetOf(body string) string {
	return `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="f">` + body + "</xsl:stylesheet>"
}

// A stylesheet that cannot be compiled is reported with all its static errors, once
// each, the one that ended the compile first.
func TestAllStaticErrors(t *testing.T) {
	for _, c := range []struct {
		name, body string
		want       []string
	}{
		{"one", `<xsl:template match="/"><xsl:value-of select="1 +"/></xsl:template>`, []string{"1 XPST0003"}},
		{"every kind", `
<xsl:param name="p" as="xs:interger"/>
<xsl:function name="f:a"><xsl:param name="x"/><xsl:sequence select="$x + "/></xsl:function>
<xsl:template match="/">
<a b="{$none}"/>
<xsl:valueof select="1"/>
<xsl:value-of selct="1"/>
<xsl:value-of select="f:a(1), f:b(2), $p"/>
<xsl:call-template name="none"/>
<xsl:call-template name="broken"/>
<xsl:if test="a["><xsl:value-of select="upper(1)"/></xsl:if>
</xsl:template>
<xsl:template name="broken" match="b[c"/>
<xsl:template name="good"><xsl:value-of select="$p"/></xsl:template>
`, []string{"7 XTSE0090", "2 XPST0051", "3 XPST0003", "5 XPST0008", "6 XTSE0010", "8 XPST0017", "9 XTSE0650", "11 XPST0003", "13 XTSE0340"}},
		// Nothing is said of what a later version of XSLT may have.
		{"a later version", `<xsl:template match="/"><xsl:value-of select="1 +"/>
<xsl:sequence version="4.0"><xsl:future><xsl:when/></xsl:future></xsl:sequence>
</xsl:template>`, []string{"1 XPST0003", "2 XTSE0010"}},
		{"the static pass ends it", `<xsl:variable name="v" static="yes" select="1 +"/>
<xsl:template match="/"><xsl:value-of select="1 +"/></xsl:template>`, []string{"1 XPST0003"}},
	} {
		req := engine.Request{Stylesheet: sheetOf(c.body), Source: "<a/>"}
		res := engine.Transform(req)
		var got []string
		for _, d := range res.Diagnostics {
			got = append(got, fmt.Sprint(d.Line, " ", d.Code))
			if d.Phase != "compile" || d.Severity != engine.SeverityError {
				t.Errorf("%s: %+v", c.name, d)
			}
		}
		if strings.Join(got, ", ") != strings.Join(c.want, ", ") {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		sheet, diags := engine.Compile(req)
		if sheet != nil || fmt.Sprint(diags) != fmt.Sprint(res.Diagnostics) {
			t.Errorf("%s: Compile gives %v", c.name, diags)
		}
	}
	// A simplified stylesheet; errors in several modules name them.
	res := engine.Transform(engine.Request{Source: "<a/>", Stylesheet: `<a xsl:version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
<xsl:value-of select="$x"/>
<xsl:value-of select="1 +"/></a>`})
	if len(res.Diagnostics) != 2 || res.Diagnostics[0].Line+res.Diagnostics[1].Line != 5 {
		t.Errorf("simplified: %v", res.Diagnostics)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "m.xsl"), []byte(sheetOf("\n<xsl:template name='m'><xsl:value-of select='$y'/><xsl:value-of select='1 +'/></xsl:template>")), 0o600); err != nil {
		t.Fatal(err)
	}
	res = engine.Transform(engine.Request{Source: "<a/>", BaseDir: dir, Stylesheet: sheetOf(`<xsl:include href="m.xsl"/>` + "\n<xsl:template match='/'><xsl:value-of select='1 +'/></xsl:template>")})
	docs := map[string]int{}
	for _, d := range res.Diagnostics {
		docs[filepath.Base(d.Document)]++
	}
	if docs["m.xsl"] != 2 || docs["."] != 1 {
		t.Errorf("modules: %v", res.Diagnostics)
	}
}

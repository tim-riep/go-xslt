package engine_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

// TestPlaceInModule: the line of an error in an imported or included module is said
// together with the file it is in, a static error as a dynamic one, that of the first
// module alone.
func TestPlaceInModule(t *testing.T) {
	const head = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:err="http://www.w3.org/2005/xqt-errors">` + "\n"
	for _, c := range []struct{ name, main, module, file, code string }{
		{"run", `<xsl:import href="m.xsl"/>`, `<xsl:template match="/"><xsl:sequence select="1 + 'a'"/></xsl:template>`, "m.xsl", "XPTY0004"},
		{"static", `<xsl:include href="m.xsl"/>`, `<xsl:template match="/"><xsl:sequence select="1 +"/></xsl:template>`, "m.xsl", "XPST0003"},
		{"content", `<xsl:import href="m.xsl"/>`, `<xsl:template match="/"><xsl:sort/></xsl:template>`, "m.xsl", "XTSE0010"},
		{"main", `<xsl:import href="m.xsl"/><xsl:template match="/"><xsl:call-template name="a"/><xsl:sequence select="1 + 'a'"/></xsl:template>`, `<xsl:template name="a"/>`, "", "XPTY0004"},
		{"nested", `<xsl:template match="/"><xsl:sequence select="transform(map{'stylesheet-location':'m.xsl','source-node':/})"/></xsl:template>`, `<xsl:template match="/"><xsl:sequence select="1 + 'a'"/></xsl:template>`, "m.xsl", "XPTY0004"},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "m.xsl"), []byte(head+c.module+"</xsl:stylesheet>"), 0o644); err != nil {
			t.Fatal(err)
		}
		res := engine.Transform(engine.Request{Stylesheet: head + c.main + "</xsl:stylesheet>", Source: "<a/>", BaseDir: dir})
		if len(res.Diagnostics) != 1 {
			t.Errorf("%s: %+v", c.name, res)
			continue
		}
		d := res.Diagnostics[0]
		file := ""
		if d.Document != "" {
			file = filepath.Base(d.Document)
		}
		if file != c.file || d.Line != 2 || d.Code != c.code {
			t.Errorf("%s: %+v", c.name, d)
		}
	}
}

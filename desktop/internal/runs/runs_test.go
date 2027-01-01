package runs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

func files(t *testing.T, texts map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range texts {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func sheet(body string) string {
	return `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">` + body + `</xsl:stylesheet>`
}

func TestTransform(t *testing.T) {
	named := func(name string) string {
		return sheet(`<xsl:template name="n">` + name + `</xsl:template>`)
	}
	dir := files(t, map[string]string{
		"xsl/lib.xsl": named("beside"), "lib.xsl": named("root"), "only/root.xsl": named("from the root"),
		"common/c.xsl": named("common"), "xsl/data.xml": "<d>beside</d>", "in/a.xml": "<a/>", "xsl/main.xsl": "", "main.xsl": "",
	})
	const call = `<xsl:output method="text"/><xsl:template match="/"><xsl:call-template name="n"/></xsl:template>`
	for _, c := range []struct{ name, uri, sheet, want string }{
		{"a file beside the stylesheet", "xsl/main.xsl", sheet(`<xsl:import href="lib.xsl"/>` + call), "beside"},
		{"another folder of the project", "xsl/main.xsl", sheet(`<xsl:import href="../common/c.xsl"/>` + call), "common"},
		{"in the project folder", "main.xsl", sheet(`<xsl:import href="lib.xsl"/>` + call), "root"},
		{"written for the project folder", "xsl/main.xsl", sheet(`<xsl:import href="only/root.xsl"/>` + call), "from the root"},
		{"nowhere", "xsl/main.xsl", sheet(`<xsl:import href="none.xsl"/>` + call), "XTSE0165"},
		{"outside", "xsl/main.xsl", sheet(`<xsl:import href="../../none.xsl"/>` + call), "XTSE0165"},
		{"doc", "xsl/main.xsl", sheet(`<xsl:output method="text"/><xsl:template match="/"><xsl:value-of select="doc('data.xml'), tokenize(static-base-uri(), '/')[last()], tokenize(document-uri(/), '/')[last()]"/></xsl:template>`), "beside main.xsl a.xml"},
		{"no such path", "../main.xsl", sheet(call), "stylesheet file"},
		{"no file", "", sheet(`<xsl:import href="lib.xsl"/>` + call), "root"},
	} {
		res := Transform(engine.Request{BaseDir: dir, StylesheetURI: c.uri, SourceURI: "in/a.xml", Stylesheet: c.sheet, Source: "<a/>"})
		got := res.Output
		for _, d := range res.Diagnostics {
			got += d.Code + d.Message
		}
		if !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if r := Transform(engine.Request{BaseDir: dir, SourceURI: "/etc/passwd", Stylesheet: sheet("")}); len(r.Diagnostics) == 0 || !strings.Contains(r.Diagnostics[0].Message, "source file") {
		t.Errorf("a source outside: %v", r.Diagnostics)
	}
}

func TestValidate(t *testing.T) {
	const head = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">`
	el := func(name string) string {
		return head + `<xs:element name="` + name + `" type="xs:integer"/></xs:schema>`
	}
	dir := files(t, map[string]string{"xsd/part.xsd": el("a"), "part.xsd": el("b"), "only/root.xsd": el("c")})
	for _, c := range []struct {
		base, include, instance string
		valid                   bool
	}{
		{"xsd", "part.xsd", "<a>1</a>", true}, {"xsd", "part.xsd", "<a>x</a>", false}, {"xsd", "part.xsd", "<b>1</b>", false},
		{"", "part.xsd", "<b>1</b>", true}, {"xsd", "../part.xsd", "<b>1</b>", true},
		{"xsd", "only/root.xsd", "<c>1</c>", true}, {"xsd", "only/root.xsd", "<c>x</c>", false}, {"xsd", "none.xsd", "<c>1</c>", false},
	} {
		v := Validate(engine.ValidateRequest{BaseDir: filepath.Join(dir, c.base), Security: engine.Security{AllowedDirs: []string{dir}},
			Schemas: []string{head + `<xs:include schemaLocation="` + c.include + `"/></xs:schema>`}, Instance: c.instance})
		if v.Valid != c.valid {
			t.Errorf("%s in %q, %s: %v", c.include, c.base, c.instance, v.Diagnostics)
		}
	}
}

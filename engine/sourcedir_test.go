package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

// The DTD and the external entities of a source are looked for beside the source, not
// beside the stylesheet (XML 1.0 §4.2.2), for a parsed Document too.
func TestDTDBesideTheSource(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dtd := func(kind string) string {
		return `<!ELEMENT r ANY><!ATTLIST r kind CDATA "` + kind + `"><!ENTITY e SYSTEM "e.txt">`
	}
	write("data/r.dtd", dtd("right"))
	write("data/e.txt", "beside the source")
	write("xsl/r.dtd", dtd("wrong"))
	write("xsl/e.txt", "beside the stylesheet")
	const source = `<!DOCTYPE r SYSTEM "r.dtd"><r>&e;</r>`
	const want = "right: beside the source"
	uri := filepath.Join(dir, "data", "d.xml")
	sec := engine.Security{AllowedDirs: []string{dir}}
	req := engine.Request{
		Stylesheet: `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
			<xsl:output method="text"/><xsl:template match="r"><xsl:value-of select="@kind || ': ' || ."/></xsl:template></xsl:stylesheet>`,
		Source: source, SourceURI: uri, BaseDir: filepath.Join(dir, "xsl"), Security: sec,
	}
	if res := engine.Transform(req); res.Output != want {
		t.Errorf("Transform: %q %v", res.Output, res.Diagnostics)
	}
	doc, diags := engine.ParseDocument(engine.DocumentRequest{Source: source, SourceURI: uri, BaseDir: filepath.Join(dir, "xsl"), Security: sec})
	if doc == nil {
		t.Fatal(diags)
	}
	ss, diags := engine.Compile(req)
	if ss == nil {
		t.Fatal(diags)
	}
	if res := ss.Transform(engine.TransformRequest{Document: doc}); res.Output != want {
		t.Errorf("ParseDocument: %q %v", res.Output, res.Diagnostics)
	}
	req.SourceURI = "" // without it, BaseDir is all there is
	if res := engine.Transform(req); !strings.HasPrefix(res.Output, "wrong") {
		t.Errorf("no SourceURI: %q %v", res.Output, res.Diagnostics)
	}
}

// Rules for fn:parse-xml and fn:parse-xml-fragment (F&O 3.1 §14.7) and for constructed
// xml:id attributes (XSLT 3.0 §11.3).
func TestParsedTextRules(t *testing.T) {
	for _, c := range [][2]string{
		{`string(parse-xml('&lt;?xml version="1.0" encoding="iso-8859-1"?>&lt;a>é€&lt;/a>'))`, "é€"},
		{`string(parse-xml-fragment('&lt;!-- &lt;!DOCTYPE -->x'))`, "x"},
		{`string(parse-xml-fragment('&lt;![CDATA[&lt;!DOCTYPE]]>'))`, "<!DOCTYPE"},
		{`parse-xml-fragment('&lt;?xml-stylesheet a?>x')/processing-instruction() ! name()`, "xml-stylesheet"},
		{`empty(document-uri(parse-xml-fragment('x')))`, "true"},
		{`string-length(parse-xml-fragment('&#xFEFF;x'))`, "1"},
		{`string(parse-xml-fragment('&lt;?xml version="1.0" encoding="utf-8" foo?>x'))`, "err:FODC0006"},
		{`string(parse-xml-fragment('&lt;!DOCTYPE a>&lt;a/>'))`, "err:FODC0006"},
	} {
		res := engine.Transform(engine.Request{Stylesheet: `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
			<xsl:output method="text"/><xsl:template name="xsl:initial-template"><xsl:value-of select="` + strings.ReplaceAll(c[0], `"`, "&quot;") + `"/></xsl:template></xsl:stylesheet>`})
		got := res.Output
		if len(res.Diagnostics) > 0 {
			got = "err:" + res.Diagnostics[0].Code
		}
		if got != c[1] {
			t.Errorf("%s: %q, want %q (%v)", c[0], got, c[1], res.Diagnostics)
		}
	}
	for _, body := range []string{
		`<xsl:attribute name="xml:id"> 1  1 </xsl:attribute>`,
		`<xsl:attribute name="xml:id" select="' 1  1 '"/>`,
		`<xsl:attribute name="{'xml:id'}" select="' 1  1 '"/>`,
	} {
		res := engine.Transform(engine.Request{Stylesheet: `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
			<xsl:output omit-xml-declaration="yes"/><xsl:template name="xsl:initial-template"><a>` + body + `</a></xsl:template></xsl:stylesheet>`})
		if res.Output != `<a xml:id="1 1"/>` {
			t.Errorf("%s: %q %v", body, res.Output, res.Diagnostics)
		}
	}
}

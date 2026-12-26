package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

// A document that is not well-formed (XML 1.0; issues 79 to 83) is refused by
// every way a document gets in, with its position; its well-formed neighbour is
// taken.
func TestWellFormedSources(t *testing.T) {
	const (
		head  = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">`
		copyX = head + `<xsl:template match="/"><r><xsl:copy-of select="."/></r></xsl:template></xsl:stylesheet>`
		xsd   = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="a"><xs:complexType mixed="true"><xs:anyAttribute processContents="skip"/></xs:complexType></xs:element></xs:schema>`
	)
	dir := t.TempDir()
	transform := func(sheet, src string) []engine.Diagnostic {
		return engine.Transform(engine.Request{Stylesheet: sheet, Source: src, BaseDir: dir}).Diagnostics
	}
	file := func(src string) {
		if err := os.WriteFile(filepath.Join(dir, "d.xml"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entries := []struct {
		name string
		at   bool // the diagnostic names the place in the document (else fn:doc's own error will do)
		run  func(src string) []engine.Diagnostic
	}{
		{"Transform", true, func(src string) []engine.Diagnostic { return transform(copyX, src) }},
		{"ParseDocument", true, func(src string) []engine.Diagnostic {
			_, d := engine.ParseDocument(engine.DocumentRequest{Source: src})
			return d
		}},
		{"Validate", true, func(src string) []engine.Diagnostic {
			return engine.Validate(engine.ValidateRequest{Schemas: []string{xsd}, Instance: src}).Diagnostics
		}},
		{"fn:parse-xml", false, func(src string) []engine.Diagnostic {
			return engine.EvalXPath(engine.XPathRequest{Expression: "parse-xml(string(/*))",
				Source: "<s>" + strings.NewReplacer("&", "&amp;", "<", "&lt;").Replace(src) + "</s>"}).Diagnostics
		}},
		{"fn:doc", false, func(src string) []engine.Diagnostic {
			file(src)
			return transform(head+`<xsl:template match="/"><xsl:copy-of select="doc('d.xml')"/></xsl:template></xsl:stylesheet>`, "<x/>")
		}},
		{"streamed", false, func(src string) []engine.Diagnostic {
			file(src)
			return transform(head+`<xsl:template match="/"><xsl:source-document streamable="yes" href="d.xml"><xsl:for-each select="a"><xsl:value-of select="."/></xsl:for-each></xsl:source-document></xsl:template></xsl:stylesheet>`, "<x/>")
		}},
	}
	for _, c := range []struct {
		good, bad, msg string
		line, col      int
	}{
		{"<a>&#xD7FF;</a>", "<a>&#xD800;</a>", "illegal character code U+D800", 1, 4},
		{"<a b='&#xE000;'/>", "<a b='&#xDFFF;'/>", "illegal character code U+DFFF", 1, 7},
		{`<a b="1" c="2"/>`, `<a b="1"c="2"/>`, "white space is missing before an attribute", 1, 9},
		{`<a xmlns:x="u" x:b="1"/>`, `<a xmlns:x="u"x:b="1"/>`, "white space is missing before an attribute", 1, 15},
		{"<a><?xmlx x?></a>", "<a><?xml x?></a>", "very start of the document", 1, 4},
		{"<a><?X x?></a>", "<a><?XML x?></a>", "must not be called XML", 1, 4},
		{`<a/><?x version="1.0"?>`, `<a/><?xml version="1.0"?>`, "very start of the document", 1, 5},
		{`<?xml version="1.0"?><!--c--><a/>`, `<!--c--><?xml version="1.0"?><a/>`, "very start of the document", 1, 9},
		{"<?xml version=\"1.0\"?>\n<a/>", "\n<?xml version=\"1.0\"?><a/>", "very start of the document", 2, 1},
		{`<?xml version="1.0" encoding="UTF-8"?><a/>`, `<?xml encoding="UTF-8"?><a/>`, "must begin with the version", 1, 1},
		{`<?xml version="1.0" ?><a/>`, `<?xml?><a/>`, "must begin with the version", 1, 1},
		{`<?xml version="1.0" encoding="UTF-8"?><a/>`, `<?xml encoding="UTF-8" version="1.0"?><a/>`, "must begin with the version", 1, 1},
		{`<?xml version="1.0" standalone="no"?><a/>`, `<?xml version="1.0" standalone="maybe"?><a/>`, `invalid standalone "maybe"`, 1, 1},
		{`<?xml version="1.0"?><a/>`, `<?xml version="1.0" foo="x"?><a/>`, "may hold only version", 1, 1},
		{`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><a/>`, `<?xml version="1.0" standalone="yes" encoding="UTF-8"?><a/>`, "in this order", 1, 1},
		{"<a/><!--b-->", "<a/><b/>", "more than one root element", 1, 5},
		{"<a><!-- \t --></a>", "<a><!-- \f --></a>", "illegal character code U+000C", 1, 4},
	} {
		for _, e := range entries {
			if d := e.run(c.good); len(d) != 0 {
				t.Errorf("%s: %q is well-formed: %+v", e.name, c.good, d)
			}
			d := e.run(c.bad)
			if len(d) == 0 || !strings.Contains(d[0].Message, c.msg) && (e.at || d[0].Code != "FODC0002") {
				t.Errorf("%s: %q: %+v, want %q", e.name, c.bad, d, c.msg)
			} else if e.at && (d[0].Line != c.line || d[0].Col != c.col) {
				t.Errorf("%s: %q: at %d:%d, want %d:%d", e.name, c.bad, d[0].Line, d[0].Col, c.line, c.col)
			}
		}
	}
	if d := transform("\n"+copyX, "<a/>"); len(d) != 0 {
		t.Errorf("a stylesheet without a declaration: %+v", d)
	}
	if d := transform("\n<?xml version='1.0'?>"+copyX, "<a/>"); len(d) == 0 || d[0].Line != 2 {
		t.Errorf("a stylesheet with a misplaced declaration: %+v", d)
	}
}

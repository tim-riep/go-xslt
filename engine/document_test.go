package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const docSource = `<orders xmlns="urn:o" xmlns:x="urn:x">
  <order id="a" x:kind="k"><item n="1">one</item> <item n="2">two</item></order>
  <order id="b"><item n="3">three</item><note>  </note></order>
</orders>`

func mustParseDocument(t *testing.T, req DocumentRequest) *Document {
	t.Helper()
	d, diags := ParseDocument(req)
	if d == nil {
		t.Fatalf("ParseDocument: %v", diags)
	}
	return d
}

func mustCompileSheet(t *testing.T, body string) *Stylesheet {
	t.Helper()
	s, diags := Compile(Request{Stylesheet: `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"
		xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:o="urn:o" exclude-result-prefixes="#all">` + body + `</xsl:stylesheet>`})
	if s == nil {
		t.Fatalf("Compile: %v", diags)
	}
	return s
}

var docSheets = map[string]string{
	"copy": `<xsl:mode on-no-match="shallow-copy"/>`,
	"strip": `<xsl:strip-space elements="*"/><xsl:mode on-no-match="shallow-copy"/>
		<xsl:template match="o:order"><n><xsl:value-of select="count(node())"/></n></xsl:template>`,
	"keys": `<xsl:key name="k" match="o:item" use="@n"/>
		<xsl:template match="/"><r><xsl:copy-of select="key('k','3'), //o:item[@n &gt; 1]/namespace::*[name()='x']/string()"/>
		<xsl:for-each-group select="//o:item" group-by="@n mod 2"><xsl:sort select="current-grouping-key()"/><g><xsl:number count="o:item" level="any"/><xsl:sequence select="current-group()"/></g></xsl:for-each-group></r></xsl:template>`,
	"place": `<xsl:template match="/"><r u="{document-uri(/)}" b="{base-uri(/*)}" g="{generate-id(/) = generate-id(/*/..)}"/></xsl:template>`,
}

// A run on a document gives what a run on its text gives, also when many runs
// of several stylesheets and validations share it. (-race sees a write.)
func TestDocumentMatchesText(t *testing.T) {
	const xsd = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:o" elementFormDefault="qualified">
		<xs:element name="orders"><xs:complexType><xs:sequence>
		<xs:any maxOccurs="unbounded" processContents="lax"/></xs:sequence>
		<xs:assert test="count(*) = 3"/></xs:complexType></xs:element></xs:schema>`
	schema, diags := CompileSchema(ValidateRequest{Schemas: []string{xsd}, Version: XSD11})
	if schema == nil {
		t.Fatal(diags)
	}
	for _, uri := range []string{"", "/tmp/in.xml"} {
		doc := mustParseDocument(t, DocumentRequest{Source: docSource, SourceURI: uri})
		var wg sync.WaitGroup
		for name, body := range docSheets {
			sheet := mustCompileSheet(t, body)
			want := sheet.Transform(TransformRequest{Source: docSource, SourceURI: uri})
			if want.HasErrors() {
				t.Fatalf("%s: %v", name, want.Diagnostics)
			}
			for range 8 {
				wg.Go(func() {
					got := sheet.Transform(TransformRequest{Document: doc})
					if got.Output != want.Output || got.HasErrors() {
						t.Errorf("%s: got %s %v\nwant %s", name, got.Output, got.Diagnostics, want.Output)
					}
				})
			}
		}
		want := fmt.Sprint(schema.Validate(InstanceRequest{Instance: docSource}).Diagnostics)
		for range 8 {
			wg.Go(func() {
				if got := fmt.Sprint(schema.Validate(InstanceRequest{Document: doc}).Diagnostics); got != want || got == "[]" {
					t.Errorf("validation: got %s, want %s", got, want)
				}
			})
		}
		wg.Wait()
	}
}

func TestParseDocumentErrors(t *testing.T) {
	for _, c := range []struct {
		src       string
		line, col int
	}{
		{"", 0, 0},
		{"  ", 0, 0},
		{"text", 0, 0},
		{"<a>\n  <p:b/></a>", 2, 3},
		{"<a>\n<b></a>", 2, 0},
	} {
		d, diags := ParseDocument(DocumentRequest{Source: c.src})
		if d != nil || len(diags) != 1 || diags[0].Severity != SeverityError || diags[0].Code == "INTERNAL" {
			t.Errorf("%q: %v %v", c.src, d, diags)
			continue
		}
		if c.line != 0 && diags[0].Line != c.line || c.col != 0 && diags[0].Col != c.col {
			t.Errorf("%q: at %d:%d, want %d:%d", c.src, diags[0].Line, diags[0].Col, c.line, c.col)
		}
	}
}

func TestDocumentReadsNoFilesOutside(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in"), filepath.Join(dir, "secret.txt")
	if err := os.MkdirAll(in, 0o755); err != nil {
		t.Fatal(err)
	}
	for f, s := range map[string]string{out: "secret", filepath.Join(in, "ok.txt"): "fine"} {
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	src := func(f string) string { return `<!DOCTYPE a [<!ENTITY e SYSTEM "` + f + `">]><a>&e;</a>` }
	sheet := mustCompileSheet(t, `<xsl:strip-space elements="*"/><xsl:template match="/"><xsl:value-of select="'[' || . || ']'"/></xsl:template><xsl:output method="text"/>`)
	d := mustParseDocument(t, DocumentRequest{Source: src("ok.txt"), BaseDir: in})
	if got := sheet.Transform(TransformRequest{Document: d}); got.Output != "[fine]" {
		t.Errorf("control: %q %v", got.Output, got.Diagnostics)
	}
	if d, _ := ParseDocument(DocumentRequest{Source: src("../secret.txt"), BaseDir: in}); d != nil {
		if got := sheet.Transform(TransformRequest{Document: d}); strings.Contains(got.Output, "secret") {
			t.Errorf("read a file outside BaseDir: %q", got.Output)
		}
	}
}

func TestDocumentParameters(t *testing.T) {
	doc := mustParseDocument(t, DocumentRequest{Source: docSource})
	run := func(decl string) Result {
		return mustCompileSheet(t, `<xsl:output method="text"/><xsl:strip-space elements="*"/><xsl:param name="p"`+decl+`/>
			<xsl:template match="/"><xsl:value-of select="count($p//o:item), $p is root($p), count($p/*/text())"/></xsl:template>`).
			Transform(TransformRequest{Document: doc, ParamDocuments: map[string]*Document{"p": doc},
				ParamExprs: map[string]string{"p": "1"}, Params: map[string]string{"p": "x"}})
	}
	for _, decl := range []string{"", ` as="document-node()"`, ` as="document-node(element(o:orders))"`, ` as="node()*"`} {
		if got := run(decl); got.Output != "3 true 3" { // not stripped, as with parse-xml
			t.Errorf("%s: %q %v", decl, got.Output, got.Diagnostics)
		}
	}
	for _, decl := range []string{` as="element()"`, ` as="xs:integer"`} {
		if got := run(decl); len(got.Diagnostics) != 1 || got.Diagnostics[0].Code != "XTTE0590" {
			t.Errorf("%s: %q %v, want XTTE0590", decl, got.Output, got.Diagnostics)
		}
	}
}

func TestResultDocument(t *testing.T) {
	doc := mustParseDocument(t, DocumentRequest{Source: docSource})
	id := mustCompileSheet(t, docSheets["copy"])
	report := mustCompileSheet(t, `<xsl:output indent="yes" doctype-system="x.dtd"/><xsl:template match="/"><rep xmlns:r="urn:r"><r:a>1<xsl:text/>2</r:a><xsl:copy-of select="//o:item"/><b/></rep></xsl:template>`)
	first := report.Transform(TransformRequest{Document: doc, ResultDocument: true})
	if first.Document == nil || first.Output != "" || first.Method != "xml" {
		t.Fatalf("no document: %+v", first)
	}
	const want = `<rep xmlns:r="urn:r"><r:a>12</r:a><item xmlns="urn:o" xmlns:x="urn:x" n="1">one</item>`
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if got := id.Transform(TransformRequest{Document: first.Document}); !strings.Contains(got.Output, want) {
				t.Errorf("got %s %v", got.Output, got.Diagnostics)
			}
		})
	}
	wg.Wait()

	limited := report.Transform(TransformRequest{Document: doc, ResultDocument: true, Limits: Limits{MaxOutputBytes: 5}})
	if len(limited.Diagnostics) != 1 || limited.Diagnostics[0].Code != "XPDY0130" {
		t.Errorf("limit: %+v", limited)
	}
	// Two elements at the top: a source, but no instance to validate.
	two := mustCompileSheet(t, `<xsl:template match="/"><a/><b/></xsl:template>`).Transform(TransformRequest{Document: doc, ResultDocument: true})
	schema, _ := CompileSchema(ValidateRequest{Schemas: []string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="a"/></xs:schema>`}})
	if two.Document == nil || schema.Validate(InstanceRequest{Document: two.Document}).Valid {
		t.Errorf("two elements: %+v", two)
	}
	// So it is when the tree has to be serialized and parsed (a CR is no plain
	// character), with text at the top as well.
	for body, want := range map[string]string{
		"<a>y&#13;</a><b/>":  "<a>y&#xD;</a><b/>",
		"x<a>y&#13;</a><b/>": "x<a>y&#xD;</a><b/>",
		"&#13;x":             "&#xD;x",
	} {
		got := mustCompileSheet(t, `<xsl:template match="/">`+body+`</xsl:template>`).Transform(TransformRequest{Document: doc, ResultDocument: true})
		if got.Document == nil {
			t.Errorf("%s: %+v", body, got.Diagnostics)
			continue
		}
		for range 2 {
			if again := id.Transform(TransformRequest{Document: got.Document}); !strings.HasSuffix(strings.ReplaceAll(again.Output, "&#13;", "&#xD;"), want) {
				t.Errorf("%s: %q %v", body, again.Output, again.Diagnostics)
			}
		}
	}
	// Written without escaping, the text is markup.
	// A CR in a comment or a processing instruction cannot be escaped, and
	// reading the text makes a line feed of it (XML 1.0 §2.11).
	for _, name := range []string{"comment", `processing-instruction name="p"`} {
		body := `<xsl:` + name + ` select="'a' || codepoints-to-string((13, 10, 13)) || 'b'"/>`
		got := mustCompileSheet(t, `<xsl:template match="/"><x>`+body+`</x></xsl:template>`).Transform(TransformRequest{Document: doc, ResultDocument: true})
		if got.HasErrors() || got.Document == nil {
			t.Fatalf("%s: %v", name, got.Diagnostics)
		}
		for n := range got.Document.Root().Descendants() {
			if (n.Kind() == NodeComment || n.Kind() == NodePI) && n.Value() != "a\n\nb" {
				t.Errorf("%s with CR: %q", name, n.Value())
			}
		}
	}
	raw := mustCompileSheet(t, `<xsl:template match="/"><a><xsl:value-of select="'&lt;b/>'" disable-output-escaping="yes"/></a></xsl:template>`).Transform(TransformRequest{Document: doc, ResultDocument: true})
	if got := id.Transform(TransformRequest{Document: raw.Document}); !strings.HasSuffix(got.Output, "<a><b/></a>") {
		t.Errorf("raw text: %q %v", got.Output, got.Diagnostics)
	}
	// The items of a json result are no tree.
	if got := mustCompileSheet(t, `<xsl:output method="json"/><xsl:template match="/"><xsl:sequence select="map{'a':1}"/></xsl:template>`).Transform(TransformRequest{Document: doc, ResultDocument: true}); got.Document != nil || !got.HasErrors() {
		t.Errorf("json: %+v", got)
	}
}

package engine_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

// fn:unparsed-text with $encoding (F&O 3.1 §14.8.5): octets that are not of the encoding are
// FOUT1190, and so is an encoding nothing here can read.
func TestTextInEncoding(t *testing.T) {
	dir := t.TempDir()
	bodies := map[string]string{"c81": "a\x81b", "euro": "a\x80", "odd": "a", "le": "a\x00\xac\x20", "be": "\x00a\x20\xac", "lone": "\x00\xd8a\x00", "pair": "\x3d\xd8\x00\xde", "plain": "one", "e9": "a\xe9b", "utf": "é", "bom": "\xff\xfea\x00", "sjis": "\x82\xa0"}
	for name, body := range bodies {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		typ := "application/octet-stream"
		if r.URL.RawQuery != "" {
			typ = "text/plain;charset=" + r.URL.RawQuery
		}
		w.Header().Set("Content-Type", typ)
		fmt.Fprint(w, bodies[strings.TrimPrefix(r.URL.Path, "/")])
	}))
	defer srv.Close()
	eval := func(expr string) string {
		res := engine.EvalXPath(engine.XPathRequest{Expression: expr, BaseDir: dir, Security: engine.Security{AllowNetwork: true}})
		if len(res.Diagnostics) > 0 {
			return res.Diagnostics[0].Code
		}
		return res.Value
	}
	for _, c := range []struct{ file, enc, want string }{
		{"c81", "windows-1252", "FOUT1190"},
		{"euro", "windows-1252", "a€"},
		{"euro", "cp1252", "a€"},
		{"euro", "CP1252", "a€"},
		{"plain", "cp1252", "one"},
		{"plain", "iso8859-15", "one"},
		{"e9", "iso8859-15", "aéb"},
		{"e9", "iso-8859-1", "aéb"},
		{"e9", "utf-8", "FOUT1190"},
		{"e9", "us-ascii", "FOUT1190"},
		{"plain", "us-ascii", "one"},
		{"utf", "us-ascii", "FOUT1190"},
		{"odd", "utf-16le", "FOUT1190"},
		{"le", "utf-16le", "a€"},
		{"be", "utf-16", "a€"},
		{"be", "utf-16be", "a€"},
		{"lone", "utf-16le", "FOUT1190"},
		{"pair", "utf-16le", "😀"},
		{"bom", "utf-8", "a"},
		{"sjis", "shift_jis", "あ"},
		{"utf", "no-such-encoding", "FOUT1190"},
	} {
		for _, uri := range []string{c.file, srv.URL + "/" + c.file} {
			if got := eval(fmt.Sprintf("unparsed-text('%s', '%s')", uri, c.enc)); got != c.want {
				t.Errorf("%s as %s: %q, want %q", uri, c.enc, got, c.want)
			}
			if got := eval(fmt.Sprintf("unparsed-text-available('%s', '%s')", uri, c.enc)); got != fmt.Sprint(c.want != "FOUT1190") {
				t.Errorf("%s available as %s: %q", uri, c.enc, got)
			}
		}
	}
	// What the server says comes before what the caller names.
	if got := eval("unparsed-text('" + srv.URL + "/e9?iso-8859-1', 'utf-8')"); got != "aéb" {
		t.Errorf("the charset of the transport: %q", got)
	}
}

// The DTD of a source is looked for beside the source, wherever a source is handed over; a
// SourceURI that names no place (urn:) leaves it to BaseDir.
func TestSourceDTDPlace(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "src")
	if err := os.Mkdir(src, 0o700); err != nil {
		t.Fatal(err)
	}
	for dir, text := range map[string]string{base: "base", src: "src"} {
		if err := os.WriteFile(filepath.Join(dir, "a.dtd"), []byte(`<!ENTITY e "`+text+`">`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const doc = `<!DOCTYPE a SYSTEM "a.dtd"><a>&e;</a>`
	const sheet = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output method="text"/><xsl:template match="/"><xsl:value-of select="."/></xsl:template></xsl:stylesheet>`
	for uri, want := range map[string]string{"": "base", "urn:x:y": "base", "urn:x/y": "base", filepath.Join(src, "x.xml"): "src", "file://" + filepath.ToSlash(src) + "/x.xml": "src"} {
		if res := engine.Transform(engine.Request{Stylesheet: sheet, Source: doc, SourceURI: uri, BaseDir: base}); res.Output != want {
			t.Errorf("Transform, %q: %q %v, want %q", uri, res.Output, res.Diagnostics, want)
		}
		if res := engine.EvalXPath(engine.XPathRequest{Expression: "string(/)", Source: doc, SourceURI: uri, BaseDir: base}); res.Value != want {
			t.Errorf("EvalXPath, %q: %q %v, want %q", uri, res.Value, res.Diagnostics, want)
		}
		d, diags := engine.ParseDocument(engine.DocumentRequest{Source: doc, SourceURI: uri, BaseDir: base})
		if d == nil {
			t.Errorf("ParseDocument, %q: %v", uri, diags)
			continue
		}
		if got := d.Root().Value(); got != want {
			t.Errorf("ParseDocument, %q: %q, want %q", uri, got, want)
		}
	}
}

package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xsd"
)

const facadeXSL = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">`

// panicky is what a host can hand in that panics when it is used: a reader, a
// writer and a context. A panic must end in a diagnostic, never in the host.
type panicky struct {
	context.Context
	with any
}

func (p panicky) Read([]byte) (int, error)  { panic(p.with) }
func (p panicky) Write([]byte) (int, error) { panic(p.with) }
func (p panicky) Err() error                { panic(p.with) }
func (p panicky) Done() <-chan struct{}     { return make(chan struct{}) }

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, errors.New("disk on fire") }

func onlyDiag(t *testing.T, name string, ds []Diagnostic, code, phase, msg string) {
	t.Helper()
	if len(ds) != 1 || ds[0].Severity != SeverityError || ds[0].Code != code || ds[0].Phase != phase || !strings.Contains(ds[0].Message, msg) {
		t.Errorf("%s: %+v, want one error %s in phase %s with %q", name, ds, code, phase, msg)
	}
}

func TestPanicsBecomeDiagnostics(t *testing.T) {
	long := facadeXSL + `<xsl:template name="xsl:initial-template"><a><xsl:for-each select="1 to 5000"><xsl:value-of select="."/></xsl:for-each></a></xsl:template></xsl:stylesheet>`
	req := Request{Stylesheet: long, InitialTemplate: "xsl:initial-template"}
	tr := TransformRequest{InitialTemplate: "xsl:initial-template"}
	sheet, ds := Compile(req)
	if len(ds) > 0 {
		t.Fatal(ds)
	}
	for _, with := range []any{"boom", errors.New("boom"), 42} {
		p := panicky{Context: context.Background(), with: with}
		msg := "internal engine error: " + fmt.Sprint(with)
		onlyDiag(t, "TransformContext", TransformContext(p, req).Diagnostics, "INTERNAL", "run", msg)
		onlyDiag(t, "TransformTo", TransformTo(p, req).Diagnostics, "INTERNAL", "run", msg)
		onlyDiag(t, "TransformFromReader", TransformFromReader(p, req).Diagnostics, "INTERNAL", "run", msg)
		onlyDiag(t, "Stylesheet.TransformContext", sheet.TransformContext(p, tr).Diagnostics, "INTERNAL", "run", msg)
		onlyDiag(t, "Stylesheet.TransformTo", sheet.TransformTo(p, tr).Diagnostics, "INTERNAL", "run", msg)
		onlyDiag(t, "EvalXPathContext", EvalXPathContext(p, XPathRequest{Expression: "count(for $i in 1 to 5000 return $i + 1)"}).Diagnostics, "INTERNAL", "run", msg)
	}
	// The stylesheet is as usable as before.
	if res := sheet.Transform(tr); res.HasErrors() || !strings.HasSuffix(res.Output, "49995000</a>") {
		t.Errorf("after the panics: %+v", res)
	}
}

func TestFacadeRefusals(t *testing.T) {
	if s, ds := Compile(Request{}); s != nil {
		t.Error("an empty stylesheet compiled")
	} else {
		onlyDiag(t, "Compile", ds, "XTSE0010", "parse", "empty stylesheet")
	}
	sheet, ds := Compile(Request{Stylesheet: facadeXSL + `<xsl:param name="p" select="0"/><xsl:output method="text"/><xsl:template match="/" name="xsl:initial-template"><xsl:value-of select="$p"/><xsl:result-document href="b">1234567890</xsl:result-document></xsl:template></xsl:stylesheet>`})
	if len(ds) > 0 {
		t.Fatal(ds)
	}
	it := "xsl:initial-template"
	onlyDiag(t, "reader", sheet.TransformFromReader(brokenReader{}, TransformRequest{}).Diagnostics, "IO", "read", "disk on fire")

	for expr, code := range map[string]string{"1 +": "XPST0003", "$undeclared": "XPST0008", ".": "XPDY0002"} {
		tr := TransformRequest{InitialTemplate: it, ParamExprs: map[string]string{"p": expr}}
		onlyDiag(t, "Transform with "+expr, sheet.Transform(tr).Diagnostics, code, "parse", "parameter $p: ")
		var b strings.Builder
		onlyDiag(t, "TransformTo with "+expr, sheet.TransformTo(&b, tr).Diagnostics, code, "parse", "parameter $p: ")
		onlyDiag(t, "package TransformTo with "+expr, TransformTo(&b, Request{Stylesheet: facadeXSL + `</xsl:stylesheet>`, Source: "<a/>", ParamExprs: tr.ParamExprs}).Diagnostics, code, "parse", "parameter $p: ")
	}

	// Secondary results count towards the output limit.
	for limit, ok := range map[int64]bool{0: true, 11: true, 10: false} {
		tr := TransformRequest{InitialTemplate: it, Limits: Limits{MaxOutputBytes: limit}}
		var b strings.Builder
		one, two := sheet.Transform(tr), sheet.TransformTo(&b, tr)
		req := Request{Stylesheet: sheet.src, InitialTemplate: it, Limits: tr.Limits}
		b.Reset()
		three := TransformTo(&b, req)
		for i, res := range []Result{one, two, three} {
			if !ok {
				onlyDiag(t, fmt.Sprint("limit, way ", i), res.Diagnostics, "XPDY0130", "run", "larger than the limit of 10 bytes")
			} else if res.HasErrors() || len(res.SecondaryOutputs) != 1 || res.SecondaryOutputs[0].Content != "1234567890" {
				t.Errorf("limit %d, way %d: %+v", limit, i, res)
			}
		}
	}

	if d := SchemaDiagnostic(fmt.Errorf("too much: %w", xsd.ErrUnsupported)); d.Code != "UNSUPPORTED" || d.Phase != "compile" {
		t.Errorf("unsupported schema: %+v", d)
	}
}

func TestEncodeText(t *testing.T) {
	for _, c := range []struct{ enc, want string }{{"", "é€"}, {"UTF-8", "é€"}, {"windows-1252", "\xe9\x80"}} {
		if b, err := EncodeText("é€", c.enc); err != nil || string(b) != c.want {
			t.Errorf("%q: %q %v", c.enc, b, err)
		}
	}
	if _, err := EncodeText("é€", "ISO-8859-1"); err == nil || errCode(err.Error()) != "SERE0008" {
		t.Errorf("euro sign in ISO-8859-1: %v", err)
	}
}

func TestSourceURIOf(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX paths")
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"":                      "",
		" ":                     "",
		"https://example.org/a": "https://example.org/a",
		"view-source+x.1:a":     "view-source+x.1:a",
		"/a/b.xml":              "file:///a/b.xml",
		"a_b:c":                 "file://" + wd + "/a_b:c", // "_" is no scheme character (RFC 3986 §3.1)
		"1ab:x":                 "file://" + wd + "/1ab:x",
	} {
		if got := sourceURIOf(in); got != want {
			t.Errorf("sourceURIOf(%q) = %q, want %q", in, got, want)
		}
	}
}

// The files a standalone expression can reach: relative to BaseDir, by file:
// URI, by absolute path, and none that is missing, malformed or outside.
func TestXPathResources(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	for name, text := range map[string]string{
		"a.xml": "<a>1</a>", "b.xml": "<a>2</a>", "c.txt": "text", "bad.xml": "<a>", "sub/d.xml": "<a>4</a>",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "x.xml"), 0o700); err != nil { // a directory with a file's name
		t.Fatal(err)
	}
	secret := filepath.Join(outside, "s.xml")
	if err := os.WriteFile(secret, []byte("<a>9</a>"), 0o600); err != nil {
		t.Fatal(err)
	}
	uri := strings.TrimSuffix(baseDirURI(dir), "/")
	for _, c := range []struct{ expr, want, code string }{
		{expr: "string(doc('a.xml'))", want: "1"},
		{expr: "string(doc('" + uri + "/a.xml'))", want: "1"},
		{expr: "unparsed-text('c.txt')", want: "text"},
		{expr: "doc('a.xml') is doc('./a.xml#x')", want: "true"},
		{expr: "doc('sub/d.xml') is collection('sub')", want: "true"},
		{expr: "unparsed-text-available('none.txt')", want: "false"},
		{expr: "doc-available('none.xml')", want: "false"},
		{expr: "doc-available('bad.xml')", want: "false"},
		{expr: "doc('none.xml')", code: "FODC0002"},
		{expr: "unparsed-text('none.txt')", code: "FOUT1170"},
		{expr: "string-join(collection('?select=*.xml;on-error=ignore'), ',')", want: "1,2"},
		{expr: "collection('?select=*.xml')", code: "FODC0002"},
		{expr: "count(uri-collection('?select=*.xml;recurse=yes'))", want: "4"},
		{expr: "string-join(collection('" + uri + "/sub?recurse=no;select=d.*'), ',')", want: "4"},
		{expr: "count(collection('?select=none'))", want: "0"},
		{expr: "string(collection('sub'))", want: "4"},
		{expr: "collection('?recurse=yes')", code: "FODC0002"},
		{expr: "collection('nowhere?select=*')", code: "FODC0002"},
		{expr: "collection('file://" + filepath.ToSlash(outside) + "?select=*')", code: "FODC0002"},
		{expr: "doc-available('file://" + filepath.ToSlash(secret) + "')", want: "false"},
		{expr: "doc-available('http://localhost/a.xml')", want: "false"},
		{expr: "unparsed-text-available('http://localhost/a.txt')", want: "false"},
	} {
		checkXPath(t, XPathRequest{Expression: c.expr, BaseDir: dir}, c.want, c.code)
	}
	// Allowed to use the network but given no directory: nothing on disk.
	online := XPathRequest{Security: Security{AllowNetwork: true, AllowedHosts: []string{"nowhere.invalid"}, AllowAllFiles: true}}
	for _, expr := range []string{
		"doc-available('file://" + filepath.ToSlash(secret) + "')",
		"unparsed-text-available('file://" + filepath.ToSlash(secret) + "')",
		"doc-available('http://localhost/a.xml')",
	} {
		online.Expression = expr
		checkXPath(t, online, "false", "")
	}
	online.Expression = "collection('file://" + filepath.ToSlash(outside) + "?select=*')"
	checkXPath(t, online, "", "FODC0002")

	r := newStandaloneResolver(dir)
	if got := r.path(" a.xml#frag "); got != filepath.Join(r.baseDir, "a.xml") {
		t.Errorf("path with a fragment: %q", got)
	}
}

func checkXPath(t *testing.T, req XPathRequest, want, code string) {
	t.Helper()
	res := EvalXPath(req)
	if code == "" {
		if res.HasErrors() || res.Value != want {
			t.Errorf("%s = %q %+v, want %q", req.Expression, res.Value, res.Diagnostics, want)
		}
	} else if !res.HasErrors() || res.Diagnostics[0].Code != code {
		t.Errorf("%s = %q %+v, want %s", req.Expression, res.Value, res.Diagnostics, code)
	}
}

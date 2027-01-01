package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/fileuri"
)

func TestCLI(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	style := write("s.xsl", `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
  <xsl:param name="who" select="'world'"/>
  <xsl:output method="text"/>
  <xsl:template match="/">hello <xsl:value-of select="$who"/> (<xsl:value-of select="count(//i)"/>)<xsl:result-document href="sub/side.txt">side</xsl:result-document></xsl:template>
  <xsl:template name="xsl:initial-template">no source</xsl:template>
</xsl:stylesheet>`)
	src := write("in.xml", `<r><i/><i/></r>`)
	bad := write("bad.xsl", `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
  <xsl:template match="/"><xsl:value-of select="1 +"/></xsl:template>
</xsl:stylesheet>`)
	schema := write("s.xsd", `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="n" type="xs:int"/></xs:schema>`)
	misplaced := write("misplaced.xsd", `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">
<xs:element name="n" type="t"/>
<xs:complexType name="t">
  <xs:simpleContent><xs:extension base="xs:integer"/></xs:simpleContent>
  <xs:assert test=". ge 2"/>
</xs:complexType>
</xs:schema>`)
	small := write("small.xml", `<n>1</n>`)
	good := write("good.xml", `<n>5</n>`)
	invalid := write("invalid.xml", `<n>five</n>`)
	hinted := write("hinted.xml", `<n xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:noNamespaceSchemaLocation="s.xsd">x</n>`)
	embedded := write("emb.xml", `<?xml-stylesheet type="text/xsl" href="#s"?>
<!DOCTYPE d [<!ATTLIST xsl:stylesheet id ID #REQUIRED>]>
<d xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:stylesheet id="s" version="3.0"><xsl:output method="text"/>
<xsl:template match="/">embedded</xsl:template></xsl:stylesheet></d>`)
	out := filepath.Join(dir, "out")
	nsDoc := write("ns.xml", `<r xmlns="urn:q"/>`)
	empty := write("empty.xml", " \n")
	keep := write("keep.xml", "what it was")
	slow := write("slow.xsl", `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
  <xsl:template name="xsl:initial-template"><xsl:iterate select="1 to 9000000"><xsl:value-of select="."/></xsl:iterate></xsl:template>
</xsl:stylesheet>`)

	for _, c := range []struct {
		name   string
		args   []string
		code   int
		stdout string // substring
		stderr string // substring
	}{
		{"transform", []string{"transform", "-s", style, "-p", "who=you", "-d", out, src}, 0, "hello you (2)", ""},
		{"stdin", []string{"transform", "-s", style, "-"}, 0, "hello world (1)", "not written"},
		{"no source", []string{"transform", "-s", style}, 0, "no source", ""},
		{"compile error", []string{"transform", "-s", bad, src}, 1, "", "bad.xsl:2:"},
		{"embedded", []string{"transform", embedded}, 0, "embedded", ""},
		{"valid", []string{"validate", "-x", schema, good}, 0, "valid", ""},
		{"invalid", []string{"validate", "-x", schema, invalid}, 1, "invalid", "error"},
		{"hints", []string{"validate", hinted}, 1, "invalid", ""},
		{"schema error position", []string{"validate", "-xsd", "1.1", "-x", misplaced, small}, 1, "not validated", ".xsd:5:3: error: [s4s-elt-invalid-content.1] xs:assert is not allowed in an xs:complexType with xs:simpleContent"},
		{"schema error code", []string{"validate", "-xsd", "1.1", "-x", misplaced, small}, 1, "not validated", "[s4s-elt-invalid-content.1]"},
		{"xpath", []string{"xpath", "count(//i), 'x'", src}, 0, "2\nx\n", ""},
		{"xpath stdin", []string{"xpath", "count(//i)", "-"}, 0, "1\n", ""},
		{"long flags", []string{"transform", "--stylesheet", style, "--param", "who=all", "--output-dir", out, src}, 0, "hello all (2)", ""},
		{"empty source", []string{"transform", "-s", style, empty}, 1, "", "empty.xml: error: the source is empty"},
		{"empty xpath source", []string{"xpath", "1", empty}, 1, "", "empty.xml: error: the source is empty"},
		{"xpath without source", []string{"xpath", "/a"}, 1, "", "XPDY0002"},
		{"failed run keeps the file", []string{"transform", "-s", style, "-o", keep, "--param-expr", "who=(", src}, 1, "", "error"},
		{"what the file holds", []string{"xpath", "unparsed-text('keep.xml')", src}, 0, "what it was\n", ""},
		{"timeout", []string{"transform", "-s", slow, "--timeout", "1ns"}, 1, "", "stopped"},
		{"max output", []string{"transform", "-s", style, "--max-output", "3", src}, 1, "", "XPDY0130"},
		{"xpath typed", []string{"xpath", "-t", "1 + 1"}, 0, "xs:integer\t2", ""},
		{"xpath ns", []string{"xpath", "--ns", "q=urn:q", "--var", "s=x", "--var-expr", "n=2", "concat($s, $n, count(/q:r))", nsDoc}, 0, "x21\n", ""},
		{"param-expr", []string{"transform", "-s", style, "--param-expr", "who=1+1", src}, 0, "hello 2 (2)", ""},
		{"xpath error", []string{"xpath", "1 +"}, 1, "", "XPST0003"},
		{"usage", []string{"frobnicate"}, 2, "", "unknown command"},
	} {
		var so, se bytes.Buffer
		code := run(c.args, strings.NewReader(`<r><i/></r>`), &so, &se)
		if code != c.code || !strings.Contains(so.String(), c.stdout) || !strings.Contains(se.String(), c.stderr) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", c.name, code, so.String(), se.String())
		}
	}
	if b, err := os.ReadFile(filepath.Join(out, "sub", "side.txt")); err != nil || string(b) != "side" {
		t.Errorf("secondary output: %q %v", b, err)
	}
}

// The results are written in the encoding their xsl:output names, which is what
// the XML declaration says.
func TestCLIOutputEncoding(t *testing.T) {
	dir := t.TempDir()
	style := filepath.Join(dir, "s.xsl")
	if err := os.WriteFile(style, []byte(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
  <xsl:output encoding="ISO-8859-1"/>
  <xsl:template match="/"><a>é€</a><xsl:result-document href="b.xml" encoding="UTF-16LE" omit-xml-declaration="yes"><b/></xsl:result-document></xsl:template>
</xsl:stylesheet>`), 0o644); err != nil {
		t.Fatal(err)
	}
	var so, se bytes.Buffer
	if code := run([]string{"transform", "-s", style, "-d", dir, "-"}, strings.NewReader("<r/>"), &so, &se); code != 0 {
		t.Fatalf("exit %d: %s", code, se.String())
	}
	if want := "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><a>\xe9&#8364;</a>"; so.String() != want {
		t.Errorf("principal result %q, want %q", so.String(), want)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "b.xml")); err != nil || string(b) != "<\x00b\x00/\x00>\x00" {
		t.Errorf("secondary result %q %v", b, err)
	}
}

// With the stylesheet and the source in different directories, the source
// document's URI is the source file, and relative references taken from it
// resolve beside it.
func TestCLISourceURI(t *testing.T) {
	root := t.TempDir()
	styleDir, srcDir := filepath.Join(root, "sub"), filepath.Join(root, "data")
	for _, d := range []string{styleDir, srcDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, text string) {
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	style := filepath.Join(styleDir, "t.xsl")
	write(style, `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
  <xsl:output method="text"/>
  <xsl:template match="/">du=<xsl:value-of select="document-uri(/)"/>|bu=<xsl:value-of select="base-uri(/)"/>|doc=<xsl:value-of select="document(/r/@href, /)/o"/>|rel=<xsl:value-of select="doc(resolve-uri('other.xml', base-uri(/)))/o"/></xsl:template>
</xsl:stylesheet>`)
	src := filepath.Join(srcDir, "in.xml")
	write(src, `<r href="other.xml"/>`)
	write(filepath.Join(srcDir, "other.xml"), `<o>other</o>`)

	var so, se bytes.Buffer
	if code := run([]string{"transform", "-s", style, src}, strings.NewReader(""), &so, &se); code != 0 {
		t.Fatalf("exit %d: %s", code, se.String())
	}
	want := fileuri.FromPath(src)
	if got := so.String(); got != "du="+want+"|bu="+want+"|doc=other|rel=other" {
		t.Errorf("got %q, want document-uri and base-uri %q", got, want)
	}

	// stdin has no location: no document URI, and the base URI is the
	// stylesheet's directory, as before.
	so.Reset()
	se.Reset()
	plain := filepath.Join(styleDir, "p.xsl")
	write(plain, `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
  <xsl:output method="text"/>
  <xsl:template match="/">du=<xsl:value-of select="document-uri(/)"/>|bu=<xsl:value-of select="base-uri(/)"/></xsl:template>
</xsl:stylesheet>`)
	if code := run([]string{"transform", "-s", plain, "-"}, strings.NewReader(`<r/>`), &so, &se); code != 0 {
		t.Fatalf("stdin exit %d: %s", code, se.String())
	}
	if got := so.String(); !strings.HasPrefix(got, "du=|bu="+fileuri.FromPath(styleDir)) {
		t.Errorf("stdin: got %q, want no document-uri and the stylesheet directory as base-uri", got)
	}
}

// --package names a file that xsl:use-package finds; what lies beside it may be
// read too, as beside every file on the command line.
func TestCLIPackage(t *testing.T) {
	dir, lib := t.TempDir(), t.TempDir()
	write := func(d, name, text string) string {
		p := filepath.Join(d, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write(lib, "part.xsl", `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:variable name="v" visibility="public" select="'from the package'"/></xsl:stylesheet>`)
	pkg := write(lib, "lib.xsl", `<xsl:package name="urn:lib" version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:include href="part.xsl"/></xsl:package>`)
	style := write(dir, "s.xsl", `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output method="text"/><xsl:use-package name="urn:lib"/><xsl:template name="xsl:initial-template"><xsl:value-of select="$v"/></xsl:template></xsl:stylesheet>`)
	var so, se bytes.Buffer
	if code := run([]string{"transform", "-s", style, "--package", pkg}, strings.NewReader(""), &so, &se); code != 0 || so.String() != "from the package" {
		t.Errorf("exit %d, %q, %s", code, so.String(), se.String())
	}
	se.Reset()
	if code := run([]string{"transform", "-s", style}, strings.NewReader(""), &so, &se); code != 1 || !strings.Contains(se.String(), "XTSE3000") {
		t.Errorf("without the package: exit %d, %s", code, se.String())
	}
}

// --catalog says where the file for a URI is.
func TestCLICatalog(t *testing.T) {
	dir, lib := t.TempDir(), t.TempDir()
	write := func(d, name, text string) string {
		p := filepath.Join(d, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cat := write(lib, "catalog.xml", `<catalog xmlns="urn:oasis:names:tc:entity:xmlns:xml:catalog"><rewriteURI uriStartString="http://e.org/" rewritePrefix="./"/></catalog>`)
	write(lib, "a.xsl", `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output method="text"/><xsl:template match="/">found</xsl:template></xsl:stylesheet>`)
	style := write(dir, "s.xsl", `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:import href="http://e.org/a.xsl"/></xsl:stylesheet>`)
	src := write(dir, "a.xml", "<a/>")
	var so, se bytes.Buffer
	if code := run([]string{"transform", "-s", style, "--catalog", cat, src}, strings.NewReader(""), &so, &se); code != 0 || so.String() != "found" {
		t.Errorf("exit %d, %q, %s", code, so.String(), se.String())
	}
	se.Reset()
	if code := run([]string{"transform", "-s", style, src}, strings.NewReader(""), &so, &se); code != 1 || !strings.Contains(se.String(), "XML catalog") {
		t.Errorf("without the catalog: exit %d, %s", code, se.String())
	}
}

// A source document that is not well-formed is named with the place in it, not the
// stylesheet; one that doc() reads, in the message.
func TestCLISourceErrors(t *testing.T) {
	dir := t.TempDir()
	style, src := filepath.Join(dir, "t.xsl"), filepath.Join(dir, "in.xml")
	const bad = "<a>\n  <b x=1/>\n</a>"
	for p, text := range map[string]string{
		style: `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:template match="/" name="xsl:initial-template"><x><xsl:value-of select="doc('in.xml')"/></x></xsl:template></xsl:stylesheet>`,
		src:   bad,
	} {
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"-s", style, src}, src + ":2:9: error: source: "},
		{[]string{"-s", style, "-"}, "-:2:9: error: source: "},
		{[]string{src}, src + ":2:9: error: err:XTSE0010: "},
		{[]string{"-s", src}, src + ":2:9: error: "},
		{[]string{"-s", style}, "in.xml\": line 2, column 9: "},
	} {
		var so, se bytes.Buffer
		if code := run(append([]string{"transform"}, c.args...), strings.NewReader(bad), &so, &se); code != 1 || !strings.Contains(se.String(), c.want) {
			t.Errorf("%v: exit %d, %q, want %q", c.args, code, se.String(), c.want)
		}
	}
}

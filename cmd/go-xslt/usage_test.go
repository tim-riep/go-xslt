package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

// failingReader is a standard input that breaks.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("broken pipe") }

// Exit status 2 is a wrong command line, 1 a failed run; both say why on
// standard error and write nothing to standard output.
func TestCLIErrors(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	const xsl = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">`
	style := write("s.xsl", xsl+`<xsl:param name="href" select="'x.txt'"/>
<xsl:output method="text"/><xsl:template match="/"><xsl:message>note</xsl:message>text<xsl:result-document href="{$href}">side</xsl:result-document></xsl:template></xsl:stylesheet>`)
	latin := write("latin.xsl", xsl+`<xsl:template match="/"><xsl:result-document href="l.txt" method="text" encoding="ISO-8859-1">é</xsl:result-document></xsl:template></xsl:stylesheet>`)
	schema := write("s.xsd", `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="n" type="xs:int"/></xs:schema>`)
	src := write("in.xml", `<n>1</n>`)
	missing := filepath.Join(dir, "missing.xml")
	taken := write("taken", "a file, not a directory")

	for _, c := range []struct {
		name   string
		args   []string
		code   int
		stderr string
	}{
		{"no command", nil, 2, "Usage"},
		{"transform: unknown flag", []string{"transform", "-frob"}, 2, "Usage: go-xslt transform"},
		{"transform: two sources", []string{"transform", "-s", style, src, src}, 2, "Usage: go-xslt transform"},
		{"transform: parameter without value", []string{"transform", "-s", style, "-p", "who", src}, 2, `-p "who": want name=value`},
		{"transform: parameter without name", []string{"transform", "-s", style, "-p", "=v", src}, 2, `-p "=v": want name=value`},
		{"transform: expression without value", []string{"transform", "-s", style, "-param-expr", "n", src}, 2, `--param-expr "n": want name=expr`},
		{"transform: no such source", []string{"transform", "-s", style, missing}, 1, "missing.xml: no such file"},
		{"transform: no such stylesheet", []string{"transform", "-s", missing, src}, 1, "missing.xml"},
		{"transform: nothing to run", []string{"transform"}, 2, "no stylesheet (-s)"},
		{"transform: output in a missing directory", []string{"transform", "-s", style, "-o", filepath.Join(dir, "no", "out"), src}, 1, "out"},
		{"transform: a message", []string{"transform", "-s", style, "-d", dir, src}, 0, "note"},
		{"transform: href climbs out", []string{"transform", "-s", style, "-d", dir, "-p", "href=../x.txt", src}, 1, "only paths inside"},
		{"transform: absolute href", []string{"transform", "-s", style, "-d", dir, "-p", "href=file:///etc/x.txt", src}, 1, "only paths inside"},
		{"transform: output directory is a file", []string{"transform", "-s", style, "-d", taken, src}, 1, "taken"},
		{"transform: result is a directory", []string{"transform", "-s", style, "-d", filepath.Dir(dir), "-p", "href=" + filepath.Base(dir), src}, 1, filepath.Base(dir)},
		{"validate: unknown flag", []string{"validate", "-frob"}, 2, "Usage: go-xslt validate"},
		{"validate: no instance", []string{"validate", "-x", schema}, 2, "Usage: go-xslt validate"},
		{"validate: unknown version", []string{"validate", "-xsd", "1.2", "-x", schema, src}, 2, "Usage: go-xslt validate"},
		{"validate: no such instance", []string{"validate", "-x", schema, missing}, 1, "no such file"},
		{"validate: no such schema", []string{"validate", "-x", missing, src}, 1, "missing.xml"},
		{"xpath: unknown flag", []string{"xpath", "-frob"}, 2, "Usage: go-xslt xpath"},
		{"xpath: no expression", []string{"xpath"}, 2, "Usage: go-xslt xpath"},
		{"xpath: no such source", []string{"xpath", "1", missing}, 1, "no such file"},
		{"xpath: standard input breaks", []string{"xpath", "1", "-"}, 1, "broken pipe"},
		{"xpath: prefix without uri", []string{"xpath", "--ns", "q", "1"}, 2, `--ns "q": want name=value`},
		{"xpath: variable without name", []string{"xpath", "--var", "=1", "1"}, 2, `--var "=1": want name=value`},
	} {
		var so, se bytes.Buffer
		code := run(c.args, failingReader{}, &so, &se)
		if code != c.code || !strings.Contains(se.String(), c.stderr) {
			t.Errorf("%s: exit %d, stderr %q; want %d and %q", c.name, code, se.String(), c.code, c.stderr)
		}
		if code == 2 && so.Len() > 0 {
			t.Errorf("%s: a wrong command line wrote %q", c.name, so.String())
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "x.txt")); err == nil {
		t.Error("a result was written outside the output directory")
	}

	// A character the encoding of a secondary result lacks is an error, not a
	// wrong octet.
	if err := writeSecondary(dir, []engine.SecondaryOutput{{Href: "e.txt", Content: "€", Encoding: "ISO-8859-1"}}); err == nil || !strings.Contains(err.Error(), "SERE0008") {
		t.Errorf("euro sign in ISO-8859-1: %v", err)
	}
	var so, se bytes.Buffer
	if code := run([]string{"transform", "-s", latin, "-d", dir, src}, failingReader{}, &so, &se); code != 0 {
		t.Errorf("latin: exit %d %s", code, se.String())
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "l.txt")); string(b) != "\xe9" {
		t.Errorf("latin: %q", b)
	}
}

func TestCLIOutputFile(t *testing.T) {
	dir := t.TempDir()
	style := filepath.Join(dir, "s.xsl")
	if err := os.WriteFile(style, []byte(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output method="text"/><xsl:template match="/">text</xsl:template></xsl:stylesheet>`), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.txt")
	var so, se bytes.Buffer
	if code := run([]string{"transform", "-s", style, "-o", out, "-"}, strings.NewReader("<r/>"), &so, &se); code != 0 || so.Len() != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, so.String(), se.String())
	}
	if b, err := os.ReadFile(out); err != nil || string(b) != "text" {
		t.Errorf("output file: %q %v", b, err)
	}
}

func TestCLIHelpAndVersion(t *testing.T) {
	for args, want := range map[string]string{"version": "go-xslt ", "--version": "go-xslt ", "help": usage, "-h": usage} {
		var so, se bytes.Buffer
		if code := run([]string{args}, nil, &so, &se); code != 0 || !strings.HasPrefix(so.String(), want) || se.Len() > 0 {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", args, code, so.String(), se.String())
		}
	}
}

// An href may be a file: URI, as long as it leads into the directory.
func TestInside(t *testing.T) {
	dir := t.TempDir()
	base := "file://" + filepath.ToSlash(dir)
	for href, want := range map[string]string{
		"a/b.xml":                  "a/b.xml",
		"../b.xml":                 "",
		"":                         "",
		base + "/b.xml":            "b.xml",
		"file:" + dir + "/c/b.xml": "c/b.xml",
		base + "/a%20b.xml":        "a b.xml",
		base + "/../b.xml":         "",
		base + "/%2E%2E/b.xml":     "",
		base + "x/b.xml":           "",
		base:                       "",
		"file:///etc/x.txt":        "",
		"file://host/etc/x.txt":    "",
		"file:b.xml":               "",
		"/etc/x.txt":               "",
	} {
		if got, ok := inside(dir, href); ok != (want != "") || ok && filepath.ToSlash(got) != want {
			t.Errorf("inside(%q) = %q %v, want %q", href, got, ok, want)
		}
	}
}

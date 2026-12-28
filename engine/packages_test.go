package engine_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

// The library packages of a request are what xsl:use-package can find (XSLT 3.0
// §3.5.2), wherever they are; the files they read themselves are not.
func TestRequestPackages(t *testing.T) {
	lib, base := t.TempDir(), t.TempDir()
	write := func(name, text string) string {
		t.Helper()
		p := filepath.Join(lib, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	pkg := func(version, body string) string {
		return `<xsl:package name="urn:lib" package-version="` + version + `" version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:l="urn:lib">` + body + `</xsl:package>`
	}
	fn := func(v string) string {
		return `<xsl:function name="l:v" visibility="public"><xsl:sequence select="'` + v + `'"/></xsl:function>`
	}
	one, two := write("one.xsl", pkg("1.0", fn("one"))), write("two.xsl", pkg("2.0", fn("two")))
	write("part.xsl", `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:l="urn:lib"><xsl:function name="l:v" visibility="public"><xsl:sequence select="'part'"/></xsl:function></xsl:stylesheet>`)
	parts := write("parts.xsl", pkg("1.0", `<xsl:import href="part.xsl"/>`))
	broken := write("broken.xsl", `<xsl:package`)

	sheet := func(version string) string {
		return `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:l="urn:lib"><xsl:output method="text"/><xsl:use-package name="urn:lib" package-version="` + version + `"/><xsl:template match="/"><xsl:value-of select="l:v()"/></xsl:template></xsl:stylesheet>`
	}
	byName := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output method="text"/><xsl:template match="/"><xsl:value-of select="transform(map{'package-name':'urn:lib','package-version':'1.0','initial-function':QName('urn:lib','v'),'function-params':[],'delivery-format':'raw'})?output"/></xsl:template></xsl:stylesheet>`
	for _, c := range []struct {
		name, sheet string
		pkgs        []engine.Package
		sec         engine.Security
		want, err   string
	}{
		{name: "the highest version", sheet: sheet("*"), pkgs: []engine.Package{{Path: two}, {Path: one}}, want: "two"},
		{name: "the version asked for", sheet: sheet("1.0"), pkgs: []engine.Package{{Path: two}, {Path: one}}, want: "one"},
		{name: "a version the host gives", sheet: sheet("7"), pkgs: []engine.Package{{Path: two}, {Path: one, Version: "7"}}, want: "one"},
		{name: "a package by its name", sheet: byName, pkgs: []engine.Package{{Path: one}}, want: "one"},
		{name: "no such version", sheet: sheet("3"), pkgs: []engine.Package{{Path: two}, {Path: one}}, err: "XTSE3000"},
		{name: "none", sheet: sheet("*"), err: "XTSE3000"},
		{name: "a file that is not there", sheet: sheet("*"), pkgs: []engine.Package{{Path: filepath.Join(lib, "none.xsl")}}, err: "none.xsl"},
		{name: "a file that is no package", sheet: sheet("*"), pkgs: []engine.Package{{Path: broken}}, err: "broken.xsl"},
		{name: "a module the package imports", sheet: sheet("*"), pkgs: []engine.Package{{Path: parts}}, err: "part.xsl"},
		{name: "with its directory allowed", sheet: sheet("*"), pkgs: []engine.Package{{Path: parts}}, sec: engine.Security{AllowedDirs: []string{lib}}, want: "part"},
	} {
		req := engine.Request{Stylesheet: c.sheet, Source: "<d/>", BaseDir: base, Packages: c.pkgs, Security: c.sec}
		check := func(how, out string, diags []engine.Diagnostic) {
			t.Helper()
			switch {
			case c.err != "":
				if len(diags) == 0 || !strings.Contains(diags[0].Code+" "+diags[0].Message, c.err) {
					t.Errorf("%s, %s: got %q, %v, want an error with %s", c.name, how, out, diags, c.err)
				}
			case len(diags) > 0 || out != c.want:
				t.Errorf("%s, %s: got %q, %v, want %q", c.name, how, out, diags, c.want)
			}
		}
		res := engine.Transform(req)
		check("Transform", res.Output, res.Diagnostics)
		var b bytes.Buffer
		res = engine.TransformTo(&b, req)
		check("TransformTo", b.String(), res.Diagnostics)
		ss, diags := engine.Compile(req)
		if ss == nil {
			check("Compile", "", diags)
			continue
		}
		res = ss.Transform(engine.TransformRequest{Source: "<d/>"})
		check("Compile", res.Output, res.Diagnostics)
	}
}

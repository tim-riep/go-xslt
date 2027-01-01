package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

// TestFileReferences: a reference to another file is a URI reference (XSLT 3.0
// §3.11 and §3.15, XSD Part 1 §4.3.2, XML 1.0 §4.2.2): a file URI in any of its
// forms, an absolute path, a relative one, with escapes.
func TestFileReferences(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	const xsl = `xmlns:xsl="http://www.w3.org/1999/XSL/Transform" version="3.0"`
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(sub, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("m n.xsl", `<xsl:stylesheet `+xsl+`><xsl:variable name="s" static="yes" select="'found'"/><xsl:template match="/">found</xsl:template></xsl:stylesheet>`)
	write("m n.xml", `<a>found</a>`)
	write("m n.xsd", `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="b" type="xs:integer"/></xs:schema>`)
	write("m n.ent", `found`)
	slash := filepath.ToSlash(sub)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	guard := engine.Security{}
	refs := []string{"sub/m%20n", "sub/m n", " sub/m%20n", "sub/../sub/m%20n",
		"file://" + slash + "/m%20n", "file:" + slash + "/m%20n", "file://localhost" + slash + "/m%20n", "FILE:" + slash + "/m%20n"}
	if filepath.IsAbs(slash) {
		refs = append(refs, slash+"/m n")
	}
	for _, ref := range refs {
		for _, decl := range []string{"import", "include"} {
			res := engine.Transform(engine.Request{BaseDir: dir, Security: guard, Source: "<a/>",
				Stylesheet: `<xsl:stylesheet ` + xsl + `><xsl:` + decl + ` href="` + ref + `.xsl"/><xsl:output method="text"/><xsl:template match="b" use-when="$s = 'found'"/></xsl:stylesheet>`})
			if res.Output != "found" {
				t.Errorf("xsl:%s of %q: %q %v", decl, ref, res.Output, res.Diagnostics)
			}
		}
		res := engine.Transform(engine.Request{BaseDir: dir, Security: guard, Source: "<a/>",
			Stylesheet: `<xsl:stylesheet ` + xsl + `><xsl:output method="text"/><xsl:template match="/"><xsl:value-of select="doc(normalize-space('` + ref + `.xml'))"/></xsl:template></xsl:stylesheet>`})
		if res.Output != "found" {
			t.Errorf("doc of %q: %q %v", ref, res.Output, res.Diagnostics)
		}
		for _, inst := range []struct {
			text  string
			valid bool
		}{{"<b>1</b>", true}, {"<b>x</b>", false}} {
			v := engine.Validate(engine.ValidateRequest{BaseDir: dir, Security: guard, Instance: inst.text,
				Schemas: []string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="` + ref + `.xsd"/></xs:schema>`}})
			if v.Valid != inst.valid {
				t.Errorf("xs:include of %q, %s: %v %v", ref, inst.text, v.Valid, v.Diagnostics)
			}
		}
		if strings.HasPrefix(ref, " ") {
			continue // a system identifier is not normalized
		}
		res = engine.Transform(engine.Request{BaseDir: dir, Security: guard, Source: `<!DOCTYPE a [<!ENTITY e SYSTEM "` + ref + `.ent">]><a>&e;</a>`,
			Stylesheet: `<xsl:stylesheet ` + xsl + `><xsl:output method="text"/></xsl:stylesheet>`})
		if res.Output != "found" {
			t.Errorf("entity of %q: %q %v", ref, res.Output, res.Diagnostics)
		}
	}
	// xml:base of the stylesheet and of the declaration, and none that is no file.
	for _, c := range [][2]string{{`xml:base="sub/"`, ""}, {"", `xml:base="sub/"`}, {`xml:base="file:` + slash + `/x.xsl"`, ""}, {`xml:base="http://example.org/x/"`, `xml:base="sub/"`}} {
		res := engine.Transform(engine.Request{BaseDir: dir, Security: guard, Source: "<a/>",
			Stylesheet: `<xsl:stylesheet ` + xsl + ` ` + c[0] + `><xsl:import ` + c[1] + ` href="m%20n.xsl"/><xsl:output method="text"/><xsl:template match="b" use-when="$s = 'found'"/></xsl:stylesheet>`})
		if res.Output != "found" {
			t.Errorf("%v: %q %v", c, res.Output, res.Diagnostics)
		}
	}
	// The guard decides about a file URI as about a path.
	res := engine.Transform(engine.Request{BaseDir: sub, Source: "<a/>",
		Stylesheet: `<xsl:stylesheet ` + xsl + `><xsl:import href="file:///etc/passwd"/></xsl:stylesheet>`})
	if len(res.Diagnostics) == 0 || !strings.Contains(strings.ToLower(res.Diagnostics[0].Message), "not allowed") && !strings.Contains(res.Diagnostics[0].Message, "outside") {
		t.Errorf("a file outside: %v", res.Diagnostics)
	}
}

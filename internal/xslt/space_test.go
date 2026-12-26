package xslt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStripSpacePerPackage: xsl:strip-space concerns the documents the
// package reads itself (XSLT 3.0 §4.4), and the principal source is read by
// the principal package.
func TestStripSpacePerPackage(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "d.xml")
	if err := os.WriteFile(file, []byte("<d> <e/> </d>"), 0o600); err != nil {
		t.Fatal(err)
	}
	const strip = `<xsl:strip-space elements="*"/>`
	lib := func(decl string) string {
		return pkAPkg("urn:pkA:sp", "", decl+`
<xsl:function name="l:count" visibility="public"><xsl:param name="u"/><xsl:sequence select="count(doc($u)/d/node())"/></xsl:function>
<xsl:function name="l:doc" visibility="public"><xsl:param name="u"/><xsl:sequence select="doc($u)"/></xsl:function>`)
	}
	const body = `<xsl:template match="/"><xsl:variable name="u" select="'FILE'"/>
<xsl:value-of select="count(d/node()), count(doc($u)/d/node()), l:count($u), doc($u) is doc($u), l:doc($u) is l:doc($u)"/></xsl:template>`
	for _, c := range []struct{ name, main, lib, want string }{
		{"neither", "", "", "3 3 3 true true"},
		{"the used package", "", strip, "3 3 1 true true"},
		{"the principal one", strip, "", "1 1 3 true true"},
		{"both", strip, strip, "1 1 1 true true"},
	} {
		main := pkAMain(`<xsl:use-package name="urn:pkA:sp"/>` + c.main + strings.ReplaceAll(body, "FILE", file))
		ss, err := pkACompile(t, main, []string{lib(c.lib)})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		out, _, err := ss.Transform("<d> <e/> </d>", nil)
		if err != nil || !strings.Contains(out, c.want) {
			t.Errorf("%s: want %q, got %q, %v", c.name, c.want, out, err)
		}
	}
}

// TestPrivateAttributeSetsPerPackage: private attribute sets of one name in
// two packages are two components (§3.5.2).
func TestPrivateAttributeSetsPerPackage(t *testing.T) {
	lib := pkAPkg("urn:pkA:as", "", `<xsl:attribute-set name="s"><xsl:attribute name="a">lib</xsl:attribute></xsl:attribute-set>
<xsl:template name="l:t" visibility="public"><x xsl:use-attribute-sets="s"/></xsl:template>`)
	main := pkAMain(`<xsl:use-package name="urn:pkA:as"/>
<xsl:attribute-set name="s"><xsl:attribute name="a">main</xsl:attribute></xsl:attribute-set>
<xsl:template match="/"><xsl:variable name="r"><x xsl:use-attribute-sets="s"/><xsl:call-template name="l:t"/></xsl:variable><xsl:value-of select="$r/x/@a"/></xsl:template>`)
	ss, err := pkACompile(t, main, []string{lib})
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := ss.Transform("<d/>", nil)
	if err != nil || out != "main lib" {
		t.Errorf("got %q, %v", out, err)
	}
}

// TestContentTypeMetaForChosenMethod: the html and xhtml methods add the
// content-type meta whether they were asked for or chosen because the result
// is an html element (Serialization 3.1 §6.1 and §7.4.13, XSLT 3.0 §26).
func TestContentTypeMetaForChosenMethod(t *testing.T) {
	for _, c := range []struct{ name, decl, ns string }{
		{"html chosen", "", ""},
		{"html asked for", `<xsl:output method="html"/>`, ""},
		{"xhtml chosen", "", ` xmlns="http://www.w3.org/1999/xhtml"`},
		{"xhtml asked for", `<xsl:output method="xhtml"/>`, ` xmlns="http://www.w3.org/1999/xhtml"`},
	} {
		for _, off := range []bool{false, true} {
			decl := c.decl
			if off {
				decl += `<xsl:output include-content-type="no"/>`
			}
			out, err := mtERun(t, `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">`+decl+
				`<xsl:template match="/"><html`+c.ns+`><head><title>t</title></head><body/></html></xsl:template></xsl:stylesheet>`, "<d/>")
			if err != nil || strings.Contains(out, "http-equiv") == off {
				t.Errorf("%s, off=%v: got %q, %v", c.name, off, out, err)
			}
		}
	}
}

// TestForkReturningStreamedNodes: two branches that return streamed nodes
// cannot be put in order (§19.8.4.20); a template that takes no context item
// does not read the stream (§19.8.4.9); an array may not hold streamed nodes.
func TestForkReturningStreamedNodes(t *testing.T) {
	head := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
<xsl:template name="none"><xsl:context-item use="absent"/><x/></xsl:template>
<xsl:template name="xsl:initial-template"><xsl:source-document streamable="yes" href="d.xml"><o>`
	for _, c := range []struct {
		name, body string
		ok         bool
	}{
		{"two returning", `<xsl:fork><xsl:sequence select="d/a"/><xsl:sequence select="d/b"/></xsl:fork>`, false},
		{"two copying", `<xsl:fork><xsl:sequence select="copy-of(d/a)"/><xsl:sequence select="copy-of(d/b)"/></xsl:fork>`, true},
		{"group read twice", `<xsl:fork><xsl:for-each-group select="d/a" group-by="@k"><g n="{count(current-group())}" s="{sum(current-group()/v)}"/></xsl:for-each-group></xsl:fork>`, false},
		{"group read once", `<xsl:fork><xsl:for-each-group select="d/a" group-by="@k"><g s="{sum(current-group()/v)}"/></xsl:for-each-group></xsl:fork>`, true},
		{"call without context", `<xsl:fork><xsl:for-each-group select="d/a" group-by="@k"><xsl:call-template name="none"/></xsl:for-each-group></xsl:fork>`, true},
		{"array of streamed nodes", `<xsl:copy-of select="[//a]?*/v"/>`, false},
	} {
		_, err := CompileWith(head+c.body+`</o></xsl:source-document></xsl:template></xsl:stylesheet>`, "",
			CompileOptions{Features: &Features{StrictStreaming: true}})
		if c.ok && err != nil || !c.ok && (err == nil || !strings.Contains(err.Error(), "XTSE3430")) {
			t.Errorf("%s: got %v", c.name, err)
		}
	}
}

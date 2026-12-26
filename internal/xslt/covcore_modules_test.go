package xslt

import (
	"path/filepath"
	"strings"
	"testing"
)

// xsl:include and xsl:import (§3.10): where a module is looked for and what
// it must be.
func TestCoreModules(t *testing.T) {
	const ns = `xmlns:xsl="http://www.w3.org/1999/XSL/Transform"`
	dir := t.TempDir()
	w := func(name, body string) { specWrite(t, dir, name, body) }
	mod := func(name, body string) {
		w(name, `<xsl:stylesheet version="3.0" `+ns+`>`+body+`</xsl:stylesheet>`)
	}
	mod("a.xsl", `<xsl:template name="a">a</xsl:template>`)
	mod("sub/b.xsl", `<xsl:include href="c.xsl"/>`)
	mod("sub/c.xsl", `<xsl:template name="a">c</xsl:template>`)
	mod("cycle.xsl", `<xsl:include href="cycle.xsl"/>`)
	mod("usewhen.xsl", `<xsl:template name="a" use-when="1 +">a</xsl:template>`)
	mod("bad.xsl", `<xsl:template name="a"><xsl:none/></xsl:template>`)
	mod("importsbad.xsl", `<xsl:import href="none.xsl"/>`)
	w("rootuw.xsl", `<xsl:stylesheet version="3.0" `+ns+` use-when="false()"><xsl:template name="a">x</xsl:template></xsl:stylesheet>`)
	w("rootuwerr.xsl", `<xsl:stylesheet version="3.0" `+ns+` use-when="1 idiv 0"/>`)
	for _, u := range []string{"a", "b"} {
		w("ns"+u+".xsl", `<xsl:stylesheet version="3.0" `+ns+` xmlns:p="urn:`+u+`"><xsl:template name="p:t">`+u+`</xsl:template><xsl:template name="`+u+`"><xsl:call-template name="p:t"/></xsl:template></xsl:stylesheet>`)
	}
	w("notwf.xsl", `<xsl:stylesheet`)
	w("other.xsl", `<x/>`)
	w("key.xsl", `<xsl:key `+ns+` name="k" match="a" use="1"/>`)
	w("simple.xsl", `<s xsl:version="3.0" `+ns+`><xsl:value-of select="name(*)"/></s>`)
	w("embedded.xml", `<!DOCTYPE d [<!ATTLIST xsl:stylesheet id ID #IMPLIED>]><d><xsl:stylesheet id="s1" version="3.0" `+ns+` xml:base="sub/"><xsl:include href="c.xsl"/></xsl:stylesheet>
		<x xml:base="`+filepath.ToSlash(dir)+`/sub/x.xsl"><xsl:stylesheet xml:id="s2" version="3.0" `+ns+` xml:base="y.xsl"><xsl:include href="c.xsl"/></xsl:stylesheet></x>
		<xsl:stylesheet id="s3" version="3.0" `+ns+`><xsl:template name="a" use-when="1 +"/></xsl:stylesheet></d>`)
	w("ent.xml", `<xsl:include `+ns+` href="c.xsl"/>`)
	w("sub/ent.xml", `<xsl:include `+ns+` href="c.xsl"/>`)
	call := `<xsl:template match="/"><xsl:call-template name="a"/></xsl:template>`
	main := func(b string) string {
		return `<xsl:stylesheet version="3.0" ` + ns + `><xsl:output omit-xml-declaration="yes"/>` + b + `</xsl:stylesheet>`
	}
	for _, c := range []specCase{
		{sheet: main(`<xsl:include href="a.xsl"/>` + call), want: "a"},
		{sheet: main(`<xsl:include href="` + filepath.ToSlash(dir) + `/a.xsl"/>` + call), want: "a"},
		{sheet: main(`<xsl:import href="sub/b.xsl"/>` + call), want: "c"},
		{sheet: main(`<xsl:import href="simple.xsl"/>`), src: "<r/>", want: "<s>r</s>"},
		{sheet: main(`<xsl:include href="embedded.xml#s1"/>` + call), want: "c"},
		{sheet: main(`<xsl:include href="embedded.xml#s2"/>` + call), want: "c"},
		{sheet: main(`<xsl:include href="embedded.xml#s3"/>` + call), code: "XPST0003"},
		{sheet: main(`<xsl:include href="embedded.xml#s4"/>` + call), code: "XTSE0165"},
		{sheet: `<!DOCTYPE xsl:stylesheet [<!ENTITY e SYSTEM "sub/ent.xml">]>` + main(`&e;`+call), want: "c"},
		{sheet: main(`<xsl:import href="rootuw.xsl"/><xsl:template match="/"><ok/></xsl:template>`), want: "<ok/>"},
		{sheet: main(`<xsl:import href="rootuw.xsl"/>` + call), code: "XTSE0650"},
		{sheet: main(`<xsl:import href="rootuwerr.xsl"/>` + call), code: "FOAR0001"},
		{sheet: main(`<xsl:import href="usewhen.xsl"/>` + call), code: "XPST0003"},
		{sheet: main(`<xsl:import href="bad.xsl"/>` + call), code: "XTSE0010"},
		{sheet: main(`<xsl:import href="importsbad.xsl"/>` + call), code: "XTSE0165"},
		{sheet: main(`<xsl:include href="cycle.xsl"/>` + call), code: "XTSE0180"},
		{sheet: main(`<xsl:import href="notwf.xsl"/>` + call), code: "XTSE0165"},
		{sheet: main(`<xsl:import href="other.xsl"/>` + call), code: "XTSE0165"},
		{sheet: main(`<xsl:import href="key.xsl"/>` + call), code: "XTSE0165"},
		// Names are compared expanded (§5.1.1), whatever prefix is written.
		{sheet: main(`<xsl:include href="nsa.xsl"/><xsl:include href="nsb.xsl"/><xsl:template match="/"><xsl:call-template name="a"/><xsl:call-template name="b"/><xsl:call-template name="q:t" xmlns:q="urn:a"/></xsl:template>`), want: "aba"},
		{sheet: main(`<xsl:import href="nsa.xsl"/><xsl:import href="nsb.xsl"/><xsl:template match="/"><xsl:call-template name="a"/><xsl:call-template name="b"/></xsl:template>`), want: "ab"},
		{sheet: main(`<xsl:include href="nsa.xsl"/><xsl:template name="q:t" xmlns:q="urn:a"/>`), code: "XTSE0660"},
		{sheet: main(`<xsl:import/>` + call), code: "XTSE0010"},
		{sheet: main(`<xsl:import href="a.xsl" x="1"/>` + call), code: "XTSE0090"},
	} {
		specCheck(t, dir, c)
	}
	// An initial template by its expanded name, and as it is written.
	if ss, err := CompileAt(main(`<xsl:import href="nsa.xsl"/><xsl:import href="nsb.xsl"/>`), filepath.Join(dir, "main.xsl")); err != nil {
		t.Error(err)
	} else {
		for name, want := range map[string]string{"{urn:a}t": "a", "Q{urn:b}t": "b", "p:t": "b", "a": "a", "Q{}b": "b", "t": "", "q:t": ""} {
			res, err := ss.TransformEntry("", Entry{Template: name}, "")
			if want == "" && (err == nil || !strings.Contains(err.Error(), "XTDE0040")) || want != "" && (err != nil || res.Output != want) {
				t.Errorf("initial template %s: want %q, got %+v, %v", name, want, res, err)
			}
		}
	}
	// Without a directory nothing can be read.
	if _, err := Compile(main(`<xsl:import href="a.xsl"/>`)); err == nil || !strings.Contains(err.Error(), "XTSE0165") {
		t.Errorf("import without a directory: %v", err)
	}
	// The directory given may be relative or absolute, the module's own
	// location a file URI.
	self := "file://" + filepath.ToSlash(dir) + "/main.xsl"
	if ss, err := CompileAt(main(`<xsl:template match="/"><xsl:value-of select="ends-with(static-base-uri(), '/main.xsl')"/></xsl:template>`), self); err != nil {
		t.Error(err)
	} else if out, _, err := ss.Transform("<r/>", nil); err != nil || out != "true" {
		t.Errorf("static-base-uri(): %q, %v", out, err)
	}
}

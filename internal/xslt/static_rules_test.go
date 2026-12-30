package xslt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Static expressions and declarations of several modules (XSLT 3.0 §3.13.1, §9.5
// to §9.7, §10.3, §10.1): what is in scope, and which duplicates are errors.
func TestStaticRulesOfModules(t *testing.T) {
	const head = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="urn:f" exclude-result-prefixes="#all">`
	dup := `<xsl:function name="f:x" as="xs:integer"><xsl:sequence select="1"/></xsl:function>`
	tmpl := `<xsl:template name="t">1</xsl:template>`
	glob := `<xsl:variable name="g" select="1"/>`
	param := `<xsl:param name="g" select="1"/>`
	cmap := `<xsl:character-map name="m"><xsl:output-character character="x" string="1"/></xsl:character-map>`
	for _, c := range []struct{ name, main, mod, want string }{
		// Duplicates of one precedence are settled by a declaration of higher precedence.
		{"function settled", `<xsl:import href="m.xsl"/><xsl:function name="f:x"><xsl:sequence select="2"/></xsl:function><xsl:template match="/"><xsl:value-of select="f:x()"/></xsl:template>`, dup + dup, "2"},
		{"function", `<xsl:import href="m.xsl"/><xsl:template match="/"><xsl:value-of select="f:x()"/></xsl:template>`, dup + dup, "XTSE0770"},
		{"function here", `<xsl:import href="m.xsl"/>` + dup + dup, dup, "XTSE0770"},
		{"template settled", `<xsl:import href="m.xsl"/><xsl:template name="t">2</xsl:template><xsl:template match="/"><xsl:call-template name="t"/></xsl:template>`, tmpl + tmpl, "2"},
		{"template", `<xsl:import href="m.xsl"/><xsl:template match="/"><xsl:call-template name="t"/></xsl:template>`, tmpl + tmpl, "XTSE0660"},
		{"variable settled", `<xsl:import href="m.xsl"/><xsl:variable name="g" select="2"/><xsl:template match="/"><xsl:value-of select="$g"/></xsl:template>`, glob + glob, "2"},
		{"parameter settled", `<xsl:import href="m.xsl"/><xsl:param name="g" select="2"/><xsl:template match="/"><xsl:value-of select="$g"/></xsl:template>`, param + param, "2"},
		{"parameter", `<xsl:import href="m.xsl"/><xsl:template match="/"><xsl:value-of select="$g"/></xsl:template>`, param + param, "XTSE0630"},
		{"variable", `<xsl:import href="m.xsl"/><xsl:template match="/"><xsl:value-of select="$g"/></xsl:template>`, glob + glob, "XTSE0630"},
		{"variable and parameter", `<xsl:include href="m.xsl"/><xsl:param name="g" select="2"/>`, glob, "XTSE0630"},
		{"character map settled", `<xsl:import href="m.xsl"/><xsl:output use-character-maps="m"/><xsl:character-map name="m"><xsl:output-character character="x" string="2"/></xsl:character-map><xsl:template match="/">x</xsl:template>`, cmap + cmap, "2"},
		{"character map", `<xsl:import href="m.xsl"/><xsl:output use-character-maps="m"/><xsl:template match="/">x</xsl:template>`, cmap + cmap, "XTSE1580"},

		// §9.7: the functions of a static expression, and its value when the stylesheet runs.
		{"static function-lookup", `<xsl:variable name="s" static="yes" select="count(function-lookup(xs:QName('fn:available-system-properties'), 0)), count(function-lookup(xs:QName('fn:current'), 0)), count(function-lookup(xs:QName('f:x'), 0))" xmlns:fn="http://www.w3.org/2005/xpath-functions"/><xsl:template match="/"><xsl:value-of select="$s"/></xsl:template>` + dup, "", "1 0 0"},
		{"static function-available", `<xsl:variable name="s" static="yes" select="function-available('f:x')"/><xsl:template match="/"><xsl:value-of select="$s, function-available('f:x')"/></xsl:template>` + dup, "", "false true"},
		{"one current time", `<xsl:variable name="s" static="yes" select="current-dateTime()"/><xsl:variable name="r" static="yes" select="count((1 to 100000)[. mod 7 = 0]), current-dateTime()"/><xsl:template match="/"><xsl:value-of select="$s = $r[2]"/></xsl:template>`, "", "true"},

		// The static variable of the highest precedence so far is in scope.
		{"higher first", `<xsl:variable name="s" static="yes" select="1"/><xsl:import href="m.xsl"/><xsl:variable name="r" static="yes" select="$s"/><xsl:template match="/"><xsl:value-of select="$r"/><xsl:if test="true()" use-when="$s = 1">!</xsl:if></xsl:template>`,
			`<xsl:variable name="s" static="yes" select="2"/>`, "1!"},
		{"higher first, seen by the module", `<xsl:variable name="s" static="yes" select="1"/><xsl:import href="m.xsl"/><xsl:template match="/"><xsl:value-of select="$r"/></xsl:template>`,
			`<xsl:variable name="s" static="yes" select="2"/><xsl:variable name="r" static="yes" select="$s"/>`, "1"},
		{"higher later", `<xsl:import href="m.xsl"/><xsl:variable name="s" static="yes" select="1"/>`, `<xsl:variable name="s" static="yes" select="2"/>`, "XTSE3450"},
		{"higher later, the same", `<xsl:import href="m.xsl"/><xsl:variable name="s" static="yes" select="(1, 'a')"/><xsl:template match="/"><xsl:value-of select="$s"/></xsl:template>`, `<xsl:variable name="s" static="yes" select="(1, 'a')"/>`, "1 a"},
		{"higher later, another type", `<xsl:import href="m.xsl"/><xsl:variable name="s" static="yes" select="'1'"/>`, `<xsl:variable name="s" static="yes" select="1"/>`, "XTSE3450"},
		{"higher later, a map", `<xsl:import href="m.xsl"/><xsl:variable name="s" static="yes" select="map{'a':[1,2]}"/><xsl:template match="/"><xsl:value-of select="$s?a?2"/></xsl:template>`, `<xsl:variable name="s" static="yes" select="map{'a':[1,2]}"/>`, "2"},
		{"higher later, another map", `<xsl:import href="m.xsl"/><xsl:variable name="s" static="yes" select="map{'a':[1,3]}"/>`, `<xsl:variable name="s" static="yes" select="map{'a':[1,2]}"/>`, "XTSE3450"},
		{"higher later, a function", `<xsl:import href="m.xsl"/><xsl:variable name="s" static="yes" select="abs#1"/>`, `<xsl:variable name="s" static="yes" select="abs#1"/>`, "XTSE3450"},

		// A module that use-when leaves out declares nothing.
		{"module left out", `<xsl:include href="m.xsl" use-when="false()"/><xsl:template match="/" use-when="$s = 1">x</xsl:template>`, `<xsl:variable name="s" static="yes" select="1"/>`, "XPST0008"},
		{"module taken", `<xsl:include href="m.xsl" use-when="true()"/><xsl:template match="/" use-when="$s = 1">x</xsl:template>`, `<xsl:variable name="s" static="yes" select="1"/>`, "x"},

		// Names nothing declares are errors wherever they stand.
		{"unknown variable", `<xsl:include href="m.xsl"/><xsl:template match="/" use-when="true() or $no">x</xsl:template>`, "", "XPST0008"},
		{"unknown function", `<xsl:include href="m.xsl"/><xsl:template match="/" use-when="true() or f:no()">x</xsl:template>`, "", "XPST0017"},
		{"function of the stylesheet", `<xsl:include href="m.xsl"/><xsl:template match="/" use-when="true() or f:x()">x</xsl:template>`, dup, "XPST0017"},
		{"function of XSLT", `<xsl:include href="m.xsl"/><xsl:template match="/" use-when="true() or current()">x</xsl:template>`, "", "XPST0017"},
		{"unknown prefix", `<xsl:include href="m.xsl"/><xsl:template match="/" use-when="true() or q:x">x</xsl:template>`, "", "XPST0081"},
		{"unknown type", `<xsl:include href="m.xsl"/><xsl:template match="/" use-when="true() or 1 instance of f:t">x</xsl:template>`, "", "XPST0051"},
		{"itself", `<xsl:include href="m.xsl"/><xsl:variable name="s" static="yes" select="(1, $s)[1]"/>`, "", "XPST0008"},
		{"later version", `<xsl:include href="m.xsl"/><xsl:template match="/"><xsl:value-of version="4.0" use-when="true() or f:no($no)" select="'x'"/></xsl:template>`, "", "x"},
		{"system properties", `<xsl:include href="m.xsl"/><xsl:template match="/" use-when="function-available('available-system-properties') and exists(available-system-properties())">x</xsl:template>`, "", "x"},

		// An error in another module keeps its code.
		{"syntax in a module", `<xsl:include href="m.xsl"/>`, `<xsl:template name="t" use-when="1 +"/>`, "XPST0003"},
		{"type in a module", `<xsl:include href="m.xsl"/>`, `<xsl:template name="t" use-when="1 = 'a'"/>`, "XPTY0004"},
		{"no module", `<xsl:include href="n.xsl"/>`, ``, "XTSE0165"},
		{"no stylesheet", `<xsl:include href="d.xml"/>`, ``, "XTSE0165"},
	} {
		dir := t.TempDir()
		for n, s := range map[string]string{"m.xsl": head + c.mod + `</xsl:stylesheet>`, "d.xml": "<d/>"} {
			if err := os.WriteFile(filepath.Join(dir, n), []byte(s), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		got := ""
		ss, err := CompileFrom(head+`<xsl:output method="text"/>`+c.main+`</xsl:stylesheet>`, dir)
		if err == nil {
			var r *RunResult
			if r, err = ss.TransformFull("<a/>", nil, dir); err == nil {
				got = r.Output
			}
		}
		if err != nil {
			got = err.Error()
		}
		if got != c.want && !(err != nil && strings.HasPrefix(c.want, "X") && strings.Contains(got, c.want)) {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// xsl:apply-templates without a select asks for a node as the context item: in a
// function there is none (it used to end the run with an internal error).
func TestApplyTemplatesWithoutContext(t *testing.T) {
	const head = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:f="urn:f"><xsl:output method="text"/>`
	for _, body := range []string{
		`<xsl:function name="f:x"><xsl:apply-templates/></xsl:function><xsl:template match="/"><xsl:value-of select="f:x()"/></xsl:template>`,
		`<xsl:function name="f:x"><e><xsl:apply-templates mode="m"/></e></xsl:function><xsl:template match="/"><xsl:value-of select="f:x()"/></xsl:template>`,
		`<xsl:template match="/"><xsl:for-each select="1"><xsl:apply-templates/></xsl:for-each></xsl:template>`,
	} {
		ss, err := CompileFrom(head+body+`</xsl:stylesheet>`, "")
		if err == nil {
			_, err = ss.TransformFull("<a>x</a>", nil, "")
		}
		if err == nil || !strings.Contains(err.Error(), "XTTE0510") {
			t.Errorf("%s: %v", body, err)
		}
	}
}

// A document copied with copy-namespaces="no" (it has no name of its own).
func TestCopyDocumentWithoutNamespaces(t *testing.T) {
	ss, err := CompileFrom(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output omit-xml-declaration="yes"/><xsl:template match="/"><o><xsl:copy-of select="/" copy-namespaces="no"/></o><xsl:variable name="v" as="item()*"><xsl:copy-of select="/" copy-namespaces="no"/></xsl:variable><xsl:copy-of select="$v"/></xsl:template></xsl:stylesheet>`, "")
	if err != nil {
		t.Fatal(err)
	}
	r, err := ss.TransformFull(`<a xmlns:p="u"><p:b xmlns:q="r"/></a>`, nil, "")
	const one = `<a><p:b xmlns:p="u"/></a>`
	if err != nil || r.Output != `<o>`+one+`</o>`+one {
		t.Fatalf("%v %+v", err, r)
	}
}

// Messages name what was probably meant (suggest.go).
func TestNearestNames(t *testing.T) {
	const ns = ` xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="urn:f"`
	for _, c := range []struct{ body, want string }{
		{`<xsl:template match="/"><xsl:valu-of select="1"/></xsl:template>`, `(did you mean "value-of"?)`},
		{`<xsl:template match="/"><xsl:value-of selct="1"/></xsl:template>`, `(did you mean "select"?)`},
		{`<xsl:template match="/"><xsl:call-template name="mian"/></xsl:template><xsl:template name="main"/>`, `(did you mean "main"?)`},
		{`<xsl:param name="language"/><xsl:template match="/"><xsl:value-of select="$langauge"/></xsl:template>`, `(did you mean "language"?)`},
		{`<xsl:template match="/"><xsl:variable name="total" select="1"/><xsl:value-of select="$totl"/></xsl:template>`, `(did you mean "total"?)`},
		{`<xsl:template match="/"><xsl:variable name="total" select="1"/></xsl:template><xsl:template match="a"><xsl:value-of select="$totl"/></xsl:template>`, `the variable $totl is not declared`},
		{`<xsl:function name="f:price"><xsl:param name="a"/></xsl:function><xsl:template match="/"><xsl:value-of select="f:prcie(1)"/></xsl:template>`, `(did you mean "price"?)`},
		{`<xsl:function name="f:price"><xsl:param name="a"/></xsl:function><xsl:template match="/"><xsl:value-of select="f:price(1, 2)"/></xsl:template>`, `(there is one with 1)`},
		{`<xsl:template match="/"><xsl:value-of select="format-numbr(1, '0')"/></xsl:template>`, `(did you mean "format-number"?)`},
		{`<xsl:template match="/"><xsl:value-of select="let $a = 1 return 2"/></xsl:template>`, `bad select "let $a = 1 return 2": err:XPST0003: expected ":=", got "=" at character 8`},
	} {
		_, err := Compile(`<xsl:stylesheet version="3.0" xmlns:xsl="` + NS + `"` + ns + `>` + c.body + `</xsl:stylesheet>`)
		if err == nil || !strings.HasSuffix(err.Error(), c.want) {
			t.Errorf("%s: %v, want %s", c.body, err, c.want)
		}
	}
}

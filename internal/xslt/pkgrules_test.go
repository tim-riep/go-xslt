package xslt

import (
	"strings"
	"testing"
)

// Rules of packages that the W3C suite does not ask for (XSLT 3.0 §3.5).
func TestPackageRules(t *testing.T) {
	f := func(vis, body string) string {
		return `<xsl:function name="l:f" visibility="` + vis + `">` + body + `</xsl:function>`
	}
	const use = `<xsl:use-package name="urn:u"/>`
	over := func(body string) string {
		return `<xsl:use-package name="urn:u"><xsl:override>` + body + `</xsl:override></xsl:use-package>`
	}
	show := func(e string) string {
		return `<xsl:template match="/"><xsl:value-of select="` + e + `"/></xsl:template>`
	}
	const one, two = `<xsl:sequence select="1"/>`, `<xsl:sequence select="2"/>`
	static := func(v string) string { return `<xsl:variable name="D" static="yes" select="` + v + `"/>` }
	param := func(vis, as string) string {
		return `<xsl:function name="l:f" ` + vis + `><xsl:param name="p" as="` + as + `"/>` + one + `</xsl:function>`
	}
	const pub = `visibility="public"`
	eval := `<xsl:function name="l:e" visibility="public"><xsl:evaluate xpath="'l:f()'"/></xsl:function>`
	for _, c := range []struct{ name, lib, main, want, code string }{
		// Static variables are those of their package (§9.7).
		{"statics", static("1") + `<xsl:variable name="l:a" visibility="public" select="$D"/>`, use + static("2") + show("$D, $l:a"), "2 1", ""},
		{"shadow attribute", static("'x'") + `<xsl:function name="l:f" visibility="public"><xsl:value-of _select="'{$D}'"/></xsl:function>`,
			use + static("'y'") + show("l:f()"), "x", ""},
		// Types are identical where each is a subtype of the other (§3.5.3.3).
		{"same type 1", param(pub, "element()"), over(param("", "element(*)")) + show("1"), "1", ""},
		{"same type 2", param(pub, "xs:string"), over(param("", "Q{http://www.w3.org/2001/XMLSchema}string")) + show("1"), "1", ""},
		{"other type 1", param(pub, "element(a)?"), over(param("", "element(b)?")) + show("1"), "", "XTSE3070"},
		{"other type 2", param(pub, "xs:string"), over(param("", "xs:token")) + show("1"), "", "XTSE3070"},
		// xsl:original is a name within an overriding function only, and none at run time (§3.5.3.4).
		{"original", f("public", one), over(f("private", `<xsl:sequence select="xsl:original() + 1"/>`)) + show("l:f()"), "2", ""},
		{"original outside", f("public", `<xsl:sequence select="if (false()) then xsl:original() else 1"/>`), use + show("l:f()"), "", "XPST0017"},
		{"original by name", f("public", one), over(f("private", `<xsl:sequence select="function-available('xsl:original', 0)"/>`)) + show("l:f()"), "false", ""},
		{"original's name", f("public", one), over(f("private", `<xsl:sequence select="local-name-from-QName(function-name(xsl:original#0))"/>`)) + show("l:f()"), "f", ""},
		// Abstract functions are not available to dynamic references (§3.5.3.6), and have no body.
		{"abstract", f("abstract", "") + `<xsl:function name="l:g" visibility="public"><xsl:sequence select="function-available('l:f', 0)"/></xsl:function>`,
			over(f("private", two)) + show("l:g()"), "false", ""},
		{"abstract with white space", param(`visibility="abstract"`, "xs:string")[:len(param(`visibility="abstract"`, "xs:string"))-len(one+"</xsl:function>")] + "\n </xsl:function>", over(param("", "xs:string")) + show("l:f('')"), "1", ""},
		{"abstract with content", f("abstract", one), over(f("private", two)) + show("1"), "", "XTSE0010"},
		{"abstract with select", `<xsl:variable name="l:v" visibility="abstract" select="1"/>`, use + show("1"), "", "XTSE0020"},
		// xsl:evaluate sees what is neither hidden nor private in its package (§10.4.1).
		{"evaluate accepted", f("public", one), use + eval + show("l:e()"), "", "XTDE3160"},
		{"evaluate accepted as public", f("public", one),
			`<xsl:use-package name="urn:u"><xsl:accept component="function" names="*" visibility="public"/></xsl:use-package>` + eval + show("l:e()"), "1", ""},
		{"evaluate overridden", f("public", one) + eval, over(f("private", two)) + show("l:e()"), "2", ""},
		{"visibility", f("public", one), `<xsl:use-package name="urn:u"><xsl:accept component="function" names="*" visibility="zork"/></xsl:use-package>` + show("1"), "", "XTSE0020"},
	} {
		got, err := pkARun(t, pkAMain(c.main), []string{pkAPkg("urn:u", "", c.lib)})
		checkRule(t, c.name, got, err, c.want, c.code)
	}
	// Version ranges (§3.5.1).
	for _, c := range []struct {
		version, rng string
		ok, valid    bool
	}{
		{"3.3-beta", "3.3-beta.*", true, true}, {"3.3", "3.3-beta.*", false, true}, {"3.3-beta", "to 3.3-beta.*", true, true},
		{"1", "*", true, true}, {"1", "*,1", false, false}, {"1.3.5", "2, 1.3.*", true, true},
	} {
		rs, err := parsePkgRanges(c.rng)
		v, _ := parsePkgVersion(c.version)
		if (err == nil) != c.valid || c.valid && matchesAnyPkgRange(rs, v) != c.ok {
			t.Errorf("version %s, range %s: %v", c.version, c.rng, err)
		}
	}
}

func checkRule(t *testing.T, name, got string, err error, want, code string) {
	t.Helper()
	switch {
	case code != "" && (err == nil || !strings.Contains(err.Error(), code)):
		t.Errorf("%s: got %q, error %v; want %s", name, got, err, code)
	case code == "" && (err != nil || got != want):
		t.Errorf("%s: got %q, error %v; want %q", name, got, err, want)
	}
}

// Static errors of declarations.
func TestDeclarationRules(t *testing.T) {
	const acc = `<xsl:accumulator name="a" initial-value="0"><xsl:accumulator-rule match="b" select="$value + 1"/></xsl:accumulator>`
	const body = `<xsl:template match="/">x</xsl:template>`
	mode := func(v string) string { return acc + `<xsl:mode use-accumulators="` + v + `"/>` + body }
	specRunAll(t, "", []specCase{
		// §18.2.2, XTSE3300.
		{name: "use-accumulators", want: "x", sheet: mode("a")},
		{name: "use-accumulators none", want: "x", sheet: mode("")},
		{name: "use-accumulators #all", want: "x", sheet: mode(" #all ")},
		{name: "use-accumulators unknown", code: "XTSE3300", sheet: mode("a zz")},
		{name: "use-accumulators twice", code: "XTSE3300", sheet: mode("a Q{}a")},
		{name: "use-accumulators #all and a", code: "XTSE3300", sheet: mode("#all a")},
		{name: "use-accumulators no name", code: "XTSE3300", sheet: mode("1a")},
		{name: "use-accumulators of xsl:source-document", code: "XTSE3300", sheet: acc +
			`<xsl:template match="/"><xsl:if test="false()"><xsl:source-document href="x" use-accumulators="b"/></xsl:if></xsl:template>`},
		{name: "use-accumulators of xsl:merge-source", code: "XTSE3300", sheet: acc +
			`<xsl:template match="/"><xsl:merge><xsl:merge-source for-each-source="()" select="*" use-accumulators="b"><xsl:merge-key select="1"/></xsl:merge-source><xsl:merge-action/></xsl:merge></xsl:template>`},
		// §3.5.4.1.
		{name: "default-mode of a literal element", code: "XTSE3085", sheet: `<xsl:package version="3.0" ` + specNS + `><xsl:mode/><xsl:template match="/"><x xsl:default-mode="z"/></xsl:template></xsl:package>`},
		{name: "default-mode #unnamed", code: "XTSE3085", sheet: `<xsl:package version="3.0" default-mode="#unnamed" ` + specNS + `><xsl:mode name="k"/></xsl:package>`},
		{name: "global context item with an occurrence indicator", code: "XTSE0020", sheet: `<xsl:global-context-item as="item()*"/>` + body},
		{name: "global context item, a function", want: "x", sheet: `<xsl:global-context-item as="node()"/>` + body},
		{name: "streamability", code: "XTSE0020", sheet: `<xsl:function name="f:x" streamability="{1}"><xsl:param name="a"/></xsl:function>` + body},
	})
}

// A lax validation goes on below an element that nothing declares, "again with lax
// validation" (XSLT 3.0 §25.4.1.1); an imported simple type has a constructor function that
// dynamic references find, in no namespace too.
func TestSchemaRules(t *testing.T) {
	const schema = `<xsl:import-schema namespace="urn:s"><xs:schema targetNamespace="urn:s" elementFormDefault="qualified">
<xs:simpleType name="small"><xs:restriction base="xs:integer"><xs:maxInclusive value="10"/></xs:restriction></xs:simpleType>
<xs:element name="n" type="s:small" xmlns:s="urn:s"/><xs:attribute name="g" type="xs:integer"/></xs:schema></xsl:import-schema>
<xsl:import-schema><xs:schema><xs:simpleType name="t1"><xs:restriction base="xs:integer"/></xs:simpleType></xs:schema></xsl:import-schema>`
	lax := func(content, e string) string {
		return `<xsl:template match="/"><xsl:variable name="v" as="element()"><q xsl:validation="lax" ` + content + `</q></xsl:variable><xsl:value-of select="` + e + `"/></xsl:template>`
	}
	show := func(e string) string {
		return `<xsl:template match="/"><xsl:value-of select="` + e + `"/></xsl:template>`
	}
	for _, c := range []struct{ body, want, code string }{
		{lax(`a="1" s:g="5"><s:n>5</s:n>`, "$v/@a instance of attribute(*, xs:untypedAtomic), $v/@s:g instance of attribute(*, xs:integer), $v/* instance of element(*, s:small)"), "true true true", ""},
		{lax(`a="1"><s:n>55</s:n>`, "1"), "", "XTTE1515"},
		{lax(`s:g="b">`, "1"), "", "XTTE1515"},
		{lax(`a="1"><z><s:n>5</s:n></z>`, "data($v//s:n) + 1"), "6", ""},
		{show("function-available('s:small'), function-available('s:small', 1), function-available('s:small', 2), function-available('s:nope')"), "true true false false", ""},
		{show("function-lookup(xs:QName('s:small'), 1)('7') + 1"), "8", ""},
		{show("Q{}t1('7') + 1, Q{}t1('7') instance of Q{}t1, Q{urn:s}small('7'), s:small('7') instance of s:small"), "8 true 7 true", ""},
		{show("if (false()) then Q{}t9('7') else Q{}t9(8)"), "", "XPST0017"},
		{show("function-lookup(QName('', 't1'), 1)('7') + 1, exists(function-lookup(QName('', 't1'), 2))"), "8 false", ""},
	} {
		got, err := coreFeat("", "3.0", strings.Replace(schema, "<xsl:import-schema ", `<xsl:import-schema xmlns:s="urn:s" `, 1)+
			strings.Replace(c.body, "<xsl:template ", `<xsl:template xmlns:s="urn:s" `, 1), `<r/>`, Features{SchemaAware: true})
		checkRule(t, c.body, got, err, c.want, c.code)
	}
}

package xslt

import "testing"

// insMode is a transformation of src's root element in a mode with the given
// attributes, what is selected first and the rules of the mode.
func insMode(attrs, sel, rules string) string {
	return `<xsl:mode name="m" ` + attrs + `/><xsl:template match="/"><xsl:variable name="v" as="item()*"><xsl:apply-templates select="` + sel + `" mode="m"/></xsl:variable><xsl:sequence select="serialize($v, map{'method':'adaptive', 'item-separator':'|'})"/></xsl:template>` + rules
}

// The built-in template rules (XSLT 3.0 §6.7) for items that are no nodes.
func TestInsBuiltinRulesForItems(t *testing.T) {
	const items = `1, 'x', xs:date('2020-01-02')`
	// How the sets differ: what is an atomic value, a map, a function, an array.
	want := []struct{ mode, atomics, mp, fn, arr string }{
		{"text-only-copy", `1|x|2020-01-02`, ``, ``, `1|z`},
		{"deep-copy", `1|"x"|xs:date("2020-01-02")`, `map{"k":1}`, `fn:abs#1`, `[1,("y","z")]`},
		{"shallow-copy", `1|"x"|xs:date("2020-01-02")`, `map{"k":1}`, `fn:abs#1`, `[1,("y","z")]`},
		{"deep-skip", ``, ``, ``, ``},
		{"shallow-skip", ``, ``, ``, ``},
	}
	var cases []insCase
	for _, w := range want {
		m := `on-no-match="` + w.mode + `"`
		cases = append(cases,
			insCase{name: w.mode + " atomic", sheet: insMode(m, items, ``), want: w.atomics},
			insCase{name: w.mode + " map", sheet: insMode(m, `map{'k':1}`, ``), want: w.mp},
			insCase{name: w.mode + " function", sheet: insMode(m, `abs#1`, ``), want: w.fn},
			insCase{name: w.mode + " array", sheet: insMode(m, `[1, ('y','z')]`, `<xsl:template match=".[. = 'y']" mode="m"/>`), want: w.arr},
		)
	}
	for _, sel := range []string{`1`, `map{}`, `abs#1`, `[1]`, `/`, `/*`} {
		cases = append(cases, insCase{name: "fail " + sel, sheet: insMode(`on-no-match="fail"`, sel, ``), code: "XTDE0555"})
	}
	insEnv{}.check(t, cases)
}

// declared-modes="yes" (XSLT 3.0 §3.5.4.1, XTSE3085): every way to name a mode.
func TestInsDeclaredModes(t *testing.T) {
	var cases []insPkgCase
	for _, c := range []struct{ name, attrs, body, code string }{
		{"all", ``, `<xsl:mode name="a"/><xsl:mode/><xsl:template match="/" mode="#all"/>`, ""},
		{"current", ``, `<xsl:mode name="a"/><xsl:mode/><xsl:template match="x" mode="a"><xsl:apply-templates mode="#current"/></xsl:template><xsl:template match="/" mode="#all"/>`, ""},
		{"default is declared", `default-mode="a"`, `<xsl:mode name="a"/><xsl:template match="/" mode="#default"/>`, ""},
		{"default is the unnamed one", ``, `<xsl:mode name="a"/><xsl:template match="/" mode="#default"/>`, "XTSE3085"},
		{"default on an instruction", ``, `<xsl:mode name="a"/><xsl:template match="/" mode="a"><xsl:apply-templates mode="#default"/></xsl:template>`, "XTSE3085"},
		{"no mode", ``, `<xsl:mode name="a"/><xsl:template match="/" mode="a"><xsl:apply-templates/></xsl:template>`, "XTSE3085"},
		{"unnamed", ``, `<xsl:mode name="a"/><xsl:template match="/" mode="a #unnamed"/>`, "XTSE3085"},
		{"named", ``, `<xsl:mode/><xsl:template match="/" mode="b"/>`, "XTSE3085"},
		{"default-mode", ``, `<xsl:mode/><xsl:template match="/" default-mode="b"/>`, "XTSE3085"},
	} {
		cases = append(cases, insPkgCase{name: c.name, code: c.code, main: `<xsl:package name="urn:m" package-version="1" version="3.0" ` + c.attrs + ` ` + pkANS + `><xsl:output method="text"/>` + c.body + `<xsl:template name="xsl:initial-template" visibility="public"/></xsl:package>`})
	}
	insPkgCheck(t, cases)
}

// Copying in a mode with on-no-match="shallow-copy" (§6.7.3) keeps the rules
// for the content of what is copied.
func TestInsShallowCopyContent(t *testing.T) {
	const mode = `<xsl:mode on-no-match="shallow-copy"/>`
	xml := func(body string) string { return specXML(mode + body) }
	insEnv{}.check(t, []insCase{
		{name: "adjacent text", src: `<r>a<b/>c</r>`, sheet: xml(`<xsl:template match="b">B</xsl:template>`), want: `<r>aBc</r>`},
		{name: "an attribute after an element", src: `<r><a/><b x="1"/></r>`, sheet: xml(`<xsl:template match="b"><xsl:apply-templates select="@x"/></xsl:template>`), code: "XTDE0410"},
		{name: "an attribute for a comment", src: `<r><!--c--><a/></r>`, sheet: xml(`<xsl:template match="comment()"><xsl:attribute name="n" select="."/></xsl:template>`), want: `<r n="c"><a/></r>`},
		{name: "an attribute in a document", src: `<r x="1"/>`, sheet: xml(`<xsl:template match="r"><xsl:apply-templates select="@x"/></xsl:template>`), code: "XTDE0420"},
		{name: "an attribute in a document as a value", src: `<r x="1"/>`, sheet: xml(`<xsl:template match="/"><xsl:variable name="v" as="item()*"><xsl:next-match/></xsl:variable><xsl:sequence select="1"/></xsl:template><xsl:template match="r"><xsl:apply-templates select="@x"/></xsl:template>`), code: "XTDE0420"},
		{name: "a namespace node in a document as a value", src: `<r x="1"/>`, sheet: xml(`<xsl:template match="/"><xsl:variable name="v" as="item()*"><xsl:next-match/></xsl:variable><xsl:sequence select="1"/></xsl:template><xsl:template match="r"><xsl:namespace name="p">u</xsl:namespace></xsl:template>`), code: "XTDE0420"},
		{name: "text in a document as a value", src: `<r>a<b/>c</r>`, sheet: xml(`<xsl:template match="/"><xsl:variable name="v" as="item()*"><xsl:next-match/></xsl:variable><n><xsl:sequence select="$v instance of document-node(), count($v/node())"/></n></xsl:template><xsl:template match="r"><xsl:apply-templates/></xsl:template><xsl:template match="b"/>`), want: `<n>true 1</n>`},
		{name: "text in an element", src: `<r>a<b/>c</r>`, sheet: xml(`<xsl:template match="/"><xsl:variable name="v"><xsl:next-match/></xsl:variable><n><xsl:sequence select="count($v/r/node())"/></n></xsl:template><xsl:template match="b"/>`), want: `<n>1</n>`},
		{name: "an empty text node", src: `<r><b/></r>`, sheet: xml(`<xsl:template match="/"><xsl:variable name="v"><xsl:next-match/></xsl:variable><n><xsl:sequence select="count($v/r/node())"/></n></xsl:template><xsl:template match="b"><xsl:value-of select="''"/></xsl:template>`), want: `<n>0</n>`},
		{name: "atomic values around a document", src: `<r>a</r>`, sheet: xml(`<xsl:template match="/"><n><xsl:sequence select="1"/><xsl:next-match/><xsl:sequence select="2"/></n></xsl:template><xsl:template match="r"/>`), want: `<n>12</n>`},
	})
}

// A pattern whose predicate keeps a function item: what it closes over stays
// that of the template it was made for, whatever is matched next.
func TestInsPatternsWithFunctionItems(t *testing.T) {
	insEnv{}.check(t, []insCase{{
		src: `<r><a n="1"/><a n="2"/><b n="3"/></r>`,
		sheet: `<xsl:template match="/"><xsl:apply-templates select="r/*"/></xsl:template>
<xsl:template match="a[let $n := ., $f := function() { $n/@n = 2 } return $f()]" priority="4">two </xsl:template>
<xsl:template match="*[let $n := ., $f := function($x) { $n/@n = $x } return (3, 4) ! $f(.)  = true()]" priority="3">three </xsl:template>
<xsl:template match="*[@n = current()/@n]">any </xsl:template>`,
		want: "any two three ",
	}})
}

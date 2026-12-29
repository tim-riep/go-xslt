package xslt

import (
	"os"
	"path/filepath"
	"testing"
)

// fn:transform (XPath and XQuery Functions and Operators 3.1 §16.3.2).

// insInner is a stylesheet as an XPath string literal.
func insInner(body string) string {
	return xfEscape(`<xsl:stylesheet version="3.0" ` + pkANS + ` xmlns:m="http://www.w3.org/2005/xpath-functions/map" xmlns:p="urn:p" exclude-result-prefixes="#all">` + body + `</xsl:stylesheet>`)
}

func xfEscape(s string) string {
	out := ""
	for _, r := range s {
		switch r {
		case '<':
			out += "&lt;"
		case '&':
			out += "&amp;"
		case '"':
			out += "&quot;"
		case '\'':
			out += "''"
		default:
			out += string(r)
		}
	}
	return "'" + out + "'"
}

// The nodes a typed template makes are different nodes wherever they go.
func TestInsTypedTemplateNodes(t *testing.T) {
	const tmpl = `<xsl:template name="t" as="element()*"><e/><f><g/></f></xsl:template><xsl:function name="p:f" xmlns:p="urn:p"><xsl:call-template name="t"/><xsl:call-template name="t"/></xsl:function>`
	var cases []insCase
	for _, c := range [][2]string{
		{"variable", `<xsl:variable name="v" as="element()*"><xsl:call-template name="t"/><xsl:call-template name="t"/></xsl:variable>`},
		{"function", `<xsl:variable name="v" select="p:f()" xmlns:p="urn:p"/>`},
		{"map entry", `<xsl:variable name="m" as="map(*)"><xsl:map-entry key="1"><xsl:call-template name="t"/><xsl:call-template name="t"/></xsl:map-entry></xsl:variable><xsl:variable name="v" select="$m(1)"/>`},
		{"sorted", `<xsl:variable name="v" as="element()*"><xsl:perform-sort><xsl:sort select="1"/><xsl:call-template name="t"/><xsl:call-template name="t"/></xsl:perform-sort></xsl:variable>`},
	} {
		cases = append(cases, insCase{name: c[0], sheet: `<xsl:template match="/">` + c[1] + `<xsl:value-of select="count($v), count(distinct-values($v/generate-id())), count($v|()), $v[1] &lt;&lt; $v[2]"/></xsl:template>` + tmpl, want: "4 4 4 true"})
	}
	insEnv{}.check(t, cases)
}

// An attribute or a namespace node is no part of a final result tree, which
// sequence normalization makes (XSLT 3.0 §2.3.6.1), nor of a result serialized
// without one: SENR0001, not the XTDE0420 of a document node that the
// stylesheet constructs. The adaptive method writes it (Serialization 3.1 §2,
// §10).
func TestInsAttributeAtTop(t *testing.T) {
	insEnv{}.check(t, []insCase{
		{name: "an attribute", sheet: `<xsl:template match="/"><xsl:attribute name="a"/></xsl:template>`, code: "SENR0001"},
		{name: "a namespace node", sheet: `<xsl:template match="/"><xsl:namespace name="p">urn:p</xsl:namespace></xsl:template>`, code: "SENR0001"},
		{name: "one of the source", src: `<r x="1"/>`, sheet: `<xsl:template match="/"><xsl:sequence select="r/@x"/></xsl:template>`, code: "SENR0001"},
		{name: "in a secondary result", sheet: `<xsl:template match="/"><xsl:result-document href="x"><xsl:attribute name="a"/></xsl:result-document></xsl:template>`, code: "SENR0001"},
		{name: "in the principal result by name", sheet: `<xsl:template match="/"><xsl:result-document><xsl:attribute name="a"/></xsl:result-document></xsl:template>`, code: "SENR0001"},
		{name: "without a tree", sheet: `<xsl:template match="/"><xsl:result-document build-tree="no"><xsl:attribute name="a"/></xsl:result-document></xsl:template>`, code: "SENR0001"},
		{name: "adaptive", sheet: `<xsl:template match="/"><xsl:result-document method="adaptive"><xsl:attribute name="a" select="1"/></xsl:result-document></xsl:template>`, want: `a="1"`},
		{name: "adaptive with a tree", sheet: `<xsl:template match="/"><xsl:result-document method="adaptive" build-tree="yes"><xsl:attribute name="a" select="1"/></xsl:result-document></xsl:template>`, code: "SENR0001"},
		{name: "as html", sheet: `<xsl:template match="/"><xsl:result-document method="html"><xsl:attribute name="a"/></xsl:result-document></xsl:template>`, code: "SENR0001"},
		{name: "as text", sheet: `<xsl:template match="/"><xsl:result-document method="text"><xsl:attribute name="a"/></xsl:result-document></xsl:template>`, code: "SENR0001"},
		{name: "after an element", sheet: `<xsl:template match="/"><xsl:sequence select="r, r/@x"/></xsl:template>`, src: `<r x="1"/>`, code: "SENR0001"},
		{name: "in a document", sheet: `<xsl:template match="/"><xsl:document><xsl:attribute name="a"/></xsl:document></xsl:template>`, code: "XTDE0420"},
		{name: "in a copied document", sheet: `<xsl:template match="/"><xsl:copy><xsl:attribute name="a"/></xsl:copy></xsl:template>`, code: "XTDE0420"},
		{name: "in a document of a secondary result", sheet: `<xsl:template match="/"><xsl:result-document href="x"><xsl:document><xsl:attribute name="a"/></xsl:document></xsl:result-document></xsl:template>`, code: "XTDE0420"},
	})
}

func TestInsTransformOptions(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"inner.xsl": `<xsl:stylesheet version="3.0" ` + pkANS + `><xsl:include href="inc.xsl"/></xsl:stylesheet>`,
		"inc.xsl":   `<xsl:stylesheet version="3.0" ` + pkANS + `><xsl:template name="xsl:initial-template"><in base="{tokenize(static-base-uri(), '/')[last()]}"/></xsl:template></xsl:stylesheet>`,
		"pkg.xsl":   pkAPkg("urn:pkg", "2.0", `<xsl:template name="xsl:initial-template" visibility="public">pkg</xsl:template><xsl:template name="priv">no</xsl:template>`),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e := insEnv{dir: dir, pkgs: []PackageSource{{Path: filepath.Join(dir, "pkg.xsl")}, {Name: "urn:gone", Path: filepath.Join(dir, "gone.xsl")}}}
	// call evaluates $r?output, or what is asked of $r, for a stylesheet.
	call := func(sheet, opts, ask string) string {
		if ask == "1" { // (a value nobody reads may go wrong unnoticed, §2.14)
			ask = "count($r)"
		}
		return `<xsl:template match="/" xmlns:map="http://www.w3.org/2005/xpath-functions/map" xmlns:p="urn:p"><xsl:variable name="r" select="transform(map{'stylesheet-text':` + sheet + opts + `})"/><xsl:value-of select="` + ask + `"/></xsl:template>`
	}
	main := func(body string) string {
		return insInner(`<xsl:template name="xsl:initial-template">` + body + `</xsl:template>`)
	}
	const raw = `, 'delivery-format':'raw'`
	params := insInner(`<xsl:param name="d"/><xsl:param name="p:d" as="xs:decimal*"/><xsl:param name="n" as="element()?"/>
		<xsl:template name="xsl:initial-template"><xsl:sequence select="$d instance of xs:date, $d, sum($p:d), $n/.."/></xsl:template>`)
	tparams := insInner(`<xsl:template name="xsl:initial-template"><xsl:param name="a"/><xsl:param name="b" tunnel="yes"/><xsl:sequence select="$a?x, count($b), $b[2] instance of xs:double"/></xsl:template>`)
	fun := insInner(`<xsl:function name="p:f" visibility="public" xmlns:p="urn:p"><xsl:param name="x" as="xs:double*"/><xsl:param name="y"/><xsl:sequence select="$x ! (. * 2), $y"/></xsl:function>
		<xsl:function name="p:none" visibility="public"><xsl:sequence select="'none'"/></xsl:function>`)
	static := insInner(`<xsl:param name="s" static="yes" select="0"/><xsl:param name="p:s" static="yes" select="0"/><xsl:template name="xsl:initial-template"><xsl:sequence select="$s"/><xsl:value-of select="$p:s"/></xsl:template>`)
	ser := main(`<html><head/><b a="1">é&#x3b1;</b><p/></html>`)
	sec := insInner(`<xsl:output build-tree="no"/><xsl:template name="xsl:initial-template"><xsl:sequence select="map{'k':1}"/><xsl:result-document href="two.xml" build-tree="yes"><two/></xsl:result-document><xsl:result-document href="three" method="json"><xsl:sequence select="[1, 2]"/></xsl:result-document></xsl:template>`)
	e.check(t, []insCase{
		// What is not an option map.
		{name: "two maps", sheet: insOne(`<xsl:sequence select="transform((map{}, map{}))"/>`), code: "XPTY0004"},
		{name: "no map", sheet: insOne(`<xsl:sequence select="transform(1)"/>`), code: "XPTY0004"},
		{name: "no stylesheet", sheet: insOne(`<xsl:sequence select="transform(map{})"/>`), code: "FOXT0002"},
		{name: "two stylesheets", sheet: call(main(``), `, 'stylesheet-location':'inner.xsl'`, `1`), code: "FOXT0002"},
		// The option parameter conventions (F&O 3.1 §1.5): the values are
		// converted to the types of the options, whatever else is there is ignored.
		{name: "untyped values", sheet: `<xsl:template match="/"><xsl:value-of select="transform(map{xs:untypedAtomic('stylesheet-text'):parse-xml('&lt;t/>')/t/string() || ` + main(`<a b="1"/>`) + `, 'delivery-format':parse-xml('&lt;t>serialized&lt;/t>'), 'xslt-version':3, 'unknown':1, 7:8})?output => contains('&lt;a')"/></xsl:template>`, want: "true"},
		{name: "no post-processing function", sheet: call(main(``), `, 'post-process':'x'`, `1`), code: "XPTY0004"},
		{name: "a post-processing function of one argument", sheet: call(main(``), `, 'post-process':function($a) {1}`, `1`), code: "XPTY0004"},
		{name: "two locations", sheet: insOne(`<xsl:sequence select="transform(map{'stylesheet-location':('inner.xsl', 'inner.xsl')})"/>`), code: "XPTY0004"},
		{name: "a mode that is a string", sheet: call(main(``), `, 'source-node':., 'initial-mode':'m'`, `1`), code: "XPTY0004"},
		{name: "no source node", sheet: call(main(``), `, 'source-node':()`, `1`), code: "XPTY0004"},
		{name: "function parameters that are no array", sheet: call(fun, raw+`, 'initial-function':QName('urn:p','p:f'), 'function-params':(1, 2)`, `1`), code: "XPTY0004"},
		{name: "a version above 3.0", sheet: call(main(``), `, 'xslt-version':4.0`, `1`), code: "FOXT0001"},
		{name: "an earlier version", sheet: call(main(`ok`), `, 'xslt-version':2.0`, `$r?output`), want: "ok"},

		// Packages by location, node and text.
		{name: "a package location", sheet: insOne(`<xsl:value-of select="transform(map{'package-location':'pkg.xsl'})?output"/>`), want: "pkg"},
		{name: "a package node", sheet: insOne(`<xsl:value-of select="transform(map{'package-node':doc('pkg.xsl')})?output"/>`), want: "pkg"},
		{name: "a package text", sheet: insOne(`<xsl:value-of select="transform(map{'package-text':unparsed-text('pkg.xsl')})?output"/>`), want: "pkg"},
		{name: "a private template of a package text", sheet: insOne(`<xsl:value-of select="transform(map{'package-text':unparsed-text('pkg.xsl'), 'initial-template':QName('','priv')})?output"/>`), code: "XTDE0040"},
		{name: "a package location and a stylesheet", sheet: call(main(``), `, 'package-location':'pkg.xsl'`, `1`), code: "FOXT0002"},

		// Assertions are evaluated on demand only.
		{name: "assertions by default", sheet: call(main(`<xsl:assert test="false()"/>ok`), ``, `$r?output`), want: "ok"},
		{name: "assertions disabled", sheet: call(main(`<xsl:assert test="1 div 0"/>ok`), `, 'enable-assertions':false()`, `$r?output`), want: "ok"},
		{name: "assertions enabled", sheet: call(main(`<xsl:assert test="false()"/>ok`), `, 'enable-assertions':true()`, `$r?output`), code: "XTMM9001"},

		// The global context item (XSLT 3.0 §3.5.6, §2.3.3, §2.3.4).
		{name: "a required global context item", sheet: call(insInner(`<xsl:global-context-item use="required"/><xsl:variable name="g" select="."/><xsl:template match=".">x</xsl:template>`), `, 'initial-match-selection':1`, `$r?output`), code: "XTDE3086"},
		{name: "the type of the global context item", sheet: call(insInner(`<xsl:global-context-item as="element()"/><xsl:variable name="g" select=". + 1"/><xsl:template match=".">x</xsl:template>`), `, 'initial-match-selection':1, 'global-context-item':1`, `$r?output`), code: "XTTE0590"},
		{name: "a converted global context item", src: `<r>7</r>`, sheet: call(insInner(`<xsl:global-context-item as="xs:integer"/><xsl:variable name="g" select=". instance of xs:integer, . + 1"/><xsl:template match="."><xsl:sequence select="$g"/></xsl:template>`), raw+`, 'initial-match-selection':1, 'global-context-item':r`, `$r?output`), want: "true 8"},
		{name: "a map as the global context item", sheet: call(insInner(`<xsl:variable name="g" select="?a"/><xsl:template match=".[. instance of array(*)]"><xsl:sequence select="$g, ?2"/></xsl:template>`), raw+`, 'initial-match-selection':[1, 2], 'global-context-item':map{'a':5}`, `$r?output`), want: "5 2"},
		{name: "a selection is no global context item", sheet: call(insInner(`<xsl:variable name="g" select="."/><xsl:template match="."><xsl:sequence select="$g"/></xsl:template>`), raw+`, 'initial-match-selection':1`, `$r?output`), code: "XPDY0002"},
		{name: "the context item of an initial template", src: `<r><a/></r>`, sheet: call(insInner(`<xsl:template name="t"><xsl:sequence select=". instance of document-node()"/></xsl:template>`), raw+`, 'initial-template':QName('','t'), 'source-node':r/a`, `$r?output`), want: "true"},
		{name: "an empty selection", sheet: call(insInner(`<xsl:template match=".">x</xsl:template><xsl:template name="xsl:initial-template">y</xsl:template>`), raw+`, 'initial-match-selection':()`, `count($r?output)`), want: "0"},
		{name: "no invocation and no initial template", sheet: call(insInner(`<xsl:template match=".">x</xsl:template>`), ``, `$r?output`), code: "XTDE0040"},
		{name: "an initial mode that is not declared", sheet: call(insInner(`<xsl:mode name="p:m"/><xsl:template match="." mode="p:m">x</xsl:template>`), `, 'source-node':., 'initial-mode':QName('urn:q','m')`, `$r?output`), code: "XTDE0045"},
		{name: "a function wins over a template", sheet: call(fun, raw+`, 'initial-function':QName('urn:p','p:none'), 'initial-template':QName('','none')`, `$r?output`), want: "none"},

		// The keys of secondary results are absolute URIs.
		{name: "keys without a base output URI", sheet: call(sec, `, 'stylesheet-base-uri':'http://example.org/a/b.xsl'`, `sort(map:keys($r)[. != 'output'])`), want: "http://example.org/a/three http://example.org/a/two.xml"},
		{name: "keys with one", sheet: call(sec, `, 'base-output-uri':'http://example.org/x/y'`, `sort(map:keys($r))`), want: "http://example.org/x/three http://example.org/x/two.xml http://example.org/x/y"},
		{name: "a template and a mode", sheet: call(main(``), `, 'initial-template':QName('','a'), 'initial-mode':QName('','a')`, `1`), code: "FOXT0002"},
		{name: "a source and a selection", sheet: call(main(``), `, 'source-node':., 'initial-match-selection':1`, `1`), code: "FOXT0002"},
		{name: "a version that is no number", sheet: call(main(``), `, 'xslt-version':'3.0'`, `1`), code: "XPTY0004"},
		{name: "a delivery format that is none", sheet: call(main(``), `, 'delivery-format':'text'`, `1`), code: "FOXT0002"},
		{name: "no document stylesheet-node", sheet: insOne(`<xsl:sequence select="transform(map{'stylesheet-node':/comment()})"/>`), src: `<!--c--><r/>`, code: "FOXT0002"},
		{name: "static-params that are no map", sheet: call(main(``), `, 'static-params':1`, `1`), code: "XPTY0004"},
		{name: "stylesheet-params that are no map", sheet: call(main(``), `, 'stylesheet-params':1`, `1`), code: "XPTY0004"},
		{name: "a parameter name that is a string", sheet: call(main(``), `, 'stylesheet-params':map{'d':1}`, `1`), code: "FOXT0002"},
		{name: "a parameter name that is a map entry of numbers", sheet: call(main(``), `, 'stylesheet-params':map{1:1}`, `1`), code: "FOXT0002"},
		{name: "no such template", sheet: call(main(``), `, 'initial-template':QName('','none')`, `1`), code: "XTDE0040"},
		{name: "an error in the transformation", sheet: call(main(`<xsl:sequence select="error(QName('urn:e','bad'), 'x')"/>`), ``, `1`), code: "bad"},

		// Where the stylesheet comes from.
		{name: "a location", sheet: insOne(`<xsl:value-of select="transform(map{'stylesheet-location':'inner.xsl'})?output/in/@base"/>`), want: "inc.xsl"},
		{name: "a location that is not there", sheet: insOne(`<xsl:value-of select="transform(map{'stylesheet-location':'none.xsl'})?output"/>`), code: "FOXT0002"},
		{name: "an absolute file URI", sheet: insOne(`<xsl:value-of select="transform(map{'stylesheet-location':resolve-uri('inner.xsl')})?output/in/@base"/>`), want: "inc.xsl"},
		{name: "a node", sheet: insOne(`<xsl:value-of select="transform(map{'stylesheet-node':doc('inner.xsl')/*})?output/in/@base"/>`), want: "inc.xsl"},
		{name: "a base for a text", sheet: call(insInner(`<xsl:include href="inc.xsl"/>`), `, 'stylesheet-base-uri':'x.xsl'`, `$r?output/in/@base`), want: "inc.xsl"},
		{name: "no base for a text", sheet: call(insInner(`<xsl:include href="nowhere/inc.xsl"/>`), ``, `$r?output/in/@base`), code: "XTSE0165"},
		{name: "a package", sheet: insOne(`<xsl:value-of select="transform(map{'package-name':'urn:pkg', 'package-version':'2.*'})?output"/>`), want: "pkg"},
		{name: "a package of another version", sheet: insOne(`<xsl:value-of select="transform(map{'package-name':'urn:pkg', 'package-version':'3'})?output"/>`), code: "FOXT0002"},
		{name: "a package that cannot be read", sheet: insOne(`<xsl:value-of select="transform(map{'package-name':'urn:gone'})?output"/>`), code: "FOXT0002"},
		{name: "a private template of a package", sheet: insOne(`<xsl:value-of select="transform(map{'package-name':'urn:pkg', 'initial-template':QName('','priv')})?output"/>`), code: "XTDE0040"},

		// Requested properties.
		{name: "properties it has", sheet: call(main(`ok`), `, 'requested-properties':map{QName('http://www.w3.org/1999/XSL/Transform','supports-namespace-axis'):true(), QName('http://www.w3.org/1999/XSL/Transform','vendor'):'x', QName('urn:x','p'):1}`, `$r?output`), want: "ok"},
		{name: "properties as strings", sheet: call(main(`ok`), `, 'requested-properties':map{QName('http://www.w3.org/1999/XSL/Transform','supports-streaming'):'yes', QName('http://www.w3.org/1999/XSL/Transform','is-schema-aware'):'no'}`, `$r?output`), want: "ok"},
		{name: "a property it has not wanted", sheet: call(main(`ok`), `, 'requested-properties':map{QName('http://www.w3.org/1999/XSL/Transform','supports-dynamic-evaluation'):'no'}`, `$r?output`), code: "FOXT0001"},
		{name: "a property named by a string", sheet: call(main(`ok`), `, 'requested-properties':map{'other':2}`, `$r?output`), code: "FOXT0002"},
		{name: "a property it lacks", sheet: call(main(`ok`), `, 'requested-properties':map{QName('http://www.w3.org/1999/XSL/Transform','supports-namespace-axis'):false()}`, `$r?output`), code: "FOXT0001"},

		// Values go in and come out as they are.
		{name: "parameters", sheet: `<xsl:template match="/" xmlns:p="urn:p"><xsl:variable name="d" select="."/><xsl:variable name="r" select="transform(map{'stylesheet-text':` + params + raw + `, 'stylesheet-params':map{QName('','d'):xs:date('2020-01-02'), QName('urn:p','d'):(1.5, 2), QName('','n'):*}})?output"/><xsl:value-of select="$r[1], $r[2], $r[3], $r[4] is $d"/></xsl:template>`, want: "true 2020-01-02 3.5 true"},
		{name: "a parameter of another type", sheet: call(params, `, 'stylesheet-params':map{QName('urn:p','d'):true()}`, `1`), code: "XTTE0590"},
		{name: "a parameter in no namespace is another one", sheet: call(insInner(`<xsl:param name="p:d" select="'default'"/><xsl:template name="xsl:initial-template"><xsl:value-of select="$p:d"/></xsl:template>`), `, 'stylesheet-params':map{QName('','d'):7}`, `$r?output`), want: "default"},
		{name: "template parameters", sheet: call(tparams, raw+`, 'template-params':map{QName('','a'):map{'x':'X'}}, 'tunnel-params':map{QName('','b'):('b', 1e0)}`, `$r?output`), want: "X 2 true"},
		{name: "a function", sheet: call(fun, raw+`, 'initial-function':QName('urn:p','f'), 'function-params':[(1, 2.5), 'y']`, `$r?output`), want: "2 5 y"},
		{name: "a function without parameters", sheet: call(fun, raw+`, 'initial-function':QName('urn:p','none')`, `$r?output`), want: "none"},
		{name: "a function's map", sheet: call(insInner(`<xsl:output method="json"/><xsl:function name="p:f" visibility="public"><xsl:sequence select="map{'a':(1 to 3)[. = 2]}"/></xsl:function>`), `, 'delivery-format':'serialized', 'initial-function':QName('urn:p','f')`, `$r?output`), want: `{"a":2}`},
		{name: "a function's attribute as a document", sheet: call(insInner(`<xsl:function name="p:f" visibility="public"><xsl:attribute name="a"/></xsl:function>`), `, 'initial-function':QName('urn:p','f')`, `$r?output`), code: "SENR0001"},
		{name: "a function of another arity", sheet: call(fun, raw+`, 'initial-function':QName('urn:p','f'), 'function-params':[1]`, `$r?output`), code: "XTDE0041"},
		{name: "a static parameter", sheet: call(static, raw+`, 'static-params':map{QName('','s'):(xs:date('2020-01-02'), 'it''s', 1.50, 2e0, true(), QName('urn:q','q:n'), map{'k':[1,(2,3)]}?k?2), QName('urn:p','s'):'P'}`, `string-join($r?output, '|')`), want: "2020-01-02|it's|1.5|2|true|q:n|2|3|P"},
		{name: "static parameters keep their types", sheet: call(static, raw+`, 'static-params':map{QName('','s'):[xs:date('2020-01-02'), 2e0, map{1:xs:untypedAtomic('u')}, ()]}`, `$r?output[1] ! (?1 instance of xs:date, ?2 instance of xs:double, ?3(1) instance of xs:untypedAtomic, empty(?4))`), want: "true true true true"},
		{name: "a node as a static parameter", sheet: call(static, `, 'static-params':map{QName('','s'):.}`, `1`), code: "FOXT0002"},
		{name: "a node within an array", sheet: call(static, `, 'static-params':map{QName('','s'):[.]}`, `1`), code: "FOXT0002"},
		{name: "a function within a map", sheet: call(static, `, 'static-params':map{QName('','s'):map{1:abs#1}}`, `1`), code: "FOXT0002"},
		{name: "a map as raw result", sheet: call(main(`<xsl:sequence select="map{'a':1}, 2, [3]"/>`), raw, `$r?output[1]?a, $r?output[2], count($r?output), $r?output[3]?1`), want: "1 2 3 3"},
		{name: "typed and untyped rules", sheet: call(insInner(`<xsl:template match=".[. instance of xs:integer]" as="xs:date"><xsl:sequence select="xs:date('2020-01-02')"/></xsl:template><xsl:template match="."><xsl:attribute name="a" select="."/><xsl:sequence select=". || '!'"/><b/></xsl:template>`), raw+`, 'initial-match-selection':(1,'x')`, `$r?output[1] instance of xs:date, $r?output[2] instance of attribute(a), $r?output[3], name($r?output[4]), count($r?output)`), want: "true true x! b 4"},
		{name: "nodes of a typed template", sheet: call(insInner(`<xsl:template name="xsl:initial-template" as="element()*"><e><f/></e><e/></xsl:template>`), raw, `count(distinct-values($r?output/generate-id())), $r?output[1] &lt;&lt; $r?output[2]`), want: "2 true"},
		{name: "no result", sheet: call(main(``), ``, `map:size($r)`), want: "0"},
		{name: "a global context item", sheet: call(insInner(`<xsl:variable name="g" select="."/><xsl:template match="." mode="#all"><xsl:sequence select="., $g"/></xsl:template>`), raw+`, 'initial-match-selection':(1,2), 'global-context-item':'G'`, `$r?output`), want: "1 G 2 G"},
		{name: "a source that is no node", sheet: call(insInner(`<xsl:variable name="g" select="."/><xsl:template match="."><xsl:sequence select="., $g"/></xsl:template>`), raw+`, 'source-node':5`, `$r?output`), code: "XPTY0004"},
		{name: "an initial mode", sheet: call(insInner(`<xsl:mode name="p:m" visibility="public"/><xsl:template match="." mode="p:m">m</xsl:template>`), `, 'source-node':., 'initial-mode':QName('urn:p','m')`, `$r?output`), want: "m"},

		// How the results are delivered.
		{name: "documents", sheet: call(main(`a<b/>`), ``, `$r?output instance of document-node(), $r?output/b/name()`), want: "true b"},
		{name: "keys", sheet: call(main(`<a/><xsl:result-document href="s.xml"><s/></xsl:result-document>`), `, 'base-output-uri':'http://e.org/d/out.xml'`, `sort(map:keys($r))`), want: "http://e.org/d/out.xml http://e.org/d/s.xml"},
		{name: "a function for each result", sheet: call(main(`<a/><xsl:result-document href="http://e.org/s.xml"><s/></xsl:result-document>`), `, 'post-process':function($k, $v) { $k || '=' || name($v/*) }`, `sort($r?*)`), want: "http://e.org/s.xml=s output=a"},
		{name: "an error in it", sheet: call(main(`<a/>`), `, 'post-process':function($k, $v) { error(QName('urn:e', 'post')) }`, `$r?*`), code: "post"},
		{name: "an error in it for a secondary result", sheet: call(main(`<xsl:result-document href="http://e.org/s.xml"><s/></xsl:result-document>`), `, 'post-process':function($k, $v) { error(QName('urn:e', 'post')) }`, `$r?*`), code: "post"},
		{name: "raw is the default without a tree", sheet: call(sec, `, 'base-output-uri':'http://e.org/'`, `$r('http://e.org/')?k, name($r('http://e.org/two.xml')/*), $r('http://e.org/three')?2`), want: "1 two 2"},

		// Serialization parameters.
		{name: "serialized", sheet: call(ser, `, 'delivery-format':'serialized'`, `starts-with($r?output, '&lt;html>&lt;head>&lt;meta ')`), want: "true"},
		{name: "xml", sheet: call(ser, `, 'delivery-format':'serialized', 'serialization-params':map{'method':'xml', 'omit-xml-declaration':true(), 'encoding':'ISO-8859-1', 'cdata-section-elements':QName('','b'), xs:QName('p:x'):1}`, `$r?output`), want: `<html><head/><b a="1"><![CDATA[é]]>&#945;</b><p/></html>`},
		{name: "a character map", sheet: call(ser, `, 'delivery-format':'serialized', 'serialization-params':map{'method':'xml', 'omit-xml-declaration':true(), 'use-character-maps':map{'é':'[e]', 'α':'[a]'}}`, `$r?output`), want: `<html><head/><b a="1">[e][a]</b><p/></html>`},
		{name: "the default again", sheet: call(insInner(`<xsl:output omit-xml-declaration="yes" standalone="yes" item-separator="," cdata-section-elements="b" use-character-maps="c" encoding="UTF-16"/><xsl:character-map name="c"><xsl:output-character character="x" string="y"/></xsl:character-map><xsl:template name="xsl:initial-template"><a/><b>x</b></xsl:template>`),
			`, 'delivery-format':'serialized', 'serialization-params':map{'item-separator':(), 'standalone':(), 'cdata-section-elements':(), 'use-character-maps':(), 'encoding':(), 'omit-xml-declaration':()}`, `$r?output`), want: `<?xml version="1.0" encoding="UTF-8"?><a/><b>x</b>`},
		{name: "indent with exceptions", sheet: call(main(`<a><b><c/></b><d><e/></d></a>`), `, 'delivery-format':'serialized', 'serialization-params':map{'indent':true(), 'omit-xml-declaration':true(), 'suppress-indentation':[QName('','b')]}`, `contains($r?output, '&lt;b>&lt;c/>&lt;/b>'), contains($r?output, '&lt;d>&lt;e/>&lt;/d>')`), want: "true false"},
		{name: "html of a version", sheet: call(ser, `, 'delivery-format':'serialized', 'serialization-params':map{'html-version':5.0, 'include-content-type':false()}`, `$r?output`), want: `<!DOCTYPE html><html><head></head><b a="1">éα</b><p></p></html>`},
		{name: "json", sheet: call(main(`<xsl:sequence select="map{'k':[1, true()]}"/>`), `, 'delivery-format':'serialized', 'serialization-params':map{'method':'json'}`, `$r?output`), want: `{"k":[1,true]}`},
		{name: "a parameter that is no boolean", sheet: call(ser, `, 'delivery-format':'serialized', 'serialization-params':map{'indent':'yes'}`, `1`), code: "XPTY0004"},
		{name: "two values", sheet: call(ser, `, 'delivery-format':'serialized', 'serialization-params':map{'encoding':('a','b')}`, `1`), code: "XPTY0004"},
		{name: "a character map that is none", sheet: call(ser, `, 'delivery-format':'serialized', 'serialization-params':map{'use-character-maps':1}`, `1`), code: "XPTY0004"},
		{name: "a character map of strings", sheet: call(ser, `, 'delivery-format':'serialized', 'serialization-params':map{'use-character-maps':map{'ab':'c'}}`, `1`), code: "SEPM0016"},
		{name: "a map as xml", sheet: call(main(`<xsl:sequence select="map{'k':1}"/>`), `, 'delivery-format':'serialized', 'serialization-params':map{'method':'xml'}`, `1`), code: "SENR0001"},
		{name: "only for the principal result", sheet: call(main(`<a/><xsl:result-document href="http://e.org/s" omit-xml-declaration="yes"><s/></xsl:result-document>`), `, 'delivery-format':'serialized', 'serialization-params':map{'method':'text'}`, `$r('http://e.org/s'), '|', $r?output`), want: "<s/> | "},
		{name: "an error of serialization", sheet: call(ser, `, 'delivery-format':'serialized', 'serialization-params':map{'method':'xml', 'normalization-form':'odd'}`, `1`), code: "SESU0011"},
	})
}

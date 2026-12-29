package xslt

import (
	"strings"
	"testing"
)

// coreFeat runs sheet, compiled with the optional features f, on src in the
// directory dir. A body is wrapped as in coreRun, the stylesheet's version
// being ver.
func coreFeat(dir, ver, sheet, src string, f Features) (string, error) {
	if !strings.HasPrefix(sheet, "<xsl:stylesheet") && !strings.HasPrefix(sheet, "<xsl:package") {
		if !strings.Contains(sheet, "<xsl:template ") {
			sheet = `<xsl:template match="/">` + sheet + `</xsl:template>`
		}
		sheet = `<xsl:stylesheet version="` + ver + `" ` + specNS + `><xsl:output omit-xml-declaration="yes"/>` + sheet + `</xsl:stylesheet>`
	}
	ss, err := CompileWith(sheet, dir, CompileOptions{Features: &f})
	if err != nil {
		return "", err
	}
	if src == "" {
		src = "<r/>"
	}
	rr, err := ss.TransformEntry(src, Entry{}, dir)
	if err != nil {
		return "", err
	}
	return rr.Output, nil
}

// coreFeatRun runs the cases with the features f.
func coreFeatRun(t *testing.T, dir, ver string, f Features, cases []coreCase) {
	t.Helper()
	for _, c := range cases {
		name := c.name
		if name == "" {
			name = c.body
		}
		got, err := coreFeat(dir, ver, c.body, c.src, f)
		switch {
		case c.code != "":
			if err == nil || !strings.Contains(err.Error(), c.code) {
				t.Errorf("%s: want error %s, got %q, %v", name, c.code, got, err)
			}
		case err != nil:
			t.Errorf("%s: %v", name, err)
		case got != c.want:
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
}

// document(), unparsed entities, stream-available(), key() with a scope,
// copy-of() and snapshot() (XSLT 3.0 §20, §18.5).
func TestCoreFunctions(t *testing.T) {
	dir := t.TempDir()
	specWrite(t, dir, "a.xml", `<!DOCTYPE d [<!ATTLIST s n ID #IMPLIED>]><d><s n="one">1</s><s xml:id="two">2</s><s id="three">3</s></d>`)
	specWrite(t, dir, "b.xml", `<d>b</d>`)
	for name, text := range map[string]string{
		"s1": "\ufeff<?xml version='1.0'?>\n<!--c--><!DOCTYPE r [<!ENTITY e 'x>'>]>\n<r>", "s2": "<?xml version='1.0'", "s3": "<!-- open", "s4": "<!DOCTYPE r [", "s5": "<", "s6": "<1/>", "s7": "text", "s8": "<!DOCTYPE r>",
	} {
		specWrite(t, dir, name, text)
	}
	var many strings.Builder
	many.WriteString(`<r><p id="1">`)
	for i := 0; i < 40; i++ {
		many.WriteString(`<i k="x"/>`)
	}
	many.WriteString(`</p><p id="2"><i k="x"/><i k="y"/></p></r>`)
	doc := func(e string) string { return `<xsl:value-of select="` + e + `"/>` }
	var cases []specCase
	add := func(name, body, src, want, code string) {
		sheet := body
		if !strings.Contains(sheet, "<xsl:template ") {
			sheet = `<xsl:template match="/">` + sheet + `</xsl:template>`
		}
		cases = append(cases, specCase{name: name, sheet: specXML(sheet), src: src, want: want, code: code})
	}
	for _, c := range []coreCase{
		// §20.1: fragments, base nodes, no document twice.
		{body: doc(`document('a.xml')/d/s[1]`), want: "1"},
		{body: doc(`document('a.xml#one')`), want: "1"},
		{body: doc(`document('a.xml#two')`), want: "2"},
		{body: doc(`count(document('a.xml#four'))`), want: "0"},
		{body: doc(`document('a.xml#1x')`), code: "XTDE1160"},
		{body: doc(`count(document('a.xml#element(/1/2)'))`), want: "0"},
		{body: doc(`count(document(('a.xml', 'b.xml', 'a.xml')))`), want: "2"},
		{body: doc(`document('none.xml')`), code: "FODC0002"},
		{body: doc(`count(document(''))`), want: "1"},
		{body: doc(`count(document('#x'))`), want: "0"},
		{body: doc(`document('#1x')`), code: "XTDE1160"},
		{body: doc(`count(document(()))`), want: "0"},
		{body: doc(`document('#z', /r)/name()`), src: `<r><q xml:id="z"/></r>`, want: "q"},
		{body: doc(`count(document('#y', /r))`), src: `<r><q xml:id="z"/></r>`, want: "0"},
		{body: doc(`fn:document('b.xml')`), want: "b"},
		{body: `<xsl:variable name="n" as="element()"><n>b.xml</n></xsl:variable>` + doc(`document('b.xml', $n)`), want: "b"},
		{body: `<xsl:variable name="n" as="attribute()"><xsl:attribute name="n" select="'b.xml'"/></xsl:variable>` + doc(`document('b.xml', $n)`), code: "XTDE1162"},
		{body: `<xsl:variable name="n" as="attribute()"><xsl:attribute name="n" select="'b.xml'"/></xsl:variable>` + doc(`document($n)`), code: "XTDE1162"},
		// §20.4: the prolog alone decides.
		{body: doc(`(1 to 8) ! stream-available('s' || .)`), want: "true false false false false false false false"},
		{body: doc(`stream-available(''), stream-available(()), stream-available('none')`), want: "false false false"},
		// §20.2: the third argument of key().
		{name: "key below a node", body: `<xsl:key name="k" match="i" use="@k"/><xsl:template match="/"><xsl:value-of select="count(key('k', 'x', r/p[1])), count(key('k', 'x', r/p[2])), count(key('k', 'x', .)), count(key('k', 'x', r/p[1]/i[1])), count(key('k', ('x', 'y'), r/p[2]))"/></xsl:template>`, src: many.String(), want: "40 1 41 1 2"},
		{name: "key below a node of another tree", body: `<xsl:key name="k" match="i" use="@k"/><xsl:variable name="t"><p><i k="x"/></p></xsl:variable><xsl:template match="/"><xsl:value-of select="count(key('k', 'x', $t)), count(key('k', 'x', $t/p))"/></xsl:template>`, src: many.String(), want: "1 1"},
		{name: "key in a tree without a document node", body: `<xsl:key name="k" match="i" use="@k"/><xsl:template match="/"><xsl:variable name="t" as="element()"><p/></xsl:variable><xsl:value-of select="key('k', 'x', $t)"/></xsl:template>`, code: "XTDE1270"},
		{name: "key without a context node", body: `<xsl:key name="k" match="i" use="@k"/><xsl:function name="f:k"><xsl:sequence select="key('k', 'x')"/></xsl:function><xsl:template match="/"><xsl:value-of select="f:k()"/></xsl:template>`, code: "XTDE1270"},
		{name: "unknown key", body: doc(`key('none', 'x')`), code: "XTDE1260"},
		{name: "key name with an unbound prefix", body: doc(`key('q:none', 'x')`), code: "XTDE1260"},
		// §18.5: every kind of node can be the root of a snapshot.
		{name: "snapshots", body: `<xsl:for-each select="/r/@a, /r/b, /r/text(), /r/comment(), /r/processing-instruction(), /r/namespace::p, /, 7"><xsl:variable name="s" select="snapshot()"/><xsl:value-of select="if ($s instance of node()) then (name($s), string($s), count($s/ancestor::node()), $s is .) else $s" separator=","/>;</xsl:for-each>`,
			src: `<r a="1" xmlns:p="urn:p"><b>2</b>t<!--c--><?pi v?></r>`, want: `a,1,2,false;b,2,2,false;,t,2,false;,c,2,false;pi,v,2,false;p,urn:p,2,false;,2t,0,false;7;`},
		{name: "snapshot of nodes without a parent", body: `<xsl:variable name="v" as="node()*"><e/><xsl:attribute name="a" select="1"/><xsl:namespace name="n">urn:n</xsl:namespace><xsl:text>x</xsl:text></xsl:variable><xsl:value-of select="$v ! name(snapshot(.)), $v ! count(snapshot(.)/..)" separator=","/>`, want: `e,a,n,,0,0,0,0`},
		{name: "snapshot below an element without a document", body: `<xsl:variable name="v" as="element()"><e p="1"><g><h/></g></e></xsl:variable><xsl:value-of select="snapshot($v/g/h)/ancestor::*/name(), snapshot($v/g/h)/ancestor::e/@p"/>`, want: `e g 1`},
		{name: "copy-of without a context item", body: `<xsl:function name="f:c"><xsl:sequence select="copy-of()"/></xsl:function><xsl:template match="/"><xsl:value-of select="f:c()"/></xsl:template>`, code: "XPDY0002"},
		{name: "copy-of the context item", body: `<xsl:value-of select="(1, 2) ! copy-of(), /r/a/copy-of()"/>`, src: `<r><a>x</a></r>`, want: `1 2 x`},
		{name: "a copy that binds a prefix of its own", body: `<xsl:copy-of select="copy-of(/r/a)"/>`, src: `<r xmlns:p="urn:1" xmlns:q="urn:q"><a xmlns:p="urn:2"/></r>`, want: `<a xmlns:p="urn:2" xmlns:q="urn:q"/>`},
		// §20.7, §20.8.
		{body: doc(`unparsed-entity-uri('e'), unparsed-entity-public-id('e'), unparsed-entity-uri('n', /)`), src: `<!DOCTYPE r [<!NOTATION n SYSTEM "n"><!ENTITY e PUBLIC "pub" "http://x/e.gif" NDATA n>]><r/>`, want: "http://x/e.gif pub "},
		{name: "entities without a context", body: `<xsl:function name="f:u"><xsl:sequence select="unparsed-entity-uri('e')"/></xsl:function><xsl:template match="/"><xsl:value-of select="f:u()"/></xsl:template>`, code: "XPDY0002"},
		{name: "entities without a document", body: `<xsl:variable name="e" as="element()"><e/></xsl:variable><xsl:value-of select="unparsed-entity-public-id('e', $e)"/>`, code: "XTDE1380"},
		// §20.9 and the F&O names of §20.
		{body: doc(`element-available('xsl:if'), element-available('if'), element-available('Q{}if'), element-available('xsl:none'), element-available('xsl:import-schema')`), want: "true false false false false"},
		{body: doc(`element-available('1x')`), code: "XTDE1440"},
		{body: doc(`element-available('q:x')`), code: "XTDE1440"},
		{body: doc(`type-available('xs:integer'), type-available('xs:anyType'), type-available('xs:dateTimeStamp'), type-available('xs:none'), type-available('integer'), type-available('Q{http://www.w3.org/2001/XMLSchema}date')`), want: "true true true false false true"},
		{body: doc(`type-available('1x')`), code: "XTDE1428"},
		{body: doc(`function-available('q:x')`), code: "XTDE1400"},
		{body: doc(`function-available('f:x'), function-available('current'), function-available('key', 3), function-available('key', 4), function-available('map:get'), function-available('Q{http://www.w3.org/2005/xpath-functions/math}pi', 0)`), want: "false true true false true true"},
		{body: doc(`system-property('xsl:none'), system-property('f:version'), system-property('version')`), want: "  "},
		{body: doc(`system-property('1x')`), code: "XTDE1390"},
		{body: doc(`system-property('q:x')`), code: "XTDE1390"},
		{name: "every system property has a value", body: doc(`every $p in available-system-properties() satisfies system-property('Q{' || namespace-uri-from-QName($p) || '}' || local-name-from-QName($p)) ne ''`), want: "true"},
		{body: doc(`function-lookup(xs:QName('fn:system-property'), 1)('xsl:version'), exists(function-lookup(xs:QName('fn:current'), 1)), exists(function-lookup(xs:QName('fn:document'), 1))`), want: "3.0 false false"},
		{body: doc(`current-output-uri()`), want: ""},
		// 20.4.1: current() inside a predicate.
		{name: "current()", body: `<xsl:for-each select="/r/a"><xsl:value-of select="count(/r/a[. = current()])"/></xsl:for-each>`, src: `<r><a>1</a><a>1</a><a>2</a></r>`, want: "221"},
		{name: "current() of an atomic value", body: `<xsl:for-each select="1, 2"><xsl:value-of select="current() + 1, current() instance of xs:integer"/>;</xsl:for-each>`, want: "2 true;3 true;"},
	} {
		name := c.name
		if name == "" {
			name = c.body
		}
		add(name, c.body, c.src, c.want, c.code)
	}
	specRunAll(t, dir, cases)
}

// The value of a stylesheet function (§10.3): what its body returns, in each
// form of body.
func TestCoreFunctionBodies(t *testing.T) {
	fn := func(attrs, body, call string) string {
		return `<xsl:function name="f:x" ` + attrs + `>` + body + `</xsl:function><xsl:template match="/">` + call + `</xsl:template>`
	}
	show := `<xsl:value-of select="f:x()"/>`
	coreRun(t, []coreCase{
		{name: "empty body", body: fn(``, ``, `<xsl:value-of select="count(f:x())"/>`), want: "0"},
		{name: "variable alone", body: fn(``, `<xsl:variable name="v" select="1"/>`, `<xsl:value-of select="count(f:x())"/>`), want: "0"},
		{name: "text", body: fn(``, `12`, show), want: "12"},
		{name: "text, converted", body: fn(`as="xs:integer"`, `12`, `<xsl:value-of select="f:x() + 1"/>`), want: "13"},
		{name: "text for a node type", body: fn(`as="text()"`, `12`, `<xsl:value-of select="f:x() instance of text()"/>`), want: "true"},
		{name: "value-of with a separator", body: fn(``, `<xsl:value-of select="1, 2" separator="-"/>`, show), want: "1-2"},
		{name: "value-of", body: fn(``, `<xsl:value-of select="1, 2"/>`, show), want: "1 2"},
		{name: "value-of converted", body: fn(`as="xs:integer"`, `<xsl:value-of select="4"/>`, `<xsl:value-of select="f:x() + 1"/>`), want: "5"},
		{name: "value-of a node", body: fn(`as="text()"`, `<xsl:value-of select="4"/>`, `<xsl:value-of select="f:x() instance of text(), f:x()"/>`), want: "true 4"},
		{name: "value-of content", body: fn(``, `<xsl:value-of>a<xsl:sequence select="1"/></xsl:value-of>`, show), want: "a1"},
		{name: "value-of a map", body: fn(``, `<xsl:value-of select="1, map{}"/>`, show), code: "FOTY0013"},
		{name: "value-of, error in the separator", body: fn(``, `<xsl:value-of select="1, 2" separator="{1 idiv 0}"/>`, show), code: "FOAR0001"},
		{name: "value-of, error in the selection", body: fn(``, `<xsl:value-of select="1 idiv 0"/>`, show), code: "FOAR0001"},
		{name: "xsl:evaluate", body: fn(``, `<xsl:evaluate xpath="'1 to 3'"/>`, `<xsl:value-of select="count(f:x()), f:x()[2] instance of xs:integer"/>`), want: "3 true"},
		{name: "perform-sort of atomic values", body: fn(``, `<xsl:perform-sort select="3, 1, 2"><xsl:sort/></xsl:perform-sort>`, `<xsl:value-of select="f:x(), f:x() ! (. instance of xs:integer)"/>`), want: "1 2 3 true true true"},
		{name: "perform-sort of nodes", body: `<xsl:function name="f:x"><xsl:param name="n"/><xsl:perform-sort select="$n"><xsl:sort select="." order="descending"/></xsl:perform-sort></xsl:function><xsl:template match="/"><xsl:value-of select="f:x(/r/a), f:x(/r/a)[1] is /r/a[2]"/></xsl:template>`, src: `<r><a>1</a><a>2</a></r>`, want: "2 1 true"},
		{name: "perform-sort without items", body: fn(``, `<xsl:perform-sort select="()"><xsl:sort/></xsl:perform-sort>`, `<xsl:value-of select="count(f:x())"/>`), want: "0"},
		{name: "perform-sort, error in the selection", body: fn(``, `<xsl:perform-sort select="1 idiv 0"><xsl:sort/></xsl:perform-sort>`, show), code: "FOAR0001"},
		{name: "perform-sort, error in the key", body: fn(``, `<xsl:perform-sort select="1, 2"><xsl:sort select="1 idiv 0"/></xsl:perform-sort>`, show), code: "FOAR0001"},
		{name: "where-populated", body: fn(`as="element()?"`, `<xsl:where-populated><e/></xsl:where-populated>`, `<xsl:value-of select="count(f:x())"/>`), want: "0"},
		{name: "where-populated, populated", body: fn(`as="element()?"`, `<xsl:where-populated><e>1</e></xsl:where-populated>`, `<xsl:copy-of select="f:x()"/>`), want: "<e>1</e>"},
		{name: "where-populated, nothing for a required result", body: fn(`as="element()"`, `<xsl:where-populated><e/></xsl:where-populated>`, show), code: "XTTE0780"},
		{name: "where-populated, error", body: fn(``, `<xsl:where-populated><e><xsl:value-of select="1 idiv 0"/></e></xsl:where-populated>`, show), code: "FOAR0001"},
		{name: "a boolean from xsl:try", body: fn(``, `<xsl:try select="false()"><xsl:catch/></xsl:try>`, `<xsl:value-of select="if (f:x()) then 1 else 2"/>`), want: "2"},
		{name: "a map from xsl:try", body: fn(``, `<xsl:try select="map{'a': 1}"><xsl:catch/></xsl:try>`, `<xsl:value-of select="f:x()?a"/>`), want: "1"},
		{name: "attribute", body: fn(``, `<xsl:attribute name="a" select="1"/>`, `<e><xsl:sequence select="f:x()"/></e>`), want: `<e a="1"/>`},
		{name: "text node by reference", body: `<xsl:function name="f:x"><xsl:param name="n"/><xsl:for-each select="$n"><xsl:sequence select="text()"/></xsl:for-each></xsl:function><xsl:template match="/"><xsl:value-of select="f:x(/r/a) is /r/a/text()"/></xsl:template>`, src: `<r><a>1</a></r>`, want: "true"},
		// XPath 3.1 §3.1.5: a call to a function nobody declares.
		{name: "wrong number of arguments", body: `<xsl:value-of select="document()"/>`, code: "XPST0017"},
		{name: "a function under the prefix of its namespace", body: `<xsl:value-of xmlns:g="http://www.w3.org/2005/xpath-functions" select="g:system-property('xsl:version'), g:count(g:document(''))"/>`, want: "3.0 1"},
	})
}

// XSLT 1.0 compatible processing (§3.9.1): what keeps the first item only,
// and what compares as text.
func TestCoreBackwardsCompatible(t *testing.T) {
	const src = `<r><a k="1">x</a><a k="2">y</a></r>`
	f := Features{BackwardsCompatible: true}
	coreFeatRun(t, "", "1.0", f, []coreCase{
		{body: `<e a="{r/a}" b="{(3, 4)}"/>`, src: src, want: `<e a="x" b="3"/>`},
		{body: `<xsl:value-of select="r/a"/>;<xsl:value-of select="(3, 4)"/>;<xsl:value-of select="r/a" separator=","/>`, src: src, want: `x;3;x,y`},
		{body: `<xsl:for-each select="r/a"><xsl:sort select="(-position(), 'z')" data-type="number"/><xsl:value-of select="."/></xsl:for-each>`, src: src, want: `yx`},
		{body: `<xsl:key name="k" match="a" use="@k"/><xsl:template match="/"><xsl:value-of select="key('k', 2)"/></xsl:template>`, src: src, want: `y`},
		{body: `<xsl:function name="f:x"><xsl:param name="n"/><xsl:value-of select="$n/a"/></xsl:function><xsl:template match="/"><xsl:value-of select="f:x(r)"/></xsl:template>`, src: src, want: `x`},
		{body: `<xsl:template match="/"><xsl:call-template name="t"><xsl:with-param name="none" select="1"/></xsl:call-template></xsl:template><xsl:template name="t"><ok/></xsl:template>`, src: src, want: `<ok/>`},
		{body: `<xsl:value-of select="system-property('xsl:supports-backwards-compatibility')"/>`, want: `yes`},
		// An expression of a later version in a 1.0 stylesheet, and the
		// other way round.
		{body: `<e a="{r/a}" xsl:version="3.0"/>`, src: src, want: `<e a="x y"/>`},
		{body: `<xsl:evaluate xpath="'r/a = 1 or 1 + ''x'' != 2'" context-item="."/>`, src: src, want: `true`},
		// Serialization (XSLT 3.0 §26.1 with 1.0): the xhtml method is not chosen.
		{name: "xhtml result", body: `<html xmlns="http://www.w3.org/1999/xhtml"><br/></html>`, want: `<html xmlns="http://www.w3.org/1999/xhtml"><br/></html>`},
		// XTDE1425: an extension function that is not there fails when called.
		{body: `<xsl:value-of select="q:x(1)" xmlns:q="urn:q"/>`, code: "XTDE1425"},
	}[:5])
	coreFeatRun(t, "", "1.0", f, []coreCase{
		{body: `<xsl:template match="/"><xsl:call-template name="t"><xsl:with-param name="none" select="1"/></xsl:call-template></xsl:template><xsl:template name="t"><ok/></xsl:template>`, src: src, want: `<ok/>`},
		{body: `<xsl:value-of select="system-property('xsl:supports-backwards-compatibility')"/>`, want: `yes`},
		{body: `<e a="{r/a}" xsl:version="3.0"/>`, src: src, want: `<e a="x y"/>`},
		{name: "xhtml result", body: `<html xmlns="http://www.w3.org/1999/xhtml"><br/></html>`, want: `<html xmlns="http://www.w3.org/1999/xhtml"><br/></html>`},
		{body: `<xsl:value-of select="q:x(1)" xmlns:q="urn:q"/>`, code: "XTDE1425"},
	})
	// Without the feature a template of version 1.0 is refused when it runs.
	coreFeatRun(t, "", "3.0", Features{}, []coreCase{
		{body: `<xsl:template match="/" version="1.0"><ok/></xsl:template>`, code: "XTDE0160"},
		{body: `<xsl:template match="/"><xsl:call-template name="t"/></xsl:template><xsl:template name="t" version="1.0"><ok/></xsl:template>`, code: "XTDE0160"},
		{body: `<xsl:template match="/"><ok/></xsl:template><xsl:template name="t" version="1.0"/>`, want: `<ok/>`},
	})
}

// The target of xsl:evaluate is never in XPath 1.0 compatibility mode
// (§10.4.1), whatever the instruction around it is processed with.
func TestCoreEvaluateIsNot10(t *testing.T) {
	bc := Features{BackwardsCompatible: true}
	coreFeatRun(t, "", "1.0", bc, []coreCase{
		{body: `<xsl:value-of select="'1' + '1'"/>`, want: "2"},
		{body: `<xsl:evaluate xpath="'&quot;1&quot; + &quot;1&quot;'"/>`, code: "XPTY0004"},
		{body: `<xsl:evaluate xpath="'&quot;1&quot; + &quot;1&quot;'" schema-aware="yes" base-uri="urn:x"/>`, code: "XPTY0004"},
		{body: `<xsl:evaluate xpath="'1 + 1'"/>`, want: "2"},
	})
}

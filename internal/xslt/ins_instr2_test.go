package xslt

import (
	"strings"
	"testing"
)

// TestInsAccumulators: xsl:accumulator and its functions (XSLT 3.0 §18.2).
func TestInsAccumulators(t *testing.T) {
	acc := func(attrs, rules, body string) string {
		return `<xsl:accumulator name="a" initial-value="0" ` + attrs + `>` + rules + `</xsl:accumulator><xsl:mode use-accumulators="#all"/>` + insOne(body)
	}
	const after = `<xsl:value-of select="accumulator-after('a')"/>`
	const src = `<d><e k="1"/><e k="2"/><f/></d>`
	dir := t.TempDir()
	specWrite(t, dir, "low.xsl", `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:accumulator name="a" initial-value="0"><xsl:accumulator-rule match="e" select="-1"/></xsl:accumulator></xsl:stylesheet>`)
	specWrite(t, dir, "d.xml", src)
	insEnv{dir: dir}.check(t, []insCase{
		{"start and end", acc(``, `<xsl:accumulator-rule match="e" select="$value + 1"/><xsl:accumulator-rule match="d" phase="end" select="$value * 10"/>`, after), src, "20", ""},
		{"typed", acc(`as="xs:string"`, `<xsl:accumulator-rule match="e" select="@k"/>`, after), src, "", "XPTY0004"},
		{"body: a sequence", acc(``, `<xsl:accumulator-rule match="e"><xsl:sequence select="$value + @k"/></xsl:accumulator-rule>`, after), src, "3", ""},
		{"body: a choice", acc(``, `<xsl:accumulator-rule match="e"><xsl:choose><xsl:when test="@k = 1"><xsl:sequence select="$value + 5"/></xsl:when><xsl:otherwise><xsl:sequence select="$value + 7"/></xsl:otherwise></xsl:choose></xsl:accumulator-rule>`, after), src, "12", ""},
		{"body: a choice of nothing", acc(``, `<xsl:accumulator-rule match="e"><xsl:choose><xsl:when test="@k = 1"><xsl:sequence select="$value + 5"/></xsl:when></xsl:choose></xsl:accumulator-rule>`, `<xsl:value-of select="count(accumulator-after('a'))"/>`), src, "0", ""},
		{"body: a condition", acc(``, `<xsl:accumulator-rule match="e"><xsl:if test="@k = 1"><xsl:sequence select="$value + 5"/></xsl:if></xsl:accumulator-rule>`, `<xsl:value-of select="d/e[1]/accumulator-after('a'), count(accumulator-after('a'))"/>`), src, "5 0", ""},
		{"body: text", acc(``, `<xsl:accumulator-rule match="e"><xsl:value-of select="$value || @k"/></xsl:accumulator-rule>`, after), src, "012", ""},
		{"body: text in branches", acc(``, `<xsl:accumulator-rule match="e[@k = 1]"><xsl:if test="1">x</xsl:if></xsl:accumulator-rule><xsl:accumulator-rule match="e[@k = 2]"><xsl:choose><xsl:when test="1"><xsl:value-of select="$value"/>y</xsl:when></xsl:choose></xsl:accumulator-rule><xsl:accumulator-rule match="f"><xsl:choose><xsl:when test="0"/><xsl:otherwise><xsl:value-of select="$value"/>z</xsl:otherwise></xsl:choose></xsl:accumulator-rule>`, after), src, "xyz", ""},
		{"body: a map", acc(``, `<xsl:accumulator-rule match="e"><xsl:sequence><xsl:map><xsl:map-entry key="1" select="string(@k)"/></xsl:map></xsl:sequence></xsl:accumulator-rule>`, `<xsl:value-of select="accumulator-after('a')(1)"/>`), src, "2", ""},
		{"body: nothing", acc(``, `<xsl:accumulator-rule match="e"/>`, `<xsl:value-of select="count(accumulator-after('a'))"/>`), src, "0", ""},
		{"the importing module's declaration wins", `<xsl:import href="low.xsl"/>` + acc(``, `<xsl:accumulator-rule match="e" select="$value + 1"/>`, after), src, "2", ""},
		{"two declarations", acc(``, `<xsl:accumulator-rule match="e" select="1"/>`, after) + `<xsl:accumulator name="a" initial-value="0"><xsl:accumulator-rule match="e" select="1"/></xsl:accumulator>`, src, "", "XTSE3350"},
		{"no name", `<xsl:accumulator initial-value="0"><xsl:accumulator-rule match="e" select="1"/></xsl:accumulator>`, "", "", "XTSE0010"},
		{"no rule", acc("", "", ""), "", "", "XTSE0010"},
		{"no match", acc("", `<xsl:accumulator-rule select="1"/>`, ""), "", "", "XTSE0010"},
		{"as is no type", acc(`as="xs:none"`, `<xsl:accumulator-rule match="e" select="1"/>`, ""), "", "", "XPST0051"},
		{"match is no pattern", acc("", `<xsl:accumulator-rule match="1 +" select="1"/>`, ""), "", "", "XTSE0340"},
		{"current-group() in match", acc("", `<xsl:accumulator-rule match="e[current-group()]" select="1"/>`, ""), "", "", "XTSE1060"},
		{"$value in match", acc("", `<xsl:accumulator-rule match="e[$ value = 1]" select="1"/>`, ""), "", "", "XPST0008"},
		{"$value in a string and in a comment of match", acc("", `<xsl:accumulator-rule match="e[@k = ('$value', '1') (: $value (: $value :) :)]" select="$value + 1"/>`, after), src, "1", ""},
		{"phase", acc("", `<xsl:accumulator-rule match="e" phase="middle" select="1"/>`, ""), "", "", "XTSE0020"},
		{"streamable", acc(`streamable="No"`, `<xsl:accumulator-rule match="e" select="1"/>`, ""), "", "", "XTSE0020"},
		{"unknown accumulator", insOne(`<xsl:value-of select="accumulator-before('zz')"/>`), "", "", "XTDE3340"},
		{"at an attribute", acc("", `<xsl:accumulator-rule match="e" select="1"/>`, `<xsl:value-of select="d/e[1]/@k/accumulator-before('a')"/>`), src, "", "XTTE3360"},
		{"at a value", acc("", `<xsl:accumulator-rule match="e" select="1"/>`, `<xsl:value-of select="(1, 2)!accumulator-before('a')"/>`), src, "", "XTTE3360"},
		{"no context item", `<xsl:function name="f:a"><xsl:sequence select="accumulator-before('a')"/></xsl:function>` + acc("", `<xsl:accumulator-rule match="e" select="1"/>`, `<xsl:value-of select="f:a()"/>`), src, "", "XTDE3350"},
		{"defined by itself", acc("", `<xsl:accumulator-rule match="e" select="accumulator-before('a')"/>`, after), src, "", "XTDE3400"},
		{"two defined by each other", `<xsl:accumulator name="b" initial-value="0"><xsl:accumulator-rule match="e" select="accumulator-before('a')"/></xsl:accumulator>` + acc("", `<xsl:accumulator-rule match="e" select="accumulator-before('b')"/>`, after), src, "", "XTDE3400"},
		{"not streamable, document streamed", acc("", `<xsl:accumulator-rule match="e" select="1"/>`, `<xsl:source-document href="d.xml" streamable="yes" use-accumulators="a"><xsl:value-of select="accumulator-after('a')"/></xsl:source-document>`), src, "", "XTDE3362"},
		{"not applicable", acc("", `<xsl:accumulator-rule match="e" select="1"/>`, `<xsl:source-document href="d.xml"><xsl:value-of select="accumulator-after('a')"/></xsl:source-document>`), src, "", "XTDE3362"},
		{"tree of the stylesheet", acc("", `<xsl:accumulator-rule match="e" select="$value + 1"/>`, `<xsl:variable name="v"><e/><e/><e/></xsl:variable><xsl:value-of select="$v/accumulator-after('a')"/>`), src, "3", ""},
	})
}

// TestInsEvaluate: xsl:evaluate (XSLT 3.0 §10.4).
func TestInsEvaluate(t *testing.T) {
	ev := func(attrs, content string) string {
		return insOne(`<xsl:for-each select="1 to 2"><xsl:evaluate ` + attrs + `>` + content + `</xsl:evaluate>;</xsl:for-each>`)
	}
	insEnv{}.check(t, []insCase{
		{"value", ev(`xpath="'1 + 1'"`, ""), "", "2;2;", ""},
		{"context item", ev(`xpath="'. * 2'" context-item="."`, ""), "", "2;4;", ""},
		{"no context item", ev(`xpath="'.'"`, ""), "", "", "XPDY0002"},
		{"empty context item", ev(`xpath="'.'" context-item="()"`, ""), "", "", "XPDY0002"},
		{"two context items", ev(`xpath="'.'" context-item="1, 2"`, ""), "", "", "XTTE3210"},
		{"context item a map", ev(`xpath="'?a'" context-item="map{'a': 5}"`, ""), "", "5;5;", ""},
		{"parameters", ev(`xpath="'$x + $f:y'" with-params="map{xs:QName('f:y'): 1}"`, `<xsl:with-param name="x" select=". * 10"/>`), "", "11;21;", ""},
		{"with-params no map", ev(`xpath="'1'" with-params="1"`, ``), "", "", "XTTE3165"},
		{"with-params, a string as key", ev(`xpath="'1'" with-params="map{'x': 1}"`, ``), "", "", "XTTE3165"},
		{"as", ev(`xpath="'1, 2'" as="xs:string"`, ``), "", "", "XPTY0004"},
		{"as is no type", ev(`xpath="'1, 2'" as="xs:none"`, ``), "", "", "XPST0051"},
		{"syntax error", ev(`xpath="'1 +'"`, ``), "", "", "XTDE3160"},
		{"unknown variable", ev(`xpath="'$zz'"`, ``), "", "", "XTDE3160"},
		{"unknown function", ev(`xpath="'f:zz()'"`, ``), "", "", "XTDE3160"},
		{"private function", `<xsl:function name="f:p" visibility="private"><xsl:sequence select="1"/></xsl:function>` + ev(`xpath="'f:p()'"`, ``), "", "", "XTDE3160"},
		{"public function", `<xsl:function name="f:p" visibility="public"><xsl:sequence select="1"/></xsl:function>` + ev(`xpath="'f:p()'"`, ``), "", "1;1;", ""},
		{"schema-aware, no schema", ev(`xpath="'xs:integer(7)'" schema-aware="yes"`, ``), "", "7;7;", ""},
		{"namespace-context", `<xsl:template match="/"><xsl:evaluate xpath="'count(q:e), count(e)'" context-item="*" namespace-context="*"/></xsl:template>`, `<d xmlns="urn:d" xmlns:q="urn:q"><q:e/><e/><e/></d>`, "1 2", ""},
		{"two namespace-contexts", `<xsl:variable name="n" select="/, /*"/>` + ev(`xpath="'1'" namespace-context="$n"`, ``), "", "", "XTTE3170"},
		{"base-uri", ev(`xpath="'static-base-uri()'" base-uri="http://e.org/{.}"`, ``), "", "http://e.org/1;http://e.org/2;", ""},
		{"attribute", specXML(insOne(`<a><xsl:evaluate xpath="'@k'" context-item="*"/></a>`)), `<d k="5"/>`, `<a k="5"/>`, ""},
		{"fallback is ignored", ev(`xpath="'1'"`, `<xsl:fallback>9</xsl:fallback>`), "", "1;1;", ""},
	})
}

// TestInsSourceDocument: xsl:source-document (XSLT 3.0 §18.1).
func TestInsSourceDocument(t *testing.T) {
	dir := t.TempDir()
	specWrite(t, dir, "d.xml", `<!DOCTYPE d [<!ATTLIST p id ID #IMPLIED>]><d><p id="one">1</p><p id="two">2</p></d>`)
	sd := func(attrs, body string) string {
		return insOne(`<xsl:source-document ` + attrs + `>` + body + `</xsl:source-document>`)
	}
	insEnv{dir: dir}.check(t, []insCase{
		{"document", sd(`href="d.xml"`, `<xsl:value-of select="count(d/p)"/>`), "", "2", ""},
		{"streamed", sd(`href="d.xml" streamable="yes"`, `<xsl:value-of select="count(d/p)"/>`), "", "2", ""},
		{"not there", sd(`href="zz.xml"`, `1`), "", "", "FODC0002"},
		{"not there, streamed", sd(`href="zz.xml" streamable="yes"`, `1`), "", "", "FODC0002"},
		{"no href", sd(``, `1`), "", "", "XTSE0010"},
		{"fragment", sd(`href="d.xml#two"`, `<xsl:value-of select="."/>`), "", "2", ""},
		{"fragment that is no ID", sd(`href="d.xml#three"`, `<xsl:value-of select="."/>`), "", "", "FODC0002"},
		{"empty fragment", sd(`href="d.xml#"`, `<xsl:value-of select="count(d/p)"/>`), "", "2", ""},
		{"no current group in a streamed document's templates", sd(`href="d.xml" streamable="yes"`, `<xsl:for-each-group select="d/p" group-adjacent="1"><xsl:call-template name="t"/></xsl:for-each-group>`) + `<xsl:template name="t"><xsl:value-of select="current-grouping-key()"/></xsl:template>`, "", "", "XTDE1071"},
	})
	// validation and type name a schema type, which needs a schema-aware
	// processor (§25.4).
	sch := insSchema(`<xs:element name="d"><xs:complexType><xs:sequence><xs:element name="p" maxOccurs="2"><xs:complexType><xs:simpleContent><xs:extension base="xs:integer"><xs:attribute name="id" type="xs:ID"/></xs:extension></xs:simpleContent></xs:complexType></xs:element></xs:sequence></xs:complexType></xs:element><xs:complexType name="none"/>`)
	env := insEnv{dir: dir, feat: Features{SchemaAware: true}}
	env.check(t, []insCase{
		{"strict", sch + sd(`href="d.xml" validation="strict"`, `<xsl:value-of select="sum(d/p), d/p[1] instance of element(p, xs:integer), d/p[1]/data() instance of xs:integer"/>`), "", "3 true true", ""},
		{"strict, streamed", sch + sd(`href="d.xml" validation="strict" streamable="yes"`, `<xsl:value-of select="d/p[1]/data() instance of xs:integer"/>`), "", "true", ""},
		{"lax, streamed", sch + sd(`href="d.xml" validation="lax" streamable="yes"`, `<xsl:value-of select="d/p[1]/data() instance of xs:integer"/>`), "", "true", ""},
		{"type, streamed", sch + sd(`href="d.xml" type="none" streamable="yes"`, `1`), "", "", "XTTE15"},
	})
}

// TestInsResultDocument: xsl:result-document (XSLT 3.0 §25.1).
func TestInsResultDocument(t *testing.T) {
	dir := t.TempDir()
	specWrite(t, dir, "bad.xml", `<o:serialization-parameters xmlns:o="http://www.w3.org/2010/xslt-xquery-serialization"><o:indent value="perhaps"/></o:serialization-parameters>`)
	specWrite(t, dir, "good.xml", `<o:serialization-parameters xmlns:o="http://www.w3.org/2010/xslt-xquery-serialization"><o:omit-xml-declaration value="yes"/></o:serialization-parameters>`)
	rd := func(attrs, body string) string {
		if !strings.Contains(attrs, "method=") {
			attrs += ` method="xml"`
		}
		return insOne(`<xsl:result-document href="o" ` + attrs + `>` + body + `</xsl:result-document>`)
	}
	env := insEnv{dir: dir, entry: Entry{BaseOutputURI: "http://e.org/out/main"}}
	for _, c := range []insCase{
		{"output-version", rd(`output-version="1.1"`, `<a/>`), "", `<?xml version="1.1" encoding="UTF-8"?><a/>`, ""},
		{"encoding", rd(`encoding="ISO-8859-1"`, `<a>é€</a>`), "", `<?xml version="1.0" encoding="ISO-8859-1"?><a>é&#8364;</a>`, ""},
		{"empty encoding, computed", rd(`encoding="{''}"`, `<a/>`), "", `<?xml version="1.0" encoding="UTF-8"?><a/>`, ""},
		{"parameter document", rd(`parameter-document="good.xml"`, `<a/>`), "", `<a/>`, ""},
		{"invalid parameter document", rd(`parameter-document="bad.xml"`, `<a/>`), "", "", "SEPM0017"},
		{"no Name", rd(`omit-xml-declaration="yes"`, `<xsl:value-of select="1"/>`), "", "1", ""},
		{"standalone and no document", rd(`standalone="yes"`, `<a/><b/>`), "", "", "SEPM0004"},
		{"json", rd(`method="json"`, `<xsl:sequence select="map{'a': [1, 2]}"/>`), "", `{"a":[1,2]}`, ""},
		{"json of two items", rd(`method="json"`, `<xsl:sequence select="1, 2"/>`), "", "", "SERE0023"},
		{"adaptive", rd(`method="adaptive"`, `<xsl:sequence select="1, 'a', true()"/>`), "", "1\n\"a\"\ntrue()", ""},
		{"a map as xml", rd(``, `<xsl:sequence select="map{}"/>`), "", "", "SENR0001"},
		{"control character", rd(``, `<a><xsl:value-of select="parse-json('&quot;\u0001&quot;', map{'escape': false(), 'fallback': function($s) {codepoints-to-string(65)}})"/></a>`), "", `<?xml version="1.0" encoding="UTF-8"?><a>A</a>`, ""},
	} {
		rr, err := env.run(c.sheet, c.src)
		switch {
		case c.code != "":
			if err == nil || !strings.Contains(err.Error(), c.code) {
				t.Errorf("%s: want error %s, got %v", c.name, c.code, err)
			}
		case err != nil || len(rr.Secondary) != 1:
			t.Errorf("%s: %v", c.name, err)
		case rr.Secondary[0].Content != c.want || rr.Secondary[0].Href != "http://e.org/out/o" && rr.Secondary[0].Href != "o":
			t.Errorf("%s: %s\n got %q\nwant %q", c.name, rr.Secondary[0].Href, rr.Secondary[0].Content, c.want)
		}
	}
	env.check(t, []insCase{
		{"the URI of an empty href", insOne(`<xsl:result-document href=""><xsl:value-of select="current-output-uri()"/></xsl:result-document>`), "", "http://e.org/out/main", ""},
		{"two results of one URI", insOne(`<xsl:result-document href="a">1</xsl:result-document><xsl:result-document href="a">1</xsl:result-document>`), "", "", "XTDE1490"},
	})
	sch := insSchema(`<xs:element name="n" type="xs:integer"/>`)
	senv := insEnv{dir: dir, feat: Features{SchemaAware: true}}
	senv.check(t, []insCase{
		{"valid", sch + rd(`validation="strict"`, `<n>1</n>`), "", "", ""},
		{"invalid", sch + rd(`validation="strict"`, `<n>x</n>`), "", "", "XTTE1510"},
	})
}

// TestInsForwardsCompatible: unknown instructions (XSLT 3.0 §3.10, §24.2) and
// the 1.0 behavior (§3.9).
func TestInsForwardsCompatible(t *testing.T) {
	ext := func(body string) string {
		return insOne(`<x:do xmlns:x="urn:x" xsl:extension-element-prefixes="x">` + body + `</x:do>`)
	}
	insEnv{}.check(t, []insCase{
		{"unknown instruction with fallbacks", `<xsl:template match="/" version="4.0"><xsl:nonesuch>x<xsl:fallback>a</xsl:fallback><b/><xsl:fallback>b</xsl:fallback></xsl:nonesuch></xsl:template>`, "", "ab", ""},
		{"unknown instruction without", `<xsl:template match="/" version="4.0"><xsl:nonesuch/></xsl:template>`, "", "", "XTSE0010"},
		{"unknown instruction, version 3.0", insOne(`<xsl:nonesuch><xsl:fallback>a</xsl:fallback></xsl:nonesuch>`), "", "", "XTSE0010"},
		{"error in the fallback", `<xsl:template match="/" version="4.0"><xsl:nonesuch><xsl:fallback><xsl:value-of select="1 +"/></xsl:fallback></xsl:nonesuch></xsl:template>`, "", "", "XPST0003"},
		{"extension instruction with fallbacks", ext(`<y/>x<xsl:fallback>a</xsl:fallback><xsl:fallback>b</xsl:fallback>`), "", "ab", ""},
		{"extension instruction without", ext(``), "", "", "XTDE1450"},
		{"extension instruction not reached", insOne(`<xsl:if test="0"><x:do xmlns:x="urn:x" xsl:extension-element-prefixes="x"/></xsl:if>1`), "", "1", ""},
		{"error in the fallback of an extension", ext(`<xsl:fallback><xsl:value-of select="1 +"/></xsl:fallback>`), "", "", "XPST0003"},
	})
	insEnv{feat: Features{BackwardsCompatible: true}}.check(t, []insCase{
		// §3.9.1: value-of takes the first item only, arithmetic is on doubles.
		{"1.0", insOne(`<xsl:value-of select="1, 2" version="1.0"/>|<e xsl:version="1.0"><xsl:value-of select="'a' + 1"/></e>|<xsl:value-of select="1, 2"/>`), "", "1|NaN|1 2", ""},
	})
}

// TestInsRest: rows for instructions with a table of their own elsewhere.
func TestInsRest(t *testing.T) {
	dir := t.TempDir()
	specWrite(t, dir, "imp.xsl", `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:template match="e"><xsl:param name="p"/>[imp <xsl:value-of select="."/>]</xsl:template></xsl:stylesheet>`)
	insEnv{dir: dir}.check(t, []insCase{
		// xsl:apply-imports skips the rules of its own module (§6.7).
		{"apply-imports", `<xsl:import href="imp.xsl"/>` + insOne(`<xsl:apply-templates select="//e"/>`) + `<xsl:template match="e" priority="2">2<xsl:apply-imports/></xsl:template><xsl:template match="e" priority="1">1</xsl:template>`, "<d><e>x</e></d>", "2[imp x]", ""},
		{"apply-imports with an error in a parameter", `<xsl:import href="imp.xsl"/>` + insOne(`<xsl:apply-templates select="//e"/>`) + `<xsl:template match="e"><xsl:apply-imports><xsl:with-param name="p" select="xs:integer(.)"/></xsl:apply-imports></xsl:template>`, "<d><e>x</e></d>", "", "FORG0001"},
		{"perform-sort of nodes", insOne(`<xsl:perform-sort select="//e"><xsl:sort select="."/></xsl:perform-sort>`), "<d><e>b</e><e>a</e></d>", "ab", ""},
		{"perform-sort of nodes and values", insOne(`<xsl:perform-sort select="//e, 'aa'"><xsl:sort select="string(.)"/></xsl:perform-sort>`), "<d><e>b</e><e>a</e></d>", "aaab", ""},
		{"key of a map entry of two values", insOne(`<xsl:map><xsl:map-entry key="1, 2" select="1"/></xsl:map>`), "", "", "XPTY0004"},
		{"key of a map entry a function", insOne(`<xsl:map><xsl:map-entry key="upper-case#1" select="1"/></xsl:map>`), "", "", "FOTY0013"},
		{"group-starting-with a value", insOne(`<xsl:for-each-group select="1 to 5" group-starting-with=".[. mod 2 = 1]">[<xsl:value-of select="current-group()"/>]</xsl:for-each-group>`), "", "[1 2][3 4][5]", ""},
		{"composite key under a collation", insOne(`<xsl:for-each-group select="'a', 'B', 'A', 'b', 'c'" group-by="1, ." composite="yes" collation="http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive">[<xsl:value-of select="current-group()"/>]</xsl:for-each-group>`), "", "[a A][B b][c]", ""},
		{"keys that compare with nothing else", insOne(`<xsl:for-each-group select="1 to 5" group-by="(xs:QName('f:a'), xs:hexBinary('0A'), xs:QName('f:a'), xs:date('2001-01-01'), xs:base64Binary('Cg=='))[current()]">[<xsl:value-of select="current-group()"/>]</xsl:for-each-group>`), "", "[1 3][2][4][5]", ""},
		{"extension element in a choice", insOne(`<xsl:iterate select="1 to 3"><x/><xsl:choose><xsl:when test=". = 2"><xsl:try><xsl:break select="'b'"/><xsl:catch/></xsl:try></xsl:when><xsl:otherwise><xsl:next-iteration/></xsl:otherwise></xsl:choose></xsl:iterate>`), "", "b", ""},
		{"message code in braces", insOne(`<xsl:try><xsl:message terminate="yes" error-code="Q{{urn:q}}9"/><xsl:catch xmlns:err="http://www.w3.org/2005/xqt-errors" select="local-name-from-QName($err:code)"/></xsl:try>`), "", "XTMM9000", ""},
	})
	// A limit of the run is not a failed assertion.
	insEnv{entry: Entry{Limits: Limits{MaxSteps: 50}}}.check(t, []insCase{
		{"assertion that exceeds the limits", `<xsl:function name="f:r"><xsl:param name="n"/><xsl:sequence select="f:r($n + 1)"/></xsl:function>` + insOne(`<xsl:assert test="f:r(1)"/>`), "", "", "XPDY0130"},
	})
}

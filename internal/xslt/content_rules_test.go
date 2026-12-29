package xslt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const crHead = `<xsl:stylesheet version="3.0" xmlns:err="http://www.w3.org/2005/xqt-errors" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:my="urn:my" xmlns:map="http://www.w3.org/2005/xpath-functions/map" exclude-result-prefixes="#all"><xsl:output omit-xml-declaration="yes"/>`

// crRun gives the output of a stylesheet, or its error.
func crRun(t *testing.T, sheet, source string, compat bool) string {
	t.Helper()
	ss, err := CompileWith(sheet, "", CompileOptions{Features: &Features{BackwardsCompatible: compat}})
	if err != nil {
		return err.Error()
	}
	r, err := ss.TransformFull(source, nil, "")
	if err != nil {
		return err.Error()
	}
	return r.Output
}

func crCheck(t *testing.T, name, got, want string) {
	t.Helper()
	if isErr := len(want) == 8 && strings.ToUpper(want) == want; got != want && !(isErr && strings.Contains(got, want)) {
		t.Errorf("%s:\n got  %s\n want %s", name, got, want)
	}
}

// The content of the XSLT elements as the element syntax summaries of XSLT 3.0
// give it: order, number and kind of the children. Each refused form stands
// beside one that is right.
func TestContentOfElements(t *testing.T) {
	const x = "XTSE0010"
	for _, c := range []struct{ body, want string }{
		{`<xsl:perform-sort select="a/b"><xsl:sort select="."/></xsl:perform-sort>`, `<b>1</b><b>2</b>`},
		{`<xsl:perform-sort select="a/b"/>`, x},
		{`<xsl:perform-sort><xsl:sequence select="a/b"/><xsl:sort select="."/></xsl:perform-sort>`, x},
		{`<xsl:for-each select="a/b"><xsl:sort select="."/><c/></xsl:for-each>`, `<c/><c/>`},
		{`<xsl:for-each select="a/b"><c/><xsl:sort select="."/></xsl:for-each>`, x},
		{`<xsl:for-each select="a/b">t<xsl:sort select="."/></xsl:for-each>`, x},
		{`<xsl:iterate select="a/b"><xsl:param name="p" select="1"/><xsl:on-completion><z/></xsl:on-completion><c/></xsl:iterate>`, `<c/><c/><z/>`},
		{`<xsl:iterate select="a/b"><c/><xsl:on-completion><z/></xsl:on-completion></xsl:iterate>`, x},
		{`<xsl:iterate select="a/b"><xsl:on-completion/><xsl:param name="p" select="1"/></xsl:iterate>`, x},
		{`<xsl:try><c/><xsl:catch/><xsl:fallback/><xsl:catch errors="*"/></xsl:try>`, `<c/>`},
		{`<xsl:try><xsl:catch/><c/></xsl:try>`, x},
		{`<xsl:try><c/></xsl:try>`, x},
		{`<xsl:choose><xsl:when test="1">w</xsl:when><xsl:otherwise/></xsl:choose>`, `w`},
		{`<xsl:choose><xsl:otherwise/></xsl:choose>`, x},
		{`<xsl:choose><xsl:when test="1"/><xsl:otherwise/><xsl:when test="1"/></xsl:choose>`, x},
		{`<xsl:choose><xsl:when test="1"/><xsl:otherwise/><xsl:otherwise/></xsl:choose>`, x},
		{`<xsl:choose>t<xsl:when test="1"/></xsl:choose>`, x},
		{`<xsl:merge><xsl:merge-source select="a/b"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-action><c/></xsl:merge-action></xsl:merge>`, `<c/><c/>`},
		{`<xsl:merge><xsl:merge-source select="a/b"><xsl:merge-key select="."/></xsl:merge-source></xsl:merge>`, x},
		{`<xsl:merge><xsl:merge-source select="a/b"/><xsl:merge-action/></xsl:merge>`, x},
		{`<xsl:merge><xsl:merge-action/><xsl:merge-source select="a/b"><xsl:merge-key/></xsl:merge-source></xsl:merge>`, x},
		{`<xsl:analyze-string select="'a'" regex="a"><xsl:matching-substring>m</xsl:matching-substring><xsl:fallback/></xsl:analyze-string>`, `m`},
		{`<xsl:analyze-string select="'a'" regex="a"><xsl:non-matching-substring/><xsl:matching-substring/></xsl:analyze-string>`, x},
		{`<xsl:number value="4"/>`, `4`},
		{`<xsl:number value="4">x</xsl:number>`, "XTSE0260"},
		{`<xsl:number value="4"><xsl:fallback/></xsl:number>`, "XTSE0260"},
		{`<xsl:on-empty><c/></xsl:on-empty>`, `<c/>`},
		{`<xsl:on-empty><xsl:template name="n"/></xsl:on-empty>`, x},
		{`<c><xsl:param name="p"/></c>`, x},
		{`<xsl:if test="1"><xsl:when test="1"/></xsl:if>`, x},
		{`<xsl:fork><xsl:sequence select="1"/><xsl:sequence select="2"/></xsl:fork>`, `1 2`},
		{`<xsl:fork><xsl:for-each-group select="a/b" group-by="1"><c/></xsl:for-each-group></xsl:fork>`, `<c/>`},
		{`<xsl:fork><xsl:sequence select="1"/><xsl:for-each-group select="a/b" group-by="1"><c/></xsl:for-each-group></xsl:fork>`, x},
		{`<xsl:fork><c/></xsl:fork>`, x},
		// A later version excuses unknown instructions, but no other content (§3.10).
		{`<xsl:for-each version="4.0" select="1"><c/><xsl:new><xsl:fallback>f</xsl:fallback></xsl:new></xsl:for-each>`, `<c/>f`},
		{`<xsl:try version="4.0"><xsl:catch/><c/></xsl:try>`, x},
		{`<xsl:choose version="4.0"><xsl:when test="1">w</xsl:when><xsl:otherwise/><xsl:new/></xsl:choose>`, x},
	} {
		crCheck(t, c.body, crRun(t, crHead+`<xsl:template match="/">`+c.body+`</xsl:template></xsl:stylesheet>`, `<a><b>1</b><b>2</b></a>`, false), c.want)
	}
}

// Attributes with a fixed list of values, and those with a place of their own.
func TestAttributeVocabulary(t *testing.T) {
	const bad = "XTSE0020"
	for _, c := range []struct{ body, want string }{
		{`<xsl:for-each select="a/b"><xsl:sort select="." order="descending"/><xsl:value-of select="."/></xsl:for-each>`, `21`},
		{`<xsl:for-each select="a/b"><xsl:sort select="." order="down"/></xsl:for-each>`, bad},
		{`<xsl:for-each select="a/b"><xsl:sort select="." order="{'ascending'}"/><xsl:value-of select="."/></xsl:for-each>`, `12`},
		{`<xsl:for-each select="a/b"><xsl:sort select="." case-order="upper"/></xsl:for-each>`, bad},
		{`<xsl:number value="1" format="a" letter-value="alphabetic"/>`, `a`},
		{`<xsl:number value="1" letter-value="roman"/>`, bad},
		{`<xsl:copy validation="none"/>`, bad},
		{`<xsl:try rollback-output="maybe">x<xsl:catch/></xsl:try>`, bad},
		{`<xsl:variable name="v" select="1"/><xsl:value-of select="$v"/>`, `1`},
		{`<xsl:variable name="v" select="1" visibility="private"/>`, "XTSE0090"},
		{`<xsl:variable name="v" as="element(*, my:none)?" select="()"/>`, "XPST0008"},
		{`<xsl:variable name="v" as="element(*, xs:untyped)?" select="()"/>x`, `x`},
	} {
		crCheck(t, c.body, crRun(t, crHead+`<xsl:template match="/">`+c.body+`</xsl:template></xsl:stylesheet>`, `<a><b>1</b><b>2</b></a>`, false), c.want)
	}
}

// Declarations and instructions whose errors used to pass unnoticed.
func TestQuietErrors(t *testing.T) {
	tmpl := func(body string) string { return `<xsl:template match="/">` + body + `</xsl:template>` }
	key := func(attrs string) string { return `<xsl:key name="k" match="b" ` + attrs + `/>` }
	for _, c := range []struct{ name, decls, want string }{
		// A map or a function has no string value.
		{"map in an AVT", tmpl(`<c x="{map{}}"/>`), "FOTY0013"},
		{"map in a comment", tmpl(`<xsl:comment select="map{}"/>`), "FOTY0013"},
		{"array in an AVT", tmpl(`<c x="{[1,2]}"/>`), `<c x="1 2"/>`},
		// What an xsl:try declares is not in scope in its xsl:catch.
		{"variable in a catch", tmpl(`<xsl:try><xsl:variable name="v" select="1"/><xsl:sequence select="$v div 0"/><xsl:catch select="$v"/></xsl:try>`), "XPST0008"},
		{"variable before the try", tmpl(`<xsl:variable name="v" select="1"/><xsl:try><xsl:sequence select="$v idiv 0"/><xsl:catch select="$v"/></xsl:try>`), `1`},
		{"character map of a result document", tmpl(`<xsl:result-document use-character-maps="none"/>`), "XTSE1590"},
		// Keys.
		{"key without a name", key(`use="."`) + tmpl(`<xsl:value-of select="count(key('', '1'))"/>`), "XTDE1260"},
		{"error in a key", key(`use="xs:date(.)"`) + tmpl(`<xsl:value-of select="count(key('k', '1'))"/>`), "FORG0001"},
		{"error in the match of a key", `<xsl:key name="k" match="b[xs:date(.)]" use="1"/>` + tmpl(`<xsl:value-of select="count(key('k', 1))"/>`), `0`},
		{"namespace node, shallow copy", `<xsl:mode name="m" on-no-match="shallow-copy"/><xsl:variable name="n" as="node()"><xsl:namespace name="p">urn:p</xsl:namespace></xsl:variable>` + tmpl(`<c><xsl:apply-templates select="$n" mode="m"/></c>`), `<c xmlns:p="urn:p"/>`},
		{"type of a context item", `<xsl:template name="t"><xsl:context-item as="element(*, my:none)"/></xsl:template>` + tmpl(``), "XPST0008"},
		{"type for xsl:evaluate", tmpl(`<xsl:evaluate schema-aware="yes" xpath="'1 instance of my:none'"/>`), "XTDE3160"},
		{"description of an error", tmpl(`<xsl:for-each select="1 to 4"><xsl:try><xsl:sequence select="if (. = 1) then 1 idiv 0 else if (. = 2) then error() else if (. = 3) then error(QName('urn:e', 'e')) else error(QName('urn:e', 'e'), 'text')"/><xsl:catch><c n="{count($err:description)}"><xsl:value-of select="$err:description"/></c></xsl:catch></xsl:try></xsl:for-each>`),
			`<c n="1">integer division by zero</c><c n="0"/><c n="0"/><c n="1">text</c>`},
		{"list types", tmpl(`<xsl:value-of select="type-available('xs:NMTOKENS'), type-available('xs:IDREFS'), type-available('xs:ENTITIES'), type-available('xs:none')"/>`), `true true true false`},
		{"extension namespace", tmpl(`<c xmlns:q="urn:q" xsl:extension-element-prefixes="q" xmlns:r="urn:r"/>`), `<c xmlns:r="urn:r"/>`},
	} {
		crCheck(t, c.name, crRun(t, crHead+c.decls+`</xsl:stylesheet>`, `<a><b>1</b><b>2</b></a>`, false), c.want)
	}
}

// A module that begins with an xsl:include or xsl:import is checked like any
// other.
func TestModulesWithIncludesAreChecked(t *testing.T) {
	for _, c := range []struct{ main, want string }{
		{`<xsl:include href="m.xsl"/><xsl:template match="/">x</xsl:template>`, `x`},
		{`<xsl:include href="m.xsl"/><xsl:template match="/"><xsl:value-of select="1" nonsense="1"/></xsl:template>`, "XTSE0090"},
		{`<xsl:import href="m.xsl"/><xsl:template match="/" mode="m"><xsl:choose/></xsl:template>`, "XTSE0010"},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "m.xsl"), []byte(crHead+`</xsl:stylesheet>`), 0o600); err != nil {
			t.Fatal(err)
		}
		got := ""
		ss, err := CompileFrom(crHead+c.main+`</xsl:stylesheet>`, dir)
		if err == nil {
			var r *RunResult
			if r, err = ss.TransformFull("<a/>", nil, dir); err == nil {
				got = r.Output
			}
		}
		if err != nil {
			got = err.Error()
		}
		crCheck(t, c.main, got, c.want)
	}
}

// Without a source document there is no context item in the initial template.
func TestInitialTemplateWithoutContext(t *testing.T) {
	for body, want := range map[string]string{
		`<xsl:value-of select="."/>`:                                              "XPDY0002",
		`<xsl:value-of select="position()"/>`:                                     "XPDY0002",
		`<xsl:value-of select="count(a)"/>`:                                       "XPDY0002",
		`<xsl:for-each select="1 to 2"><xsl:value-of select="."/></xsl:for-each>`: "12",
	} {
		ss, err := CompileFrom(crHead+`<xsl:template name="t">`+body+`</xsl:template></xsl:stylesheet>`, "")
		if err != nil {
			t.Fatal(err)
		}
		r, err := ss.TransformEntry("", Entry{Template: "t"}, "")
		got := ""
		if err != nil {
			got = err.Error()
		} else {
			got = r.Output
		}
		crCheck(t, body, got, want)
	}
}

// A key one of whose declarations has 1.0 behavior compares strings (XSLT 3.0
// §20.2.2).
func TestKeyWith10Behavior(t *testing.T) {
	const src = `<d><i n="a">10.00</i><i n="b">10.0</i><i n="c">15.3</i><i n="d">NaN</i><i n="e">0010</i></d>`
	for _, c := range []struct{ key, lookup, as10, as30 string }{
		{`use="xs:double(.)"`, `key('k', xs:double('NaN'))`, "d", ""},
		{`use="xs:double(.)"`, `key('k', '10')`, "a b e", ""},
		{`use="xs:double(.)"`, `key('k', 10)`, "a b e", "a b e"},
		{`use="string-length(.)"`, `key('k', '4')`, "b c e", ""},
		{`use="."`, `key('k', 10.0)`, "", ""},
		{`use="."`, `key('k', ('10.0', '15.3'))`, "b c", "b c"},
		{`use="xs:decimal(.[. != 'NaN'])" composite="yes"`, `key('k', 15.3)`, "c", "c"},
	} {
		for version, want := range map[string]string{"1.0": c.as10, "3.0": c.as30} {
			sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema"><xsl:output method="text"/><xsl:key version="` + version + `" name="k" match="i" ` + c.key + `/><xsl:template match="/"><xsl:value-of select="` + c.lookup + `/@n"/></xsl:template></xsl:stylesheet>`
			crCheck(t, version+" "+c.key+" "+c.lookup, crRun(t, sheet, src, true), want)
		}
	}
}

// Comparisons and numbers with 1.0 behavior (XPath 3.1 §3.7.2, XSLT 3.0 §12.2).
func TestValuesWith10Behavior(t *testing.T) {
	for _, c := range []struct{ body, want string }{
		{`<xsl:value-of select="xs:time('13:13:00') = '13:13:00', xs:time('13:13:00') = '13:13:00.0', ('a', '2001-01-01') = xs:date('2001-01-01'), xs:date('2001-01-01') != '2001-01-01Z'"/>`, `true`},
		{`<xsl:value-of select="string-join((xs:time('13:13:00') = '13:13:00', xs:time('13:13:00') = '13:13:00.0', ('a', '2001-01-01') = xs:date('2001-01-01'), xs:date('2001-01-01') != '2001-01-01Z') ! string(.), ' ')"/>`, `true false true true`},
		{`<xsl:number value="'x'" format="[1]"/>`, `[NaN]`},
		{`<xsl:number value="()" format="(a) "/>`, `(NaN) `},
		{`<xsl:number value="2" format="(a) "/>`, `(b) `},
		{`<xsl:number value="'x'"/>`, `NaN`},
	} {
		sheet := `<xsl:stylesheet version="1.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema"><xsl:output method="text"/><xsl:template match="/">` + c.body + `</xsl:template></xsl:stylesheet>`
		crCheck(t, c.body, crRun(t, sheet, `<a/>`, true), c.want)
	}
}

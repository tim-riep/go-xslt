package xslt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInsContextItem(t *testing.T) {
	insEnv{}.check(t, []insCase{
		{name: "after a comment and a processing instruction", sheet: `<xsl:template match="/"><!--c--><?p i?><xsl:context-item as="document-node()" use="required"/>ok</xsl:template>`, want: "ok"},
		{name: "an attribute of another namespace", sheet: `<xsl:template match="/"><xsl:context-item as="document-node()" x:a="1" xmlns:x="urn:x"/>ok</xsl:template>`, want: "ok"},
		{name: "an unknown attribute", sheet: `<xsl:template match="/"><xsl:context-item type="node()"/></xsl:template>`, code: "XTSE0090"},
		{name: "content", sheet: `<xsl:template match="/"><xsl:context-item as="node()"><xsl:text/></xsl:context-item></xsl:template>`, code: "XTSE0260"},
		{name: "text as content", sheet: `<xsl:template match="/"><xsl:context-item as="node()">x</xsl:context-item></xsl:template>`, code: "XTSE0260"},
		{name: "an atomic value", sheet: `<xsl:template match="/"><xsl:for-each select="3"><xsl:call-template name="t"/></xsl:for-each></xsl:template><xsl:template name="t"><xsl:context-item as="xs:integer" use="required"/><xsl:value-of select=". + 1"/></xsl:template>`, want: "4"},
		{name: "an atomic value of another type", sheet: `<xsl:template match="/"><xsl:for-each select="3"><xsl:call-template name="t"/></xsl:for-each></xsl:template><xsl:template name="t"><xsl:context-item as="xs:string"/></xsl:template>`, code: "XTTE0590"},
	})
}

// Attribute sets (XSLT 3.0 §10.2).
func TestInsAttributeSets(t *testing.T) {
	insEnv{}.check(t, []insCase{
		{name: "in the order written", sheet: specXML(`<xsl:attribute-set name="a" use-attribute-sets="b c"><xsl:attribute name="x">a</xsl:attribute></xsl:attribute-set><xsl:attribute-set name="b"><xsl:attribute name="x">b</xsl:attribute><xsl:attribute name="y">b</xsl:attribute></xsl:attribute-set><xsl:attribute-set name="c"><xsl:attribute name="y">c</xsl:attribute></xsl:attribute-set><xsl:template match="/"><e xsl:use-attribute-sets="a"/></xsl:template>`), want: `<e x="a" y="c"/>`},
		{name: "an error in a set", sheet: specXML(`<xsl:attribute-set name="a"><xsl:attribute name="x" select="1 idiv 0"/></xsl:attribute-set><xsl:template match="/"><e xsl:use-attribute-sets="a"/></xsl:template>`), code: "FOAR0001"},
		{name: "an error in a set it uses", sheet: specXML(`<xsl:attribute-set name="b"><xsl:attribute name="x" select="1 idiv 0"/></xsl:attribute-set><xsl:attribute-set name="a" use-attribute-sets="b"/><xsl:template match="/"><e xsl:use-attribute-sets="a"/></xsl:template>`), code: "FOAR0001"},
		{name: "no such set", sheet: specXML(`<xsl:template match="/"><e xsl:use-attribute-sets="none"/></xsl:template>`), code: "XTSE0710"},
		{name: "no name", sheet: specXML(`<xsl:attribute-set/><xsl:template match="/"/>`), code: "XTSE0010"},
		{name: "a tunnel parameter is none of the template's", sheet: specXML(`<xsl:template match="/"><xsl:call-template name="t"><xsl:with-param name="p" select="1" tunnel="yes"/></xsl:call-template></xsl:template><xsl:template name="t"><xsl:param name="p" required="yes"/></xsl:template>`), code: "XTSE0690"},
		{name: "a parameter that is not declared", sheet: specXML(`<xsl:template match="/"><xsl:call-template name="t"><xsl:with-param name="p" select="1"/></xsl:call-template></xsl:template><xsl:template name="t"/>`), code: "XTSE0680"},
	})
}

func TestInsAttributeSetsOfPackages(t *testing.T) {
	set := func(vis, v string) string {
		return `<xsl:attribute-set name="s" visibility="` + vis + `"><xsl:attribute name="v">` + v + `</xsl:attribute></xsl:attribute-set>`
	}
	const use = `<xsl:template match="/"><xsl:variable name="e"><e xsl:use-attribute-sets="s"/></xsl:variable><xsl:value-of select="$e/e/@v"/></xsl:template>`
	p := pkAPkg("urn:p", "1", set("public", "p"))
	q := pkAPkg("urn:q", "1", set("private", "q"))
	insPkgCheck(t, []insPkgCase{
		{name: "of the package itself", main: `<xsl:use-package name="urn:q"/>` + set("private", "own") + use, pkgs: []string{q}, want: "own"},
		{name: "of the package used first", main: `<xsl:use-package name="urn:p"/><xsl:use-package name="urn:q"/>` + use, pkgs: []string{p, q}, want: "p"},
		{name: "of the package used", main: `<xsl:use-package name="urn:q"/><xsl:use-package name="urn:p"/>` + use, pkgs: []string{p, q}, want: "p"},
		{name: "a private one", main: `<xsl:use-package name="urn:q"/>` + use, pkgs: []string{q}, code: "XTSE0710"},
		{name: "hidden", main: `<xsl:use-package name="urn:p"><xsl:accept component="attribute-set" names="s" visibility="hidden"/></xsl:use-package>` + use, pkgs: []string{p}, code: "XTSE0710"},
	})
}

// Errors in what an instruction evaluates are those of the expression.
func TestInsAccumulatorRules(t *testing.T) {
	acc := func(rule string) string {
		return `<xsl:mode use-accumulators="a"/><xsl:accumulator name="a" initial-value="0">` + rule + `</xsl:accumulator><xsl:template match="/"><xsl:value-of select="r/accumulator-after('a')"/></xsl:template>`
	}
	rule := func(body string) string {
		return acc(`<xsl:accumulator-rule match="b">` + body + `</xsl:accumulator-rule>`)
	}
	const src = `<r><b/><b/><b/></r>`
	insEnv{}.check(t, []insCase{
		{name: "if", src: src, sheet: rule(`<xsl:if test="$value lt 2"><xsl:sequence select="$value + 1"/></xsl:if>`), want: ""},
		{name: "if of no boolean value", src: src, sheet: rule(`<xsl:if test="(1, 2)"><xsl:sequence select="1"/></xsl:if>`), code: "FORG0006"},
		{name: "choose of no boolean value", src: src, sheet: rule(`<xsl:choose><xsl:when test="(1, 2)"><xsl:sequence select="1"/></xsl:when></xsl:choose>`), code: "FORG0006"},
		{name: "an error in a test", src: src, sheet: rule(`<xsl:if test="1 idiv 0"><xsl:sequence select="1"/></xsl:if>`), code: "FOAR0001"},
		{name: "an error in a when", src: src, sheet: rule(`<xsl:choose><xsl:when test="1 idiv 0"><xsl:sequence select="1"/></xsl:when></xsl:choose>`), code: "FOAR0001"},
		{name: "an error in the selection", src: src, sheet: rule(`<xsl:if test="1"><xsl:sequence select="1 idiv 0"/></xsl:if>`), code: "FOAR0001"},
		{name: "otherwise", src: src, sheet: rule(`<xsl:choose><xsl:when test="$value = 2"><xsl:sequence select="'two'"/></xsl:when><xsl:otherwise><xsl:sequence select="$value + 1"/></xsl:otherwise></xsl:choose>`), want: "two"},
		{name: "a branch that writes", src: src, sheet: rule(`<xsl:if test="1"><xsl:value-of select="$value"/>x</xsl:if>`), want: "0xxx"},
		{name: "no rule", sheet: acc(``), code: "XTSE0010"},
		{name: "a rule without a pattern", sheet: acc(`<xsl:accumulator-rule select="1"/>`), code: "XTSE0010"},
		{name: "no name", sheet: `<xsl:accumulator initial-value="0"><xsl:accumulator-rule match="b" select="1"/></xsl:accumulator>`, code: "XTSE0010"},
		{name: "one that depends on itself", src: src, sheet: `<xsl:mode use-accumulators="#all"/><xsl:accumulator name="a" initial-value="0"><xsl:accumulator-rule match="b" select="$value + sum(accumulator-after('c'))"/></xsl:accumulator><xsl:accumulator name="c" initial-value="0"><xsl:accumulator-rule match="b" select="$value + sum(accumulator-after('a'))"/></xsl:accumulator><xsl:template match="/"><xsl:value-of select="r/accumulator-after('a')"/></xsl:template>`, code: "XTDE3400"},
	})
}

func TestInsMergeKeys(t *testing.T) {
	merge := func(src1, src2, action string) string {
		return insOne(`<xsl:merge><xsl:merge-source name="a" ` + src1 + `</xsl:merge-source><xsl:merge-source name="b" ` + src2 + `</xsl:merge-source><xsl:merge-action>` + action + `</xsl:merge-action></xsl:merge>`)
	}
	const show = `<xsl:value-of select="current-merge-key(), count(current-merge-group('a')), count(current-merge-group('b')), ';'"/>`
	const dot = `<xsl:merge-key select="."/>`
	insEnv{schemas: nil}.check(t, []insCase{
		{name: "atomic values", sheet: merge(`select="1, 3">`+dot, `select="1.0, 2">`+dot, show), want: "1 1 1 ;2 0 1 ;3 1 0 ;"},
		{name: "a source without a key value", sheet: merge(`select="1, 2"><xsl:merge-key select=".[. = 2]"/>`, `select="2">`+dot, `<xsl:value-of select="count(current-merge-key()), count(current-merge-group()), ';'"/>`), want: "0 1 ;1 2 ;"},
		{name: "values of two kinds", sheet: merge(`select="1">`+dot, `select="'1'">`+dot, show), code: "XTTE2230"},
		{name: "values of two kinds in one source", sheet: merge(`select="1, 'x'">`+dot, `select="1">`+dot, show), code: "XTTE2230"},
		{name: "a function as a key", sheet: merge(`select="1"><xsl:merge-key select="abs#1"/>`, `select="1">`+dot, show), code: "FOTY0013"},
		{name: "an array as a key", sheet: merge(`select="1"><xsl:merge-key select="[.]"/>`, `select="1">`+dot, show), want: "1 1 1 ;"},
		{name: "an array of two values as a key", sheet: merge(`select="1"><xsl:merge-key select="[., .]"/>`, `select="1">`+dot, show), code: "XTTE1020"},
		{name: "an empty array as a key", sheet: merge(`select="1"><xsl:merge-key select="[]"/>`, `select="1">`+dot, show), want: "1 0 ;1 0 1 ;"},
		{name: "an empty array beside a value", sheet: merge(`select="2, 3"><xsl:merge-key select="[], ."/>`, `select="1">`+dot, show), want: "1 0 1 ;2 1 0 ;3 1 0 ;"},
		{name: "two values as a key", sheet: merge(`select="1"><xsl:merge-key select="., ."/>`, `select="1">`+dot, show), code: "XTTE1020"},
		{name: "an error in a key", sheet: merge(`select="1"><xsl:merge-key select="1 idiv 0"/>`, `select="1">`+dot, show), code: "FOAR0001"},
		{name: "an error in a key's body", sheet: merge(`select="1"><xsl:merge-key><xsl:sequence select="1 idiv 0"/></xsl:merge-key>`, `select="1">`+dot, show), code: "FOAR0001"},
		{name: "a key of attributes and text", sheet: merge(`select="1"><xsl:merge-key select="."/>`, `for-each-item="1, 3" select="., . + 1">`+dot, show), want: "1 1 1 ;2 0 1 ;3 0 1 ;4 0 1 ;"},
		{name: "an error in for-each-item", sheet: merge(`for-each-item="1 idiv 0" select=".">`+dot, `select="1">`+dot, show), code: "FOAR0001"},
		{name: "an error in for-each-source", sheet: merge(`for-each-source="string(1 idiv 0)" select=".">`+dot, `select="1">`+dot, show), code: "FOAR0001"},
		{name: "a node as for-each-source", src: `<r>none.xml</r>`, sheet: merge(`for-each-source="." select=".">`+dot, `select="1">`+dot, show), code: "FODC0002"},
		{name: "a function as for-each-source", sheet: merge(`for-each-source="abs#1" select=".">`+dot, `select="1">`+dot, show), code: "FOTY0013"},
		{name: "a merge-source alone", sheet: insOne(`<xsl:merge-source select="1"/>`), code: "XTSE0010"},
	})
	insEnv{feat: Features{BackwardsCompatible: true}}.check(t, []insCase{
		{name: "two values as a key with 1.0 behavior", sheet: merge(`select="1, 2"><xsl:merge-key version="1.0" select="., 9"/>`, `select="1">`+dot, show), want: "1 1 1 ;2 1 0 ;"},
	})
}

func TestInsIterateParameters(t *testing.T) {
	insEnv{}.check(t, []insCase{
		{name: "a required parameter", sheet: insOne(`<xsl:iterate select="1, 2"><xsl:param name="p" required="yes"/></xsl:iterate>`), code: "XTSE3520"},
		{name: "a parameter whose type has no empty value", sheet: insOne(`<xsl:iterate select="1, 2"><xsl:param name="p" as="xs:integer"/></xsl:iterate>`), code: "XTSE3520"},
		{name: "on-completion alone", sheet: insOne(`<xsl:on-completion/>`), code: "XTSE0010"},
	})
}

// A test is converted to its effective boolean value (XSLT 3.0 §8.1, §8.2,
// §3.13.1), and a value without one is an error (XPath 3.1 §2.4.3).
func TestInsTests(t *testing.T) {
	var cases []insCase
	for _, c := range []struct{ expr, want string }{
		{`(1, 2)`, "FORG0006"}, {`current-date()`, "FORG0006"}, {`[1]`, "FORG0006"}, {`map{}`, "FORG0006"},
		{`$items`, "FORG0006"}, {`$none`, "no"}, {`$zero`, "no"}, {`$nodes`, "yes"}, {`'0'`, "yes"}, {`0.0`, "no"},
		{`/, 1`, "yes"}, {`number('x')`, "no"},
	} {
		const vars = `<xsl:variable name="items" as="item()*"><xsl:sequence select="1"/><xsl:sequence select="2"/></xsl:variable><xsl:variable name="none" as="item()*"/><xsl:variable name="zero" as="item()*"><xsl:sequence select="0"/></xsl:variable><xsl:variable name="nodes" as="item()*"><a/><xsl:sequence select="0"/></xsl:variable>`
		sheets := map[string]string{
			"if":       `<xsl:variable name="r"><xsl:if test="` + c.expr + `">yes</xsl:if></xsl:variable><xsl:value-of select="($r[string()], 'no')[1]"/>`,
			"when":     `<xsl:choose><xsl:when test="` + c.expr + `">yes</xsl:when><xsl:otherwise>no</xsl:otherwise></xsl:choose>`,
			"function": `<xsl:value-of select="if (` + c.expr + `) then 'yes' else 'no'"/>`,
		}
		if c.expr[0] != '$' && c.expr[0] != '/' {
			sheets["use-when"] = `<xsl:sequence select="'yes'" use-when="` + c.expr + `"/><xsl:sequence select="'no'" use-when="not(` + c.expr + `)"/>`
		}
		for name, body := range sheets {
			ic := insCase{name: name + " " + c.expr, sheet: insOne(vars + body), want: c.want}
			if c.want == "FORG0006" {
				ic.code = c.want
			}
			cases = append(cases, ic)
		}
	}
	insEnv{}.check(t, cases)
}

// An item for which a pattern is in error does not match it; only a
// circularity is an error of the transformation (XSLT 3.0 §5.5.4).
func TestInsErrorsInPatterns(t *testing.T) {
	const src = `<l><e k="0"/><e k="1"/><e k="x"/></l>`
	const bad = `e[(1 idiv xs:integer(@k)) = 1]` // an error for 0 and x
	const circular = `<xsl:variable name="c" select="$d"/><xsl:variable name="d" select="$c"/>`
	insEnv{}.check(t, []insCase{
		{name: "xsl:number/@count", src: src, want: "010", sheet: insOne(`<xsl:for-each select="l/e"><xsl:value-of select="'0'[current()/@k != '1']"/><xsl:number count="` + bad + `" format="1"/></xsl:for-each>`)},
		{name: "xsl:number/@from", src: src, want: "123", sheet: insOne(`<xsl:for-each select="l/e"><xsl:number level="any" from="l[1 div 0]"/></xsl:for-each>`)},
		{name: "group-starting-with", src: src, want: "1;2;", sheet: insOne(`<xsl:for-each-group select="l/e" group-starting-with="` + bad + `"><xsl:value-of select="count(current-group())"/>;</xsl:for-each-group>`)},
		{name: "group-ending-with", src: src, want: "2;1;", sheet: insOne(`<xsl:for-each-group select="l/e" group-ending-with="` + bad + `"><xsl:value-of select="count(current-group())"/>;</xsl:for-each-group>`)},
		{name: "an accumulator rule", src: src, want: "1", sheet: `<xsl:accumulator name="a" initial-value="0"><xsl:accumulator-rule match="` + bad + `" select="$value + 1"/></xsl:accumulator><xsl:mode use-accumulators="a"/><xsl:template match="/"><xsl:value-of select="accumulator-after('a')"/></xsl:template>`},
		{name: "a circularity in xsl:number", src: src, code: "XTDE0640", sheet: circular + insOne(`<xsl:for-each select="l/e"><xsl:number count="e[$c]"/></xsl:for-each>`)},
		{name: "a circularity in a grouping", src: src, code: "XTDE0640", sheet: circular + insOne(`<xsl:for-each-group select="l/e" group-starting-with="e[$c]">1</xsl:for-each-group>`)},
		{name: "a circularity in an accumulator rule", src: src, code: "XTDE0640", sheet: circular + `<xsl:accumulator name="a" initial-value="0"><xsl:accumulator-rule match="e[$c]" select="1"/></xsl:accumulator><xsl:mode use-accumulators="a"/><xsl:template match="/"><xsl:value-of select="accumulator-after('a')"/></xsl:template>`},
	})
}

// Of components with one name in two packages used, the one that is not
// private is meant, whatever the order of the packages (XSLT 3.0 §3.5.3.2).
func TestInsPrivateHomonyms(t *testing.T) {
	const names = ` xmlns:n="urn:n"`
	decls := func(vis, v string) string {
		return `<xsl:variable name="n:v" visibility="` + vis + `" select="'` + v + `'"` + names + `/>` +
			`<xsl:function name="n:f" visibility="` + vis + `"` + names + `>` + v + `</xsl:function>` +
			`<xsl:template name="n:t" visibility="` + vis + `"` + names + `>` + v + `</xsl:template>`
	}
	reads := `<xsl:function name="n:%" visibility="public"` + names + `><xsl:value-of select="$n:v, n:f()"/><xsl:call-template name="n:t"/></xsl:function>`
	p := pkAPkg("urn:p", "1", decls("public", "p")+strings.ReplaceAll(reads, "%", "readp"))
	q := pkAPkg("urn:q", "1", decls("private", "q")+strings.ReplaceAll(reads, "%", "readq"))
	const use = `<xsl:template match="/"` + names + `><xsl:value-of select="$n:v, n:f()"/><xsl:call-template name="n:t"/><xsl:value-of select="'', n:readp(), n:readq()"/></xsl:template>`
	insPkgCheck(t, []insPkgCase{
		{name: "private first", main: `<xsl:use-package name="urn:q"/><xsl:use-package name="urn:p"/>` + use, pkgs: []string{p, q}, want: "p pp p ppq qq"},
		{name: "private last", main: `<xsl:use-package name="urn:p"/><xsl:use-package name="urn:q"/>` + use, pkgs: []string{p, q}, want: "p pp p ppq qq"},
	})
}

func TestInsValuesInContent(t *testing.T) {
	populated := func(sel string) string {
		return `<xsl:variable name="v" as="item()*"><xsl:where-populated><xsl:sequence select="` + sel + `"/></xsl:where-populated></xsl:variable><xsl:value-of select="count($v)"/>`
	}
	empty := func(sel string) string {
		return `<xsl:variable name="v" as="item()*"><xsl:sequence select="` + sel + `"/><xsl:on-empty select="'empty'"/></xsl:variable><xsl:value-of select="$v instance of xs:string and $v = 'empty'"/>`
	}
	insEnv{}.check(t, []insCase{
		// XSLT 3.0 §8.4.3: what xsl:where-populated keeps.
		{name: "values", sheet: insOne(populated("0, '', 'a', map{}, map{1: 2}, [], ['', []], [0], true#0")), want: "5"},
		{name: "nodes", src: `<l><a/><b> </b><c><d/></c><!----><!--x--><?p?></l>`, sheet: insOne(populated("l/node()")), want: "3"},
		{name: "attributes", src: `<l a="" b="1"/>`, sheet: insOne(populated("l/@a, l/@b")), want: "1"},
		// §8.4.2: what counts for xsl:on-empty.
		{name: "an empty array", sheet: insOne(empty("[[], '']")), want: "true"},
		{name: "an array of a value", sheet: insOne(empty("['', 0]")), want: "false"},
		{name: "an array of a function", sheet: insOne(empty("[true#0]")), want: "false"},
		{name: "an array of an element", sheet: insOne(empty("[/*]")), want: "false"},
		{name: "an array of an empty text", src: `<l><a/></l>`, sheet: insOne(`<xsl:variable name="e"><xsl:document/></xsl:variable>` + empty("[$e]")), want: "true"},

		// §11.7: a namespace node on a copy that shares the declarations of the one above it.
		{name: "a namespace on a copy in a copy", src: `<p:a xmlns:p="urn:p"><p:b/></p:a>`, want: `<p:a xmlns:p="urn:p"><p:b xmlns:q="urn:q"/></p:a>`,
			sheet: specXML(`<xsl:template match="p:a" xmlns:p="urn:p"><xsl:copy><xsl:apply-templates/></xsl:copy></xsl:template><xsl:template match="p:b" xmlns:p="urn:p"><xsl:copy><xsl:namespace name="q" select="'urn:q'"/></xsl:copy></xsl:template>`)},
		{name: "a namespace in conflict on a copy in a copy", src: `<p:a xmlns:p="urn:p"><p:b/></p:a>`, code: "XTDE0430",
			sheet: specXML(`<xsl:template match="*"><xsl:copy><xsl:if test="not(*)"><xsl:namespace name="p" select="'urn:q'"/></xsl:if><xsl:apply-templates/></xsl:copy></xsl:template>`)},

		// §14.3: grouping keys of several types, and none.
		{name: "groups by names, booleans and binaries", sheet: insOne(`<xsl:for-each-group select="xs:QName('a'), true(), xs:hexBinary('61'), true(), xs:base64Binary('YQ=='), xs:QName('a'), xs:hexBinary('61')" group-by="."><xsl:value-of select="count(current-group())"/></xsl:for-each-group>`), want: "2221"},
		{name: "a group without a key", src: `<l><a/><a/></l>`, sheet: insOne(`<xsl:for-each-group select="l/a" group-ending-with="a">[<xsl:value-of select="try-key()" use-when="false()"/>]</xsl:for-each-group>`), want: "[][]"},
		{name: "a grouping key in error", sheet: insOne(`<xsl:for-each-group select="1, 2" group-by="1 div 0">x</xsl:for-each-group>`), code: "FOAR0001"},

		// §10.4: the names of parameters are xs:QName values.
		{name: "xsl:evaluate, a name that is a string", sheet: insOne(`<xsl:evaluate xpath="'$a'" with-params="map{'a': 1}"/>`), code: "XTTE3165"},
		{name: "xsl:evaluate, a name", sheet: insOne(`<xsl:evaluate xpath="'$a'" with-params="map{QName('', 'a'): 1}"><xsl:with-param name="a"/></xsl:evaluate>`), want: "1"},

		// §12.3: a format without a token is "1".
		{name: "an empty format", sheet: insOne(`<xsl:number value="7" format=""/>|<xsl:number value="7" format="-"/>|<xsl:number value="1e20" format="٠٠١" grouping-separator="," grouping-size="3"/>`), want: "~7|"},
	})
}

// A merge source of values, and the keys they give (XSLT 3.0 §15.6).
func TestInsMergeValues(t *testing.T) {
	merge := func(sources string) string {
		return insOne(`<xsl:merge>` + sources + `<xsl:merge-action><xsl:value-of select="current-merge-key()"/>=<xsl:value-of select="count(current-merge-group())"/>;</xsl:merge-action></xsl:merge>`)
	}
	insEnv{}.check(t, []insCase{
		{name: "the item is its own key", want: "1=1;2=2;3=1;", sheet: merge(`<xsl:merge-source select="1, 2"><xsl:merge-key/></xsl:merge-source><xsl:merge-source select="2, 3"><xsl:merge-key/></xsl:merge-source>`)},
		{name: "untyped values compare as strings", want: "10=1;9=2;", sheet: merge(`<xsl:merge-source select="xs:untypedAtomic('10'), xs:untypedAtomic('9')"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-source select="'9'"><xsl:merge-key select="."/></xsl:merge-source>`)},
		{name: "a source in error", code: "FOAR0001", sheet: merge(`<xsl:merge-source for-each-source="1 div 0" select="a"><xsl:merge-key/></xsl:merge-source>`)},
		{name: "a map as a key", code: "FOTY0013", sheet: merge(`<xsl:merge-source select="1"><xsl:merge-key select="map{}"/></xsl:merge-source>`)},
		{name: "keys that do not compare", code: "XTTE2230", sheet: merge(`<xsl:merge-source select="1"><xsl:merge-key/></xsl:merge-source><xsl:merge-source select="current-date()"><xsl:merge-key/></xsl:merge-source>`)},
	})
}

// xsl:import-schema and the names it brings into scope (XSLT 3.0 §3.15, §24.4).
func TestInsSchemaNames(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	const schema = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:s" xmlns="urn:s"><xs:element name="e" type="t"/><xs:attribute name="at" type="xs:integer"/><xs:simpleType name="t"><xs:restriction base="xs:integer"/></xs:simpleType></xs:schema>`
	if err := os.WriteFile(filepath.Join(dir, "sub", "s.xsd"), []byte(schema), 0o600); err != nil {
		t.Fatal(err)
	}
	const imp = `<xsl:import-schema namespace="urn:s" schema-location="s.xsd" xml:base="sub/"/>`
	const e = `<xsl:variable name="e" as="element()"><s:e xmlns:s="urn:s" xsl:type="s:t">1</s:e></xsl:variable>`
	const at = `<xsl:variable name="a" as="attribute()"><xsl:attribute name="s:at" namespace="urn:s" validation="strict">1</xsl:attribute></xsl:variable>`
	is := func(v, typ string) string { return `<xsl:value-of select="$` + v + ` instance of ` + typ + `"/>` }
	insEnv{dir: dir, feat: Features{SchemaAware: true}}.check(t, []insCase{
		{name: "by a braced name", sheet: imp + insOne(e+at+is("e", "element(*, Q{urn:s}t)")+is("e", "schema-element(Q{urn:s}e)")+is("a", "schema-attribute(Q{urn:s}at)")), want: "truetruetrue"},
		{name: "a type with an unbound prefix", sheet: imp + insOne(e+is("e", "element(*, zz:t)")), code: "XPST0081"},
		{name: "an element with an unbound prefix", sheet: imp + insOne(e+is("e", "schema-element(zz:e)")), code: "XPST0081"},
		{name: "an attribute with an unbound prefix", sheet: imp + insOne(at+is("a", "schema-attribute(zz:at)")), code: "XPST0081"},
		{name: "an element that is not declared", sheet: imp + insOne(e+is("e", "schema-element(Q{urn:s}x)")), code: "XPST0008"},
		{name: "a type with an unbound prefix, without a schema", sheet: insOne(`<xsl:value-of select="/* instance of element(*, zz:t)"/>`), code: "XPST0081"},
		{name: "a type that is no name", sheet: imp + insOne(`<a xsl:type="1"/>`), code: "XTSE1520"},
		{name: "a type that is not there", sheet: imp + insOne(`<a xsl:type="nix"/>`), code: "XTSE1520"},
		{name: "strict default validation", sheet: imp + insOne(`<a xsl:default-validation="strict"/>`), code: "XTSE0020"},
		{name: "strict without a declaration", sheet: insOne(`<xsl:variable name="v"><a xsl:validation="strict"/></xsl:variable><xsl:value-of select="$v"/>`), code: "XTTE1512"},
		{name: "lax without a declaration", sheet: insOne(`<xsl:variable name="v"><a xsl:validation="lax">x</a></xsl:variable><xsl:value-of select="$v"/>`), want: "x"},
		// The location is a hint: a schema that is not found is no error by itself (§3.15).
		{name: "a schema that is not there", sheet: `<xsl:import-schema schema-location="nix.xsd"/>` + insOne(`ok`), want: "ok"},
		{name: "a schema that is not valid", sheet: insSchema(`<xs:element name="a" type="nix"/>`) + insOne(``), code: "XTSE0220"},
		{name: "two inline schemas", sheet: `<xsl:import-schema><xs:schema/><xs:schema/></xsl:import-schema>` + insOne(``), code: "XTSE0010"},
	})
}

// Component names in a package's modules: a declaration that repeats a
// component accepted from a used package is an error in an included module
// too (XSLT 3.0 §3.5.3.3, XTSE3050).
func TestInsRedeclaredInModule(t *testing.T) {
	dir := t.TempDir()
	mod := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:variable name="v" select="2"/></xsl:stylesheet>`
	if err := os.WriteFile(filepath.Join(dir, "m.xsl"), []byte(mod), 0o600); err != nil {
		t.Fatal(err)
	}
	lib := pkAPkg("urn:p", "1", `<xsl:variable name="v" select="1" visibility="public"/>`)
	p := filepath.Join(dir, "p.xsl")
	if err := os.WriteFile(p, []byte(lib), 0o600); err != nil {
		t.Fatal(err)
	}
	insEnv{dir: dir, pkgs: []PackageSource{{Name: "urn:p", Version: "1", Path: p}}}.check(t, []insCase{
		{name: "in an included module", sheet: `<xsl:use-package name="urn:p"/><xsl:include href="m.xsl"/>` + insOne(`<xsl:value-of select="$v"/>`), code: "XTSE3050"},
		{name: "beside an override", sheet: `<xsl:use-package name="urn:p"><xsl:override><xsl:variable name="v" select="3" visibility="public"/></xsl:override></xsl:use-package><xsl:include href="m.xsl"/>` + insOne(`<xsl:value-of select="$v"/>`), code: "XTSE3055"},
	})
}

// Typed values as merge keys, and the document the host supplies validated
// before the run (XSLT 3.0 §15.6, §3.15).
func TestInsTypedInput(t *testing.T) {
	const decls = `<xs:element name="l"><xs:complexType><xs:sequence><xs:element name="n" type="xs:integer" maxOccurs="9"/></xs:sequence></xs:complexType></xs:element>`
	merge := insOne(`<xsl:merge><xsl:merge-source select="l/n"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-source select="10"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-action><xsl:value-of select="current-merge-key()"/>=<xsl:value-of select="count(current-merge-group())"/>;</xsl:merge-action></xsl:merge>`)
	feat := Features{SchemaAware: true}
	insEnv{feat: feat, entry: Entry{SourceValidation: "strict"}}.check(t, []insCase{
		{name: "numbers in order", src: `<l><n>9</n><n>10</n></l>`, sheet: insSchema(decls) + merge, want: "9=1;10=2;"},
		{name: "a document that is not valid", src: `<l><n>x</n></l>`, sheet: insSchema(decls) + merge, code: "XTTE1510"},
		{name: "a document that is not declared", src: `<m/>`, sheet: insSchema(decls) + merge, code: "XTTE1512"},
		{name: "a stylesheet without a schema", src: `<l><n>9</n></l>`, sheet: insOne(`<xsl:value-of select="l/n instance of element(n, xs:untyped)"/>`), want: "true"},
	})
	insEnv{feat: feat, entry: Entry{SourceValidation: "lax"}}.check(t, []insCase{
		{name: "lax, not declared", src: `<m/>`, sheet: insSchema(decls) + insOne(`<xsl:value-of select="name(*)"/>`), want: "m"},
		{name: "lax, not valid", src: `<l><n>x</n></l>`, sheet: insSchema(decls) + merge, code: "XTTE1515"},
	})
}

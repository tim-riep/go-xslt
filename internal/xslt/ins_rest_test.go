package xslt

import "testing"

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
		{name: "an array of two values as a key", sheet: merge(`select="1"><xsl:merge-key select="[., .]"/>`, `select="1">`+dot, show), code: "XTTE2230"},
		{name: "an empty array as a key", sheet: merge(`select="1"><xsl:merge-key select="[]"/>`, `select="1">`+dot, show), want: "1 0 ;1 0 1 ;"},
		{name: "two values as a key", sheet: merge(`select="1"><xsl:merge-key select="., ."/>`, `select="1">`+dot, show), code: "XTTE2230"},
		{name: "an error in a key", sheet: merge(`select="1"><xsl:merge-key select="1 idiv 0"/>`, `select="1">`+dot, show), code: "FOAR0001"},
		{name: "an error in a key's body", sheet: merge(`select="1"><xsl:merge-key><xsl:sequence select="1 idiv 0"/></xsl:merge-key>`, `select="1">`+dot, show), code: "FOAR0001"},
		{name: "a key of attributes and text", sheet: merge(`select="1"><xsl:merge-key select="."/>`, `for-each-item="1, 3" select="., . + 1">`+dot, show), want: "1 1 1 ;2 0 1 ;3 0 1 ;4 0 1 ;"},
		{name: "an error in for-each-item", sheet: merge(`for-each-item="1 idiv 0" select=".">`+dot, `select="1">`+dot, show), code: "FOAR0001"},
		{name: "an error in for-each-source", sheet: merge(`for-each-source="string(1 idiv 0)" select=".">`+dot, `select="1">`+dot, show), code: "FOAR0001"},
		{name: "a node as for-each-source", src: `<r>none.xml</r>`, sheet: merge(`for-each-source="." select=".">`+dot, `select="1">`+dot, show), code: "FODC0002"},
		{name: "a function as for-each-source", sheet: merge(`for-each-source="abs#1" select=".">`+dot, `select="1">`+dot, show), code: "FOTY0013"},
		{name: "a merge-source alone", sheet: insOne(`<xsl:merge-source select="1"/>`), code: "XTSE0010"},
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

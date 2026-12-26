package xslt

import (
	"strconv"
	"strings"
	"testing"
)

// Constructed content (XSLT 3.0 §5.7), copying (§11.9) and the values of
// typed bodies (§9.3, §10.1.1), in the places where the kind of item or the
// kind of destination decides.
func TestCoreConstruction(t *testing.T) {
	const src = `<r xmlns:p="urn:p" x="1"><!--c--><?pi v?>t<a>1</a></r>`
	var manyAttrs strings.Builder
	for i := 1; i <= 12; i++ {
		n := strconv.Itoa(i)
		manyAttrs.WriteString(`<xsl:attribute name="p:a` + n + `" namespace="urn:n` + n + `" select="` + n + `"/>`)
	}
	many := ""
	for i := 0; i < 40; i++ {
		many += "<i/>"
	}
	coreRun(t, []coreCase{
		// §5.7.1: an atomic value next to another is separated by a space,
		// next to a node it is not.
		{name: "copied atomic values", body: `<e><xsl:for-each select="1, 2, 'x'"><xsl:copy/></xsl:for-each></e>`, want: `<e>1 2 x</e>`},
		{name: "deep-copied atomic values", body: `<e><xsl:for-each select="1, 2, 'x'"><xsl:copy-of select="."/></xsl:for-each></e>`, want: `<e>1 2 x</e>`},
		{name: "atomic value, text node, atomic value", body: `<e><xsl:sequence select="1"/><xsl:text>|</xsl:text><xsl:sequence select="2, 3"/></e>`, want: `<e>1|2 3</e>`},
		{name: "copy a namespace node after a child", src: src, body: `<e><b/><xsl:for-each select="/*/namespace::p"><xsl:copy/></xsl:for-each></e>`, code: "XTDE0410"},
		{name: "copy a namespace node", src: src, body: `<e><xsl:for-each select="/*/namespace::p"><xsl:copy/></xsl:for-each></e>`, want: `<e xmlns:p="urn:p"/>`},
		{name: "copy-of a namespace node", src: src, body: `<e><xsl:copy-of select="/*/namespace::p"/></e>`, want: `<e xmlns:p="urn:p"/>`},
		{name: "copy-of a namespace node after a child", src: src, body: `<e><b/><xsl:copy-of select="/*/namespace::p"/></e>`, code: "XTDE0410"},
		{name: "namespace node in a typed variable", src: src, body: `<xsl:variable name="n" as="node()*"><xsl:copy-of select="/*/namespace::p"/></xsl:variable><xsl:value-of select="count($n), $n ! name()"/>`, want: `1 p`},
		{name: "sequence of an attribute after a child", src: src, body: `<xsl:variable name="v" as="item()*" select="/*/@x, 1"/><e><b/><xsl:sequence select="$v"/></e>`, code: "XTDE0410"},
		{name: "map after a node in element content", body: `<e><xsl:sequence select="/*/a, map{}"/></e>`, code: "XTDE0450"},
		// §11.9.2: a document node stays one in a sequence and dissolves in
		// content.
		{name: "document nodes in a sequence", body: `<xsl:variable name="d" as="document-node()*"><xsl:copy-of select="/, /"/></xsl:variable><xsl:value-of select="count($d), $d[1] is $d[2], $d[1]/r/comment(), $d[2]/r/processing-instruction()"/>`, src: src, want: `2 false c v`},
		{name: "a document in content", body: `<e><xsl:copy-of select="/"/></e>`, src: `<r><!--c--><?pi v?>t<a>1</a></r>`, want: `<e><r><!--c--><?pi v?>t<a>1</a></r></e>`},
		{name: "fn:copy-of keeps every kind of node", body: `<xsl:copy-of select="copy-of(/)"/>`, src: `<r x="1"><!--c--><?pi v?>t<a>1</a></r>`, want: `<r x="1"><!--c--><?pi v?>t<a>1</a></r>`},
		// §11.3, namespace fixup: every attribute gets a prefix of its own.
		{name: "one prefix for twelve namespaces", body: `<xsl:variable name="e"><e>` + manyAttrs.String() + `</e></xsl:variable><xsl:value-of select="count($e/e/@*), count(distinct-values($e/e/@*/prefix-from-QName(node-name()))), count(distinct-values($e/e/@*/namespace-uri())), string-join($e/e/@*, '-')"/>`, want: `12 12 12 1-2-3-4-5-6-7-8-9-10-11-12`},
		// §11.2: an unprefixed name takes the default namespace in scope.
		{name: "xsl:element in the default namespace", body: `<x xmlns="urn:d"><xsl:element name="y"/></x>`, want: `<x xmlns="urn:d"><y/></x>`},
		{name: "forty children", body: `<xsl:template match="/"><xsl:apply-templates/></xsl:template><xsl:template match="@*|node()"><xsl:copy><xsl:apply-templates select="@*, node()"/></xsl:copy></xsl:template>`, src: "<r>" + many + "</r>", want: "<r>" + many + "</r>"},
		{name: "inherit-namespaces no", body: `<p:o xmlns:p="urn:p" xsl:inherit-namespaces="no"><xsl:copy-of select="/*/a"/></p:o>`, src: `<r><a/></r>`, want: `<p:o xmlns:p="urn:p"><a/></p:o>`},
		{name: "copy from a tree without inherited namespaces", body: `<xsl:variable name="v"><p:o xmlns:p="urn:p" xsl:inherit-namespaces="no"><xsl:copy-of select="/r/a"/></p:o></xsl:variable><xsl:for-each select="$v/*/a"><xsl:copy/></xsl:for-each>`, src: `<r><a/></r>`, want: `<a/>`},
		// base-uri of a copy: that of the original (§11.9.1), unless the copy
		// has an xml:base of its own.
		{name: "base-uri of a copy with xml:base", body: `<xsl:variable name="c" as="element()"><xsl:copy-of select="/r/a"/></xsl:variable><xsl:value-of select="base-uri($c)"/>`, src: `<r xml:base="http://x/y/"><a xml:base="z/"/></r>`, want: `~z/`},
		{name: "base-uri of a copy", body: `<xsl:variable name="c" as="element()"><xsl:copy-of select="/r/a"/></xsl:variable><xsl:value-of select="base-uri($c)"/>`, src: `<r xml:base="http://x/y/"><a/></r>`, want: `http://x/y/`},
		// Unparsed entities go with a copied document (§11.9.1).
		{name: "unparsed entities of a copy", body: `<xsl:variable name="c" as="document-node()"><xsl:copy-of select="/"/></xsl:variable><xsl:variable name="d" as="document-node()"><xsl:copy select="/"><r/></xsl:copy></xsl:variable><xsl:for-each select="$c, $d"><xsl:value-of select="unparsed-entity-uri('e'), unparsed-entity-public-id('e')" separator=","/>;</xsl:for-each>`,
			src: `<!DOCTYPE r [<!NOTATION n SYSTEM "n"><!ENTITY e PUBLIC "pub" "http://x/e.gif" NDATA n>]><r/>`, want: `http://x/e.gif,pub;http://x/e.gif,pub;`},
		// disable-output-escaping survives in the result of a typed template.
		{name: "d-o-e of a typed template", body: `<xsl:template match="/"><e><xsl:call-template name="t"/></e></xsl:template><xsl:template name="t" as="text()"><xsl:value-of select="'&lt;b/>'" disable-output-escaping="yes"/></xsl:template>`, want: `<e><b/></e>`},
		{name: "xsl:text as the value of a namespace", body: `<e><xsl:namespace name="q"><xsl:sequence select="/r/a/text()"/></xsl:namespace></e>`, src: `<r><a>urn:q</a></r>`, want: `<e xmlns:q="urn:q"/>`},
		// §5.8.2: simple content.
		{name: "simple content, zero-length text nodes", body: `<xsl:variable name="z" as="text()*"><xsl:value-of select="'a'"/><xsl:value-of select="''"/><xsl:value-of select="'b'"/></xsl:variable><e a="{$z}"/>`, want: `<e a="ab"/>`},
		{name: "simple content of an array", body: `<xsl:value-of select="[1, (2, 3), []], 4" separator="-"/>`, want: `1-2-3-4`},
		{name: "sequence value of an array", body: `<xsl:value-of select="[1, (2, 3)]"/>`, want: `1 2 3`},
		{name: "value-of selected nodes with a map among them", body: `<xsl:value-of select="1, map{}"/>`, code: "FOTY0013"},
		{name: "value-of a carried function", body: `<xsl:for-each select="map{}, 1"><xsl:value-of select="."/></xsl:for-each>`, code: "FOTY0013"},
	})
}

// xsl:for-each over items that are no nodes (§7): the context item is the
// item itself, whatever its type.
func TestCoreForEachItems(t *testing.T) {
	coreRun(t, []coreCase{
		{name: "maps, arrays and functions", body: `<xsl:for-each select="map{'a': 1}, [2, 3], true#0, /*, 4"><xsl:value-of select="position(), last(), . instance of map(*), . instance of array(*), . instance of function(*), . instance of node()"/>;</xsl:for-each>`,
			want: `1 5 true false true false;2 5 false true true false;3 5 false false true false;4 5 false false false true;5 5 false false false false;`},
		{name: "QNames", body: `<xsl:for-each select="xs:QName('xs:a'), QName('urn:q', 'q:b')"><xsl:value-of select="namespace-uri-from-QName(.)"/>;</xsl:for-each>`, want: `http://www.w3.org/2001/XMLSchema;urn:q;`},
		{name: "sorted maps", body: `<xsl:for-each select="map{'a': 2}, map{'a': 1}"><xsl:sort select="?a"/><xsl:value-of select="?a"/></xsl:for-each>`, want: `12`},
		{name: "empty", body: `<e><xsl:for-each select="()">x</xsl:for-each></e>`, want: `<e/>`},
	})
}

// xsl:sort (§13.1): the types of the keys, the collation and the attributes.
func TestCoreSortKeys(t *testing.T) {
	sorted := func(sel, sort string) string {
		return `<xsl:for-each select="` + sel + `"><xsl:sort ` + sort + `/><xsl:value-of select="."/>,</xsl:for-each>`
	}
	const ci = "http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive"
	coreRun(t, []coreCase{
		{body: sorted(`xs:date('2020-01-02'), xs:date('2019-01-02'), ()`, ``), want: `2019-01-02,2020-01-02,`},
		{body: sorted(`2, 10, 1`, `data-type="text"`), want: `1,10,2,`},
		{body: sorted(`'2', '10', '1'`, `data-type="number"`), want: `1,2,10,`},
		{body: sorted(`'b', 'A', 'a', 'B'`, `case-order="upper-first"`), want: `A,a,B,b,`},
		{body: sorted(`'b', 'A', 'a', 'B'`, `case-order="lower-first"`), want: `a,A,b,B,`},
		// case-order says nothing under a collation of its own; the sort is stable.
		{body: sorted(`'b', 'a', 'A', 'B'`, `case-order="upper-first" collation="`+ci+`"`), want: `a,A,b,B,`},
		{body: sorted(`1, 2`, `select="., 'x'"`), code: "XTTE1020"},
		{body: sorted(`1, 2`, `select="map{}"`), code: "FOTY0013"},
		{body: sorted(`1, 'a'`, ``), code: "XTDE1030"},
		{body: sorted(`1, 2`, `order="{'up'}"`), code: "XTDE0030"},
		{body: sorted(`1, 2`, `lang="{'1x'}"`), code: "XTDE0030"},
		{body: sorted(`1, 2`, `collation="urn:none"`), code: "XTDE1035"},
		// Keys of which some are missing: the empty sequence sorts first.
		{name: "dates, some missing", src: `<r><i d="2020-01-01">b</i><i>x</i><i d="2019-01-01">a</i><i>y</i></r>`,
			body: `<xsl:for-each select="/r/i"><xsl:sort select="@d/xs:date(.)"/><xsl:value-of select="."/></xsl:for-each>`, want: `xyab`},
		// Two keys that are nodes.
		{name: "two node keys", src: `<r><i a="2" b="1"/><i a="1" b="2"/><i a="1" b="1"/></r>`,
			body: `<xsl:for-each select="/r/i"><xsl:sort select="@a"/><xsl:sort select="@b" order="descending"/><xsl:value-of select="@a || @b"/>,</xsl:for-each>`, want: `12,11,21,`},
		{name: "xsl:sort content", body: `<xsl:for-each select="3, 1, 2"><xsl:sort><xsl:choose><xsl:when test=". = 1">z</xsl:when><xsl:otherwise><xsl:value-of select="'a' || ."/></xsl:otherwise></xsl:choose></xsl:sort><xsl:value-of select="."/></xsl:for-each>`, want: `231`},
	})
	// More than 65,536 items.
	coreRun(t, []coreCase{{name: "seventy thousand items", body: `<xsl:variable name="s" as="xs:integer*"><xsl:perform-sort select="1 to 70000"><xsl:sort select="-."/></xsl:perform-sort></xsl:variable><xsl:value-of select="count($s), $s[1], $s[70000]"/>`, want: `70000 70000 1`}})
}

// Template parameters (§10.1.1, §10.1.2) and typed templates (§6.1).
func TestCoreTemplateParameters(t *testing.T) {
	call := func(params, decl, tmplAttrs string) string {
		return `<xsl:template match="/"><xsl:call-template name="t">` + params + `</xsl:call-template></xsl:template><xsl:template name="t" ` + tmplAttrs + `>` + decl + `</xsl:template>`
	}
	six, sixDecl := "", ""
	for _, n := range []string{"a", "b", "c", "d", "e", "g"} {
		six += `<xsl:with-param name="` + n + `" select="'` + n + `'"/>`
		sixDecl += `<xsl:param name="` + n + `"/>`
	}
	coreRun(t, []coreCase{
		{name: "six parameters", body: call(six, sixDecl+`<xsl:value-of select="$a, $b, $c, $d, $e, $g" separator=""/>`, ``), want: `abcdeg`},
		{name: "tunnel parameter of the wrong type", body: call(`<xsl:with-param name="p" select="'x'" tunnel="yes"/>`, `<xsl:param name="p" as="xs:integer" tunnel="yes"/><xsl:value-of select="$p"/>`, ``), code: "XTTE0590"},
		{name: "tunnel parameter converted", body: call(`<xsl:with-param name="p" select="xs:untypedAtomic('3')" tunnel="yes"/>`, `<xsl:param name="p" as="xs:integer" tunnel="yes"/><xsl:value-of select="$p + 1"/>`, ``), want: `4`},
		{name: "required tunnel parameter", body: call(``, `<xsl:param name="p" required="yes" tunnel="yes"/><xsl:value-of select="$p"/>`, ``), code: "XTDE0700"},
		{name: "required parameter of a rule", body: `<xsl:template match="/"><xsl:apply-templates/></xsl:template><xsl:template match="*"><xsl:param name="p" required="yes"/></xsl:template>`, code: "XTDE0700"},
		{name: "with-param the template lacks", body: call(`<xsl:with-param name="q" select="1"/>`, `<xsl:param name="p"/>`, ``), code: "XTSE0680"},
		{name: "unknown template", body: `<xsl:call-template name="none"/>`, code: "XTSE0650"},
		{name: "a name under another prefix", body: `<xsl:template match="/"><xsl:call-template name="g:t" xmlns:g="urn:f"/></xsl:template><xsl:template name="f:t"><ok/></xsl:template><xsl:template name="other"/>`, want: `<ok/>`},
		// Typed templates: each shape of body.
		{name: "variable then value", body: call(``, `<xsl:variable name="v" select="2"/><xsl:sequence select="$v * 2"/>`, `as="xs:integer"`), want: `4`},
		{name: "literal content", body: call(``, `<x/>`, `as="element()"`), want: `<x/>`},
		{name: "text converted", body: call(``, `12`, `as="xs:integer"`), want: `12`},
		{name: "empty branch", body: call(``, `<xsl:if test="0"><x/></xsl:if>`, `as="element()?"`), want: ``},
		{name: "calls an untyped template", body: `<xsl:template name="u"><y/></xsl:template>` + call(``, `<xsl:call-template name="u"/>`, `as="element()"`), want: `<y/>`},
		{name: "calls a typed template", body: `<xsl:template name="u" as="xs:integer"><xsl:sequence select="1"/></xsl:template>` + call(``, `<xsl:call-template name="u"/>`, `as="xs:integer"`), want: `1`},
		{name: "a rule with a result of the wrong type", body: `<xsl:template match="/" as="xs:integer"><xsl:sequence select="'x'"/></xsl:template>`, code: "XTTE0505"},
		{name: "a rule with content of the wrong type", body: `<xsl:template match="/" as="xs:integer">x</xsl:template>`, code: "XTTE0505"},
		// Long values bound to typed parameters: checked, converted, refused.
		{name: "a long value", body: `<xsl:template match="/"><xsl:variable name="v" select="1 to 200"/><xsl:call-template name="t"><xsl:with-param name="p" select="$v"/></xsl:call-template></xsl:template><xsl:template name="t"><xsl:param name="p" as="xs:integer*"/><xsl:param name="n" select="3"/><xsl:value-of select="count($p)"/>;<xsl:if test="$n > 0"><xsl:call-template name="t"><xsl:with-param name="p" select="$p"/><xsl:with-param name="n" select="$n - 1"/></xsl:call-template></xsl:if></xsl:template>`, want: `200;200;200;200;`},
		{name: "a long value to convert", body: call(`<xsl:with-param name="p" select="(1 to 200) ! xs:untypedAtomic(.)"/>`, `<xsl:param name="p" as="xs:integer*"/><xsl:value-of select="sum($p)"/>`, ``), want: `20100`},
		{name: "a long value of the wrong type", body: call(`<xsl:with-param name="p" select="(1 to 200) ! string(.)"/>`, `<xsl:param name="p" as="xs:integer*"/><xsl:value-of select="sum($p)"/>`, ``), code: "XTTE0590"},
	})
}

// Variables: a frame with many of them, and a value that is never used.
func TestCoreVariables(t *testing.T) {
	decl, sum := "", "0"
	for i := 1; i <= 30; i++ {
		n := strconv.Itoa(i)
		decl += `<xsl:variable name="v` + n + `" select="` + n + `"/>`
		sum += " + $v" + n
	}
	coreRun(t, []coreCase{
		{name: "thirty variables", body: decl + `<xsl:value-of select="` + sum + `"/>`, want: "465"},
		{name: "thirty variables, one shadowed", body: decl + `<xsl:for-each select="1, 2"><xsl:variable name="v3" select="100 * ."/><xsl:value-of select="$v3, $v30"/>;</xsl:for-each><xsl:value-of select="$v3"/>`, want: "100 30;200 30;3"},
		{name: "thirty variables, one bound again", body: decl + `<xsl:variable name="v3" select="$v3 + 1"/><xsl:value-of select="$v3"/>`, want: "4"},
		{name: "unused variable reading a global", body: `<xsl:variable name="g" select="1"/><xsl:variable name="f:h" select="1"/><xsl:template match="/"><xsl:variable name="u" select="$g + $f:h"/><ok/></xsl:template>`, want: "<ok/>"},
		// §3.10: under forwards compatible behaviour the undeclared variable
		// is an error only when it is evaluated.
		{name: "undeclared variable in a later version", body: `<xsl:template match="/" version="4.0"><xsl:variable name="u" select="$none"/><ok/></xsl:template>`, code: "XPST0008"},
		{name: "a value of content converted", body: `<xsl:variable name="v" as="xs:integer*"><xsl:sequence select="1"/><xsl:value-of select="'2'"/></xsl:variable><xsl:value-of select="sum($v)"/>`, want: "3"},
		{name: "a zero-length text node alone", body: `<xsl:variable name="v"><xsl:value-of select="''"/></xsl:variable><xsl:value-of select="count($v/node())"/>`, want: "0"},
	})
}

// Keys (§20.2): the kinds of nodes they index and the values they compare.
func TestCoreKeys(t *testing.T) {
	const src = `<r xmlns:p="urn:p"><a k="1">x</a><b k="2"/><!--c--><?pi v?><a k="1">y</a></r>`
	coreRun(t, []coreCase{
		{name: "any node", src: src, body: `<xsl:key name="k" match="node()" use="name()"/><xsl:template match="/"><xsl:value-of select="count(key('k', 'a')), count(key('k', '')), count(key('k', 'pi'))"/></xsl:template>`, want: `2 3 1`},
		{name: "attributes", src: src, body: `<xsl:key name="k" match="@*" use="."/><xsl:template match="/"><xsl:value-of select="key('k', '1')/../name(), key('k', 1)/name()"/></xsl:template>`, want: `a a`},
		{name: "namespace nodes", src: src, body: `<xsl:key name="k" match="namespace-node()" use="name()"/><xsl:template match="/"><xsl:value-of select="count(key('k', 'p'))"/></xsl:template>`, want: `4`},
		{name: "a pattern with a predicate that keeps its context", src: src, body: `<xsl:key name="k" match="*[(for $f in function($n) { $n } return $f(@k)) = '1']" use="name()"/><xsl:template match="/"><xsl:value-of select="count(key('k', 'a')), count(key('k', 'b'))"/></xsl:template>`, want: `2 0`},
		{name: "a pattern that raises errors matches nothing", src: src, body: `<xsl:key name="k" match="*[1 idiv (count(@k) - 1)]" use="'x'"/><xsl:template match="/"><xsl:value-of select="count(key('k', 'x'))"/></xsl:template>`, want: `0`},
		{name: "two definitions, one node twice", src: src, body: `<xsl:key name="k" match="a" use="@k"/><xsl:key name="k" match="a[1]|b" use="'1'"/><xsl:template match="/"><xsl:value-of select="key('k', '1')/name()"/></xsl:template>`, want: `a b a`},
		{name: "a circular pattern", src: src, body: `<xsl:key name="k" match="a[key('k', '1')]" use="@k"/><xsl:template match="/"><xsl:value-of select="count(key('k', '1'))"/></xsl:template>`, code: "XTDE0640"},
		{name: "two keys by turns", src: src, body: `<xsl:key name="k" match="a" use="@k"/><xsl:key name="l" match="b" use="@k"/><xsl:key name="m" match="*" use="@k"/><xsl:template match="/"><xsl:value-of select="for $i in 1 to 3 return (count(key('k', '1')), count(key('l', '2')), count(key('m', '1')))"/></xsl:template>`, want: `2 1 2 2 1 2 2 1 2`},
		{name: "content as the key value", src: src, body: `<xsl:key name="k" match="a"><xsl:value-of select="@k, text()" separator=""/></xsl:key><xsl:template match="/"><xsl:value-of select="key('k', '1y')"/></xsl:template>`, want: `y`},
		{name: "many values", src: src, body: `<xsl:key name="k" match="r" use="1 to 2000"/><xsl:template match="/"><xsl:value-of select="count(key('k', 1999)), count(key('k', (5, 6))), count(key('k', 2001))"/></xsl:template>`, want: `1 1 0`},
	})
}

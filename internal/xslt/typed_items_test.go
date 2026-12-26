package xslt

import "testing"

const typedSrc = `<r><i n="10" k="b">ten</i><i n="9" k="a">nine</i><i n="2.5" k="b">x</i></r>`

// TestItemsKeepTheirType: the sequence a sequence constructor makes holds the
// items its instructions gave, whatever the instruction (XSLT 3.0 §5.7): an
// xs:double stays one, a QName keeps its namespace, an array is one item.
func TestItemsKeepTheirType(t *testing.T) {
	value := func(body string) string {
		return `
<xsl:template match="." mode="z"><xsl:sequence select="."/></xsl:template>
<xsl:function name="f:v" as="item()*"><xsl:param name="d"/><xsl:for-each select="$d">` + body + `</xsl:for-each></xsl:function>
<xsl:function name="f:w"><xsl:param name="d"/><xsl:for-each select="$d">` + body + `</xsl:for-each></xsl:function>
<xsl:template match="/"><xsl:variable name="v" as="item()*">` + body + `</xsl:variable>
<xsl:value-of select="for $v in ([$v], [f:v(/)], [f:w(/)]) return string-join($v?* ! serialize(., map{'method':'adaptive'}), ';')" separator="|"/></xsl:template>`
	}
	var cases []specCase
	for _, c := range [][3]string{
		{`two instructions`, `<xsl:sequence select="1e0"/><xsl:sequence select="2, 'a'"/>`, `1.0e0;2;"a"`},
		{`xsl:for-each`, `<xsl:for-each select="1 to 2"><xsl:sequence select="1e0, ."/></xsl:for-each>`, `1.0e0;1;1.0e0;2`},
		{`xsl:copy-of`, `<xsl:copy-of select="1e0, 2, [3]"/>`, `1.0e0;2;[3]`},
		{`xsl:evaluate`, `<xsl:evaluate xpath="'1e0, [1, 2], true()'"/>`, `1.0e0;[1,2];true()`},
		{`xsl:try`, `<xsl:try><xsl:sequence select="xs:date('2024-01-01'), 1e0"/><xsl:catch/></xsl:try>`, `xs:date("2024-01-01");1.0e0`},
		{`xsl:catch`, `<xsl:try select="error()"><xsl:catch select="1e0, [2]"/></xsl:try>`, `1.0e0;[2]`},
		{`xsl:perform-sort`, `<xsl:perform-sort select="10, 9, 1e2"><xsl:sort/></xsl:perform-sort>`, `9;10;1.0e2`},
		{`xsl:perform-sort body`, `<xsl:perform-sort><xsl:sort/><xsl:sequence select="10, 9, 1e2"/></xsl:perform-sort>`, `9;10;1.0e2`},
		{`xsl:where-populated`, `<xsl:where-populated><xsl:sequence select="'', 1e0, 2"/></xsl:where-populated>`, `1.0e0;2`},
		{`xsl:on-empty`, `<xsl:sequence select="()"/><xsl:on-empty select="1e0, 2"/>`, `1.0e0;2`},
		{`xsl:iterate`, `<xsl:iterate select="1e0, 'a'"><xsl:sequence select="."/></xsl:iterate>`, `1.0e0;"a"`},
		{`xsl:for-each-group`, `<xsl:for-each-group select="1e0, 2, 1" group-by="."><xsl:sequence select="current-grouping-key(), count(current-group())"/></xsl:for-each-group>`, `1.0e0;2;2;1`},
		{`xsl:analyze-string`, `<xsl:analyze-string select="'a1'" regex="\d"><xsl:matching-substring><xsl:sequence select="., number(.)"/></xsl:matching-substring></xsl:analyze-string>`, `"1";1.0e0`},
		{`xsl:merge`, `<xsl:merge><xsl:merge-source select="3e0, 4"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-action><xsl:sequence select="., current-merge-key()"/></xsl:merge-action></xsl:merge>`, `3.0e0;3.0e0;4;4`},
		{`xsl:apply-templates`, `<xsl:apply-templates select="1e0, 'a'" mode="z"/>`, `1.0e0;"a"`},
		{`QName`, `<xsl:for-each select="1 to 2"><xsl:sequence select="QName('urn:p','p:n')"/></xsl:for-each>`, `Q{urn:p}n;Q{urn:p}n`},
	} {
		cases = append(cases, specCase{name: c[0], src: typedSrc, sheet: value(c[1]), want: c[2] + "|" + c[2] + "|" + c[2]})
	}
	specRunAll(t, "", cases)
}

// TestNodesKeepTheirIdentity: these instructions return nodes of the source, not copies.
func TestNodesKeepTheirIdentity(t *testing.T) {
	var cases []specCase
	for _, c := range [][3]string{
		{`xsl:try`, `<xsl:try select="r/i[1], r/i[1]/@n"><xsl:catch/></xsl:try>`, `true false`},
		{`xsl:catch`, `<xsl:try select="error()"><xsl:catch select="r/i[1]"/></xsl:try>`, `true`},
		{`xsl:evaluate`, `<xsl:evaluate xpath="'r/i'" context-item="/"/>`, `true true true`},
		{`xsl:perform-sort`, `<xsl:perform-sort select="r/i"><xsl:sort select="@k"/></xsl:perform-sort>`, `true true true`},
		{`xsl:perform-sort body`, `<xsl:perform-sort><xsl:sort select="@k"/><xsl:sequence select="r/i"/></xsl:perform-sort>`, `true true true`},
		{`xsl:on-empty`, `<xsl:on-empty select="r/i[1]"/>`, `true`},
		{`beside xsl:on-empty`, `<xsl:sequence select="r/i[1]"/><xsl:on-empty select="1"/>`, `true`},
		{`xsl:where-populated`, `<xsl:where-populated><xsl:sequence select="r/i[1]"/></xsl:where-populated>`, `true`},
	} {
		cases = append(cases, specCase{name: c[0], src: typedSrc, want: c[2], sheet: `
<xsl:template match="/"><xsl:variable name="v" as="item()*">` + c[1] + `</xsl:variable><xsl:value-of select="$v ! (.. is /r)"/></xsl:template>`})
	}
	specRunAll(t, "", cases)
}

// TestItemsAsContent: the same sequences as the content of an element (§5.7.1).
func TestItemsAsContent(t *testing.T) {
	var cases []specCase
	for _, c := range [][3]string{
		{`xsl:try with an attribute`, `<xsl:try><xsl:attribute name="a" select="1"/><xsl:text>t</xsl:text><xsl:catch/></xsl:try>`, `<e a="1">t</e>`},
		{`xsl:try between atomic values`, `<xsl:sequence select="1"/><xsl:try><xsl:sequence select="2"/><xsl:catch/></xsl:try><xsl:sequence select="3"/>`, `<e>1 2 3</e>`},
		{`xsl:try between texts`, `<xsl:text>a</xsl:text><xsl:try><xsl:text>b</xsl:text><xsl:catch/></xsl:try><xsl:sequence select="'c'"/>`, `<e>abc</e>`},
		{`xsl:try with a namespace`, `<xsl:try><xsl:namespace name="q" select="'urn:q'"/><xsl:sequence select="r/i[1]/@k"/><xsl:catch/></xsl:try>`, `<e xmlns:q="urn:q" k="b"/>`},
		{`xsl:try with a document node`, `<xsl:try><xsl:document><z/><xsl:text>q</xsl:text></xsl:document><xsl:catch/></xsl:try>`, `<e><z/>q</e>`},
		{`xsl:where-populated between atomic values`, `<xsl:sequence select="1"/><xsl:where-populated><xsl:sequence select="2, '', 3"/></xsl:where-populated><xsl:sequence select="4"/>`, `<e>1 2 3 4</e>`},
		{`attributes sorted`, `<xsl:perform-sort select="r/i[1]/@*"><xsl:sort select="name()"/></xsl:perform-sort>`, `<e k="b" n="10"/>`},
		{`xsl:evaluate gives an array`, `<xsl:evaluate xpath="'r/i[1]/@n, 1, [2, [3]]'" context-item="/"/>`, `<e n="10">1 2 3</e>`},
		{`empty document beside xsl:on-empty`, `<xsl:document/><xsl:on-empty select="1"/>`, `<e>1</e>`},
	} {
		cases = append(cases, specCase{name: c[0], src: typedSrc, want: c[2], sheet: specXML(`
<xsl:template match="/"><e>` + c[1] + `</e></xsl:template>`)})
	}
	cases = append(cases, specCase{name: "attribute after a child", src: typedSrc, code: "XTDE0410", sheet: specXML(`
<xsl:template match="/"><e><a/><xsl:try><xsl:attribute name="a" select="1"/><xsl:catch errors="XYZ"/></xsl:try></e></xsl:template>`)})
	specRunAll(t, "", cases)
}

// TestSortByValue: a sort key is compared by its type when there is no
// data-type (§13.1.2), for items and for groups, and xsl:sort without a select
// or a body means select="." (§13.1.1).
func TestSortByValue(t *testing.T) {
	var cases []specCase
	for _, c := range [][2]string{
		{`<xsl:for-each select="10, 9, 2.5, 1e2"><xsl:sort/><xsl:value-of select="., ''"/></xsl:for-each>`, `2.5 9 10 100 `},
		{`<xsl:for-each select="xs:date('2020-01-01'), xs:date('-0002-01-01')"><xsl:sort/><xsl:value-of select="., ''"/></xsl:for-each>`, `-0002-01-01 2020-01-01 `},
		{`<xsl:for-each-group select="10, 9, 2.5, 100" group-by="."><xsl:sort/><xsl:value-of select="., ''"/></xsl:for-each-group>`, `2.5 9 10 100 `},
		{`<xsl:for-each-group select="10, 9, 100" group-by="."><xsl:sort select="current-grouping-key()" order="descending"/><xsl:value-of select="., ''"/></xsl:for-each-group>`, `100 10 9 `},
		{`<xsl:for-each-group select="10, 9, 100" group-by="."><xsl:sort><xsl:sequence select="-current-grouping-key()"/></xsl:sort><xsl:value-of select="., ''"/></xsl:for-each-group>`, `100 10 9 `},
		{`<xsl:for-each-group select="r/i" group-by="@n"><xsl:sort select="current-grouping-key()"/><xsl:value-of select="@n, ''"/></xsl:for-each-group>`, `10 2.5 9 `},
		{`<xsl:for-each-group select="r/i" group-by="@k"><xsl:sort select="count(current-group())"/><xsl:value-of select="@k, ''"/></xsl:for-each-group>`, `a b `},
	} {
		cases = append(cases, specCase{name: c[0], src: typedSrc, want: c[1], sheet: `<xsl:template match="/">` + c[0] + `</xsl:template>`})
	}
	cases = append(cases, specCase{name: "keys of two types", src: typedSrc, code: "XTDE1030", sheet: `
<xsl:template match="/"><xsl:for-each-group select="1, 'a'" group-by="."><xsl:sort select="current-grouping-key()"/>x</xsl:for-each-group></xsl:template>`})
	specRunAll(t, "", cases)
}

// TestMergeInFunction: the current merge group and key belong to the
// xsl:merge-action, wherever the xsl:merge stands, and are absent in a function
// called from it (§15.2).
func TestMergeInFunction(t *testing.T) {
	merge := func(body string) string {
		return `
<xsl:function name="f:k"><xsl:sequence select="current-merge-key()"/></xsl:function>
<xsl:function name="f:m"><xsl:merge><xsl:merge-source select="3, 4"><xsl:merge-key select="."/></xsl:merge-source>
  <xsl:merge-action><xsl:sequence select="` + body + `"/></xsl:merge-action></xsl:merge></xsl:function>
<xsl:template match="/"><xsl:value-of select="f:m()"/></xsl:template>`
	}
	specRunAll(t, "", []specCase{
		{name: "in the function", sheet: merge("current-merge-key(), count(current-merge-group())"), want: "3 1 4 1"},
		{name: "in a function called", sheet: merge("f:k()"), code: "XTDE3510"},
	})
}

// TestConstructedContentIsNormal: finished content holds no zero-length text
// node and no two text nodes side by side, and a text node made of a number is
// a text node like any other (XSLT 3.0 §5.7.1, steps 5, 7 and 8).
func TestConstructedContentIsNormal(t *testing.T) {
	const items = `a<xsl:sequence select="1, 2"/><xsl:text>b</xsl:text><xsl:value-of select="''"/><xsl:value-of select="3"/>`
	const empty = `<xsl:value-of select="''"/><xsl:sequence select="''"/><xsl:text/>`
	const show = `<xsl:template name="show"><xsl:param name="v"/>
<xsl:value-of select="for $n in $v return string-join((count($n/node()), $n/node() ! ('[' || . || ']' || (data(.) instance of xs:untypedAtomic))))" separator=";"/></xsl:template>`
	var cases []specCase
	for _, c := range []struct{ name, before, after, want, wantEmpty string }{
		{`literal element`, `<q>`, `</q>`, `1[a1 2b3]true`, `0`},
		{`xsl:element`, `<xsl:element name="q">`, `</xsl:element>`, `1[a1 2b3]true`, `0`},
		{`xsl:copy`, `<xsl:copy select="/r">`, `</xsl:copy>`, `1[a1 2b3]true`, `0`},
		{`xsl:copy of a document`, `<xsl:copy>`, `</xsl:copy>`, `1[a1 2b3]true`, `0`},
		{`xsl:document`, `<xsl:document>`, `</xsl:document>`, `1[a1 2b3]true`, `0`},
		{`beside elements`, `<q><xsl:text/><p/>`, `<p/>c</q>`, `4[]true[a1 2b3]true[]true[c]true`, `3[]true[]true[c]true`},
	} {
		for _, b := range [][2]string{{items, c.want}, {empty, c.wantEmpty}} {
			cases = append(cases, specCase{name: c.name, src: typedSrc, want: b[1], sheet: show + `
<xsl:template match="/"><xsl:variable name="v" as="node()">` + c.before + b[0] + c.after + `</xsl:variable><xsl:call-template name="show"><xsl:with-param name="v" select="$v"/></xsl:call-template></xsl:template>`})
		}
	}
	cases = append(cases,
		specCase{name: "variable", src: typedSrc, want: `1[a1 2b3]true;0`, sheet: show + `
<xsl:template match="/"><xsl:variable name="v">` + items + `</xsl:variable><xsl:variable name="w">` + empty + `</xsl:variable><xsl:call-template name="show"><xsl:with-param name="v" select="$v, $w"/></xsl:call-template></xsl:template>`},
		specCase{name: "a document between two numbers", src: typedSrc, want: `12|12|12|152|12|132|1 2`, sheet: `
<xsl:template match="/"><xsl:variable name="d" as="document-node()"><xsl:document/></xsl:variable><xsl:variable name="e" as="document-node()"><xsl:document><xsl:sequence select="5"/></xsl:document></xsl:variable><xsl:variable name="v">
<a><xsl:sequence select="1"/><xsl:document/><xsl:sequence select="2"/></a><a><xsl:copy-of select="1, $d, 2"/></a>
<a><xsl:sequence select="1"/><xsl:copy select="$d"/><xsl:sequence select="2"/></a><a><xsl:sequence select="1, $e, 2"/></a>
<a><xsl:try select="1, $d, 2"><xsl:catch/></xsl:try></a><a><xsl:sequence select="1"/><xsl:document><xsl:sequence select="3"/></xsl:document><xsl:sequence select="2"/></a>
<a><xsl:where-populated><xsl:sequence select="1, $d, 2"/></xsl:where-populated></a></xsl:variable>
<xsl:value-of select="$v/a" separator="|"/></xsl:template>`},
		specCase{name: "empty document is vacuous", src: typedSrc, want: `E`, sheet: `
<xsl:template match="/"><out><xsl:document>` + empty + `</xsl:document><xsl:on-empty>E</xsl:on-empty></out></xsl:template>`})
	specRunAll(t, "", cases)
}

// TestConstructedNodesAreDistinct: the nodes of a constructed tree have an
// identity of their own and an order (generate-id, <<, union, grouping),
// whatever the tree came from.
func TestConstructedNodesAreDistinct(t *testing.T) {
	const inner = `&lt;xsl:stylesheet version='3.0' xmlns:xsl='http://www.w3.org/1999/XSL/Transform' xmlns:xs='http://www.w3.org/2001/XMLSchema'>&lt;xsl:template match='/'>&lt;e>&lt;x/>&lt;/e>&lt;e/>&lt;/xsl:template>&lt;xsl:template name='xsl:initial-template' as='element()*'>&lt;e>&lt;x/>&lt;/e>&lt;e/>&lt;/xsl:template>&lt;/xsl:stylesheet>`
	var cases []specCase
	for _, c := range [][2]string{
		{`analyze-string`, `analyze-string('a1b2', '(\d)')`},
		{`map entry`, `$m?1`},
		{`accumulator`, `$d/r/accumulator-before('a')`},
		{`typed accumulator`, `$d/r/accumulator-before('b')`},
		{`transform, a document`, `transform(map{'stylesheet-text': $i, 'source-node': $d})?output`},
		{`transform, raw`, `transform(map{'stylesheet-text': $i, 'source-node': $d, 'delivery-format': 'raw'})?output`},
		{`transform, a typed template`, `transform(map{'stylesheet-text': $i, 'initial-template': QName('http://www.w3.org/1999/XSL/Transform', 'initial-template'), 'delivery-format': 'raw'})?output`},
		{`json-to-xml`, `json-to-xml('[1, 2]')`},
		{`parse-xml-fragment`, `parse-xml-fragment('&lt;a/>&lt;b/>')`},
	} {
		cases = append(cases, specCase{name: c[0], src: typedSrc, sheet: `<xsl:accumulator name="a" initial-value="()"><xsl:accumulator-rule match="r"><e><x/></e><e/></xsl:accumulator-rule></xsl:accumulator>
<xsl:accumulator name="b" initial-value="()" as="element()*"><xsl:accumulator-rule match="r"><e><x/></e><e/></xsl:accumulator-rule></xsl:accumulator>
<xsl:mode use-accumulators="#all"/>
<xsl:template match="/"><xsl:variable name="d" select="."/><xsl:variable name="i">` + inner + `</xsl:variable>
<xsl:variable name="m" as="map(*)"><xsl:map><xsl:map-entry key="1"><e><x/></e><e/></xsl:map-entry></xsl:map></xsl:variable>
<xsl:variable name="n" select="(` + c[1] + `)/descendant-or-self::node()"/>
<xsl:value-of select="count($n) gt 1, count(distinct-values($n/generate-id())) = count($n), count(($n | reverse($n))) = count($n), every $p in 2 to count($n) satisfies $n[$p - 1] &lt;&lt; $n[$p]"/></xsl:template>`,
			want: "true true true true"})
	}
	specRunAll(t, "", cases)
}

// TestMapEntriesGoToTheirMap: an xsl:map-entry belongs to the xsl:map whose
// sequence constructor it is part of; anywhere else it is a map of its own
// (XSLT 3.0 §21.3).
func TestMapEntriesGoToTheirMap(t *testing.T) {
	const fns = `<xsl:function name="f:g" as="map(*)"><xsl:map-entry key="2" select="3"/></xsl:function>
<xsl:function name="f:h" as="map(*)"><xsl:map><xsl:map-entry key="7" select="8"/><xsl:sequence select="f:g()"/></xsl:map></xsl:function>
<xsl:template name="t"><xsl:map-entry key="20" select="3"/></xsl:template>`
	show := func(body, show string) string {
		return fns + `<xsl:template match="/"><xsl:variable name="m" as="map(*)"><xsl:map>` + body + `</xsl:map></xsl:variable><xsl:value-of select="` + show + `" separator=" "/></xsl:template>`
	}
	const keys = `sort(for $k in map:keys($m) return string($k))`
	specRunAll(t, "", []specCase{
		{name: "a function called on the way", src: typedSrc, sheet: show(`<xsl:map-entry key="1" select="f:g()"/>`, `$m?1?2, map:size($m)`), want: "3 1"},
		{name: "a variable's body", src: typedSrc, sheet: show(`<xsl:variable name="x" as="map(*)"><xsl:map-entry key="5" select="6"/></xsl:variable><xsl:map-entry key="1" select="$x"/>`, `$m?1?5, map:size($m)`), want: "6 1"},
		{name: "an entry in an entry", src: typedSrc, sheet: show(`<xsl:map-entry key="1"><xsl:map-entry key="3" select="4"/></xsl:map-entry>`, `$m?1?3, map:size($m)`), want: "4 1"},
		{name: "every way to give an entry", src: typedSrc, sheet: show(`<xsl:for-each select="11 to 12"><xsl:map-entry key="." select="."/></xsl:for-each><xsl:call-template name="t"/><xsl:sequence select="f:h()"/><xsl:try><xsl:map-entry key="9" select="1"/><xsl:catch/></xsl:try><xsl:map-entry key="8" select="f:h()?7"/>`, keys), want: "11 12 2 20 7 8 9"},
		{name: "keys", src: typedSrc, sheet: show(`<xsl:map-entry key="/r/i[1]/@n" select="4"><xsl:fallback/></xsl:map-entry>`, `map:keys($m) instance of xs:string`), want: "true"},
		{name: "a node in a map", src: typedSrc, sheet: show(`<e/><xsl:map-entry key="1" select="4"/>`, `$m?1`), code: "XTTE3375"},
		{name: "text in a map", src: typedSrc, sheet: show(`<xsl:map-entry key="1" select="4"/>text`, `$m?1`), code: "XTTE3375"},
		{name: "two maps with a key", src: typedSrc, sheet: show(`<xsl:map-entry key="2" select="4"/><xsl:sequence select="f:g()"/>`, `$m?1`), code: "XTDE3365"},
	})
}

// Attributes, namespace nodes and items that are no nodes, at their place in a
// sequence (XSLT 3.0 §5.7.1, §5.7.2, §5.5.3).
func TestPlaceInContent(t *testing.T) {
	const sort = `<xsl:template name="v" as="item()*"><xsl:copy-of select="/r/i[1]"/><xsl:sequence select="/r/i/@n"/></xsl:template>`
	in := func(body string) string { return sort + `<xsl:template match="/">` + body + `</xsl:template>` }
	const kinds = `<xsl:value-of select="$v ! (if (. instance of element()) then 'e' else if (. instance of attribute()) then 'a' else if (. instance of namespace-node()) then 'n' else 't')" separator=""/>`
	seq := func(body string) string {
		return in(`<xsl:variable name="v" as="item()*">` + body + `</xsl:variable>` + kinds)
	}
	ser := func(body string) string {
		return in(`<xsl:variable name="v">` + body + `</xsl:variable><xsl:value-of select="serialize($v)"/>`)
	}
	const late = "XTDE0410"
	specRunAll(t, "", []specCase{
		{name: "a namespace after a child", src: typedSrc, sheet: in(`<o>x<xsl:namespace name="p" select="'u'"/></o>`), code: late},
		{name: "an attribute after a child", src: typedSrc, sheet: in(`<o><e/><xsl:attribute name="p" select="'u'"/></o>`), code: late},
		{name: "after an empty text node", src: typedSrc, sheet: ser(`<o><xsl:value-of select="()"/><xsl:document/><xsl:attribute name="p" select="'u'"/></o>`), want: `<o p="u"/>`},
		{name: "in what a template returns", src: typedSrc, sheet: in(`<o><xsl:call-template name="v"/></o>`), code: late},
		{name: "in xsl:try", src: typedSrc, sheet: in(`<o>x<xsl:try><xsl:sequence select="/r/i/@n"/><xsl:catch/></xsl:try></o>`), code: late},
		{name: "in a copied document", src: typedSrc, sheet: in(`<xsl:variable name="v" as="item()*"><xsl:copy><xsl:sequence select="/r/i/@n"/></xsl:copy></xsl:variable>` + kinds), code: "XTDE0420"},
		{name: "namespaces in their place", src: typedSrc, sheet: seq(`<e/><xsl:namespace name="p" select="'u'"/><e/><xsl:attribute name="a"/><xsl:namespace name="p" select="'w'"/>x`), want: "eneant"},
		{name: "in xsl:where-populated", src: typedSrc, sheet: seq(`<xsl:where-populated><e/><e>x</e><xsl:namespace name="p" select="'u'"/><e>x</e></xsl:where-populated>`), want: "ene"},
		{name: "attributes in simple content", src: typedSrc, sheet: ser(`<o><xsl:attribute name="v" separator="-"><xsl:sequence select="1"/><xsl:attribute name="x" select="2"/><xsl:sequence select="3"/><xsl:namespace name="p" select="'u'"/></xsl:attribute></o>`), want: `<o v="1-2-3-u"/>`},
		{name: "a processing instruction", src: typedSrc, sheet: ser(`<xsl:processing-instruction name=" p " select="'  a ?> '"/>`), want: `<?p a ? > ?>`},
		{name: "a comment", src: typedSrc, sheet: ser(`<xsl:comment select="'a---'"/>`), want: `<!--a- - - -->`},
		{name: "node() matches nodes only", src: typedSrc, sheet: `<xsl:template match="/"><xsl:apply-templates select="1, /r/i[1], 'x'" mode="m"/></xsl:template><xsl:template match="node()|text()" mode="m">N</xsl:template><xsl:template match=".[. instance of xs:anyAtomicType]" mode="m">A</xsl:template>`, want: "ANA"},
		{name: "kind-only rules", src: typedSrc, sheet: `<xsl:template match="/"><xsl:apply-templates select="1, /r/i[1], 'x'" mode="m"/></xsl:template><xsl:template match="." priority="-9" mode="m">A</xsl:template><xsl:template match="node()|text()" mode="m">N</xsl:template>`, want: "ANA"},
		{name: "groups", src: typedSrc, sheet: in(`<xsl:for-each-group select="1, /r/i[1], 2, 3" group-starting-with="node()"><xsl:value-of select="count(current-group())"/></xsl:for-each-group>`), want: "13"},
	})
}

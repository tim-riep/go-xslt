package xslt

import (
	"strings"
	"testing"
)

// TestInsMerge: xsl:merge (XSLT 3.0 §15).
func TestInsMerge(t *testing.T) {
	dir := t.TempDir()
	specWrite(t, dir, "a.xml", `<l><e k="1">a1</e><e k="3">a3</e></l>`)
	specWrite(t, dir, "b.xml", `<l><e k="2">b2</e><e k="3">b3</e></l>`)
	merge := func(key1, key2, sel1, sel2, action string) string {
		return insOne(`<xsl:merge><xsl:merge-source name="a" select="` + sel1 + `"><xsl:merge-key ` + key1 + `/></xsl:merge-source>` +
			`<xsl:merge-source name="b" select="` + sel2 + `"><xsl:merge-key ` + key2 + `/></xsl:merge-source><xsl:merge-action>` + action + `</xsl:merge-action></xsl:merge>`)
	}
	show := `[<xsl:value-of select="current-merge-key()"/>:<xsl:value-of select="current-merge-group()" separator="+"/>]`
	insEnv{dir: dir}.check(t, []insCase{
		{"integers", merge(`select="."`, `select="."`, "1, 3, 5", "2, 3", show), "", "[1:1][2:2][3:3+3][5:5]", ""},
		{"numbers as numbers", merge(`select="."`, `select="."`, "2, 10", "9, 10.0", show), "", "[2:2][9:9][10:10+10]", ""},
		{"dates", merge(`select="."`, `select="."`, "xs:date('2001-01-01'), xs:date('2003-01-01')", "xs:date('2002-01-01')", show), "",
			"[2001-01-01:2001-01-01][2002-01-01:2002-01-01][2003-01-01:2003-01-01]", ""},
		{"empty keys come first", merge(`select="xs:integer(.[. gt 1])"`, `select="."`, "1, 4", "2, 3", show), "", "[:1][2:2][3:3][4:4]", ""},
		{"empty date keys come first", merge(`select="xs:date(.[. ne '']) "`, `select="xs:date(.)"`, "'', '2004-01-01'", "'2002-01-01'", show), "",
			"[:][2002-01-01:2002-01-01][2004-01-01:2004-01-01]", ""},
		{"descending", merge(`select="." order="descending"`, `select="." order="{'descending'}"`, "5, 3, 1", "3, 2", show), "", "[5:5][3:3+3][2:2][1:1]", ""},
		{"case-order", merge(`select="." lang="en" case-order="upper-first"`, `select="." lang="en" case-order="upper-first"`, "'A', 'b'", "'a', 'B'", show), "",
			"[A:A][a:a][B:B][b:b]", ""},
		{"named groups", merge(`select="."`, `select="."`, "1, 3", "2, 3",
			`(<xsl:value-of select="count(current-merge-group('a')), count(current-merge-group('b'))"/>)`), "", "(1 0)(0 1)(1 1)", ""},
		{"group of a source there is not", merge(`select="."`, `select="."`, "1", "2", `<xsl:value-of select="current-merge-group('c')"/>`), "", "", "XTDE3490"},
		{"key body", insOne(`<xsl:merge><xsl:merge-source select="'b', 'c'"><xsl:merge-key><xsl:value-of select="."/></xsl:merge-key></xsl:merge-source><xsl:merge-source select="'a'"><xsl:merge-key><xsl:value-of select="."/></xsl:merge-key></xsl:merge-source><xsl:merge-action><xsl:value-of select="current-merge-key()"/></xsl:merge-action></xsl:merge>`), "", "abc", ""},
		{"two keys", insOne(`<xsl:merge><xsl:merge-source select="(1,2),(2,1)"><xsl:merge-key select="1"/><xsl:merge-key select="'x'"/></xsl:merge-source><xsl:merge-action><xsl:value-of select="current-merge-key()"/>:<xsl:value-of select="count(current-merge-group())"/></xsl:merge-action></xsl:merge>`), "", "1 x:4", ""},
		{"sort-before-merge", insOne(`<xsl:merge><xsl:merge-source select="3,1,2" sort-before-merge="yes"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-action><xsl:value-of select="."/></xsl:merge-action></xsl:merge>`), "", "123", ""},
		{"not sorted", insOne(`<xsl:merge><xsl:merge-source select="3,1,2" sort-before-merge="no"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-action><xsl:value-of select="."/></xsl:merge-action></xsl:merge>`), "", "", "XTDE2220"},
		{"for-each-source", insOne(`<xsl:merge><xsl:merge-source for-each-source="'a.xml', 'b.xml'" select="l/e"><xsl:merge-key select="xs:integer(@k)"/></xsl:merge-source><xsl:merge-action>` + show + `</xsl:merge-action></xsl:merge>`), "", "[1:a1][2:b2][3:a3+b3]", ""},
		{"for-each-item with nodes and values", insOne(`<xsl:merge><xsl:merge-source for-each-item="//x, 2" select="string(.)"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-action>` + show + `</xsl:merge-action></xsl:merge>`), "<d><x>1</x><x>3</x></d>", "[1:1][2:2][3:3]", ""},
		{"for-each-source not there", insOne(`<xsl:merge><xsl:merge-source for-each-source="'zz.xml'" select="l/e"><xsl:merge-key select="@k"/></xsl:merge-source><xsl:merge-action>1</xsl:merge-action></xsl:merge>`), "", "", "FODC0002"},
		{"for-each-source no string", insOne(`<xsl:merge><xsl:merge-source for-each-source="1 to 5" select="l/e"><xsl:merge-key select="@k"/></xsl:merge-source><xsl:merge-action>1</xsl:merge-action></xsl:merge>`), "", "", "XPTY0004"},
		{"for-each-source a map", insOne(`<xsl:merge><xsl:merge-source for-each-source="map{}" select="l/e"><xsl:merge-key select="@k"/></xsl:merge-source><xsl:merge-action>1</xsl:merge-action></xsl:merge>`), "", "", "FOTY0013"},
		{"key of two items", merge(`select="., ."`, `select="."`, "1", "2", show), "", "", "XTTE1020"},
		{"key is a map", merge(`select="map{}"`, `select="."`, "1", "2", show), "", "", "FOTY0013"},
		{"keys of two types", merge(`select="."`, `select="string(.)"`, "1", "2", show), "", "", "XTTE2230"},
		{"empty key beside keys of two types", merge(`select="xs:integer(.[. gt 1])"`, `select="string(.)"`, "1, 2", "2", show), "", "", "XTTE2230"},

		// XTDE2210 / XTSE2200: the keys of the sources must agree.
		{"order differs", merge(`select="."`, `select="." order="descending"`, "1", "2", show), "", "", "XTDE2210"},
		{"collation differs", merge(`select="."`, `select="." collation="http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive"`, "1", "2", show), "", "", "XTDE2210"},
		{"case-order differs", merge(`select="."`, `select="." case-order="upper-first"`, "1", "2", show), "", "", "XTDE2210"},
		{"collation differs, computed", merge(`select="." collation="{'http://www.w3.org/2005/xpath-functions/collation/codepoint'}"`, `select="." collation="{'http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive'}"`, "1", "2", show), "", "", "XTDE2210"},
		{"case-order differs, computed", merge(`select="." case-order="{'upper-first'}"`, `select="." case-order="{'lower-first'}"`, "1", "2", show), "", "", "XTDE2210"},
		{"lang differs, computed", merge(`select="." lang="{'de'}"`, `select="." lang="{'en'}"`, "1", "2", show), "", "", "XTDE2210"},
		{"data-type differs, computed", merge(`select="." data-type="{'text'}"`, `select="." data-type="{'number'}"`, "1", "2", show), "", "", "XTDE2210"},
		{"order invalid, computed", merge(`select="." order="{'up'}"`, `select="." order="{'up'}"`, "1", "2", show), "", "", "XTDE0030"},
		{"lang invalid, computed", merge(`select="." lang="{'4 2'}"`, `select="." lang="{'4 2'}"`, "1", "2", show), "", "", "XTDE0030"},
		{"unknown collation", merge(`select="." collation="urn:none"`, `select="." collation="urn:none"`, "1", "2", show), "", "", "XTDE1035"},

		{"no source", insOne(`<xsl:merge><xsl:merge-action>1</xsl:merge-action></xsl:merge>`), "", "", "XTSE0010"},
		{"no key", insOne(`<xsl:merge><xsl:merge-source select="1"/><xsl:merge-action>1</xsl:merge-action></xsl:merge>`), "", "", "XTSE0010"},
		{"fallback inside", insOne(`<xsl:merge><xsl:merge-source select="1"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-action>1</xsl:merge-action><xsl:fallback>2</xsl:fallback></xsl:merge>`), "", "1", ""},
		{"merge-action outside", insOne(`<xsl:merge-action>1</xsl:merge-action>`), "", "", "XTSE0010"},
	})
}

// TestInsTryCatch: xsl:try and xsl:catch (XSLT 3.0 §8.3).
func TestInsTryCatch(t *testing.T) {
	try := func(body, catches string) string { return insOne(`<xsl:try>` + body + catches + `</xsl:try>`) }
	const errNS = ` xmlns:err="http://www.w3.org/2005/xqt-errors"`
	insEnv{}.check(t, []insCase{
		{"no errors attribute", try(`<xsl:sequence select="1 idiv 0"/>`, `<xsl:catch>c</xsl:catch>`), "", "c", ""},
		{"empty errors attribute", try(`<xsl:sequence select="1 idiv 0"/>`, `<xsl:catch errors="">c</xsl:catch>`), "", "c", ""},
		{"prefix:*", try(`<xsl:sequence select="1 idiv 0"/>`, `<xsl:catch errors="f:*">f</xsl:catch><xsl:catch errors="err:*"`+errNS+`>e</xsl:catch>`), "", "e", ""},
		{"*:name", try(`<xsl:sequence select="error(xs:QName('f:x'))"/>`, `<xsl:catch errors="*:y">y</xsl:catch><xsl:catch errors="*:x">x</xsl:catch>`), "", "x", ""},
		{"Q{uri}name", try(`<xsl:sequence select="error(xs:QName('f:x'))"/>`, `<xsl:catch errors="Q{urn:g}x">g</xsl:catch><xsl:catch errors="Q{urn:f}x">f</xsl:catch>`), "", "f", ""},
		{"none matches", try(`<xsl:sequence select="error(xs:QName('f:x'))"/>`, `<xsl:catch errors="f:y">y</xsl:catch>`), "", "", "x"},
		{"code, description and value", try(`<xsl:sequence select="error(xs:QName('f:x'), 'why', 7)"/>`, `<xsl:catch`+errNS+`><xsl:value-of select="local-name-from-QName($err:code), $err:description, $err:value"/></xsl:catch>`), "", "x why 7", ""},
		{"error without a code", try(`<xsl:sequence select="error()"/>`, `<xsl:catch`+errNS+`><xsl:value-of select="local-name-from-QName($err:code)"/></xsl:catch>`), "", "FOER0000", ""},
		{"place of the error", `<xsl:template match="/">
<xsl:try><xsl:variable name="v" select="1"/>
<xsl:sequence select="$v idiv 0"/>
<xsl:catch` + errNS + `><xsl:value-of select="$err:line-number instance of xs:integer, $err:column-number instance of xs:integer, $err:line-number, $err:module"/></xsl:catch></xsl:try></xsl:template>`,
			"", "true true 5", ""},
		{"place of an error in the select", insOne(`<xsl:try select="1 idiv 0"><xsl:catch` + errNS + `><xsl:value-of select="$err:line-number, empty($err:module) or $err:module instance of xs:string"/></xsl:catch></xsl:try>`), "", "3 true", ""},
		{"rollback-output yes", insOne(`<xsl:try rollback-output="yes">a<xsl:sequence select="1 idiv 0"/><xsl:catch>c</xsl:catch></xsl:try>`), "", "c", ""},
		{"rollback-output no, output written", insOne(`<xsl:try rollback-output="no">a<xsl:sequence select="1 idiv 0"/><xsl:catch>c</xsl:catch></xsl:try>`), "", "", "XTDE3530"},
		{"rollback-output no, nothing written", insOne(`<xsl:try rollback-output="no"><xsl:sequence select="1 idiv 0"/><xsl:catch>c</xsl:catch></xsl:try>`), "", "c", ""},
		{"tail position in a try", insOne(`<xsl:iterate select="1 to 3"><xsl:try><xsl:value-of select="."/><xsl:if test=". = 2"><xsl:break/></xsl:if><xsl:catch>c</xsl:catch></xsl:try></xsl:iterate>`), "", "12", ""},
		{"catch outside", insOne(`<xsl:catch>c</xsl:catch>`), "", "", "XTSE0010"},
		{"variables of the body", insOne(`<xsl:try><xsl:variable name="x" select="1"/><xsl:sequence select="$x idiv 0"/><xsl:catch select="$x"/></xsl:try>`), "", "", "XPST0008"},
	})
	// The module and the line, where the place of the stylesheet is known.
	dir := t.TempDir()
	rr, err := insEnv{dir: dir}.run(insOne(`<xsl:try select="1 idiv 0"><xsl:catch`+errNS+` select="$err:module"/></xsl:try>`), "")
	if err != nil || !strings.HasSuffix(rr.Output, "/main.xsl") {
		t.Errorf("$err:module = %q, %v; want the stylesheet's URI", rr.Output, err)
	}
}

// TestInsConditionalContent: xsl:where-populated, xsl:on-empty and
// xsl:on-non-empty (XSLT 3.0 §8.4).
func TestInsConditionalContent(t *testing.T) {
	x := func(body string) string { return specXML(insOne(body)) }
	seq := func(body string) string { // how many items, and which
		return insOne(`<xsl:variable name="v" as="item()*">` + body + `</xsl:variable><xsl:value-of select="count($v), $v ! (if (. instance of node()) then name(.) else if (. instance of function(*)) then 'f' else string(.))" separator="|"/>`)
	}
	insEnv{}.check(t, []insCase{
		{"attribute kept", x(`<a><xsl:where-populated><xsl:attribute name="x" select="1"/></xsl:where-populated></a>`), "", `<a x="1"/>`, ""},
		{"empty attribute dropped", x(`<a><xsl:where-populated><xsl:attribute name="x" select="''"/><xsl:attribute name="y" select="2"/></xsl:where-populated></a>`), "", `<a y="2"/>`, ""},
		{"empty element dropped", x(`<a><xsl:where-populated><b><xsl:value-of select="''"/></b><c>1</c></xsl:where-populated></a>`), "", `<a><c>1</c></a>`, ""},
		{"empty comment dropped", x(`<a><xsl:where-populated><xsl:comment/><xsl:comment>c</xsl:comment><xsl:processing-instruction name="p"/></xsl:where-populated></a>`), "", `<a><!--c--></a>`, ""},
		{"places of the attributes and namespaces", seq(`<xsl:where-populated><xsl:sequence select="'', 'a'"/><xsl:attribute name="x" select="1"/><xsl:sequence select="''"/><xsl:namespace name="n" select="'urn:n'"/><xsl:sequence select="'z'"/><xsl:attribute name="w" select="1"/></xsl:where-populated>`), "",
			"5|a|x|n|z|w", ""},
		{"trailing namespace", seq(`<xsl:where-populated><xsl:sequence select="'a', ''"/><xsl:namespace name="n" select="'urn:n'"/></xsl:where-populated>`), "", "2|a|n", ""},
		{"maps and arrays", seq(`<xsl:where-populated><xsl:sequence select="map{}, map{1:2}"/></xsl:where-populated>`), "", "1|f", ""},
		{"arrays", seq(`<xsl:where-populated><xsl:sequence select="[], [()], [''], [[]], [map{}], [//none], [1]"/></xsl:where-populated>`), "", "1|f", ""},
		{"array of a map", seq(`<xsl:where-populated><xsl:sequence select="[map{1:2}], [upper-case#1], [//e], [//f]"/></xsl:where-populated>`), "<d><e/><f>1</f></d>", "3|f|f|f", ""},
		{"function", seq(`<xsl:where-populated><xsl:sequence select="upper-case#1"/></xsl:where-populated>`), "", "1|f", ""},
		{"node by reference", seq(`<xsl:where-populated><xsl:sequence select="//e, //f"/></xsl:where-populated>`), "<d><e/><f>1</f></d>", "1|f", ""},

		{"on-empty", x(`<a><xsl:value-of select="''"/><xsl:on-empty>none</xsl:on-empty></a>`), "", `<a>none</a>`, ""},
		{"on-empty not needed", x(`<a><xsl:value-of select="1"/><xsl:on-empty>none</xsl:on-empty></a>`), "", `<a>1</a>`, ""},
		{"on-non-empty", x(`<a><xsl:on-non-empty>[</xsl:on-non-empty><xsl:value-of select="1"/><xsl:on-non-empty>]</xsl:on-non-empty></a>`), "", `<a>[1]</a>`, ""},
		{"on-non-empty not needed", x(`<a><xsl:on-non-empty>[</xsl:on-non-empty><xsl:value-of select="()"/><xsl:on-non-empty>]</xsl:on-non-empty></a>`), "", `<a/>`, ""},
		// §5.7.1: an array is replaced by its members, however it came there.
		{"array in a try", x(`<a><xsl:try><xsl:sequence select="[1, [2]]"/><xsl:catch/></xsl:try></a>`), "", `<a>1 2</a>`, ""},
		{"array in where-populated", x(`<a><xsl:where-populated><xsl:sequence select="0, [1, 2]"/></xsl:where-populated></a>`), "", `<a>0 1 2</a>`, ""},
		{"array in the result", x(`<xsl:sequence select="[1, 2]"/>`), "", `1 2`, ""},
		{"array in a document", x(`<xsl:document><xsl:sequence select="[1, 2]"/></xsl:document>`), "", `1 2`, ""},
		{"function in the result", x(`<xsl:sequence select="upper-case#1"/>`), "", ``, "SENR0001"},
		{"function in an array in the result", x(`<xsl:copy-of select="[1, upper-case#1]"/>`), "", ``, "SENR0001"},
		{"empty document node", x(`<a><xsl:document/><xsl:on-empty>none</xsl:on-empty></a>`), "", `<a>none</a>`, ""},
		{"empty arrays", x(`<a><xsl:sequence select="[], ['', '']"/><xsl:on-empty>none</xsl:on-empty></a>`), "", `<a>none</a>`, ""},
		{"array of a value", x(`<a><xsl:sequence select="['', 1]"/><xsl:on-empty>none</xsl:on-empty></a>`), "", `<a> 1</a>`, ""},
		{"array of an element", x(`<a><xsl:sequence select="[//e]"/><xsl:on-empty>none</xsl:on-empty></a>`), "<d><e/></d>", `<a><e/></a>`, ""},
		{"array of an empty text node", x(`<xsl:variable name="t" as="node()"><xsl:value-of select="''"/></xsl:variable><a><xsl:sequence select="[$t]"/><xsl:on-empty>none</xsl:on-empty></a>`), "", `<a>none</a>`, ""},
		{"empty strings in arrays", x(`<a><xsl:sequence select="[''], '', ['', ['']]"/><xsl:on-empty>none</xsl:on-empty></a>`), "", `<a>none</a>`, ""},
		{"array of a map", x(`<a><xsl:sequence select="[map{}]"/><xsl:on-empty>none</xsl:on-empty></a>`), "", "", "XTDE0450"},
		// A map is content the element cannot have, not "nothing".
		{"map", x(`<a><xsl:sequence select="map{}"/><xsl:on-empty>none</xsl:on-empty></a>`), "", "", "XTDE0450"},

		{"namespace fixup", specXML(insOne(`<p:a xmlns:p="urn:p" xsl:exclude-result-prefixes="p"><xsl:namespace name="p" select="'urn:q'"/></p:a>`)), "", `~urn:q`, ""},
		{"namespace conflict", specXML(insOne(`<p:a xmlns:p="urn:p"><xsl:namespace name="p" select="'urn:q'"/></p:a>`)), "", "", "XTDE0430"},
		{"namespace after a child", specXML(insOne(`<a>x<xsl:namespace name="p" select="'urn:q'"/></a>`)), "", "", "XTDE0410"},
	})
}

// TestInsIterate: xsl:iterate (XSLT 3.0 §8.7).
func TestInsIterate(t *testing.T) {
	insEnv{}.check(t, []insCase{
		{"three parameters", insOne(`<xsl:iterate select="1 to 4"><xsl:param name="a" select="0"/><xsl:param name="b" select="0"/><xsl:param name="c" select="0"/><xsl:on-completion select="$a, $b, $c"/><xsl:next-iteration><xsl:with-param name="a" select="$a + ."/><xsl:with-param name="b" select="$a"/><xsl:with-param name="c" select="$b"/></xsl:next-iteration></xsl:iterate>`), "", "10 6 3", ""},
		{"break with a sequence", insOne(`<xsl:iterate select="1 to 4"><xsl:choose><xsl:when test=". = 3"><xsl:break select="'x', 'y'"/></xsl:when><xsl:otherwise><xsl:value-of select="."/><xsl:next-iteration/></xsl:otherwise></xsl:choose></xsl:iterate>`), "", "12x y", ""},
		{"break with a function item", specXML(insOne(`<a><xsl:iterate select="1"><xsl:break select="upper-case#1"/></xsl:iterate></a>`)), "", "", "XTDE0450"},
		{"break with a function item in the result", insOne(`<xsl:iterate select="1"><xsl:break select="upper-case#1"/></xsl:iterate>`), "", "", "SENR0001"},
		{"break with an attribute after a child", specXML(insOne(`<a><xsl:iterate select="d">x<xsl:break select="//@k"/></xsl:iterate></a>`)), `<d k="1"/>`, "", "XTDE0410"},
		{"parameter that cannot be empty", insOne(`<xsl:iterate select="1"><xsl:param name="p" as="xs:integer"/>1</xsl:iterate>`), "", "", "XTSE3520"},
		{"break not in tail position", insOne(`<xsl:iterate select="1"><xsl:break/>x</xsl:iterate>`), "", "", "XTSE3120"},
		{"next-iteration not in tail position", insOne(`<xsl:iterate select="1"><xsl:if test="1"><xsl:next-iteration/>x</xsl:if></xsl:iterate>`), "", "", "XTSE3120"},
		{"break in a choice not in tail position", insOne(`<xsl:iterate select="1"><xsl:choose><xsl:when test="1"><xsl:break/></xsl:when></xsl:choose>x</xsl:iterate>`), "", "", "XTSE3120"},
		{"fallback after the tail position", insOne(`<xsl:iterate select="1 to 3"><xsl:value-of select="."/><xsl:break/><xsl:fallback>x</xsl:fallback></xsl:iterate>`), "", "1", ""},
		{"break below a literal result element", insOne(`<xsl:iterate select="1"><a><xsl:break/></a></xsl:iterate>`), "", "", "XTSE3120"},
		{"on-completion outside", insOne(`<xsl:on-completion>1</xsl:on-completion>`), "", "", "XTSE0010"},
	})
}

// TestInsForEachGroup: xsl:for-each-group (XSLT 3.0 §14).
func TestInsForEachGroup(t *testing.T) {
	g := func(sel, attrs string) string {
		return insOne(`<xsl:for-each-group select="` + sel + `" ` + attrs + `>[<xsl:value-of select="current-grouping-key()"/>:<xsl:value-of select="current-group()"/>]</xsl:for-each-group>`)
	}
	insEnv{}.check(t, []insCase{
		{"no way of grouping", g("1", ""), "", "", "XTSE1080"},
		{"two ways of grouping", g("1", `group-by="1" group-adjacent="1"`), "", "", "XTSE1080"},
		{"starting-with no pattern", g("*", `group-starting-with="1 +"`), "", "", "XTSE0340"},
		{"ending-with no pattern", g("*", `group-ending-with="1 +"`), "", "", "XTSE0340"},
		{"current-group() in the starting pattern", g("*", `group-starting-with="a[current-group()]"`), "", "", "XTSE1060"},
		{"current-grouping-key() in the ending pattern", g("*", `group-ending-with="a[current-grouping-key()]"`), "", "", "XTSE1070"},
		{"unknown collation", g("'a'", `group-by="." collation="{'urn:none'}"`), "", "", "XTDE1110"},
		{"key is a function", g("1", `group-by="upper-case#1"`), "", "", "FOTY0013"},
		{"adjacent key is a function", g("1", `group-adjacent="upper-case#1"`), "", "", "FOTY0013"},
		{"adjacent key of two items", g("1", `group-adjacent="1, 2"`), "", "", "XTTE1100"},
		{"values and nodes", g("//e, 5", `group-by="string(.)"`), "<d><e>5</e><e>6</e></d>", "[5:5 5][6:6]", ""},
		{"composite", g("1 to 6", `group-by=". mod 2, . mod 3" composite="yes"`), "", "[1 1:1][0 2:2][1 0:3][0 1:4][1 2:5][0 0:6]", ""},
		{"composite keys of different length", g("1 to 4", `group-by="1 to (. mod 2)" composite="yes"`), "", "[1:1 3][:2 4]", ""},
		{"composite adjacent keys of different length", g("1, 3, 2, 4", `group-adjacent="1 to (. mod 2)" composite="yes"`), "", "[1:1 3][:2 4]", ""},
		// xs:float('0.1') and 0.1 are equal as grouping keys under eq, which
		// compares them as xs:float (XPath 3.1 §3.7.1 and B.1).
		{"composite with a float", g("1 to 4", `group-by="1, (0.1, xs:float('0.1'), 0.1, 0.2)[current()]" composite="yes"`), "", "[1 0.1:1 2 3][1 0.2:4]", ""},
		{"composite with values of other types", g("1 to 4", `group-by="1, (xs:QName('f:a'), xs:hexBinary('0A'), xs:QName('f:a'), true())[current()]" composite="yes"`), "", "[1 f:a:1 3][1 0A:2][1 true:4]", ""},
		// §14.2.1 and §14.2.2: a function call makes both absent.
		{"no current group in a function called", `<xsl:function name="f:k"><xsl:sequence select="current-group()"/></xsl:function>` + insOne(`<xsl:for-each-group select="1" group-by="1"><xsl:value-of select="f:k()"/></xsl:for-each-group>`), "", "", "XTDE1061"},
		{"the group is back after a function call", `<xsl:function name="f:k"><xsl:sequence select="7"/></xsl:function>` + insOne(`<xsl:for-each-group select="1" group-by="1"><xsl:value-of select="f:k(), current-grouping-key(), current-group()"/></xsl:for-each-group>`), "", "7 1 1", ""},
		{"no current grouping key in a function called", `<xsl:function name="f:k"><xsl:sequence select="current-grouping-key()"/></xsl:function>` + insOne(`<xsl:for-each-group select="1" group-by="1"><xsl:value-of select="f:k()"/></xsl:for-each-group>`), "", "", "XTDE1071"},
	})
}

// TestInsMessageAssert: xsl:message and xsl:assert (XSLT 3.0 §23).
func TestInsMessageAssert(t *testing.T) {
	const catch = `<xsl:catch xmlns:err="http://www.w3.org/2005/xqt-errors"><xsl:value-of select="namespace-uri-from-QName($err:code), local-name-from-QName($err:code), $err:value ! string(.)"/></xsl:catch>`
	const xe = "http://www.w3.org/2005/xqt-errors "
	try := func(body string) string { return insOne(`<xsl:try>` + body + catch + `</xsl:try>`) }
	insEnv{}.check(t, []insCase{
		{"default code", try(`<xsl:message terminate="yes">m</xsl:message>`), "", xe + "XTMM9000 m", ""},
		{"own code", try(`<xsl:message terminate="yes" error-code="f:c">m</xsl:message>`), "", "urn:f c m", ""},
		{"code that is no name", try(`<xsl:message terminate="yes" error-code="4">m</xsl:message>`), "", xe + "XTMM9000 m", ""},
		{"code with an unknown prefix", try(`<xsl:message terminate="yes" error-code="{'zz:c'}">m</xsl:message>`), "", xe + "XTMM9000 m", ""},
		{"assert", try(`<xsl:assert test="1 = 2" select="'why'"/>`), "", xe + "XTMM9001 why", ""},
		{"assert, code that is no name", try(`<xsl:assert test="1 = 2" error-code="{'4'}">w</xsl:assert>`), "", xe + "XTMM9001 w", ""},
		{"assert that holds", insOne(`<xsl:assert test="1 = 1" select="1 idiv 0"/>ok`), "", "ok", ""},
		// An error in the test is a failure of the assertion (§23.2).
		{"error in the test", try(`<xsl:assert test="1 idiv 0">w</xsl:assert>`), "", "~XTMM9001", ""},
		// An error in the content of a message does not stop the
		// transformation (§23.1), whatever the content is.
		{"error in the select", insOne(`<xsl:message select="1 idiv 0"/>ok`), "", "ok", ""},
		{"error in the content", insOne(`<xsl:message><xsl:value-of select="1 idiv 0"/></xsl:message>ok`), "", "ok", ""},
		{"error in the content of the last message", try(`<xsl:message terminate="yes"><xsl:value-of select="1 idiv 0"/></xsl:message>`), "", "~XTMM9000", ""},
		{"error in the select of the last message", try(`<xsl:message terminate="yes" select="1 idiv 0"/>`), "", "~XTMM9000", ""},
		{"error in the text of an assertion", try(`<xsl:assert test="false()" select="1 idiv 0"/>`), "", "~XTMM9001", ""},
		{"error in the content of an assertion", try(`<xsl:assert test="false()"><xsl:value-of select="1 idiv 0"/></xsl:assert>`), "", "~XTMM9001", ""},
		{"a map as a message", insOne(`<xsl:message select="map{1:2}"/>ok`), "", "ok", ""},
		{"terminate invalid", insOne(`<xsl:message terminate="{'perhaps'}">m</xsl:message>`), "", "", "XTDE0030"},
	})
	rr, err := insEnv{}.run(insOne(`<xsl:message select="1, 'a'"/><xsl:message>b<c/></xsl:message>`), "")
	if err != nil || len(rr.Messages) != 2 || rr.Messages[0] != "1 a" || !strings.HasPrefix(rr.Messages[1], "b") {
		t.Errorf("messages %q, %v", rr.Messages, err)
	}
}

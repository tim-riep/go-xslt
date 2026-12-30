package xslt

import (
	"strings"
	"testing"
)

// Rules of the instructions that no case of the W3C suite has: found by comparing
// with a second processor, each settled by the text of XSLT 3.0.
func TestInstructionRules(t *testing.T) {
	const (
		coll = `xml:base="http://www.w3.org/2005/xpath-functions/collation/"`
		ci   = `html-ascii-case-insensitive`
		err  = "! "
	)
	cases := []struct{ name, decls, body, want string }{
		// §9.9: a parameter is visible in the declarations of those that follow it.
		{"iterate parameters", ``, `<xsl:iterate select="1 to 2"><xsl:param name="a" select="1"/><xsl:param name="b" select="$a + 10"/><xsl:on-completion select="$a, $b"/><xsl:value-of select="$b"/>;<xsl:next-iteration><xsl:with-param name="a" select="$b"/></xsl:next-iteration></xsl:iterate>`, "11;11;11 11"},
		{"iterate parameters, an outer one", ``, `<xsl:variable name="a" select="100"/><xsl:iterate select="1"><xsl:param name="a" select="1"/><xsl:param name="b"><xsl:value-of select="$a + 10"/></xsl:param><xsl:value-of select="$a, $b"/></xsl:iterate><xsl:value-of select="$a"/>`, "1 11100"},
		{"iterate parameters, failing", ``, `<xsl:variable name="a" select="'out'"/><xsl:try><xsl:iterate select="1"><xsl:param name="a" select="1"/><xsl:param name="b" select="error()"/><xsl:value-of select="$b"/></xsl:iterate><xsl:catch select="$a"/></xsl:try><xsl:value-of select="$a"/>`, "outout"},
		// §14.3: compared by eq, a node as a string.
		{"group-adjacent, node and string", ``, `<xsl:for-each-group select="//i" group-adjacent="if (position() = 1) then @k else 'a'"><xsl:value-of select="count(current-group())"/>;</xsl:for-each-group>`, "3;"},
		{"group-adjacent, strings", ``, `<xsl:for-each-group select="'a', xs:untypedAtomic('a'), xs:anyURI('a'), 'b'" group-adjacent="."><xsl:value-of select="count(current-group()), current-grouping-key()"/>;</xsl:for-each-group>`, "3 a;1 b;"},
		// §4.1, §13.1.3, §14.2, §20.2.1: a relative collation URI.
		{"sort", ``, `<xsl:for-each select="'b', 'A', 'a', 'B'"><xsl:sort select="." collation="` + ci + `" ` + coll + `/><xsl:value-of select="."/></xsl:for-each>`, "AabB"},
		{"group", ``, `<xsl:for-each-group select="'a', 'A'" group-by="." collation="` + ci + `" ` + coll + `>g</xsl:for-each-group>`, "g"},
		{"key", `<xsl:key name="k" match="i" use="@k" collation="` + ci + `" ` + coll + `/>`, `<xsl:value-of select="count(key('k', 'A'))"/>`, "2"},
		{"merge", ``, `<xsl:merge ` + coll + `><xsl:merge-source select="'a', 'B'"><xsl:merge-key select="." collation="` + ci + `"/></xsl:merge-source><xsl:merge-action><xsl:value-of select="."/></xsl:merge-action></xsl:merge>`, "aB"},
		{"default-collation", ``, `<g xsl:default-collation="nope ` + ci + `" ` + coll + `><xsl:value-of select="'a' = 'A'"/></g>`, `<g ` + coll + `>true</g>`},
		{"no such default-collation", ``, `<g xsl:default-collation="nope"/>`, err + "XTSE0125"},
		// §5.7.3: the XML namespace has the prefix xml.
		{"attribute in the XML namespace", ``, `<t><xsl:attribute name="p:lang" namespace="http://www.w3.org/XML/1998/namespace" select="'de'"/></t>`, `<t xml:lang="de"/>`},
		{"element in the XML namespace", ``, `<xsl:element name="a" namespace="http://www.w3.org/XML/1998/namespace"/>`, `<xml:a/>`},
		// §11.3: xml:id is normalized.
		{"xml:id", `<xsl:attribute-set name="s"><xsl:attribute name="xml:id"> a </xsl:attribute></xsl:attribute-set>`, `<t xml:id="{' a  b '}"/><t><xsl:attribute name="xml:id" select="' q  r '"/></t><t xsl:use-attribute-sets="s"/>`, `<t xml:id="a b"/><t xml:id="q r"/><t xml:id="a"/>`},
		// §25.1.
		{"two results, one URI", ``, `<xsl:result-document href="a.xml"/><xsl:result-document href="./a.xml"/>`, err + "XTDE1490"},
		{"results of two URIs", ``, `<xsl:result-document href="a.xml"/><xsl:result-document href="b.xml"/>x`, "x"},
		{"method", ``, `<xsl:result-document href="a" method="{'nope'}"/>`, err + "XTDE0030"},
		{"method, prefix", ``, `<xsl:result-document href="a" method="{'zz:x'}"/>`, err + "XTDE0290"},
		{"format", ``, `<xsl:result-document href="a" format="{''}"/>`, err + "XTDE1460"},
		// §5.7.1: the zero-length text and the value are not adjacent.
		{"text, attribute, value", ``, `<z><xsl:sequence select="'', //i[1]/@k, 1"/></z>`, `<z k="a">1</z>`},
		// §15.5: the values are compared as the operators compare them.
		{"merge of floats", ``, `<xsl:merge><xsl:merge-source name="a" select="3.3"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-source name="b" select="xs:float('3.3')"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-action>[<xsl:value-of select="count(current-merge-group())"/>]</xsl:merge-action></xsl:merge>`, "[2]"},
		{"catch, errors", ``, `<xsl:try><xsl:catch errors="1a"/></xsl:try>`, err + "XTSE0020"},
		// §8.4: what is written without collectors.
		{"on-empty", ``, `<a><xsl:on-non-empty>[</xsl:on-non-empty><xsl:sequence select="''"/><xsl:sequence select="()"/><xsl:sequence select="1, 2"/><xsl:on-non-empty>,</xsl:on-non-empty><xsl:sequence select="3"/><xsl:on-empty>none</xsl:on-empty></a>`, `<a>[ 1 2,3</a>`},
		{"on-empty, empty", ``, `<a><xsl:on-non-empty>[</xsl:on-non-empty><xsl:sequence select="'', ''"/><xsl:on-empty>none</xsl:on-empty></a>`, `<a>none</a>`},
		{"numbers", ``, `<xsl:number value="1999, 4, 7" format="(I.i-1)"/><xsl:number value="4000" format="i"/><xsl:number value="0" format="1"/>`, "(MCMXCIX.iv-7)40000"},
		// §5.7: what a function has constructed has no parent, whatever its type.
		{"no parent", `<xsl:function name="f:n" as="node()*"><e/><e/></xsl:function><xsl:template match="/e" priority="9">root</xsl:template><xsl:template match="e[preceding-sibling::e]" priority="8">sibling</xsl:template><xsl:template match="e">e</xsl:template><xsl:function name="f:e" as="element()*"><e i="1"/><xsl:if test="true()"><e/><e/></xsl:if></xsl:function>`,
			`<xsl:value-of select="count(f:n()/..), count(f:e()/following-sibling::*), count(f:e()/ancestor-or-self::node()), f:e()/root() instance of element()+"/>;<xsl:apply-templates select="f:n(), f:e()"/>`, "0 0 3 true;eeeee"},
		{"values joined", ``, `<a b="{'x' || //i[1]/@k}"><xsl:value-of select="'x' || 1 || //i[1]/@k"/>b<xsl:text>c</xsl:text><xsl:value-of select="'d'"/></a>`, `<a b="xa">x1abcd</a>`},
	}
	for _, c := range cases {
		rr, e := coreEntry(t, `<xsl:stylesheet version="3.0" xmlns:xsl="`+NS+`" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="urn:f" exclude-result-prefixes="#all"><xsl:output omit-xml-declaration="yes"/>`+c.decls+`<xsl:template match="/">`+c.body+`</xsl:template></xsl:stylesheet>`, `<r><i k="a"/><i k="b"/><i k="a"/></r>`, Entry{})
		got := ""
		if e != nil {
			got = err + e.Error()
		} else {
			got = rr.Output
		}
		got = strings.ReplaceAll(got, "\n", "")
		if want := c.want; got != want && !(strings.HasPrefix(want, err) && strings.Contains(got, want[2:])) {
			t.Errorf("%s: got %q, want %q", c.name, got, want)
		}
	}
}

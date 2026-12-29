package xslt

import "testing"

// A raw result is the sequence the invoked component returned (F&O 3.1 §16.3.2):
// text nodes that stand beside each other in it are items of their own, while
// those of a document are one node.
func TestTransformRawKeepsTextNodes(t *testing.T) {
	const inner = `<xsl:variable name="s"><xsl:element name="xsl:stylesheet"><xsl:attribute name="version">3.0</xsl:attribute>
		<xsl:element name="xsl:template"><xsl:attribute name="name">t</xsl:attribute><xsl:attribute name="as">text()*</xsl:attribute>
			<xsl:element name="xsl:text">a</xsl:element><xsl:element name="xsl:text">b</xsl:element></xsl:element></xsl:element></xsl:variable>`
	sheet := func(format string) string {
		return `<xsl:template match="/">` + inner + `<xsl:variable name="r" select="transform(map{'stylesheet-node':$s, 'initial-template':QName('','t'), 'delivery-format':'` + format + `'})?output"/>
			<xsl:value-of select="count($r), count($r/node()), string-join($r ! string(), '|')"/></xsl:template>`
	}
	insEnv{}.check(t, []insCase{
		{name: "raw", sheet: sheet("raw"), want: "2 0 a|b"},
		{name: "document", sheet: sheet("document"), want: "1 1 ab"},
	})
}

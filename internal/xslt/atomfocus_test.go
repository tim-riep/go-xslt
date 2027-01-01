package xslt

import (
	"strings"
	"testing"
)

// What an expression says about a context item that is not a node does not depend
// on the instruction or operator that made it the context item: an axis step is
// XPTY0020, a function of the context node XPTY0004.
func TestAtomicContextItem(t *testing.T) {
	forms := map[string]string{
		"for-each":       `<xsl:for-each select="5"><xsl:sequence select="%"/></xsl:for-each>`,
		"iterate":        `<xsl:iterate select="5"><xsl:sequence select="%"/></xsl:iterate>`,
		"for-each-group": `<xsl:for-each-group select="5" group-by="1"><xsl:sequence select="%"/></xsl:for-each-group>`,
		"sort":           `<xsl:perform-sort select="5"><xsl:sort select="string((%)[1])"/></xsl:perform-sort>`,
		"evaluate":       `<xsl:evaluate xpath="'%'" context-item="5"/>`,
		"map operator":   `<xsl:sequence select="5 ! (%)"/>`,
		"predicate":      `<xsl:sequence select="5[string((%)[1]) = 'x']"/>`,
		"template":       `<xsl:apply-templates select="5" mode="m"/>`,
	}
	exprs := map[string]string{
		"a": "XPTY0020", "@a": "XPTY0020", "..": "XPTY0020", "self::node()": "XPTY0020", "a[1]": "XPTY0020", "a|b": "XPTY0020",
		"/": "XPTY0020", "//a": "XPTY0020", ".[a]": "XPTY0020",
		"name()": "XPTY0004", "local-name()": "XPTY0004", "namespace-uri()": "XPTY0004", "node-name()": "XPTY0004", "root()": "XPTY0004",
		"id('a')": "XPTY0004", "idref('a')": "XPTY0004", "element-with-id('a')": "XPTY0004", "lang('a')": "XPTY0004",
		"generate-id()": "XPTY0004", "base-uri()": "XPTY0004", "document-uri()": "XPTY0004", "nilled()": "XPTY0004",
		"has-children()": "XPTY0004", "path()": "XPTY0004",
		"unparsed-entity-uri('a')": "XPTY0004", "unparsed-entity-public-id('a')": "XPTY0004", "accumulator-before('x')": "XTTE3360",
		"string()": "", "data()": "", "number()": "", "normalize-space()": "", ". + 1": "",
	}
	var cases []insCase
	for form, body := range forms {
		for expr, code := range exprs {
			if form == "evaluate" {
				if strings.Contains(expr, "unparsed") || strings.Contains(expr, "accum") {
					continue // not in the static context
				}
			}
			in := expr
			if form == "evaluate" {
				in = strings.ReplaceAll(expr, "'", "''")
			}
			cases = append(cases, insCase{name: form + " " + expr, sheet: `<xsl:accumulator name="x" initial-value="0"><xsl:accumulator-rule match="*" select="1"/></xsl:accumulator>
				<xsl:template match="." mode="m"><xsl:sequence select="` + expr + `"/></xsl:template>
				<xsl:template match="/"><xsl:variable name="v" as="item()*">` + strings.Replace(body, "%", in, 1) + `</xsl:variable><xsl:sequence select="count($v)"/></xsl:template>`})
			c := &cases[len(cases)-1]
			if c.code = code; code == "" {
				c.want = "1"
				if form == "predicate" {
					c.want = "0"
				}
			}
		}
	}
	insEnv{}.check(t, cases)
	insEnv{}.check(t, []insCase{
		{name: "the entity of the context node", src: `<!DOCTYPE r [<!NOTATION n SYSTEM "n"><!ENTITY e SYSTEM "e.gif" NDATA n>]><r/>`, sheet: `<xsl:template match="/"><xsl:for-each select="5"><xsl:value-of select="$d/unparsed-entity-uri('e') => ends-with('e.gif')"/></xsl:for-each></xsl:template><xsl:variable name="d" select="/"/>`, want: "true"},
	})
}

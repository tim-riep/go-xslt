package xslt

import (
	"fmt"
	"strings"
	"testing"
)

// TestNodeArgumentsOfFunctions: a path that gives one node is handed to a
// stylesheet function as that node, without a set around it (xpath's
// evalNodeArg), and must mean what the same node means that comes in a variable.
func TestNodeArgumentsOfFunctions(t *testing.T) {
	const src = `<r><i id="i1"><a n="5">t5</a><a n="6">t6</a></i><i id="i2"/></r>`
	types := []string{"", "item()", "item()*", "node()", "element()", "attribute()", "attribute(n)?", "text()",
		"xs:string", "xs:string?", "xs:integer", "xs:anyAtomicType", "xs:untypedAtomic", "document-node()"}
	args := []string{"r/i[1]/a[1]", "/r/i/a[2]/@n", "(//a)[1]/text()", "/", "r/i[2]/@id", "r/none", "r/i", "//a[1]/@n/.."}
	uses := []string{"$p", "count($p)", "$p/..", "$p/@n", "$p[1] is $p[last()]", "string-join($p, '|')", "$p instance of node()",
		"for $x in $p return name($x)", "($p, $p)", "$p = 5", "generate-id($p) = generate-id($p/.)", "[$p]?1", "map{'k': $p}?k", "$p ! string(.)", "function() {$p}()"}
	n := 0
	for _, typ := range types {
		as := ""
		if typ != "" {
			as = fmt.Sprintf(" as=%q", typ)
		}
		for _, memo := range []string{"", ` cache="yes" new-each-time="no"`} {
			var defs, bodies strings.Builder
			for u, use := range uses {
				fmt.Fprintf(&defs, `<xsl:function name="f:u%d"%s><xsl:param name="p"%s/><xsl:sequence select="%s"/></xsl:function>`, u, memo, as, use)
			}
			for _, arg := range args {
				for u := range uses {
					fmt.Fprintf(&bodies, `<c><xsl:try><xsl:variable name="v" select="%s"/><xsl:variable name="a" select="f:u%d(%[1]s)"/><xsl:variable name="b" select="f:u%[2]d($v)"/><xsl:sequence select="if (deep-equal($a, $b)) then 'same' else 'DIFFERENT %[1]s %[2]d'"/><xsl:catch>`+
						`<xsl:try><xsl:sequence select="f:u%[2]d(%[1]s)"/><xsl:catch select="'x' || $err:code"/></xsl:try>=<xsl:try><xsl:variable name="v" select="%[1]s"/><xsl:sequence select="f:u%[2]d($v)"/><xsl:catch select="'x' || $err:code"/></xsl:try></xsl:catch></xsl:try></c>`, arg, u)
				}
			}
			sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="urn:f" xmlns:err="http://www.w3.org/2005/xqt-errors">` +
				defs.String() + `<xsl:template match="/"><o>` + bodies.String() + `</o></xsl:template></xsl:stylesheet>`
			ss, err := Compile(sheet)
			if err != nil {
				t.Fatal(typ, err)
			}
			rr, err := ss.TransformEntry(src, Entry{}, "")
			if err != nil {
				t.Fatal(typ, err)
			}
			for _, c := range strings.Split(rr.Output, "<c>")[1:] {
				c, _, _ = strings.Cut(c, "</c>")
				n++
				if c == "same" {
					continue
				}
				if a, b, ok := strings.Cut(c, "="); !ok || a != b || !strings.HasPrefix(a, "x") {
					t.Errorf("as=%q%s: %s", typ, memo, c)
				}
			}
		}
	}
	if n != 2*len(types)*len(args)*len(uses) {
		t.Errorf("%d comparisons", n)
	}
}

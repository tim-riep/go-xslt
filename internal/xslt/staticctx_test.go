package xslt

import (
	"reflect"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestUniformStaticContextMatchesFull pins the static part a reused
// evaluation scratch keeps for another element of the same module (the
// uniformStatic shortcut of setStaticContext) to the part built afresh for
// that element: every element of each stylesheet in turn on one scratch, each
// compared with a new scratch, for stylesheets with and without the
// properties that make the part depend on the element.
func TestUniformStaticContextMatchesFull(t *testing.T) {
	const xsl = `xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="urn:f"`
	sheets := []string{
		`<xsl:stylesheet version="3.0" ` + xsl + `><xsl:template match="/"><xsl:for-each select="a"><xsl:value-of select="b"/></xsl:for-each></xsl:template><xsl:function name="f:f" as="xs:string"><xsl:param name="p"/><xsl:sequence select="string($p)"/></xsl:function></xsl:stylesheet>`,
		`<xsl:stylesheet version="3.0" ` + xsl + ` xpath-default-namespace="urn:d"><xsl:template match="/"><xsl:for-each select="a" xpath-default-namespace="urn:e"><xsl:value-of select="b"/></xsl:for-each><xsl:value-of select="c"/></xsl:template></xsl:stylesheet>`,
		`<xsl:stylesheet version="3.0" ` + xsl + ` xml:base="http://example.com/x/"><xsl:template match="/"><xsl:for-each select="a" xml:base="y/"><xsl:value-of select="b"/></xsl:for-each><xsl:value-of select="c"/></xsl:template></xsl:stylesheet>`,
		`<xsl:stylesheet version="3.0" ` + xsl + ` default-collation="http://www.w3.org/2005/xpath-functions/collation/codepoint"><xsl:template match="/"><xsl:for-each select="a" default-collation="http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive"><xsl:value-of select="b"/></xsl:for-each><xsl:value-of select="c"/></xsl:template></xsl:stylesheet>`,
		`<xsl:stylesheet version="3.0" ` + xsl + `><xsl:decimal-format name="d" decimal-separator="," grouping-separator="."/><xsl:strip-space elements="*"/><xsl:template match="/"><out xsl:version="1.0"><xsl:value-of select="b"/></out><xsl:value-of select="c"/></xsl:template></xsl:stylesheet>`,
	}
	var elements func(n *xmltree.Node, out *[]*xmltree.Node)
	elements = func(n *xmltree.Node, out *[]*xmltree.Node) {
		if n.Kind == xmltree.KindElement {
			*out = append(*out, n)
		}
		for _, c := range n.Children {
			elements(c, out)
		}
	}
	for i, src := range sheets {
		for _, bc := range []bool{false, true} {
			ss, err := CompileWith(src, "/tmp/go-xslt-static-test", CompileOptions{Features: &Features{BackwardsCompatible: bc}})
			if err != nil {
				if !bc && strings.Contains(err.Error(), "XTDE0160") {
					continue // the 1.0-compatibility sheet needs the feature
				}
				t.Fatalf("sheet %d: %v", i, err)
			}
			eng := &engine{sheet: ss}
			var els []*xmltree.Node
			elements(ss.principalRoot, &els)
			if len(els) < 3 {
				t.Fatalf("sheet %d: %d elements", i, len(els))
			}
			sc := eng.checkoutEvalScratch()
			// (Another test of the package may have imported a schema, which
			// turns the shortcut off for the process.)
			if want := !anySchemaImported.Load(); sc.uniform != want {
				t.Errorf("sheet %d bc=%v: uniform %v, want %v", i, bc, sc.uniform, want)
			}
			if want := i == 1 || i == 3 || i == 4 && bc; sc.scoped != want {
				t.Errorf("sheet %d bc=%v: scoped %v, want %v", i, bc, sc.scoped, want)
			}
			for round := 0; round < 2; round++ {
				for _, el := range els {
					if round == 1 {
						sc.ctx.StaticBase() // a function read the base: BaseNode was resolved and cleared
					}
					eng.setStaticContext(sc, el, evalOverride{})
					if scope, want := eng.scopeAt(el, rootOfNode(el)), scopeOf(el); *scope != *want {
						t.Errorf("sheet %d el %s: scope %v, want %v", i, el.Local(), scope, want)
					}
					fresh := eng.checkoutEvalScratch()
					eng.setStaticContext(fresh, el, evalOverride{})
					got, want := sc.ctx, fresh.ctx
					if reflect.ValueOf(got.DefaultCollation).Pointer() != reflect.ValueOf(want.DefaultCollation).Pointer() {
						t.Errorf("sheet %d bc=%v el %s: DefaultCollation differs", i, bc, el.Local())
					}
					got.DefaultCollation, want.DefaultCollation = nil, nil
					if bc10 := bc && inBackwardsCompatScope(el); got.DefaultElemNS != xpathDefaultNS(el) || got.BC10 != bc10 || got.DefaultCollationURI != want.DefaultCollationURI {
						t.Errorf("sheet %d bc=%v el %s: namespace %q, 1.0 %v", i, bc, el.Local(), got.DefaultElemNS, got.BC10)
					}
					if !reflect.DeepEqual(got.DecimalFormats, want.DecimalFormats) || got.DefaultElemNS != want.DefaultElemNS || got.BaseURI != want.BaseURI || got.BaseNode != want.BaseNode || got.HomeDoc != want.HomeDoc || got.SchemaTypes != want.SchemaTypes || got.BC10 != want.BC10 {
						t.Errorf("sheet %d bc=%v el %s (uniform %v): reused static part differs from the fresh one:\n%+v\n%+v", i, bc, el.Local(), sc.uniform, got, want)
					}
					if sc.el != el {
						t.Errorf("sheet %d el %s: sc.el not recorded", i, el.Local())
					}
				}
			}
		}
	}
}

package xslt

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// TestNumberMemoMatchesFromScratch numbers the nodes of random documents in
// document order, backwards and interleaved, with every level and with
// counts and froms that do and do not depend on more than the node, both
// going on from the node numbered last and counting afresh every time.
func TestNumberMemoMatchesFromScratch(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	insts := []string{
		`<xsl:number level="any"/>`, `<xsl:number/>`, `<xsl:number level="multiple" format="1.1"/>`,
		`<xsl:number level="any" count="a|b"/>`, `<xsl:number level="any" count="*[@t]" from="b"/>`,
		`<xsl:number level="any" count="a[@t='1']" from="c[@t]"/>`, `<xsl:number level="any" count="node() | / | @*"/>`,
		`<xsl:number count="*[@t]"/>`, `<xsl:number count="a[@t='1']" from="b"/>`, `<xsl:number level="any" count="a[@t=$v]"/>`,
		`<xsl:number count="a[@t=$v]"/>`, `<xsl:number level="any" count="*[position()=1]"/>`,
		`<xsl:number level="any" count="*[@t=current()/@t]"/>`, `<xsl:number level="multiple" count="a|b" from="c" format="1.1"/>`,
	}
	orders := []string{"//node()|//@*", "reverse(//node()|//@*)", "for $n in //* return ($n, ($n/following::*)[3])", "//a, //b, //a", "sort(//node(), (), function($n) {string($n/@t)})"}
	for round := 0; round < 8; round++ {
		var b strings.Builder
		n := 0
		var elem func(d int)
		elem = func(d int) {
			n++
			name := []string{"a", "b", "c"}[r.Intn(3)]
			fmt.Fprintf(&b, "<%s", name)
			if r.Intn(2) == 0 {
				fmt.Fprintf(&b, ` t="%d"`, r.Intn(3))
			}
			b.WriteString(">")
			for k := r.Intn(5); k > 0 && n < 60; k-- {
				if r.Intn(4) == 0 {
					b.WriteString("x<!--c-->")
				} else if d < 6 {
					elem(d + 1)
				}
			}
			fmt.Fprintf(&b, "</%s>", name)
		}
		b.WriteString("<r>")
		for n < 60 {
			elem(round % 2 * 6) // every other document is a long list
		}
		b.WriteString("</r>")
		doc := b.String()
		for _, in := range insts {
			for _, o := range orders {
				for _, tree := range []string{"/", "$copy"} {
					body := `<xsl:variable name="copy"><xsl:copy-of select="/"/></xsl:variable><xsl:for-each select="` + tree + `"><xsl:for-each select="` + o + `">` + in + `<xsl:text>;</xsl:text>` + strings.Replace(in, "<xsl:number", `<xsl:number lang="en"`, 1) + `<xsl:text> </xsl:text></xsl:for-each></xsl:for-each>`
					sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output method="text"/><xsl:param name="v" select="'1'"/><xsl:template match="/">` + body + `</xsl:template></xsl:stylesheet>`
					with := transform(t, sheet, doc, nil)
					disableNumMemo = true
					without := transform(t, sheet, doc, nil)
					disableNumMemo = false
					if with != without {
						t.Fatalf("round %d: %s over %s of %s:\n got %.300s\nwant %.300s\n%s", round, in, o, tree, with, without, doc)
					}
				}
			}
		}
	}
}

package xslt

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// A rule finds the nodes it finds alone, whatever the rules matched before it
// with the same context did: patterns that differ in their namespaces, bind
// variables, keep the context in a function item, ask for the time or fail.
func TestRulesMatchApart(t *testing.T) {
	patterns := []string{
		"p:a[p:b]", "a[b]", "a[p:b = '1']", "*[. = current()/b]", "*[f:is(., b)]", "*[let $x := b return $x = '1']",
		"*[some $x in * satisfies $x/self::p:b]", "*[(function($n) {$n/b})(.)]", "*[for-each(., function($n) {exists($n/p:b)})]",
		"*[b/namespace::p]", "*[current-date() gt xs:date('2000-01-01')][b]", "*[error()]", "*[xs:integer(b) = 1]", "*[last()]", "*[2]", "a[position() = 3]",
		"key('k', '1')", "$v", "$v/b", "*[regex-group(1) = '']", "*[f:is#2(., b)]", "(a|p:a)[b]", "*[count(//p:b) gt 1 and b]", "p:*[. = //b]", "*[b][p:b]",
	}
	decls := []string{``, ` xmlns:p="u2"`, ` xpath-default-namespace="u"`, ` xmlns:p="u2" xpath-default-namespace="u2"`}
	src := `<r xmlns:p="u" xmlns:q="u2"><a><b>1</b></a><p:a><p:b>1</p:b></p:a><q:a><q:b>1</q:b><b>2</b></q:a><a><p:b>1</p:b><b/></a><b>1</b><q:a><p:b/></q:a><a>1</a></r>`
	doc, err := xmltree.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewSource(27))
	sheet := func(rules []string) *engine {
		ss, err := Compile(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:p="u" xmlns:f="f" xmlns:xs="http://www.w3.org/2001/XMLSchema"><xsl:key name="k" match="*" use="b"/><xsl:variable name="v" select="/*/a"/><xsl:function name="f:is"><xsl:param name="n"/><xsl:param name="b"/><xsl:sequence select="$n/* = $b"/></xsl:function>` + strings.Join(rules, "") + `</xsl:stylesheet>`)
		if err != nil {
			t.Fatal(err)
		}
		eng, _, err := ss.transformEntryInto(src, Entry{}, "")
		if err != nil {
			t.Fatal(err)
		}
		return eng
	}
	matched := 0
	for range 40 {
		var rules []string
		for i := range 12 {
			rules = append(rules, fmt.Sprintf(`<xsl:template match="%s" mode="m" priority="%d"%s/>`, patterns[r.Intn(len(patterns))], 100-i, decls[r.Intn(len(decls))]))
		}
		all := sheet(rules)
		alone := make([]*engine, len(rules))
		for i := range rules {
			alone[i] = sheet(rules[i : i+1])
		}
		var walk func(n *xmltree.Node)
		walk = func(n *xmltree.Node) {
			var got, want []string
			for _, m := range all.matchingTemplatesWalk(n, all.sheet.templates, false) {
				got = append(got, rules[100-int(m.priority)])
			}
			for i, e := range alone {
				if len(e.matchingTemplatesWalk(n, e.sheet.templates, false)) > 0 {
					want = append(want, rules[i])
				}
			}
			matched += len(want)
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Fatalf("%s: got\n%s\nwant\n%s", n.QName(), strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			for _, c := range n.Children {
				walk(c)
			}
		}
		walk(doc)
	}
	if matched < 500 {
		t.Errorf("only %d matches", matched)
	}
}

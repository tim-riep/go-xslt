package xslt

import (
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestRuleIndexMatchesWalk compares the rules matchingTemplates finds through
// the index with those a walk over every rule finds, for random stylesheets
// and every node of a document.
func TestRuleIndexMatchesWalk(t *testing.T) {
	r := rand.New(rand.NewSource(26))
	patterns := []string{"a[b='1']", "a[p:b='1' and c='2']", "*['2'=b]", "b[contains(b, '1')]", "*[starts-with(*:b, ' ')]", "a[b!='1']", "a[Q{}b='']", "p:a[b='1'][1]", "a[b/c='1']", "a[b=1]", "a[child::b='1']", "a[descendant::b='1']", "a[b[1]='1']",
		"a", "b", "c", "p:a", "*:b", "p:*", "*", "node()", "@x", "@*", "@p:x", "text()", "/", "/r", "r/a", "a//b", "a|b", "b|@x|text()", "a|*[@x='1']", "comment()", "processing-instruction('q')", "processing-instruction()",
		"a[@x='1']", "a[@x='2']", "*[@x='1']", "*['2'=@x]", "a[@x='1' and @y='2']", "a[@y='1'][@x='3']", "*[contains(@y, 'to')]", "*[contains(@y, ' topic/p ')]", "b[contains(@y, 'x')][1]", "*[starts-with(@x, '1')]", "a[starts-with(@y,' t')]",
		"b[@x!='1']", "a[@x='1' or @y='2']", "a[not(@x='1')]", "*[@p:x='1']", "a[contains(@y, '')]", "*[@x=1]", "a[@x='1']/b", "a[2]", "b[@x]", "a[@x=('1','2')]", "*[last()]", "key('k','1')", "key('k','1')/b", "$v", "$v/a", "id('i')", "(a|b)[@x='1']", "a except b", "r/@x", "a[@x='']", ".[. instance of element(b)]", "element(a)", "element()", "attribute(x)", "a[*]", "document-node()", "Q{}a", "Q{u}a", "(/r|/q)/a", "(a|b)/b", "(r/a|r/b)[@x=1]/b", "($v|c)/b", "(r/a union /r/c)/@x", "(b|c) intersect r/*", "(/r[$v]/a|/q/b)/b", "a[current()/@x='1']", "descendant::a", "a/descendant::b"}
	var nodes []*xmltree.Node
	var b strings.Builder
	b.WriteString(`<r xmlns:p="u" x="1">`)
	for i := 0; i < 60; i++ {
		n := []string{"a", "b", "c", "p:a", "p:d"}[r.Intn(5)]
		fmt.Fprintf(&b, "<%s", n)
		if r.Intn(3) > 0 {
			fmt.Fprintf(&b, ` x="%s"`, []string{"1", "2", "3", "", "12"}[r.Intn(5)])
		}
		if r.Intn(3) > 0 {
			fmt.Fprintf(&b, ` y="%s"`, []string{"1", " topic/p ", "- topic/p x ", " topic/ph", "to"}[r.Intn(5)])
		}
		if r.Intn(5) == 0 {
			b.WriteString(` p:x="1"`)
		}
		b.WriteString(`>t`)
		if r.Intn(3) == 0 {
			b.WriteString(`<b x="1"/><a/><!--c--><?q z?>`)
		}
		// (A child of its own, none, several, one of another namespace, one
		// that holds more than a text.)
		b.WriteString([]string{"", "", "<b>1</b>", "<b>2</b>", "<b/>", "<b> 1</b>", "<p:b>1</p:b>", "<b>1</b><c>2</c>", "<b>2</b><b>1</b>", "<b>1</b><p:b>3</p:b>", "<b><c>1</c></b>", "<b>1<!--c--></b>", "<b><!--c--></b>", "<b>1<c>2</c></b>"}[r.Intn(14)])
		fmt.Fprintf(&b, "</%s>", n)
	}
	b.WriteString("</r>")
	doc, err := xmltree.Parse(b.String())
	if err != nil {
		t.Fatal(err)
	}
	var walk func(n *xmltree.Node)
	walk = func(n *xmltree.Node) {
		nodes = append(append(nodes, n), n.Attrs...)
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(doc)
	nodes = append(nodes, &xmltree.Node{Kind: xmltree.KindNamespace, NameRef: &xmltree.Name{Local: "a"}, Value: "u"})
	indexed, matches := 0, 0
	for round := 0; round < 150; round++ {
		var s strings.Builder
		s.WriteString(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:p="u"><xsl:key name="k" match="*" use="@x"/><xsl:variable name="v" select="//b"/>`)
		if round%5 == 4 {
			s.Reset()
			s.WriteString(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:p="u" xpath-default-namespace="u"><xsl:key name="k" match="*" use="@x"/><xsl:variable name="v" select="//b"/>`)
		}
		for i := 2 + r.Intn(60); i > 0; i-- {
			p := patterns[r.Intn(len(patterns))]
			if round%3 == 0 { // many asking for one attribute's value
				p = fmt.Sprintf([]string{"*[b = '%s']", "a[p:b='%s' and @x]", "a[contains(b, '%s')]", "*[starts-with(b, '%s')]", "*[contains(@y, '%s')]", "a[@y='%s']", "b[starts-with(@y, '%s') and @x]"}[(round/3%2)*4+r.Intn(3+(1-round/3%2))], []string{"1", " topic/p ", "to", "ph", "zz", "2", "", "12"}[r.Intn(8)])
				if r.Intn(5) == 0 {
					p = patterns[r.Intn(len(patterns))]
				}
			}
			fmt.Fprintf(&s, `<xsl:template match="%s" mode="%s" priority="%d"/>`, p, []string{"#default", "m", "#all", "m n"}[r.Intn(4)], r.Intn(3))
		}
		s.WriteString(`</xsl:stylesheet>`)
		ss, err := Compile(s.String())
		if err != nil {
			t.Fatalf("%v\n%s", err, s.String())
		}
		// (Without xsl:next-match only the winning rule is looked for, and
		// must be the first of all that match.)
		ss.NoNextMatch = round%2 == 0
		list := func(ts []*Template) string {
			var o []string
			if ss.NoNextMatch && len(ts) > 1 {
				ts = ts[:1]
			}
			for _, t := range ts {
				o = append(o, fmt.Sprint(t.order))
			}
			return strings.Join(o, " ")
		}
		mk := func() *engine { return &engine{sheet: ss} }
		eng, plain := mk(), mk()
		for _, mode := range []string{"", "m", "n"} {
			for pass := 0; pass < 2; pass++ {
				for i, n := range nodes {
					got := list(eng.matchingTemplates(n, mode))
					disableRuleIndex = true
					want := list(plain.matchingTemplatesWalk(n, ss.modeRules.of(mode).rules, false))
					disableRuleIndex = false
					if got != want {
						t.Fatalf("mode %q node %d <%s>: indexed %s, walked %s\n%s", mode, i, n.Local(), got, want, s.String())
					}
					if want != "" {
						matches++
					}
				}
			}
			k := &eng.pat.unnamed
			if mode != "" {
				k = eng.pat.namedKinds(mode)
			}
			if k.index != nil {
				indexed++
			}
		}
	}
	if indexed < 200 {
		t.Errorf("only %d modes were indexed", indexed)
	}
	t.Log(indexed, "modes indexed,", matches, "nodes matched")
}

// Runs of one stylesheet at once share its rules and their index, and each
// finds what a run of a stylesheet of its own finds.
func TestSharedRuleIndex(t *testing.T) {
	var s, src strings.Builder
	s.WriteString(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output method="text"/>
<xsl:template match="/"><xsl:apply-templates select="//*"/>;<xsl:apply-templates select="//*" mode="m"/>;<xsl:apply-templates select="//*" mode="k"/></xsl:template>
<xsl:template match="*" mode="k">k</xsl:template>`)
	src.WriteString("<r>")
	for i := range 20 {
		fmt.Fprintf(&s, `<xsl:template match="*[@x='%d']" mode="#default m">x%[1]d </xsl:template><xsl:template match="e%[1]d" mode="m">e%[1]d </xsl:template>`, i)
		for j := range 5 {
			fmt.Fprintf(&src, "<e%d x='%d'/><e%[1]d/>", i, i*j%25)
		}
	}
	s.WriteString("</xsl:stylesheet>")
	src.WriteString("</r>")
	run := func(ss *Stylesheet) string {
		out, _, err := ss.Transform(src.String(), nil)
		if err != nil {
			t.Error(err)
		}
		return out
	}
	compile := func() *Stylesheet {
		ss, err := Compile(s.String())
		if err != nil {
			t.Fatal(err)
		}
		return ss
	}
	disableRuleIndex = true
	want := run(compile())
	disableRuleIndex = false
	ss := compile()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 10 {
				if got := run(ss); got != want {
					t.Errorf("got %s, want %s", got, want)
				}
			}
		})
	}
	wg.Wait()
	if ss.modeRules.of("").index == nil || ss.modeRules.of("m").index == nil || !ss.modeRules.of("k").all {
		t.Error("the rules were not indexed")
	}
}

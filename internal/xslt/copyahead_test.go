package xslt

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// copyAheadDoc writes a random document of the names a to e, x to z.
func copyAheadDoc(r *rand.Rand) string {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE r [<!ATTLIST a k ID #IMPLIED dflt CDATA "d">]><r xmlns:p="u:p">`)
	n := 0
	var el func(depth int)
	el = func(depth int) {
		n++
		name := []string{"a", "b", "c", "d", "e", "p:a", "q:b"}[r.Intn(7)]
		b.WriteString("<" + name)
		if name == "q:b" {
			fmt.Fprintf(&b, ` xmlns:q="u:q%d"`, r.Intn(2))
		}
		for _, d := range []string{[]string{` xmlns="u:d"`, ` xmlns=""`}[r.Intn(2)], ` xmlns:p="u:p"`, ` xmlns:s="u:s"`, ` xml:base="http://b/x/"`, ` xml:space="preserve"`} {
			if r.Intn(9) == 0 {
				b.WriteString(d)
			}
		}
		if r.Intn(3) == 0 {
			fmt.Fprintf(&b, ` k="k%d"`, n)
		}
		if r.Intn(4) == 0 {
			b.WriteString([]string{` x="1"`, ` y="2"`, ` p:x="3"`}[r.Intn(3)])
		}
		b.WriteString(">")
		for i := r.Intn(5 - depth%5); i > 0; i-- {
			switch k := r.Intn(9); {
			case k < 4 && depth < 6 && n < 60:
				el(depth + 1)
			case k < 6:
				b.WriteString([]string{"t", " ", "a &amp; b", "<![CDATA[<x>]]>"}[r.Intn(4)])
			case k == 6:
				b.WriteString("<!--c-->")
			case k == 7:
				b.WriteString([]string{"<?pi x?>", "<?other?>"}[r.Intn(2)])
			}
		}
		b.WriteString("</" + name + ">")
	}
	for i := 1 + r.Intn(5); i > 0; i-- {
		el(0)
	}
	return b.String() + "</r>"
}

// copyAheadSheet writes a random stylesheet around an identity template.
func copyAheadSheet(r *rand.Rand) string {
	pick := func(s ...string) string { return s[r.Intn(len(s))] }
	mode := pick("", "", "m")
	at, cur := "", ""
	if mode != "" {
		at, cur = ` mode="m"`, pick(` mode="#current"`, ` mode="m"`)
	}
	var b strings.Builder
	b.WriteString(pick("", "", `<xsl:strip-space elements="*"/>`))
	policy := pick("", "", "shallow-copy", "shallow-copy", "text-only-copy", "deep-copy", "shallow-skip")
	if policy != "" {
		name := ""
		if mode != "" {
			name = ` name="m"`
		}
		fmt.Fprintf(&b, `<xsl:mode%s on-no-match="%s"/>`, name, policy)
	}
	identity := pick(
		`match="@*|node()"><xsl:copy><xsl:apply-templates select="@*|node()"CUR/></xsl:copy>`,
		`match="node()|@*"><xsl:copy><xsl:apply-templates select="@*, node()"CUR/></xsl:copy>`,
		`match="*"><xsl:copy><xsl:copy-of select="@*"/><xsl:apply-templates CUR/></xsl:copy>`,
		`match="*"><xsl:copy><xsl:apply-templates select="@*"CUR/><xsl:apply-templates select="node()"CUR/></xsl:copy>`,
		`match="*|@*|text()|comment()|processing-instruction()"><xsl:copy><xsl:apply-templates select="*|@*|text()|comment()|processing-instruction()"CUR/></xsl:copy>`,
		`match="*"><xsl:copy><xsl:apply-templates CUR/></xsl:copy>`,
		`match="*"><xsl:copy><xsl:apply-templates select="*|@*"CUR/></xsl:copy>`,
		`match="node()"><xsl:copy copy-namespaces="no"><xsl:apply-templates select="@*|node()"CUR/></xsl:copy>`,
		`match="@*|node()" priority="0.2"><xsl:copy><xsl:apply-templates select="@*|node()"CUR/></xsl:copy>`,
		`match="*"><xsl:copy><xsl:apply-templates select="node()"CUR/><xsl:apply-templates select="@*"CUR/></xsl:copy>`,
		`match="*"><xsl:copy select="(*, .)[1]"><xsl:apply-templates select="@*, node()"CUR/></xsl:copy>`,
		`match="NONE"><xsl:copy/>`,
	)
	fmt.Fprintf(&b, "<xsl:template%s %s</xsl:template>", at, strings.ReplaceAll(identity, "CUR", cur))
	for i := r.Intn(4); i > 0; i-- {
		rule := pick(
			`match="a"><A><xsl:apply-templates select="@*|node()"CUR/></A>`,
			`match="b"/>`,
			`match="c/d"><xsl:apply-templates CUR/>`,
			`match="p:a"><new xmlns="u:new"><xsl:apply-templates select="node()"CUR/></new>`,
			`match="*:e"><xsl:comment select="count(ancestor::*), position(), last()"/>`,
			`match="@x"><xsl:attribute name="x" select="'new'"/>`,
			`match="@*[. = 'k3']"/>`,
			`match="*[@y]"><y><xsl:next-match/></y>`,
			`match="d[not(*)]"><d n="{position()}"><xsl:copy-of select="."/></d>`,
			`match="text()[. = 't']">T`,
			`match="comment()"/>`,
			`match="processing-instruction('pi')"><was-pi/>`,
			`match="@k"><xsl:copy/>`,
			`match="text()"><xsl:copy-of select="."/>`,
			`match="@*"><xsl:copy/>`,
			`match="b[@k]" priority="3"><xsl:copy><xsl:apply-templates select="@*, *"CUR/></xsl:copy>`,
			`match="a//e | r/b"><xsl:next-match/>`,
			`match="c"><two><xsl:apply-templates select="." mode="two"/><xsl:apply-templates select="@*|node()"CUR/><xsl:apply-templates select="*" mode="two"/></two>`,
		)
		rule = strings.ReplaceAll(rule, "CUR", cur)
		if strings.HasSuffix(rule, "/>") && strings.Count(rule, ">") == 1 {
			fmt.Fprintf(&b, "<xsl:template%s %s", at, rule)
			continue
		}
		fmt.Fprintf(&b, "<xsl:template%s %s</xsl:template>", at, rule)
	}
	b.WriteString(`<xsl:mode name="two" on-no-match="shallow-copy"/><xsl:template match="e" mode="two"><E/></xsl:template>`)
	apply := fmt.Sprintf(`<xsl:apply-templates select="%s"%s/>`, pick("r", "r/*", "r/node()", "reverse(r/*)", "//b, //a", "/"), at)
	if strings.Contains(apply, `"/"`) && mode == "" {
		apply = `<xsl:apply-templates select="r"/>`
	}
	const dump = `<xsl:for-each select="$v//node()/(., @*)">{name()}|{string(.)}|{base-uri(.)}|{for $p in sort(in-scope-prefixes((., ..)[self::*][last()])) return $p || '=' || namespace-uri-for-prefix($p, (., ..)[self::*][last()])}|{count(. | $v//node() | $v//@*) = count($v//node() | $v//@*)};</xsl:for-each>`
	if r.Intn(3) == 0 {
		// Copies made by other instructions, in every place a result can be made.
		apply = strings.ReplaceAll(pick(
			`<xsl:copy-of select="SEL"/>`,
			`<xsl:sequence select="SEL"/>`,
			`<l xmlns:l="u:l" xmlns="u:lit"><xsl:copy-of select="SEL"/>t<xsl:copy-of select="SEL"/></l>`,
			`<l xmlns:p="u:p2"><xsl:copy-of select="SEL" copy-namespaces="no"/></l>`,
			`<l xsl:inherit-namespaces="no" xmlns:l="u:l"><xsl:copy-of select="SEL"/></l>`,
			`<l xsl:validation="strip"><xsl:copy-of select="SEL"/></l>`,
			`<xsl:try><l><xsl:copy-of select="SEL"/></l><xsl:catch/></xsl:try>`,
			`<xsl:where-populated><xsl:copy-of select="SEL"/></xsl:where-populated><w><xsl:copy-of select="SEL"/><xsl:on-empty>e</xsl:on-empty></w>`,
			`<xsl:for-each-group select="SEL" group-by="name()"><g><xsl:copy-of select="current-group()"/></g></xsl:for-each-group>`,
			`<xsl:for-each select="SEL"><xsl:sort select="string(.)"/><xsl:copy><xsl:copy-of select="@*, node()"/></xsl:copy></xsl:for-each>`,
			`<xsl:iterate select="SEL"><xsl:copy-of select=".."/><xsl:break/></xsl:iterate>`,
			`<xsl:document><xsl:copy-of select="SEL"/></xsl:document>`,
			`<xsl:variable name="c" as="node()*"><xsl:sequence select="SEL"/></xsl:variable><xsl:copy-of select="$c, $c/node()"/>`,
			`<xsl:fork><xsl:sequence><xsl:copy-of select="SEL"/></xsl:sequence><xsl:sequence select="SEL"/></xsl:fork>`,
			`<xsl:perform-sort select="SEL"><xsl:sort select="name()"/></xsl:perform-sort>`,
		), "SEL", pick("/", "r", "r/*", "r/node()", "//b", "//a, //c", "//*[@k]", "r/*/node()"))
	}
	switch r.Intn(5) {
	case 0:
		fmt.Fprintf(&b, `<xsl:template match="/"><o xmlns:o="u:o">%s</o></xsl:template>`, apply)
	case 1:
		fmt.Fprintf(&b, `<xsl:template match="/"><o xmlns="u:o" xmlns:p="u:other"><xsl:variable name="v">%s</xsl:variable><xsl:copy-of select="$v"/><xsl:value-of select="count($v//node()), count($v//@*)"/><i>%s</i></o></xsl:template>`, apply, dump)
	case 2:
		fmt.Fprintf(&b, `<xsl:template match="/"><o><xsl:variable name="v" as="node()*">%s</xsl:variable><xsl:for-each select="$v"><i><xsl:copy-of select="."/>{base-uri(.)}</i></xsl:for-each></o></xsl:template>`, apply)
	case 3:
		fmt.Fprintf(&b, `<xsl:template match="/"><o><xsl:variable name="w"><w xsl:inherit-namespaces="no" xmlns:w="u:w"><n xmlns:n="u:n" xsl:inherit-namespaces="no"><a/><c><b/></c></n>%s</w></xsl:variable><xsl:apply-templates select="$w/node() | r"%s/><xsl:apply-templates select="r/node(), $w/*/node(), r/*/*" mode="two"/></o></xsl:template>`, apply, at)
	default:
		fmt.Fprintf(&b, `<xsl:template match="/"><o><xsl:variable name="w">%s</xsl:variable><xsl:apply-templates select="$w/node()"%s/></o></xsl:template>`, apply, at)
	}
	return b.String()
}

// treeState is everything there is to know of the nodes below n, their addresses
// included.
func treeState(n *xmltree.Node) string {
	var b strings.Builder
	var walk func(n *xmltree.Node)
	walk = func(n *xmltree.Node) {
		fmt.Fprintf(&b, "%p %#v (", n, *n)
		for _, l := range [][]*xmltree.Node{n.NSDecls(), n.Attrs, n.Children} {
			for _, c := range l {
				walk(c)
			}
		}
		b.WriteString(")")
	}
	walk(n)
	return b.String()
}

// What the identity template copies in one step is what it copies node after node.
// COPYAHEAD_GEN=n and COPYAHEAD_SEED=n make a longer run.
func TestCopyAheadMatchesRules(t *testing.T) {
	n, seed := 1500, int64(1)
	if v, err := strconv.Atoi(os.Getenv("COPYAHEAD_GEN")); err == nil {
		n = v
	}
	if v, err := strconv.ParseInt(os.Getenv("COPYAHEAD_SEED"), 10, 64); err == nil {
		seed = v
	}
	r := rand.New(rand.NewSource(seed))
	usable, errs := 0, 0
	for i := range n {
		sheet, doc := copyAheadSheet(r), copyAheadDoc(r)
		ss, err := compileModule(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:p="u:p" expand-text="yes" exclude-result-prefixes="p"><xsl:output method="xml"/>`+sheet+`</xsl:stylesheet>`, "", "", nil, nil, nil, CompileOptions{Features: &Features{}})
		if err != nil {
			t.Fatalf("%v\n%s", err, sheet)
		}
		run := func(e Entry, sink bool) (string, error) {
			var out strings.Builder
			var err error
			if sink {
				_, err = ss.TransformEntryTo(&out, doc, e, "", true)
			} else {
				var rr *RunResult
				if rr, err = ss.TransformEntry(doc, e, ""); err == nil {
					out.WriteString(rr.Output)
				}
			}
			return out.String(), err
		}
		disableCopyAhead = true
		want, werr := run(Entry{}, false)
		disableCopyAhead = false
		ss.modeRules = modeRuleSet{}
		if werr != nil {
			errs++
		}
		d, err := xmltree.ParseDocument(doc, "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		before := treeState(d.Root())
		for k := range 6 {
			e := Entry{}
			if k >= 2 { // the result borrows from the source
				e.SourceMemory = xmltree.NewParseMemory()
			}
			if k >= 4 {
				e.Document = d
			}
			got, err := run(e, k%2 == 1)
			if (err == nil) != (werr == nil) || err == nil && got != want {
				t.Fatalf("case %d, way %d:\n%s\n%s\n got %s %v\nwant %s %v", i, k, sheet, doc, got, err, want, werr)
			}
		}
		if treeState(d.Root()) != before {
			t.Fatalf("case %d: the source was changed\n%s\n%s", i, sheet, doc)
		}
		if mr := ss.modeRules.of(""); mr.copy != nil {
			usable++
		}
	}
	if usable < n/4 || errs > n/4 {
		t.Errorf("%d of %d stylesheets copy ahead, %d errors", usable, n, errs)
	}
}

func TestCopyAheadGivesUp(t *testing.T) {
	// Every second element is asked for by a rule: the search ends for good.
	var b strings.Builder
	for i := range 5000 {
		fmt.Fprintf(&b, "<a><b/></a>%d", i)
	}
	doc, err := xmltree.Parse("<r>" + b.String() + "</r>")
	if err != nil {
		t.Fatal(err)
	}
	cr := &copyRules{leaves: 0xFF}
	cr.elemNames.add("b")
	s, calls := copyAhead{}, 0
	for _, a := range doc.Children[0].Children {
		if a.Kind == xmltree.KindElement && !s.copiesWhole(cr, a, copyAheadMost) && s.wasted <= copyAheadWaste {
			calls++
		}
	}
	if s.saved != 0 || calls == 0 || calls > copyAheadWaste {
		t.Errorf("saved %d, looked %d times, wasted %d", s.saved, calls, s.wasted)
	}
}

// The nodes copied in one step count for the limits and for cancellation.
func TestCopyAheadIsCounted(t *testing.T) {
	ss, err := compileModule(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:mode on-no-match="shallow-copy"/></xsl:stylesheet>`, "", "", nil, nil, nil, CompileOptions{Features: &Features{}})
	if err != nil {
		t.Fatal(err)
	}
	doc := "<r>" + strings.Repeat("<a><b>1</b></a>", 5000) + "</r>"
	if _, err := ss.TransformEntry(doc, Entry{Limits: Limits{MaxSteps: 20000}}, ""); err == nil || !strings.Contains(err.Error(), "XPDY0130") {
		t.Errorf("20,000 steps for 15,000 nodes: %v", err)
	}
	if _, err := ss.TransformEntry(doc, Entry{Limits: Limits{MaxSteps: 60000}}, ""); err != nil {
		t.Errorf("60,000 steps for 15,000 nodes: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ss.TransformEntry(doc, Entry{Context: ctx}, ""); err == nil {
		t.Error("a cancelled run ended without an error")
	}
}

// What was found for one mode says nothing of another one.
func TestCopyAheadModes(t *testing.T) {
	const sheet = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output omit-xml-declaration="yes"/><xsl:mode on-no-match="shallow-copy"/><xsl:mode name="two" on-no-match="shallow-copy"/>` +
		`<xsl:template match="b"/><xsl:template match="e" mode="two"><E/></xsl:template>` +
		`<xsl:template match="c"><xsl:apply-templates select="w" mode="two"/><xsl:apply-templates select="w"/></xsl:template></xsl:stylesheet>`
	insEnv{}.check(t, []insCase{{name: "two modes in turns", sheet: sheet, src: `<r><c><w><x><b/></x><e/></w></c></r>`,
		want: `<r><w><x><b/></x><E/></w><w><x/><e/></w></r>`}})
}

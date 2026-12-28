package xslt

import (
	"fmt"
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestSharedNamespacesMatchOwn compares a run in which copied elements get
// their namespaces from the copies above them with one in which each declares
// them all, over random documents and copying stylesheets: same output, same
// namespaces in scope, same errors.
func TestSharedNamespacesMatchOwn(t *testing.T) {
	defer func() { disableNSShare, disableNSList = false, false }()
	r := rand.New(rand.NewSource(262))
	var gen func(b *strings.Builder, depth int, def bool)
	gen = func(b *strings.Builder, depth int, def bool) {
		name := []string{"a", "b", "c", "p:a", "q:b"}[r.Intn(5)]
		fmt.Fprintf(b, "<%s", name)
		if r.Intn(4) == 0 {
			fmt.Fprintf(b, ` xmlns:%s="%s"`, []string{"p", "q", "z", "w"}[r.Intn(4)], []string{"u1", "u2", "u3"}[r.Intn(3)])
		}
		switch r.Intn(9) {
		case 0:
			b.WriteString(` xmlns="d1"`)
		case 1:
			b.WriteString(` xmlns=""`)
		}
		for i, a := range []string{"x", "y", "p:x", "q:z"} {
			if r.Intn(4) == 0 {
				fmt.Fprintf(b, ` %s="%d"`, a, i)
			}
		}
		b.WriteString(">")
		for i := r.Intn(4); i > 0 && depth < 5; i-- {
			gen(b, depth+1, def)
			if r.Intn(3) == 0 {
				b.WriteString("t")
			}
		}
		fmt.Fprintf(b, "</%s>", name)
	}
	rules := []string{
		`<xsl:template match="@*|node()"><xsl:copy><xsl:apply-templates select="@*|node()"/></xsl:copy></xsl:template>`,
		`<xsl:mode on-no-match="shallow-copy"/>`,
		`<xsl:template match="*:b"><xsl:copy copy-namespaces="no"><xsl:apply-templates select="@*|node()"/></xsl:copy></xsl:template>`,
		`<xsl:template match="*:b"><xsl:copy inherit-namespaces="no"><xsl:apply-templates select="@*|node()"/></xsl:copy></xsl:template>`,
		`<xsl:template match="*:c"><xsl:copy><xsl:attribute name="p:n" namespace="other">1</xsl:attribute><xsl:apply-templates select="@*|node()"/></xsl:copy></xsl:template>`,
		`<xsl:template match="*:c"><xsl:copy><xsl:attribute name="n" namespace="u2">1</xsl:attribute><xsl:apply-templates select="@*|node()"/></xsl:copy></xsl:template>`,
		`<xsl:template match="*:a[@x]"><xsl:copy><xsl:namespace name="n1">nn</xsl:namespace><xsl:apply-templates select="@*|node()"/></xsl:copy></xsl:template>`,
		`<xsl:template match="*:a[@x][@y]"><xsl:copy><xsl:namespace name="p">pp</xsl:namespace><xsl:apply-templates select="@*|node()"/></xsl:copy></xsl:template>`,
		`<xsl:template match="*:a[@x]"><xsl:copy><xsl:namespace name="z">pp</xsl:namespace><xsl:apply-templates select="node()"/></xsl:copy></xsl:template>`,
		`<xsl:template match="*:b[@y]"><xsl:copy-of select="."/></xsl:template>`,
		`<xsl:template match="*:b[@y]"><xsl:copy-of select="*" copy-namespaces="no"/></xsl:template>`,
		`<xsl:template match="*:b[@x]"><xsl:sequence select="*"/></xsl:template>`,
		`<xsl:template match="*:c[@x]"><n xmlns:p="lre"><xsl:apply-templates/></n></xsl:template>`,
		`<xsl:template match="*:c[@x]"><n xsl:inherit-namespaces="no"><xsl:apply-templates/></n></xsl:template>`,
		`<xsl:template match="*:c[@x]"><xsl:element name="p:e" namespace="e"><xsl:apply-templates select="@*|node()"/></xsl:element></xsl:template>`,
		`<xsl:template match="*:a[@y]"><xsl:copy use-attribute-sets="s"><xsl:apply-templates select="node()"/></xsl:copy></xsl:template>`,
		`<xsl:template match="*:a[@y]"><xsl:variable name="c" as="element()"><xsl:copy><xsl:apply-templates/></xsl:copy></xsl:variable><w><xsl:sequence select="$c/*, $c"/></w></xsl:template>`,
		`<xsl:template match="*:a"><h><i p:x="1"><xsl:apply-templates/></i><p:j q:y="2"><k/></p:j></h></xsl:template>`,
		`<xsl:template match="*:b"><h xmlns:l="ll"><i><xsl:attribute name="p:x" namespace="oo">1</xsl:attribute><xsl:apply-templates select="@*|node()"/></i><l:j><xsl:copy><k/></xsl:copy></l:j></h></xsl:template>`,
		`<xsl:template match="*:c"><h xmlns=""><i xsl:inherit-namespaces="no"><k><j/></k></i><k xmlns="kk"><p:i><j/><xsl:namespace name="p">np</xsl:namespace></p:i><i><xsl:namespace name="p5">np</xsl:namespace><j/></i></k></h></xsl:template>`,
		`<xsl:template match="*:c"><h xsl:use-attribute-sets="s"><i xsl:exclude-result-prefixes="p"><k><xsl:apply-templates/></k></i></h></xsl:template>`,
	}
	const show = `<xsl:template name="show"><xsl:param name="v"/><xsl:for-each select="$v//*"><e n="{name()}"><xsl:for-each select="namespace::*"><xsl:sort select="name()"/><xsl:value-of select="name()||'='||.||';'"/></xsl:for-each>|<xsl:value-of select="@*/(name()||'='||namespace-uri())"/></e></xsl:for-each></xsl:template>`
	finals := []string{
		`<xsl:copy-of select="$v"/>`,
		`<o><xsl:copy-of select="$v//*:b"/></o>`,
		`<o xmlns:p="zz"><xsl:copy-of select="$v//*:b" copy-namespaces="no"/></o>`,
		`<o><xsl:sequence select="$v//*[3], $v//*:c"/></o>`,
		`<xsl:copy-of select="$v" copy-namespaces="no"/>`,
		`<o><xsl:value-of select="$v//*/serialize(.)" separator="&#10;"/></o>`,
		`<o><xsl:perform-sort select="$v//*[position() lt 5]"><xsl:sort select="name()"/></xsl:perform-sort></o>`,
		`<xsl:apply-templates select="$v/node()"/>`,
		`<o><xsl:copy-of select="copy-of($v//*[2]), snapshot($v//*[4])"/></o>`,
		`<o><xsl:for-each select="$v//*:b"><xsl:copy><xsl:copy-of select="*"/></xsl:copy></xsl:for-each></o>`,
		// The namespace nodes as nodes: their identity, order and parents.
		`<xsl:for-each select="$v//*"><xsl:variable name="n" select="namespace::*"/><ns c="{count($n | namespace::*)}" p="{$n/parent::*/name()}"
			o="{every $a in $n, $b in (@*, *) satisfies $a &lt;&lt; $b}" i="{count(distinct-values($n/generate-id()))}"
			e="{deep-equal(., copy-of(.))}" l="{(($v//namespace::*)[last()] except $n)/name()}"><xsl:copy-of select="$n[name()='p']"/></ns></xsl:for-each>`,
		`<xsl:variable name="k" as="element()"><xsl:copy-of select="($v//*)[last()]"/></xsl:variable><o><xsl:copy-of select="$k/namespace::*[name()='p']"/><xsl:copy-of select="$k"/></o>`,
	}
	ok, failed := 0, 0
	for i := 0; i < 500; i++ {
		var src, s strings.Builder
		src.WriteString(`<r xmlns:p="u1" xmlns:q="u2" xmlns:k="u3"`)
		if r.Intn(2) == 0 {
			src.WriteString(` xmlns="d0"`)
		}
		src.WriteString(">")
		for j := 0; j < 5; j++ {
			gen(&src, 0, true)
		}
		src.WriteString("</r>")
		decls := []string{"", ` xmlns:p="u1" xmlns:q="u2"`, ` xmlns:p="u1" xmlns:q="u7" xmlns="sd"`, ` xmlns:p="u1" xmlns:q="u2" xmlns:ex="ex" exclude-result-prefixes="ex q"`}[r.Intn(4)]
		if decls == "" {
			decls = ` xmlns:p="sp" xmlns:q="sq" exclude-result-prefixes="#all"`
		}
		s.WriteString(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"` + decls + `>` + show +
			`<xsl:attribute-set name="s"><xsl:attribute name="p:as" namespace="sets">1</xsl:attribute><xsl:attribute name="as2" namespace="u2">1</xsl:attribute></xsl:attribute-set>`)
		s.WriteString(rules[r.Intn(2)])
		for j, k := 1, r.Intn(4); j <= k; j++ {
			s.WriteString(strings.Replace(rules[2+r.Intn(len(rules)-2)], "match=", fmt.Sprintf(`priority="%d" match=`, j), 1))
		}
		final := r.Intn(len(finals))
		s.WriteString(`<xsl:template match="/" priority="9"><out><xsl:variable name="v"><xsl:apply-templates/></xsl:variable>` + finals[final] +
			`<xsl:call-template name="show"><xsl:with-param name="v" select="$v"/></xsl:call-template></out></xsl:template></xsl:stylesheet>`)
		ss, err := Compile(s.String())
		if err != nil {
			t.Fatal(err)
		}
		run := func(off, noList bool) string {
			disableNSShare, disableNSList = off, noList
			out, _, err := ss.Transform(src.String(), nil)
			if err != nil {
				return "error " + err.Error()
			}
			return out
		}
		// (An element serialized out of its tree declares what it inherits after
		// what it has itself: the order may differ.)
		sorted := func(s string) string {
			return regexp.MustCompile(`( xmlns(:\w+)?="[^"]*")+`).ReplaceAllStringFunc(s, func(m string) string {
				l := strings.SplitAfter(m, `"`)
				var decls []string
				for i := 0; i+1 < len(l); i += 2 {
					decls = append(decls, l[i]+l[i+1])
				}
				slices.Sort(decls)
				return strings.Join(decls, "")
			})
		}
		got, want := sorted(run(false, false)), sorted(run(true, false))
		if final >= len(finals)-2 {
			got = want // (an inherited namespace node is a new one each time)
		}
		for _, off := range []bool{false, true} {
			// The lists elements share against nodes of their own; the second
			// run finds the stylesheet's lists as the first one left them.
			if list, own, again := run(off, false), run(off, true), run(off, false); list != own || again != own {
				got, want = list, own
			}
		}
		if got != want {
			at := 0
			for at < len(got) && at < len(want) && got[at] == want[at] {
				at++
			}
			from := max(0, at-500)
			t.Fatalf("round %d\nsource %s\nstylesheet %s\nshared ...%s\nown    ...%s", i, src.String(), s.String(),
				got[from:min(len(got), at+300)], want[from:min(len(want), at+300)])
		}
		if strings.HasPrefix(want, "error") {
			failed++
		} else {
			ok++
			for _, tag := range strings.Split(want, "<") {
				// (The parser, like encoding/xml, lets this one pass.)
				if strings.Count(strings.SplitN(tag, ">", 2)[0], ` xmlns="`) > 1 {
					t.Fatalf("round %d: default namespace declared twice in <%s", i, tag)
				}
			}
			if _, err := xmltree.Parse(want); err != nil {
				t.Fatalf("round %d: the result is not XML: %v\nsource %s\nstylesheet %s\nresult %s", i, err, src.String(), s.String(), want)
			}
		}
	}
	t.Log(ok, "results and", failed, "errors compared")
}

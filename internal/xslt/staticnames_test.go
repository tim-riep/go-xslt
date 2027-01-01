package xslt

import (
	"math/rand"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// XPath 3.1 §2.3.1: a name that nothing declares is a static error, also in a
// branch that is never evaluated.
func TestUndeclaredNamesAreStaticErrors(t *testing.T) {
	sheet := func(version, decls, body string) string {
		return `<xsl:stylesheet version="` + version + `" ` + specNS + ` xmlns:g="urn:f"><xsl:output method="text"/>` + decls +
			`<xsl:template name="xsl:initial-template" match="/">ok` + body + `</xsl:template></xsl:stylesheet>`
	}
	dead := func(expr string) string {
		return `<xsl:if test="false()"><xsl:sequence select="` + expr + `"/></xsl:if>`
	}
	const decls = `<xsl:variable name="v" select="1"/><xsl:param name="g:p" select="$later"/><xsl:variable name="later" select="2"/>
<xsl:function name="f:one" as="xs:integer"><xsl:param name="a"/><xsl:sequence select="$a"/></xsl:function>`
	var cases []specCase
	for _, c := range [][2]string{
		{"nope()", "XPST0017"}, {"true(1)", "XPST0017"}, {"count#7", "XPST0017"}, {"nope#1", "XPST0017"}, {"1 => nope()", "XPST0017"},
		{"1 => count(2)", "XPST0017"}, {"math:pi(1)", "XPST0017"}, {"xs:date()", "XPST0017"}, {"xs:nope(1)", "XPST0017"},
		{"current-group(1)", "XPST0017"}, {"f:one()", "XPST0017"}, {"f:two(1)", "XPST0017"}, {"f:one#2", "XPST0017"},
		{"Q{urn:f}two(1)", "XPST0017"}, {"function($a) { nope($a) }", "XPST0017"},
		{"$x", "XPST0008"}, {"$f:v", "XPST0008"}, {"$p", "XPST0008"}, {"1 => $x()", "XPST0008"}, {"function($a) { $b }", "XPST0008"},
		{"(let $a := 1 return $a), $a", "XPST0008"}, {"for $a in $a return 1", "XPST0008"}, {"some $a in 1, $b in $c satisfies $a", "XPST0008"},
		{"(function($a) { 1 }, $a)", "XPST0008"}, {"(function($a) { }, $a)", "XPST0008"},
		{"p:x", "XPST0081"}, {"p:x()", "XPST0081"}, {"$p:x", "XPST0081"}, {"*[p:x]", "XPST0081"}, {"@p:*", "XPST0081"}, {"self::p:*", "XPST0081"},
		{"element(p:x)", "XPST0081"}, {"1 instance of p:t", "XPST0081"}, {"1 instance of math:t", "XPST0051"},
		{"element(*, t)", "XPST0008"}, {"attribute(a, f:t)", "XPST0008"}, {"document-node(element(a, f:t?))", "XPST0008"},
		{"element(, xs:string)", "XPST0003"}, {". instance of element(*, xs:untyped), attribute(*, xs:anySimpleType)", ""},
		{"f:one(1), f:one#1, g:one(1), Q{urn:f}one(1), 1 => f:one(), $v, $f:p, $g:p, $Q{urn:f}p, $later", ""},
		{"let $Q{}b := 1 return ($b, $Q{ }b)", ""}, {"let $b := 1 return $Q{}b", ""}, {"for $Q{}b in 1 return $b + $Q{}v", ""}, {"(function($Q{}b) { $b })(1)", ""},
		{"some $Q{}b in 1 satisfies $b", ""}, {"let $Q{urn:q}b := 1 return $b", "XPST0008"}, {"let $b := 1 return $Q{urn:q}b", "XPST0008"},
		{"for $a in 1, $b in $a return $b", ""}, {"let $f:a := 1, $b := $g:a return $b", ""}, {"some $a in 1 satisfies $a", ""},
		{"function($a, $b) { $a + $b + (for $c in 1 return $c + $a) }", ""},
		{"current-group(), current(), key('k', 1), math:pi(), xs:date('x'), concat(1, 2, 3, 4, 5), 1 instance of xs:date", ""},
		{"f:x/@f:y/self::f:*/xml:x", ""},
	} {
		want := ""
		if c[1] == "" {
			want = "ok"
		}
		cases = append(cases, specCase{name: c[0], code: c[1], want: want, sheet: sheet("3.0", decls, dead(c[0]))})
	}
	for _, c := range []struct{ name, version, decls, body, code string }{
		{"a variable before", "3.0", "", `<xsl:variable name="a" select="1"/>` + dead("$a"), ""},
		{"a variable after", "3.0", "", dead("$a") + `<xsl:variable name="a" select="1"/>`, "XPST0008"},
		{"a variable of another block", "3.0", "", `<xsl:if test="false()"><xsl:variable name="a" select="1"/><xsl:sequence select="$a"/></xsl:if>` + dead("$a"), "XPST0008"},
		{"a variable in its own select", "3.0", "", `<xsl:variable name="a" select="$a"/>`, "XPST0008"},
		{"a local variable of another template", "3.0", `<xsl:template name="o"><xsl:param name="a"/></xsl:template>`, dead("$a"), "XPST0008"},
		{"a parameter of xsl:iterate", "3.0", "", `<xsl:iterate select="()"><xsl:param name="a" select="1"/><xsl:on-completion select="$a[. gt 1]"/><xsl:sequence select="$a"/></xsl:iterate>`, ""},
		{"xsl:catch", "3.0", "", `<xsl:try select="1 idiv 1[. gt 1]"><xsl:catch xmlns:err="http://www.w3.org/2005/xqt-errors" select="$err:code"/></xsl:try>`, ""},
		{"an attribute value template", "3.0", "", `<xsl:if test="false()"><a b="{$c}"/></xsl:if>`, "XPST0008"},
		{"a text value template", "3.0", "", `<xsl:if test="false()" expand-text="yes">{nope()}</xsl:if>`, "XPST0017"},
		{"a pattern", "3.0", `<xsl:template match="a[$x]"/>`, "", "XPST0008"},
		{"a type in a pattern", "3.0", `<xsl:template match="element(*, t)"/>`, "", "XPST0008"},
		{"a type of the default namespace", "3.0", `<xsl:template match="element(*, untyped)" xpath-default-namespace="http://www.w3.org/2001/XMLSchema"/>`, "", ""},
		{"a prefix in a pattern", "3.0", `<xsl:template match="p:a"/>`, "", "XPST0081"},
		{"a prefix bound further in", "3.0", "", `<xsl:if test="false()" xmlns:p="urn:p"><xsl:sequence select="p:a"/></xsl:if>`, ""},
		{"a later version", "4.0", "", dead("nope(), $x, true(1), f:two()"), ""},
		{"XSLT 1.0 behavior and a function of a namespace", "1.0", "", dead("f:two()"), ""},
		{"an accumulator rule", "3.0", `<xsl:accumulator name="c" initial-value="0"><xsl:accumulator-rule match="a" select="$value + 1"/></xsl:accumulator>`, "", ""},
		{"$value elsewhere", "3.0", "", dead("$value"), "XPST0008"},
	} {
		want := ""
		if c.code == "" {
			want = "ok"
		}
		cases = append(cases, specCase{name: c.name, code: c.code, want: want, sheet: sheet(c.version, c.decls, c.body)})
	}
	specRunAll(t, "", cases)
}

// The variables noted as they are compiled are those the walk finds.
func TestSeesLocalMatchesWalk(t *testing.T) {
	doc, err := xmltree.Parse(`<xsl:stylesheet version="3.0" ` + specNS + `>
<xsl:variable name="a"/>
<xsl:template name="t"><xsl:param name="a"/><xsl:param name="f:b"/><xsl:variable name="c"><xsl:variable name="d"/><e/></xsl:variable>
 <xsl:for-each select="1"><xsl:variable name="c"/><e/><xsl:variable name="d"><e/></xsl:variable><e><xsl:variable name="a"/><e/></e></xsl:for-each><e/><xsl:variable name="d"/><e/></xsl:template>
<xsl:function name="f:x"><xsl:param name="c"/><e/><xsl:variable name="b"/><e/></xsl:function>
<xsl:accumulator name="acc"><xsl:accumulator-rule match="x"><xsl:variable name="value"/><e/></xsl:accumulator-rule></xsl:accumulator>
</xsl:stylesheet>`)
	if err != nil {
		t.Fatal(err)
	}
	var els []*xmltree.Node
	walkElements(doc, func(el *xmltree.Node) { els = append(els, el) })
	names := []string{"a", "b", "c", "d", "value"}
	rnd := rand.New(rand.NewSource(1))
	found := 0
	for range 2000 {
		// Compiled so far: every declaration up to el or a little further.
		var m nameMemo
		at := rnd.Intn(len(els))
		el, local, uri := els[at], names[rnd.Intn(len(names))], []string{"", "urn:f"}[rnd.Intn(2)]
		for _, d := range els[:min(at+1+rnd.Intn(5), len(els))] {
			if d.Space() == NS && (d.Local() == "variable" || d.Local() == "param") {
				name, _ := d.AttrLocal("name")
				m.addLocal(d, resolveQName(d, name))
			}
		}
		want := declAround(el, uri, local) != nil
		if want {
			found++
		}
		if got := m.seesLocal(el, uri, local) != nil; got != want && !(local == "value" && want) {
			t.Fatalf("$%s at line %d col %d <%s>: %v, want %v", local, el.Line, el.Col, el.Local(), got, want)
		}
	}
	if found == 0 {
		t.Fatal("no variable found")
	}
}

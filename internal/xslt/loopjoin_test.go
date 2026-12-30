package xslt

import (
	"fmt"
	"strings"
	"testing"
)

// TestLoopJoinMatchesLoop: a loop whose body is one condition gives what it gives without the
// other form, whatever the test and the body ask for.
func TestLoopJoinMatchesLoop(t *testing.T) {
	min := loopJoinMin
	loopJoinMin = 1
	defer func() { loopJoinMin = min }()
	var src strings.Builder
	src.WriteString("<r>")
	for i := range 80 {
		fmt.Fprintf(&src, `<i k="%d" v="%d"><u>%d</u></i>`, i%7, i%5, i%3)
	}
	src.WriteString("</r>")
	selects := []string{"/r/i", "//i[@v = 2]", "/r/i/@k", "$all", "1 to 9", "('1', 'a', '3')", "$maps", "/r/i[3]", "()", "(//u, 5)", "/r/i/u/text()", "reverse(/r/i)"}
	tests := []string{"@k = $k", "@k = $k and @v != 3", "not(@v = $k)", ". = $k", "u", "position() = 2", "last() = 2", "@k = current()/@v", "current()/@k = $k", ".", "@v", "exists(@v[. = $k])",
		"@k = $k or @v = 1", "?k = $k", "$k = '3'", "key('k', @v)/@v = '1'", "xs:integer(@k) = 3", "error()", "f:even(.)", "starts-with(@k, $k)", "@k &lt; $k", "true()", "(@k, @v)[2] = $k", "$all[@k = current()/@k][1]/@v = @v"}
	bodies := []string{`<xsl:value-of select="@v, ."/>`, `<xsl:value-of select="position(), last()"/>`, `<xsl:for-each select="u"><xsl:value-of select="position()"/></xsl:for-each>`,
		`<xsl:call-template name="p"/>`, `<a b="{@k}"/>`, `<xsl:copy-of select="."/>`, `<xsl:if test="@v = 1"><b/></xsl:if>`, `<xsl:sequence select="."/>`, ``, `<xsl:variable name="k" select="@v"/><c><xsl:value-of select="$k, current()"/></c>`, `<xsl:number value="position()"/>`}
	forms := []string{`<xsl:if test="%s">%s</xsl:if>`, `<xsl:choose><xsl:when test="%s">%s</xsl:when></xsl:choose>`, `<xsl:sort select="@v"/><xsl:if test="%s">%s</xsl:if>`,
		`<xsl:if test="%s" xpath-default-namespace="n">%s</xsl:if>`, `<xsl:if test="%s">%s</xsl:if>x`,
		`<xsl:choose><xsl:when test="@k = $k and u = 2">1</xsl:when><xsl:when test="%s">%s</xsl:when></xsl:choose>`, `<xsl:if test="%s">%s</xsl:if><xsl:if test="@v = $k">2</xsl:if>`,
		`<xsl:choose><xsl:when test="%s">%s</xsl:when><xsl:when test="@v = $k and error()">3</xsl:when><xsl:otherwise/></xsl:choose>`,
		`<xsl:if test="@v = 1 and @k != 2">4</xsl:if><xsl:choose><xsl:when test="%s">%s</xsl:when><xsl:when test="u = 1">3</xsl:when></xsl:choose>`,
		`<xsl:sort select="position()" order="descending" data-type="number"/><xsl:if test="%s">%s</xsl:if>`}
	joined := 0
	n := 0
	for _, version := range []string{"3.0", "1.0"} {
		for _, sel := range selects {
			for ti, test := range tests {
				for fi, form := range forms {
					body := bodies[(n+ti)%len(bodies)]
					n++
					if (n+fi)%3 != 0 && fi > 1 {
						continue
					}
					sheet := `<xsl:stylesheet version="` + version + `" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="f" exclude-result-prefixes="#all">
<xsl:key name="k" match="i" use="@k"/><xsl:function name="f:even"><xsl:param name="x"/><xsl:sequence select="string-length(string($x)) mod 2 = 0"/></xsl:function>
<xsl:template name="p"><xsl:value-of select="position()"/></xsl:template>
<xsl:template match="/"><xsl:variable name="all" select="//i"/><xsl:variable name="maps" select="(1 to 9) ! map{'k': ., 'v': 2}"/><out><xsl:for-each select="1, 3, 'a', 3"><xsl:variable name="k" select="."/><o><xsl:for-each select="` +
						strings.ReplaceAll(sel, "/r/i", "$all/../i") + `">` + fmt.Sprintf(form, test, body) + `</xsl:for-each></o></xsl:for-each></out></xsl:template></xsl:stylesheet>`
					run := func(off bool) string {
						disableLoopJoin = off
						defer func() { disableLoopJoin = false }()
						ss, err := CompileWith(sheet, "", CompileOptions{Features: &Features{BackwardsCompatible: version == "1.0"}})
						if err != nil {
							return "compile: " + err.Error()
						}
						if !off {
							for _, tm := range ss.templates {
								joined += joins(tm.body)
							}
						}
						out, _, err := ss.Transform(src.String(), nil)
						if err != nil {
							return "error: " + err.Error()
						}
						return out
					}
					if got, want := run(false), run(true); got != want {
						t.Fatalf("for-each %s, version %s: %s\ngives   %.400s\ninstead %.400s", sel, version, fmt.Sprintf(form, test, body), got, want)
					}
				}
			}
		}
	}
	t.Log(n, "loops,", joined, "in the other form")
}

// joins counts the loops below body that have another form.
func joins(body []instruction) (n int) {
	for _, in := range body {
		switch v := in.(type) {
		case *litElement:
			n += joins(v.body)
		case *forEach:
			if n += joins(v.body); v.join != nil {
				n++
			}
		}
	}
	return n
}

// An error below a loop or a quantified expression ends it at once: whatever may call a function
// is not evaluated a second time, which in a recursion would double the work at every level.
func TestErrorsInRecursiveLoops(t *testing.T) {
	min := loopJoinMin
	loopJoinMin = 1
	defer func() { loopJoinMin = min }()
	var src strings.Builder
	src.WriteString("<r>")
	for i := range 60 {
		cost := fmt.Sprint(i)
		if i == 59 {
			cost = "x"
		}
		fmt.Fprintf(&src, `<i id="%d" p="%d" cost="%s"/>`, i, i-1, cost)
	}
	src.WriteString("</r>")
	for _, body := range []string{
		`<xsl:sequence select="sum(for $x in $all return if ($x/@p = $id) then xs:integer($x/@cost) + f:n($x/@id) else ())"/>`,
		`<xsl:sequence select="sum(for $y in 1, $x in $all return if ($x/@p = $id) then xs:integer($x/@cost) + f:n($x/@id) else ())"/>`,
		`<xsl:sequence select="some $x in $all[@p = $id] satisfies xs:integer($x/@cost) + f:n($x/@id) = -1"/>`,
		`<xsl:sequence select="some $x in $all[@p = $id], $y in (xs:integer($x/@cost), f:n($x/@id)) satisfies $y = -1"/>`,
		`<xsl:sequence select="every $x in $all[@p = $id] satisfies xs:integer($x/@cost) + f:n($x/@id) != -1"/>`,
		`<xsl:sequence select="filter($all, function($x) { $x/@p = $id and xs:integer($x/@cost) + f:n($x/@id) = -1 })"/>`,
		`<xsl:for-each select="$all"><xsl:if test="@p = $id"><xsl:sequence select="xs:integer(@cost) + f:n(@id)"/></xsl:if></xsl:for-each>`,
		`<xsl:for-each select="$all"><xsl:if test="@p = $id and xs:integer(@cost) + f:n(@id) = -1"><a/></xsl:if></xsl:for-each>`,
		`<xsl:for-each select="$all[@p = $id]/(xs:integer(@cost), f:n(@id))"><xsl:if test=". = -1"><a/></xsl:if></xsl:for-each>`,
	} {
		sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="f" exclude-result-prefixes="#all">
<xsl:output omit-xml-declaration="yes"/><xsl:variable name="all" select="/r/i"/>
<xsl:function name="f:n"><xsl:param name="id"/><xsl:message select="'at ' || $id"/>` + body + `</xsl:function>
<xsl:template match="/"><xsl:try><o><xsl:value-of select="count(f:n('0'))"/></o><xsl:catch xmlns:err="http://www.w3.org/2005/xqt-errors"><c><xsl:value-of select="local-name-from-QName($err:code)"/></c></xsl:catch></xsl:try></xsl:template></xsl:stylesheet>`
		ss, err := Compile(sheet)
		if err != nil {
			t.Fatal(err)
		}
		for run := range 2 { // (the second one knows that the loops are long)
			res, err := ss.TransformFull(src.String(), nil, "")
			if err != nil || !strings.Contains(res.Output, ">FORG0001</c>") || len(res.Messages) == 0 || len(res.Messages) > 60 {
				t.Errorf("%s, run %d: %+v, %v", body, run, res, err)
			}
		}
	}
}

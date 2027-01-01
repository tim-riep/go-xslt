package xslt

import (
	"fmt"
	"strings"
	"testing"
)

// tailSheets are recursions whose call stands last. N is the number of steps;
// deep says that the calls really are in tail position, so that more steps
// than the depth limit allows must work.
var tailSheets = []struct {
	name string
	deep bool
	body string
}{
	{"function, if", true, `<xsl:template match="/"><o><xsl:value-of select="f:f(1, 0)"/></o></xsl:template>
<xsl:function name="f:f"><xsl:param name="i"/><xsl:param name="s"/><xsl:sequence select="if ($i gt N) then $s else f:f($i + 1, $s + $i)"/></xsl:function>`},
	{"function, choose and let", true, `<xsl:template match="/"><o><xsl:value-of select="f:f(1, 0)"/></o></xsl:template>
<xsl:function name="f:f" as="xs:integer"><xsl:param name="i" as="xs:integer"/><xsl:param name="s" as="xs:integer"/>
<xsl:variable name="j" select="$i + 1"/><xsl:choose><xsl:when test="$i le N"><xsl:sequence select="let $t := $s + $i, $u := $t return f:f($j, $u)"/></xsl:when><xsl:otherwise><xsl:sequence select="$s"/></xsl:otherwise></xsl:choose></xsl:function>`},
	{"function, braced name", true, `<xsl:template match="/"><o><xsl:value-of select="f:f(1)"/></o></xsl:template>
<xsl:function name="f:f"><xsl:param name="i"/><xsl:sequence select="if ($i gt N) then 'end' else Q{urn:f}f($i + 1)"/></xsl:function>`},
	{"function, two calls in tail position", true, `<xsl:template match="/"><o><xsl:value-of select="f:f(1, 0, 0)"/></o></xsl:template>
<xsl:function name="f:f"><xsl:param name="i"/><xsl:param name="a"/><xsl:param name="b"/><xsl:sequence select="if ($i gt N) then ($a, $b) else if ($i mod 2 = 0) then f:f($i + 1, $a + 1, $b) else f:f($i + 1, $b, $a)"/></xsl:function>`},
	{"function, arguments converted", true, `<xsl:template match="/"><o><xsl:value-of select="f:f(1, xs:untypedAtomic('0'))"/></o></xsl:template>
<xsl:function name="f:f" as="xs:string"><xsl:param name="i" as="xs:double"/><xsl:param name="s" as="xs:string"/><xsl:sequence select="if ($i gt N) then concat($s, $i instance of xs:double) else f:f(xs:integer($i) + 1, xs:untypedAtomic($i))"/></xsl:function>`},
	{"function, argument of the wrong type", true, `<xsl:template match="/"><o><xsl:value-of select="f:f(1, 1)"/></o></xsl:template>
<xsl:function name="f:f"><xsl:param name="i"/><xsl:param name="s" as="xs:integer"/><xsl:sequence select="if ($i gt N) then $s else f:f($i + 1, if ($i = N) then 'x' else 1)"/></xsl:function>`},
	{"function, result of the wrong type", true, `<xsl:template match="/"><o><xsl:value-of select="f:f(1)"/></o></xsl:template>
<xsl:function name="f:f" as="xs:integer"><xsl:param name="i"/><xsl:sequence select="if ($i gt N) then 'x' else f:f($i + 1)"/></xsl:function>`},
	{"function, result converted once", true, `<xsl:template match="/"><o><xsl:value-of select="f:f(1) instance of xs:double"/></o></xsl:template>
<xsl:function name="f:f" as="xs:double"><xsl:param name="i"/><xsl:sequence select="if ($i gt N) then 1 else f:f($i + 1)"/></xsl:function>`},
	{"function items that hold the parameters", false, `<xsl:template match="/"><o><xsl:value-of select="for $g in f:f(1, ()) return $g()"/></o></xsl:template>
<xsl:function name="f:f"><xsl:param name="i"/><xsl:param name="l"/><xsl:variable name="v" select="$i * 2"/><xsl:sequence select="if ($i gt 60) then $l else f:f($i + 1, ($l, function() { $i || '-' || $v }))"/></xsl:function>`},
	{"function called in its own arguments", false, `<xsl:template match="/"><o><xsl:value-of select="f:a(2, 5)"/></o></xsl:template>
<xsl:function name="f:a"><xsl:param name="m"/><xsl:param name="n"/><xsl:sequence select="if ($m = 0) then $n + 1 else if ($n = 0) then f:a($m - 1, 1) else f:a($m - 1, f:a($m, $n - 1))"/></xsl:function>`},
	{"function, not the last thing", false, `<xsl:template match="/"><o><xsl:value-of select="f:f(1), f:g(1)"/></o></xsl:template>
<xsl:function name="f:f"><xsl:param name="i"/><xsl:sequence select="if ($i gt 50) then 0 else 1 + f:f($i + 1)"/></xsl:function>
<xsl:function name="f:g"><xsl:param name="i"/><xsl:sequence select="if ($i gt 50) then 0 else ($i, f:g($i + 1))"/></xsl:function>`},
	{"functions of one name", false, `<xsl:template match="/"><o><xsl:value-of select="f:f(1)"/></o></xsl:template>
<xsl:function name="f:f"><xsl:param name="i"/><xsl:sequence select="if ($i gt 50) then f:f($i, 'x') else f:f($i + 1)"/></xsl:function>
<xsl:function name="f:f"><xsl:param name="i"/><xsl:param name="x"/><xsl:sequence select="if ($i gt 60) then $x else f:f($i + 1, $x || $i)"/></xsl:function>`},
	{"functions that call each other", false, `<xsl:template match="/"><o><xsl:value-of select="f:e(40), f:e(41)"/></o></xsl:template>
<xsl:function name="f:e"><xsl:param name="i"/><xsl:sequence select="if ($i = 0) then true() else if ($i mod 7 = 0) then f:o($i - 1) else f:e($i - 2)"/></xsl:function>
<xsl:function name="f:o"><xsl:param name="i"/><xsl:sequence select="if ($i le 0) then false() else if ($i mod 5 = 0) then f:e($i - 1) else f:o($i - 2)"/></xsl:function>`},
	{"function with instructions", false, `<xsl:template match="/"><o><xsl:sequence select="f:f(1)"/></o></xsl:template>
<xsl:function name="f:f"><xsl:param name="i"/><a i="{$i}"/><xsl:if test="$i lt 40"><xsl:sequence select="f:f($i + 1)"/></xsl:if></xsl:function>`},
	{"function, nodes", true, `<xsl:template match="/"><o><xsl:copy-of select="f:f(r/a, ())"/></o></xsl:template>
<xsl:function name="f:f" as="element()*"><xsl:param name="l" as="element()*"/><xsl:param name="m" as="element()?"/><xsl:sequence select="if (empty($l)) then $m else f:f(tail($l), if ($m/@k gt head($l)/@k) then $m else head($l))"/></xsl:function>`},
	{"template, choose", true, `<xsl:template match="/"><o><xsl:call-template name="t"/></o></xsl:template>
<xsl:template name="t"><xsl:param name="i" select="1"/><xsl:param name="s" select="0"/><xsl:choose><xsl:when test="$i gt N"><xsl:value-of select="$s"/></xsl:when><xsl:otherwise><xsl:call-template name="t"><xsl:with-param name="i" select="$i + 1"/><xsl:with-param name="s" select="$s + $i"/></xsl:call-template></xsl:otherwise></xsl:choose></xsl:template>`},
	{"template that writes", true, `<xsl:template match="/"><o><xsl:call-template name="t"/><z/></o></xsl:template>
<xsl:template name="t"><xsl:param name="i" select="1"/><xsl:if test="$i mod 1000 = 1"><a i="{$i}"/>x</xsl:if><xsl:variable name="i" select="$i + 1"/><xsl:if test="$i le N"><xsl:call-template name="t"><xsl:with-param name="i" select="$i"/></xsl:call-template></xsl:if></xsl:template>`},
	{"template, typed", true, `<xsl:template match="/"><o><xsl:variable name="v" as="xs:integer"><xsl:call-template name="t"/></xsl:variable><xsl:value-of select="$v"/></o></xsl:template>
<xsl:template name="t" as="xs:integer"><xsl:param name="i" as="xs:integer" select="1"/><xsl:param name="s" as="xs:integer" select="0"/><xsl:choose><xsl:when test="$i gt N"><xsl:sequence select="$s"/></xsl:when><xsl:otherwise><xsl:call-template name="t"><xsl:with-param name="i" select="$i + 1"/><xsl:with-param name="s" select="$s + $i"/></xsl:call-template></xsl:otherwise></xsl:choose></xsl:template>`},
	{"template, typed, wrong at the end", true, `<xsl:template match="/"><o><xsl:call-template name="t"/></o></xsl:template>
<xsl:template name="t" as="xs:integer"><xsl:param name="i" select="1"/><xsl:choose><xsl:when test="$i gt N"><xsl:sequence select="'x'"/></xsl:when><xsl:otherwise><xsl:call-template name="t"><xsl:with-param name="i" select="$i + 1"/></xsl:call-template></xsl:otherwise></xsl:choose></xsl:template>`},
	{"template, typed, with instructions", false, `<xsl:template match="/"><o><xsl:call-template name="t"/></o></xsl:template>
<xsl:template name="t" as="element()*"><xsl:param name="i" select="1"/><a i="{$i}"/><xsl:if test="$i lt 40"><xsl:call-template name="t"><xsl:with-param name="i" select="$i + 1"/></xsl:call-template></xsl:if></xsl:template>`},
	{"template, defaults and a parameter left out", true, `<xsl:template match="/"><o><xsl:call-template name="t"/></o></xsl:template>
<xsl:template name="t"><xsl:param name="i" select="1"/><xsl:param name="d" select="$i * 2"/><xsl:param name="e">e</xsl:param><xsl:choose><xsl:when test="$i gt N"><xsl:value-of select="$i, $d, $e"/></xsl:when><xsl:when test="$i mod 3 = 0"><xsl:call-template name="t"><xsl:with-param name="i" select="$i + 1"/><xsl:with-param name="e" select="'f'"/></xsl:call-template></xsl:when><xsl:otherwise><xsl:call-template name="t"><xsl:with-param name="d" select="$d"/><xsl:with-param name="i" select="$i + 1"/></xsl:call-template></xsl:otherwise></xsl:choose></xsl:template>`},
	{"template, required parameter", false, `<xsl:template match="/"><o><xsl:call-template name="t"><xsl:with-param name="i" select="1"/></xsl:call-template></o></xsl:template>
<xsl:template name="t"><xsl:param name="i" required="yes" as="xs:integer"/><xsl:value-of select="$i"/><xsl:if test="$i lt 5"><xsl:call-template name="t"><xsl:with-param name="i" select="$i + 1.5"/></xsl:call-template></xsl:if></xsl:template>`},
	{"template, tunnel parameters", true, `<xsl:template match="/"><o><xsl:call-template name="t"><xsl:with-param name="w" tunnel="yes" select="'a'"/></xsl:call-template><xsl:call-template name="u"/></o></xsl:template>
<xsl:template name="t"><xsl:param name="i" select="1"/><xsl:param name="w" tunnel="yes" select="'none'"/><xsl:choose><xsl:when test="$i gt N"><xsl:value-of select="$w"/><xsl:call-template name="u"/></xsl:when><xsl:when test="$i mod 40 = 0"><xsl:call-template name="t"><xsl:with-param name="i" select="$i + 1"/><xsl:with-param name="w" tunnel="yes" select="$w || $i"/></xsl:call-template></xsl:when><xsl:otherwise><xsl:call-template name="t"><xsl:with-param name="i" select="$i + 1"/></xsl:call-template></xsl:otherwise></xsl:choose></xsl:template>
<xsl:template name="u"><xsl:param name="w" tunnel="yes" select="'none'"/><u><xsl:value-of select="$w"/></u></xsl:template>`},
	{"template, function items", false, `<xsl:template match="/"><o><xsl:call-template name="t"/></o></xsl:template>
<xsl:template name="t"><xsl:param name="i" select="1"/><xsl:param name="l" select="()"/><xsl:variable name="v" select="$i * 2"/><xsl:choose><xsl:when test="$i gt 60"><xsl:value-of select="for $g in $l return $g()"/></xsl:when><xsl:otherwise><xsl:call-template name="t"><xsl:with-param name="i" select="$i + 1"/><xsl:with-param name="l" select="$l, function() { $i || '-' || $v }"/></xsl:call-template></xsl:otherwise></xsl:choose></xsl:template>`},
	{"template within an element, a loop, a variable", false, `<xsl:template match="/"><o><xsl:call-template name="t"/></o></xsl:template>
<xsl:template name="t"><xsl:param name="i" select="1"/><xsl:if test="$i lt 6"><a><xsl:for-each select="1 to 2"><xsl:call-template name="t"><xsl:with-param name="i" select="$i + ."/></xsl:call-template></xsl:for-each></a><xsl:variable name="v"><xsl:call-template name="t"><xsl:with-param name="i" select="$i + 2"/></xsl:call-template></xsl:variable><v><xsl:value-of select="$v"/></v><xsl:call-template name="t"><xsl:with-param name="i" select="$i + 3"/></xsl:call-template></xsl:if></xsl:template>`},
	{"template called for its own parameters", false, `<xsl:template match="/"><o><xsl:call-template name="t"/></o></xsl:template>
<xsl:template name="t"><xsl:param name="i" select="1"/><xsl:param name="a" select="0"/><xsl:param name="b" select="0"/><xsl:choose><xsl:when test="$i gt 6"><xsl:value-of select="$a, $b"/></xsl:when><xsl:otherwise><xsl:call-template name="t"><xsl:with-param name="i" select="$i + 1"/><xsl:with-param name="a" select="$a || $i"/><xsl:with-param name="b"><xsl:call-template name="t"><xsl:with-param name="i" select="$i + 3"/><xsl:with-param name="a" select="'n'"/></xsl:call-template></xsl:with-param></xsl:call-template></xsl:otherwise></xsl:choose></xsl:template>`},
	{"template, focus and rule", false, `<xsl:template match="/"><o><xsl:apply-templates select="r/a[@k &lt; 9]"/></o></xsl:template>
<xsl:template match="a" name="t"><xsl:param name="i" select="1"/><b><xsl:value-of select="@k, position(), last(), $i"/></b><xsl:if test="$i lt 4"><xsl:call-template name="t"><xsl:with-param name="i" select="$i + 1"/></xsl:call-template></xsl:if></xsl:template>`},
	{"template, an error in a parameter", false, `<xsl:template match="/"><o><xsl:try><xsl:call-template name="t"/><xsl:catch errors="*">caught <xsl:value-of select="$err:code" xmlns:err="http://www.w3.org/2005/xqt-errors"/></xsl:catch></xsl:try><xsl:call-template name="u"/></o></xsl:template>
<xsl:template name="t"><xsl:param name="i" select="1"/><xsl:param name="x"/><xsl:call-template name="t"><xsl:with-param name="i" select="$i + 1"/><xsl:with-param name="x" select="1 div (20 - $i)"/></xsl:call-template></xsl:template>
<xsl:template name="u"><xsl:param name="i" select="1"/><xsl:if test="$i lt 9"><xsl:value-of select="$i"/><xsl:call-template name="u"><xsl:with-param name="i" select="$i + 1"/></xsl:call-template></xsl:if></xsl:template>`},
	{"siblings", true, `<xsl:template match="/"><o><xsl:apply-templates select="r/a[1]"/><z/></o></xsl:template>
<xsl:template match="a"><xsl:param name="s" select="0"/><xsl:if test="@k mod 1000 = 0"><b s="{$s}" p="{position()}/{last()}"/></xsl:if><xsl:apply-templates select="following-sibling::*[1]"><xsl:with-param name="s" select="$s + @k"/></xsl:apply-templates></xsl:template>`},
	{"siblings, several rules and modes", true, `<xsl:template match="/"><o><xsl:apply-templates select="r/a[1]" mode="m"/><z/></o></xsl:template>
<xsl:template match="a" mode="m"><xsl:param name="s" select="0"/><xsl:choose><xsl:when test="following-sibling::*"><xsl:apply-templates select="following-sibling::*[1]" mode="#current"><xsl:with-param name="s" select="$s + @k"/></xsl:apply-templates></xsl:when><xsl:otherwise><e><xsl:value-of select="$s"/><xsl:apply-templates select="../a[@k = 3]"/></e></xsl:otherwise></xsl:choose></xsl:template>
<xsl:template match="a[@k mod 5 = 0]" mode="m" priority="3"><xsl:param name="t" select="'d'"/><xsl:param name="s"/><xsl:apply-templates select="following-sibling::a[1]" mode="#current"><xsl:with-param name="s" select="$s"/></xsl:apply-templates></xsl:template>
<xsl:template match="a">plain<xsl:value-of select="@k"/></xsl:template>`},
	{"siblings, a rule with a type, built-in rules", false, `<xsl:template match="/"><o><xsl:apply-templates select="r/a[1]"/></o></xsl:template>
<xsl:template match="a"><xsl:param name="s" select="0"/><xsl:value-of select="$s"/>,<xsl:apply-templates select="following-sibling::*[1]"><xsl:with-param name="s" select="$s + 1"/></xsl:apply-templates></xsl:template>
<xsl:template match="a[@k = 7]" as="element()"><xsl:param name="s" as="xs:integer"/><seven s="{$s}"/></xsl:template>
<xsl:template match="a[@k = 4]" priority="4"><xsl:param name="s"/><xsl:apply-templates select="following-sibling::*[1]/node()[1]"><xsl:with-param name="s" select="$s"/></xsl:apply-templates></xsl:template>`},
	{"siblings, tunnel parameters and a mode for after", true, `<xsl:template match="/"><o><xsl:apply-templates select="r/a[1]" mode="m"><xsl:with-param name="w" tunnel="yes" select="'w'"/></xsl:apply-templates><xsl:apply-templates select="r/a[1]" mode="n"/></o></xsl:template>
<xsl:template match="a" mode="m"><xsl:param name="w" tunnel="yes" select="'none'"/><xsl:if test="last() = 1 and @k mod 5 = 0"><xsl:value-of select="$w"/></xsl:if><xsl:apply-templates select="following-sibling::*[1]" mode="m"/></xsl:template>
<xsl:template match="a" mode="n"><xsl:param name="w" tunnel="yes" select="'none'"/><n><xsl:value-of select="$w"/></n></xsl:template>`},
	{"rules in another mode and what comes after", false, `<xsl:template match="/"><o><xsl:apply-templates select="r/a[1]"/><xsl:apply-templates select="r/a[2]" mode="m"/></o></xsl:template>
<xsl:template match="a"><p><xsl:apply-templates select="." mode="c"/><xsl:apply-templates select="." mode="#current"><xsl:with-param name="q" select="1"/></xsl:apply-templates></p></xsl:template>
<xsl:template match="a" mode="c"><xsl:apply-templates select="following-sibling::a[1]" mode="m"/></xsl:template>
<xsl:template match="a[@k = 1]" priority="7"><xsl:call-template name="g"/><xsl:apply-templates select="following-sibling::a[2]/@k" mode="#current"/></xsl:template>
<xsl:template name="g"><xsl:apply-templates select="following-sibling::a[1]" mode="m"/></xsl:template>
<xsl:template match="@k">plain</xsl:template><xsl:template match="@k" mode="m">inner</xsl:template>
<xsl:template match="a" mode="m"><m><xsl:value-of select="@k"/></m></xsl:template>`},
	{"siblings, next-match", false, `<xsl:template match="/"><o><xsl:apply-templates select="r/a[1]"/></o></xsl:template>
<xsl:template match="a[@k lt 40]" priority="2"><c><xsl:next-match/></c><xsl:apply-templates select="following-sibling::*[1]"/></xsl:template><xsl:template match="a"><xsl:value-of select="@k"/></xsl:template>`},
	{"siblings, a declared mode", false, `<xsl:mode on-no-match="fail"/><xsl:template match="/"><o><xsl:apply-templates select="r/a[1]"/></o></xsl:template>
<xsl:template match="a[@k lt 40]"><xsl:value-of select="@k"/><xsl:apply-templates select="following-sibling::*[1]"/></xsl:template>`},
}

// TestTailCalls: a call in tail position made in place gives what the same
// call gives made as any other, output and error alike, and as many of them
// as the step budget allows.
func TestTailCalls(t *testing.T) {
	defer func() { disableTailCalls = false }()
	doc := func(n int) string {
		var b strings.Builder
		b.WriteString("<r>")
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, `<a k="%d"/>`, i)
		}
		return b.String() + "</r>"
	}
	small, large := doc(60), doc(12000)
	for _, s := range tailSheets {
		run := func(n, src string, plain bool) string {
			disableTailCalls = plain
			out, err := mtERun(t, `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="urn:f" exclude-result-prefixes="#all">`+strings.ReplaceAll(s.body, "N", n)+`</xsl:stylesheet>`, src)
			return fmt.Sprint(out, err)
		}
		for _, n := range []string{"0", "1", "2", "57", "2000"} {
			if got, want := run(n, small, false), run(n, small, true); got != want {
				t.Errorf("%s, N=%s:\n got %.300s\nwant %.300s", s.name, n, got, want)
			}
		}
		if !s.deep {
			continue
		}
		if got := run("12000", large, false); strings.Contains(got, "XPDY0130") {
			t.Errorf("%s: %.300s", s.name, got)
		}
		if got := run("12000", large, true); !strings.Contains(got, "XPDY0130") {
			t.Errorf("%s: not beyond the limit without tail calls: %.300s", s.name, got)
		}
	}
}

// TestEndlessTailCallsStop: a recursion in tail position that never ends runs
// into the step budget.
func TestEndlessTailCallsStop(t *testing.T) {
	for _, body := range []string{
		`<xsl:template match="/"><xsl:sequence select="f:f(1)"/></xsl:template><xsl:function name="f:f"><xsl:param name="i"/><xsl:sequence select="f:f($i)"/></xsl:function>`,
		`<xsl:template match="/" name="t"><xsl:call-template name="t"/></xsl:template>`,
		`<xsl:template match="/"><xsl:apply-templates select="(/)[1]"/></xsl:template>`,
		`<xsl:template match="/"><xsl:apply-templates select="r[1]"/></xsl:template><xsl:template match="r"><xsl:apply-templates select="self::r[1]"/></xsl:template>`,
	} {
		_, err := mtERun(t, `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:f="urn:f">`+body+`</xsl:stylesheet>`, "<r/>")
		if err == nil || !strings.Contains(err.Error(), "XPDY0130") {
			t.Errorf("%s: %v", body, err)
		}
	}
}

package xslt

import (
	"fmt"
	"strings"
	"testing"
)

// TestErrorsInRecursion: a function that calls itself in every kind of expression and
// instruction, an error at the bottom. Whatever is evaluated in a shorter way and then, for the
// error, as it is written, takes twice as long at every level (2^40 calls here).
func TestErrorsInRecursion(t *testing.T) {
	exprs := []string{
		`$d[@k = f:g($n)]`,
		`$d[f:g($n)]`,
		`$d[f:g($n) = @k][1]`,
		`$d[position() = f:g($n)]`,
		`$d[position() le f:g($n)]`,
		`$d[f:g($n) + 1]`,
		`string-join(for $x in $d return f:g($n))`,
		`string-join($d ! f:g($n), ",")`,
		`string-join(($d, f:g($n)))`,
		`count($d[@k = "k1" and f:g($n)])`,
		`count($d[@k = f:g($n) or @v = 1])`,
		`sum($d ! f:g($n))`,
		`f:g($n) + 1`,
		`f:g($n) = 1`,
		`f:g($n) * 2.0 > 3`,
		`max((1, f:g($n)))`,
		`max($d/f:g($n))`,
		`$d/f:g($n)`,
		`$d/(@k, f:g($n))`,
		`not(f:g($n))`,
		`boolean($d[f:g($n)])`,
		`exists($d[@k = f:g($n)])`,
		`(1, f:g($n))[2]`,
		`(f:g($n), 1)[1]`,
		`$d = f:g($n)`,
		`$d/@k = f:g($n)`,
		`f:g($n) = $d/@k`,
		`(1 to 5) = f:g($n)`,
		`concat("a", f:g($n))`,
		`substring(string(f:g($n)), 1)`,
		`let $q := f:g($n) return $q`,
		`if (f:g($n)) then 1 else 2`,
		`if (f:g($n) = 1 or f:g($n) = 2) then 1 else 2`,
		`f:g($n) and true()`,
		`true() and f:g($n)`,
		`false() or f:g($n)`,
		`map{"a": f:g($n)}?a`,
		`map:merge(($d ! map{string(@k): f:g($n)}))?a`,
		`sort($d, (), function($x){f:g($n)})`,
		`fold-left($d, 0, function($a,$b){f:g($n)})`,
		`for-each($d, function($x){f:g($n)})`,
		`filter($d, function($x){f:g($n) = 1})`,
		`some $x in $d satisfies f:g($n) = $x`,
		`every $x in $d satisfies f:g($n) = $x/@k`,
		`some $x in $d, $y in $d satisfies $x/@k = f:g($n)`,
		`xs:integer(f:g($n))`,
		`f:g($n) castable as xs:integer`,
		`f:g($n) instance of xs:integer`,
		`(f:g($n) treat as item())`,
		`$d except $d[f:g($n)]`,
		`$d intersect f:g($n)`,
		`($d | f:g($n))`,
		`count(($d, $d[f:g($n)]))`,
		`distinct-values($d/f:g($n))`,
		`index-of($d/@k, f:g($n))`,
		`subsequence($d, f:g($n))`,
		`1 to f:g($n)`,
		`$d[last() - f:g($n)]`,
		`$d[@v > f:g($n)]`,
		`count($d[@v > f:g($n)])`,
		`generate-id(f:g($n)) = generate-id($d[1])`,
		`$d[generate-id(.) = generate-id(f:g($n))]`,
		`- f:g($n)`,
		`deep-equal($d, f:g($n))`,
		`array{f:g($n)}?1`,
		`[f:g($n)](1)`,
		`tokenize(f:g($n), " ")`,
		`$d[@k=(f:g($n), 1)]`,
		`$d/@k[. = f:g($n)]`,
		`$d/..//i[@k = f:g($n)]`,
		`$d[not(@k = f:g($n))]`,
		`$d[count(preceding-sibling::i) = f:g($n)]`,
		`for $x in $d[1], $y in $d[f:g($n)] return if ($x/@k=$y/@k) then 1 else ()`,
		`avg($d/f:g($n))`,
		`$d[string(@k) = string(f:g($n))]`,
	}
	bodies := []string{
		`<xsl:for-each select="$d"><xsl:sequence select="f:g($n)"/></xsl:for-each>`,
		`<xsl:for-each select="$d"><xsl:sort select="f:g($n)"/><xsl:sequence select="."/></xsl:for-each>`,
		`<xsl:for-each-group select="$d" group-by="f:g($n)"><xsl:sequence select="1"/></xsl:for-each-group>`,
		`<xsl:for-each-group select="$d" group-adjacent="f:g($n)"><xsl:sequence select="1"/></xsl:for-each-group>`,
		`<xsl:variable name="q" select="f:g($n)"/><xsl:sequence select="$q"/>`,
		`<xsl:variable name="q"><xsl:value-of select="f:g($n)"/></xsl:variable><xsl:sequence select="$q"/>`,
		`<xsl:variable name="q" as="xs:integer*"><xsl:sequence select="f:g($n)"/></xsl:variable><xsl:sequence select="$q"/>`,
		`<xsl:value-of select="f:g($n)"/>`,
		`<xsl:text expand-text="yes">{f:g($n)}</xsl:text>`,
		`<a b="{f:g($n)}"/>`,
		`<xsl:choose><xsl:when test="f:g($n) = 1">1</xsl:when><xsl:when test="f:g($n) = 2">1</xsl:when></xsl:choose>`,
		`<xsl:apply-templates select="$d[f:g($n)]"/>`,
		`<xsl:iterate select="$d"><xsl:param name="p" select="f:g($n)"/><xsl:next-iteration/></xsl:iterate>`,
		`<xsl:number value="f:g($n)"/>`,
		`<xsl:map><xsl:map-entry key="1" select="f:g($n)"/></xsl:map>`,
		`<xsl:perform-sort select="$d"><xsl:sort select="f:g($n)"/></xsl:perform-sort>`,
		`<xsl:copy-of select="f:g($n)"/>`,
		`<xsl:evaluate xpath="'$z + 1'"><xsl:with-param name="z" select="f:g($n)"/></xsl:evaluate>`,
		`<xsl:analyze-string select="f:g($n)" regex="a"><xsl:matching-substring/></xsl:analyze-string>`,
		`<xsl:where-populated><xsl:sequence select="f:g($n)"/></xsl:where-populated>`,
	}
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", `"`, "&quot;")
	for _, e := range exprs {
		bodies = append(bodies, `<xsl:sequence select="`+esc.Replace(e)+`"/>`)
	}
	var src strings.Builder
	src.WriteString("<r>")
	for i := range 60 {
		fmt.Fprintf(&src, `<i k="k%d" v="%d"/>`, i%9, i%7)
	}
	src.WriteString("</r>")
	for _, version := range []string{"3.0", "1.0"} {
		for _, body := range bodies {
			ss, err := CompileWith(`<xsl:stylesheet version="`+version+`" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="f" xmlns:map="http://www.w3.org/2005/xpath-functions/map" exclude-result-prefixes="#all">
<xsl:variable name="d" select="/r/i"/>
<xsl:function name="f:g"><xsl:param name="n"/><xsl:message select="'at'"/><xsl:sequence select="if ($n = 0) then error() else f:n($n - 1)"/></xsl:function>
<xsl:function name="f:n"><xsl:param name="n"/>`+body+`</xsl:function>
<xsl:template match="/"><xsl:try><xsl:value-of select="f:n(40)"/><xsl:catch xmlns:err="http://www.w3.org/2005/xqt-errors"><c><xsl:value-of select="$err:code"/></c></xsl:catch></xsl:try></xsl:template></xsl:stylesheet>`, "", CompileOptions{Features: &Features{BackwardsCompatible: version == "1.0"}})
			if err != nil {
				t.Errorf("%s: %v", body, err)
				continue
			}
			res, err := ss.TransformFull(src.String(), nil, "")
			if err != nil || !strings.Contains(res.Output, "FOER0000") || len(res.Messages) != 41 {
				t.Errorf("version %s, %s: %v, %+v", version, body, err, res)
			}
		}
	}
}

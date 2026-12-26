package xslt

import "testing"

// TestActionFunctionsCapture: a function item written as the action of a
// higher-order function does not capture its context; one made in its body, or
// handed out by it, still sees the bindings it was made under.
func TestActionFunctionsCapture(t *testing.T) {
	var cases []specCase
	for _, c := range [][2]string{
		{`for-each(1 to 3, function($x) { function() { $x } }) ! .()`, `1 2 3`},
		{`for $y in 1 to 2 return for-each(1 to 2, function($x) { function() { $x * 10 + $y } }) ! .()`, `11 21 12 22`},
		{`(for $y in 1 to 3 return for-each($y, function($x) { function() { $x * 10 + $y + $v } })) ! .()`, `111 122 133`},
		{`filter(1 to 4, function($x) { for-each($x, function($z) { $z mod 2 = 0 }) })`, `2 4`},
		{`fold-left(1 to 3, function() { $v }, function($f, $x) { function() { $f() + $x } })()`, `106`},
		{`fold-right(1 to 3, function() { $v }, function($x, $f) { function() { $f() * $x } })()`, `600`},
		{`for-each-pair(1 to 2, 3 to 4, function($a, $b) { function($c) { $a * $b * $c } }) ! .(2)`, `6 16`},
		{`sort((3, 1, 2), (), function($x) { -$x + count($d//i[@n &gt; $x]) })`, `3 2 1`},
		{`map:for-each(map{'a': 1}, function($k, $w) { function() { $k || $w || $v } }) ! .()`, `a1100`},
		{`array:for-each([1, 2], function($x) { function() { $x + $v } })?* ! .()`, `101 102`},
		{`let $p := for-each(?, function($x) { $x + $v }) return $p(1 to 2)`, `101 102`},
		{`for-each($d//i, function($n) { f:up($n) })`, `20 19 12.5`},
		{`$d//i ! for-each(@n, function($n) { $n + $v })`, `110 109 102.5`},
		{`u:for-each(1, function($x) { $x + $v }) ! .(7)`, `107`},
		{`for $i in 1 to 2 return u:for-each(1, function($x) { $x + $i }) ! .(7)`, `8 9`},
	} {
		cases = append(cases, specCase{name: c[0], src: typedSrc, sheet: `
<xsl:function name="f:up"><xsl:param name="n"/><xsl:variable name="v" select="10"/><xsl:sequence select="for-each($n/@n, function($x) { $x + $v })"/></xsl:function>
<xsl:function name="u:for-each" xmlns:u="urn:u"><xsl:param name="a"/><xsl:param name="g"/><xsl:sequence select="$g"/></xsl:function>
<xsl:template match="/" xmlns:u="urn:u"><xsl:variable name="d" select="."/><xsl:variable name="v" select="100"/>
<xsl:value-of select="` + c[0] + `"/>|<xsl:variable name="w" select="` + c[0] + `"/><xsl:value-of select="$w"/></xsl:template>`,
			want: c[1] + "|" + c[1]})
	}
	specRunAll(t, "", cases)
}

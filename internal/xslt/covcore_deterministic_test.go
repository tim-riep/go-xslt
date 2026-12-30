package xslt

import (
	"strings"
	"testing"
)

// A function declared new-each-time="no" is deterministic (XSLT 3.0 §10.3.7):
// two calls whose arguments are identical (F&O 3.1 §1.7.4) return the same
// nodes, whatever the arguments are.
func TestCoreDeterministicFunction(t *testing.T) {
	const src = `<r xmlns:p="urn:p" a="1"><b/><b/></r>`
	same := func(attrs, x, y string) string {
		return `<xsl:function name="f:x" ` + attrs + `><xsl:param name="a"/><e/></xsl:function><xsl:template match="/"><xsl:value-of select="f:x(` + x + `) is f:x(` + y + `)"/></xsl:template>`
	}
	var cases []coreCase
	for _, c := range []struct{ x, y, want string }{
		{"1", "1", "true"},
		{"1", "2", "false"},
		{"1", "1.0", "false"}, // not precisely the same type
		{"'1'", "xs:untypedAtomic('1')", "false"},
		{"()", "()", "true"},
		{"(1, 2)", "(1, 2)", "true"},
		{"(1, 2)", "(2, 1)", "false"},
		{"('a', 'b')", "'a b'", "false"},
		{"xs:QName('xs:a')", "xs:QName('xs:a')", "true"},
		{"xs:QName('xs:a')", "xs:QName('fn:a')", "false"},
		{"/r", "/r", "true"},
		{"/r/b[1]", "/r/b[2]", "false"},
		{"/r/@a", "/r/@a", "true"},
		{"/r/namespace::p", "/r/namespace::p", "true"},
		{"/r/namespace::p", "/r/namespace::xml", "false"},
		{"/r/namespace::p", "/r/b[1]/namespace::p", "false"},
		{"[1, (2, 3)]", "[1, (2, 3)]", "true"},
		{"[1, (2, 3)]", "[(1, 2), 3]", "false"},
		{"[]", "()", "false"},
		{"map{'a': 1, 'b': /r}", "map{'b': /r, 'a': 1}", "true"},
		{"map{'a': 1}", "map{'a': 2}", "false"},
		{"map{'a': 1}", "map{'b': 1}", "false"},
		{"map{'a': [/r/b[1]]}", "map{'a': [/r/b[2]]}", "false"},
	} {
		cases = append(cases, coreCase{name: c.x + " and " + c.y, src: src, body: same(`new-each-time="no"`, c.x, c.y), want: c.want})
	}
	// A cache alone is a hint; the result is the same value.
	cases = append(cases, coreCase{name: "cached", src: src, body: `<xsl:function name="f:x" cache="yes"><xsl:param name="a"/><xsl:sequence select="count($a), $a instance of map(*)"/></xsl:function><xsl:template match="/"><xsl:value-of select="for $i in 1 to 2 return (f:x(/r), f:x(map{'a': 1}), f:x([1]), f:x(true#0), f:x([true#0]))"/></xsl:template>`,
		want: "1 false 1 true 1 false 1 false 1 false 1 false 1 true 1 false 1 false 1 false"})
	// Functions in the arguments: each call is evaluated.
	cases = append(cases, coreCase{name: "a map and an array with functions", src: src, body: `<xsl:function name="f:x" new-each-time="no"><xsl:param name="a"/><xsl:sequence select="$a?1(2)"/></xsl:function><xsl:template match="/"><xsl:value-of select="f:x([function($n) { $n + 1 }]), f:x([function($n) { $n + 2 }]), f:x(map{1: function($n) { $n + 3 }})"/></xsl:template>`, want: "3 4 5"})
	// The items of a loop are values, not nodes.
	cases = append(cases, coreCase{name: "items of a loop", src: src, body: `<xsl:function name="f:x" new-each-time="no"><xsl:param name="a"/><xsl:sequence select="$a + 1"/></xsl:function><xsl:template match="/"><xsl:for-each select="1, 2, 1"><xsl:value-of select="f:x(.)"/></xsl:for-each></xsl:template>`, want: "232"})
	// The arguments are those the function gets: converted to the types of its
	// parameters.
	for _, c := range []struct{ as, x, y, want string }{
		{"xs:string", "/r/b[1]", "/r/b[2]", "true"},
		{"xs:string", "/r/b[1]", "/r/@a", "false"},
		{"xs:untypedAtomic+", "/r/b", "/r/b", "true"},
		{"xs:double", "1", "1.0", "true"},
		{"xs:double", "1", "/r/@a", "true"},
		{"xs:double?", "()", "1", "false"},
		{"node()", "/r/b[1]", "/r/b[2]", "false"},
	} {
		for _, attr := range []string{`new-each-time="no"`, `cache="yes"`} {
			cases = append(cases, coreCase{name: attr + " " + c.as + ": " + c.x + " and " + c.y, src: src, body: strings.Replace(same(attr, c.x, c.y), `<xsl:param name="a"/>`, `<xsl:param name="a" as="`+c.as+`"/>`, 1), want: c.want})
		}
	}
	coreRun(t, cases)
}

package xslt

import (
	"strings"
	"testing"
)

// XSLT 3.0 §10.4 dynamic XPath evaluation (xsl:evaluate).
func TestInstrSpecEvaluate(t *testing.T) {
	ns := `<r xmlns:p="urn:p"><p:a>v</p:a></r>`
	specRunAll(t, "", []specCase{
		{name: "with-params map", want: "10", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'$x * 2'" with-params="map{QName('', 'x'): 5}"/></xsl:template>`},
		{name: "with-param children", want: "2", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'$p + 1'"><xsl:with-param name="p" select="1"/></xsl:evaluate></xsl:template>`},
		{name: "with-params not a map", code: "XTTE3165", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'1'" with-params="1"/></xsl:template>`},
		{name: "with-params key not a QName", code: "XTTE3165", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'1'" with-params="map{'x': 1}"/></xsl:template>`},
		{name: "atomic context item", want: "6", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'. + 1'" context-item="5"/></xsl:template>`},
		{name: "node context item", src: `<r><a>x</a></r>`, want: "x", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'string(a)'" context-item="/r"/></xsl:template>`},
		// An empty context-item means the focus is absent.
		{name: "empty context item", code: "XPDY0002", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'name(.)'" context-item="()"/></xsl:template>`},
		// XTTE3210: context-item with more than one item.
		{name: "two context items", code: "XTTE3210", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'.'" context-item="1, 2"/></xsl:template>`},
		// The namespace-context node supplies the in-scope namespaces.
		{name: "namespace-context prefixes", src: ns, want: "v", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'string(p:a)'" context-item="/r" namespace-context="/r"/></xsl:template>`},
		// ... and its default namespace is the default element namespace.
		{name: "namespace-context default namespace", src: `<r xmlns="urn:d"><a>w</a></r>`, want: "w", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'string(a)'" context-item="/*" namespace-context="/*"/></xsl:template>`},
		{name: "namespace-context two nodes", src: `<r><a/><a/></r>`, code: "XTTE3170", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'1'" namespace-context="//a"/></xsl:template>`},
		{name: "base-uri", want: "http://example.com/x/", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'string(static-base-uri())'" base-uri="http://example.com/x/"/></xsl:template>`},
		{name: "as converts the result", want: "true", sheet: `
<xsl:template match="/"><xsl:variable name="v"><xsl:evaluate xpath="'3'" as="xs:double"/></xsl:variable><xsl:value-of select="$v = '3'"/></xsl:template>`},
		// The function conversion rules have no error code of their own here.
		{name: "as mismatch", code: "XPTY0004", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'(1, 2)'" as="xs:integer"/></xsl:template>`},
		// XTDE3160: a static error in the evaluated expression, including the
		// XSLT functions §10.4.1 keeps out of its static context.
		{name: "current() unavailable", code: "XTDE3160", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'current()'" context-item="."/></xsl:template>`},
		{name: "system-property unavailable", code: "XTDE3160", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'system-property(&quot;xsl:version&quot;)'"/></xsl:template>`},
		{name: "attribute result at the top", src: `<r a="7"/>`, code: "SENR0001", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'/r/@a'" context-item="."/></xsl:template>`},
		{name: "attribute result onto an element", src: `<r a="7"/>`, want: `<e a="7"/>`, sheet: specXML(`
<xsl:template match="/"><e><xsl:evaluate xpath="'/r/@a'" context-item="."/></e></xsl:template>`)},
		{name: "public function is available", want: "4", sheet: `
<xsl:function name="f:d" visibility="public"><xsl:param name="n"/><xsl:sequence select="$n * 2"/></xsl:function>
<xsl:template match="/"><xsl:evaluate xpath="'f:d(2)'"/></xsl:template>`},
		{name: "attribute result into a document", src: `<r a="7"/>`, code: "XTDE0420", sheet: `
<xsl:template match="/"><xsl:variable name="v"><xsl:evaluate xpath="'/r/@a'" context-item="."/></xsl:variable><xsl:copy-of select="$v"/></xsl:template>`},
		{name: "attribute result as text", src: `<r a="7"/>`, want: "7", sheet: `
<xsl:template match="/"><xsl:value-of><xsl:evaluate xpath="'/r/@a'" context-item="."/></xsl:value-of></xsl:template>`},
		// What a public function does itself is no concern of the static context.
		{name: "public function that uses more", want: "223.0k", src: `<r id="k"/>`, sheet: `
<xsl:key name="k" match="*" use="@id"/><xsl:function name="f:priv"><xsl:param name="n"/><xsl:sequence select="$n * 11"/></xsl:function>
<xsl:function name="f:d" visibility="public"><xsl:param name="n"/><xsl:param name="r"/><xsl:sequence select="f:priv($n), system-property('xsl:version'), key('k', 'k', $r)/@id/string()"/></xsl:function>
<xsl:template match="/"><xsl:value-of><xsl:evaluate xpath="'f:d(2, .)'" context-item="."/></xsl:value-of></xsl:template>`},
		{name: "xpath converted to a string", want: "2", src: `<r>1+1</r>`, sheet: `
<xsl:template match="/"><xsl:evaluate xpath="r"/></xsl:template>`},
		{name: "xpath of two items", code: "XPTY0004", src: `<r><a>1</a><a>1</a></r>`, sheet: `
<xsl:template match="/"><xsl:evaluate xpath="//a"/></xsl:template>`},
		{name: "xpath a number", code: "XPTY0004", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="1"/></xsl:template>`},
		{name: "namespace-context empty", code: "XTTE3170", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'1'" namespace-context="nix"/></xsl:template>`},
		{name: "namespace-context no node", code: "XTTE3170", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'1'" namespace-context="1"/></xsl:template>`},
		{name: "schema-aware is a template", want: "1", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'1'" schema-aware="{'yes'}"/></xsl:template>`},
		{name: "schema-aware is neither yes nor no", code: "XTDE0030", sheet: `
<xsl:template match="/"><xsl:evaluate xpath="'1'" schema-aware="{'n'}"/></xsl:template>`},
		// The parameters are evaluated in the context of the stylesheet.
		{name: "parameters do not see each other", want: "s1", sheet: `
<xsl:template match="/"><xsl:variable name="p" select="'s'"/><xsl:value-of><xsl:evaluate xpath="'$q, $p'"><xsl:with-param name="p" select="1"/><xsl:with-param name="q" select="$p"/></xsl:evaluate></xsl:value-of></xsl:template>`},
	})
}

// The names of a target expression are those of its own static context (XSLT 3.0
// §10.4.1), and one that means nothing is an error wherever it stands.
func TestEvaluateStaticContext(t *testing.T) {
	const sheet = `<xsl:variable name="g" select="'global'"/><xsl:key name="k" match="*" use="name()"/>
<xsl:function name="f:pub" visibility="public"><xsl:param name="n"/><xsl:sequence select="$n"/></xsl:function>
<xsl:function name="f:priv" visibility="private"><xsl:param name="n"/><xsl:sequence select="$n"/></xsl:function>
<xsl:template match="/"><xsl:variable name="l" select="'local'"/><xsl:variable name="c" select="."/>
<xsl:for-each select="1 to 2"><xsl:evaluate xpath="'%s'" context-item="$c" with-params="map{QName('', 'd'): 5}"><xsl:with-param name="p" select="7"/></xsl:evaluate>;</xsl:for-each></xsl:template>`
	var cases []specCase
	for _, c := range [][2]string{
		{"$p", "7;7;"}, {"$d", "5;5;"}, {"$g", ""}, {"$l", ""}, {"$c", ""}, {"for $l in 3 return $l", "3;3;"},
		{"if (true()) then 2 else $g", ""}, {"if (true()) then 2 else f:priv(1)", ""}, {"if (true()) then 2 else f:none(1)", ""},
		{"if (true()) then 2 else f:pub(1, 2)", ""}, {"if (true()) then 2 else zz:a", ""}, {"if (true()) then 2 else abs()", ""},
		{"f:pub(3)", "3;3;"}, {"f:pub#1(4)", "4;4;"}, {"f:priv#1(4)", ""}, {"abs(-1)", "1;1;"}, {"math:pow(2, 3)", "8;8;"},
		{"key(''k'', ''r'')/name()", ""}, {"document(''d.xml'')", ""}, {"accumulator-before(''a'')", ""}, {"copy-of(.)", ""}, {"snapshot(.)", ""},
		{"stream-available(''d.xml'')", ""}, {"available-system-properties()", ""}, {"current-output-uri()", ""}, {"regex-group(1)", ""},
		{"map:size(map{1:2})", "1;1;"}, {"name(r)", "r;r;"}, {"zz:string(1) castable as xs:string", ""}, {"1 instance of xs:nix", ""},
	} {
		s := specCase{name: c[0], src: `<r/>`, want: c[1], sheet: strings.Replace(sheet, "%s", c[0], 1)}
		if c[1] == "" {
			s.code = "XTDE3160"
		}
		cases = append(cases, s)
	}
	specRunAll(t, "", cases)
}

package xslt

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// strGen writes random documents and random streamable stylesheets.
type strGen struct{ r *rand.Rand }

func (g strGen) of(xs ...string) string { return xs[g.r.Intn(len(xs))] }

func (g strGen) attrs() string {
	var b strings.Builder
	for _, a := range []string{"k", "v", "p:w", "t"} {
		if g.r.Intn(3) == 0 {
			fmt.Fprintf(&b, ` %s="%s"`, a, g.of("1", "2", "3", "x", "", "a b", " a  b ", "&#10;c\n", "&e;", "é"))
		}
	}
	if g.r.Intn(12) == 0 {
		b.WriteString(g.of(` xml:space="preserve"`, ` xml:lang="de"`, ` xmlns:q="urn:q"`, ` xml:base="sub/x"`, ` xml:id="i"`, ` xmlns="urn:d"`, ` xml:space="default"`, ` xmlns:p="urn:p" xmlns:q="urn:p"`, ` xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="p:t"`, ` xmlns:p="urn:other"`))
	}
	return b.String()
}

func (g strGen) elem(depth int) string {
	n := g.of("a", "a", "b", "c", "p:a")
	var b strings.Builder
	for i := g.r.Intn(4); i > 0; i-- {
		switch k := g.r.Intn(8); {
		case k < 3 && depth > 0:
			b.WriteString(g.elem(depth - 1))
		case k == 3:
			b.WriteString("<!--c" + g.of("1", "2") + "-->")
		case k == 4:
			b.WriteString("<?pi " + g.of("x", "y") + "?>")
		default:
			b.WriteString(g.of("t", "1", "2", " ", "\n ", "5.5", "a&amp;b", "<![CDATA[ z]]>", "&#10;", "&e;", "\r\n", "&#13;", "]]&gt;", "&lt;b/>", "&#x1F600;é", "&#x20;", "\t\r\n", "<![CDATA[]]>", "<![CDATA[ ]]>", "&w;"))
		}
	}
	return "<" + n + g.attrs() + ">" + b.String() + "</" + n + ">"
}

func (g strGen) doc() string {
	var b strings.Builder
	b.WriteString(g.of("", `<?xml version="1.0"?>`, `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`+"\r\n", "\ufeff"))
	b.WriteString(`<!DOCTYPE d [<!ENTITY e "ent"><!ENTITY w " "><!ATTLIST b dflt CDATA "D">` + g.of("", `<!ATTLIST a t NMTOKENS #IMPLIED i ID #IMPLIED>`, `<!ELEMENT g (a|b|c)*>`, `<!ELEMENT d ANY><!ATTLIST g xml:space (preserve|default) "preserve">`, `<!ATTLIST c p:w CDATA "W" xmlns:p CDATA "urn:p">`, `<!--x--><?y z?><!NOTATION n SYSTEM "x"><!ENTITY u SYSTEM "u.gif" NDATA n>`) + `]>` + "\n")
	b.WriteString(g.of("", "<!--top-->", "<?top x?>"))
	b.WriteString(`<d xmlns:p="urn:p"` + g.of("", ` xmlns:z="urn:z"`, ` k="1"`, ` xml:lang="en"`) + ">")
	for i := 2 + g.r.Intn(6); i > 0; i-- {
		b.WriteString(g.of("", "\n  ", " ", "text"))
		if g.r.Intn(3) > 0 {
			b.WriteString("<g" + g.attrs() + ">")
			for j := g.r.Intn(5); j > 0; j-- {
				b.WriteString(g.of("", "\n    ") + g.elem(2))
			}
			b.WriteString("</g>")
		} else {
			b.WriteString(g.elem(2))
		}
	}
	return b.String() + "</d>" + g.of("", "<!--end-->", "\n")
}

// path is a path to the records.
func (g strGen) path() string {
	return g.of("", "/", "./")[0:] + g.of("d/g/a", "d/g/*", "d/*", "*/*/*", "d/g", "d/a", "d", "*", "d/g/a/*", "d/g/p:a", "d/child::g/b") +
		g.of("", "", "", "", "[@k]", "[@k='1']", "[a]", "[b or @v]", "[not(@k)]", "[. = 't']", "[string-length() > 3]", "[self::a]", "[2]", "[position() lt 3]", "[count(*) = 1]", "[exists(@v)]", "[if (@k = '1') then 1 else 2]", "[@k != '1']", "[starts-with(@v, 'a')]", "[not(b)]", "[@k and @v]", "[@k = $g]", "[f:n(.) = 1]", "[text() = '1']", "[number(@k) gt 1]", "[name() = 'a']", "[. castable as xs:integer]", "[some $x in * satisfies $x/@k = '1']", "[@k instance of attribute()]", "[lang('en')]", "[local-name() eq 'a']")
}

// expr is an expression over a record.
func (g strGen) expr(accs, group bool) string {
	xs := []string{"@k", ".", "a", "name()", "string(.)", "@*", "count(*)", "count(node())", "*/@k", "a/b", "text()",
		"count(descendant::*)", "string-join(*/name(), ',')", "position()", "path()", "lang('de')", "lang('en')", "base-uri()",
		"in-scope-prefixes(self::*)", "count(ancestor::*)", "name(..)", "../@k", "count(preceding-sibling::*)", "count(../*)",
		"document-uri(root())", "count(//a)", "last()", "$g", "f:n(.)", "f:up(.)", "f:pre(.)", "f:s(string(.))", "f:n(@k)", "*[1]", "*[last()]", "a[2]/@k",
		"(a|b)/name()", "node()[1]", "sum(*/@k[. castable as xs:double])", "deep-equal(., .)", "descendant::a[1]", "has-children()",
		"generate-id() = generate-id(.)", "exists(following::*)", "root()/*/name()", "root(.)/d/@k", "string(/d/@k)", "current()/@k",
		"for $x in * return name($x)", "*!name()", "innermost(descendant::*)/name()", "outermost(.)/name()", "namespace-uri()",
		"serialize(.)", "snapshot(.)/ancestor::*/name()", "copy-of(.)/count(ancestor::*)", "data(@k)", "@k = '1'", "f:up#1(.)", "apply(f:pre#1, [.])",
		"map{'a': .}?a/name()", "[.](1)/name()", "sort(*, (), function($x) { string($x) })/name()", "fold-left(*, 0, function($x, $y) { $x + 1 })",
		"namespace::*[name() = 'z']/string()", "resolve-QName('p:x', self::*) ! string()", "key('k', '1')/name()", "id('i')/name()", "count($doc//a)", "$cnt",
		"let $x := .. return name($x)", "(. , ../*)/name()", "f:up(.) || path(.)", "nilled(self::*)", "xml-to-json(json-to-xml('[1]'))", "parent::*/name()", ". is ."}
	if accs {
		xs = append(xs, "accumulator-before('n')", "accumulator-after('n')", "accumulator-before('s')", "accumulator-after('s')", "accumulator-after('t')", "*/accumulator-before('n')",
			"accumulator-before('n')", "accumulator-after('n')", "accumulator-before('s')", "accumulator-after('s')", "accumulator-before('t')")
	}
	if os.Getenv("STREAM_RICH") == "" && g.r.Intn(12) > 0 {
		xs = []string{".//a/name()", "count(.//*)", "a//b", ".//text()", "@k or /d/g[2]", "@k and //a", "for $x in 1 return /d/count(*)", "string-join(*//a/@k)", "@k", ".", "a", "name()", "string(.)", "@*", "count(*)", "count(node())", "*/@k", "a/b", "text()", "count(descendant::*)", "string-join(*/name(), ',')", "$g", "f:n(.)", "f:s(string(.))", "f:n(@k)", "*[1]", "a[2]/@k", "(a|b)/name()", "node()[1]", "deep-equal(., .)", "namespace-uri()", "serialize(.)", "copy-of(.)/count(ancestor::*)", "data(@k)", "@k = '1'", "sort(*/@k)", "namespace::*[name() = 'z']/string()", "in-scope-prefixes(self::*)", "generate-id() = generate-id(.)", "[.](1)/name()"}
		if accs {
			xs = append(xs, "accumulator-before('n')", "accumulator-after('n')", "accumulator-before('s')", "accumulator-after('s')", "accumulator-after('t')", "*/accumulator-before('n')", "copy-of(.)/accumulator-after('s')", "copy-of(*)/accumulator-before('t')")
		}
	}
	if group {
		xs = append(xs, "count(current-group())", "current-group()/name()", "current-group()/@k", "current-group()[1]", "current-grouping-key()", "current-group()/position()", "current-group()/path()")
	}
	return g.of(xs...)
}

func (g strGen) body(depth int, accs, group bool) string {
	var b strings.Builder
	for i := 1 + g.r.Intn(2); i > 0; i-- {
		e := escAttr(g.expr(accs, group))
		in := func() string {
			if depth == 0 {
				return `<xsl:value-of select="` + escAttr(g.expr(accs, group)) + `"/>`
			}
			return g.body(depth-1, accs, group)
		}
		switch g.r.Intn(37) {
		default:
			b.WriteString(`<xsl:value-of select="` + e + `"/>,`)
		case 0:
			b.WriteString(`<xsl:copy-of select="` + g.of(".", "*", "@*", "node()", "a", "current-group()") + `"` + g.of("", ` copy-namespaces="no"`) + `/>`)
		case 1:
			b.WriteString(`<e x="{` + e + `}">` + in() + `</e>`)
		case 2:
			b.WriteString(`<xsl:if test="exists(` + e + `)">` + in() + `</xsl:if>`)
		case 3:
			b.WriteString(`<xsl:for-each select="` + g.of("*", "node()", "@*", "a", "descendant::*", "..", "current-group()", "1 to 2") + `">` + g.of("", `<xsl:sort select="string(.)"/>`) + in() + `</xsl:for-each>`)
		case 4:
			b.WriteString(`<xsl:apply-templates` + g.of("", ` select="*"`, ` select="@*"`, ` select=".."`, ` select="."`) + g.of("", ` mode="m"`) + `/>`)
		case 5:
			b.WriteString(`<xsl:copy>` + g.of("", `<xsl:copy-of select="@*"/>`) + in() + `</xsl:copy>`)
		case 6:
			b.WriteString(`<xsl:variable name="x" select="` + e + `"/><xsl:value-of select="count($x)"/>`)
		case 7:
			b.WriteString(`<xsl:call-template name="t"/>`)
		case 8:
			b.WriteString(`<xsl:number` + g.of("", ` level="any"`, ` count="*"`) + `/>`)
		case 9:
			b.WriteString(`<xsl:choose><xsl:when test="exists(` + e + `)">w</xsl:when><xsl:otherwise>` + in() + `</xsl:otherwise></xsl:choose>`)
		case 10:
			b.WriteString(`<xsl:sequence select="` + e + `"/>`)
		case 11:
			b.WriteString(`<xsl:element name="n{position()}">` + in() + `</xsl:element>`)
		case 12:
			b.WriteString(`<xsl:next-match/>`)
		case 13:
			b.WriteString(`<e><xsl:attribute name="` + g.of("z", "p:z", "{name()}z") + `" select="` + e + `"` + g.of("", ` separator="-"`) + `/>` + in() + `</e>`)
		case 14:
			b.WriteString(`<xsl:comment select="` + e + `"/><xsl:processing-instruction name="q" select="` + e + `"/>`)
		case 15:
			b.WriteString(`<xsl:analyze-string select="string(.)" regex="` + g.of("[0-9]", "t", " ") + `"><xsl:matching-substring>(<xsl:value-of select="` + g.of(".", "regex-group(0)", "position()", "last()", "$g") + `"/>)</xsl:matching-substring>` + g.of("", `<xsl:non-matching-substring><xsl:value-of select="."/></xsl:non-matching-substring>`) + `</xsl:analyze-string>`)
		case 16:
			b.WriteString(`<xsl:iterate select="` + g.of("*", "node()", "1 to 3", "@*") + `"><xsl:param name="q" select="` + e + `"/>` + in() + g.of("", `<xsl:if test="position() = 2"><xsl:break/></xsl:if>`) + `<xsl:next-iteration><xsl:with-param name="q" select="$q, 1"/></xsl:next-iteration></xsl:iterate>`)
		case 17:
			b.WriteString(`<xsl:call-template name="u"><xsl:with-param name="z" select="` + e + `"/></xsl:call-template>`)
		case 18:
			b.WriteString(`<xsl:variable name="x">` + in() + `</xsl:variable><xsl:copy-of select="$x"/><xsl:value-of select="string-length($x), $x/*/name(), $x/*/base-uri()"/>`)
		case 19:
			b.WriteString(`<xsl:copy select="` + g.of("a[1]", "@k", "text()[1]", ".") + `"` + g.of("", ` copy-namespaces="no"`) + `>` + in() + `</xsl:copy>`)
		case 21:
			b.WriteString(`<xsl:try>` + in() + `<xsl:value-of select="` + g.of("1", "xs:integer(@k)", "error()", "1 div count(a)") + `"/><xsl:catch>C<xsl:value-of select="` + e + `"/></xsl:catch></xsl:try>`)
		case 22:
			b.WriteString(`<xsl:where-populated><e>` + in() + `</e></xsl:where-populated>`)
		case 23:
			b.WriteString(`<xsl:number value="` + g.of("position()", "count(*) + 1", "count(ancestor::*) + 1", "7") + `" format="` + g.of("a", "1", "{'i'}") + `"/>`)
		case 24:
			b.WriteString(`<xsl:message select="` + e + `"/>`)
		case 25:
			b.WriteString(`<xsl:perform-sort select="` + g.of("*", "node()", "@*", "..") + `"><xsl:sort select="string(.)"/></xsl:perform-sort>`)
		case 26:
			b.WriteString(`<xsl:variable name="m" as="map(*)"><xsl:map><xsl:map-entry key="1" select="` + e + `"/><xsl:map-entry key="'x'">` + in() + `</xsl:map-entry></xsl:map></xsl:variable><xsl:value-of select="count($m?1), string-join($m?x)"/>`)
		case 27:
			b.WriteString(`<xsl:document>` + in() + `</xsl:document>`)
		case 28:
			b.WriteString(`<xsl:assert test="exists(` + e + `)" select="1"/>`)
		case 29:
			b.WriteString(`<xsl:variable name="c" select="copy-of(` + g.of(".", "*", "a[1]") + `)"/><xsl:value-of select="$c/name(), $c/` + escAttr(g.expr(accs, false)) + `"/>`)
		case 20:
			b.WriteString(`<xsl:apply-templates select="` + g.of("*", "node()", "@*", ".") + `"` + g.of("", ` mode="m"`, ` mode="#current"`) + `><xsl:sort select="` + g.of("@k", "name()", "string(.)", "count(*)") + `"` + g.of("", ` order="descending"`) + `/><xsl:with-param name="z" select="` + e + `"` + g.of("", ` tunnel="yes"`) + `/></xsl:apply-templates>`)
		}
	}
	return b.String()
}

func escAttr(s string) string { return strings.NewReplacer("<", "&lt;", `"`, "&quot;").Replace(s) }

func (g strGen) consumer(depth int, accs bool, path string) string {
	switch g.r.Intn(8) {
	case 0:
		return `<xsl:apply-templates select="` + path + `"` + g.of("", ` mode="m"`, ` mode="s"`) + `/>`
	case 1:
		return `<xsl:copy-of select="` + path + `"` + g.of("", ` copy-namespaces="no"`) + `/>`
	case 2:
		return `<xsl:iterate select="` + path + `"><xsl:param name="p" select="` + g.of("0", "()", "'s'") + `"/>` +
			g.of("", `<xsl:on-completion>[<xsl:value-of select="$p"/>]</xsl:on-completion>`) + g.body(1, accs, false) +
			g.of("", `<xsl:if test="position() = 3"><xsl:break>B</xsl:break></xsl:if>`, `<xsl:if test="@k = '2'"><xsl:break select="$p"/></xsl:if>`) +
			`<xsl:next-iteration><xsl:with-param name="p" select="` + g.of("$p, string(@k)", "position()", "name()", "$p, name()", "count($p) + 1") + `"/></xsl:next-iteration></xsl:iterate>`
	case 3, 4:
		return `<xsl:for-each-group select="` + path + `" ` + g.of(`group-starting-with="a"`, `group-starting-with="*[@k]"`, `group-ending-with="b"`, `group-ending-with="*[@v = '1']"`,
			`group-adjacent="name()"`, `group-adjacent="@k = '1'"`, `group-adjacent="string(@k)"`, `group-by="name()"`, `group-starting-with="*[a]"`, `group-starting-with="g/a"`, `group-starting-with="*[1]"`, `group-ending-with="*[position() = 2]"`) + `>(` +
			g.body(1, accs, true) + `)</xsl:for-each-group>`
	case 5:
		if depth > 0 {
			return `<xsl:fork><xsl:sequence>` + g.consumer(0, accs, path) + `</xsl:sequence><xsl:sequence>` + g.consumer(0, accs, g.of(path, g.path())) + `</xsl:sequence></xsl:fork>`
		}
	}
	return `<xsl:for-each select="` + path + `">` + g.body(2, accs, false) + `;</xsl:for-each>`
}

func (g strGen) sheet() string {
	accs := g.r.Intn(2) == 0
	var b strings.Builder
	b.WriteString(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="urn:f" xmlns:p="urn:p" exclude-result-prefixes="#all">
<xsl:param name="g" select="'G'"/><xsl:variable name="doc" select="doc('d.xml')"/><xsl:variable name="cnt" select="count($doc//*)"/>
<xsl:mode streamable="yes"/><xsl:mode name="m" streamable="yes"` + g.of("", ` on-no-match="shallow-copy"`, ` on-no-match="shallow-skip"`, ` on-no-match="deep-copy"`) + `/><xsl:mode name="s"/>
<xsl:key name="k" match="*" use="@k"/>
<xsl:function name="f:n"><xsl:param name="n"/><xsl:sequence select="count($n)"/></xsl:function>
<xsl:function name="f:up"><xsl:param name="n"/><xsl:sequence select="count($n/ancestor::*), $n/../name()"/></xsl:function>
<xsl:function name="f:pre"` + g.of("", ` as="xs:integer"`) + `><xsl:param name="n" as="node()?"/><xsl:sequence select="count($n/preceding::node())"/></xsl:function>
<xsl:function name="f:s"><xsl:param name="n" as="xs:string"/><xsl:sequence select="upper-case($n)"/></xsl:function>
`)
	if g.r.Intn(3) == 0 {
		b.WriteString(`<xsl:strip-space elements="` + g.of("*", "d g", "a") + `"/>` + g.of("", `<xsl:preserve-space elements="a"/>`))
	}
	if accs {
		fmt.Fprintf(&b, `<xsl:accumulator name="n" streamable="yes" initial-value="0"><xsl:accumulator-rule match="%s" select="$value + 1"/>%s</xsl:accumulator>
<xsl:accumulator name="s" streamable="yes" initial-value="()"><xsl:accumulator-rule match="%s" select="%s"/><xsl:accumulator-rule match="%s" phase="end" select="%s"/></xsl:accumulator>
<xsl:accumulator name="t" streamable="yes" initial-value="''"><xsl:accumulator-rule match="%s" select="%s"/></xsl:accumulator>
`, g.of("*", "a", "text()", "g", "g/a", "*[@k]", "comment()", "node()", "a[b]", "d"), g.of("", `<xsl:accumulator-rule match="g" phase="end" select="0"/>`, `<xsl:accumulator-rule match="b" select="10"/>`),
			g.of("*", "g", "a", "g|a"), g.of("$value, name()", "$value, string(@k)", "$value, count(ancestor::*)", "name()"), g.of("*", "g", "d", "a"), g.of("tail($value)", "$value", "()", "$value, accumulator-after('n')", "$value, count(*)"),
			g.of("text()", "a/text()", "*", "comment()|processing-instruction()"), g.of("$value || string()", "concat($value, .)", "$value || string-length()", "$value || path()"))
	}
	for i := g.r.Intn(4); i > 0; i-- {
		b.WriteString(`<xsl:template match="` + g.of("a", "b", "g", "*[@k]", "a/b", "g/a", "text()", "@k", "*", "a[1]", "a[last()]", "node()", "d/*", "comment()", "*[a]", "*[. = 't']", "/d/g") + `"` + g.of("", ` mode="m"`, ` mode="#all"`, ` mode="s"`) + `>{` + g.body(1, accs, false) + `}</xsl:template>` + "\n")
	}
	b.WriteString(`<xsl:template name="u"><xsl:param name="z"/><xsl:param name="y" tunnel="yes" select="()"/>[<xsl:value-of select="count($z), ` + escAttr(g.expr(false, false)) + `"/>]</xsl:template>` + "\n")
	b.WriteString(`<xsl:template name="t">` + g.body(0, false, false) + `</xsl:template>` + "\n")
	b.WriteString(`<xsl:template name="main"><out><xsl:source-document href="d.xml" streamable="@@"` + g.of("", ` use-accumulators="#all"`, ` use-accumulators="n s"`) + `>` + g.of("", "<w>", `<w q="{$g}">`, `<w q="{count(1 to 3)}">`, `<w q="{f:s('x')}">`, `<w q="{accumulator-before('n')}">`))
	s := b.String()
	open := strings.HasSuffix(s, "<w>") || strings.HasSuffix(s, `}">`)
	path := g.path()
	if g.r.Intn(4) == 0 {
		path = g.of(path+"/copy-of()", path+"/copy-of(.)", path+"!copy-of()", path+" ! fn:copy-of(.)", "copy-of("+path+")")
	}
	side := func() string {
		return g.of("", "", "", "", "", "", "", "", "", "", "", "", "text", "<h/>", `<h x="{$g}">t</h>`, `<xsl:value-of select="1 to 3"/>`, `<xsl:variable name="g" select="7"/>`, `<xsl:value-of select="name()"/>`,
			`<xsl:value-of select="count(*)"/>`, `<xsl:value-of select="position()"/>`, `<xsl:value-of select="accumulator-after('n')"/>`, `<xsl:copy/>`, `<xsl:copy-of select="."/>`, `<xsl:call-template name="t"/>`,
			`<xsl:for-each select="1 to 2"><i/></xsl:for-each>`, `<xsl:where-populated><q/></xsl:where-populated>`, `<xsl:on-empty>E</xsl:on-empty>`, `<xsl:on-non-empty>N</xsl:on-non-empty>`, `<xsl:attribute name="late" select="1"/>`, `<xsl:message select="'m'"/>`, `<xsl:sequence select="$g"/>`, `<xsl:if test="$g = 'G'">I</xsl:if>`)
	}
	inner := side() + g.consumer(1, accs, path) + side()
	switch g.r.Intn(8) {
	case 0:
		inner = `<xsl:element name="{$g}x">` + inner + `</xsl:element>` + side()
	case 1:
		inner = `<v>` + inner + `</v>` + side()
	}
	s += inner
	if open {
		s += "</w>"
	}
	return s + `</xsl:source-document></out></xsl:template></xsl:stylesheet>`
}

// TestStreamedRandomSheetsMatch runs random stylesheets over random documents
// streamed and with the whole document: what is streamed must give the same
// result, and an error only where the other gives one. STREAM_GEN=n runs n of
// them, STREAM_SEED says where to start, STREAM_MUTATE=1 spoils the documents,
// STREAM_FALL=1 compares also what is not streamed, STREAM_RICH=1 writes expressions
// that are rarely streamed.
func TestStreamedRandomSheetsMatch(t *testing.T) {
	n, seed := 1200, 1
	if v, err := strconv.Atoi(os.Getenv("STREAM_GEN")); err == nil {
		n = v
	}
	if v, err := strconv.Atoi(os.Getenv("STREAM_SEED")); err == nil {
		seed = v
	}
	dir := t.TempDir()
	run := func(sheet string) (string, string, bool) {
		before := strbStreamedRuns.Load()
		ss, err := CompileFrom(sheet, dir)
		if err != nil {
			return "", "compile: " + err.Error(), false
		}
		// (Some of the templates call themselves for ever: few steps are enough.)
		res, err := ss.TransformEntry("", Entry{Template: "main", Limits: Limits{MaxSteps: 100_000}}, dir)
		streamed := strbStreamedRuns.Load() > before
		if err != nil {
			return "", err.Error(), streamed
		}
		return res.Output, "", streamed
	}
	defer func(v bool) { strbSkipClassify = v }(strbSkipClassify)
	var streamed, bad, failed int
	for i := seed; i < seed+n; i++ {
		g := strGen{rand.New(rand.NewSource(int64(i)))}
		doc, sheet := g.doc(), g.sheet()
		if os.Getenv("STREAM_MUTATE") != "" {
			b := []byte(doc)
			for k := 1 + g.r.Intn(2); k > 0; k-- {
				i := strings.Index(doc, "<d ") + g.r.Intn(len(doc)-strings.Index(doc, "<d "))
				switch g.r.Intn(4) {
				case 0:
					i = min(i, len(b)-1)
					b = append(b[:i], b[i+1:]...)
				case 1:
					i = min(i, len(b)-1)
					b[i] = "<>&;\"'/=: a?!-[]\x01\xff"[g.r.Intn(18)]
				case 2:
					i = min(i, len(b)-1)
					j := min(len(b), i+g.r.Intn(12))
					b = append(b[:j:j], b[i:]...)
				case 3:
					b = b[:min(len(b), i)]
				}
			}
			doc = string(b)
		}
		strbSkipClassify = os.Getenv("STREAM_SKIP") != ""
		if err := os.WriteFile(filepath.Join(dir, "d.xml"), []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		got, gotErr, did := run(strings.Replace(sheet, "@@", "yes", 1))
		if !did {
			if os.Getenv("STREAM_FALL") == "" {
				continue
			}
			want, wantErr, _ := run(strings.Replace(sheet, "@@", "no", 1))
			if got != want || (gotErr == "") != (wantErr == "") && !strings.Contains(gotErr, "XTSE3430") && !strings.Contains(gotErr, "XTDE3362") {
				bad++
				if bad <= 12 {
					t.Errorf("FALL case %d:\n%s\n%s\nyes %s %s\nno    %s %s", i, doc, sheet[strings.Index(sheet, "<xsl:mode "):], got, gotErr, want, wantErr)
				}
			}
			continue
		}
		streamed++
		want, wantErr, _ := run(strings.Replace(sheet, "@@", "no", 1))
		if wantErr != "" {
			failed++
		}
		if got != want || (gotErr == "") != (wantErr == "") {
			bad++
			if bad <= 12 {
				t.Errorf("case %d (classified %v):\n%s\n%s\nstreamed %s %s\nwhole    %s %s", i, !strbSkipClassify, doc, sheet[strings.Index(sheet, "<xsl:mode "):], got, gotErr, want, wantErr)
			}
		}
	}
	t.Logf("%d of %d streamed, %d with an error, %d differ", streamed, n, failed, bad)
	if streamed < n/50 {
		t.Errorf("only %d of %d were streamed", streamed, n)
	}
}

// What a stream has dropped, not built yet or never shown must not be missed: the
// rules of one accumulator that read another, text that xsl:strip-space removes,
// patterns that count, functions that look around, and errors nobody asks for.
func TestStreamedLikeWhole(t *testing.T) {
	dir := t.TempDir()
	doc := `<d> <g> <a k="1">x<b/> </a> <a k="2"/><c/></g> <g><a k="3">y</a></g> </d>`
	if err := os.WriteFile(filepath.Join(dir, "d.xml"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	acc := func(name, rules string) string {
		return `<xsl:accumulator name="` + name + `" streamable="yes" initial-value="0">` + rules + `</xsl:accumulator>`
	}
	rule := func(match, sel string) string {
		return `<xsl:accumulator-rule match="` + match + `" select="` + sel + `"/>`
	}
	each := func(sel, val string) string {
		return `<xsl:for-each select="` + sel + `"><xsl:value-of select="` + val + `"/>;</xsl:for-each>`
	}
	groups := func(attr string) string {
		return `<xsl:for-each-group select="d/g/a" ` + attr + `><xsl:value-of select="current-group()/@k"/>;</xsl:for-each-group>`
	}
	apply := `<xsl:apply-templates select="d/g/a" mode="m"/>`
	mode := `<xsl:mode name="m" streamable="yes"/>`
	pre := `<xsl:function name="f:pre"><xsl:param name="n"/><xsl:sequence select="count($n/preceding::*)"/></xsl:function>`
	for _, c := range []struct {
		name, decls, body, want string
		streams                 bool
	}{
		{"an accumulator that reads another", acc("m", rule("a", "$value + accumulator-before('n')")) + acc("n", rule("*", "$value + 1")), each("d/g/a", "accumulator-before('m')"), "3;8;16;", true},
		{"two that read each other", acc("m", rule("a", "accumulator-after('n')")) + acc("n", rule("b", "accumulator-before('m')")), each("d/g/c", "1"), "1;", true},
		{"white space that is stripped", `<xsl:strip-space elements="*"/>` + acc("n", rule("text()", "$value + 1")), each("d/g/a", "accumulator-after('n')"), "1;1;2;", true},
		{"white space that is kept", `<xsl:strip-space elements="*"/><xsl:preserve-space elements="g"/>` + acc("n", rule("text()", "$value + 1")), each("d/g/a", "accumulator-after('n')"), "2;3;4;", true},
		{"a rule that reads the content", acc("n", rule("g", "$value + count(a)")), each("d/g/a", "accumulator-before('n')"), "2;2;3;", false},
		{"a rule that looks back", acc("n", rule("a", "path()")), each("d/g/a", "accumulator-before('n')"), "/Q{}d[1]/Q{}g[1]/Q{}a[1];/Q{}d[1]/Q{}g[1]/Q{}a[2];/Q{}d[1]/Q{}g[2]/Q{}a[1];", false},
		{"an error after what is read", acc("n", rule("g", "$value + 1")+rule("a[@k = '3']", "1 div 0")), each("d/g", "accumulator-before('n')"), "1;2;", true},
		{"an error nobody asks for", acc("n", `<xsl:accumulator-rule match="a" phase="end" select="1 div 0"/>`), `<xsl:for-each select="d/g"><xsl:if test="position() = 5"><xsl:value-of select="accumulator-after('n')"/></xsl:if>.</xsl:for-each>`, "..", true},
		{"a pattern with a number", "", groups(`group-starting-with="a[1]"`), "1 2;3;", false},
		{"a pattern with a position", "", groups(`group-ending-with="a[position() = 2]"`), "1 2;3;", false},
		{"a pattern with a counting predicate", "", groups(`group-starting-with="a[count(b)]"`), "1 2 3;", false},
		{"a pattern with the first of the parent", "", groups(`group-starting-with="g[1]/a"`), "1;2 3;", false},
		{"a pattern that looks into the record", "", groups(`group-starting-with="a[b]"`), "1 2 3;", true},
		{"the path of a record", "", each("d/g/a", "path()"), "/Q{}d[1]/Q{}g[1]/Q{}a[1];/Q{}d[1]/Q{}g[1]/Q{}a[2];/Q{}d[1]/Q{}g[2]/Q{}a[1];", false},
		{"white space in an axis", "", each("d/g/a", "count(preceding-sibling  ::  a)"), "0;1;0;", false},
		{"a rule that looks back through a function", mode + pre + `<xsl:template match="a" mode="m"><xsl:value-of select="f:pre(.)"/>;</xsl:template>`, apply, "0;2;5;", false},
		{"a rule with a harmless function", mode + `<xsl:function name="f:k"><xsl:param name="n"/><xsl:sequence select="string($n/@k)"/></xsl:function><xsl:template match="a" mode="m"><xsl:value-of select="f:k(.)"/>;</xsl:template>`, apply, "1;2;3;", true},
		{"a rule whose pattern counts", mode + `<xsl:template match="a" mode="m">-</xsl:template><xsl:template match="a[2]" mode="m">2</xsl:template>`, apply, "-2-", false},
		{"atomic values of two branches", "", `<xsl:fork><xsl:sequence><xsl:for-each select="d/g/a"><xsl:sequence select="1"/></xsl:for-each></xsl:sequence><xsl:sequence><xsl:for-each select="d/g/a"><xsl:sequence select="2"/></xsl:for-each></xsl:sequence></xsl:fork>`, "1 1 1 2 2 2", true},
	} {
		for _, streamable := range []string{"yes", "no"} {
			sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:f="urn:f" exclude-result-prefixes="#all"><xsl:output omit-xml-declaration="yes"/>` + c.decls +
				`<xsl:template name="main"><xsl:source-document href="d.xml" use-accumulators="#all" streamable="` + streamable + `">` + c.body + `</xsl:source-document></xsl:template></xsl:stylesheet>`
			got, n := strbRun1(t, sheet, dir)
			if got != c.want {
				t.Errorf("%s, streamable=%s: got %q, want %q", c.name, streamable, got, c.want)
			}
			if want := c.streams && streamable == "yes"; (n > 0) != want {
				t.Errorf("%s, streamable=%s: read as a stream: %v, want %v", c.name, streamable, n > 0, want)
			}
		}
	}
}

// An accumulator whose value depends on itself is in error whether or not the
// value is asked for (XSLT 3.0 §18.2.6, XTDE3400), other errors of its rules only
// where it is (§18.2.5).
func TestAccumulatorErrorsUnread(t *testing.T) {
	run := func(sel, read string) (string, error) {
		return specRun(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output omit-xml-declaration="yes"/>
<xsl:mode use-accumulators="a"/><xsl:accumulator name="a" initial-value="0"><xsl:accumulator-rule match="*" select="`+sel+`"/></xsl:accumulator>
<xsl:template match="/"><o><xsl:value-of select="`+read+`"/></o></xsl:template></xsl:stylesheet>`, `<d/>`)
	}
	if got, err := run("1 div 0", "accumulator-before('a')"); err != nil || got != "<o>0</o>" {
		t.Errorf("an error below the node: got %q, %v", got, err)
	}
	if _, err := run("1 div 0", "accumulator-after('a')"); err == nil || !strings.Contains(err.Error(), "FOAR0001") {
		t.Errorf("an error before the end of the node: %v", err)
	}
	if _, err := run("$value + accumulator-before('a')", "accumulator-before('a')"); err == nil || !strings.Contains(err.Error(), "XTDE3400") {
		t.Errorf("a circular accumulator: %v", err)
	}
}

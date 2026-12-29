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
	for _, a := range []string{"k", "v", "p:w"} {
		if g.r.Intn(3) == 0 {
			fmt.Fprintf(&b, ` %s="%s"`, a, g.of("1", "2", "3", "x", "", "a b"))
		}
	}
	if g.r.Intn(12) == 0 {
		b.WriteString(g.of(` xml:space="preserve"`, ` xml:lang="de"`, ` xmlns:q="urn:q"`, ` xml:base="sub/x"`, ` xml:id="i"`, ` xmlns="urn:d"`))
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
			b.WriteString(g.of("t", "1", "2", " ", "\n ", "5.5", "a&amp;b", "<![CDATA[ z]]>", "&#10;", "&e;"))
		}
	}
	return "<" + n + g.attrs() + ">" + b.String() + "</" + n + ">"
}

func (g strGen) doc() string {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE d [<!ENTITY e "ent"><!ATTLIST b dflt CDATA "D">]>` + "\n")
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
		g.of("", "", "", "", "[@k]", "[@k='1']", "[a]", "[b or @v]", "[not(@k)]", "[. = 't']", "[string-length() > 3]", "[self::a]", "[2]", "[position() lt 3]", "[count(*) = 1]", "[exists(@v)]")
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
		switch g.r.Intn(20) {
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
	b.WriteString(`<xsl:template name="t">` + g.body(0, false, false) + `</xsl:template>` + "\n")
	b.WriteString(`<xsl:template name="main"><out><xsl:source-document href="d.xml" streamable="@@"` + g.of("", ` use-accumulators="#all"`, ` use-accumulators="n s"`) + `>` + g.of("", "<w>", `<w q="{$g}">`))
	s := b.String()
	open := strings.HasSuffix(s, "<w>") || strings.HasSuffix(s, `}">`)
	s += g.consumer(1, accs, g.path())
	if open {
		s += "</w>"
	}
	return s + `</xsl:source-document></out></xsl:template></xsl:stylesheet>`
}

// TestStreamedRandomSheetsMatch runs random stylesheets over random documents
// streamed and with the whole document: what is streamed must give the same
// result, and an error only where the other gives one. STREAM_GEN=n runs n of
// them, STREAM_SEED says where to start.
func TestStreamedRandomSheetsMatch(t *testing.T) {
	n, seed := 400, 1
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
		strbSkipClassify = os.Getenv("STREAM_SKIP") != ""
		if err := os.WriteFile(filepath.Join(dir, "d.xml"), []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		got, gotErr, did := run(strings.Replace(sheet, "@@", "yes", 1))
		if !did {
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
	if streamed < n/10 {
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

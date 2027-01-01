package xslt

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/fsaccess"
)

// Overriding and hiding named templates (§3.5.4, §3.5.3.2).
func TestCorePackageTemplates(t *testing.T) {
	lib := func(name, text string) string {
		return pkAPkg("urn:pkA:"+name, "", `<xsl:template name="l:t" visibility="public">`+text+`</xsl:template><xsl:function name="l:f" visibility="public"><xsl:sequence select="'`+text+`'"/></xsl:function>
			<xsl:template name="l:`+name+`" visibility="public"><xsl:call-template name="l:t"/><xsl:value-of select="l:f()"/></xsl:template>`)
	}
	pkgs := []string{lib("one", "1"), lib("two", "2")}
	hide := `<xsl:accept component="*" names="l:t" visibility="hidden"/><xsl:accept component="function" names="l:f#0" visibility="hidden"/>`
	one, two := `<xsl:use-package name="urn:pkA:one"/>`, `<xsl:use-package name="urn:pkA:two">`+strings.Replace(hide, `"*"`, `"template"`, 1)+`</xsl:use-package>`
	const body = `<xsl:template match="/"><xsl:call-template name="l:t"/><xsl:value-of select="l:f()"/>,<xsl:call-template name="l:one"/>,<xsl:call-template name="l:two"/></xsl:template>`
	pkAWant(t, "visible first", pkAMain(one+two+body), pkgs, "11,11,22")
	pkAWant(t, "hidden first", pkAMain(two+one+body), pkgs, "11,11,22")
	pkAWant(t, "xsl:original", pkAMain(`<xsl:use-package name="urn:pkA:one"><xsl:override><xsl:template name="l:t">(<xsl:call-template name="xsl:original"/>)</xsl:template></xsl:override></xsl:use-package><xsl:template match="/"><xsl:call-template name="l:one"/></xsl:template>`), pkgs, "(1)1")
	pkAWantErr(t, "white space rules in conflict within a package", pkAMain(`<xsl:use-package name="urn:pkA:s"/><xsl:template match="/"/>`),
		[]string{pkAPkg("urn:pkA:s", "", `<xsl:strip-space elements="a"/><xsl:preserve-space elements="a"/>`)}, "XTSE0270")
	pkAWantErr(t, "a character map only the package has", pkAMain(`<xsl:use-package name="urn:pkA:c"/><xsl:output name="o" use-character-maps="l:m"/><xsl:template match="/"/>`),
		[]string{pkAPkg("urn:pkA:c", "", `<xsl:character-map name="l:m"/>`)}, "XTSE1590")
}

func coreSheetOut(attrs, body string) string {
	return `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output ` + attrs + `/>` + body + `</xsl:stylesheet>`
}

// Output definitions from files and results written to a stream.
func TestCoreOutputDefinitions(t *testing.T) {
	dir := t.TempDir()
	specWrite(t, dir, "bad.xml", `<x/>`)
	specWrite(t, dir, "none.xml", `<x`)
	specWrite(t, dir, "ok.xml", `<s:serialization-parameters xmlns:s="http://www.w3.org/2010/xslt-xquery-serialization"><s:omit-xml-declaration value="yes"/><s:indent value="no"/></s:serialization-parameters>`)
	out := func(attrs string) string {
		if strings.Contains(attrs, "method=") {
			return coreSheetOut(attrs, `<xsl:template match="/"><a>&#228;</a></xsl:template>`)
		}
		return strings.Replace(specXML(`<xsl:template match="/"><a>&#228;</a></xsl:template>`), "<xsl:output", "<xsl:output "+attrs, 1)
	}
	for _, c := range []specCase{
		{sheet: out(`parameter-document="ok.xml"`), want: "<a>ä</a>"},
		{sheet: out(`parameter-document="absent.xml"`), want: "<a>ä</a>"},
		{sheet: out(`parameter-document="bad.xml"`), code: "SEPM0017"},
		{sheet: out(`parameter-document="none.xml"`), code: "SEPM0017"},
		{sheet: out(`method="text" encoding="us-ascii"`), code: "SERE0008"},
		{sheet: out(`method="json" encoding="us-ascii"`), want: `"<a>\u00e4<\/a>"`},
		{sheet: strings.Replace(out(`method="adaptive" encoding="us-ascii"`), "<a>&#228;</a>", `<xsl:sequence select="'&#228;'"/>`, 1), want: `"?"`},
	} {
		c.name = c.sheet
		specCheck(t, dir, c)
	}
	ss, err := Compile(strings.Replace(specXML(`<xsl:template match="/"><xsl:sequence select="."/></xsl:template>`), "<xsl:output", `<xsl:output encoding="iso-8859-1"`, 1))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := ss.TransformEntryTo(&b, "<a>\u00e4</a>", Entry{EncodeOutput: true}, "", true); err != nil || b.String() != "<a>\xe4</a>" {
		t.Errorf("ISO 8859-1 octets: %q, %v", b.String(), err)
	}
	for _, method := range []string{"xml", "text", "json"} {
		ss, err := Compile(coreSheetOut(`method="`+method+`" encoding="iso-8859-1"`, `<xsl:template match="/"><xsl:sequence select="string(.)"/></xsl:template>`))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ss.TransformEntryTo(&coreFailWriter{}, "<a>x</a>", Entry{EncodeOutput: true}, "", false); err == nil {
			t.Errorf("%s: the error of the writer is lost", method)
		}
	}
}

// Limits hold for a body evaluated as a value as for one that is executed.
func TestCoreLimits(t *testing.T) {
	const f = ` xmlns:f="urn:f"`
	sheets := map[string]string{
		"typed function": `<xsl:function name="f:r" as="xs:integer"` + f + `><xsl:param name="n"/><xsl:sequence select="f:r($n + 1) + 1"/></xsl:function><xsl:template match="/"><xsl:sequence select="f:r(1)"` + f + `/></xsl:template>`,
		"typed template": `<xsl:template name="t" as="xs:integer"><xsl:if test="true()"><xsl:call-template name="t"/></xsl:if></xsl:template><xsl:template match="/"><xsl:call-template name="t"/></xsl:template>`,
		"template rule":  `<xsl:template match="/"><xsl:apply-templates select="."/></xsl:template>`,
		"named template": `<xsl:template name="t">a<xsl:call-template name="t"/></xsl:template><xsl:template match="/"><xsl:call-template name="t"/></xsl:template>`,
	}
	for name, body := range sheets {
		for _, l := range []Limits{{MaxDepth: 50}, {MaxSteps: 100}} {
			if _, err := coreEntry(t, body, "<r/>", Entry{Limits: l}); err == nil || !strings.Contains(err.Error(), "XPDY0130") {
				t.Errorf("%s with %+v: %v", name, l, err)
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := coreEntry(t, body, "<r/>", Entry{Context: ctx}); name != "typed function" && (err == nil || !strings.Contains(err.Error(), "cancel")) {
			t.Errorf("%s with a cancelled context: %v", name, err)
		}
	}
	// The same sheets with an end run within the limits.
	if rr, err := coreEntry(t, `<xsl:template name="t" as="xs:integer"><xsl:param name="n" as="xs:integer" select="0"/><xsl:choose><xsl:when test="$n lt 9"><xsl:call-template name="t"><xsl:with-param name="n" select="$n + 1"/></xsl:call-template></xsl:when><xsl:otherwise><xsl:sequence select="$n"/></xsl:otherwise></xsl:choose></xsl:template><xsl:template match="/"><xsl:call-template name="t"/></xsl:template>`, "<r/>", Entry{Limits: Limits{MaxDepth: 50}}); err != nil || rr.Output != "9" {
		t.Errorf("within the limits: %+v, %v", rr, err)
	}
}

// Documents and collections by URI (F&O 3.1 §14.6).
func TestCoreResources(t *testing.T) {
	dir := t.TempDir()
	specWrite(t, dir, "c/a1.xml", `<a>1</a>`)
	specWrite(t, dir, "c/a2.xml", `<a>2<b xml:id="i">3</b></a>`)
	specWrite(t, dir, "c/b.xml", `<b/>`)
	specWrite(t, dir, "c/a3.xml", `text`)
	specWrite(t, dir, "c/a4.xml/x.xml", `<x/>`)
	specWrite(t, dir, "two.xml", `<a/>text`)
	specWrite(t, dir, "after.xml", "<a>x</a>\n<!-- c -->")
	specWrite(t, dir, "names/a%41#.xml", `<x>1</x>`)
	specWrite(t, dir, "names/b c.xml", `<x>2</x>`)
	specWrite(t, dir, "names/dä.xml", `<x>3</x>`)
	run := func(sel string, e Entry) (string, error) {
		ss, err := CompileAt(specXML(`<xsl:template match="/"><xsl:value-of select="`+sel+`"/></xsl:template>`), filepath.Join(dir, "main.xsl"))
		if err != nil {
			t.Fatal(err)
		}
		rr, err := ss.TransformEntry("<r/>", e, dir)
		if err != nil {
			return "", err
		}
		return rr.Output, nil
	}
	named := Entry{Collections: map[string][]string{"": {"c/a1.xml"}, "urn-c": {"c/a2.xml", "c/a2.xml#i", "c/a2.xml#none"}}}
	for _, c := range []struct {
		sel  string
		e    Entry
		want string
		code string
	}{
		{sel: `collection()`, e: named, want: "1"},
		{sel: `collection('urn-c')/name()`, e: named, want: " b"},
		// A file that is no document is an error, unless on-error= says otherwise.
		{sel: `collection('c?select=a*.xml')`, code: "a3.xml: "},
		{sel: `collection('c?select=a*.xml;on-error=ignore')`, want: "1 23"},
		{sel: `collection('c?select=a[12].xml')`, want: "1 23"},
		{sel: `collection('c?select=(a1|b).xml')/name(*)`, want: "a b"},
		{sel: `collection('c?select=*.xml;recurse=yes;on-error=warning')/name(*)`, want: "a a x b"},
		{sel: `collection('c?on-error=ignore')/name(*)`, want: "a a b"},
		{sel: `collection('c?select=%5Ba')`, code: "FODC0002"},
		{sel: `collection('c?match=a')`, code: "not supported"},
		{sel: `uri-collection('c?select=a*.xml') ! tokenize(., '/')[last()]`, want: "a1.xml a2.xml a3.xml"},
		{sel: `uri-collection('c?select=a1.xml') = document-uri(doc('c/a1.xml'))`, want: "true"},
		{sel: `uri-collection('names') ! string(doc(.))`, want: "1 2 3"},
		{sel: `collection('names')`, want: "1 2 3"},
		{sel: `uri-collection() ! tokenize(., '/')[last()]`, e: named, want: "a1.xml"},
		{sel: `collection('http://localhost/x')`, code: "only a directory"},
		{sel: `doc('none.xml')`, code: "no such file"},
		{sel: `doc('../none.xml')`, code: "FODC0002"},
		{sel: `doc('two.xml')`, code: "character data outside the root element"},
		{sel: `document('none.xml')`, code: "no such file"},
		{sel: `unparsed-text('none.txt')`, code: "no such file"},
		{sel: `json-doc('none.txt')`, code: "no such file"},
		{sel: `collection('c?on-error=fail;select=b.xml')/name(*)`, want: "b"},
		{sel: `collection('c?on-error=fail')`, code: "FODC0002"},
		{sel: `collection('none?select=*.xml')`, code: "FODC0002"},
		{sel: `collection('c')`, code: "FODC0002"},
		{sel: `collection()`, code: "FODC0002"},
		{sel: `doc-available('two.xml'), doc-available('after.xml'), doc-available('none.xml')`, want: "false true false"},
		{sel: `doc('after.xml') is doc('./after.xml#x')`, want: "true"},
		{sel: `stream-available('after.xml'), stream-available('none.xml')`, want: "true false"},
	} {
		got, err := run(c.sel, c.e)
		if c.code != "" && (err == nil || !strings.Contains(err.Error(), c.code)) || c.code == "" && (err != nil || got != c.want) {
			t.Errorf("%s: want %q %s, got %q, %v", c.sel, c.want, c.code, got, err)
		}
	}
	// A streamed document that is not there.
	coreRunIn(t, dir, `<xsl:source-document streamable="yes" href="none.xml"><xsl:value-of select="name(*)"/></xsl:source-document>`, "", "FODC0002")
	coreRunIn(t, dir, `<xsl:source-document streamable="yes" href="after.xml"><xsl:value-of select="count(*)"/></xsl:source-document>`, "1", "")
	// XTDE1500: a document read cannot be written.
	coreRunIn(t, dir, `<xsl:variable name="d" select="doc('after.xml')"/><xsl:value-of select="$d"/><xsl:result-document href="after.xml"><x/></xsl:result-document>`, "", "XTDE1500")
}

func coreRunIn(t *testing.T, dir, body, want, code string) {
	t.Helper()
	specCheck(t, dir, specCase{name: body, sheet: specXML(`<xsl:template match="/">` + body + `</xsl:template>`), src: "<r/>", want: want, code: code})
}

// A source document that names its stylesheet (§3.13, xml-stylesheet).
func TestCoreEmbeddedStylesheet(t *testing.T) {
	const style = `<xsl:stylesheet xml:id="s" version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:template match="/">ok</xsl:template></xsl:stylesheet>`
	for _, c := range []struct{ name, src, code string }{
		{"plain", `<?xml-stylesheet type="text/xsl" href="#s"?><d>` + style + `</d>`, ""},
		{"other instructions before it", `<?x y?><!-- c --><?xml-stylesheet type="text/css" href="#t"?><?xml-stylesheet type='application/xslt+xml' alternate="no" href='#s'?><d>` + style + `</d>`, ""},
		{"an alternate one is passed over", `<?xml-stylesheet type="text/xsl" alternate="yes" href="#t"?><?xml-stylesheet type="text/xsl" href="#s"?><d>` + style + `</d>`, ""},
		{"no value", `<?xml-stylesheet type="text/xsl" href=?><d>` + style + `</d>`, "XTSE"},
		{"no quotation mark at the end", `<?xml-stylesheet type="text/xsl" href="#s?><d>` + style + `</d>`, "XTSE"},
		{"no instruction", `<d>` + style + `</d>`, "no xml-stylesheet"},
		{"not well-formed", `<d`, "XTSE"},
		{"no such element", `<?xml-stylesheet type="text/xsl" href="#t"?><d>` + style + `</d>`, "XTSE"},
	} {
		text, err := EmbeddedStylesheet(c.src, "", (*fsaccess.Guard)(nil))
		if c.code != "" {
			if err == nil || !strings.Contains(err.Error(), c.code) {
				t.Errorf("%s: want an error, got %q, %v", c.name, text, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got, err := specRunIn("", text, "<r/>"); err != nil || got.Output != "ok" && !strings.HasSuffix(got.Output, "ok") {
			t.Errorf("%s: %+v, %v", c.name, got, err)
		}
	}
}

// Values that cannot be written where they are asked for, and the places of
// attributes among other items.
func TestCoreItemsInContent(t *testing.T) {
	const m = `<xsl:for-each select="map{'a':1}, 2">`
	coreRun(t, []coreCase{
		{body: m + `<xsl:value-of select="."/></xsl:for-each>`, code: "FOTY0013"},
		{body: `<e>` + m + `<xsl:sequence select="."/></xsl:for-each></e>`, code: "XTDE0450"},
		{body: `<xsl:value-of select="map{'a':1}, 2"/>`, code: "FOTY0013"},
		{body: `<xsl:value-of select="abs#1"/>`, code: "FOTY0013"},
		{body: `<e>a<xsl:try><xsl:attribute name="x">1</xsl:attribute><xsl:catch/></xsl:try></e>`, code: "XTDE0410"},
		{body: `<e><xsl:where-populated>a<xsl:attribute name="x">1</xsl:attribute></xsl:where-populated></e>`, code: "XTDE0410"},
		{body: `<e>a<xsl:try><xsl:namespace name="p">urn:p</xsl:namespace><xsl:catch/></xsl:try></e>`, code: "XTDE0410"},
		{body: `<e><xsl:try><xsl:sequence select="1, 2"/><xsl:document/><xsl:sequence select="3"/><xsl:catch/></xsl:try></e>`, want: "<e>1 23</e>"},
		{body: `<xsl:variable name="v"><xsl:value-of select="''"/></xsl:variable><xsl:value-of select="count($v/node())"/>`, want: "0"},
		{body: `<xsl:variable name="a" as="attribute()*"><xsl:attribute name="x">1</xsl:attribute><xsl:attribute name="x">2</xsl:attribute></xsl:variable><xsl:value-of select="$a"/>,<e><xsl:copy-of select="$a"/></e>`, want: `1 2,<e x="2"/>`},
		{body: `<xsl:variable name="v"><e><xsl:for-each select="1 to 3"><xsl:sequence select="."/></xsl:for-each></e></xsl:variable><xsl:copy-of select="$v"/>`, want: "<e>1 2 3</e>"},
		{body: `<xsl:variable name="r" select="'('"/><xsl:analyze-string select="'a'" regex="{$r}"><xsl:matching-substring/></xsl:analyze-string>`, code: "XTDE1140"},
		{body: `<xsl:for-each select="1, 2"><xsl:sort/><xsl:sort select="(3, 4)"/>a</xsl:for-each>`, code: "XTTE1020"},
		{body: `<xsl:for-each select="3, 1, 2"><xsl:sort><xsl:sequence select="."/></xsl:sort><xsl:value-of select="."/></xsl:for-each>`, want: "123"},
		{body: `<xsl:for-each select="1, 2"><xsl:sort><xsl:sequence select="error()"/></xsl:sort>a</xsl:for-each>`, code: "FOER0000"},
		{body: `<xsl:for-each select="1, 2"><xsl:sort><xsl:value-of select="error()"/></xsl:sort>a</xsl:for-each>`, code: "FOER0000"},
	})
}

// snapshot() keeps the ancestors, copy-of() does not (§18.4).
func TestCoreSnapshot(t *testing.T) {
	const src = `<r xmlns:p="urn:p" xmlns:q="urn:q" a="1"><p:x b="2">t</p:x></r>`
	coreRun(t, []coreCase{
		{body: `<xsl:variable name="s" select="snapshot(//@b)"/><xsl:value-of select="$s, name($s/..), $s/../../@a, count($s/../node()), root($s) instance of document-node()"/>`, src: src, want: "2 p:x 1 0 true"},
		{body: `<xsl:variable name="s" select="snapshot(//*:x/namespace::p)"/><xsl:value-of select="$s, name($s), name($s/..), name($s/../..)"/>`, src: src, want: "urn:p p p:x r"},
		{body: `<xsl:variable name="s" select="//text()/copy-of()"/><xsl:value-of select="$s, exists($s/..)"/>`, src: src, want: "t false"},
		{body: `<xsl:variable name="t"><a xmlns:p="urn:1"><b xmlns:p="urn:2"/></a></xsl:variable><xsl:value-of select="snapshot($t/a/b)/namespace::p"/>`, want: "urn:2"},
		{body: `<xsl:value-of select="count(snapshot(('a', map{}))), snapshot('a')"/>`, want: "2 a"},
	})
}

// Keys with a collation, and key() with a third argument over a long list.
func TestCoreKeyLookup(t *testing.T) {
	const ci = `collation="http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive"`
	coreRun(t, []coreCase{
		{body: `<xsl:key name="k" match="i" use="@a" ` + ci + `/><xsl:template match="/"><xsl:value-of select="count(key('k', r/i[1]/@a)), count(key('k', r/i/@a)), count(key('k', 'B'))"/></xsl:template>`, src: `<r><i a="x"/><i a="X"/><i a="b"/></r>`, want: "2 3 1"},
		{body: `<xsl:key name="k" match="i" use="1"/><xsl:template match="/"><xsl:variable name="t"><r><xsl:for-each select="1 to 100"><s><i/></s></xsl:for-each></r></xsl:variable>
			<xsl:value-of select="count(key('k', 1, $t)), count(key('k', 1, $t/r/s[5])), count(key('k', 1, $t/r/s[5]/i)), count(key('k', 1, $t/r))"/></xsl:template>`, want: "100 1 1 100"},
		{body: `<xsl:key name="k" match="i" use="1"/><xsl:template match="/"><xsl:variable name="t" as="element()"><r><i/></r></xsl:variable><xsl:value-of select="count(key('k', 1, $t))"/></xsl:template>`, code: "XTDE1270"},
		{body: `<xsl:key name="k" match="i" use="1"/><xsl:function name="f:k"><xsl:sequence select="key('k', 1)"/></xsl:function><xsl:template match="/"><xsl:value-of select="f:k()"/></xsl:template>`, code: "XTDE1270"},
	})
}

// The nodes of a streamed document cannot be the saved focus of a function
// item (§18.2.4, XTDE3350).
func TestCoreStreamedFocus(t *testing.T) {
	const sheet = `<xsl:accumulator name="n" initial-value="0"><xsl:accumulator-rule match="r" select="$value + 1"/></xsl:accumulator><xsl:mode use-accumulators="n"/>
		<xsl:template match="/"><xsl:apply-templates select="r"/></xsl:template>`
	for _, c := range []struct {
		body, want, code string
		streamed         bool
	}{
		{`<xsl:value-of select="accumulator-before('n')"/>`, "1", "", true},
		{`<xsl:variable name="f" select="accumulator-before#1"/><xsl:value-of select="$f('n')"/>`, "", "XTDE3350", true},
		{`<xsl:variable name="f" select="accumulator-before#1"/><xsl:value-of select="$f('n')"/>`, "1", "", false},
		{`<xsl:variable name="f" select="name#0"/><xsl:value-of select="$f()"/>`, "r", "", false},
	} {
		rr, err := coreEntry(t, sheet+`<xsl:template match="r">`+c.body+`</xsl:template>`, "<r/>", Entry{SourceStreamed: c.streamed})
		if c.code != "" && (err == nil || !strings.Contains(err.Error(), c.code)) || c.code == "" && (err != nil || rr.Output != c.want) {
			t.Errorf("%s (streamed %v): %+v, %v", c.body, c.streamed, rr, err)
		}
	}
}

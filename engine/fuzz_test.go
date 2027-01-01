package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The fuzz targets look for one thing: an input that makes the engine panic. The
// facade turns a panic into a diagnostic with the code INTERNAL, so that is what
// fails. FUZZ_SEEDS names a directory whose files (*.xp, *.xsl, *.xsd) are added
// to the seeds; without it, and without -fuzz, only those below are run.

func noInternal(t *testing.T, what string, diags []Diagnostic) {
	for _, d := range diags {
		if d.Code == "INTERNAL" {
			t.Fatalf("%s: %s", what, d.Message)
		}
	}
}

func addSeeds(f *testing.F, ext string) {
	dir := os.Getenv("FUZZ_SEEDS")
	if dir == "" {
		return
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"+ext))
	for _, name := range files {
		if b, err := os.ReadFile(name); err == nil {
			f.Add(string(b))
		}
	}
}

var fuzzLimits = Limits{MaxSteps: 20000, MaxDepth: 200, MaxOutputBytes: 1 << 20}

const fuzzSource = `<r xmlns:p="urn:p" a="1" b="x y"><i k="1">10</i><i k="2" p:z="é">20.5</i><!--c--><?pi d?><p:j>2020-02-29</p:j>tail<i/></r>`

func FuzzXPath(f *testing.F) {
	for _, s := range []string{
		`//i[@k = 2]/@*`, `for $x in 1 to 3 return $x idiv 0`, `map{'a': [1, 2]}?a?1`, `/r/i[last()]/preceding-sibling::node()[2]`,
		`fold-left((1, 2, 3), 0, function($a, $b) { $a + $b })`, `format-number(1234.5, '#,##0.00')`, `replace('abcd', '(b)(c)', '$2$1')`,
		`some $x in //i satisfies number($x) > 10`, `xs:date('2020-02-29') + xs:yearMonthDuration('P1Y')`, `format-date(current-date(), '[Y]-[M01]')`,
		`serialize(/r, map{'method': 'html', 'indent': true()})`, `parse-json('{"a": [1, null]}')`, `array:sort([3, 1, 2])`, `tokenize('a b', '\s')`,
	} {
		f.Add(s)
	}
	addSeeds(f, ".xp")
	f.Fuzz(func(t *testing.T, expr string) {
		if len(expr) > 2000 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second) // (there is no limit of steps here)
		defer cancel()
		res := EvalXPathContext(ctx, XPathRequest{Expression: expr, Source: fuzzSource, Namespaces: map[string]string{"p": "urn:p"}})
		noInternal(t, expr, res.Diagnostics)
	})
}

func FuzzPattern(f *testing.F) {
	for _, s := range []string{
		`i[@k = 2]/@*|é`, `/r//i[last()] union p:ü`, `(a|b)/c except d`, `key('k', 'x')/i[1]`, `id('x')//ä`, `$v/i[. instance of element(ñ)]`,
		`.[. > 3]`, `text()[contains(., 'é')]`, `attribute(*, xs:string)`, `document-node(element(r))/r/child::i[position() < 3]`, `Q{urn:p}é[ö or ß]`,
	} {
		f.Add(s)
	}
	addSeeds(f, ".pat")
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", `"`, "&quot;", "\n", "&#10;", "\t", "&#9;", "\r", "&#13;")
	f.Fuzz(func(t *testing.T, pattern string) {
		if len(pattern) > 500 {
			return
		}
		sheet := `<xsl:stylesheet xmlns:xsl="http://www.w3.org/1999/XSL/Transform" version="3.0" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:p="urn:p"><xsl:variable name="v" select="/r"/><xsl:key name="k" match="i" use="@k"/><xsl:mode on-no-match="shallow-copy"/><xsl:template match="` + esc.Replace(pattern) + `">x</xsl:template></xsl:stylesheet>`
		noInternal(t, pattern, Transform(Request{Stylesheet: sheet, Source: fuzzSource, Limits: fuzzLimits}).Diagnostics)
	})
}

func FuzzTransform(f *testing.F) {
	const head = `<xsl:stylesheet xmlns:xsl="http://www.w3.org/1999/XSL/Transform" version="3.0" xmlns:xs="http://www.w3.org/2001/XMLSchema">`
	for _, s := range []string{
		`<xsl:template match="/"><o><xsl:apply-templates select="//i"/></o></xsl:template><xsl:template match="i[@k]"><xsl:number/><xsl:next-match/></xsl:template>`,
		`<xsl:key name="k" match="i" use="@k"/><xsl:template match="/"><xsl:for-each-group select="//i" group-by="@k"><xsl:sort select="current-grouping-key()" order="descending"/><g n="{count(key('k', current-grouping-key()))}"/></xsl:for-each-group></xsl:template>`,
		`<xsl:function name="xs:f" as="xs:integer"><xsl:param name="n"/><xsl:sequence select="if ($n = 0) then 0 else xs:f($n - 1)"/></xsl:function><xsl:template match="/"><xsl:try><xsl:sequence select="1 div 0"/><xsl:catch/></xsl:try></xsl:template>`,
		`<xsl:mode on-no-match="shallow-copy"/><xsl:output method="xhtml" indent="yes"/><xsl:template match="@*"/>`,
	} {
		f.Add(head + s + `</xsl:stylesheet>`)
	}
	addSeeds(f, ".xsl")
	f.Fuzz(func(t *testing.T, sheet string) {
		if len(sheet) > 20000 {
			return
		}
		res := Transform(Request{Stylesheet: sheet, Source: fuzzSource, Limits: fuzzLimits})
		noInternal(t, sheet, res.Diagnostics)
	})
}

func FuzzValidate(f *testing.F) {
	const head = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">`
	for _, s := range []string{
		`<xs:element name="r"><xs:complexType mixed="true"><xs:sequence><xs:element name="i" type="xs:decimal" minOccurs="0" maxOccurs="unbounded"/><xs:any processContents="lax" minOccurs="0"/></xs:sequence><xs:anyAttribute processContents="skip"/></xs:complexType></xs:element>`,
		`<xs:element name="r" type="t"><xs:unique name="u"><xs:selector xpath="i"/><xs:field xpath="@k"/></xs:unique></xs:element><xs:complexType name="t" mixed="true"><xs:choice maxOccurs="9"><xs:element name="i"/><xs:any/></xs:choice><xs:attribute name="a" type="xs:int"/><xs:attribute name="b"/><xs:assert test="count(i) gt 1"/></xs:complexType>`,
		`<xs:simpleType name="s"><xs:restriction base="xs:string"><xs:pattern value="[a-z-[b]]{2,}"/><xs:enumeration value="ac"/></xs:restriction></xs:simpleType><xs:element name="r" type="s"/>`,
	} {
		f.Add(head + s + `</xs:schema>`)
	}
	addSeeds(f, ".xsd")
	f.Fuzz(func(t *testing.T, schema string) {
		if len(schema) > 20000 {
			return
		}
		for _, v := range []XSDVersion{"1.0", "1.1"} {
			res := Validate(ValidateRequest{Schemas: []string{schema}, Instance: fuzzSource, Version: v})
			noInternal(t, schema, res.Diagnostics)
		}
	})
}

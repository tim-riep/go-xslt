package engine_test

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tim-riep/go-xslt/engine"
)

// aMoment is a context that is cancelled a little later: what runs under it would not end
// by itself, so when that is does not matter.
func aMoment(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	t.Cleanup(cancel)
	return ctx
}

func filledIn(body, expr, times string) string {
	return strings.NewReplacer("SLOW", expr, "TIMES", times).Replace(body)
}

// A cancelled run ends with an error, wherever it is stopped: neither a pattern (whose
// errors mean "no match") nor xsl:try nor a test may take the cancellation for an answer.
func TestCancelledEverywhere(t *testing.T) {
	const (
		quick = `count(for $i in 1 to 4, $j in 1 to 30 return ($i*$j)[. mod 7 = 1])`
		slow  = `count(for $i in 1 to 900000, $j in 1 to 900000 return ($i*$j)[. = 0])`
	)
	for name, sheet := range map[string]string{
		"pattern":      `<xsl:template match="b[SLOW gt 0]">m</xsl:template>`,
		"key match":    `<xsl:key name="k" match="b[SLOW gt 0]" use="1"/><xsl:template match="/"><r n="{count(key('k',1))}"/></xsl:template>`,
		"number":       `<xsl:template match="b"><xsl:number count="b[SLOW gt 0]"/></xsl:template>`,
		"accumulator":  `<xsl:mode use-accumulators="#all"/><xsl:accumulator name="k" initial-value="0"><xsl:accumulator-rule match="b[SLOW gt 0]" select="5"/></xsl:accumulator><xsl:template match="b"><r n="{accumulator-before('k')}"/></xsl:template>`,
		"group":        `<xsl:template match="/"><xsl:for-each-group select="a/*" group-starting-with="c[SLOW gt 0]"><g/></xsl:for-each-group></xsl:template>`,
		"try":          `<xsl:template match="/"><xsl:try><xsl:value-of select="SLOW"/><xsl:catch>c</xsl:catch></xsl:try></xsl:template>`,
		"or":           `<xsl:template match="/"><xsl:value-of select="SLOW = 0 or true()"/></xsl:template>`,
		"global":       `<xsl:variable name="g" select="SLOW"/><xsl:template match="b[$g gt 0]">m</xsl:template>`,
		"assert":       `<xsl:template match="/"><xsl:try><xsl:assert test="SLOW gt 0"/>x<xsl:catch>c</xsl:catch></xsl:try></xsl:template>`,
		"message":      `<xsl:template match="/">x<xsl:message select="SLOW"/></xsl:template>`,
		"evaluate":     `<xsl:template match="/"><xsl:try><xsl:evaluate xpath="'SLOW'"/><xsl:catch>c</xsl:catch></xsl:try></xsl:template>`,
		"instructions": `<xsl:template match="/"><xsl:try><xsl:for-each select="1 to TIMES"><xsl:for-each select="1 to TIMES"><xsl:if test=". = 0">x</xsl:if></xsl:for-each></xsl:for-each><xsl:catch>c</xsl:catch></xsl:try></xsl:template>`,
		"static":       `<xsl:variable name="s" static="yes" select="SLOW"/><xsl:template match="/">x</xsl:template>`,
		"use-when":     `<xsl:template match="/"><x xsl:use-when="SLOW gt 0"/></xsl:template>`,
		"parameter":    `<xsl:param name="p"/><xsl:template match="/">x</xsl:template>`,
		"nested":       `<xsl:template match="/"><xsl:try><xsl:sequence select="transform(map{'stylesheet-text': '&lt;xsl:stylesheet version=&quot;3.0&quot; xmlns:xsl=&quot;http://www.w3.org/1999/XSL/Transform&quot;>&lt;xsl:variable name=&quot;s&quot; static=&quot;yes&quot; select=&quot;SLOW&quot;/>&lt;xsl:template name=&quot;xsl:initial-template&quot;/>&lt;/xsl:stylesheet>', 'initial-template': QName('http://www.w3.org/1999/XSL/Transform','xsl:initial-template')})?output"/><xsl:catch>c</xsl:catch></xsl:try></xsl:template>`,
	} {
		req := engine.Request{Source: `<a><b/><c/></a>`, Stylesheet: `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">` + filledIn(sheet, quick, "3") + `</xsl:stylesheet>`}
		if name == "parameter" {
			req.ParamExprs = map[string]string{"p": quick}
		}
		if res := engine.Transform(req); res.HasErrors() {
			t.Fatalf("%s: %v", name, res.Diagnostics)
		}
		req.Stylesheet = strings.Replace(req.Stylesheet, filledIn(sheet, quick, "3"), filledIn(sheet, slow, "900000"), 1)
		req.Limits.MaxSteps = 1 << 60
		if name == "parameter" {
			req.ParamExprs["p"] = slow
		}
		for way, run := range map[string]func(context.Context) engine.Result{
			"Transform":   func(c context.Context) engine.Result { return engine.TransformContext(c, req) },
			"TransformTo": func(c context.Context) engine.Result { return engine.TransformToContext(c, &bytes.Buffer{}, req) },
			"reader": func(c context.Context) engine.Result {
				return engine.TransformFromReaderContext(c, strings.NewReader(req.Source), req)
			},
		} {
			res := run(aMoment(t))
			if !res.HasErrors() || !strings.Contains(res.Diagnostics[0].Message, "deadline exceeded") {
				t.Errorf("%s, %s: %q %v", name, way, res.Output, res.Diagnostics)
			}
		}
	}
	if _, d := engine.CompileContext(aMoment(t), engine.Request{Stylesheet: `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:variable name="s" static="yes" select="` + slow + `"/></xsl:stylesheet>`}); len(d) == 0 {
		t.Error("a cancelled compile gives a stylesheet")
	}
	for name, body := range map[string]string{
		"assert":      `<xs:complexType><xs:assert test="SLOW gt 0"/></xs:complexType>`,
		"alternative": `<xs:alternative test="SLOW gt 0" type="xs:string"/>`,
	} {
		req := engine.ValidateRequest{Version: engine.XSD11, Instance: `<e/>`, Schemas: []string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="e">` + strings.ReplaceAll(body, "SLOW", quick) + `</xs:element></xs:schema>`}}
		if res := engine.Validate(req); !res.Valid {
			t.Fatalf("%s: %v", name, res.Diagnostics)
		}
		req.Schemas[0] = strings.Replace(req.Schemas[0], quick, slow, 1)
		res := engine.ValidateContext(aMoment(t), req)
		if res.Valid || !strings.Contains(res.Diagnostics[0].Message, "deadline exceeded") {
			t.Errorf("xs:%s: %v", name, res)
		}
	}
}

// A function item in a static variable of a stylesheet that fn:transform compiled is kept
// with it between the runs: the end of the run that compiled it does not concern it.
func TestStaticFunctionOutlivesItsRun(t *testing.T) {
	sheet, d := engine.Compile(engine.Request{Stylesheet: `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:template match="/"><xsl:value-of select="transform(map{'delivery-format':'raw','stylesheet-text': '&lt;xsl:stylesheet version=&quot;3.0&quot; xmlns:xsl=&quot;http://www.w3.org/1999/XSL/Transform&quot;>&lt;xsl:variable name=&quot;f&quot; static=&quot;yes&quot; select=&quot;function($n) { count((1 to $n)[. mod 7 = 1]) }&quot;/>&lt;xsl:template name=&quot;xsl:initial-template&quot;>&lt;xsl:sequence select=&quot;$f(5000)&quot;/>&lt;/xsl:template>&lt;/xsl:stylesheet>', 'initial-template': QName('http://www.w3.org/1999/XSL/Transform','xsl:initial-template')})?output"/></xsl:template></xsl:stylesheet>`})
	if sheet == nil {
		t.Fatal(d)
	}
	for range 3 {
		ctx, cancel := context.WithCancel(context.Background())
		res := sheet.TransformContext(ctx, engine.TransformRequest{Source: "<a/>"})
		cancel()
		if res.HasErrors() || !strings.HasSuffix(res.Output, "715") {
			t.Fatalf("%q %v", res.Output, res.Diagnostics)
		}
	}
}

// What a stylesheet said before it failed is not lost.
func TestMessagesOfAFailedRun(t *testing.T) {
	const sheet = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:template match="/"><xsl:message>one</xsl:message>END</xsl:template></xsl:stylesheet>`
	for _, end := range []string{`<xsl:message terminate="yes">two</xsl:message>`, `<xsl:value-of select="error()"/>`} {
		req := engine.Request{Source: "<a/>", Stylesheet: strings.Replace(sheet, "END", end, 1)}
		s, _ := engine.Compile(req)
		for i, res := range []engine.Result{engine.Transform(req), engine.TransformTo(&bytes.Buffer{}, req), s.Transform(engine.TransformRequest{Source: "<a/>"}), s.TransformTo(&bytes.Buffer{}, engine.TransformRequest{Source: "<a/>"})} {
			if !res.HasErrors() || len(res.Messages) == 0 || res.Messages[0] != "one" {
				t.Errorf("way %d: messages %q, %v", i, res.Messages, res.Diagnostics)
			}
		}
	}
}

// Without a document there is no context item (XPath 3.1 §2.1.2).
func TestXPathWithoutSource(t *testing.T) {
	for _, e := range []string{".", "/", "/a", "position()", "string()"} {
		if res := engine.EvalXPath(engine.XPathRequest{Expression: e}); len(res.Diagnostics) == 0 || res.Diagnostics[0].Code != "XPDY0002" {
			t.Errorf("%s: %v %v", e, res.Items, res.Diagnostics)
		}
	}
	file, err := filepath.Abs("/data/a.xml") // (with a drive on Windows)
	if err != nil {
		t.Fatal(err)
	}
	for uri, want := range map[string]string{"": "", file: "file:///" + strings.TrimPrefix(filepath.ToSlash(file), "/")} {
		res := engine.EvalXPath(engine.XPathRequest{Expression: "string(document-uri(/))", Source: "<a/>", SourceURI: uri, BaseDir: t.TempDir()})
		if res.Value != want {
			t.Errorf("document-uri with SourceURI %q: %q", uri, res.Value)
		}
	}
}

func TestUnknownXSDVersion(t *testing.T) {
	res := engine.Validate(engine.ValidateRequest{Version: "1.2", Instance: "<e/>", Schemas: []string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="e"/></xs:schema>`}})
	if res.Valid || !strings.Contains(res.Diagnostics[0].Message, `"1.2"`) {
		t.Error(res)
	}
}

package xslt

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xpath"
)

// coreEntry runs sheet (a body, see coreRun) from the entry point e.
func coreEntry(t *testing.T, sheet, src string, e Entry) (*RunResult, error) {
	t.Helper()
	if !strings.HasPrefix(sheet, "<xsl:package") && !strings.HasPrefix(sheet, "<xsl:stylesheet") {
		sheet = specXML(sheet)
	}
	ss, err := Compile(sheet)
	if err != nil {
		return nil, err
	}
	return ss.TransformEntry(src, e, "")
}

// The ways a host starts a transformation (XSLT 3.0 §2.3) and what each
// refuses.
func TestCoreEntryPoints(t *testing.T) {
	const src = `<r><a>1</a><a>2</a></r>`
	const params = `<xsl:template name="t"><xsl:param name="p"/><xsl:param name="f:q" tunnel="yes" select="'none'"/><o><xsl:value-of select="$p, $f:q"/></o></xsl:template>`
	const modes = `<xsl:mode name="m" visibility="public"/><xsl:template match="a" mode="m"><m><xsl:value-of select="."/></m></xsl:template><xsl:template match="." mode="m"><i><xsl:value-of select=". instance of xs:integer, ."/></i></xsl:template>`
	const fn = `<xsl:function name="f:x" visibility="public"><xsl:param name="n"/><xsl:sequence select="$n"/></xsl:function><xsl:function name="f:e" visibility="final"><xsl:sequence select="1 idiv 0"/></xsl:function>`
	pkg := func(body string) string {
		return `<xsl:package name="urn:p" version="3.0" ` + specNS + `><xsl:output omit-xml-declaration="yes"/>` + body + `</xsl:package>`
	}
	for _, c := range []struct {
		name, sheet, src string
		e                Entry
		want, code       string
	}{
		// §2.3.4: parameters of the initial named template.
		{"template parameters", params, src, Entry{Template: "t", TemplateParams: []EntryParam{{Name: "p", Select: "1 + 1"}, {Name: "{urn:f}q", Select: "'t'", Tunnel: true}}}, `<o>2 t</o>`, ""},
		{"a Clark name without its end is a lexical name", params, src, Entry{Template: "t", TemplateParams: []EntryParam{{Name: "{urn:f", Select: "1"}}}, `<o> none</o>`, ""},
		{"parameter syntax error", params, src, Entry{Template: "t", TemplateParams: []EntryParam{{Name: "p", Select: "1 +"}}}, "", "XPST0003"},
		{"parameter dynamic error", params, src, Entry{Template: "t", TemplateParams: []EntryParam{{Name: "p", Select: "1 idiv 0"}}}, "", "FOAR0001"},
		{"tunnel parameter dynamic error", params, src, Entry{Template: "t", TemplateParams: []EntryParam{{Name: "p", Select: "1 idiv 0", Tunnel: true}}}, "", "FOAR0001"},
		{"no such template", params, src, Entry{Template: "u"}, "", "XTDE0040"},
		{"template with an error", `<xsl:template name="t"><xsl:sequence select="1 idiv 0"/></xsl:template>`, src, Entry{Template: "t"}, "", "FOAR0001"},
		// §2.3.5: the initial function.
		{"function, nodes", fn, src, Entry{Function: "{urn:f}x", FuncArgs: []string{"//a"}}, `<a>1</a><a>2</a>`, ""},
		{"function, atomic", fn, src, Entry{Function: "Q{urn:f}x", FuncArgs: []string{"3"}}, `3`, ""},
		{"function by lexical name", fn, src, Entry{Function: "f:x", FuncArgs: []string{"3"}}, `3`, ""},
		{"function, wrong arity", fn, src, Entry{Function: "{urn:f}x"}, "", "XTDE0041"},
		{"unprefixed function name is in no namespace", fn, src, Entry{Function: "x", FuncArgs: []string{"3"}}, "", "XTDE0041"},
		{"function argument syntax", fn, src, Entry{Function: "{urn:f}x", FuncArgs: []string{"3 +"}}, "", "XPST0003"},
		{"function argument error", fn, src, Entry{Function: "{urn:f}x", FuncArgs: []string{"1 idiv 0"}}, "", "FOAR0001"},
		{"function error", fn, src, Entry{Function: "{urn:f}e"}, "", "FOAR0001"},
		// §2.3.3: the initial match selection and mode.
		{"match selection", modes, src, Entry{Mode: "m", MatchSelection: "//a, 7"}, `<m>1</m><m>2</m><i>true 7</i>`, ""},
		{"match selection syntax", modes, src, Entry{Mode: "m", MatchSelection: "//a,"}, "", "XPST0003"},
		{"match selection error", modes, src, Entry{Mode: "m", MatchSelection: "1 idiv 0"}, "", "FOAR0001"},
		{"initial items", modes, src, Entry{Mode: "m", InitialItems: []xpath.Item{xpath.NewInteger(7)}}, `<i>true 7</i>`, ""},
		{"context item", modes, src, Entry{Mode: "m", ContextItem: "//a[2]"}, `<m>2</m>`, ""},
		{"context item syntax", modes, src, Entry{Mode: "m", ContextItem: "//a["}, "", "XPST0003"},
		{"context item error", modes, src, Entry{Mode: "m", ContextItem: "1 idiv 0"}, "", "FOAR0001"},
		{"context item that selects nothing", modes, src, Entry{Mode: "m", ContextItem: "//b"}, "", "XTDE0044"},
		{"unknown mode", modes, src, Entry{Mode: "n"}, "", "XTDE0045"},
		{"private mode", `<xsl:mode name="m" visibility="private"/><xsl:template match="/" mode="m"/>`, src, Entry{Mode: "m"}, "", "XTDE0045"},
		{"the unnamed mode by its name", `<xsl:template match="/"><u/></xsl:template>`, src, Entry{Mode: "#unnamed"}, `<u/>`, ""},
		{"mode without visibility in a package", pkg(`<xsl:mode name="m"/><xsl:template match="/" mode="m"/>`), src, Entry{Mode: "m"}, "", "XTDE0045"},
		{"parameters of the initial rule", `<xsl:template match="/"><xsl:param name="p"/><o><xsl:value-of select="$p"/></o></xsl:template>`, src, Entry{TemplateParams: []EntryParam{{Name: "p", Select: "5"}}}, `<o>5</o>`, ""},
		{"parameter of the initial rule, syntax", `<xsl:template match="/"/>`, src, Entry{TemplateParams: []EntryParam{{Name: "p", Select: "5 5"}}}, "", "XPST0003"},
		// xsl:initial-template without a source.
		{"initial-template", `<xsl:template name="xsl:initial-template"><i/></xsl:template>`, "", Entry{}, `<i/>`, ""},
		{"initial-template with an error", `<xsl:template name="xsl:initial-template"><xsl:sequence select="1 idiv 0"/></xsl:template>`, "", Entry{}, "", "FOAR0001"},
		{"private initial-template", pkg(`<xsl:template name="xsl:initial-template"><i/></xsl:template>`), "", Entry{}, "", "XTDE0040"},
		{"no source and no initial-template", `<xsl:template match="/"/>`, "", Entry{}, "", "XTDE0044"},
		// Global context item (§9.5, §3.5.2).
		{"global context item, atomic", `<xsl:variable name="g" select=". + 1"/><xsl:template match="/"><xsl:value-of select="$g"/></xsl:template>`, src, Entry{GlobalContextItem: xpath.NewInteger(4)}, `5`, ""},
		{"global variable with an error", `<xsl:param name="g" required="yes"/><xsl:template match="/"/>`, src, Entry{}, "", "XTDE0050"},
		{"absent global context item", `<xsl:global-context-item use="absent"/><xsl:variable name="g" select="1"/><xsl:template match="/"><xsl:value-of select="$g"/></xsl:template>`, src, Entry{}, "1", ""},
		{"absent global context item read", `<xsl:global-context-item use="absent"/><xsl:variable name="g" select="."/><xsl:template match="/"><xsl:value-of select="$g"/></xsl:template>`, src, Entry{}, "", "XPDY0002"},
		{"required global context item", `<xsl:global-context-item use="required"/><xsl:template name="xsl:initial-template"/>`, "", Entry{}, "", "XTDE3086"},
		// A source that is not well-formed.
		{"source not well-formed", `<xsl:template match="/"/>`, `<a>`, Entry{}, "", "source:"},
		// XTDE1490: more principal output after an xsl:result-document wrote it.
		{"two principal results", `<xsl:template match="/"><xsl:result-document><a/></xsl:result-document><b/></xsl:template>`, src, Entry{}, "", "XTDE1490"},
		// §2.3: the item-separator applies to the items of the raw result.
		{"item-separator", `<xsl:output item-separator="|"/><xsl:template match="/"><xsl:sequence select="1, 2, 'x'"/></xsl:template>`, src, Entry{}, `1|2|x`, ""},
	} {
		rr, err := coreEntry(t, c.sheet, c.src, c.e)
		switch {
		case c.code != "":
			if err == nil {
				t.Errorf("%s: want error %s, got %q", c.name, c.code, rr.Output)
			} else if !strings.Contains(err.Error(), c.code) {
				t.Errorf("%s: want error %s, got %v", c.name, c.code, err)
			}
		case err != nil:
			t.Errorf("%s: %v", c.name, err)
		case rr.Output != c.want:
			t.Errorf("%s: got %q, want %q", c.name, rr.Output, c.want)
		}
	}
}

// coreFailWriter takes n bytes and then fails.
type coreFailWriter struct{ n int }

var errCoreWrite = errors.New("core: disk full")

func (w *coreFailWriter) Write(p []byte) (int, error) {
	if w.n -= len(p); w.n < 0 {
		return 0, errCoreWrite
	}
	return len(p), nil
}

// TransformEntryTo and TransformFullTo write what TransformEntry returns, in
// the output encoding if asked, and report an error of the writer.
func TestCoreEntryToWriter(t *testing.T) {
	bodies := map[string]string{
		"xml":      `<xsl:output method="xml" encoding="ISO-8859-1"/><xsl:template match="/"><a>&#xe9;</a></xsl:template>`,
		"text":     `<xsl:output method="text" encoding="ISO-8859-1"/><xsl:template match="/">&#xe9;</xsl:template>`,
		"json":     `<xsl:output method="json" encoding="ISO-8859-1"/><xsl:template match="/"><xsl:sequence select="map{'k': '&#xe9;'}"/></xsl:template>`,
		"adaptive": `<xsl:output method="adaptive" encoding="ISO-8859-1"/><xsl:template match="/"><xsl:sequence select="'&#xe9;', 1"/></xsl:template>`,
	}
	wants := map[string]string{
		"xml": `<?xml version="1.0" encoding="ISO-8859-1"?><a>é</a>`, "text": "é", "json": `{"k":"é"}`, "adaptive": "\"é\"\n1",
	}
	for name, body := range bodies {
		ss, err := Compile(`<xsl:stylesheet version="3.0" ` + specNS + `>` + body + `</xsl:stylesheet>`)
		if err != nil {
			t.Fatal(name, err)
		}
		rr, err := ss.TransformEntry("<r/>", Entry{}, "")
		if err != nil || rr.Output != wants[name] {
			t.Fatalf("%s: got %q, %v, want %q", name, rr.Output, err, wants[name])
		}
		for _, chunked := range []bool{false, true} {
			var b bytes.Buffer
			if _, err := ss.TransformEntryTo(&b, "<r/>", Entry{}, "", chunked); err != nil || b.String() != wants[name] {
				t.Errorf("%s, chunked %v: got %q, %v", name, chunked, b.String(), err)
			}
			b.Reset()
			latin := strings.ReplaceAll(wants[name], "é", "\xe9")
			if _, err := ss.TransformEntryTo(&b, "<r/>", Entry{EncodeOutput: true}, "", chunked); err != nil || b.String() != latin {
				t.Errorf("%s, chunked %v, encoded: got %q, %v", name, chunked, b.String(), err)
			}
			for _, enc := range []bool{false, true} {
				if _, err := ss.TransformEntryTo(&coreFailWriter{}, "<r/>", Entry{EncodeOutput: enc}, "", chunked); !errors.Is(err, errCoreWrite) {
					t.Errorf("%s, chunked %v, encoded %v: a failing writer gave %v", name, chunked, enc, err)
				}
			}
		}
	}
	// Errors before anything is written.
	ss, err := Compile(specXML(`<xsl:template match="/"><a>&#x1;</a></xsl:template>`))
	if err == nil {
		t.Fatal("U+0001 is no XML character", ss)
	}
	ss, err = Compile(specXML(`<xsl:template match="/"><a><xsl:value-of select="1 idiv 0"/></a></xsl:template>`))
	if err != nil {
		t.Fatal(err)
	}
	for _, chunked := range []bool{false, true} {
		var b bytes.Buffer
		if _, err := ss.TransformFullTo(&b, "<r/>", nil, "", chunked); err == nil || !strings.Contains(err.Error(), "FOAR0001") {
			t.Errorf("chunked %v: got %v", chunked, err)
		}
		if _, err := ss.TransformFullTo(&b, "<r>", nil, "", chunked); err == nil || !strings.Contains(err.Error(), "source:") {
			t.Errorf("chunked %v: got %v", chunked, err)
		}
	}
}

// Serialization 3.1 §5.1.6 / §8: a character the encoding lacks where no
// reference can stand is SERE0008, and the character maps and the HTML rules
// reach the result.
func TestCoreFinishRules(t *testing.T) {
	coreRun(t, []coreCase{
		{name: "json, unencodable in a name", body: `<xsl:stylesheet version="3.0" ` + specNS + `><xsl:output method="xml" encoding="US-ASCII"/><xsl:template match="/"><xsl:element name="&#xe9;"/></xsl:template></xsl:stylesheet>`, code: "SERE0008"},
		{name: "text, unencodable", body: `<xsl:stylesheet version="3.0" ` + specNS + `><xsl:output method="text" encoding="US-ASCII"/><xsl:template match="/">&#xe9;</xsl:template></xsl:stylesheet>`, code: "SERE0008"},
		// SERE0014: a C1 control character in HTML below version 5.
		{name: "html, control character in an attribute", body: `<xsl:stylesheet version="3.0" ` + specNS + `><xsl:output method="html" version="4.01"/><xsl:template match="/"><p a="&#x81;"/></xsl:template></xsl:stylesheet>`, code: "SERE0014"},
		{name: "html, control character in text", body: `<xsl:stylesheet version="3.0" ` + specNS + `><xsl:output method="html" version="4.01"/><xsl:template match="/"><p>&#x81;</p></xsl:template></xsl:stylesheet>`, code: "SERE0014"},
		// A map used twice, once by way of another one.
		{name: "character maps", body: `<xsl:stylesheet version="3.0" ` + specNS + `><xsl:output omit-xml-declaration="yes" use-character-maps="a b"/><xsl:character-map name="a" use-character-maps="b"><!--c--><xsl:output-character character="x" string="[x]"/></xsl:character-map><xsl:character-map name="b"><xsl:output-character character="y" string="[y]"/></xsl:character-map><xsl:template match="/"><p>xyz</p></xsl:template></xsl:stylesheet>`, want: `<p>[x][y]z</p>`},
		{name: "character maps with json", body: `<xsl:stylesheet version="3.0" ` + specNS + `><xsl:output method="json" use-character-maps="a"/><xsl:character-map name="a"><xsl:output-character character="x" string="[x]"/></xsl:character-map><xsl:template match="/"><xsl:sequence select="'axb'"/></xsl:template></xsl:stylesheet>`, want: `"a[x]b"`},
		// Two items cannot be one JSON value.
		{name: "json of two items", body: `<xsl:stylesheet version="3.0" ` + specNS + `><xsl:output method="json"/><xsl:template match="/"><xsl:sequence select="1, 2"/></xsl:template></xsl:stylesheet>`, code: "SERE0023"},
	})
}

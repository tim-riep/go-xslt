package engine_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

// textServer serves the given texts by their paths; HERE in one stands for the address
// of the server.
func textServer(t *testing.T, texts map[string]string) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		text, ok := texts[r.URL.RequestURI()]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.Write([]byte(strings.ReplaceAll(text, "HERE", srv.URL)))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func sheet(body string) string {
	return `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" exclude-result-prefixes="xs">` + body + `</xsl:stylesheet>`
}

// With AllowNetwork the modules of a stylesheet and the documents of a schema are read
// from the network, too, and what they refer to is looked for where they came from.
func TestNetworkModules(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret.xsl")
	if err := os.WriteFile(secret, []byte(sheet(`<xsl:template match="/">secret</xsl:template>`)), 0o600); err != nil {
		t.Fatal(err)
	}
	const schema = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="t" xmlns="t">`
	srv := textServer(t, map[string]string{
		"/a/main.xsl": sheet(`<xsl:include href="sub/b.xsl"/><xsl:import href="../root.xsl"/>
			<xsl:template name="main"><r base="{static-base-uri()}"><xsl:call-template name="b"/><xsl:call-template name="root"/><xsl:value-of select="doc('data.xml')"/></r></xsl:template>`),
		"/a/sub/b.xsl":      sheet(`<xsl:include href="/c.xsl?v=1/2"/><xsl:template name="b"><b base="{static-base-uri()}"><xsl:call-template name="c"/></b></xsl:template>`),
		"/c.xsl?v=1/2":      sheet(`<xsl:template name="c">c</xsl:template>`),
		"/root.xsl":         sheet(`<xsl:template name="root">root</xsl:template>`),
		"/a/data.xml":       `<d>data</d>`,
		"/based.xsl":        sheet(`<xsl:include xml:base="HERE/a/" href="sub/b.xsl"/>`),
		"/cycle.xsl":        sheet(`<xsl:import href="./cycle.xsl"/>`),
		"/bad.xsl":          sheet("\n<xsl:template match='/'><xsl:nonsense/></xsl:template>"),
		"/local.xsl":        sheet(`<xsl:include href="file://` + filepath.ToSlash(secret) + `"/>`),
		"/dtd.xsl":          `<!DOCTYPE x SYSTEM "` + secret + `">` + sheet(`<xsl:template name="main">dtd</xsl:template>`),
		"/s/main.xsd":       schema + `<xs:include schemaLocation="types.xsd"/><xs:element name="e" type="small"/></xs:schema>`,
		"/s/types.xsd":      schema + `<xs:simpleType name="small"><xs:restriction base="xs:integer"><xs:maxInclusive value="9"/></xs:restriction></xs:simpleType></xs:schema>`,
		"/nested/run.xsl":   sheet(`<xsl:import href="part.xsl"/>`),
		"/nested/part.xsl":  sheet(`<xsl:template name="xsl:initial-template">nested</xsl:template>`),
		"/static/there.xml": `<x/>`,
	})
	main := sheet(`<xsl:import href="HERE/a/main.xsl"/>`)
	full := `<r base="HERE/a/main.xsl"><b base="HERE/a/sub/b.xsl">c</b>rootdata</r>`
	for _, c := range []struct{ name, sheet, want, code, document string }{
		{"import", main, full, "", ""},
		{"xml:base", sheet(`<xsl:include xml:base="HERE/a/x" href="main.xsl"/>`), full, "", ""},
		{"xml:base of a module", sheet(`<xsl:include href="HERE/based.xsl"/><xsl:template name="main"><xsl:call-template name="c"/></xsl:template>`), "c", "", ""},
		{"no DTD", sheet(`<xsl:include href="HERE/dtd.xsl"/>`), "dtd", "", ""},
		{"cycle", sheet(`<xsl:import href="HERE/cycle.xsl"/>`), "", "XTSE0210", "HERE/cycle.xsl"},
		{"not there", sheet(`<xsl:import href="HERE/none.xsl"/>`), "", "XTSE0165", ""},
		{"wrong", sheet(`<xsl:import href="HERE/bad.xsl"/>`), "", "XTSE0010", "HERE/bad.xsl"},
		{"local file", sheet(`<xsl:import href="HERE/local.xsl"/>`), "", "XTSE0165", "HERE/local.xsl"},
		{"static", sheet(`<xsl:template name="main"><x xsl:use-when="doc-available('HERE/static/there.xml')"/></xsl:template>`), "<x/>", "", ""},
		{"fn:transform", sheet(`<xsl:template name="main"><xsl:sequence select="string(transform(map{'stylesheet-location': 'HERE/nested/run.xsl'})?output)"/></xsl:template>`), "nested", "", ""},
		{"schema", sheet(`<xsl:import-schema namespace="t" schema-location="HERE/s/main.xsd"/><xsl:template name="main"><xsl:value-of select="'7' castable as t:small, '10' castable as t:small" xmlns:t="t"/></xsl:template>`), "true false", "", ""},
	} {
		for _, dir := range []string{"", t.TempDir()} {
			here := func(s string) string { return strings.ReplaceAll(s, "HERE", srv.URL) }
			req := engine.Request{Stylesheet: here(c.sheet), InitialTemplate: "main", BaseDir: dir, Security: engine.Security{AllowNetwork: true}, Features: engine.Features{SchemaAware: true}}
			res := engine.Transform(req)
			if c.code == "" {
				if res.HasErrors() || !strings.HasSuffix(res.Output, here(c.want)) {
					t.Errorf("%s (%q): got %s %+v, want %s", c.name, dir, res.Output, res.Diagnostics, here(c.want))
				}
			} else if !res.HasErrors() || res.Diagnostics[0].Code != c.code || res.Diagnostics[0].Document != here(c.document) {
				t.Errorf("%s (%q): got %s %+v, want %s in %q", c.name, dir, res.Output, res.Diagnostics, c.code, here(c.document))
			}
			for _, sec := range []engine.Security{{}, {AllowNetwork: true, AllowedHosts: []string{"example.com"}}} {
				req.Security = sec
				res = engine.Transform(req)
				if got := strings.Contains(res.Output, here(c.want)) && !res.HasErrors(); got && c.code == "" {
					t.Errorf("%s: read with %+v: %s", c.name, sec, res.Output)
				}
			}
		}
	}
}

// What runs a compiled stylesheet may read is what the run allows, not what the compile did.
func TestNetworkOfTheRun(t *testing.T) {
	srv := textServer(t, map[string]string{
		"/part.xsl":   sheet(`<xsl:template name="xsl:initial-template">remote</xsl:template>`),
		"/params.xml": `<output:serialization-parameters xmlns:output="http://www.w3.org/2010/xslt-xquery-serialization"><output:method value="text"/></output:serialization-parameters>`,
	})
	src := sheet(`<xsl:param name="which"/><xsl:template name="main"><xsl:choose>
		<xsl:when test="$which = 'transform'"><xsl:sequence select="string(transform(map{'stylesheet-text': '&lt;xsl:stylesheet version=&quot;3.0&quot; xmlns:xsl=&quot;http://www.w3.org/1999/XSL/Transform&quot;&gt;&lt;xsl:import href=&quot;` + srv.URL + `/part.xsl&quot;/&gt;&lt;/xsl:stylesheet&gt;'})?output)"/></xsl:when>
		<xsl:otherwise><xsl:result-document href="o" parameter-document="` + srv.URL + `/params.xml"><a>remote</a></xsl:result-document></xsl:otherwise></xsl:choose></xsl:template>`)
	on := engine.Security{AllowNetwork: true}
	for _, all := range []bool{false, true} {
		on.AllowAllFiles = all
		s, diags := engine.Compile(engine.Request{Stylesheet: src, Security: on})
		if s == nil {
			t.Fatal(diags)
		}
		for _, which := range []string{"transform", "document"} {
			for _, sec := range []engine.Security{on, {AllowAllFiles: all}} {
				r := s.Transform(engine.TransformRequest{InitialTemplate: "main", Params: map[string]string{"which": which}, Security: sec})
				out := r.Output
				if len(r.SecondaryOutputs) > 0 {
					out = r.SecondaryOutputs[0].Content
				}
				if got := !r.HasErrors() && strings.HasSuffix(out, "remote"); got != sec.AllowNetwork {
					t.Errorf("%s, all files %v, network %v: %q %+v", which, all, sec.AllowNetwork, out, r.Diagnostics)
				}
			}
		}
	}
}

// A document that a relative reference in one from the network denotes may be in a
// catalog.
func TestNetworkAndCatalog(t *testing.T) {
	srv := textServer(t, map[string]string{"/a/main.xsl": sheet(`<xsl:import href="part.xsl"/>`)})
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "p.xsl"), []byte(sheet(`<xsl:template name="main">local</xsl:template>`)), 0o600); err != nil {
		t.Fatal(err)
	}
	cat := filepath.Join(dir, "catalog.xml")
	if err := os.WriteFile(cat, []byte(`<catalog xmlns="urn:oasis:names:tc:entity:xmlns:xml:catalog"><uri name="`+srv.URL+`/a/part.xsl" uri="p.xsl"/></catalog>`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := engine.Transform(engine.Request{Stylesheet: sheet(`<xsl:import href="` + srv.URL + `/a/main.xsl"/>`), InitialTemplate: "main",
		Security: engine.Security{AllowNetwork: true, Catalogs: []string{cat}}})
	if r.HasErrors() || !strings.HasSuffix(r.Output, "local") {
		t.Errorf("%q %+v", r.Output, r.Diagnostics)
	}
}

func TestNetworkSchemas(t *testing.T) {
	srv := textServer(t, map[string]string{
		"/s/main.xsd":  `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="t" xmlns="t"><xs:include schemaLocation="types.xsd"/><xs:element name="e" type="small"/></xs:schema>`,
		"/s/types.xsd": `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns="t"><xs:simpleType name="small"><xs:restriction base="xs:integer"><xs:maxInclusive value="9"/></xs:restriction></xs:simpleType></xs:schema>`,
		"/s/bad.xsd":   "<xs:schema xmlns:xs='http://www.w3.org/2001/XMLSchema' targetNamespace='t'>\n<xs:element name='e' type='xs:none'/></xs:schema>",
	})
	importing := `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:t="t"><xs:import namespace="t" schemaLocation="` + srv.URL + `/s/FILE"/><xs:element name="r"><xs:complexType><xs:sequence><xs:element ref="t:e"/></xs:sequence></xs:complexType></xs:element></xs:schema>`
	on := engine.Security{AllowNetwork: true}
	for _, dir := range []string{"", t.TempDir()} {
		s, diags := engine.CompileSchema(engine.ValidateRequest{Schemas: []string{strings.ReplaceAll(importing, "FILE", "main.xsd")}, BaseDir: dir, Security: on})
		if s == nil {
			t.Fatalf("%q: %+v", dir, diags)
		}
		if r := s.Validate(engine.InstanceRequest{Instance: `<r><t:e xmlns:t="t">9</t:e></r>`}); !r.Valid {
			t.Errorf("%+v", r.Diagnostics)
		}
		if r := s.Validate(engine.InstanceRequest{Instance: `<r><t:e xmlns:t="t">10</t:e></r>`}); r.Valid {
			t.Error("10 is accepted")
		}
		if s, diags := engine.CompileSchema(engine.ValidateRequest{Schemas: []string{strings.ReplaceAll(importing, "FILE", "main.xsd")}, BaseDir: dir}); s != nil || !strings.Contains(diags[0].Message, "not a local file") {
			t.Errorf("without network access: %+v", diags)
		}
		_, diags = engine.CompileSchema(engine.ValidateRequest{Schemas: []string{strings.ReplaceAll(importing, "FILE", "bad.xsd")}, BaseDir: dir, Security: on})
		if len(diags) == 0 || diags[0].Document != srv.URL+"/s/bad.xsd" || diags[0].Line != 2 {
			t.Errorf("%+v", diags)
		}
		_, diags = engine.CompileSchema(engine.ValidateRequest{Schemas: []string{strings.ReplaceAll(importing, "FILE", "none.xsd")}, BaseDir: dir, Security: on})
		if len(diags) == 0 || !strings.Contains(diags[0].Message, "404") {
			t.Errorf("%+v", diags)
		}

		// A hint of the instance.
		for value, want := range map[string]bool{"9": true, "10": false} {
			req := engine.ValidateRequest{Instance: `<t:e xmlns:t="t" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:schemaLocation="t ` + srv.URL + `/s/main.xsd">` + value + `</t:e>`,
				Schemas: []string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"/>`}, BaseDir: dir, Security: on}
			if r := engine.Validate(req); r.Valid != want {
				t.Errorf("%q: %s: %+v", dir, value, r)
			}
			req.Security = engine.Security{}
			if r := engine.Validate(req); r.Valid {
				t.Errorf("%s: valid without the schema", value)
			}
		}
	}
}

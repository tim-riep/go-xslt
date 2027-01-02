package engine_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tim-riep/go-xslt/engine"
)

const xiDecl = ` xmlns:xi="http://www.w3.org/2001/XInclude"`

// The inclusions of a document are done on every way a document gets in, if the host
// allows it, from the disk and from a file system of the host's, and within its limits.
func TestXInclude(t *testing.T) {
	dir := t.TempDir()
	texts := map[string]string{
		"base/part.xml":   `<p><v>7</v></p>`,
		"base/main.xml":   `<m` + xiDecl + `><xi:include href="part.xml"/></m>`,
		"base/c/one.xml":  `<m` + xiDecl + `><xi:include href="../part.xml"/></m>`,
		"base/out.xml":    `<m` + xiDecl + `><xi:include href="../secret.xml"><xi:fallback><p><v>refused</v></p></xi:fallback></xi:include></m>`,
		"base/nested.xsl": fsTemplate("", "/m/p/v"),
		"base/s.xsd": `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="m"><xs:complexType><xs:sequence><xs:element name="p"><xs:complexType><xs:sequence>` +
			`<xs:element name="v" type="xs:int"/></xs:sequence><xs:anyAttribute namespace="##any" processContents="skip"/></xs:complexType></xs:element></xs:sequence></xs:complexType></xs:element></xs:schema>`,
		"secret.xml": `<p><v>secret</v></p>`,
	}
	for name, text := range texts {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, sec := range []engine.Security{{}, {FileSystem: mapFS(texts)}} {
		base := filepath.Join(dir, "base")
		if sec.FileSystem != nil {
			base = "base"
		}
		for _, allow := range []bool{true, false} {
			sec.AllowXInclude = allow
			want := func(s string) string {
				if allow {
					return s
				}
				return ""
			}
			check := func(how, got, want string, ds []engine.Diagnostic) {
				t.Helper()
				if got != want || len(ds) > 0 {
					t.Errorf("%s, allowed %v, file system %v: %q, want %q %v", how, allow, sec.FileSystem != nil, got, want, ds)
				}
			}
			for _, uri := range []string{"", base + "/main.xml"} {
				res := engine.Transform(engine.Request{BaseDir: base, SourceURI: uri, Security: sec, Source: texts["base/main.xml"], Stylesheet: fsTemplate("", "/m/p/v")})
				check("source", res.Output, want("7"), res.Diagnostics)
				x := engine.EvalXPath(engine.XPathRequest{BaseDir: base, SourceURI: uri, Security: sec, Source: texts["base/main.xml"], Expression: "string(/m/p/v)"})
				check("source of an expression", x.Value, want("7"), x.Diagnostics)
				doc, err := engine.ParseDocument(engine.DocumentRequest{BaseDir: base, SourceURI: uri, Security: sec, Source: texts["base/main.xml"]})
				if err != nil {
					t.Fatal(err)
				}
				for _, strip := range []string{"", `<xsl:strip-space elements="*"/>`} { // (shared, and a tree of its own)
					ss, _ := engine.Compile(engine.Request{BaseDir: base, Security: sec, Stylesheet: fsTemplate(strip, "/m/p/v")})
					res = ss.Transform(engine.TransformRequest{Security: sec, Document: doc})
					check("document", res.Output, want("7"), res.Diagnostics)
				}
			}
			for expr, v := range map[string]string{
				"doc('main.xml')/m/p/v":                                      "7",
				"document('main.xml')/m/p/v":                                 "7",
				"collection('c?select=*.xml')/m/p/v":                         "7",
				"doc('out.xml')/m/p/v":                                       "refused",
				"base-uri(doc('main.xml')/m/p/v) ! tokenize(., '/')[last()]": "part.xml",
				"transform(map{'stylesheet-location':'nested.xsl','source-node':doc('main.xml'),'delivery-format':'serialized'})?output": "7",
				"parse-xml(unparsed-text('main.xml'))/m/p/v": "", // a text, not a document that is read
			} {
				res := engine.Transform(engine.Request{BaseDir: base, Security: sec, Source: "<a/>", Stylesheet: fsTemplate("", expr)})
				check(expr, res.Output, want(v), res.Diagnostics)
				if !strings.HasPrefix(expr, "document(") {
					x := engine.EvalXPath(engine.XPathRequest{BaseDir: base, Security: sec, Source: "<a/>", Expression: "string-join(" + expr + ")"})
					if strings.HasPrefix(expr, "transform") {
						continue
					}
					check("XPath "+expr, x.Value, want(v), x.Diagnostics)
				}
			}
			for _, streamable := range []string{"no", "yes"} {
				res := engine.Transform(engine.Request{BaseDir: base, Security: sec, Source: "<a/>", Stylesheet: fsXSL +
					`<xsl:template match="/"><xsl:source-document href="main.xml" streamable="` + streamable + `"><xsl:for-each select="m/p/v"><xsl:value-of select="."/></xsl:for-each></xsl:source-document></xsl:template></xsl:stylesheet>`})
				check("streamable "+streamable, res.Output, want("7"), res.Diagnostics)
			}
			schema, res := engine.CompileSchema(engine.ValidateRequest{BaseDir: base, Security: sec, Schemas: []string{texts["base/s.xsd"]}})
			if schema == nil {
				t.Fatal(res)
			}
			doc, err := engine.ParseDocument(engine.DocumentRequest{BaseDir: base, Security: sec, Source: "<!DOCTYPE m []>" + texts["base/main.xml"]})
			if err != nil {
				t.Fatal(err)
			}
			for how, r := range map[string]engine.ValidateResult{
				"Validate": engine.Validate(engine.ValidateRequest{BaseDir: base, Security: sec, Schemas: []string{texts["base/s.xsd"]}, Instance: texts["base/main.xml"]}),
				"Schema":   schema.Validate(engine.InstanceRequest{Instance: texts["base/main.xml"]}),
				"Document": schema.Validate(engine.InstanceRequest{Document: doc}),
			} {
				if r.Valid != allow {
					t.Errorf("%s, allowed %v: %+v", how, allow, r)
				}
			}
		}
	}
}

// A stylesheet keeps the documents its runs read: one with its inclusions done is not
// one for a run that does not allow them.
func TestXIncludeKeptDocuments(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"main.xml": `<m` + xiDecl + `><xi:include href="part.xml"/></m>`, "part.xml": "<p>1</p>"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Hour) // (a file changed just now is not trusted)
	for _, name := range []string{"main.xml", "part.xml"} {
		if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	ss, res := engine.Compile(engine.Request{Stylesheet: fsTemplate("", "doc('main.xml')/m/p"), BaseDir: dir})
	if ss == nil {
		t.Fatal(res)
	}
	for i := range 8 {
		sec := engine.Security{AllowXInclude: i%2 == 0}
		want := map[bool]string{true: "1"}[sec.AllowXInclude]
		if r := ss.Transform(engine.TransformRequest{Source: "<a/>", Security: sec}); r.Output != want {
			t.Errorf("run %d: %q, want %q %v", i, r.Output, want, r.Diagnostics)
		}
	}
}

// What is included comes from the network only if that is allowed.
func TestXIncludeNetwork(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a/main.xml":
			w.Write([]byte(`<m` + xiDecl + `><xi:include href="part.xml"/><xi:include href="t" parse="text"/></m>`))
		case "/a/part.xml":
			w.Write([]byte(`<p>far</p>`))
		case "/a/t":
			w.Header().Set("Content-Type", "text/plain; charset=iso-8859-1")
			w.Write([]byte("\xfc"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	src := `<m` + xiDecl + `><xi:include href="` + srv.URL + `/a/main.xml"><xi:fallback>none</xi:fallback></xi:include></m>`
	for _, net := range []bool{false, true} {
		want := map[bool]string{false: "none", true: "farü"}[net]
		res := engine.Transform(engine.Request{Source: src, Stylesheet: fsTemplate("", "string(.)"), Security: engine.Security{AllowXInclude: true, AllowNetwork: net}})
		if res.Output != want {
			t.Errorf("network %v: %q, want %q %v", net, res.Output, want, res.Diagnostics)
		}
	}
}

// An error of an inclusion is one of the source, with its place.
func TestXIncludeError(t *testing.T) {
	src := "<m" + xiDecl + ">\n<xi:include href='none.xml'/></m>"
	res := engine.Transform(engine.Request{Source: src, BaseDir: t.TempDir(), Stylesheet: fsTemplate("", "1"), Security: engine.Security{AllowXInclude: true}})
	if len(res.Diagnostics) != 1 || res.Diagnostics[0].Phase != "parse" || res.Diagnostics[0].Line != 2 || !strings.Contains(res.Diagnostics[0].Message, "XInclude") {
		t.Errorf("%+v", res.Diagnostics)
	}
}

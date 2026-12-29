package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
	"github.com/tim-riep/go-xslt/xsd"
)

// TestCatalogs: every way a document names another one finds the file that a catalog
// has for the URI, without any network access, and nothing outside of what the
// catalog names.
func TestCatalogs(t *testing.T) {
	dir, lib, secret := t.TempDir(), t.TempDir(), t.TempDir()
	write := func(p, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const xsl = `<xsl:stylesheet xmlns:xsl="http://www.w3.org/1999/XSL/Transform" version="3.0" xmlns:xs="http://www.w3.org/2001/XMLSchema">`
	const http = "http://lib.example.org/v1/"
	write(filepath.Join(lib, "catalog.xml"), `<catalog xmlns="urn:oasis:names:tc:entity:xmlns:xml:catalog">
		<rewriteURI uriStartString="`+http+`" rewritePrefix="v1/"/>
		<public publicId="-//E//DTD D//EN" uri="v1/dtd/d.dtd"/>
		<system systemId="`+http+`only.dtd" uri="v1/dtd/d.dtd"/>
		<uri name="urn:x:doc" uri="v1/doc%23.xml"/>
	</catalog>`)
	write(filepath.Join(lib, "v1/main/main.xsl"), xsl+`<xsl:import href="../common/common.xsl"/><xsl:variable name="s" static="yes" select="'main'"/><xsl:template match="/">main <xsl:call-template name="c"/></xsl:template></xsl:stylesheet>`)
	write(filepath.Join(lib, "v1/common/common.xsl"), xsl+`<xsl:template name="c"><xsl:value-of select="doc('data.xml')"/></xsl:template></xsl:stylesheet>`)
	write(filepath.Join(lib, "v1/common/data.xml"), `<d>data</d>`)
	write(filepath.Join(lib, "v1/doc#.xml"), `<d>urn</d>`)
	write(filepath.Join(lib, "v1/t.xsd"), `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:t"><xs:include schemaLocation="u.xsd"/><xs:element name="e" type="xs:integer"/></xs:schema>`)
	write(filepath.Join(lib, "v1/u.xsd"), `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:t"><xs:element name="f" type="xs:date"/></xs:schema>`)
	write(filepath.Join(lib, "v1/dtd/d.dtd"), `<!ENTITY % m SYSTEM "m.mod">%m;<!ATTLIST r a CDATA "default">`)
	write(filepath.Join(lib, "v1/dtd/m.mod"), `<!ENTITY e "entity">`)
	write(filepath.Join(secret, "secret.xml"), `<d>secret</d>`)
	rel, err := filepath.Rel(filepath.Join(lib, "v1"), filepath.Join(secret, "secret.xml"))
	if err != nil {
		t.Fatal(err)
	}
	with := engine.Security{Catalogs: []string{filepath.Join(lib, "catalog.xml")}}

	sheet := func(decls, value string) string {
		return xsl + decls + `<xsl:output method="text"/><xsl:template match="/" priority="-9"><xsl:value-of select="` + value + `"/></xsl:template></xsl:stylesheet>`
	}
	all := with
	all.AllowAllFiles = true
	for _, base := range []string{dir, ""} {
		for _, sec := range []engine.Security{with, all} {
			for _, c := range []struct{ name, sheet, source, want string }{
				{"xsl:import", xsl + `<xsl:import href="` + http + `main/main.xsl"/><xsl:output method="text"/></xsl:stylesheet>`, "<a/>", "main data"},
				{"xsl:include", sheet(`<xsl:include href="`+http+`main/main.xsl"/><xsl:variable name="v" use-when="$s = 'main'"/>`, `$v`), "<a/>", "main data"},
				{"doc", sheet(``, `doc('`+http+`common/data.xml'), doc-available('`+http+`common/none.xml'), doc('`+http+`common/data.xml') is doc('`+http+`common/data.xml')`), "<a/>", "data false true"},
				{"unparsed-text", sheet(``, `unparsed-text('`+http+`common/data.xml')`), "<a/>", "<d>data</d>"},
				{"urn", sheet(``, `doc('urn:x:doc')`), "<a/>", "urn"},
				{"public", sheet(``, `r, r/@a`), `<!DOCTYPE r PUBLIC "-//E//DTD D//EN" "http://e.org/none.dtd"><r>&e;</r>`, "entity default"},
				{"system", sheet(``, `r, r/@a`), `<!DOCTYPE r SYSTEM "` + http + `only.dtd"><r>&e;</r>`, "entity default"},
				{"streamed", xsl + `<xsl:output method="text"/><xsl:template match="/"><xsl:source-document streamable="yes" href="` + http + `common/data.xml"><xsl:value-of select="d"/></xsl:source-document></xsl:template></xsl:stylesheet>`, "<a/>", "data"},
			} {
				if base == "" && strings.HasPrefix(c.name, "xsl:") {
					continue // (no module is read without a base directory)
				}
				res := engine.Transform(engine.Request{BaseDir: base, Security: sec, Source: c.source, Stylesheet: c.sheet})
				if strings.TrimSpace(res.Output) != c.want {
					t.Errorf("%s (base %q): %q %v", c.name, base, res.Output, res.Diagnostics)
				}
			}
			for _, e := range []struct{ expr, want string }{
				{`string(doc('` + http + `common/data.xml'))`, "data"},
				{`unparsed-text('` + http + `common/data.xml')`, "<d>data</d>"},
				{`string(doc('urn:x:doc'))`, "urn"},
			} {
				res := engine.EvalXPath(engine.XPathRequest{Expression: e.expr, BaseDir: base, Security: sec})
				if len(res.Items) != 1 || res.Items[0].Value != e.want {
					t.Errorf("%s (base %q): %+v", e.expr, base, res)
				}
			}
			for _, c := range []struct {
				inst  string
				valid bool
			}{{`<e xmlns="urn:t">1</e>`, true}, {`<e xmlns="urn:t">x</e>`, false}, {`<f xmlns="urn:t">2020-01-01</f>`, true}} {
				v := engine.Validate(engine.ValidateRequest{BaseDir: base, Security: sec, Instance: c.inst,
					Schemas: []string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:t="urn:t"><xs:import namespace="urn:t" schemaLocation="` + http + `t.xsd"/><xs:element name="x"><xs:complexType><xs:sequence><xs:element ref="t:e"/></xs:sequence></xs:complexType></xs:element></xs:schema>`}})
				if v.Valid != c.valid {
					t.Errorf("xs:import (base %q), %s: %v", base, c.inst, v.Diagnostics)
				}
			}
		}
	}
	// A hint in an instance.
	hint := `<e xmlns="urn:t" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:schemaLocation="urn:t ` + http + `t.xsd">`
	for text, valid := range map[string]bool{"1</e>": true, "x</e>": false} {
		v := engine.Validate(engine.ValidateRequest{BaseDir: dir, Security: with, Instance: hint + text, Schemas: []string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"/>`}})
		if v.Valid != valid {
			t.Errorf("a hint, %s: %v", text, v.Diagnostics)
		}
	}
	if s, err := xsd.Compile(xsd.Request{BaseDir: dir, Security: with, Schemas: []string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:import namespace="urn:t" schemaLocation="` + http + `t.xsd"/></xs:schema>`}}); err != nil || len(s.GlobalElements()) != 2 {
		t.Errorf("the component model: %v", err)
	}
	// xsl:import-schema.
	res := engine.Transform(engine.Request{BaseDir: dir, Security: with, Source: "<a/>", Features: engine.Features{SchemaAware: true},
		Stylesheet: xsl + `<xsl:import-schema namespace="urn:t" schema-location="` + http + `t.xsd"/><xsl:output method="text"/><xsl:template match="/"><xsl:variable name="v" as="element()"><xsl:element name="e" namespace="urn:t" validation="strict">7</xsl:element></xsl:variable><xsl:value-of select="data($v) instance of xs:integer"/></xsl:template></xsl:stylesheet>`})
	if res.Output != "true" {
		t.Errorf("xsl:import-schema: %q %v", res.Output, res.Diagnostics)
	}

	// Outside of what the catalog names nothing is read, and a file it names may not be
	// one that leads elsewhere.
	for _, ref := range []string{http + filepath.ToSlash(rel), http + strings.ReplaceAll(filepath.ToSlash(rel), "..", "%2E%2E"), filepath.ToSlash(filepath.Join(secret, "secret.xml"))} {
		res := engine.Transform(engine.Request{BaseDir: dir, Security: with, Source: "<a/>", Stylesheet: sheet(``, `doc('`+ref+`')`)})
		if res.Output != "" || len(res.Diagnostics) == 0 || res.Diagnostics[0].Code != "FODC0002" {
			t.Errorf("%s: %q %v", ref, res.Output, res.Diagnostics)
		}
	}
	// What no catalog knows is said to be so, as is a catalog that cannot be read.
	for cat, want := range map[string]string{"catalog.xml": "no catalog has an entry for it", "none.xml": "none.xml: no such file"} {
		sec := engine.Security{Catalogs: []string{filepath.Join(lib, cat)}}
		res := engine.Transform(engine.Request{BaseDir: dir, Security: sec, Source: "<a/>", Stylesheet: sheet(`<xsl:import href="http://e.org/none.xsl"/>`, `1`)})
		if len(res.Diagnostics) == 0 || !strings.Contains(res.Diagnostics[0].Message, want) {
			t.Errorf("a stylesheet, %s: %v", cat, res.Diagnostics)
		}
		_, ds := engine.CompileSchema(engine.ValidateRequest{BaseDir: dir, Security: sec, Schemas: []string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:import namespace="urn:n" schemaLocation="http://e.org/n.xsd"/><xs:group name="g" xmlns:n="urn:n"><xs:sequence><xs:element ref="n:e"/></xs:sequence></xs:group></xs:schema>`}})
		if len(ds) == 0 || !strings.Contains(ds[0].Message, want) {
			t.Errorf("a schema, %s: %v", cat, ds)
		}
	}
	// Without a catalog nothing has changed.
	res = engine.Transform(engine.Request{BaseDir: dir, Source: "<a/>", Stylesheet: sheet(``, `doc-available('`+http+`common/data.xml')`)})
	if res.Output != "false" {
		t.Errorf("without a catalog: %q %v", res.Output, res.Diagnostics)
	}
}

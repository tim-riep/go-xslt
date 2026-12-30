package engine_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

// Rules of packages, schema awareness and 1.0 behavior that no case of the W3C suite has:
// the output, or the code of the error.
func TestLibraryRules(t *testing.T) {
	const (
		ns     = ` version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="urn:f" xmlns:map="http://www.w3.org/2005/xpath-functions/map" xmlns:err="http://www.w3.org/2005/xqt-errors" exclude-result-prefixes="#all"`
		text   = `<xsl:output method="text"/>`
		main   = `<xsl:template name="xsl:initial-template" visibility="public">`
		end    = `</xsl:template>`
		schema = `<xsl:import-schema namespace="urn:f"><xs:schema xmlns:f="urn:f" targetNamespace="urn:f" elementFormDefault="qualified"><xs:simpleType name="small"><xs:restriction base="xs:integer"><xs:maxInclusive value="10"/></xs:restriction></xs:simpleType><xs:complexType name="ct"/><xs:element name="n" type="f:small"/></xs:schema></xsl:import-schema>`
	)
	nested := func(body string) string {
		inner := `<xsl:stylesheet` + ns + `>` + main + body + end + `</xsl:stylesheet>`
		return text + `<xsl:variable name="s"><xsl:text>` + strings.NewReplacer("&", "&amp;", "<", "&lt;").Replace(inner) + `</xsl:text></xsl:variable>` + main +
			`<xsl:try><xsl:sequence select="transform(map{'stylesheet-text':string($s)})?output"/><xsl:catch errors="f:E" select="'caught ' || $err:value"/></xsl:try>` + end
	}
	schemaAware, compat := engine.Features{SchemaAware: true}, engine.Features{BackwardsCompatible: true}
	for _, c := range []struct {
		name, body, want string
		feat             engine.Features
		libs             []string
	}{
		// XSLT 3.0 §9.5: a static parameter is private.
		{"static parameter of a library", main + `<xsl:value-of select="$a"/>` + end, "XPST0008", engine.Features{}, []string{`<xsl:param name="a" static="yes" select="1"/>`}},
		{"static parameters of two", text + main + `ok` + end, "ok", engine.Features{}, []string{`<xsl:param name="a" static="yes" select="1"/>`, `<xsl:param name="a" static="yes" select="2"/>`}},
		// §3.5.3.2: an accepted component declared again.
		{"parameter twice", `<xsl:param name="p" select="2"/>` + main + end, "XTSE3050", engine.Features{}, []string{`<xsl:param name="p" select="1"/>`}},
		{"accepted initial template", text + `<xsl:use-package name="p0"><xsl:accept component="template" names="*" visibility="public"/></xsl:use-package>`, "lib", engine.Features{}, []string{main + `lib` + end}},
		// §3.9.1: a text value template never has 1.0 behavior.
		{"text value template", text + main + `<a xsl:version="1.0"><xsl:value-of select="substring('abc', (2,3))"/></a><a xsl:version="1.0" xsl:expand-text="yes">{substring("abc",(2,3))}</a>` + end, "XPTY0004", compat, nil},
		{"value-of", text + main + `<a xsl:version="1.0"><xsl:value-of select="substring('abc', (2,3))"/></a>` + end, "bc", compat, nil},
		// XPath 3.1 §2.5.5.2: a type that nothing declares.
		{"instance of no type", schema + text + main + `<xsl:value-of select="1 instance of f:nope"/>` + end, "XPST0051", schemaAware, nil},
		{"instance of a complex type", schema + text + main + `<xsl:value-of select="1 instance of f:ct"/>` + end, "XPST0051", schemaAware, nil},
		{"declared as no type", schema + text + `<xsl:variable name="v" as="f:nope" select="1"/>` + main + `<xsl:value-of select="$v"/>` + end, "XPST0051", schemaAware, nil},
		{"instance of", schema + text + main + `<xsl:value-of select="1 instance of f:small, f:small(1) instance of f:small, f:small(1) instance of xs:integer"/>` + end, "false true true", schemaAware, nil},
		// XSLT 3.0 §25.4.1.1: lax validation goes on below an element that nothing declares.
		{"lax", schema + main + `<f:q xsl:validation="lax"><f:n>55</f:n></f:q>` + end, "XTTE1515", schemaAware, nil},
		{"lax, valid", schema + text + main + `<xsl:variable name="q"><f:q xsl:validation="lax"><f:n>5</f:n></f:q></xsl:variable><xsl:value-of select="data($q/f:q/f:n) instance of f:small"/>` + end, "true", schemaAware, nil},
		// F&O 3.1 §16.3.2: the error of a transformation keeps its name and value.
		{"error in fn:transform", nested(`<xsl:sequence select="error(xs:QName('f:E'), 'm', 5)"/>`), "caught 5", engine.Features{}, nil},
		{"message in fn:transform", nested(`<xsl:message terminate="yes" error-code="f:E" select="7"/>`), "caught 7", engine.Features{}, nil},
	} {
		dir := t.TempDir()
		req := engine.Request{BaseDir: dir, Features: c.feat, InitialTemplate: "xsl:initial-template"}
		sheet, root := "", "stylesheet"
		for i, lib := range c.libs {
			root = "package"
			name := fmt.Sprintf("p%d", i)
			file := filepath.Join(dir, name+".xsl")
			if err := os.WriteFile(file, []byte(`<xsl:package name="`+name+`"`+ns+`>`+lib+`</xsl:package>`), 0o600); err != nil {
				t.Fatal(err)
			}
			req.Packages = append(req.Packages, engine.Package{Path: file})
			if !strings.Contains(c.body, "xsl:use-package") {
				sheet += `<xsl:use-package name="` + name + `"/>`
			}
		}
		req.Stylesheet = `<xsl:` + root + ns + `>` + sheet + c.body + `</xsl:` + root + `>`
		res := engine.Transform(req)
		got := res.Output
		if len(res.Diagnostics) > 0 {
			got = ""
			for _, d := range res.Diagnostics {
				got += d.Code
			}
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q\n%v", c.name, got, c.want, res.Diagnostics)
		}
	}
}

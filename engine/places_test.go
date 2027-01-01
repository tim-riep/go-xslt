package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

// An error is reported where it arises, "¶", with its code.
func TestErrorPlaces(t *testing.T) {
	const head = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="urn:f">` + "\n"
	for code, bodies := range map[string][]string{
		"FORG0001": {
			"<xsl:function name=\"f:n\" as=\"xs:integer\"><xsl:param name=\"v\"/>\n¶<xsl:sequence select=\"xs:integer($v)\"/></xsl:function>\n<xsl:template match=\"/\">\n<a><xsl:value-of select=\"f:n('x')\"/></a></xsl:template>",
			"<xsl:function name=\"f:n\"><xsl:param name=\"v\"/>\n¶<xsl:value-of select=\"xs:integer($v)\"/></xsl:function>\n<xsl:function name=\"f:m\">\n<xsl:sequence select=\"f:n('x')\"/></xsl:function><xsl:template match=\"/\">\n<a><xsl:value-of select=\"f:m()\"/></a></xsl:template>",
			"<xsl:template name=\"t\" as=\"xs:integer\">\n¶<xsl:sequence select=\"xs:integer('x')\"/></xsl:template>\n<xsl:template match=\"/\">\n<a><xsl:call-template name=\"t\"/></a></xsl:template>",
		},
		"XPTY0004": {"<xsl:function name=\"f:n\"><xsl:param name=\"v\" as=\"xs:integer\"/><xsl:sequence select=\"$v\"/></xsl:function>\n<xsl:template match=\"/\">\n<a>¶<xsl:value-of select=\"f:n('x')\"/></a></xsl:template>"},
		"XTSE0010": {
			"<xsl:template match=\"/\"><xsl:text>a\n¶<b/></xsl:text></xsl:template>",
			"<xsl:template match=\"/\"><xsl:choose><xsl:when test=\"1\"/>\n¶<xsl:elseif/></xsl:choose></xsl:template>",
		},
	} {
		for _, body := range bodies {
			line := strings.Count(head+body[:strings.Index(body, "¶")], "\n") + 1
			res := engine.Transform(engine.Request{Stylesheet: head + strings.Replace(body, "¶", "", 1) + "</xsl:stylesheet>", Source: "<a/>"})
			if !res.HasErrors() || res.Diagnostics[0].Code != code || res.Diagnostics[0].Line != line {
				t.Errorf("%s\ngives %+v, want %s in line %d", body, res.Diagnostics, code, line)
			}
		}
	}
}

// What is wrong in a module is reported in the module.
func TestBrokenModule(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "b.xsl")
	if err := os.WriteFile(path, []byte("<xsl:stylesheet version=\"3.0\" xmlns:xsl=\"http://www.w3.org/1999/XSL/Transform\">\n<xsl:template>\n</xsl:stylesheet>"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := engine.Transform(engine.Request{BaseDir: dir, Source: "<a/>", Stylesheet: `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:include href="b.xsl"/></xsl:stylesheet>`})
	if d := res.Diagnostics[0]; d.Code != "XTSE0165" || d.Line != 3 || !strings.HasSuffix(filepath.ToSlash(d.Document), "/b.xsl") {
		t.Errorf("%+v", d)
	}
}

// Every IDREF without an ID is reported, where it stands (Structures 1.1 §3.3.4.5).
func TestDanglingIDREFs(t *testing.T) {
	res := engine.Validate(engine.ValidateRequest{Instance: "<r>\n<a r=\"x\"/>\n<a i=\"y\" r=\"y\"/>\n<a r=\"z\"/></r>", Schemas: []string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="r"><xs:complexType><xs:sequence><xs:element name="a" maxOccurs="unbounded"><xs:complexType><xs:attribute name="i" type="xs:ID"/><xs:attribute name="r" type="xs:IDREF"/></xs:complexType></xs:element></xs:sequence></xs:complexType></xs:element></xs:schema>`}})
	if len(res.Diagnostics) != 2 || res.Diagnostics[0].Line != 2 || res.Diagnostics[1].Line != 4 {
		t.Errorf("%+v", res.Diagnostics)
	}
}

// The schema made for the documents an instance names is kept for the next instance, as
// long as none of its files has changed.
func TestHintedSchemaSeesChanges(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const head = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:x">`
	write("ext.xsd", head+`<xs:include schemaLocation="inc.xsd"/></xs:schema>`)
	typed := func(typ string) { write("inc.xsd", head+`<xs:element name="x" type="xs:`+typ+`"/></xs:schema>`) }
	schema, d := engine.CompileSchema(engine.ValidateRequest{BaseDir: dir, Schemas: []string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"/>`}})
	if schema == nil {
		t.Fatal(d)
	}
	valid := func() bool {
		return schema.Validate(engine.InstanceRequest{Instance: `<x xmlns="urn:x" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:schemaLocation="urn:x ext.xsd">a</x>`}).Valid
	}
	check := func(when string, want bool) {
		for range 3 {
			if valid() != want {
				t.Errorf("%s: valid is %v", when, !want)
			}
		}
	}
	check("without the included file", false)
	typed("string")
	check("string", true)
	typed("integer")
	check("integer", false)
	if err := os.Remove(filepath.Join(dir, "inc.xsd")); err != nil {
		t.Fatal(err)
	}
	check("removed", false)
	typed("string")
	var g sync.WaitGroup
	for range 4 {
		g.Go(func() { check("in turns", true) })
	}
	g.Wait()
}

func TestForeignFunctionNames(t *testing.T) {
	for expr, want := range map[string]string{
		"trim('a')":   "err:XPST0017: there is no function trim() (in XPath: normalize-space)",
		"count()":     "err:XPST0017: count() does not accept 0 arguments, it takes 1",
		"concat('a')": "err:XPST0017: concat() does not accept 1 argument, it takes 2 or more",
		"'a' + 1":     `err:XPTY0004: xs:string is no operand of +: "a" (strings are joined with || or concat())`,
	} {
		res := engine.EvalXPath(engine.XPathRequest{Expression: expr})
		if len(res.Diagnostics) == 0 || !strings.Contains("err:"+res.Diagnostics[0].Code+": "+strings.TrimPrefix(res.Diagnostics[0].Message, "err:"+res.Diagnostics[0].Code+": "), want) {
			t.Errorf("%s: %+v\nwant %s", expr, res.Diagnostics, want)
		}
	}
}

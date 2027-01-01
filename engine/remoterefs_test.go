package engine_test

import (
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

// TestRemoteModules: modules and schema documents are read from files only, and an
// http(s) location says so instead of being looked for on the disk.
func TestRemoteModules(t *testing.T) {
	const sheet = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">%<xsl:template match="/"/></xsl:stylesheet>`
	for _, el := range []string{`<xsl:import href="http://example.com/a.xsl"/>`, `<xsl:include href=" HTTPS://example.com/a.xsl"/>`} {
		res := engine.Transform(engine.Request{Stylesheet: strings.Replace(sheet, "%", el, 1), Source: "<a/>", BaseDir: t.TempDir()})
		if len(res.Diagnostics) != 1 || res.Diagnostics[0].Code != "XTSE0165" || !strings.Contains(res.Diagnostics[0].Message, "only files are read here") {
			t.Errorf("%s: %+v", el, res.Diagnostics)
		}
	}
	const schema = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:x="urn:x"><xs:import namespace="urn:x" schemaLocation="http://example.com/x.xsd"/><xs:element name="r" type="x:t"/><xs:element name="s"/></xs:schema>`
	for _, v := range []engine.XSDVersion{"1.0", "1.1"} {
		for doc, want := range map[string]string{"<r/>": `{urn:x}t (the schema document "http://example.com/x.xsd" was not used: it is not a local file)`, "<s/>": ""} {
			res := engine.Validate(engine.ValidateRequest{Schemas: []string{schema}, Instance: doc, Version: v, BaseDir: t.TempDir()})
			if v == "1.1" && doc == "<s/>" {
				continue // (there the missing type is an error of the schema)
			}
			if want == "" && !res.Valid || want != "" && (len(res.Diagnostics) != 1 || !strings.Contains(res.Diagnostics[0].Message, strings.SplitN(want, " (", 2)[1])) {
				t.Errorf("%s %s: %+v", v, doc, res.Diagnostics)
			}
		}
	}
}

package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

// TestUnreadSchemaIsNamed: a schema document that cannot be read is no error (Structures
// 1.1 §4.2.6.2), but the error of a name it would have declared says why it is missing.
func TestUnreadSchemaIsNamed(t *testing.T) {
	top := t.TempDir()
	dir := filepath.Join(top, "main")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(top, "b.xsd"), []byte(`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:b"><xs:element name="b"/></xs:schema>`), 0o644); err != nil {
		t.Fatal(err)
	}
	const head = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:b="urn:b" xmlns="urn:a" targetNamespace="urn:a">`
	const useB = `<xs:element name="a"><xs:complexType><xs:sequence><xs:element ref="b:b"/></xs:sequence></xs:complexType></xs:element></xs:schema>`
	for _, c := range []struct {
		schema string
		all    bool
		want   string // "" valid
	}{
		{head + `<xs:import namespace="urn:b" schemaLocation="../b.xsd"/>` + useB, false, `"../b.xsd" was not used: it is outside of the allowed directories`},
		{head + `<xs:import namespace="urn:b" schemaLocation="../b.xsd"/>` + useB, true, ""},
		{head + `<xs:import namespace="urn:b" schemaLocation="c.xsd"/>` + useB, true, `"c.xsd" was not used: it does not exist`},
		{head + `<xs:include schemaLocation="c.xsd"/><xs:element name="a"><xs:complexType><xs:sequence><xs:element ref="b"/></xs:sequence></xs:complexType></xs:element></xs:schema>`, true, `"c.xsd" was not used: it does not exist`},
		{head + `<xs:include schemaLocation="c.xsd"/><xs:element name="a"/></xs:schema>`, true, ""},
	} {
		_, diags := engine.CompileSchema(engine.ValidateRequest{Schemas: []string{c.schema}, BaseDir: dir, Security: engine.Security{AllowAllFiles: c.all}})
		if c.want == "" && len(diags) != 0 || c.want != "" && (len(diags) != 1 || diags[0].Code != "src-resolve" || !strings.Contains(diags[0].Message, c.want)) {
			t.Errorf("%s: %+v", c.schema, diags)
		}
	}
}

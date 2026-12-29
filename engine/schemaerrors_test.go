package engine_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
	"github.com/tim-riep/go-xslt/xsd"
)

// A schema that does not compile is reported with all its errors, once each, the one
// that ended the compile first; what only follows from an error is not reported.
func TestAllSchemaErrors(t *testing.T) {
	schema := func(body string) string {
		return `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="t" xmlns:t="t">` + body + `</xs:schema>`
	}
	for _, c := range []struct {
		name, body string
		want       []string
	}{
		{"one", `<xs:element name="a" type="xs:none"/>`, []string{"1 src-resolve"}},
		{"documents and components", `
<xs:element name="b" type="xs:int" default="x"/>
<xs:element name="c" type="xs:int" minOccurs="0"/>
<xs:simpleType name="s"><xs:restriction base="xs:int"><xs:pattern value="[a"/></xs:restriction></xs:simpleType>
<xs:simpleType name="ofS"><xs:restriction base="t:s"><xs:enumeration value="b"/></xs:restriction></xs:simpleType>
<xs:complexType name="c1"><xs:sequence>
<xs:element ref="t:nowhere"/>
<xs:element name="q" type="xs:nothing"/>
<xs:elemnt name="r2"/>
</xs:sequence>
<xs:attribute name="k" type="xs:foo"/>
<xs:attribute ref="t:k2"/>
<xs:attributeGroup ref="t:ag"/></xs:complexType>
<xs:complexType name="c1"/>
<xs:complexType name="ofC1"><xs:complexContent><xs:restriction base="t:c1"><xs:sequence><xs:any/></xs:sequence></xs:restriction></xs:complexContent></xs:complexType>
<xs:group name="g"><xs:sequence><xs:group ref="t:h"/></xs:sequence></xs:group>
<xs:element name="d" type="t:c1" substitutionGroup="t:b"/>
`, []string{"3 s4s-att-not-allowed", "2 e-props-correct.2", "4 src-pattern-value", "7 src-resolve", "8 src-resolve",
			"9 s4s-elt-invalid-content.1", "11 src-resolve", "12 src-resolve", "13 src-resolve", "14 sch-props-correct.2", "16 src-resolve"}},
		{"the schema as a whole", `
<xs:complexType name="b" final="extension"><xs:sequence><xs:element name="a"/></xs:sequence></xs:complexType>
<xs:complexType name="c"><xs:complexContent><xs:restriction base="t:b"><xs:sequence><xs:element name="z"/></xs:sequence></xs:restriction></xs:complexContent></xs:complexType>
<xs:complexType name="d"><xs:complexContent><xs:extension base="t:b"/></xs:complexContent></xs:complexType>
<xs:complexType name="e"><xs:sequence><xs:element name="a" minOccurs="0"/><xs:element name="a"/></xs:sequence></xs:complexType>
<xs:complexType name="f"><xs:choice><xs:element name="a"/><xs:element name="a"/></xs:choice></xs:complexType>
<xs:element name="h" type="xs:int"/>
<xs:element name="m" type="xs:string" substitutionGroup="t:h"/>
<xs:element name="k" type="t:b"><xs:keyref name="r" refer="t:none"><xs:selector xpath="a"/><xs:field xpath="."/></xs:keyref></xs:element>
`, []string{"3 derivation-ok-restriction.5.4.2", "4 cos-ct-extends.1.1", "5 cos-nonambig", "6 cos-nonambig", "8 e-props-correct.4", "9 c-props-correct.1"}},
	} {
		req := engine.ValidateRequest{Schemas: []string{schema(c.body)}, Instance: "<a/>"}
		s, diags := engine.CompileSchema(req)
		var got []string
		for _, d := range diags {
			got = append(got, fmt.Sprint(d.Line, " ", d.Code))
		}
		if s != nil || strings.Join(got, ", ") != strings.Join(c.want, ", ") {
			t.Errorf("%s: %v\n got %q\nwant %q", c.name, diags, got, c.want)
		}
		if _, model := xsd.Compile(xsd.Request{Schemas: req.Schemas}); fmt.Sprint(model) != fmt.Sprint(diags) {
			t.Errorf("%s: xsd.Compile gives %v", c.name, model)
		}
		res := engine.Validate(req)
		if res.Valid || len(res.Diagnostics) != len(diags) {
			t.Errorf("%s: Validate gives %v", c.name, res)
		}
	}
	// Errors in several documents say which.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "i.xsd"), []byte(schema(`<xs:element name="i" type="xs:none"/>`)), 0o600); err != nil {
		t.Fatal(err)
	}
	_, diags := engine.CompileSchema(engine.ValidateRequest{BaseDir: dir, Schemas: []string{schema(`<xs:include schemaLocation="i.xsd"/><xs:element name="a" type="xs:nothing"/>`)}})
	docs := map[string]bool{}
	for _, d := range diags {
		docs[d.Document] = true
	}
	if len(diags) != 2 || !docs[""] || !docs["i.xsd"] {
		t.Errorf("two documents: %v", diags)
	}
}

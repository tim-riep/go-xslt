package xsd

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// TestSchemaErrorsNameTheirRule: every error made in this package has a code.
// (runSchemaRule asks every error of a schema for it and for a place.)
func TestSchemaErrorsNameTheirRule(t *testing.T) {
	noCode := regexp.MustCompile(`\binvalid(f\(|At\([^",]*,\s*)""`)
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) < 20 {
		t.Fatalf("%d files: %v", len(files), err)
	}
	for _, f := range files {
		if matched, _ := filepath.Match("*_test.go", f); matched || f == "bridge.go" {
			continue // the bridge's errors are about its use, not about a schema
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range noCode.FindAllIndex(src, -1) {
			t.Errorf("%s: an error without the name of a rule: %.80s", f, src[m[0]:])
		}
	}
}

// TestSchemaErrorPlaces: the place is that of the element that is wrong, in the
// document it stands in, whatever finds the error.
func TestSchemaErrorPlaces(t *testing.T) {
	const head = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">` + "\n"
	const end = "\n</xs:schema>"
	const other = `<xs:include schemaLocation="b.xsd"/>`
	for _, c := range []struct {
		name, main, b string
		v             Version
		code, doc     string
		line, col     int
	}{
		{"facet", head + "<xs:simpleType name='s'><xs:restriction base='xs:int'>\n<xs:minInclusive value='1'/>\n <xs:maxInclusive value='x'/></xs:restriction></xs:simpleType>" + end, "", Version10, "maxInclusive-valid-restriction", "", 4, 2},
		{"facets-together", head + "<xs:simpleType name='s'>\n<xs:restriction base='xs:int'><xs:minInclusive value='3'/><xs:maxInclusive value='1'/></xs:restriction></xs:simpleType>" + end, "", Version10, "minInclusive-less-than-equal-to-maxInclusive", "", 3, 1},
		{"pattern", head + "<xs:simpleType name='s'><xs:restriction base='xs:string'>\n<xs:pattern value='('/></xs:restriction></xs:simpleType>" + end, "", Version11, "src-pattern-value", "", 3, 1},
		{"local-element-type", head + "<xs:complexType name='c'><xs:sequence>\n<xs:element name='a'/>\n<xs:element name='b' type='xs:nix'/></xs:sequence></xs:complexType>" + end, "", Version10, "src-resolve", "", 4, 1},
		{"upa-of-anonymous-type", head + "<xs:element name='e'>\n<xs:complexType><xs:sequence><xs:element name='a' minOccurs='0'/><xs:element name='a'/></xs:sequence></xs:complexType></xs:element>" + end, "", Version10, "cos-nonambig", "", 3, 1},
		{"restriction", head + "<xs:complexType name='b'><xs:sequence><xs:element name='a'/></xs:sequence></xs:complexType>\n<xs:complexType name='d'><xs:complexContent><xs:restriction base='b'><xs:sequence><xs:element name='x'/></xs:sequence></xs:restriction></xs:complexContent></xs:complexType>" + end, "", Version11, "derivation-ok-restriction.2.4.2", "", 3, 1},
		{"substitution-circle", head + "<xs:element name='z' substitutionGroup='y'/>\n<xs:element name='y' substitutionGroup='z'/>" + end, "", Version10, "e-props-correct.6", "", 2, 1},
		{"value", head + "<xs:element name='e' type='c' default='x'/>\n<xs:complexType name='c'><xs:simpleContent><xs:extension base='xs:int'/></xs:simpleContent></xs:complexType>" + end, "", Version10, "e-props-correct.2", "", 2, 1},
		{"keyref", head + "<xs:element name='e'><xs:complexType/>\n<xs:keyref name='r' refer='k'><xs:selector xpath='a'/><xs:field xpath='@i'/></xs:keyref></xs:element>" + end, "", Version10, "c-props-correct.1", "", 3, 1},
		{"twice", head + "<xs:element name='e'/>\n<xs:element name='e'/>" + end, "", Version10, "sch-props-correct.2", "", 3, 1},
		{"import", head + "<xs:import namespace='' schemaLocation='b.xsd'/>" + end, "", Version10, "src-import.1.2", "", 2, 1},
		{"in-included", head + other + end, head + "\n<xs:attribute name='a' type='xs:nix'/>" + end, Version10, "src-resolve", "b.xsd", 3, 1},
		{"twice-over-documents", head + other + "<xs:element name='e'/>" + end, head + "\n<xs:element name='e'/>" + end, Version10, "sch-props-correct.2", "b.xsd", 3, 1},
		{"included-not-well-formed", head + other + end, "<xs:schema\n xmlns:xs='http://www.w3.org/2001/XMLSchema'>\n <xs:element></xs:schema>", Version10, "src-include.1", "b.xsd", 3, 14},
		{"included-no-schema", head + other + end, "<a/>", Version10, "src-include.1", "", 2, 1},
		// What an xs:override puts into the other document is still its own.
		{"overriding", head + "<xs:override schemaLocation='b.xsd'>\n\n\n <xs:element name='e' type='xs:nix'/></xs:override>" + end, head + "<xs:element name='e'/>" + end, Version11, "src-resolve", "", 5, 2},
		{"overridden", head + "<xs:override schemaLocation='b.xsd'>\n\n\n <xs:element name='e'/></xs:override>" + end, head + "<xs:element name='e'/><xs:element name='f' type='xs:nix'/>" + end, Version11, "src-resolve", "b.xsd", 2, 23},
		{"not-well-formed", head + "<xs:element name='e'>", "", Version10, "schema_reference.4", "", 2, 1},
		{"no-schema", "\n<a/>", "", Version10, "schema_reference.4", "", 2, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if c.b != "" {
				if err := os.WriteFile(filepath.Join(dir, "b.xsd"), []byte(c.b), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_, err := Compile([]string{c.main}, dir, c.v)
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("got %v", err)
			}
			if e.Code != c.code || e.Document != c.doc || e.Line != c.line || e.Col != c.col {
				t.Errorf("%s at %q %d:%d (%s), want %s at %q %d:%d", e.Code, e.Document, e.Line, e.Col, e.Message, c.code, c.doc, c.line, c.col)
			}
		})
	}
	_, err := Compile([]string{head + end, head + "<xs:element name='e' type='xs:nix'/>" + end}, "", Version10)
	var e *Error
	if !errors.As(err, &e) || e.Document != "Schemas[1]" || e.Line != 2 {
		t.Errorf("the second supplied document: %+v", err)
	}
}

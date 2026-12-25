package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A relative schemaLocation is resolved against the base URI of the element
// that carries it (XSD 1.1 Structures §4.3.2), so in a document an instance's
// xsi:schemaLocation names, against that document's directory, not BaseDir.
func TestHintedSchemaResolvesItsOwnReferences(t *testing.T) {
	const (
		open  = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">`
		openN = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:n="urn:n" targetNamespace="urn:n">`
		end   = `</xs:schema>`
		incl  = open + `<xs:include schemaLocation="b.xsd"/>` + end
		b     = open + `<xs:element name="b" type="xs:int"/>` + end
		wrong = open + `<xs:element name="b" type="xs:date"/>` + end
		typeT = open + `<xs:simpleType name="T"><xs:restriction base="xs:TYPE"/></xs:simpleType>` + end
	)
	hint := func(loc, content string) string {
		return `<b ` + xsiAttr + ` xsi:noNamespaceSchemaLocation="` + loc + `">` + content + `</b>`
	}
	own := open + `<xs:element name="own"/>` + end
	both := []engine.XSDVersion{engine.XSD10, engine.XSD11}
	only11 := both[1:]
	for _, c := range []struct {
		name     string
		files    map[string]string
		schemas  []string // besides none and an unrelated one
		versions []engine.XSDVersion
		good     string
		bad      string // valid only by the files that must not be used
	}{
		{"include", map[string]string{"sub/a.xsd": incl, "sub/b.xsd": b},
			nil, both, hint("sub/a.xsd", "5"), hint("sub/a.xsd", "x")},
		{"include, other file in BaseDir", map[string]string{"sub/a.xsd": incl, "sub/b.xsd": b, "b.xsd": wrong},
			nil, both, hint("sub/a.xsd", "5"), hint("sub/a.xsd", "2026-01-31")},
		{"up and down again", map[string]string{
			"sub/a.xsd":   open + `<xs:include schemaLocation="../other/m.xsd"/>` + end,
			"other/m.xsd": incl, "other/b.xsd": b, "sub/b.xsd": wrong, "b.xsd": wrong},
			nil, both, hint("sub/a.xsd", "5"), hint("sub/a.xsd", "2026-01-31")},
		{"included document includes the hinted one", map[string]string{
			"sub/a.xsd": open + `<xs:include schemaLocation="b.xsd"/><xs:element name="a"/>` + end,
			"sub/b.xsd": open + `<xs:include schemaLocation="a.xsd"/><xs:element name="b" type="xs:int"/>` + end},
			nil, both, hint("sub/a.xsd", "5"), hint("sub/a.xsd", "x")},
		{"redefine", map[string]string{
			"sub/a.xsd": open + `<xs:redefine schemaLocation="t.xsd"><xs:simpleType name="T"><xs:restriction base="T"><xs:maxInclusive value="9"/></xs:restriction></xs:simpleType></xs:redefine><xs:element name="b" type="T"/>` + end,
			"sub/t.xsd": replaceType(typeT, "int"), "t.xsd": replaceType(typeT, "decimal")},
			nil, both, hint("sub/a.xsd", "5"), hint("sub/a.xsd", "5.5")},
		{"override", map[string]string{
			"sub/a.xsd": open + `<xs:override schemaLocation="t.xsd"><xs:element name="z"/></xs:override><xs:element name="b" type="T"/>` + end,
			"sub/t.xsd": replaceType(typeT, "int"), "t.xsd": replaceType(typeT, "date")},
			nil, only11, hint("sub/a.xsd", "5"), hint("sub/a.xsd", "2026-01-31")},
		{"import", map[string]string{
			"sub/a.xsd": openN + `<xs:import schemaLocation="t.xsd"/><xs:element name="b" type="T"/>` + end,
			"sub/t.xsd": replaceType(typeT, "int"), "t.xsd": replaceType(typeT, "date")},
			nil, both,
			`<n:b xmlns:n="urn:n" ` + xsiAttr + ` xsi:schemaLocation="urn:n sub/a.xsd">5</n:b>`,
			`<n:b xmlns:n="urn:n" ` + xsiAttr + ` xsi:schemaLocation="urn:n sub/a.xsd">2026-01-31</n:b>`},
		// One text in two directories: the references are different ones.
		{"two hinted documents of one text", map[string]string{
			"y/a.xsd": openN + `<xs:include schemaLocation="b.xsd"/><xs:element name="r"/>` + end,
			"x/a.xsd": openN + `<xs:include schemaLocation="b.xsd"/><xs:element name="r"/>` + end,
			"y/b.xsd": openN + `<xs:element name="c"/>` + end,
			"x/b.xsd": openN + `<xs:element name="b" type="xs:int"/>` + end},
			nil, both,
			`<n:b xmlns:n="urn:n" ` + xsiAttr + ` xsi:schemaLocation="urn:n y/a.xsd urn:n x/a.xsd">5</n:b>`,
			`<n:b xmlns:n="urn:n" ` + xsiAttr + ` xsi:schemaLocation="urn:n y/a.xsd urn:n x/a.xsd">x</n:b>`},
		// The supplied text has no path, so its include finds nothing in
		// BaseDir; the hint says where the document lies.
		{"hint names the supplied document", map[string]string{
			"sub/a.xsd": open + `<xs:include schemaLocation="b.xsd"/><xs:element name="a"/>` + end, "sub/b.xsd": b},
			[]string{open + `<xs:include schemaLocation="b.xsd"/><xs:element name="a"/>` + end},
			both, hint("sub/a.xsd", "5"), hint("sub/a.xsd", "x")},
	} {
		dir := writeFiles(t, c.files)
		sets := map[string][]string{"no schemas": nil, "own": {own}}
		if c.schemas != nil {
			sets["supplied"] = c.schemas
		}
		for set, schemas := range sets {
			for _, ver := range c.versions {
				req := engine.ValidateRequest{Schemas: schemas, Version: ver, BaseDir: dir}
				schema, diags := engine.CompileSchema(req)
				if schema == nil {
					t.Fatalf("%s: %+v", c.name, diags)
				}
				for range 2 { // the compiled schema is not changed by a hint
					for inst, valid := range map[string]bool{c.good: true, c.bad: false, "<b>5</b>": false} {
						req.Instance = inst
						want := engine.Validate(req)
						if want.Valid != valid {
							t.Errorf("%s, %s, %s: Validate valid=%v %+v\n%s", c.name, set, ver, want.Valid, want.Diagnostics, inst)
						}
						if got := schema.Validate(engine.InstanceRequest{Instance: inst}); !sameResult(got, want) {
							t.Errorf("%s, %s, %s: Schema.Validate\n got %+v\nwant %+v\n%s", c.name, set, ver, got, want, inst)
						}
					}
				}
			}
		}
	}
}

func replaceType(text, typ string) string {
	return strings.Replace(text, "xs:TYPE", "xs:"+typ, 1)
}

// A supplied document has no path: BaseDir stays its base, also when a hinted
// document in another directory is added.
func TestSuppliedSchemaResolvesAgainstBaseDir(t *testing.T) {
	const open = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">`
	dir := writeFiles(t, map[string]string{
		"b.xsd":     open + `<xs:element name="b" type="xs:int"/></xs:schema>`,
		"sub/b.xsd": open + `<xs:element name="c" type="xs:int"/></xs:schema>`,
		"sub/a.xsd": open + `<xs:include schemaLocation="b.xsd"/></xs:schema>`,
	})
	// Its text is that of sub/a.xsd too.
	schemas := []string{open + `<xs:include schemaLocation="b.xsd"/></xs:schema>`}
	const hint = ` ` + xsiAttr + ` xsi:noNamespaceSchemaLocation="sub/a.xsd"`
	for _, ver := range []engine.XSDVersion{engine.XSD10, engine.XSD11} {
		for inst, valid := range map[string]bool{
			`<b>5</b>`: true, `<b` + hint + `>5</b>`: true, `<b` + hint + `>x</b>`: false,
			`<c>5</c>`: false, `<c` + hint + `>5</c>`: true, `<c` + hint + `>x</c>`: false,
		} {
			req := engine.ValidateRequest{Schemas: schemas, Version: ver, BaseDir: dir, Instance: inst}
			want := engine.Validate(req)
			if want.Valid != valid {
				t.Errorf("%s, %s: valid=%v %+v", ver, inst, want.Valid, want.Diagnostics)
			}
			schema, _ := engine.CompileSchema(req)
			if got := schema.Validate(engine.InstanceRequest{Instance: inst}); !sameResult(got, want) {
				t.Errorf("%s, %s:\n got %+v\nwant %+v", ver, inst, got, want)
			}
		}
	}
}

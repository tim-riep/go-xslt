package engine_test

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
	"github.com/tim-riep/go-xslt/xsd"
)

const xsiAttr = `xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"`

// The order schema of the differential test: an imported and an included
// document, identity constraints, ID/IDREF, a union, a list, enumerations,
// substitution groups, wildcards, defaults, xsi:type and nillable. ASSERTS
// marks where the 1.1 version has its assertions.
var orderFiles = map[string]string{
	"order.xsd": `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:o="urn:o" xmlns:c="urn:c" targetNamespace="urn:o" elementFormDefault="qualified">
  <xs:import namespace="urn:c" schemaLocation="common.xsd"/>
  <xs:include schemaLocation="sub/lines.xsd"/>
  <xs:element name="Order">
    <xs:complexType>
      <xs:sequence>
        <xs:element name="Date" type="xs:date"/>
        <xs:element name="Party" type="c:Party" maxOccurs="2"/>
        <xs:element name="Line" type="o:Line" maxOccurs="unbounded"/>
        <xs:element ref="o:Note" minOccurs="0" maxOccurs="3"/>
        <xs:any namespace="##other" processContents="lax" minOccurs="0" maxOccurs="2"/>
      </xs:sequence>
      <xs:attribute name="status" type="c:Status" default="open"/>
      <xs:attribute name="number" type="xs:positiveInteger" use="required"/>
      ASSERTS
    </xs:complexType>
    <xs:key name="lineKey"><xs:selector xpath="o:Line"/><xs:field xpath="@no"/></xs:key>
    <xs:keyref name="partOf" refer="o:lineKey"><xs:selector xpath="o:Line"/><xs:field xpath="@part-of"/></xs:keyref>
    <xs:unique name="partyId"><xs:selector xpath="o:Party"/><xs:field xpath="c:Name"/></xs:unique>
  </xs:element>
</xs:schema>`,
	"sub/lines.xsd": `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:o="urn:o" targetNamespace="urn:o" elementFormDefault="qualified">
  <xs:complexType name="Line">
    <xs:sequence>
      <xs:element name="Item"><xs:simpleType><xs:restriction base="xs:string"><xs:pattern value="[A-Z]{2}-\d+"/></xs:restriction></xs:simpleType></xs:element>
      <xs:element name="Quantity" type="xs:decimal" nillable="true"/>
      <xs:choice minOccurs="0"><xs:element name="Price" type="xs:decimal"/><xs:element name="Free" type="xs:boolean"/></xs:choice>
    </xs:sequence>
    <xs:attribute name="no" type="xs:int" use="required"/>
    <xs:attribute name="part-of" type="xs:int"/>
    <xs:attribute name="tags" type="xs:NMTOKENS"/>
  </xs:complexType>
  <xs:complexType name="PricedLine"><xs:complexContent><xs:extension base="o:Line">
    <xs:sequence><xs:element name="Tax" type="xs:decimal"/></xs:sequence></xs:extension></xs:complexContent></xs:complexType>
  <xs:element name="Note" type="xs:string"/>
  <xs:element name="Warning" type="xs:token" substitutionGroup="o:Note"/>
</xs:schema>`,
	"common.xsd": `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:c="urn:c" targetNamespace="urn:c" elementFormDefault="qualified">
  <xs:simpleType name="Status"><xs:union memberTypes="xs:int"><xs:simpleType><xs:restriction base="xs:token">
    <xs:enumeration value="open"/><xs:enumeration value="paid"/></xs:restriction></xs:simpleType></xs:union></xs:simpleType>
  <xs:complexType name="Party"><xs:sequence>
    <xs:element name="Name" type="xs:string"/><xs:element name="Mail" type="xs:anyURI" minOccurs="0"/></xs:sequence>
    <xs:attribute name="id" type="xs:ID"/><xs:attribute name="agent" type="xs:IDREF"/></xs:complexType>
  <xs:element name="Extra" type="xs:gYear"/>
</xs:schema>`,
	// Not part of the set: only an instance's hint brings it in.
	"hinted.xsd": `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:h" elementFormDefault="qualified">
  <xs:element name="Hinted" type="xs:int"/>
</xs:schema>`,
}

const orderAsserts = `<xs:assert test="count(o:Line) le 4 and sum(o:Line/o:Price) lt 100">
        <xs:annotation><xs:appinfo><m:message xmlns:m="https://github.com/tim-riep/go-xslt/xsd/messages" rule="R1" xml:lang="en">too much</m:message>
          <m:message xmlns:m="https://github.com/tim-riep/go-xslt/xsd/messages" rule="R1" xml:lang="de">zu viel</m:message></xs:appinfo></xs:annotation></xs:assert>
      <xs:assert test="every $l in o:Line satisfies $l/@no gt 0"/>`

const orderInstance = `<o:Order xmlns:o="urn:o" xmlns:c="urn:c" xmlns:h="urn:h" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" number="7" status="paid">
  <o:Date>2026-01-31</o:Date>
  <o:Party id="p1"><c:Name>Buyer</c:Name><c:Mail>mailto:a@example.org</c:Mail></o:Party>
  <o:Party id="p2" agent="p1"><c:Name>Seller</c:Name></o:Party>
  <o:Line no="1" tags="a b"><o:Item>AB-12</o:Item><o:Quantity>2</o:Quantity><o:Price>10.50</o:Price></o:Line>
  <o:Line no="2" part-of="1"><o:Item>CD-1</o:Item><o:Quantity xsi:nil="true"/><o:Free>true</o:Free></o:Line>
  <o:Line no="3" xsi:type="o:PricedLine"><o:Item>EF-3</o:Item><o:Quantity>1</o:Quantity><o:Price>40</o:Price><o:Tax>1</o:Tax></o:Line>
  <o:Note>first</o:Note>
  <o:Warning>second</o:Warning>
  <c:Extra>2026</c:Extra>
  <h:Hinted>5</h:Hinted>
</o:Order>`

func writeOrderFiles(t testing.TB, asserts string) (dir string, schemas []string) {
	t.Helper()
	dir = t.TempDir()
	for name, text := range orderFiles {
		text = strings.Replace(text, "ASSERTS", asserts, 1)
		if name == "order.xsd" {
			schemas = []string{text}
		}
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir, schemas
}

// orderInstances is the valid order and n variants of it, each with one to
// three pieces taken out, doubled, exchanged or given another value. The seed
// is fixed: every run has the same ones.
func orderInstances(n int) []string {
	out := []string{orderInstance, "", "<o:Order", `<other/>`}
	hints := []string{
		`xsi:schemaLocation="urn:h hinted.xsd" `,                      // adds a schema
		`xsi:schemaLocation="urn:o order.xsd urn:c common.xsd" `,      // names the compiled set
		`xsi:schemaLocation="urn:h hinted.xsd urn:c common.xsd" `,     // both
		`xsi:schemaLocation="urn:h missing.xsd urn:o ../order.xsd" `,  // neither can be read
		`xsi:noNamespaceSchemaLocation="hinted.xsd" agent="nowhere" `, // and an error besides
	}
	pieces := []string{` status="paid"`, ` number="7"`, ` id="p1"`, ` agent="p1"`, ` no="2"`, ` part-of="1"`, ` tags="a b"`,
		` xsi:type="o:PricedLine"`, ` xsi:nil="true"`, `<o:Date>2026-01-31</o:Date>`, `<o:Item>AB-12</o:Item>`,
		`<o:Quantity>2</o:Quantity>`, `<o:Price>10.50</o:Price>`, `<o:Free>true</o:Free>`, `<o:Tax>1</o:Tax>`,
		`<o:Party id="p2" agent="p1"><c:Name>Seller</c:Name></o:Party>`, `<c:Name>Buyer</c:Name>`, `<o:Note>first</o:Note>`,
		`<o:Warning>second</o:Warning>`, `<c:Extra>2026</c:Extra>`, `<h:Hinted>5</h:Hinted>`}
	values := []string{"paid", "7", "p1", "2", "2026-01-31", "AB-12", "10.50", "40", "true", "Seller", "2026", "5"}
	news := []string{"", "x", "1", "-3", "99", "p2", "Buyer", "2026-02-30", " 3 "}
	rnd := rand.New(rand.NewSource(65))
	for range n {
		s := orderInstance
		if rnd.Intn(4) == 0 {
			s = strings.Replace(s, "number=", hints[rnd.Intn(len(hints))]+"number=", 1)
		}
		for range 1 + rnd.Intn(3) {
			p := pieces[rnd.Intn(len(pieces))]
			switch rnd.Intn(4) {
			case 0:
				s = strings.Replace(s, p, "", 1)
			case 1:
				if p[0] == '<' {
					s = strings.Replace(s, p, p+p, 1)
				}
			case 2:
				if q := pieces[rnd.Intn(len(pieces))]; p[0] == '<' && q[0] == '<' {
					s = strings.Replace(s, p, q, 1)
				}
			case 3:
				v := values[rnd.Intn(len(values))]
				w := news[rnd.Intn(len(news))]
				s = strings.Replace(s, ">"+v+"<", ">"+w+"<", 1)
				s = strings.Replace(s, `"`+v+`"`, `"`+w+`"`, 1)
			}
		}
		out = append(out, s)
	}
	return out
}

func sameResult(a, b engine.ValidateResult) bool {
	return a.Valid == b.Valid && reflect.DeepEqual(a.Diagnostics, b.Diagnostics)
}

// One compiled Schema, used by many goroutines at once and by each for every
// instance in another order, gives exactly what engine.Validate gives. Run
// with -race.
func TestCompiledSchemaMatchesValidate(t *testing.T) {
	for _, c := range []struct {
		ver     engine.XSDVersion
		asserts string
	}{{"", ""}, {engine.XSD10, ""}, {engine.XSD11, ""}, {engine.XSD11, orderAsserts}} {
		dir, schemas := writeOrderFiles(t, c.asserts)
		schema, diags := engine.CompileSchema(engine.ValidateRequest{Schemas: schemas, BaseDir: dir, Version: c.ver})
		if schema == nil {
			t.Fatalf("%+v", diags)
		}
		insts := orderInstances(250)
		reqs := make([]engine.InstanceRequest, len(insts))
		want := make([]engine.ValidateResult, len(insts))
		valid := 0
		for i, inst := range insts {
			reqs[i] = engine.InstanceRequest{Instance: inst, Language: []string{"", "de", "en", "fr"}[i%4], MaxErrors: []int{0, 0, 1, 2}[i/4%4]}
			want[i] = engine.Validate(engine.ValidateRequest{Schemas: schemas, Instance: inst, BaseDir: dir, Version: c.ver,
				Language: reqs[i].Language, MaxErrors: reqs[i].MaxErrors})
			if want[i].Valid {
				valid++
			}
		}
		if !want[0].Valid || valid < 10 || valid > len(insts)/2 {
			t.Fatalf("XSD %q: %d of %d instances valid (the first: %+v): not the mixture this test needs", c.ver, valid, len(insts), want[0])
		}
		var wg sync.WaitGroup
		for g := range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for _, i := range rand.New(rand.NewSource(int64(g))).Perm(len(insts)) {
					if got := schema.Validate(reqs[i]); !sameResult(got, want[i]) {
						t.Errorf("XSD %q, instance %d:\n got %+v\nwant %+v\n%s", c.ver, i, got, want[i], insts[i])
						return
					}
				}
			}()
		}
		wg.Wait()
	}
}

// The compiled set is what CompileSchema read: files changed or removed since
// have no effect, not even on an instance whose hints make a merge necessary.
func TestCompiledSchemaDoesNotReadFilesAgain(t *testing.T) {
	dir, schemas := writeOrderFiles(t, "")
	schema, diags := engine.CompileSchema(engine.ValidateRequest{Schemas: schemas, BaseDir: dir})
	if schema == nil {
		t.Fatalf("%+v", diags)
	}
	insts := orderInstances(80)
	want := make([]engine.ValidateResult, len(insts))
	for i, inst := range insts {
		want[i] = schema.Validate(engine.InstanceRequest{Instance: inst})
	}
	if err := os.Remove(filepath.Join(dir, "common.xsd")); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"order.xsd", "sub/lines.xsd"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(`<broken`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i, inst := range insts {
		if got := schema.Validate(engine.InstanceRequest{Instance: inst}); !sameResult(got, want[i]) {
			t.Errorf("instance %d after the files changed:\n got %+v\nwant %+v\n%s", i, got, want[i], inst)
		}
	}
	// Control: compiling again does notice.
	if s, _ := engine.CompileSchema(engine.ValidateRequest{Schemas: schemas, BaseDir: dir}); s != nil {
		t.Error("control: the changed files compile")
	}
}

// A hinted schema serves the instance that names it and no other.
func TestHintsDoNotChangeCompiledSchema(t *testing.T) {
	dir, schemas := writeOrderFiles(t, "")
	schema, _ := engine.CompileSchema(engine.ValidateRequest{Schemas: schemas, BaseDir: dir})
	plain := strings.Replace(orderInstance, "<h:Hinted>5<", "<h:Hinted>x<", 1)
	hinted := strings.Replace(plain, "number=", `xsi:schemaLocation="urn:h hinted.xsd" number=`, 1)
	for round := range 3 {
		// The lax wildcard admits an element without a declaration.
		if r := schema.Validate(engine.InstanceRequest{Instance: plain}); !r.Valid {
			t.Errorf("round %d, no hint: %+v", round, r.Diagnostics)
		}
		if r := schema.Validate(engine.InstanceRequest{Instance: hinted}); r.Valid {
			t.Errorf("round %d: the hinted declaration was not used", round)
		}
	}
	// A hinted file is not part of the compiled schema: it is read each time.
	if err := os.WriteFile(filepath.Join(dir, "hinted.xsd"), []byte(strings.Replace(orderFiles["hinted.xsd"], "xs:int", "xs:string", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := schema.Validate(engine.InstanceRequest{Instance: hinted}); !r.Valid {
		t.Errorf("the hinted file's new content was not used: %+v", r.Diagnostics)
	}
}

// Without schemas the hints alone govern the instance, as in engine.Validate.
func TestCompiledEmptySchemaSet(t *testing.T) {
	dir, _ := writeOrderFiles(t, "")
	req := engine.ValidateRequest{BaseDir: dir}
	schema, diags := engine.CompileSchema(req)
	if schema == nil {
		t.Fatalf("%+v", diags)
	}
	for _, c := range []struct {
		inst  string
		valid bool
	}{
		{`<h:Hinted xmlns:h="urn:h" ` + xsiAttr + ` xsi:schemaLocation="urn:h hinted.xsd">5</h:Hinted>`, true},
		{`<h:Hinted xmlns:h="urn:h" ` + xsiAttr + ` xsi:schemaLocation="urn:h hinted.xsd">x</h:Hinted>`, false},
		{`<h:Hinted xmlns:h="urn:h">5</h:Hinted>`, false},
		{`<a ` + xsiAttr + ` xmlns:xs="http://www.w3.org/2001/XMLSchema" xsi:type="xs:date">2005-01-01</a>`, true},
	} {
		req.Instance = c.inst
		want := engine.Validate(req)
		if got := schema.Validate(engine.InstanceRequest{Instance: c.inst}); got.Valid != c.valid || !sameResult(got, want) {
			t.Errorf("%s\n got %+v\nwant %+v", c.inst, got, want)
		}
	}
}

// What a hinted schema document refers to is read behind the file check too,
// like the document itself (it was not before CompileSchema existed).
func TestHintedSchemasAreLimited(t *testing.T) {
	project, outside := fileLayout(t)
	if err := os.WriteFile(filepath.Join(project, "in.xsd"), []byte(`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">
  <xs:include schemaLocation="../outside/lib.xsd"/></xs:schema>`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Resolved against the hinted document's own directory.
	if err := os.MkdirAll(filepath.Join(project, "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "deep", "in.xsd"), []byte(`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">
  <xs:include schemaLocation="../../outside/lib.xsd"/></xs:schema>`), 0o644); err != nil {
		t.Fatal(err)
	}
	own := `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="own"/></xs:schema>`
	for _, schemas := range [][]string{nil, {own}} {
		for _, loc := range []string{"in.xsd", "deep/in.xsd", "../outside/lib.xsd"} {
			inst := `<secret ` + xsiAttr + ` xsi:noNamespaceSchemaLocation="` + loc + `"/>`
			for _, allowed := range []bool{false, true} {
				req := engine.ValidateRequest{Schemas: schemas, Instance: inst, BaseDir: project}
				if allowed { // the control: the same instance is valid then
					req.Security.AllowedDirs = []string{outside}
				}
				if r := engine.Validate(req); r.Valid != allowed {
					t.Errorf("Validate, %d schemas, %s, allowed %v: valid=%v %+v", len(schemas), loc, allowed, r.Valid, r.Diagnostics)
				}
				schema, diags := engine.CompileSchema(req)
				if schema == nil {
					t.Fatalf("%+v", diags)
				}
				if r := schema.Validate(engine.InstanceRequest{Instance: inst}); r.Valid != allowed {
					t.Errorf("Schema.Validate, %d schemas, %s, allowed %v: valid=%v %+v", len(schemas), loc, allowed, r.Valid, r.Diagnostics)
				}
			}
		}
	}
}

func TestCompiledSchemaContext(t *testing.T) {
	schema, _ := engine.CompileSchema(engine.ValidateRequest{Schemas: []string{
		`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="r"><xs:complexType><xs:sequence><xs:element name="i" type="xs:int" maxOccurs="unbounded"/></xs:sequence></xs:complexType></xs:element></xs:schema>`}})
	inst := "<r>" + strings.Repeat("<i>1</i>", 5000) + "</r>"
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := schema.ValidateContext(ctx, engine.InstanceRequest{Instance: inst})
	if r.Valid || len(r.Diagnostics) != 1 || !strings.Contains(r.Diagnostics[0].Message, context.Canceled.Error()) {
		t.Errorf("cancelled: %+v", r)
	}
	// The cancelled run leaves nothing behind.
	if r := schema.ValidateContext(context.Background(), engine.InstanceRequest{Instance: inst}); !r.Valid {
		t.Errorf("afterwards: %+v", r.Diagnostics)
	}
}

func TestCompileSchemaErrors(t *testing.T) {
	bad := "<xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\">\n  <xs:element name=\"a\">\n    <xs:bogus/>\n  </xs:element>\n</xs:schema>"
	schema, diags := engine.CompileSchema(engine.ValidateRequest{Schemas: []string{bad}, Instance: "<a/>"})
	if schema != nil || len(diags) != 1 {
		t.Fatalf("got %v %+v", schema, diags)
	}
	d := diags[0]
	if d.Phase != "compile" || d.Severity != engine.SeverityError || d.Line != 3 || d.Col != 5 {
		t.Errorf("got %+v", d)
	}
	// engine.Validate says the same, with the position in the text.
	r := engine.Validate(engine.ValidateRequest{Schemas: []string{bad}, Instance: "<a/>"})
	if want := fmt.Sprintf("schema line %d, column %d: %s", d.Line, d.Col, d.Message); len(r.Diagnostics) != 1 || r.Diagnostics[0].Message != want || r.Diagnostics[0].Code != d.Code {
		t.Errorf("got %+v, want %s", r.Diagnostics, want)
	}
	// An error in an included document says which one it is in.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "types.xsd"), []byte("<xs:schema xmlns:xs=\"http://www.w3.org/2001/XMLSchema\">\n<xs:element name=\"b\" type=\"xs:none\"/></xs:schema>"), 0o600); err != nil {
		t.Fatal(err)
	}
	set := engine.ValidateRequest{BaseDir: dir, Instance: "<b/>", Schemas: []string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="types.xsd"/></xs:schema>`}}
	if _, m := engine.CompileSchema(set); len(m) != 1 || m[0].Document != "types.xsd" || m[0].Line != 2 || m[0].Col != 1 || m[0].Code != "src-resolve" {
		t.Errorf("included document: %+v", m)
	}
	if r := engine.Validate(set); len(r.Diagnostics) != 1 || !strings.HasPrefix(r.Diagnostics[0].Message, "schema types.xsd line 2, column 1: ") || r.Diagnostics[0].Document != "types.xsd" {
		t.Errorf("included document: %+v", r.Diagnostics)
	}
	// And so does the component model's Compile.
	if _, m := xsd.Compile(xsd.Request{Schemas: []string{bad}}); len(m) != 1 || m[0] != d {
		t.Errorf("xsd.Compile: got %+v, want %+v", m, d)
	}
	// A Schema that did not compile, used anyway, is an error and no panic.
	if r := schema.Validate(engine.InstanceRequest{Instance: "<a/>"}); r.Valid || len(r.Diagnostics) != 1 {
		t.Errorf("nil Schema: %+v", r)
	}
}

// BenchmarkValidateManyInstances compares compiling the schema for each
// document with one compiled Schema.
func BenchmarkValidateManyInstances(b *testing.B) {
	dir, schemas := writeOrderFiles(b, orderAsserts)
	req := engine.ValidateRequest{Schemas: schemas, Instance: orderInstance, BaseDir: dir, Version: engine.XSD11}
	b.Run("Validate", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if r := engine.Validate(req); !r.Valid {
				b.Fatal(r.Diagnostics)
			}
		}
	})
	b.Run("CompiledSchema", func(b *testing.B) {
		schema, diags := engine.CompileSchema(req)
		if schema == nil {
			b.Fatal(diags)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if r := schema.Validate(engine.InstanceRequest{Instance: orderInstance}); !r.Valid {
				b.Fatal(r.Diagnostics)
			}
		}
	})
}

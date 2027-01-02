package engine_test

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/tim-riep/go-xslt/engine"
	"github.com/tim-riep/go-xslt/xsd"
)

const fsXSL = `<xsl:stylesheet xmlns:xsl="http://www.w3.org/1999/XSL/Transform" version="3.0"><xsl:output method="text"/>`

func fsTemplate(decls, value string) string {
	return fsXSL + decls + `<xsl:template match="/"><xsl:value-of select="` + value + `"/></xsl:template></xsl:stylesheet>`
}

func mapFS(files map[string]string) fstest.MapFS {
	m := fstest.MapFS{}
	for name, text := range files {
		m[name] = &fstest.MapFile{Data: []byte(text)}
	}
	return m
}

func virtualFiles() fstest.MapFS {
	return mapFS(map[string]string{
		"jobs/42/lib/m.xsl":   fsXSL + `<xsl:variable name="s" static="yes" select="doc('d.xml')/d/string()"/><xsl:variable name="v" select="'module'"/></xsl:stylesheet>`,
		"jobs/42/lib/d.xml":   `<d>beside</d>`,
		"jobs/42/d.xml":       `<d>data</d>`,
		"jobs/42/a b.txt":     `text`,
		"jobs/42/c/1.xml":     `<d>1</d>`,
		"jobs/42/c/2.xml":     `<d>2</d>`,
		"jobs/42/e.ent":       `<b>entity</b>`,
		"jobs/42/a.dtd":       `<!ENTITY e SYSTEM "e.ent"><!ATTLIST a k CDATA "default">`,
		"jobs/42/p.xsl":       `<xsl:package name="urn:p" package-version="1.0" version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:p="urn:p"><xsl:function name="p:f" visibility="public"><xsl:sequence select="'package'"/></xsl:function></xsl:package>`,
		"jobs/42/s.xsd":       `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="t/t.xsd"/><xs:element name="n" type="T"/></xs:schema>`,
		"jobs/42/t/t.xsd":     `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:simpleType name="T"><xs:restriction base="xs:integer"/></xs:simpleType></xs:schema>`,
		"shared/d.xml":        `<d>shared</d>`,
		"shared/cat/c.xml":    `<catalog xmlns="urn:oasis:names:tc:entity:xmlns:xml:catalog"><uri name="urn:doc" uri="../cata.xml"/></catalog>`,
		"shared/cata.xml":     `<d>catalog</d>`,
		"secret/d.xml":        `<d>secret</d>`,
		"jobs/42/nested.xsl":  fsTemplate("", "doc('d.xml')"),
		"jobs/42/stream.xml":  `<r><i>1</i><i>2</i></r>`,
		"jobs/42/replace.xml": `<d>old</d>`,
	})
}

// Every way in reads the file system of the request, by every form of a reference, and
// BaseDir and AllowedDirs limit it.
func TestFileSystem(t *testing.T) {
	files := virtualFiles()
	for _, base := range []string{"jobs/42", "/jobs/42", "/jobs/42/", "jobs/x/../42"} {
		sec := engine.Security{FileSystem: files, AllowedDirs: []string{"shared"}, Catalogs: []string{"shared/cat/c.xml"}}
		for _, c := range []struct{ name, decls, value, want string }{
			{"import", `<xsl:import href="lib/m.xsl"/>`, `$v, $s`, "module beside"},
			{"use-when", `<xsl:variable name="x" select="1" use-when="doc('d.xml')/d = 'data'"/>`, `$x`, "1"},
			{"doc", ``, `doc('d.xml'), doc('/jobs/42/d.xml'), doc('file:///jobs/42/d.xml'), doc('../../shared/d.xml'), doc-available('no.xml')`, "data data data shared false"},
			{"doc is one node", ``, `doc('d.xml') is doc('/jobs/42/lib/../d.xml')`, "true"},
			{"text", ``, `unparsed-text('a%20b.txt'), unparsed-text('/jobs/42/a%20b.txt')`, "text text"},
			{"collection", ``, `sort(collection('c?select=*.xml')/d/string())`, "1 2"},
			{"catalog", ``, `doc('urn:doc')`, "catalog"},
			{"outside", ``, `doc-available('/secret/d.xml'), doc-available('../../secret/d.xml'), unparsed-text-available('file:///secret/d.xml')`, "false false false"},
			{"nested", ``, `transform(map{'stylesheet-location':'nested.xsl','source-node':/,'delivery-format':'serialized'})?output`, "data"},
			{"streamed", `<xsl:template name="t"><xsl:source-document streamable="yes" href="stream.xml"><xsl:value-of select="sum(r/i/number())"/></xsl:source-document></xsl:template><xsl:variable name="st"><xsl:call-template name="t"/></xsl:variable>`, `$st`, "3"},
			{"package", `<xsl:use-package name="urn:p" xmlns:p="urn:p"/>`, `Q{urn:p}f()`, "package"},
			{"schema", `<xsl:import-schema schema-location="s.xsd"/><xsl:variable name="n"><n xsl:validation="strict">7</n></xsl:variable>`, `data($n/n) + 1`, "8"},
		} {
			req := engine.Request{BaseDir: base, Security: sec, Source: "<a/>", Stylesheet: fsTemplate(c.decls, c.value),
				Packages: []engine.Package{{Path: "jobs/42/p.xsl"}}, Features: engine.Features{SchemaAware: c.name == "schema"}}
			if res := engine.Transform(req); res.Output != c.want || res.HasErrors() {
				t.Errorf("%s, base %s: %q %v", c.name, base, res.Output, res.Diagnostics)
			}
			var w bytes.Buffer
			if res := engine.TransformTo(&w, req); w.String() != c.want {
				t.Errorf("%s to a writer, base %s: %q %v", c.name, base, w.String(), res.Diagnostics)
			}
			sheet, d := engine.Compile(req)
			if sheet == nil {
				t.Errorf("%s: %v", c.name, d)
				continue
			}
			for _, run := range []engine.Security{sec, {AllowedDirs: sec.AllowedDirs, Catalogs: sec.Catalogs}} {
				if res := sheet.Transform(engine.TransformRequest{Source: "<a/>", Security: run}); res.Output != c.want {
					t.Errorf("%s compiled, base %s: %q %v", c.name, base, res.Output, res.Diagnostics)
				}
			}
		}
		for expr, want := range map[string]string{"string(doc('d.xml'))": "data", "unparsed-text('/jobs/42/a%20b.txt')": "text", "doc-available('/secret/d.xml')": "false", "string(doc('urn:doc'))": "catalog"} {
			if res := engine.EvalXPath(engine.XPathRequest{Expression: expr, BaseDir: base, Security: sec}); res.Value != want {
				t.Errorf("%s, base %s: %q %v", expr, base, res.Value, res.Diagnostics)
			}
		}
		for inst, valid := range map[string]bool{"<n>1</n>": true, "<n>x</n>": false} {
			schema := []string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:include schemaLocation="s.xsd"/></xs:schema>`}
			if v := engine.Validate(engine.ValidateRequest{Schemas: schema, Instance: inst, BaseDir: base, Security: sec}); v.Valid != valid {
				t.Errorf("xs:include, base %s, %s: %v", base, inst, v.Diagnostics)
			}
			hint := strings.Replace(inst, "<n>", `<n xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:noNamespaceSchemaLocation="s.xsd">`, 1)
			if v := engine.Validate(engine.ValidateRequest{Instance: hint, BaseDir: base, Security: sec}); v.Valid != valid {
				t.Errorf("a hint, base %s, %s: %v", base, inst, v.Diagnostics)
			}
			if s, d := xsd.Compile(xsd.Request{Schemas: schema, BaseDir: base, Security: sec}); s == nil {
				t.Errorf("the component model: %v", d)
			}
		}
		doc, d := engine.ParseDocument(engine.DocumentRequest{Source: `<!DOCTYPE a SYSTEM "a.dtd"><a>&e;</a>`, BaseDir: base, Security: sec})
		if doc == nil {
			t.Fatal(d)
		}
		sheet, _ := engine.Compile(engine.Request{Stylesheet: fsTemplate("", "a, a/@k"), BaseDir: base, Security: sec})
		if res := sheet.Transform(engine.TransformRequest{Document: doc}); res.Output != "entity default" {
			t.Errorf("a DTD: %q %v", res.Output, res.Diagnostics)
		}
	}
}

// Without a BaseDir the file system is all there is to read; the files of the operating
// system are never read, neither by the compile nor by a run that names no file system.
func TestFileSystemIsAllThereIs(t *testing.T) {
	real := t.TempDir()
	if err := os.WriteFile(filepath.Join(real, "real.xml"), []byte("<d>real</d>"), 0o600); err != nil {
		t.Fatal(err)
	}
	name := filepath.ToSlash(real) + "/real.xml"
	if !strings.HasPrefix(name, "/") {
		name = "/" + name
	}
	sheet := fsTemplate("", `doc-available('/secret/d.xml'), doc-available('file://`+name+`'), static-base-uri() => replace('/[A-Z]:', '')`)
	want := "true false file:///"
	for _, sec := range []engine.Security{{FileSystem: virtualFiles()}, {FileSystem: virtualFiles(), AllowAllFiles: true}} {
		if res := engine.Transform(engine.Request{Stylesheet: sheet, Source: "<a/>", Security: sec}); res.Output != want {
			t.Errorf("%q %v", res.Output, res.Diagnostics)
		}
		compiled, d := engine.Compile(engine.Request{Stylesheet: sheet, Security: sec})
		if compiled == nil {
			t.Fatal(d)
		}
		for _, run := range []engine.Security{{}, {AllowAllFiles: true}, {AllowedDirs: []string{real}}} {
			if res := compiled.Transform(engine.TransformRequest{Source: "<a/>", Security: run}); res.Output != want {
				t.Errorf("a run with %+v: %q %v", run, res.Output, res.Diagnostics)
			}
		}
		if res := engine.EvalXPath(engine.XPathRequest{Expression: "doc-available('file://" + name + "'), string(doc('secret/d.xml'))", Security: sec}); len(res.Items) != 2 || res.Items[0].Value != "false" || res.Items[1].Value != "secret" {
			t.Errorf("%+v", res)
		}
	}
	// A control: the file is there.
	if res := engine.Transform(engine.Request{Stylesheet: sheet, Source: "<a/>", BaseDir: real}); !strings.HasPrefix(res.Output, "false true") {
		t.Errorf("the control: %q %v", res.Output, res.Diagnostics)
	}
}

// A source and a stylesheet named by a path of the file system.
func TestFileSystemPlaces(t *testing.T) {
	for _, uri := range []string{"jobs/42/in.xml", "/jobs/42/in.xml"} {
		res := engine.Transform(engine.Request{Security: engine.Security{FileSystem: virtualFiles()}, SourceURI: uri, StylesheetURI: "jobs/42/lib/x.xsl",
			Source:     `<!DOCTYPE a [<!ENTITY e SYSTEM "e.ent">]><a>&e;</a>`,
			Stylesheet: fsTemplate("", `a, doc('d.xml'), doc(resolve-uri('d.xml', document-uri(/)))`)})
		if res.Output != "entity beside data" {
			t.Errorf("%s: %q %v", uri, res.Output, res.Diagnostics)
		}
	}
}

// What a file held is not remembered: a file system need not say when one has changed,
// and another one may have another file of that name.
func TestFileSystemChanges(t *testing.T) {
	files := virtualFiles()
	sheet, d := engine.Compile(engine.Request{Stylesheet: fsTemplate("", `doc('replace.xml'), transform(map{'stylesheet-location':'nested.xsl','source-node':/,'delivery-format':'serialized'})?output`), BaseDir: "jobs/42", Security: engine.Security{FileSystem: files}})
	if sheet == nil {
		t.Fatal(d)
	}
	run := func(fsys fs.FS, want string) {
		t.Helper()
		if res := sheet.Transform(engine.TransformRequest{Source: "<a/>", Security: engine.Security{FileSystem: fsys}}); res.Output != want {
			t.Errorf("%q, want %q: %v", res.Output, want, res.Diagnostics)
		}
	}
	for range 3 {
		run(files, "old data")
	}
	files["jobs/42/replace.xml"] = &fstest.MapFile{Data: []byte(`<d>new</d>`)}
	files["jobs/42/nested.xsl"] = &fstest.MapFile{Data: []byte(fsTemplate("", "'got'"))}
	run(files, "new got")
	other := virtualFiles()
	other["jobs/42/replace.xml"] = &fstest.MapFile{Data: []byte(`<d>odd</d>`)}
	run(other, "odd data")
	run(files, "new got")
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				run(files, "new got")
			} else {
				run(other, "odd data")
			}
		}()
	}
	wg.Wait()
}

// reusedBytes is a file system that gives every file in the same array.
type reusedBytes struct {
	fs.FS
	buf []byte
}

func (r *reusedBytes) ReadFile(name string) ([]byte, error) {
	b, err := fs.ReadFile(r.FS, name)
	r.buf = append(r.buf[:0], b...)
	return r.buf, err
}

func TestFileSystemKinds(t *testing.T) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, text := range map[string]string{"x/d.xml": "<d>one</d>", "x/e.xml": "<d>two</d>"} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, archive); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for i, fsys := range []fs.FS{archive, root.FS(), os.DirFS(dir), &reusedBytes{FS: archive}} {
		res := engine.Transform(engine.Request{Stylesheet: fsTemplate("", `doc('d.xml'), doc('e.xml'), count(collection('.'))`), Source: "<a/>", BaseDir: "x", Security: engine.Security{FileSystem: fsys}})
		if res.Output != "one two 2" {
			t.Errorf("file system %d: %q %v", i, res.Output, res.Diagnostics)
		}
	}
}

// fn:parse-xml reads the files its text names only if the host allows it, and then under
// the same limits as everything else (F&O 3.1 §14.7.1).
func TestParseXMLEntities(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base")
	for name, text := range map[string]string{"base/e.ent": "<b>entity</b>", "base/a.dtd": `<!ENTITY e SYSTEM "e.ent"><!ATTLIST a k CDATA "default">`, "base/sub/e.ent": "<b>sub</b>", "secret.ent": "secret"} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	virtual := mapFS(map[string]string{"base/e.ent": "<b>entity</b>", "base/a.dtd": `<!ENTITY e SYSTEM "e.ent"><!ATTLIST a k CDATA "default">`, "base/sub/e.ent": "<b>sub</b>", "secret.ent": "secret"})
	entity := func(system string) string { return `<!DOCTYPE a [<!ENTITY e SYSTEM "` + system + `">]><a>&e;</a>` }
	for _, sec := range []engine.Security{{}, {FileSystem: virtual}} {
		base := base
		if sec.FileSystem != nil {
			base = "base"
		}
		on := sec
		on.AllowParseXMLEntities = true
		for _, c := range []struct{ name, text, off, on string }{
			{"entity", entity("e.ent"), "", "entity"},
			{"DTD", `<!DOCTYPE a SYSTEM "a.dtd"><a>x</a>`, "x", "x default"},
			{"DTD that is not there", `<!DOCTYPE a SYSTEM "none.dtd"><a>x</a>`, "x", "x"},
			{"entity of the DTD", `<!DOCTYPE a SYSTEM "a.dtd"><a>&e;</a>`, "", "entity default"},
			{"outside", entity("../secret.ent"), "", ""},
			{"network", entity("http://example.org/e.ent"), "", ""},
			{"no DTD", `<a>x</a>`, "x", "x"},
			{"internal", `<!DOCTYPE a [<!ENTITY e "i">]><a>&e;</a>`, "i", "i"},
		} {
			for _, way := range []struct {
				sec  engine.Security
				want string
			}{{sec, c.off}, {on, c.on}} {
				check := func(how, got string, ds []engine.Diagnostic) {
					t.Helper()
					if got != way.want || way.want == "" && (len(ds) == 0 || ds[0].Code != "FODC0006") {
						t.Errorf("%s, %s, allowed %v: %q %v", c.name, how, way.sec.AllowParseXMLEntities, got, ds)
					}
				}
				source := "<s><![CDATA[" + c.text + "]]></s>"
				res := engine.Transform(engine.Request{BaseDir: base, Security: way.sec, Source: source, Stylesheet: fsTemplate("", `parse-xml(s)/a/(., @k)`)})
				check("XSLT", res.Output, res.Diagnostics)
				x := engine.EvalXPath(engine.XPathRequest{BaseDir: base, Security: way.sec, Source: source, Expression: `string-join(parse-xml(s)/a/(., @k), ' ')`})
				check("XPath", x.Value, x.Diagnostics)
			}
		}
		// The base is the static base URI, and the node says so.
		res := engine.Transform(engine.Request{BaseDir: base, Security: on, Source: "<s><![CDATA[" + entity("e.ent") + "]]></s>",
			Stylesheet: fsXSL + `<xsl:template match="/"><xsl:value-of xml:base="sub/" select="parse-xml(s), base-uri(parse-xml(s)) = static-base-uri()"/></xsl:template></xsl:stylesheet>`})
		if res.Output != "sub true" {
			t.Errorf("xml:base: %q %v", res.Output, res.Diagnostics)
		}
		// Without a directory there is nothing to read.
		if sec.FileSystem == nil {
			if res := engine.Transform(engine.Request{Security: on, Source: "<s><![CDATA[" + entity(filepath.ToSlash(filepath.Join(base, "e.ent"))) + "]]></s>", Stylesheet: fsTemplate("", `parse-xml(s)`)}); !res.HasErrors() {
				t.Errorf("without a BaseDir: %q", res.Output)
			}
		}
	}
}

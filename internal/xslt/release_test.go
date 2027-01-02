package xslt

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"weak"
)

// A stylesheet nobody holds any more is collected, whatever it was made of
// and however it was run: a service that compiles for every request must not
// grow with their number.
func TestDiscardedStylesheetsAreCollected(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "in.xml"), []byte(`<r><i n="1"/><i n="2"/></r>`), 0o644); err != nil {
		t.Fatal(err)
	}
	const head = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:f="f" xmlns:xs="http://www.w3.org/2001/XMLSchema">`
	for name, body := range map[string]string{
		"plain":        `<xsl:template match="/"><a><xsl:next-match/></a></xsl:template>`,
		"accumulator":  `<xsl:accumulator name="a" initial-value="0"><xsl:accumulator-rule match="i" select="$value + 1"/></xsl:accumulator><xsl:mode use-accumulators="a"/><xsl:template match="/"><xsl:value-of select="accumulator-after('a')"/></xsl:template>`,
		"streamed":     `<xsl:template match="/"><xsl:source-document href="in.xml" streamable="yes"><xsl:for-each select="r/i"><xsl:value-of select="@n"/></xsl:for-each></xsl:source-document></xsl:template>`,
		"streamedMode": `<xsl:mode streamable="yes"/><xsl:template match="i"><xsl:value-of select="@n"/></xsl:template>`,
		"functions":    `<xsl:key name="k" match="i" use="@n"/><xsl:function name="f:x" cache="yes"><xsl:param name="p" as="xs:integer*"/><xsl:sequence select="sum($p)"/></xsl:function><xsl:template match="/"><xsl:value-of select="f:x(1 to 9), key('k', '1')/@n, sort((3, 1), (), function($x) {-$x}), matches('a', '[a-c]')"/></xsl:template>`,
		"evaluate":     `<xsl:template match="/"><xsl:evaluate xpath="'count(//i)'" context-item="."/><xsl:number value="3" format="i"/><xsl:for-each-group select="r/i" group-by="@n"><xsl:sort select="@n"/><xsl:copy-of select="current-group()"/></xsl:for-each-group></xsl:template>`,
	} {
		refs := make([]weak.Pointer[Stylesheet], 20)
		for i := range refs {
			ss, err := CompileFrom(head+body+`</xsl:stylesheet>`, dir)
			if err != nil {
				t.Fatal(name, err)
			}
			if _, err := ss.TransformFull(`<r><i n="1"/><i n="2"/></r>`, nil, dir); err != nil {
				t.Fatal(name, err)
			}
			refs[i] = weak.Make(ss)
		}
		held := 0
		for range 50 { // cleanups run on a goroutine of their own
			runtime.GC()
			held = 0
			for _, r := range refs {
				if r.Value() != nil {
					held++
				}
			}
			if held <= 1 { // (the last one may still be in a register)
				break
			}
		}
		if held > 1 {
			t.Errorf("%s: %d of %d discarded stylesheets are still held", name, held, len(refs))
		}
	}
}

func TestStampedCachesSeeChangedFiles(t *testing.T) {
	p := filepath.Join(t.TempDir(), "p.xsl")
	write := func(name string) {
		if err := os.WriteFile(p, []byte(`<xsl:package name="`+name+`" package-version="1.0" version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"/>`), 0o644); err != nil {
			t.Fatal(err)
		}
		at := time.Unix(1_700_000_000+int64(len(name)), 0)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"urn:a", "urn:bb", "urn:ccc"} {
		write(name)
		for range 2 {
			if got, _, ok := pkgIdentity(nil, p); !ok || got != name {
				t.Fatalf("package identity %q, want %q", got, name)
			}
		}
	}
	x := filepath.Join(t.TempDir(), "s.xsd")
	for _, el := range []string{"one", "three"} {
		if err := os.WriteFile(x, []byte(`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="`+el+`"/></xs:schema>`), 0o644); err != nil {
			t.Fatal(err)
		}
		s := sourceSchema([]string{x})
		if s == nil {
			t.Fatal("no schema")
		}
		if _, declared := s.ElementDeclared("", el); !declared || sourceSchema([]string{x}) != s {
			t.Fatalf("schema of %s not the file's", el)
		}
	}
}

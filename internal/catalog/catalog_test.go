package catalog

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func cat(entries string) string {
	return `<!DOCTYPE catalog PUBLIC "-//OASIS//DTD Entity Resolution XML Catalog V1.0//EN" "http://www.oasis-open.org/committees/entity/release/1.0/catalog.dtd"><catalog xmlns="` + ns + `">` + entries + `</catalog>`
}

// The rules of OASIS XML Catalogs 1.1 §7.
func TestLookup(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"a.cat": cat(`
			<uri name="http://e.org/a" uri="a.xsl"/>
			<uri name="http://e.org/a" uri="second.xsl"/>
			<uri name="http://e.org/net" uri="http://elsewhere.org/"/>
			<rewriteURI uriStartString="http://e.org/r/" rewritePrefix="r/"/>
			<rewriteURI uriStartString="http://e.org/r/long/" rewritePrefix="l%20g/"/>
			<uriSuffix uriSuffix="/tail.xsl" uri="tail.xsl"/>
			<uriSuffix uriSuffix="/long/tail.xsl" uri="longtail.xsl"/>
			<system systemId="http://e.org/s.dtd" uri="s.dtd"/>
			<rewriteSystem systemIdStartString="http://e.org/sys/" rewritePrefix="sys/"/>
			<systemSuffix systemIdSuffix="x.dtd" uri="x.dtd"/>
			<public publicId="-//E//DTD  P//EN" uri="p.dtd"/>
			<group prefer="system" xml:base="g/"><public publicId="-//E//DTD S//EN" uri="q.dtd"/><group><uri name="http://e.org/nested" uri="n"/></group></group>
			<uri name="http://e.org/based" uri="b.xsl" xml:base="other/dir.xml"/>
			<unknown/><uri name="http://e.org/incomplete"/>
			<delegateURI uriStartString="http://e.org/d/" catalog="d1.cat"/>
			<delegateURI uriStartString="http://e.org/d/2/" catalog="d2.cat"/>
			<delegateSystem systemIdStartString="http://e.org/ds/" catalog="d1.cat"/>
			<delegatePublic publicIdStartString="-//D//" catalog="d1.cat"/>
			<nextCatalog catalog="missing.cat"/>
			<nextCatalog catalog="b.cat"/><nextCatalog catalog="a.cat"/>`),
		"b.cat": cat(`<uri name="http://e.org/b" uri="b.xsl"/><uri name="http://e.org/d/none" uri="never"/><uri name="http://e.org/a" uri="never"/><public publicId="-//E//B//EN" uri="b.dtd"/>`),
		"d1.cat": cat(`<uri name="http://e.org/d/x" uri="d1x"/><uri name="http://e.org/d/2/y" uri="d1y"/><uri name="http://e.org/d/2/x" uri="d1x"/>
			<system systemId="http://e.org/ds/1" uri="ds1"/><public publicId="-//D//1" uri="dp1"/>`),
		"d2.cat": cat(`<uri name="http://e.org/d/2/x" uri="d2x"/>`),
		"c.cat":  cat(`<uri name="http://e.org/c" uri="c.xsl"/><uri name="http://e.org/a" uri="never"/>`),
	})
	s := Load([]string{filepath.Join(dir, "a.cat"), "file://" + filepath.ToSlash(filepath.Join(dir, "c.cat"))})
	if s.Err() != nil {
		t.Fatal(s.Err())
	}
	rel := func(p string, ok bool) string {
		if !ok {
			return "-"
		}
		r, err := filepath.Rel(dir, p)
		if err != nil {
			t.Fatal(err)
		}
		return filepath.ToSlash(r)
	}
	for uri, want := range map[string]string{
		"http://e.org/a":             "a.xsl",
		"http://e.org/net":           "-",
		"http://e.org/r/x/y.xsl":     "r/x/y.xsl",
		"http://e.org/r/a%20b":       "r/a b",
		"http://e.org/r/long/y.xsl":  "l g/y.xsl",
		"http://e.org/r/../../x":     "../x", // (nobody may read that: Files)
		"http://q.org/tail.xsl":      "tail.xsl",
		"http://q.org/long/tail.xsl": "longtail.xsl",
		"http://e.org/s.dtd":         "s.dtd", // known as a system identifier only
		"http://e.org/nested":        "-",
		"http://e.org/based":         "other/b.xsl",
		"http://e.org/incomplete":    "-",
		"http://e.org/b":             "b.xsl",
		"http://e.org/c":             "c.xsl",
		"http://e.org/d/x":           "d1x",
		"http://e.org/d/2/x":         "d2x", // the longest start first
		"http://e.org/d/2/y":         "d1y",
		"http://e.org/d/none":        "-", // the delegates have the last word
		"http://e.org/none":          "-",
		"a.xsl":                      "-",
	} {
		if got := rel(s.URI(uri)); got != want {
			t.Errorf("URI %s: %s, want %s", uri, got, want)
		}
	}
	for _, c := range []struct{ public, system, want string }{
		{"", "http://e.org/s.dtd", "s.dtd"},
		{"-//E//DTD P//EN", "http://e.org/s.dtd", "s.dtd"},
		{"-//E//DTD P//EN", "http://e.org/other", "p.dtd"},
		{" -//E//DTD\n P//EN ", "", "p.dtd"},
		{"-//E//DTD S//EN", "http://e.org/other", "-"}, // prefer="system"
		{"-//E//DTD S//EN", "", "g/q.dtd"},
		{"", "http://e.org/sys/m/x.mod", "sys/m/x.mod"},
		{"", "http://q.org/x.dtd", "x.dtd"},
		{"-//E//B//EN", "http://e.org/other", "b.dtd"},
		{"", "http://e.org/ds/1", "ds1"},
		{"-//D//1", "http://e.org/other", "dp1"},
		{"-//D//2", "", "-"},
		{"", "http://e.org/a", "-"}, // only a URI
		{"", "", "-"},
	} {
		if got := rel(s.External(c.public, c.system)); got != c.want {
			t.Errorf("%q %q: %s, want %s", c.public, c.system, got, c.want)
		}
	}
	files := s.Files()
	for f, want := range map[string]bool{"a.xsl": true, "r": true, "l g": true, "p.dtd": true, "d2x": true, "tail.xsl": true, "": false, "b.cat": false} {
		if got := slices.Contains(files, filepath.Join(dir, f)); got != want {
			t.Errorf("Files has %q: %v", f, got)
		}
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "a.cat")
	write(t, dir, map[string]string{"a.cat": cat(`<uri name="u" uri="1"/>`), "bad.cat": "<catalog", "other.cat": "<catalog/>"})
	s := Load([]string{name})
	if Load([]string{name}) != s {
		t.Error("an unchanged catalog is read again")
	}
	write(t, dir, map[string]string{"a.cat": cat(`<uri name="u" uri="other"/>`)})
	if p, ok := Load([]string{name}).URI("u"); !ok || filepath.Base(p) != "other" {
		t.Errorf("after a change: %s", p)
	}
	for f, want := range map[string]string{"none.cat": "none.cat", "bad.cat": "bad.cat", "other.cat": "not an XML catalog"} {
		if err := Load([]string{filepath.Join(dir, f), name}).Err(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", f, err)
		}
		if _, ok := Load([]string{filepath.Join(dir, f), name}).URI("u"); !ok {
			t.Errorf("%s: the next catalog is not asked", f)
		}
	}
	for i := range 2 * maxKept {
		Load([]string{filepath.Join(dir, strings.Repeat("x", i+1))})
	}
	if len(kept) > maxKept {
		t.Errorf("%d sets kept", len(kept))
	}
}

// However many catalogs refer to one another, only maxFiles are read.
func TestManyCatalogs(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{}
	for i := range maxFiles + 50 {
		files[strconv.Itoa(i)] = cat(`<nextCatalog catalog="` + strconv.Itoa(i+1) + `"/><nextCatalog catalog="0"/>`)
	}
	write(t, dir, files)
	s := Load([]string{filepath.Join(dir, "0")})
	if len(s.files) != maxFiles {
		t.Errorf("%d files", len(s.files))
	}
	if _, ok := s.URI("x"); ok {
		t.Error("found something")
	}
}

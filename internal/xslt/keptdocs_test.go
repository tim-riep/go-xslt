package xslt

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tim-riep/go-xslt/internal/fsaccess"
)

// TestDocumentsAreKept: a file the runs of a stylesheet read again is parsed once,
// and again when it, or a file of its DTD, has changed.
func TestDocumentsAreKept(t *testing.T) {
	dir, stamp := t.TempDir(), time.Now().Add(-time.Hour)
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		stamp = stamp.Add(time.Second)
		if err := os.Chtimes(filepath.Join(dir, name), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	write("d.xml", `<!DOCTYPE a SYSTEM "d.dtd"><a> <b>&e;</b> </a>`)
	write("d.dtd", `<!ENTITY e "1">`)
	sheet := func(more string) *Stylesheet {
		ss, err := CompileFrom(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output method="text"/>`+more+`
<xsl:param name="f" select="'d.xml'"/>
<xsl:template match="/"><xsl:value-of select="doc($f), count(doc($f)/a/node()), doc($f) is doc($f), generate-id(doc($f))" separator="|"/></xsl:template></xsl:stylesheet>`, dir)
		if err != nil {
			t.Fatal(err)
		}
		return ss
	}
	guard := fsaccess.New(dir)
	run := func(ss *Stylesheet, g *fsaccess.Guard, f string) string {
		res, err := ss.TransformEntry("<r/>", Entry{Files: g, Params: map[string]string{"f": f}}, dir)
		if err != nil {
			return err.Error()
		}
		return res.Output
	}
	kept := func(ss *Stylesheet) (n int) {
		for _, d := range ss.kept.docs {
			if d.root != nil {
				n++
			}
		}
		return n
	}
	ss := sheet("")
	step := func(name, got, want string, n int) {
		t.Helper()
		if !strings.HasPrefix(got, want) || kept(ss) != n {
			t.Errorf("%s: %q, %d documents kept; want %q, %d", name, got, kept(ss), want, n)
		}
	}
	first := run(ss, guard, "d.xml")
	step("first run", first, " 1 |3|true|", 0)
	step("second run", run(ss, guard, "d.xml"), first, 1)
	step("third run", run(ss, guard, "d.xml"), first, 1)
	step("no guard", run(ss, nil, "d.xml"), first, 1)
	step("another directory", run(ss, fsaccess.New(t.TempDir()), "d.xml"), "err:FODC0002", 1)
	write("d.dtd", `<!ENTITY e "2">`)
	step("a changed DTD", run(ss, guard, "d.xml"), " 2 |3|true|", 1)
	write("d.xml", `<a><b>3</b></a>`)
	step("a changed document", run(ss, guard, "d.xml"), "3|1|true|", 1)
	now := time.Now()
	if err := os.Chtimes(filepath.Join(dir, "d.xml"), now, now); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		step("just changed", run(ss, guard, "d.xml"), "3|1|true|", 1)
	}
	if err := os.Remove(filepath.Join(dir, "d.xml")); err != nil {
		t.Fatal(err)
	}
	step("gone", run(ss, guard, "d.xml"), "err:FODC0002", 1)

	// Stripped trees belong to the stylesheet that strips them.
	write("d.xml", `<a> <b>4</b> </a>`)
	ss = sheet(`<xsl:strip-space elements="*"/>`)
	for i := range 3 {
		step("stripped", run(ss, guard, "d.xml"), "4|1|true|", min(i, 1))
	}
	// Any number of documents, in runs side by side.
	for i := range 100 {
		write("n"+string(rune('0'+i/10))+string(rune('0'+i%10))+".xml", `<a><b>5</b></a>`)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for i := range 300 {
				if got := run(ss, guard, "n"+string(rune('0'+i%100/10))+string(rune('0'+i%10))+".xml"); !strings.HasPrefix(got, "5|1|true|") {
					t.Errorf("side by side: %q", got)
				}
			}
		})
	}
	wg.Wait()
	if n := len(ss.kept.docs); n > maxKeptDocs {
		t.Errorf("%d documents noted", n)
	}
}

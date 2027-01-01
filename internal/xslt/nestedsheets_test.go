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

// TestNestedStylesheetsAreKept: fn:transform compiles a stylesheet once for the
// calls of one stylesheet, and anew when a file it was made of has changed, for
// other static parameters, for a caller who may read other files, and when it asked
// for the time while it was compiled.
func TestNestedStylesheetsAreKept(t *testing.T) {
	const ns = `xmlns:xsl="http://www.w3.org/1999/XSL/Transform" version="3.0"`
	dir := t.TempDir()
	stamp := time.Now().Add(-time.Hour)
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		// Of a file that was just written nothing is kept.
		stamp = stamp.Add(time.Second)
		if err := os.Chtimes(filepath.Join(dir, name), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	inner := func(more, value string) string {
		return `<xsl:stylesheet ` + ns + `>` + more + `<xsl:param name="s" static="yes" select="'-'"/><xsl:template name="xsl:initial-template">` + value + `<xsl:value-of select="$s"/></xsl:template></xsl:stylesheet>`
	}
	write("a.xsl", inner(`<xsl:include href="b.xsl"/>`, `<xsl:call-template name="b"/>`))
	write("b.xsl", `<xsl:stylesheet `+ns+`><xsl:template name="b">1</xsl:template></xsl:stylesheet>`)
	write("c.xsl", inner(``, `<x xsl:use-when="current-date() gt xs:date('2000-01-01')" xmlns:xs="http://www.w3.org/2001/XMLSchema">c</x>`))
	write("d.xsl", inner(``, `<x use-when="no">{current-date()}</x>d`))
	write("e.xsl", inner(``, `<xsl:value-of select="'e'[current-date() instance of item()]"/>`))
	ss, err := CompileFrom(`<xsl:stylesheet `+ns+` xmlns:map="http://www.w3.org/2005/xpath-functions/map"><xsl:output method="text"/>
<xsl:param name="file"/><xsl:param name="p" select="'-'"/><xsl:param name="cache" select="'true'"/>
<xsl:template match="/"><xsl:for-each select="1 to 3"><xsl:value-of select="transform(map{'stylesheet-location': $file, 'delivery-format': 'raw', 'cache': $cache = 'true',
  'static-params': map{QName('', 's'): string($p)}})?output" separator=""/></xsl:for-each></xsl:template></xsl:stylesheet>`, dir)
	if err != nil {
		t.Fatal(err)
	}
	guard := fsaccess.New(dir)
	run := func(g *fsaccess.Guard, params ...string) string {
		e := Entry{Files: g, Params: map[string]string{}}
		for i := 0; i < len(params); i += 2 {
			e.Params[params[i]] = params[i+1]
		}
		res, err := ss.TransformEntry("<r/>", e, dir)
		if err != nil {
			return err.Error()
		}
		return res.Output
	}
	kept := func() int { return len(ss.nested.list) }
	first := func() *Stylesheet { return ss.nested.list[0].ss }
	step := func(name, got, want string, n int) {
		t.Helper()
		if !strings.Contains(got, want) || kept() != n {
			t.Errorf("%s: %q, %d stylesheets kept; want %q, %d", name, got, kept(), want, n)
		}
	}
	step("without the cache", run(guard, "file", "a.xsl", "cache", "false"), "1-1-1-", 0)
	step("first run", run(guard, "file", "a.xsl"), "1-1-1-", 1)
	one := first()
	step("second run", run(fsaccess.New(dir), "file", "a.xsl"), "1-1-1-", 1)
	if first() != one {
		t.Error("compiled again without need")
	}
	now := time.Now()
	if err := os.Chtimes(filepath.Join(dir, "a.xsl"), now, now); err != nil {
		t.Fatal(err)
	}
	step("just changed", run(guard, "file", "a.xsl"), "1-1-1-", 1)
	write("a.xsl", inner(`<xsl:include href="b.xsl"/>`, `<xsl:call-template name="b"/>`))
	ss.nested.list = nil
	step("changed long ago", run(guard, "file", "a.xsl"), "1-1-1-", 1)
	step("another parameter", run(guard, "file", "a.xsl", "p", "+"), "1+1+1+", 2)
	step("no guard", run(nil, "file", "a.xsl"), "1-1-1-", 3)
	write("b.xsl", `<xsl:stylesheet `+ns+`><xsl:template name="b">two</xsl:template></xsl:stylesheet>`)
	step("a changed module", run(guard, "file", "a.xsl"), "two-two-two-", 3)
	if err := os.Remove(filepath.Join(dir, "b.xsl")); err != nil {
		t.Fatal(err)
	}
	step("a module that is gone", run(guard, "file", "a.xsl"), "XTSE0165", 2)
	step("another directory", run(fsaccess.New(t.TempDir()), "file", "a.xsl"), "FOXT0002", 2)
	step("the clock in use-when", run(guard, "file", "c.xsl"), "c-c-c-", 2)
	step("the clock elsewhere", run(guard, "file", "e.xsl"), "e-e-e-", 3)
	step("perhaps the clock", run(guard, "file", "d.xsl"), "d-", 3)

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 5 {
				if got := run(guard, "file", "e.xsl"); got != "e-e-e-" {
					t.Errorf("concurrent run: %q", got)
				}
			}
		})
	}
	wg.Wait()
}

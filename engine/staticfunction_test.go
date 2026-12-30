package engine_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/tim-riep/go-xslt/engine"
)

// What a static variable holds is there for every run of a compiled stylesheet, also for
// runs at the same time (with -race): a function item in it belongs to the run, with its
// documents and its cancellation, any other value is the one of the static expressions.
func TestStaticValuesOfConcurrentRuns(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 40 {
		write(fmt.Sprintf("%d.xml", i+1), fmt.Sprintf("<d>%d</d>", i+1))
	}
	compile := func(decl, sel string, params map[string]string) *engine.Stylesheet {
		t.Helper()
		sheet, diags := engine.Compile(engine.Request{BaseDir: dir, ParamExprs: params, Stylesheet: `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:map="http://www.w3.org/2005/xpath-functions/map" xmlns:array="http://www.w3.org/2005/xpath-functions/array">` +
			`<xsl:output method="text"/>` + decl + `<xsl:template match="/"><xsl:value-of select="` + sel + `"/></xsl:template></xsl:stylesheet>`})
		if sheet == nil {
			t.Fatal(decl, diags)
		}
		return sheet
	}
	variable := func(sel string) string { return `<xsl:variable name="v" static="yes" select="` + sel + `"/>` }
	for _, c := range []struct {
		decl, sel, want string
		params          map[string]string
	}{
		{variable("function($u) { doc($u) }"), "sum((1 to 40) ! $v(. || '.xml'))", "820", nil},
		{variable("doc#1"), "sum((1 to 40) ! $v(. || '.xml'))", "820", nil},
		{variable("map{'f': [function($x) { let $y := $x + 1 return sum(1 to $y) }]}"), "sum((1 to 200) ! $v?f(1)(.))", "1373700", nil},
		{variable("concat('a', ?, 'b')"), "string-length(string-join((1 to 200) ! $v(.)))", "892", nil},
		{variable("map{'a': 1, 'b': (2, 3)}"), "sum((1 to 200) ! map:size(map:put($v, string(.), .))), map:size(map:remove($v, 'a')), map:size(map:merge(($v, map{'c': 1})))", "600 1 3", nil},
		{variable("array{1 to 20}"), "sum((1 to 200) ! array:size(array:append($v, .))), array:size(array:join(($v, $v)))", "4200 40", nil},
		{variable("1 to 100"), "sum($v), count(($v, 1)), sum($v[. &gt; 50]), count($v[. = $v])", "5050 101 3775 100", nil},
		{variable("doc('1.xml')"), "$v//d, count($v | $v), generate-id($v/d) = generate-id($v/*)", "1 1 true", nil},
		{`<xsl:param name="v" static="yes" select="function($x) { 0 }"/>`, "sum((1 to 100) ! $v(.))", "5150", map[string]string{"v": "function($x) { $x + 1 }"}},
	} {
		sheet := compile(c.decl, c.sel, c.params)
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() {
				for range 3 {
					if res := sheet.Transform(engine.TransformRequest{Source: "<a/>"}); res.Output != c.want {
						t.Errorf("%s: %q %v, want %q", c.decl, res.Output, res.Diagnostics, c.want)
					}
				}
			})
		}
		wg.Wait()
	}

	// The documents are those of the run.
	for _, f := range []string{"doc#1", "function($u) { doc($u) }"} {
		write("d.xml", "<d>one</d>")
		sheet := compile(variable(f), "$v('d.xml')", nil)
		first := sheet.Transform(engine.TransformRequest{Source: "<a/>"})
		write("d.xml", "<d>another</d>")
		if second := sheet.Transform(engine.TransformRequest{Source: "<a/>"}); first.Output != "one" || second.Output != "another" {
			t.Errorf("%s: %q, then %q", f, first.Output, second.Output)
		}
	}

	// So is the cancellation.
	sheet := compile(variable("function($x) { count(for $i in 1 to $x, $j in 1 to $x return $i[. = $j]) }"), "$v(1000000)", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if res := sheet.TransformContext(ctx, engine.TransformRequest{Source: "<a/>"}); !res.HasErrors() {
		t.Errorf("a cancelled run: %+v", res)
	}
}

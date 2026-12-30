package engine_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/tim-riep/go-xslt/engine"
)

// Small inputs that ask for endless depth, time or memory end with an error. An
// overflow of the Go stack could not be recovered from: it ends the program.
func TestSmallInputsStayBounded(t *testing.T) {
	const functions = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:f="urn:f">`
	const main = `<xsl:template name="xsl:initial-template"><xsl:value-of select="f:f(1)"/></xsl:template></xsl:stylesheet>`
	terms := strings.Repeat("+1", 300)
	nested := `fold-left(1 to 300000, [], function($a, $b) { [$a] })`
	nestedMap := `fold-left(1 to 300000, map{}, function($a, $b) { map{1: $a} })`
	for name, expr := range map[string]string{
		"recursion in a long sum":        `let $f := function($f, $n) { $f($f, $n + 1)` + terms + ` } return $f($f, 1)`,
		"recursion in nested ifs":        `let $f := function($f, $n) { ` + strings.Repeat("if (1) then (", 400) + `$f($f, $n + 1)` + strings.Repeat(") else 1", 400) + ` } return $f($f, 1)`,
		"partial applications":           `fold-left(1 to 1000000, concat#2, function($f, $b) { $f(?, ?) })('a', 'b')`,
		"data() of nested arrays":        `count(data(` + nested + `))`,
		"string-join() of nested arrays": `string-join(` + nested + `)`,
		"deep-equal() of nested arrays":  `deep-equal(` + nested + `, ` + nested + `)`,
		"deep-equal() of nested maps":    `deep-equal(` + nestedMap + `, ` + nestedMap + `)`,
		"adaptive output":                `serialize(` + nested + `, map{'method': 'adaptive'})`,
		"JSON output":                    `serialize(` + nestedMap + `, map{'method': 'json'})`,
		"a million operators":            `1` + strings.Repeat("+1", 1_000_000),
		"a million ors":                  `1` + strings.Repeat(" or 1", 1_000_000),
		"a million unions":               `a` + strings.Repeat("|a", 1_000_000),
		"a million lookups":              `.` + strings.Repeat("?a", 1_000_000),
		"a million calls":                `f` + strings.Repeat("(1)", 1_000_000),
		"nested types":                   `1 instance of ` + strings.Repeat("array(", 1_000_000) + `item()` + strings.Repeat(")", 1_000_000),
		"parenthesized types":            `1 instance of ` + strings.Repeat("(", 1_000_000) + `item()` + strings.Repeat(")", 1_000_000),
		"the width of a date":            `format-date(xs:date('2020-01-01'), '[Y,1000000000-1000000000]')`,
		"the width of a fraction":        `format-time(xs:time('00:00:00.5'), '[f,1000000000-1000000000]')`,
	} {
		r := engine.EvalXPath(engine.XPathRequest{Expression: expr, Source: "<a/>"})
		if len(r.Diagnostics) == 0 || r.Diagnostics[0].Code != "XPDY0130" {
			t.Errorf("%s: %.80q %.300v", name, r.Value, r.Diagnostics)
		}
	}
	for name, decls := range map[string]string{
		"a function in a long sum":           `<xsl:function name="f:f"><xsl:param name="n"/><xsl:sequence select="f:f($n + 1)` + terms + `"/></xsl:function>`,
		"a function and an inline one":       `<xsl:function name="f:f"><xsl:param name="n"/><xsl:sequence select="let $g := function($g, $i) { if ($i = 0) then f:f($n + 1) else 1 + $g($g, $i - 1) } return $g($g, 5000)"/></xsl:function>`,
		"a function that calls itself twice": `<xsl:function name="f:f"><xsl:param name="n"/><xsl:sequence select="if ($n = 100) then 1 else f:f($n + 1) + f:f($n + 1)"/></xsl:function>`,
		"attribute sets that use the next one twice": func() string {
			var b strings.Builder
			for i := range 40 {
				fmt.Fprintf(&b, `<xsl:attribute-set name="s%d" use-attribute-sets="s%d s%[2]d"/>`, i, i+1)
			}
			return b.String() + `<xsl:attribute-set name="s40"/><xsl:function name="f:f"><xsl:param name="n"/><a xsl:use-attribute-sets="s0"/></xsl:function>`
		}(),
	} {
		res := engine.Transform(engine.Request{Stylesheet: functions + decls + main, Limits: engine.Limits{MaxSteps: 200_000}})
		if !res.HasErrors() || res.Diagnostics[0].Code != "XPDY0130" {
			t.Errorf("%s: %.80q %.300v", name, res.Output, res.Diagnostics)
		}
	}
	// What is large, but not too large, goes on working.
	for expr, want := range map[string]string{
		`1` + strings.Repeat("+1", 2000):                                                                "2001",
		`array:size(` + strings.Replace(nested, "300000", "3000", 1) + `)`:                              "1",
		`count(data(` + strings.Replace(nested, "[], ", "[7], ", 1)[:0] + `[[[7]]]))`:                   "1",
		`format-date(xs:date('2020-01-01'), '[Y,6-6]')`:                                                 "002020",
		`let $f := function($f, $n) { if ($n = 0) then 0 else 1 + $f($f, $n - 1) } return $f($f, 9000)`: "9000",
	} {
		r := engine.EvalXPath(engine.XPathRequest{Expression: expr})
		if len(r.Diagnostics) > 0 || r.Value != want {
			t.Errorf("%.60s: %q %v, want %s", expr, r.Value, r.Diagnostics, want)
		}
	}
}

// A long range is not made when it is only read.
func TestLiteralRangeIsNotMadeInVain(t *testing.T) {
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	r := engine.EvalXPath(engine.XPathRequest{Expression: `if (true()) then 1 else 1 to 9000000`})
	runtime.ReadMemStats(&b)
	if n := b.TotalAlloc - a.TotalAlloc; r.Value != "1" || n > 20<<20 {
		t.Errorf("%q, %d bytes", r.Value, n)
	}
	for expr, want := range map[string]string{"count(1 to 63)": "63", "sum(1 to 65)": "2145", "count(-1 to 1)": "3", "count(3 to 1)": "0", "count(-9223372036854775807 to -9223372036854775806)": "2"} {
		if r := engine.EvalXPath(engine.XPathRequest{Expression: expr}); r.Value != want {
			t.Errorf("%s: %q, want %s %v", expr, r.Value, want, r.Diagnostics)
		}
	}
}

// Schemas of a few lines whose components refer to one another many times over.
func TestSmallSchemasStayBounded(t *testing.T) {
	schema := func(body func(b *strings.Builder)) string {
		var b strings.Builder
		b.WriteString(`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">`)
		body(&b)
		return b.String() + `</xs:schema>`
	}
	for _, n := range []int{3, 255, 256, 257, 1000} {
		s := schema(func(b *strings.Builder) {
			for i := range n {
				fmt.Fprintf(b, `<xs:complexType name="t%d"><xs:complexContent><xs:extension base="t%d"/></xs:complexContent></xs:complexType>`, i, (i+1)%n)
			}
			b.WriteString(`<xs:element name="r"/>`)
		})
		if res := engine.Validate(engine.ValidateRequest{Schemas: []string{s}, Instance: "<r/>"}); res.Valid || !strings.Contains(fmt.Sprint(res.Diagnostics), "ct-props-correct.3") {
			t.Errorf("a circle of %d types: %v %v", n, res.Valid, res.Diagnostics)
		}
	}
	res := engine.Validate(engine.ValidateRequest{Schemas: []string{schema(func(b *strings.Builder) {
		for i := range 40 {
			fmt.Fprintf(b, `<xs:group name="g%d"><xs:sequence><xs:group ref="g%d"/><xs:group ref="g%[2]d"/></xs:sequence></xs:group>`, i, i+1)
		}
		b.WriteString(`<xs:group name="g40"><xs:sequence><xs:element name="a"/></xs:sequence></xs:group><xs:element name="r"><xs:complexType><xs:group ref="g0"/></xs:complexType></xs:element>`)
	})}, Instance: "<r/>"})
	if res.Valid || len(res.Diagnostics) == 0 {
		t.Errorf("groups that double: %v", res)
	}
	res = engine.Validate(engine.ValidateRequest{Version: "1.1", Schemas: []string{schema(func(b *strings.Builder) {
		b.WriteString(`<xs:element name="x0"/><xs:element name="y0"/>`)
		for i := 1; i <= 40; i++ {
			fmt.Fprintf(b, `<xs:element name="x%d" substitutionGroup="x%d y%[2]d"/><xs:element name="y%[1]d" substitutionGroup="x%[2]d y%[2]d"/>`, i, i-1)
		}
	})}, Instance: "<x40/>"})
	if !res.Valid {
		t.Errorf("substitution groups that double: %v", res.Diagnostics)
	}
	for _, doc := range []string{"x", "7", "2020-01-01", ""} {
		res = engine.Validate(engine.ValidateRequest{Schemas: []string{schema(func(b *strings.Builder) {
			b.WriteString(`<xs:simpleType name="u0"><xs:union memberTypes="xs:integer xs:NCName"/></xs:simpleType>`)
			for i := 1; i <= 60; i++ {
				fmt.Fprintf(b, `<xs:simpleType name="r%d"><xs:restriction base="u%d"><xs:pattern value=".*"/></xs:restriction></xs:simpleType><xs:simpleType name="u%[1]d"><xs:union memberTypes="r%[1]d xs:date"/></xs:simpleType>`, i, i-1)
			}
			b.WriteString(`<xs:element name="r" type="r60"/>`)
		})}, Instance: "<r>" + doc + "</r>"})
		if res.Valid != (doc != "") {
			t.Errorf("unions within unions, %q: %v", doc, res.Diagnostics)
		}
	}
}

// A cancelled call ends, whatever it is doing.
func TestCancelledInTheMiddle(t *testing.T) {
	stop := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), 30*time.Millisecond)
	}
	ctx, cancel := stop()
	defer cancel()
	res := engine.TransformContext(ctx, engine.Request{Limits: engine.Limits{MaxSteps: 1 << 60}, Stylesheet: `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:f="urn:f"><xsl:function name="f:f"><xsl:param name="n"/><xsl:sequence select="if ($n = 100) then 1 else f:f($n + 1) + f:f($n + 1)"/></xsl:function><xsl:template name="xsl:initial-template"><xsl:value-of select="f:f(1)"/></xsl:template></xsl:stylesheet>`})
	if !res.HasErrors() || !strings.Contains(fmt.Sprint(res.Diagnostics), "stopped") {
		t.Errorf("functions: %v", res.Diagnostics)
	}
	ctx, cancel = stop()
	defer cancel()
	val := engine.ValidateContext(ctx, engine.ValidateRequest{Version: "1.1", Instance: "<r/>", Schemas: []string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="r"><xs:complexType><xs:assert test="every $a in 1 to 1000000, $b in 1 to 1000000 satisfies $a ne $b + 2000000"/></xs:complexType></xs:element></xs:schema>`}})
	if val.Valid || !strings.Contains(fmt.Sprint(val.Diagnostics), "stopped") {
		t.Errorf("assertions: %v", val.Diagnostics)
	}
}

// Behind a symbolic link ".." is not the directory the link is in: what the guard
// has judged is what must be read.
func TestParentOfASymlink(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base")
	for _, d := range []string{filepath.Join(base, "in"), filepath.Join(dir, "outside", "sub")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for p, s := range map[string]string{filepath.Join(dir, "outside", "secret.xml"): "<secret/>", filepath.Join(base, "plain.xml"): "<plain/>"} {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(dir, "outside", "sub"), filepath.Join(base, "link")); err != nil {
		t.Skip("no symbolic links here")
	}
	for _, c := range []struct{ expr, want string }{
		{"unparsed-text('link/%2e%2e/secret.xml')", ""},
		{"name(doc('link/%2e%2e/secret.xml')/*)", ""},
		{"unparsed-text('file://" + filepath.ToSlash(base) + "/link/%2e%2e/secret.xml')", ""},
		{"unparsed-text('link/../secret.xml')", ""},
		{"name(doc('in/%2e%2e/plain.xml')/*)", "plain"},
	} {
		r := engine.EvalXPath(engine.XPathRequest{Expression: c.expr, BaseDir: base})
		if r.Value != c.want || (len(r.Diagnostics) > 0) != (c.want == "") {
			t.Errorf("%s: %q %v", c.expr, r.Value, r.Diagnostics)
		}
	}
}

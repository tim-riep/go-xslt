package xslt

import (
	"path/filepath"
	"strings"
	"testing"
)

// insCase is one stylesheet, its input and what the specification asks for:
// the output (want; "~text" means "contains text") or an error code.
type insCase struct {
	name  string
	sheet string // a stylesheet, or the body of one (specSheet: text output)
	src   string
	want  string
	code  string
}

// insEnv is what a host adds to a compile and a run.
type insEnv struct {
	dir     string
	feat    Features
	pkgs    []PackageSource
	schemas []SchemaSource
	entry   Entry
}

func (e insEnv) run(sheet, src string) (*RunResult, error) {
	if src == "" {
		src = "<doc/>"
	}
	f := e.feat
	f.StreamingClaim = true
	self := ""
	if e.dir != "" {
		self = filepath.Join(e.dir, "main.xsl")
	}
	ss, err := compileModule(specSheet(sheet), e.dir, self, nil, e.pkgs, e.schemas, CompileOptions{Features: &f})
	if err != nil {
		return nil, err
	}
	return ss.TransformEntry(src, e.entry, e.dir)
}

func (e insEnv) check(t *testing.T, cases []insCase) {
	t.Helper()
	for _, c := range cases {
		rr, err := e.run(c.sheet, c.src)
		switch {
		case c.code != "":
			if err == nil {
				t.Errorf("%s: want error %s, got output %q", c.name, c.code, rr.Output)
			} else if !strings.Contains(err.Error(), c.code) {
				t.Errorf("%s: want error %s, got %v", c.name, c.code, err)
			}
		case err != nil:
			t.Errorf("%s: unexpected error: %v", c.name, err)
		case strings.HasPrefix(c.want, "~"):
			if !strings.Contains(rr.Output, c.want[1:]) {
				t.Errorf("%s:\n got %q\nwant it to contain %q", c.name, rr.Output, c.want[1:])
			}
		case rr.Output != c.want:
			t.Errorf("%s:\n got %q\nwant %q", c.name, rr.Output, c.want)
		}
	}
}

// insOne is a body whose only template matches the document node.
func insOne(body string) string {
	return `<xsl:template match="/">` + body + `</xsl:template>`
}

const insCircularKey = `<xsl:key name="circ" match="*" use="key('circ', '1')"/>`

// insSchema is an xsl:import-schema of the declarations given, which are in no
// namespace.
func insSchema(decls string) string {
	return `<xsl:import-schema><xs:schema>` + decls + `</xs:schema></xsl:import-schema>`
}

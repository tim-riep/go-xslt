// Package runs carries out the runs of a project with the engine: a relative
// reference in a file means a file beside it, as anywhere else, and any file of the
// project may be read.
package runs

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/tim-riep/go-xslt/desktop/internal/project"
	"github.com/tim-riep/go-xslt/engine"
)

// Transform runs a stylesheet. req.BaseDir is the project directory; StylesheetURI and
// SourceURI are the paths of the files in it ("/" between the names), empty for texts
// that are in none.
func Transform(req engine.Request) engine.Result {
	root := req.BaseDir
	for _, f := range []struct {
		uri  *string
		what string
	}{{&req.SourceURI, "source file: "}, {&req.StylesheetURI, "stylesheet file: "}} {
		if *f.uri == "" {
			continue
		}
		abs, err := project.Resolve(root, *f.uri)
		if err != nil {
			return engine.Result{Diagnostics: []engine.Diagnostic{{Severity: engine.SeverityError, Phase: "parse", Message: f.what + err.Error()}}}
		}
		*f.uri = abs
	}
	if req.StylesheetURI == "" {
		return engine.Transform(req)
	}
	req.BaseDir = filepath.Dir(req.StylesheetURI)
	req.Security.AllowedDirs = append(slices.Clip(req.Security.AllowedDirs), root)
	res := engine.Transform(req)
	if sameDir(root, req.BaseDir) || !missing(res.Diagnostics) {
		return res
	}
	// Before 0.7 every reference started at the project directory: a project written
	// for that goes on working.
	old := req
	old.BaseDir, old.StylesheetURI = root, ""
	if r := engine.Transform(old); !failed(r.Diagnostics) {
		return r
	}
	return res
}

// Validate validates an instance. req.BaseDir is the directory of the first schema
// document, the first of req.Security.AllowedDirs that of the project.
func Validate(req engine.ValidateRequest) engine.ValidateResult {
	if d := req.Security.AllowedDirs; len(d) > 0 && writtenFor(d[0], req) {
		req.BaseDir = d[0]
	}
	return engine.Validate(req)
}

var location = regexp.MustCompile(`\b(?:schemaLocation|noNamespaceSchemaLocation)\s*=\s*(?:"([^"]*)"|'([^']*)')`)

// writtenFor reports whether a document names a schema document that is not there
// relative to req.BaseDir, but relative to the project directory (as in Transform).
func writtenFor(projectDir string, req engine.ValidateRequest) bool {
	there := func(dir, ref string) bool {
		fi, err := os.Stat(filepath.Join(dir, filepath.FromSlash(ref)))
		return err == nil && fi.Mode().IsRegular()
	}
	for _, text := range append(slices.Clip(req.Schemas), req.Instance) {
		for _, m := range location.FindAllStringSubmatch(text, -1) {
			for _, ref := range strings.Fields(m[1] + m[2]) {
				if !strings.Contains(ref, ":") && !there(req.BaseDir, ref) && there(projectDir, ref) {
					return true
				}
			}
		}
	}
	return false
}

func sameDir(a, b string) bool {
	x, err1 := filepath.EvalSymlinks(a)
	y, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && x == y
}

func failed(ds []engine.Diagnostic) bool {
	return slices.ContainsFunc(ds, func(d engine.Diagnostic) bool { return d.Severity == engine.SeverityError })
}

// missing reports whether something could not be found.
func missing(ds []engine.Diagnostic) bool {
	return slices.ContainsFunc(ds, func(d engine.Diagnostic) bool {
		return d.Code == "XTSE0165" || d.Code == "XTSE0220" || d.Code == "FODC0002" || d.Code == "FOUT1170"
	})
}

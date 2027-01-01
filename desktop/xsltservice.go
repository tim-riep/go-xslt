package main

import (
	"github.com/tim-riep/go-xslt/desktop/internal/runs"
	"github.com/tim-riep/go-xslt/engine"
)

// XsltService is the Wails service exposed to the frontend for running the
// engine. Its exported methods are bound to TypeScript by the Wails binding
// generator. Project/file management lives in ProjectService.
type XsltService struct{}

// RunTransform compiles and executes an XSLT transformation and returns the
// serialized output together with any diagnostics. req.BaseDir is the project
// directory; the frontend puts the project-relative paths of the two files in
// req.StylesheetURI and req.SourceURI, which are resolved here (inside the project,
// symlinks checked): relative references start at the file they are written in.
func (s *XsltService) RunTransform(req engine.Request) engine.Result {
	return runs.Transform(req)
}

// RunValidate validates an XML instance against one or more XSD schemas
// (version "1.0" or "1.1") and returns the validity plus any diagnostics.
// req.BaseDir is the directory of the first schema file, the first of
// req.Security.AllowedDirs the project directory.
func (s *XsltService) RunValidate(req engine.ValidateRequest) engine.ValidateResult {
	return runs.Validate(req)
}

// RunXPath evaluates a standalone XPath 3.1 expression, optionally against a
// context XML document (req.Source may be empty for expressions needing no
// input, e.g. "1 + 2" or "current-dateTime()").
func (s *XsltService) RunXPath(req engine.XPathRequest) engine.XPathResult {
	return engine.EvalXPath(req)
}

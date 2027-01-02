package engine

import (
	"github.com/tim-riep/go-xslt/internal/fileuri"
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xslt"
)

// Document is an XML document parsed once and used many times: as the source of
// transformations (TransformRequest.Document), as the value of their parameters
// (TransformRequest.ParamDocuments) and as the instance of validations
// (InstanceRequest.Document). Root gives access to its nodes.
//
// A Document is immutable and safe for concurrent use. What a run would change
// in it is done to a tree of the run's own: a stylesheet with xsl:strip-space
// parses the text again, and so does a validation of a document with a DOCTYPE.
type Document struct {
	d *xmltree.Document
}

// DocumentRequest is a document to parse.
type DocumentRequest struct {
	// Source is the text of the document.
	Source string
	// SourceURI is the URI (or file path) Source was read from, its document
	// URI and base URI; see Request.SourceURI.
	SourceURI string
	// BaseDir is the directory from which the relative references of the
	// document (and of its DTD) are resolved when there is no SourceURI, and
	// under which its DTD may name files.
	BaseDir string
	// Security limits the files the DTD may name; the zero value allows those
	// under BaseDir.
	Security Security
}

// ParseDocument parses req.Source. A text that is not a well-formed document
// (with exactly one document element) gives no Document but a diagnostic, with
// the line and column where known. It never panics.
func ParseDocument(req DocumentRequest) (doc *Document, diags []Diagnostic) {
	defer func() {
		if r := recover(); r != nil {
			doc = nil
			diags = []Diagnostic{panicDiag(r, "parse", "internal parser error: ")}
		}
	}()
	req.BaseDir, req.SourceURI = VirtualDir(req.Security, req.BaseDir), req.Security.virtualURI(req.SourceURI)
	dir := fileuri.SourceDir(req.SourceURI, req.BaseDir)
	d, err := xmltree.ParseDocument(req.Source, dir, sourceURIOf(req.SourceURI), FileGuard(req.Security, req.BaseDir))
	if err != nil {
		return nil, []Diagnostic{diagFromErr(xslt.SourceError(err, sourceURIOf(req.SourceURI)), "parse")}
	}
	if !d.WellFormed() {
		return nil, []Diagnostic{{Severity: SeverityError, Phase: "parse",
			Message: "source: a document has exactly one document element and no text outside it"}}
	}
	return &Document{d}, nil
}

// documents puts the documents of tr into e.
func (tr *TransformRequest) documents(e *xslt.Entry) {
	if tr.Document != nil {
		e.Document = tr.Document.d
	}
	if len(tr.ParamDocuments) > 0 {
		e.ParamDocuments = make(map[string]*xmltree.Document, len(tr.ParamDocuments))
		for name, d := range tr.ParamDocuments {
			if d != nil {
				e.ParamDocuments[name] = d.d
			}
		}
	}
}

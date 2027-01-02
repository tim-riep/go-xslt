package engine

import (
	"context"
	"io"
	"io/fs"
	"math"
	"strings"
	"time"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xslt"
)

// Stylesheet is a stylesheet compiled once and run many times — the same
// generated stylesheet against changing data, as an interactive preview does.
//
// A Stylesheet is immutable after Compile and safe for concurrent use: every
// Transform call builds its own run state (variables, key indexes, document
// cache, result tree) and only reads the compiled form.
type Stylesheet struct {
	ss      *xslt.Stylesheet
	src     string
	baseDir string
	fsys    fs.FS // what it was compiled from, if not the system's files
}

// TransformRequest is one run of a compiled Stylesheet. The stylesheet and its
// BaseDir were fixed by Compile.
type TransformRequest struct {
	// Source is the XML input document. May be empty when InitialTemplate is set.
	Source string `json:"source"`
	// SourceURI is the URI (or file path) Source was read from; see
	// Request.SourceURI. Empty: the source is parsed against the Stylesheet's
	// BaseDir.
	SourceURI string `json:"sourceURI,omitempty"`
	// Params are values for global parameters, see Request.Params. Those of
	// static ones belong into the Request given to Compile.
	Params map[string]string `json:"params"`
	// ParamExprs sets parameters to the value of an XPath expression; see
	// Request.ParamExprs.
	ParamExprs map[string]string `json:"paramExprs,omitempty"`
	// InitialTemplate optionally names an xsl:template to invoke first.
	InitialTemplate string `json:"initialTemplate"`
	// EncodeOutput makes TransformTo write the octets of the output encoding;
	// see Request.EncodeOutput.
	EncodeOutput bool `json:"encodeOutput,omitempty"`
	// Document is the source as a parsed document; it wins over Source, and
	// its own SourceURI and BaseDir (DocumentRequest) over those of the run.
	Document *Document `json:"-"`
	// ParamDocuments sets global parameters to the document node of a parsed
	// document, as ParamExprs does with "parse-xml('...')". A name here wins
	// over the same name in ParamExprs and Params. A document that does not
	// match the parameter's declared type is the error XTTE0590.
	ParamDocuments map[string]*Document `json:"-"`
	// ResultDocument asks for the principal result as Result.Document; Output
	// stays empty. It is the tree that parsing the result written as XML would
	// give: nothing of xsl:output (indentation, character maps, a DOCTYPE)
	// applies, and its nodes have no line and column. A result with text or
	// several elements at the top is a document too, though not one to
	// validate. The json and adaptive
	// output methods have no such tree, which is an error. TransformTo ignores
	// it.
	ResultDocument bool `json:"-"`
	// OutputAndDocument asks for the principal result in both forms from one
	// run: Result.Output is what it is without this field, and Result.Document
	// what ResultDocument gives. The run fails where a run for one of the two
	// would (so also with the json and adaptive output methods), and the
	// result counts once for Limits.MaxOutputBytes, by the larger form. It
	// wins over ResultDocument; TransformTo ignores it.
	OutputAndDocument bool `json:"-"`
	// Security limits which files (under the Stylesheet's BaseDir) and
	// network resources this run may read; the zero value allows files under
	// BaseDir only, and no network. The compile itself was limited by the
	// Security of the Request given to Compile. Without a FileSystem, a run reads
	// the one the stylesheet was compiled with, if there was one.
	Security Security `json:"security"`
	// Limits bounds what this run may execute; the zero value takes the
	// defaults.
	Limits Limits `json:"limits"`
}

// Compile compiles req.Stylesheet (resolving xsl:import/xsl:include against
// req.BaseDir) without running it. Source and InitialTemplate of req are
// ignored — they belong to each Transform call —, and of Params and ParamExprs all
// but the values for static parameters. On failure the returned
// Stylesheet is nil and the diagnostics carry the error with its line and
// column in the stylesheet. It never panics.
func Compile(req Request) (*Stylesheet, []Diagnostic) {
	return CompileContext(context.Background(), req)
}

// CompileContext is Compile that stops when ctx is done: a static variable, a
// use-when condition or a shadow attribute can take as long as any expression.
func CompileContext(ctx context.Context, req Request) (sheet *Stylesheet, diags []Diagnostic) {
	defer func() {
		if r := recover(); r != nil {
			sheet = nil
			diags = []Diagnostic{panicDiag(r, "compile", "internal engine error: ")}
		}
	}()
	if req.Stylesheet == "" {
		return nil, []Diagnostic{{Severity: SeverityError, Code: "XTSE0010", Phase: "parse", Message: "empty stylesheet"}}
	}
	req.place()
	ss, err := xslt.CompileWith(req.Stylesheet, req.BaseDir, compileOptions(ctx, req))
	if err != nil {
		return nil, compileDiags(err)
	}
	return &Stylesheet{ss: ss, src: req.Stylesheet, baseDir: req.BaseDir, fsys: req.Security.FileSystem}, nil
}

// place puts the paths of tr where the file system of the run has them, and gives the
// stylesheet's base directory there. A run that names no file system reads the one the
// stylesheet was compiled from: its base directory means nothing anywhere else, where
// "/" would be all there is.
func (s *Stylesheet) place(tr *TransformRequest) (baseDir string) {
	if tr.Security.FileSystem == nil {
		tr.Security.FileSystem = s.fsys
	}
	tr.SourceURI = tr.Security.virtualURI(tr.SourceURI)
	return VirtualDir(tr.Security, s.baseDir)
}

// Transform runs the compiled stylesheet. It never panics: errors, including
// runtime errors with the position of the stylesheet instruction that raised
// them where known, are reported as Diagnostics.
func (s *Stylesheet) Transform(tr TransformRequest) Result {
	return s.TransformContext(context.Background(), tr)
}

// TransformContext is Transform that stops when ctx is done, like the
// package-level TransformContext.
func (s *Stylesheet) TransformContext(ctx context.Context, tr TransformRequest) (res Result) {
	start := time.Now()
	defer s.finish(&res, start)
	values, d := checkParamExprs(ctx, tr.ParamExprs)
	if len(d) > 0 {
		return Result{Diagnostics: d}
	}
	baseDir := s.place(&tr)
	files := guardUntil(ctx, tr.Security, baseDir)
	entry := xslt.Entry{SourceURI: sourceURIOf(tr.SourceURI), Template: tr.InitialTemplate, Params: tr.Params, ParamSelects: tr.ParamExprs, ParamResults: values, Fetcher: files.Network(), Files: files, Limits: tr.Limits.internal(), Context: ctx, ResultDocument: tr.ResultDocument, OutputAndDocument: tr.OutputAndDocument}
	tr.documents(&entry)
	var msgs []string
	entry.Messages = &msgs
	if !tr.ResultDocument && !tr.OutputAndDocument { // a document shares names with the source
		entry.SourceMemory = xmltree.NewParseMemory()
	}
	rr, err := s.ss.TransformEntry(tr.Source, entry, baseDir)
	if err != nil {
		return Result{Messages: msgs, Diagnostics: []Diagnostic{diagFromErr(err, "run")}}
	}
	res = Result{Output: rr.Output, Encoding: rr.Encoding, Method: rr.Method, Messages: rr.Messages}
	if rr.Document != nil {
		res.Document = &Document{rr.Document}
	}
	for _, sec := range rr.Secondary {
		res.SecondaryOutputs = append(res.SecondaryOutputs, SecondaryOutput{Href: sec.Href, Content: sec.Content, Method: sec.Method, Encoding: sec.Encoding})
	}
	if entry.SourceMemory != nil {
		entry.SourceMemory.Release() // the result holds texts only
	}
	if err := tr.Limits.checkOutputSize(0, res); err != nil {
		return Result{Messages: msgs, Diagnostics: []Diagnostic{diagFromErr(err, "run")}}
	}
	return res
}

// TransformTo is Transform writing the principal result to w (Output stays
// empty); see the package-level TransformTo.
func (s *Stylesheet) TransformTo(w io.Writer, tr TransformRequest) Result {
	return s.TransformToContext(context.Background(), w, tr)
}

// TransformToContext is TransformTo that stops when ctx is done.
func (s *Stylesheet) TransformToContext(ctx context.Context, w io.Writer, tr TransformRequest) (res Result) {
	start := time.Now()
	defer s.finish(&res, start)
	values, d := checkParamExprs(ctx, tr.ParamExprs)
	if len(d) > 0 {
		return Result{Diagnostics: d}
	}
	baseDir := s.place(&tr)
	files := guardUntil(ctx, tr.Security, baseDir)
	entry := xslt.Entry{SourceURI: sourceURIOf(tr.SourceURI), Template: tr.InitialTemplate, Params: tr.Params, ParamSelects: tr.ParamExprs, ParamResults: values, Fetcher: files.Network(), Files: files, Limits: tr.Limits.internal(), Context: ctx, EncodeOutput: tr.EncodeOutput}
	tr.documents(&entry)
	var msgs []string
	entry.Messages = &msgs
	lw := &limitWriter{w: w, max: math.MaxInt64}
	if tr.Limits.MaxOutputBytes > 0 {
		lw.max = tr.Limits.MaxOutputBytes
	}
	entry.SourceMemory = xmltree.NewParseMemory()
	rr, err := s.ss.TransformEntryTo(lw, tr.Source, entry, baseDir, chunkableStylesheet(s.src))
	if err != nil {
		return Result{Messages: msgs, Diagnostics: []Diagnostic{diagFromErr(err, "run")}}
	}
	res = Result{Encoding: rr.Encoding, Method: rr.Method, Messages: rr.Messages}
	for _, sec := range rr.Secondary {
		res.SecondaryOutputs = append(res.SecondaryOutputs, SecondaryOutput{Href: sec.Href, Content: sec.Content, Method: sec.Method, Encoding: sec.Encoding})
	}
	entry.SourceMemory.Release()
	if err := tr.Limits.checkOutputSize(lw.n, res); err != nil {
		return Result{Messages: msgs, Diagnostics: []Diagnostic{diagFromErr(err, "run")}}
	}
	return res
}

// TransformFromReader is Transform with the source read from src (tr.Source is
// ignored); a read failure is reported as a diagnostic.
func (s *Stylesheet) TransformFromReader(src io.Reader, tr TransformRequest) (res Result) {
	var sb strings.Builder
	if _, err := io.Copy(&sb, src); err != nil {
		return Result{Diagnostics: []Diagnostic{{Severity: SeverityError, Code: "IO", Phase: "read",
			Message: "reading source: " + err.Error()}}}
	}
	tr.Source, tr.Document = sb.String(), nil
	return s.Transform(tr)
}

func (s *Stylesheet) finish(res *Result, start time.Time) {
	if r := recover(); r != nil {
		res.Diagnostics = append(res.Diagnostics, panicDiag(r, "run", "internal engine error: "))
	}
	res.DurationMs = time.Since(start).Milliseconds()
}

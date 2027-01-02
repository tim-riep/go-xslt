// Package engine is the stable public facade for the XSLT processor.
//
// The GUI service layer and the conformance test harness depend ONLY on this
// package. Everything behind it (xdm, xmltree, xpath, xslt) may be rewritten
// freely without breaking callers.
package engine

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/tim-riep/go-xslt/internal/catalog"
	"github.com/tim-riep/go-xslt/internal/fileuri"
	"github.com/tim-riep/go-xslt/internal/fsaccess"
	"github.com/tim-riep/go-xslt/internal/netfetch"
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
	"github.com/tim-riep/go-xslt/internal/xslt"
)

// Security says which local files and which network resources a run may read.
// The zero value is the safe default: files under BaseDir only, no network.
// A stylesheet, an expression, a schema and a source document are often
// untrusted: unrestricted file access would let them read anything the
// process can (keys, configuration) and copy it into the output, and network
// access would let them reach internal services or send data away in a URL.
// Only the caller widens these limits, never the input.
type Security struct {
	// AllowedDirs are further directories (with their subdirectories) whose
	// files may be read, besides BaseDir.
	AllowedDirs []string `json:"allowedDirs,omitempty"`
	// AllowAllFiles lifts the file restriction entirely: any path the
	// process can read, as before this option existed. Only for trusted
	// input.
	AllowAllFiles bool `json:"allowAllFiles,omitempty"`
	// AllowNetwork lets document(), fn:doc, fn:doc-available,
	// fn:unparsed-text(-lines/-available), fn:collection members and
	// xsl:source-document retrieve http and https URIs, and the modules of a
	// stylesheet and the documents of a schema be read from there (xsl:import,
	// xsl:include, xsl:import-schema, xs:import, xs:include,
	// xsi:schemaLocation). What a document from the network refers to by a
	// relative reference is looked for on the network, too. Off by default, in
	// which case such a URI is an unavailable resource. A document retrieved
	// over the network is parsed without reading any external DTD or entity
	// files.
	AllowNetwork bool `json:"allowNetwork"`
	// AllowedHosts, when non-empty, limits network access to these host
	// names; a leading "." also admits every subdomain (".example.com").
	// Redirects are checked against the same list.
	AllowedHosts []string `json:"allowedHosts,omitempty"`
	// Catalogs are the paths of XML catalogs (OASIS XML Catalogs 1.1), which say
	// what local file stands for a URI: the module an xsl:import names, a schema
	// document, a DTD (by its public identifier, too), the argument of fn:doc or
	// fn:unparsed-text. They are asked first, in the given order, and need no
	// network access. What their entries lead to may be read: the files they
	// name, and everything in the directories of their rewrite entries.
	Catalogs []string `json:"catalogs,omitempty"`
	// FileSystem, when set, is read instead of the files of the operating system:
	// an fstest.MapFS or an fs.FS of the program's own for documents kept in memory
	// or a database, an embed.FS, a zip archive, or os.Root.FS. Everything a
	// stylesheet, schema or document names is looked for there and nowhere else, and
	// so are Catalogs and Request.Packages.
	//
	// Its root is the path "/" ("file:///" as a URI), and BaseDir, AllowedDirs,
	// Catalogs and the file paths of a request (SourceURI, StylesheetURI) are
	// slash-separated paths from there: "jobs/42" and "/jobs/42" are the same. What may
	// be read is limited as ever, to BaseDir and AllowedDirs; without a BaseDir, or with
	// AllowAllFiles, it is the whole file system.
	//
	// It has to be safe for concurrent use where the runs are concurrent, and its
	// files are read anew by every run. What links in it lead to is its own affair:
	// os.DirFS follows those that leave the directory, os.Root.FS does not.
	FileSystem fs.FS `json:"-"`
	// AllowParseXMLEntities lets the text given to fn:parse-xml name files: an
	// external DTD and external entities, resolved against the static base URI
	// (F&O 3.1 §14.7.1) and limited by this Security like every other file. Off by
	// default, for such a text often comes from a message of somebody else. (Off, the
	// DTD is passed over, and a reference to an external entity is the error FODC0006.)
	AllowParseXMLEntities bool `json:"allowParseXMLEntities,omitempty"`
	// AllowXInclude has the xi:include elements of documents replaced by what they
	// name (XInclude 1.0), limited by this Security like every other file: those of
	// the source, of an instance to validate and of what doc(), document(),
	// collection() and xsl:source-document read, not those of stylesheets and
	// schemas. Such a document is never streamed. Off by default: then xi:include is an
	// element like any other.
	AllowXInclude bool `json:"allowXInclude,omitempty"`
}

// FileGuard is the file guard for a run of s rooted at baseDir: reads are
// confined to baseDir and s.AllowedDirs (no BaseDir and no AllowedDirs: no
// file reads at all), unless s.AllowAllFiles, and what is on the network is read only
// with s.AllowNetwork.
// It is a function rather than a method so it does not show up on the public
// engine.Security / xsd.Security alias.
func FileGuard(s Security, baseDir string) *fsaccess.Guard {
	g := fsaccess.All()
	if !s.AllowAllFiles {
		dirs := append([]string{baseDir}, s.AllowedDirs...)
		if s.FileSystem != nil {
			for i, d := range dirs {
				if i == 0 || strings.TrimSpace(d) != "" {
					dirs[i] = VirtualDir(s, d)
				}
			}
		}
		g = fsaccess.New(dirs...)
	}
	g = g.WithFileSystem(s.FileSystem)
	if len(s.Catalogs) > 0 {
		names := s.Catalogs
		if s.FileSystem != nil {
			names = make([]string, len(s.Catalogs))
			for i, n := range s.Catalogs {
				names[i] = fsaccess.Place(fileuri.Local(strings.TrimSpace(n)))
			}
		}
		g = g.WithCatalog(catalog.LoadFrom(names, g))
	}
	if s.AllowParseXMLEntities {
		g = g.WithTextEntities()
	}
	if s.AllowXInclude {
		g = g.WithXInclude()
	}
	return g.WithNetwork(s.fetcher())
}

// VirtualDir is the directory dir as the engine names it: of s.FileSystem, if there is
// one ("" being its root), else dir as it is. A second call changes nothing.
func VirtualDir(s Security, dir string) string {
	if s.FileSystem == nil {
		return dir
	}
	return fsaccess.Place(strings.TrimSpace(dir))
}

// virtualURI is VirtualDir for a SourceURI or StylesheetURI, which may be a URI or empty.
func (s Security) virtualURI(uri string) string {
	if u := strings.TrimSpace(uri); s.FileSystem != nil && u != "" && !fileuri.HasScheme(u) {
		return fsaccess.Place(u)
	}
	return uri
}

// place puts the paths of req where s.FileSystem has them.
func (req *Request) place() {
	s := req.Security
	req.BaseDir = VirtualDir(s, req.BaseDir)
	req.SourceURI, req.StylesheetURI = s.virtualURI(req.SourceURI), s.virtualURI(req.StylesheetURI)
}

// guardUntil is FileGuard for a call that ends with ctx: so do its retrievals.
func guardUntil(ctx context.Context, s Security, baseDir string) *fsaccess.Guard {
	g := FileGuard(s, baseDir)
	g.Network().Until(ctx)
	return g
}

// fetcher is the per-run retriever for s, nil when s allows no network access.
func (s Security) fetcher() *netfetch.Fetcher {
	return netfetch.New(netfetch.Policy{AllowNetwork: s.AllowNetwork, AllowedHosts: s.AllowedHosts})
}

// Request is a single transformation request.
type Request struct {
	// Stylesheet is the XSLT source text. When it is empty, Transform and
	// TransformTo use the stylesheet the Source embeds and names in an
	// <?xml-stylesheet type="text/xsl" href="#id"?> processing instruction
	// (XSLT 3.0 §3.13): the element with that ID, compiled as a module of its
	// own.
	Stylesheet string `json:"stylesheet"`
	// Source is the XML input document. May be empty when InitialTemplate is set.
	Source string `json:"source"`
	// Params are values for the stylesheet's global parameters, as untyped text,
	// by name: "local" for a parameter of that name in any namespace, or
	// "{uri}local" (also "Q{uri}local") for exactly one. A parameter declared
	// static="yes" takes its value here too, when the stylesheet is compiled.
	Params map[string]string `json:"params"`
	// ParamExprs sets global parameters to the value of an XPath expression,
	// so they can be typed: "5", "xs:date('2026-01-31')", "map{'a': 1}",
	// "parse-xml('<x/>')". The expression is evaluated without a context
	// item; a name here wins over the same name in Params.
	ParamExprs map[string]string `json:"paramExprs,omitempty"`
	// InitialTemplate optionally names an xsl:template to invoke first
	// (xsl:initial-template) instead of matching against the source root.
	InitialTemplate string `json:"initialTemplate"`
	// BaseDir is the workspace directory used to resolve relative URIs in
	// xsl:import/xsl:include, document()/doc(), unparsed-text(), and the
	// hrefs of xsl:result-document (returned in SecondaryOutputs; nothing is
	// written to disk). Empty disables disk resolution.
	BaseDir string `json:"baseDir"`
	// EncodeOutput makes TransformTo write the octets of the output encoding
	// the stylesheet asks for (xsl:output/@encoding), which is what the XML
	// declaration of the result names. Without it w receives UTF-8 text
	// whatever the declaration says. No effect on Transform, whose Output is
	// a Go string (see EncodeText).
	EncodeOutput bool `json:"encodeOutput,omitempty"`
	// StylesheetURI is the URI (or file path) Stylesheet was read from. It becomes
	// the static base URI of its expressions (fn:static-base-uri) and the base of
	// the relative references they resolve, as doc('x.xml'); BaseDir, which should
	// be its directory, stays the base of xsl:import, xsl:include and of result
	// documents, and what Security allows. Empty: BaseDir is the static base URI.
	StylesheetURI string `json:"stylesheetURI,omitempty"`
	// SourceURI is the URI (or file path) the Source document was read from.
	// It becomes the document URI and the base URI of the source document
	// (fn:document-uri, fn:base-uri, and relative references resolved from
	// it). Empty: the source is parsed against BaseDir, as before. BaseDir
	// stays the base of the stylesheet and of everything it imports.
	SourceURI string `json:"sourceURI,omitempty"`
	// Security limits which files and network resources the run may read;
	// the zero value allows files under BaseDir only, and no network.
	Security Security `json:"security"`
	// Features turns on optional XSLT 3.0 capabilities for this stylesheet;
	// the zero value is a basic XSLT 3.0 processor.
	Features Features `json:"features"`
	// Limits bounds what the run may execute; the zero value takes the
	// defaults.
	Limits Limits `json:"limits"`
	// Packages are the library packages that xsl:use-package, and fn:transform
	// with its package-name option, can find (XSLT 3.0 §3.5). The stylesheet
	// itself may be a package too.
	Packages []Package `json:"-"`
}

// Package is a library package a stylesheet can use. Naming its file here allows
// it to be read; what the package itself reads (its xsl:import and xsl:include)
// is checked by Security like every other file, so a package outside BaseDir that
// has several files needs its directory in Security.AllowedDirs.
type Package struct {
	// Path is the file of the xsl:package element. A relative one starts at the
	// working directory of the process.
	Path string
	// Name and Version identify the package; empty, they are taken from the
	// name and package-version attributes of its xsl:package. With several
	// versions of a package, xsl:use-package takes the highest that fits its
	// package-version attribute.
	Name    string
	Version string
}

// Limits bounds one transformation, including the transformations it starts
// itself with fn:transform, which spend from the same budget. A run that
// exceeds a limit stops with the error XPDY0130 ("implementation limit
// exceeded"). A zero field takes the default.
type Limits struct {
	// MaxSteps is the number of instructions the run may execute (default
	// 20,000,000), which bounds an endless loop such as an unbounded
	// xsl:iterate.
	MaxSteps int64 `json:"maxSteps"`
	// MaxDepth is how deeply instructions, templates and functions may nest
	// (default 10,000), which bounds endless recursion. It can only lower the
	// default: deeper recursion could overflow the Go stack, which ends the
	// whole process.
	MaxDepth int `json:"maxDepth"`
	// MaxOutputBytes, when positive, bounds the serialized results: the
	// principal result and the xsl:result-document outputs together. With
	// TransformTo the writer receives no more than that.
	MaxOutputBytes int64 `json:"maxOutputBytes"`
}

// errOutputLimit is the error of a run whose results exceed MaxOutputBytes.
func errOutputLimit(max int64) error {
	return fmt.Errorf("err:XPDY0130: the results are larger than the limit of %d bytes", max)
}

// checkOutputSize reports a result over l.MaxOutputBytes; written is what
// already went to a TransformTo writer.
func (l Limits) checkOutputSize(written int64, res Result) error {
	if l.MaxOutputBytes <= 0 {
		return nil
	}
	n := int64(len(res.Output))
	if res.Document != nil { // the same result, perhaps in both forms
		n = max(n, int64(res.Document.d.Size()))
	}
	n += written
	for _, s := range res.SecondaryOutputs {
		n += int64(len(s.Content))
	}
	if n > l.MaxOutputBytes {
		return errOutputLimit(l.MaxOutputBytes)
	}
	return nil
}

// limitWriter passes at most max bytes on to w and fails the write that
// would exceed them.
type limitWriter struct {
	w      io.Writer
	max, n int64
}

func (lw *limitWriter) Write(p []byte) (int, error) {
	if lw.n+int64(len(p)) > lw.max {
		return 0, errOutputLimit(lw.max)
	}
	n, err := lw.w.Write(p)
	lw.n += int64(n)
	return n, err
}

// checkParamExprs reports an expression of ParamExprs that does not
// evaluate. The engine would otherwise fall back to the Params text for it
// without a word; it evaluates them the same way, without a context item.
func checkParamExprs(ctx context.Context, exprs map[string]string) (map[string]xpath.Object, []Diagnostic) {
	if len(exprs) == 0 {
		return nil, nil
	}
	var diags []Diagnostic
	values := make(map[string]xpath.Object, len(exprs))
	for _, name := range slices.Sorted(maps.Keys(exprs)) {
		p, err := xpath.Parse(exprs[name])
		if err == nil {
			values[name], err = p.Eval(&xpath.Context{NoFocus: true, Interrupt: interrupt(ctx)})
		}
		if err != nil {
			d := xpathDiag("parse", err)
			if d.Code == "" {
				d.Code = "XPST0003"
			}
			d.Message = fmt.Sprintf("parameter $%s: %s", name, d.Message)
			diags = append(diags, d)
		}
	}
	return values, diags
}

// interrupt is the Interrupt hook of an XPath evaluation under ctx: nil where it
// can never be cancelled.
func interrupt(ctx context.Context) func() error {
	if ctx.Done() == nil {
		return nil
	}
	polls := 0
	return func() error {
		polls++
		if polls&1023 == 0 && ctx.Err() != nil {
			return fmt.Errorf("evaluation stopped: %w", ctx.Err())
		}
		return nil
	}
}

func (l Limits) internal() xslt.Limits {
	return xslt.Limits{MaxSteps: l.MaxSteps, MaxDepth: l.MaxDepth}
}

// Features are the optional XSLT 3.0 capabilities (XSLT 3.0 §26) a
// stylesheet is compiled with. Each is off by default and applies only to the
// stylesheet of the request, so differently configured stylesheets can run at
// the same time. Streamed execution (xsl:source-document streamable="yes",
// streamable modes) is always available and needs no switch.
type Features struct {
	// SchemaAware makes the processor schema-aware: xsl:import-schema,
	// validation through [xsl:]validation and [xsl:]type, typed nodes, and
	// system-property('xsl:is-schema-aware') = "yes". Without it,
	// xsl:import-schema is a compile error.
	SchemaAware bool `json:"schemaAware"`
	// BackwardsCompatible enables XSLT 1.0 backwards-compatible processing
	// (§3.9.1) wherever [xsl:]version is below 2.0: the first-item rule of
	// xsl:value-of, XPath 1.0 conversions in arithmetic and comparisons, and
	// so on. Without it, a version="1.0" stylesheet runs under XSLT 3.0
	// rules.
	BackwardsCompatible bool `json:"backwardsCompatible"`
	// StrictStreaming makes every construct declared streamable that cannot
	// be proven guaranteed-streamable (§19) a compile error, XTSE3430.
	// Without it, such a construct runs with the whole document in memory.
	StrictStreaming bool `json:"strictStreaming"`
}

// compileOptions are the internal compile settings for a request.
func compileOptions(ctx context.Context, req Request) xslt.CompileOptions {
	feat := req.Features
	var pkgs []xslt.PackageSource
	for _, p := range req.Packages {
		path := p.Path
		if req.Security.FileSystem != nil {
			path = fsaccess.Place(path)
		}
		pkgs = append(pkgs, xslt.PackageSource{Name: p.Name, Version: p.Version, Path: path})
	}
	return xslt.CompileOptions{
		Files:     guardUntil(ctx, req.Security, req.BaseDir),
		Packages:  pkgs,
		AllErrors: true,
		Context:   ctx,
		URI:       sourceURIOf(req.StylesheetURI),

		StaticParams: staticParams(req),
		Features: &xslt.Features{
			SchemaAware:         feat.SchemaAware,
			BackwardsCompatible: feat.BackwardsCompatible,
			StrictStreaming:     feat.StrictStreaming,
			StreamingClaim:      true,
		},
	}
}

// staticParams are the values of the request's parameters as XPath expressions,
// for those of them the stylesheet declares static="yes": what is static is
// settled when it is compiled (XSLT 3.0 §9.5).
func staticParams(req Request) map[string]string {
	if len(req.Params)+len(req.ParamExprs) == 0 {
		return nil
	}
	exprs := make(map[string]string, len(req.Params)+len(req.ParamExprs))
	for name, value := range req.Params {
		exprs[name] = "Q{http://www.w3.org/2001/XMLSchema}untypedAtomic('" + strings.ReplaceAll(value, "'", "''") + "')"
	}
	for name, expr := range req.ParamExprs {
		exprs[name] = expr
	}
	return exprs
}

// SecondaryOutput is a result produced by xsl:result-document.
type SecondaryOutput struct {
	Href    string `json:"href"`
	Content string `json:"content"`
	Method  string `json:"method"`
	// Encoding is the document's output encoding (xsl:output/@encoding);
	// Content is a Go string whatever it says. EncodeText makes the octets.
	Encoding string `json:"encoding"`
}

// EncodeText returns text in the named encoding, for writing an output to a
// file: Result.Output or SecondaryOutput.Content, whose XML declaration names
// their Encoding. An unknown name is UTF-8.
func EncodeText(text, encoding string) ([]byte, error) {
	var b bytes.Buffer
	w := xmltree.NewOutputWriter(&b, encoding, true)
	if _, err := io.WriteString(w, text); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Severity levels for diagnostics.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
)

// Diagnostic is a single error or warning produced while compiling or running
// a transformation. Line/Col are 1-based; 0 means "unknown".
type Diagnostic struct {
	Severity string `json:"severity"`
	Line     int    `json:"line"`
	Col      int    `json:"col"`
	// Code is a W3C-style error code where known (e.g. "XPST0003").
	Code    string `json:"code"`
	Message string `json:"message"`
	// Phase is where the diagnostic originated: "parse", "compile" or "run".
	Phase string `json:"phase"`
	// Rule is the rule identifier (msg:message/@rule) of a failed XSD
	// assertion; empty when not applicable.
	Rule string `json:"rule,omitempty"`
	// Path locates the element a failed XSD assertion was evaluated on, e.g.
	// /Doc[1]/Item[2]; empty when not applicable.
	Path string `json:"path,omitempty"`
	// Particle is the element declaration a content-model error refers to, as
	// an expanded name ({namespace}local); empty otherwise.
	Particle string `json:"particle,omitempty"`
	// Kind tells content-model errors apart: "missing", "too-many",
	// "unexpected" or "order"; empty otherwise.
	Kind string `json:"kind,omitempty"`
	// Document is the schema document Line and Col are a place in, for an
	// error of a schema set that is not in its first document: the path it was
	// read from, relative to BaseDir, or "Schemas[n]" for the n-th supplied as
	// text (from 0). For an error in a stylesheet module that is not the first
	// one: the path of its file. For a source document that cannot be parsed: its
	// SourceURI, or "Source" without one. Empty otherwise.
	Document string `json:"document,omitempty"`
}

// Result is the outcome of a transformation. Output holds the serialized
// result tree; Diagnostics holds any errors/warnings. When a fatal error
// occurs, Output is empty and Diagnostics contains at least one error.
type Result struct {
	Output      string       `json:"output"`
	Diagnostics []Diagnostic `json:"diagnostics"`
	// DurationMs is wall-clock transform time in milliseconds.
	DurationMs int64 `json:"durationMs"`
	// Method is the effective output method ("xml", "html", "text", "json").
	Method string `json:"method"`
	// Encoding is the output encoding (xsl:output/@encoding, else UTF-8).
	// Output is a Go string whatever it says; see EncodeText and
	// Request.EncodeOutput.
	Encoding string `json:"encoding"`
	// Messages holds text emitted by xsl:message.
	Messages []string `json:"messages"`
	// SecondaryOutputs holds documents produced by xsl:result-document.
	SecondaryOutputs []SecondaryOutput `json:"secondaryOutputs"`
	// Document is the principal result of a run with
	// TransformRequest.ResultDocument or OutputAndDocument.
	Document *Document `json:"-"`
}

// HasErrors reports whether the result contains any error-severity diagnostic.
func (r Result) HasErrors() bool {
	for _, d := range r.Diagnostics {
		if d.Severity == SeverityError {
			return true
		}
	}
	return false
}

// Transform runs req and returns the result. It never panics: any internal
// panic is recovered and surfaced as an error diagnostic, so a partially
// implemented engine can never crash the host application.
func Transform(req Request) Result { return TransformContext(context.Background(), req) }

// TransformContext is Transform that stops when ctx is done — a deadline, a
// cancelled request: the run ends with an error diagnostic whose message
// names ctx.Err(). The check is made every 1024 instructions and inside long
// XPath evaluations, so a run stops within moments of the cancellation.
func TransformContext(ctx context.Context, req Request) (res Result) {
	start := time.Now()
	defer func() {
		if r := recover(); r != nil {
			res.Diagnostics = append(res.Diagnostics, panicDiag(r, "run", "internal engine error: "))
		}
		res.DurationMs = time.Since(start).Milliseconds()
	}()

	return run(ctx, req)
}

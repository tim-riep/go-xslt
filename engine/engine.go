// Package engine runs XSLT 3.0 transformations, XPath 3.1 expressions and
// XSD 1.0/1.1 validation in pure Go: Transform and TransformTo run a
// stylesheet, Compile prepares one for many runs, EvalXPath evaluates an
// expression, Validate checks a document against schemas and CompileSchema
// prepares schemas for many documents. Every entry point reports problems as
// Diagnostics instead of panicking, and every run has a Context variant for
// cancellation.
package engine

import (
	"context"
	"io"

	"github.com/tim-riep/go-xslt/internal/engine"
)

type (
	// Request is one transformation: the stylesheet, the source document,
	// parameters, the initial template/mode, and the security, limit and
	// feature settings.
	Request = engine.Request
	// TransformRequest is a run of an already compiled Stylesheet: the
	// per-run parts of a Request.
	TransformRequest = engine.TransformRequest
	// Security limits the files and network resources a run may read.
	Security = engine.Security
	// Features turns on optional XSLT 3.0 capabilities (schema awareness,
	// XSLT 1.0 backwards compatibility, strict streaming) per stylesheet.
	Features = engine.Features
	// Package is a library package that xsl:use-package can find
	// (Request.Packages).
	Package = engine.Package
	// Limits bounds what a run may execute (instruction steps, nesting depth).
	Limits = engine.Limits
	// Stylesheet is a stylesheet compiled once by Compile and run many times.
	Stylesheet = engine.Stylesheet
	// Document is a parsed document that any number of runs, also concurrent
	// ones, take in place of a text (ParseDocument).
	Document = engine.Document
	// Node is a node of a Document, to read only (Document.Root).
	Node = engine.Node
	// NodeKind says what a Node is: NodeElement, NodeText, …
	NodeKind = engine.NodeKind
	// Name is the name of an element or an attribute.
	Name = engine.Name
	// DocumentRequest is the text of a Document and where it comes from.
	DocumentRequest = engine.DocumentRequest
	// Result is the outcome of a transformation: the principal output, the
	// documents written by xsl:result-document, messages and Diagnostics.
	Result = engine.Result
	// Diagnostic is an error or warning, with its W3C error code and, where
	// known, the line and column it refers to.
	Diagnostic = engine.Diagnostic
	// SecondaryOutput is a document written by xsl:result-document.
	SecondaryOutput = engine.SecondaryOutput

	// ValidateRequest is one schema validation: the instance document, the
	// schemas, the XSD version and the security settings.
	ValidateRequest = engine.ValidateRequest
	// ValidateResult says whether the instance is valid and lists every
	// error found, in document order.
	ValidateResult = engine.ValidateResult
	// Schema is a schema set compiled once by CompileSchema, used to validate
	// many instances.
	Schema = engine.Schema
	// InstanceRequest is one validation with a compiled Schema: the
	// per-instance parts of a ValidateRequest.
	InstanceRequest = engine.InstanceRequest
	// XSDVersion selects XSD 1.0 or XSD 1.1 validation.
	XSDVersion = engine.XSDVersion

	// XPathRequest is one standalone XPath 3.1 evaluation: the expression,
	// an optional context document, namespace and variable bindings.
	XPathRequest = engine.XPathRequest
	// XPathResult is the value of an XPath evaluation, as a string and as
	// a list of items.
	XPathResult = engine.XPathResult
	// XPathItem is one item of an XPath result with its type.
	XPathItem = engine.XPathItem
)

// Severities of a Diagnostic.
const (
	SeverityError   = engine.SeverityError
	SeverityWarning = engine.SeverityWarning
)

// Kinds of a Node; NodeNone is that of the zero Node, "no such node".
const (
	NodeNone      = engine.NodeNone
	NodeDocument  = engine.NodeDocument
	NodeElement   = engine.NodeElement
	NodeAttribute = engine.NodeAttribute
	NodeText      = engine.NodeText
	NodeComment   = engine.NodeComment
	NodePI        = engine.NodePI
)

// XSD versions for ValidateRequest.
const (
	XSD10 = engine.XSD10
	XSD11 = engine.XSD11
)

// Transform runs req and returns the result. It never panics; errors are
// reported as Diagnostics on the Result.
func Transform(req Request) Result { return engine.Transform(req) }

// TransformContext is Transform that stops when ctx is done — a deadline, a
// cancelled request. The run then ends with an error diagnostic that names
// ctx.Err(). Cancellation is checked every 1024 instructions and inside long
// XPath evaluations, so a run stops shortly after ctx is done.
func TransformContext(ctx context.Context, req Request) Result {
	return engine.TransformContext(ctx, req)
}

// TransformTo runs req and writes the principal result to w rather than
// returning it in Result.Output, which stays empty; every other field is
// populated exactly as Transform populates it. A result large enough to matter
// never exists as one string, and when the stylesheet allows it the result tree
// is serialized and released while it is built — so a transformation that
// streams a large xsl:source-document through to its output runs in bounded
// memory on both sides. It never panics; errors are reported as Diagnostics.
//
// w receives UTF-8 text; set Request.EncodeOutput for the octets of the output
// encoding the stylesheet asks for.
func TransformTo(w io.Writer, req Request) Result { return engine.TransformTo(w, req) }

// EncodeText returns text in the named encoding, for writing Result.Output or
// SecondaryOutput.Content to a file: the XML declaration they begin with names
// their Encoding, while the Go string itself is UTF-8. An encoding the engine
// cannot write (never one a Result names) is taken as UTF-8.
func EncodeText(text, encoding string) ([]byte, error) { return engine.EncodeText(text, encoding) }

// TransformToContext is TransformTo that stops when ctx is done, like
// TransformContext.
func TransformToContext(ctx context.Context, w io.Writer, req Request) Result {
	return engine.TransformToContext(ctx, w, req)
}

// TransformFromReader is Transform with the source document read from src
// instead of req.Source (ignored), avoiding the extra copy a caller would
// otherwise pay converting their own io.Reader into a string before calling
// Transform. It never panics; errors (including a read failure on src) are
// reported as Diagnostics.
func TransformFromReader(src io.Reader, req Request) Result {
	return engine.TransformFromReader(src, req)
}

// TransformFromReaderContext is TransformFromReader that stops when ctx is done. A
// read that blocks is not interrupted: that is up to src.
func TransformFromReaderContext(ctx context.Context, src io.Reader, req Request) Result {
	return engine.TransformFromReaderContext(ctx, src, req)
}

// Validate validates an XML instance against XSD 1.0/1.1 schemas. It never
// panics; errors are reported as Diagnostics with Valid=false.
func Validate(req ValidateRequest) ValidateResult { return engine.Validate(req) }

// ValidateContext is Validate that stops when ctx is done, like
// TransformContext.
func ValidateContext(ctx context.Context, req ValidateRequest) ValidateResult {
	return engine.ValidateContext(ctx, req)
}

// CompileSchema compiles req.Schemas (xs:import, xs:include, xs:redefine and
// xs:override resolved against req.BaseDir) without validating anything, so
// the same schema can then validate many instances: Schema.Validate and
// Schema.ValidateContext, with the results Validate gives. A *Schema is
// immutable and safe for concurrent use, and the schema files are not read
// again.
//
// Schemas, Version, BaseDir and Security of req belong to the compiled schema;
// BaseDir and Security also govern the schema documents an instance names
// itself in xsi:schemaLocation. Instance, Language and MaxErrors are ignored;
// they belong to each validation (InstanceRequest). Without Schemas, every
// instance is validated by the documents it names itself, as in Validate.
//
// On failure the Schema is nil and the diagnostics carry the error with its
// line and column in the schema document, where known. It never panics.
func CompileSchema(req ValidateRequest) (*Schema, []Diagnostic) { return engine.CompileSchema(req) }

// CompileSchemaContext is CompileSchema that stops when ctx is done while a schema
// document is retrieved from the network (Security.AllowNetwork).
func CompileSchemaContext(ctx context.Context, req ValidateRequest) (*Schema, []Diagnostic) {
	return engine.CompileSchemaContext(ctx, req)
}

// EvalXPath evaluates a standalone XPath 3.1 expression, optionally against an
// XML context document (req.Source). It never panics; errors are reported as
// Diagnostics.
func EvalXPath(req XPathRequest) XPathResult { return engine.EvalXPath(req) }

// EvalXPathContext is EvalXPath that stops when ctx is done, like
// TransformContext.
func EvalXPathContext(ctx context.Context, req XPathRequest) XPathResult {
	return engine.EvalXPathContext(ctx, req)
}

// Compile compiles req.Stylesheet (imports and includes resolved against
// req.BaseDir) without running it, so the same stylesheet can then be run many
// times against changing data — Stylesheet.Transform, TransformTo and
// TransformFromReader. A *Stylesheet is immutable and safe for concurrent use.
// Source and InitialTemplate of req are ignored, and of Params and ParamExprs all
// but static parameters; they belong to each run (TransformRequest). On failure the Stylesheet is nil and the diagnostics
// carry the error with its line and column in the stylesheet. It never panics.
func Compile(req Request) (*Stylesheet, []Diagnostic) { return engine.Compile(req) }

// CompileContext is Compile that stops when ctx is done: a static variable, a
// use-when condition or a shadow attribute can take as long as any expression.
func CompileContext(ctx context.Context, req Request) (*Stylesheet, []Diagnostic) {
	return engine.CompileContext(ctx, req)
}

// ParseDocument parses a document for repeated use, also by concurrent runs:
// as the source or a parameter of transformations and as the instance of
// validations.
func ParseDocument(req DocumentRequest) (*Document, []Diagnostic) { return engine.ParseDocument(req) }

package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/tim-riep/go-xslt/internal/xsd"
)

// XSDVersion selects the XML Schema language version for Validate.
type XSDVersion string

const (
	// XSD10 is W3C XML Schema 1.0 (the default when Version is empty).
	XSD10 XSDVersion = "1.0"
	// XSD11 is W3C XML Schema 1.1.
	XSD11 XSDVersion = "1.1"
)

// ValidateRequest validates an XML instance document against one or more XSD
// schema documents.
type ValidateRequest struct {
	// Schemas holds the schema document source texts. The first is the entry
	// schema; the rest are additional documents available to xs:import/include.
	// With none, the instance is validated by the schema documents its own
	// xsi:schemaLocation / xsi:noNamespaceSchemaLocation name (read under
	// BaseDir and Security) and the built-in types its xsi:type names.
	Schemas []string `json:"schemas"`
	// Instance is the XML instance document to validate.
	Instance string `json:"instance"`
	// Version is "1.0" (default) or "1.1".
	Version XSDVersion `json:"version"`
	// BaseDir resolves relative schema locations (xs:import/xs:include/
	// xsi:schemaLocation) of the Schemas and the instance; a schema document
	// read from disk resolves its own against its directory. Empty disables
	// disk resolution.
	BaseDir string `json:"baseDir"`
	// Language selects the xml:lang of assertion messages (msg:message in an
	// xs:assert's xs:appinfo), e.g. "de". Empty means the default message. It
	// only affects diagnostic wording, never validity.
	Language string `json:"language"`
	// MaxErrors stops validation after this many errors; 0 means no limit.
	// Validation reports every error it finds (in document order), not only
	// the first.
	MaxErrors int `json:"maxErrors"`
	// Security limits which schema files (xs:import/xs:include/xs:redefine/
	// xs:override, xsi:schemaLocation) may be read; the zero value allows
	// files under BaseDir only. AllowNetwork adds the http(s) URIs that
	// includes, imports and xsi:schemaLocation name.
	Security Security `json:"security"`
}

// ValidateResult is the outcome of a validation. Valid is true iff the instance
// is schema-valid; Diagnostics carries schema-compile and validation errors (and
// is non-empty when Valid is false).
type ValidateResult struct {
	Valid       bool         `json:"valid"`
	Diagnostics []Diagnostic `json:"diagnostics"`
	DurationMs  int64        `json:"durationMs"`
}

// Validate compiles req.Schemas and validates req.Instance against them. It
// never panics: any internal panic is recovered and surfaced as an error
// diagnostic with Valid=false.
func Validate(req ValidateRequest) ValidateResult {
	return ValidateContext(context.Background(), req)
}

// ValidateContext is Validate that stops when ctx is done, like
// TransformContext.
func ValidateContext(ctx context.Context, req ValidateRequest) (res ValidateResult) {
	start := time.Now()
	defer finishValidate(&res, start)
	req.BaseDir = VirtualDir(req.Security, req.BaseDir)
	s, err := compileSchema(ctx, req)
	if ctx.Err() != nil { // (a document that is not retrieved may count for nothing)
		return failedValidate(fmt.Errorf("validation stopped: %w", ctx.Err()))
	}
	if err != nil {
		var diags []Diagnostic
		for _, e := range moreSchemaErrors(ctx, err, req.Schemas, req.BaseDir, req.Version == XSD11, req.Security) {
			diags = append(diags, failedValidate(e).Diagnostics...)
		}
		return ValidateResult{Diagnostics: diags}
	}
	return s.validate(ctx, InstanceRequest{Instance: req.Instance, Language: req.Language, MaxErrors: req.MaxErrors})
}

// finishValidate ends a validation, deferred: a panic becomes a diagnostic.
func finishValidate(res *ValidateResult, start time.Time) {
	if r := recover(); r != nil {
		res.Valid = false
		res.Diagnostics = append(res.Diagnostics, panicDiag(r, "validate", "internal validator error: "))
	}
	res.DurationMs = time.Since(start).Milliseconds()
}

// failedValidate is the result of a validation that reached no verdict: the
// schema does not compile, the run was cancelled, a construct is unsupported.
func failedValidate(err error) ValidateResult {
	d := Diagnostic{Severity: SeverityError, Phase: "validate", Message: err.Error()}
	// A schema error located in the schema document: its line and column go
	// into the text (not into Line/Col, which locate a place in the
	// INSTANCE and are printed with the instance's file name).
	var xe *xsd.Error
	if errors.As(err, &xe) {
		d.Code = xe.Code
		if xe.Line > 0 {
			d.Document = xe.Document
			schema := "schema"
			if xe.Document != "" {
				schema += " " + xe.Document
			}
			d.Message = fmt.Sprintf("%s line %d, column %d: %s", schema, xe.Line, xe.Col, xe.Message)
		}
	}
	return ValidateResult{Valid: false, Diagnostics: []Diagnostic{d}}
}

// Schema is a schema set compiled once by CompileSchema and used to validate
// many instances.
//
// A Schema is immutable and safe for concurrent use: every validation works on
// state of its own. The schema documents, those reached through xs:import,
// xs:include, xs:redefine and xs:override included, were read by CompileSchema
// and are not read again, so a file changed since has no effect.
type Schema struct {
	s *xsd.Schema
}

// InstanceRequest is one validation with a compiled Schema: the per-instance
// parts of a ValidateRequest. The schemas, their version, BaseDir and Security
// were fixed by CompileSchema.
type InstanceRequest struct {
	// Instance is the XML instance document to validate.
	Instance string `json:"instance"`
	// Document is the instance as a parsed document; it wins over Instance.
	// The verdict and the diagnostics are those of its text.
	Document *Document `json:"-"`
	// Language selects the xml:lang of assertion messages; see
	// ValidateRequest.Language.
	Language string `json:"language"`
	// MaxErrors stops validation after this many errors; 0 means no limit.
	MaxErrors int `json:"maxErrors"`
}

// CompileSchema compiles req.Schemas without validating anything. Instance,
// Language and MaxErrors of req are ignored: they belong to each validation
// (InstanceRequest). BaseDir and Security also govern the schema documents an
// instance's own xsi:schemaLocation names. On failure the Schema is nil and
// the diagnostic carries the error with its line and column in the schema
// document, where known. It never panics.
func CompileSchema(req ValidateRequest) (schema *Schema, diags []Diagnostic) {
	return CompileSchemaContext(context.Background(), req)
}

// CompileSchemaContext is CompileSchema that stops reading schema documents from the
// network when ctx is done.
func CompileSchemaContext(ctx context.Context, req ValidateRequest) (schema *Schema, diags []Diagnostic) {
	defer func() {
		if r := recover(); r != nil {
			schema = nil
			diags = []Diagnostic{panicDiag(r, "compile", "internal schema compiler error: ")}
		}
	}()
	req.BaseDir = VirtualDir(req.Security, req.BaseDir)
	s, err := compileSchema(ctx, req)
	if ctx.Err() != nil { // (a document that is not retrieved may count for nothing)
		return nil, []Diagnostic{{Severity: SeverityError, Phase: "compile", Message: "compiling the schema stopped: " + ctx.Err().Error()}}
	}
	if err != nil {
		return nil, SchemaDiagnostics(ctx, err, req.Schemas, req.BaseDir, req.Version == XSD11, req.Security)
	}
	return s, nil
}

// SchemaDiagnostics describes schema documents that do not compile: first err, with
// which that ended, then the other errors they have.
func SchemaDiagnostics(ctx context.Context, err error, schemas []string, baseDir string, xsd11 bool, sec Security) []Diagnostic {
	var diags []Diagnostic
	for _, e := range moreSchemaErrors(ctx, err, schemas, baseDir, xsd11, sec) {
		diags = append(diags, SchemaDiagnostic(e))
	}
	return diags
}

func moreSchemaErrors(ctx context.Context, err error, schemas []string, baseDir string, xsd11 bool, sec Security) []error {
	v := xsd.Version10
	if xsd11 {
		v = xsd.Version11
	}
	return xsd.MoreErrors(ctx, err, schemas, baseDir, v, FileGuard(sec, baseDir))
}

// SchemaDiagnostic describes a schema that does not compile. Unlike in a
// ValidateResult, Line and Col are a place in the schema document.
func SchemaDiagnostic(err error) Diagnostic {
	d := Diagnostic{Severity: SeverityError, Phase: "compile", Message: err.Error()}
	var xe *xsd.Error
	if errors.As(err, &xe) {
		d.Line, d.Col, d.Code, d.Document = xe.Line, xe.Col, xe.Code, xe.Document
	}
	if errors.Is(err, xsd.ErrUnsupported) {
		d.Code = "UNSUPPORTED"
	}
	return d
}

func compileSchema(ctx context.Context, req ValidateRequest) (*Schema, error) {
	v := xsd.Version10
	switch req.Version {
	case "", XSD10:
	case XSD11:
		v = xsd.Version11
	default:
		return nil, fmt.Errorf("unknown XSD version %q: \"1.0\" or \"1.1\"", req.Version)
	}
	s, err := xsd.CompileContext(ctx, req.Schemas, req.BaseDir, v, guardUntil(ctx, req.Security, req.BaseDir))
	if err != nil {
		return nil, err
	}
	return &Schema{s: s}, nil
}

// Validate validates one instance document. The result is that of the
// package-level Validate for the same schemas and instance. It never panics.
//
// Schema documents the instance names itself (xsi:schemaLocation,
// xsi:noNamespaceSchemaLocation) and that are not part of the compiled set are
// read and compiled together with it for this one call; the Schema does not
// change.
func (s *Schema) Validate(req InstanceRequest) ValidateResult {
	return s.ValidateContext(context.Background(), req)
}

// ValidateContext is Validate that stops when ctx is done, like the
// package-level ValidateContext.
func (s *Schema) ValidateContext(ctx context.Context, req InstanceRequest) (res ValidateResult) {
	start := time.Now()
	defer finishValidate(&res, start)
	return s.validate(ctx, req)
}

func (s *Schema) validate(ctx context.Context, req InstanceRequest) ValidateResult {
	var r *xsd.Result
	var err error
	if req.Document != nil {
		r, err = s.s.ValidateDocument(ctx, req.Document.d, req.Language, req.MaxErrors)
	} else {
		r, err = s.s.ValidateOptsCtx(ctx, req.Instance, req.Language, req.MaxErrors)
	}
	if err != nil {
		return failedValidate(err)
	}
	res := ValidateResult{Valid: r.Valid}
	for _, e := range r.Errors {
		res.Diagnostics = append(res.Diagnostics, Diagnostic{
			Severity: SeverityError,
			Phase:    "validate",
			Line:     e.Line,
			Col:      e.Col,
			Code:     e.Code,
			Message:  e.Message,
			Rule:     e.Rule,
			Path:     e.Path,
			Particle: e.Particle,
			Kind:     e.Kind,
		})
	}
	return res
}

// Package xsd is a from-scratch, pure-Go W3C XML Schema (XSD) 1.0 and 1.1
// validator. It compiles one or more schema documents into a schema component
// model and validates an XML instance document against them, reporting the
// top-level valid/invalid verdict plus diagnostics.
//
// It is built on the engine's own XML tree (internal/xmltree) and XSD datatype
// and regex machinery (internal/xpath).
//
// The public entry point is Validate (or Compile + (*Schema).Validate). The
// validator is being filled in milestone by milestone: M1 covers simple-type
// (datatype) validation with facets; complex types, structural content models,
// identity constraints, and the XSD 1.1 additions land later. When a schema uses
// a construct that is not yet implemented, Compile/Validate report ErrUnsupported
// (distinct from a genuine invalid verdict).
package xsd

import (
	"errors"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// Version selects the schema language version to validate against.
type Version int

const (
	// Version10 is W3C XML Schema 1.0.
	Version10 Version = iota
	// Version11 is W3C XML Schema 1.1.
	Version11
)

func (v Version) String() string {
	if v == Version11 {
		return "1.1"
	}
	return "1.0"
}

// Error is a single schema-compile or instance-validation error. Line/Col are
// 1-based; 0 means unknown. Code is a spec clause / component-constraint id
// where known.
type Error struct {
	Line, Col int
	Code      string
	Message   string
	// Rule is the msg:message/@rule of a failed assertion ("" otherwise).
	Rule string
	// Path locates the failing element, e.g. /Doc[1]/Item[2] ("" for errors
	// that have no instance location).
	Path string
	// Kind and Particle describe a content-model error: Kind is "missing",
	// "too-many", "unexpected" or "order", Particle the expanded name of the
	// element declaration concerned ("" otherwise).
	Kind, Particle string

	// Document is the schema document Line and Col are a place in, where it is
	// not the first one supplied: the path it was read from, relative to the
	// base directory, or Schemas[n] for one supplied as text.
	Document string

	at   *xmltree.Node // the element Line and Col are of, while a schema is compiled
	msgs []assertMsg   // candidate messages of a failed assertion
	more func() string // the rest of Message, worked out by stampLoc (hints.go)
}

func (e Error) Error() string { return e.Message }

// Result is the outcome of a validation attempt. Valid is true iff the instance
// is schema-valid against the compiled schema; when false, Errors explains why.
type Result struct {
	Valid  bool
	Errors []Error
}

// ErrUnsupported is returned while the validator is still being implemented. It
// is distinct from a genuine invalid verdict: it means "the engine could not
// decide", not "the instance/schema is invalid". Callers should treat it as
// "no verdict" rather than "invalid".
var ErrUnsupported = errors.New("xsd: schema construct not yet supported")

// Validate is a convenience that compiles the schemas and validates the instance
// against them in one call.
func Validate(schemas []string, instance, baseDir string, v Version) (*Result, error) {
	s, err := Compile(schemas, baseDir, v)
	if err != nil {
		return nil, err
	}
	return s.Validate(instance)
}

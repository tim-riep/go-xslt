# Diagnostics

No entry point of go-xslt panics. Every problem, including an internal panic,
comes back as an `engine.Diagnostic` in the result.

```go
type Diagnostic struct {
	Severity string // "error" or "warning"
	Line     int    // 1-based; 0 means unknown
	Col      int    // 1-based; 0 means unknown
	Code     string // W3C error code where known, e.g. "XPST0003"
	Message  string
	Phase    string // "parse", "compile", "run", "validate" or "read" (the reader failed)

	// Only set by XSD validation:
	Rule     string // msg:message/@rule of a failed assertion
	Path     string // e.g. /Doc[1]/Item[2]
	Particle string // {namespace}local of a content-model error
	Kind     string // "missing", "too-many", "unexpected" or "order"

	// The file Line and Col are a place in, if it is not the stylesheet or schema
	// handed in: an imported module, another schema document, the source document.
	Document string
}
```

`engine.SeverityError` and `engine.SeverityWarning` hold the two severity
values. `Result.HasErrors()` and `XPathResult.HasErrors()` tell whether any
diagnostic is an error.

## How many there are

- A stylesheet that cannot be compiled is reported with all static errors that
  can be found (up to about fifty), one for each element. The first diagnostic is
  the error that ended the compile, the others follow in the order of the text.
  An error in a static expression (`use-when`, a static variable) or a module that
  cannot be read is reported alone.
- A schema that does not compile is reported in the same way, one error for each
  element or component. What only follows from another error is left out: nothing is
  said of a type derived from one that is wrong itself, and rules about the schema
  as a whole (derivation, deterministic content models, keys) are looked at only when
  every component is right by itself.
- A run ends with its first error.
- Validation reports every error of the instance, see
  [Validation](./validation#all-errors-not-only-the-first).

## Where Line and Col point

| Phase | Position |
|---|---|
| `parse` | In the document that could not be parsed. If that is the source document of a transformation, `Document` is its `SourceURI`, or `Source` if none was given. |
| `compile` | In the stylesheet. |
| `run` | At the innermost stylesheet instruction the error passed through. |
| validation | In the instance document. An error in the schema itself has its position in the message. |
| `compile` of a schema (`CompileSchema`) | In the schema document; `Document` names it if it is an included, imported or later one. |

## Error codes

`Code` is the error code defined by the W3C specification, for example:

| Prefix | Defined by | Example |
|---|---|---|
| `XTSE` | XSLT, static error | `XTSE0010` unknown XSLT element |
| `XTDE`, `XTTE` | XSLT, dynamic and type errors | `XTTE0570` value does not match `as` |
| `cvc-…` | XML Schema, instance rules | `cvc-minInclusive-valid` |
| `src-…`, `cos-…`, `…-props-correct`, `…-valid-restriction` | XML Schema, schema rules | `src-element.3` two types |
| `s4s-…` | Customary names for what the schema for schema documents refuses | `s4s-att-not-allowed` |
| `XPST`, `XPTY`, `XPDY` | XPath | `XPST0008` undeclared variable |
| `FO…` | Functions & Operators | `FORG0001` invalid cast |

An `xsl:message terminate="yes"` and `fn:error` produce the code they were
given.

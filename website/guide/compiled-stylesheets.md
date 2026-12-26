# Compiled stylesheets

`engine.Compile` compiles a stylesheet without running it. The resulting
`*engine.Stylesheet` can be run any number of times against changing data.

```go
sheet, diags := engine.Compile(engine.Request{
	Stylesheet: stylesheetText,
	BaseDir:    dir, // xsl:import and xsl:include are resolved here
})
if sheet == nil {
	for _, d := range diags {
		log.Printf("%d:%d %s %s", d.Line, d.Col, d.Code, d.Message)
	}
	return
}

res := sheet.Transform(engine.TransformRequest{
	Source: sourceText,
	Params: map[string]string{"currency": "EUR"},
})
```

`Compile` uses only `Stylesheet`, `BaseDir` and `Security` of the request.
`Source`, `SourceURI`, `Params` and `InitialTemplate` belong to each run and go
into the `TransformRequest`.

When compilation fails, the returned stylesheet is `nil` and the diagnostics
carry the error with its line and column in the stylesheet. A successful
compile can still return warnings.

## Concurrency

A `*engine.Stylesheet` is **immutable and safe for concurrent use**. Every run
builds its own state: variables, key indexes, the document cache and the
result tree. A server can compile its stylesheets at start-up and share them
between all request handlers.

```go
var invoiceSheet *engine.Stylesheet // compiled once at start-up

func handle(w http.ResponseWriter, r *http.Request) {
	res := invoiceSheet.TransformFromReader(r.Body, engine.TransformRequest{})
	if res.HasErrors() {
		http.Error(w, res.Diagnostics[0].Message, http.StatusUnprocessableEntity)
		return
	}
	io.WriteString(w, res.Output)
}
```

## Methods

| Method | Like |
|---|---|
| `sheet.Transform(TransformRequest)` | `engine.Transform` |
| `sheet.TransformTo(io.Writer, TransformRequest)` | `engine.TransformTo` |
| `sheet.TransformFromReader(io.Reader, TransformRequest)` | `engine.TransformFromReader` |

## Mapping errors back

A runtime error carries the W3C error `Code` and the `Line` and `Col` of the
innermost stylesheet instruction it passed through. A program that
*generates* stylesheets from its own templates can use that position to point
at its own source.

## Compiled schemas

`engine.CompileSchema` does the same for XSD validation; see
[Many documents, one schema](/guide/validation#many-documents-one-schema).

## Per-run security

The `Security` of the request given to `Compile` limits what the compiler
reads (imported modules, schemas, `use-when`). Each `TransformRequest` has its
own `Security` for what the run reads. Files are always resolved against the
`BaseDir` fixed at compile time. See [Security](/guide/security).

## One document, many runs

When several stylesheets or schemas work on the same document, parse it once:

```go
doc, diags := engine.ParseDocument(engine.DocumentRequest{Source: src})

v := schema.Validate(engine.InstanceRequest{Document: doc})
res := sheet.Transform(engine.TransformRequest{Document: doc})
```

A `Document` never changes, and any number of runs may use it at the same time.
Where a run needs another tree, it makes one of its own from the text: a
stylesheet with `xsl:strip-space`, and the validation of a document with a
DOCTYPE. Such a run costs what it costs with `Source`.

A document can also be the value of a stylesheet parameter, in place of
`parse-xml('…')` in `ParamExprs`, and the result of a run can be one, which saves
writing it out and parsing it again:

```go
report := first.Transform(engine.TransformRequest{Document: doc, ResultDocument: true})
if report.HasErrors() { /* … */ }
res := second.Transform(engine.TransformRequest{
	Document:       doc,
	ParamDocuments: map[string]*engine.Document{"report": report.Document},
})
```

With `ResultDocument`, `Result.Output` stays empty and `xsl:output` has no
effect: the document is the result tree before serialization. The `json` and
`adaptive` output methods have none, which is an error.

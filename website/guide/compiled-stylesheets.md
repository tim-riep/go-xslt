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

`Compile` uses `Stylesheet`, `StylesheetURI`, `BaseDir`, `Security`, `Features`,
`Packages` and, for `static="yes"` parameters, `Params` and `ParamExprs` of the
request. `Source`, `SourceURI`, `InitialTemplate` and the other parameters belong
to each run and go into the `TransformRequest`. `CompileContext` takes a
`context.Context` that cancels the compilation.

When compilation fails, the returned stylesheet is `nil` and the diagnostics
carry the error with its line and column in the stylesheet. A successful
compile can still return warnings.

## Concurrency

A `*engine.Stylesheet` is **immutable and safe for concurrent use**. Every run
builds its own state: variables, key indexes and the result tree. What the runs
of one stylesheet share are files that do not change: the documents it reads with
`doc()` again and again (code lists, translations; up to 4 MB of text) and the
stylesheets it calls with `fn:transform`. A changed file is read anew. A server can compile its stylesheets at start-up and share them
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
`BaseDir` fixed at compile time. A run without a `FileSystem` reads the one given to
`Compile`, if there was one. See [Security](/guide/security).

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

### Text and document from one run

A program that stores a report and also looks into it needs both forms. With
`OutputAndDocument`, one run gives them, so the text need not be parsed again:

```go
res := sheet.Transform(engine.TransformRequest{Document: doc, OutputAndDocument: true})
save(res.Output)      // exactly the text of a run without the field
inspect(res.Document) // what ResultDocument gives
```

The run fails where a run for one of the two forms would: for the `json` and
`adaptive` output methods, and for a result that is written without escaping
and is not well-formed. For `Limits.MaxOutputBytes` the two forms count as one
result, by the larger of them. `TransformTo` ignores both fields.

## Reading a document

`Document.Root` returns the document node. From there a `Node` gives its kind,
name, value, attributes, children and parent. This collects the failed
assertions of a Schematron report:

```go
const svrl = "http://purl.oclc.org/dsdl/svrl"

for n := range report.Document.Root().Descendants() {
	if !n.Is(svrl, "failed-assert") {
		continue
	}
	location, _ := n.Attr("", "location")
	for c := range n.Elements() {
		if c.Is(svrl, "text") {
			fmt.Println(location, c.Value())
		}
	}
}
```

`Value` is the string value of XPath: for an element, all text within it.
`Namespaces` lists the declarations written on an element and `LookupPrefix`
says what a prefix stands for at a node, which a path such as `location` above
needs. `Position` gives line and column in the text a document was parsed from.

Nodes are read-only, and any number of goroutines may read a document while
transformations and validations use it.

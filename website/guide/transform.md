# Transformations

`engine.Transform` compiles a stylesheet, runs it against a source document and
returns the serialized result.

```go
res := engine.Transform(engine.Request{
	Stylesheet:      stylesheetText,
	Source:          sourceText,
	Params:          map[string]string{"lang": "de"},
	InitialTemplate: "",
	BaseDir:         "/srv/jobs/42",
})
```

## The request

| Field | Meaning |
|---|---|
| `Stylesheet` | The XSLT source text. A top-level `xsl:package` is accepted as well as `xsl:stylesheet`. |
| `Source` | The source document as text. It may be empty when `InitialTemplate` is set. |
| `Params` | Values for global `xsl:param`s, by name: `"local"` for a parameter of that name in any namespace, `"{uri}local"` for exactly one. Values for `static="yes"` parameters count when the stylesheet is compiled. Values are strings; one that cannot be converted to the declared type of its parameter is the error XTTE0590. |
| `ParamExprs` | Values for global `xsl:param`s as XPath expressions, so they can be typed: `"5"`, `"xs:date('2026-01-31')"`, `"map{'a': 1}"`, `"parse-xml('<x/>')"`. Evaluated without a context item; an expression that does not evaluate, or whose value does not match the declared type, is reported as an error. No file is read for one: `doc()` finds nothing there. A name here wins over `Params`. |
| `InitialTemplate` | The name of a template to start with, instead of applying templates to the source document: `"local"`, `"{uri}local"`, or `"xsl:initial-template"`. |
| `BaseDir` | The directory against which relative URIs are resolved: `xsl:import`, `xsl:include`, `document()`, `fn:doc`, `fn:unparsed-text`, collections and `xsl:result-document`. Empty means no file is read. |
| `StylesheetURI` | The file path or URI `Stylesheet` was read from. It becomes `fn:static-base-uri()`, and relative references in its expressions, such as `doc('x.xml')`, resolve against it. `BaseDir`, which should be its directory, stays the base of `xsl:import`, `xsl:include` and result documents, and what may be read. Empty means the static base URI is `BaseDir`. |
| `SourceURI` | The file path or URI `Source` was read from. It becomes the document URI and base URI of the source document (`fn:document-uri`, `fn:base-uri`, and what relative references taken from it, such as `document(@href)`, resolve against). `BaseDir` stays the base of the stylesheet. Empty means the source is parsed against `BaseDir` and has no document URI. |
| `Packages` | The library packages `xsl:use-package` can find. See [Library packages](#library-packages). |
| `EncodeOutput` | `TransformTo` writes the octets of the output encoding instead of UTF-8. |
| `Security` | Which files and network resources the run may read. See [Security](/guide/security). |
| `Features` | Optional XSLT 3.0 features: schema awareness, XSLT 1.0 compatibility, strict streaming. See [Features](/reference/engine#features). |
| `Limits` | How many instructions the run may execute and how deeply it may nest. See [Resource limits](/guide/security#resource-limits). |

An empty `Stylesheet` means the one the source embeds and names in an
`<?xml-stylesheet href="#id"?>` instruction; see
[Embedded stylesheets](/reference/engine#embedded-stylesheets).

## The result

| Field | Meaning |
|---|---|
| `Output` | The principal result, serialized with the stylesheet's `xsl:output`. |
| `Method` | The effective output method: `xml`, `html`, `text` or `json`. |
| `Encoding` | The output encoding the stylesheet asks for; see [Output encodings](#output-encodings). |
| `Messages` | Text written by `xsl:message`. |
| `SecondaryOutputs` | The documents created by `xsl:result-document`, each with `Href`, `Content`, `Method` and `Encoding`. |
| `Diagnostics` | Errors and warnings. `res.HasErrors()` tells whether any of them is an error. |
| `DurationMs` | Wall-clock time of the run. |

When a fatal error occurs, `Output` is empty and `Diagnostics` holds at least
one error.

## Secondary outputs

go-xslt never writes files. Each `xsl:result-document` comes back in
`SecondaryOutputs`, and your program decides where it goes:

```go
for _, out := range res.SecondaryOutputs {
	path := filepath.Join(outDir, filepath.Base(out.Href))
	data, err := engine.EncodeText(out.Content, out.Encoding)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return err
	}
}
```

## Output encodings

`Output` and `Content` are Go strings, so they are UTF-8, whatever encoding
`xsl:output` names. The XML declaration (or the `meta` element of HTML) names
the encoding the stylesheet asks for, and characters it lacks are already
written as character references. To write the result in that encoding, pass it
through `engine.EncodeText`, as above; for UTF-8 it changes nothing. With
`TransformTo`, set `EncodeOutput: true` in the request, and the writer receives
the encoded bytes.

## Indentation

The result is indented only if the stylesheet asks for it with `indent="yes"`, for
the `html` and `xhtml` output methods too. XSLT 3.0 has `yes` as their default, which
allows a processor to add white space and does not require it. Other processors
do, so with them the same stylesheet may give an HTML page with more line breaks.

## Reading the source from a stream

If the source document is already an `io.Reader` (a file, an HTTP body), use
`TransformFromReader`. It saves the copy you would otherwise make by reading
it into a string yourself. `req.Source` is ignored.

```go
f, err := os.Open("input.xml")
if err != nil {
	return err
}
defer f.Close()
res := engine.TransformFromReader(f, engine.Request{Stylesheet: stylesheetText})
```

## Writing the result to a stream

`TransformTo` writes the principal result to an `io.Writer` instead of
returning it in `Output`. The bytes are the same as with `Transform`. For
large outputs this matters: see [Streaming](/guide/streaming).

```go
res := engine.TransformTo(w, engine.Request{Stylesheet: s, Source: src})
```

If a run fails half-way, some bytes may already have been written to `w`; the
caller has to discard them.

## Library packages

`xsl:use-package` names a package by its name and version, not by a location
(XSLT 3.0 §3.5.2). `Packages` says which ones there are:

```go
res := engine.Transform(engine.Request{
	Stylesheet: s, // has <xsl:use-package name="urn:my:lib" package-version="1.*"/>
	Source:     src,
	Packages:   []engine.Package{{Path: "packages/lib-1.2.xsl"}, {Path: "packages/lib-2.0.xsl"}},
})
```

Name and version are read from the file unless `Name` and `Version` give them.
Of several versions that fit, the highest is taken. A package file may lie
outside `BaseDir`; what it imports or includes is subject to
[`Security`](/guide/security) like every other file.

## Running the same stylesheet many times

`Transform` compiles the stylesheet on every call. If the stylesheet stays the
same and only the data changes, compile it once: see
[Compiled stylesheets](/guide/compiled-stylesheets).

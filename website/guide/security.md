# Security

Stylesheets, XPath expressions, schemas and source documents can refer to
other resources: `xsl:import`, `document()`, `fn:unparsed-text`, `xs:import`,
the external subset of a `DOCTYPE`. If this input is not trusted, unrestricted
access would let it read any file the process can read and copy it into the
output, or send requests to internal services.

go-xslt therefore restricts all of it by default. Only your program can widen
the limits, never the input.

## Defaults

| | Default | To widen |
|---|---|---|
| **Local files** | Only files under `BaseDir` and its subdirectories. Without `BaseDir`, no file is read at all. | `AllowedDirs` adds directories; `AllowAllFiles: true` lifts the limit. |
| **Files named in a text given to `fn:parse-xml`** | Not read. | `AllowParseXMLEntities: true`, within the same directories. |
| **`xi:include` in documents** | Not replaced: an element like any other. | `AllowXInclude: true`, within the same directories. |
| **Network** (`http`, `https`) | Off. Such a URI is treated as an unavailable resource. | `AllowNetwork: true`; `AllowedHosts` limits it to certain hosts. |

The settings are in the `Security` field of `engine.Request`,
`engine.TransformRequest`, `engine.XPathRequest`, `engine.ValidateRequest` and
`xsd.Request`. A schema compiled with `engine.CompileSchema` keeps the settings
it was compiled with, also for the schema documents an instance names in
`xsi:schemaLocation`.

A document whose `DOCTYPE` names a DTD of XHTML by its public identifier can use
the entities of XHTML (`&nbsp;`, `&eacute;`) although the DTD is not read: they
are built in.

```go
res := engine.Transform(engine.Request{
	Stylesheet: src,
	BaseDir:    "/srv/jobs/42",
	Security: engine.Security{
		AllowedDirs:  []string{"/srv/shared/schemas"},
		AllowNetwork: true,
		AllowedHosts: []string{"data.example.com", ".cdn.example.com"},
	},
})
```

A host name with a leading dot also admits all its subdomains.

## Catalogs

Many stylesheets, schemas and documents name others by an `http` URI although a
copy is on the disk. An [XML catalog](https://www.oasis-open.org/standard/xmlcatalogs/)
says where:

```xml
<catalog xmlns="urn:oasis:names:tc:entity:xmlns:xml:catalog">
  <rewriteURI uriStartString="http://docbook.sourceforge.net/release/xsl/current/"
              rewritePrefix="docbook-xsl/"/>
  <uri name="http://www.w3.org/TR/xmldsig-core/xmldsig-core-schema.xsd"
       uri="schemas/xmldsig-core-schema.xsd"/>
  <public publicId="-//OASIS//DTD DocBook XML V4.5//EN" uri="docbook45/docbookx.dtd"/>
</catalog>
```

```go
Security: engine.Security{Catalogs: []string{"/srv/shared/catalog.xml"}},
```

A catalog is asked for `xsl:import`, `xsl:include`, `xsl:import-schema`, the
`schemaLocation` of schemas and instances, `document()`, `fn:doc`,
`fn:unparsed-text`, `xsl:source-document`, and for DTDs and external entities (by
their public identifier, too). It needs no network access. The files its entries
name may be read, and everything in the directories of its rewrite entries;
relative references in such a file mean files beside it. Entries that lead to the
network are left out. Only your program names catalogs: a processing instruction in a
document that does is not looked at. A schema that a compiled `Schema` or `Stylesheet`
needs is found with the catalogs it was compiled with.

## Local files

The rule covers every read:

- stylesheet modules: `xsl:import`, `xsl:include` (the files `Request.Packages`
  names are the caller's own choice and always readable)
- `xsl:import-schema` and the schema documents of `xs:include`, `xs:import`,
  `xs:redefine`, `xs:override` and `xsi:schemaLocation`
- `document()`, `fn:doc`, `fn:unparsed-text` and its variants, collections and
  `xsl:source-document`
- static evaluation in `use-when`
- the stylesheet a nested `fn:transform` loads
- external DTD subsets and entity files that any of these documents pull in

Symbolic links are resolved before the check, so a link inside `BaseDir` that
points outside it is refused.

To the stylesheet, a refused file looks like a missing one:
`doc-available()` returns false, and `fn:unparsed-text` raises `FOUT1170`.

### Texts given to fn:parse-xml

The text given to `fn:parse-xml` often comes from somebody else, in a field of a
message for example. The external DTD and the external entities it names are
therefore not read, not even those under `BaseDir`: the DTD is passed over, and a
reference to an external entity is the error `FODC0006`. To have them read:

```go
Security: engine.Security{AllowParseXMLEntities: true},
```

They are then resolved against the static base URI, as F&O 3.1 §14.7.1 says, and may
be read under the same rules as every other file: under `BaseDir` and `AllowedDirs`,
or from the [file system](#a-file-system-of-your-own) you supply.

### XInclude

An `xi:include` element ([XInclude 1.0](https://www.w3.org/TR/xinclude/)) is replaced
by the document, part of a document or text it names, if you ask for that:

```go
Security: engine.Security{AllowXInclude: true},
```

It holds for the source, for an instance to validate and for what `doc()`,
`document()`, `collection()` and `xsl:source-document` read, not for stylesheets,
schemas and the text given to `fn:parse-xml`. What may be included follows the rules of
every other file. A file that is missing or refused is a resource error: the
`xi:fallback` takes its place, and without one the document is refused. In `xpointer`,
names (`xpointer="intro"`, an ID) and the schemes `element()` and `xmlns()` are
supported. Nesting (1,000 levels) and the size of the result (8 times what was read, at
least 16 MiB) are limited. A document with this setting is never streamed.

## A file system of your own

`Security.FileSystem` takes an [`fs.FS`](https://pkg.go.dev/io/fs#FS). Everything a
stylesheet, a schema or a document names is then looked for in it, and nothing is read
from the disk any more. So a job can keep its files in memory, in a database, in a zip
archive or in the binary itself:

```go
files := fstest.MapFS{ // or an embed.FS, a *zip.Reader, a type of your own
	"jobs/42/lib/common.xsl": {Data: common},
	"jobs/42/prices.xml":     {Data: prices},
	"shared/codes.xml":       {Data: codes},
}
res := engine.Transform(engine.Request{
	Stylesheet: src, // may say <xsl:import href="lib/common.xsl"/>, doc('prices.xml')
	Source:     xml,
	BaseDir:    "jobs/42",
	Security:   engine.Security{FileSystem: files, AllowedDirs: []string{"shared"}},
})
```

- The root of the file system is the path `/`, or `file:///` as a URI. `BaseDir`,
  `AllowedDirs`, `Catalogs`, the paths in `Packages`, `SourceURI` and `StylesheetURI`
  are paths in it, written with slashes; `jobs/42` and `/jobs/42` are the same.
- `BaseDir` and `AllowedDirs` limit what may be read, as on the disk. Without a
  `BaseDir`, or with `AllowAllFiles`, it is the whole file system.
- It works for transformations, XPath, validation and the schema model alike. A
  compiled `Stylesheet` keeps it for its runs, unless a run brings its own; a compiled
  `Schema` keeps it for the documents an instance names.
- Every run reads its files anew. Concurrent runs read it concurrently.
- Links are the affair of the file system. To read one directory of the disk and nothing
  a link in it leads to, take `FS()` of an [`os.Root`](https://pkg.go.dev/os#Root);
  `os.DirFS` follows links out of the directory.

## Network

- Redirects are checked against `AllowedHosts` too.
- Each response is limited to 64 MB and 30 seconds.
- URLs with a user name or password are refused.
- Within one run, each URI is fetched once and the answer is reused, as the
  F&O specification requires for `fn:doc` and `fn:unparsed-text`.
- A document fetched over the network is parsed without reading external DTDs
  or entity files, so a remote `DOCTYPE` cannot pull in local files.

With `AllowNetwork`, stylesheet modules and schema documents may come from the
network as well: `xsl:import`, `xsl:include`, `xsl:import-schema`, `xs:include`,
`xs:import`, `xs:redefine`, `xs:override` and `xsi:schemaLocation`. A relative
reference in such a document is resolved against the document's own address. A
`file:` reference in it is subject to the same rules as everywhere else.

::: warning A module from the network is code
A stylesheet imported from `https://example.com` runs with the same rights as your
own: it can read the files under `BaseDir` and send what it reads to any host it may
reach. Import only from hosts you trust, name them in `AllowedHosts`, or keep local
copies and find them with a [catalog](#catalogs).
:::

## Writing files

go-xslt never writes files. The principal result is returned (or written to
the `io.Writer` you pass to `TransformTo`), and every document of
`xsl:result-document` comes back in `Result.SecondaryOutputs`, with its `Href`
as written in the stylesheet. Whether and where to store them is your
program's decision.

## Dynamic code

`xsl:evaluate` and `fn:transform` compile and run code that is only known at
run time. They run under the same rules as the stylesheet that calls them:
the same `Security` settings (a nested `fn:transform` cannot read more than
its caller), and the same [limits](#resource-limits), whose budget the nested
run spends from. `fn:transform` reads its stylesheet through the same file
check.

## Resource limits

A stylesheet can loop or recurse without end. `Limits` (a field of
`engine.Request` and `engine.TransformRequest`) bounds a run:

| Field | Default | Bounds |
|---|---|---|
| `MaxSteps` | 20,000,000 instructions | endless loops, e.g. an unbounded `xsl:iterate`; a very large job may need more |
| `MaxDepth` | 10,000 levels | endless recursion of templates and functions; it can only be lowered |
| `MaxOutputBytes` | no limit | the size of the results: the principal result and all `xsl:result-document` outputs together |

```go
res := engine.Transform(engine.Request{
	Stylesheet: src,
	Source:     xml,
	Limits:     engine.Limits{MaxSteps: 1_000_000, MaxDepth: 1000},
})
```

A run that exceeds a limit stops with `XPDY0130` ("implementation limit
exceeded"). Nested `fn:transform` runs spend from the caller's budget, so they
cannot multiply it.

Some limits are fixed, because a few characters can ask for a result that no
computer holds: a string of more than 1 GB, a range of more than 10 million
integers or a sequence put together to more than 33 million items is an
`XPDY0130` as well, and a product with more than about a million digits is an
overflow (`FOAR0002`). They do not replace a limit on the memory of the process:
a large document, or a stylesheet that keeps many large values at a time, may
still need more than the machine has.

### Time: cancel with a context

`TransformContext`, `TransformToContext`, `Stylesheet.TransformContext`,
`CompileContext`, `EvalXPathContext`, `ValidateContext`, `CompileSchemaContext` and
`Schema.ValidateContext` stop when their `context.Context` is
done, the usual Go way to give a request a deadline:

```go
ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
defer cancel()
res := engine.TransformContext(ctx, req)
```

The context is checked at every instruction, inside long XPath
evaluations, for every element validated and while a resource is retrieved from the
network, so a run stops shortly after the deadline. The run then ends with an error diagnostic naming `ctx.Err()`.

Some limits always apply, because the input would otherwise crash the Go
process (a stack overflow is a fatal error that no `recover` catches) or,
with a few hundred bytes of entity declarations, expand until memory runs
out:

| Input | Limit | Error |
|---|---|---|
| element nesting in a document | 10,000 levels | parse error |
| text produced by entity expansion (DTD entities) | 8 × the input, at least 16 MiB | parse error |
| nesting of an XPath expression | 5,000 levels | `XPDY0130` |
| operators in a row in one expression | 50,000 | `XPDY0130` |
| functions calling each other | 10,000 levels, fewer where the calls stand deep in an expression | `XPDY0130` |
| arrays and maps within each other, when they are written or compared | 10,000 levels | `XPDY0130` |
| minimum width in a picture of `format-date` | 100,000 characters | `FOFD1340` |
| particles of a content model | 2 million, groups counted wherever they are used | not supported |

Not limited by go-xslt: the memory a run uses for its trees. `MaxOutputBytes`
bounds the results, and the input is as large as you pass in; for a hard
memory limit, run the transformation in a separate process (for example the
[command-line tool](/guide/cli)) under the operating system's limits.

## Checklist for untrusted input

- Give each run its own `BaseDir` holding only what it may read, and no
  `AllowedDirs` beyond that.
- Leave `AllowParseXMLEntities` and `AllowXInclude` off.
- Leave `AllowNetwork` off, or restrict it with `AllowedHosts`.
- Set `Limits` to what your workload needs, and give every run a context
  with a deadline.
- Treat `SecondaryOutputs[].Href` as untrusted too before using it as a file
  name.
- For a hard memory limit, run in a separate process.

## Trusted input

If all input is your own, you can lift the file restriction:

```go
engine.Security{AllowAllFiles: true}
```

Before this option existed, absolute paths and paths outside `BaseDir` were
read without restriction. A program that relies on this behaviour sets
`AllowedDirs`, or `AllowAllFiles: true` for input it trusts.

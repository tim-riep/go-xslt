# XSD validation

`engine.Validate` validates an XML instance document against XSD 1.0 or 1.1
schemas.

```go
res := engine.Validate(engine.ValidateRequest{
	Schemas:  []string{schemaText},
	Instance: instanceText,
	Version:  engine.XSD11, // engine.XSD10 is the default
})
if !res.Valid {
	for _, d := range res.Diagnostics {
		fmt.Printf("%d:%d %s %s\n", d.Line, d.Col, d.Path, d.Message)
	}
}
```

## The request

| Field | Meaning |
|---|---|
| `Schemas` | Schema documents as text. The first is the entry schema; the others are available to `xs:import` and `xs:include` by namespace. With none, the instance is validated by the schema documents its own `xsi:schemaLocation` / `xsi:noNamespaceSchemaLocation` name (read under `BaseDir` and `Security`) and the built-in types its `xsi:type` names. |
| `Instance` | The XML document to validate. |
| `Version` | `engine.XSD10` (default) or `engine.XSD11`. |
| `BaseDir` | The directory for relative `schemaLocation`s in `xs:import`, `xs:include`, `xs:redefine`, `xs:override` and `xsi:schemaLocation`, and of the documents in `Schemas`. A schema document read from a file resolves its own locations against its own directory. Empty means no file is read. |
| `Language` | The `xml:lang` of the [assertion messages](/guide/assertion-messages) to report, for example `de`. |
| `MaxErrors` | Stop after this many errors. 0 means no limit. |
| `Security` | Which schema files may be read. See [Security](/guide/security). |

## The result

`Valid` is true exactly when the instance is schema-valid. `Diagnostics` holds
schema compile errors and validation errors, and is never empty when `Valid`
is false.

## Many documents, one schema

`Validate` compiles the schemas on every call. To check many documents
against the same schemas, compile them once with `engine.CompileSchema`, the
counterpart of [`engine.Compile`](/guide/compiled-stylesheets):

```go
schema, diags := engine.CompileSchema(engine.ValidateRequest{
	Schemas: []string{schemaText},
	BaseDir: dir, // xs:import and xs:include are resolved here
})
if schema == nil {
	for _, d := range diags {
		log.Printf("%d:%d %s %s", d.Line, d.Col, d.Code, d.Message)
	}
	return
}

// once per document, from any goroutine
res := schema.Validate(engine.InstanceRequest{Instance: instanceText})
```

The result is the one `Validate` gives, diagnostics included.
`schema.ValidateContext` takes a `context.Context` that cancels the
validation.

| Belongs to | Fields |
|---|---|
| the compiled schema (`CompileSchema`) | `Schemas`, `Version`, `BaseDir`, `Security` |
| each validation (`InstanceRequest`) | `Instance` or `Document`, `Language`, `MaxErrors` |

`CompileSchema` ignores the fields of the second row. When compilation fails,
the schema is `nil` and `Line` and `Col` of the diagnostic are a place in the
schema document. (`Validate` puts that place into the message, because its
`Line` and `Col` mean the instance.)

A `*engine.Schema` is **immutable and safe for concurrent use**. The schema
files were read by `CompileSchema` and are not read again: to pick up a
changed file, compile again.

**`xsi:schemaLocation` in the instance.** An instance may name schema
documents itself. Those that belong to the compiled schema cost nothing. Any
other is read, within the `BaseDir` and `Security` given to `CompileSchema`,
and compiled together with the schema for this one document; the shared schema
does not change. Such a document therefore takes about as long as with
`Validate`. If instances must not add schemas, inline all schema documents and
leave `BaseDir` empty: then no file is read. An empty `Schemas` is allowed here
too; every instance is then governed by the documents it names.

## All errors, not only the first

`Validate` does not stop at the first problem. It reports every error it can
find, in document order, each with `Line`, `Col` and `Path` (for example
`/Invoice[1]/InvoiceLine[2]`):

- content-model errors and simple-type or facet errors of different elements
- every failed assertion, including those inherited by extension
- every missing required attribute, and every attribute that is not allowed or has
  a wrong value
- every duplicate key and every key reference without a key

A content-model error of a parent does not hide the errors of its children.
`Valid` is the same as it would be without collecting.

A message has what is needed to put the document right: the value, the values
an enumeration allows or the one probably meant, the pattern, and for a name the
one that is nearly the same or the namespace in which the schema has it:

```text
value "blue" is not in the enumeration ("red", "green")
attribute ammount is not allowed (did you mean "amount"?)
element Invoice is not declared (the schema has it in the namespace "urn:example:invoice")
```

The wording may change between releases; `Code`, `Kind` and `Particle` are for
programs.

## Precise content-model errors

A child element that is missing, occurs too often, is not allowed, or stands
in the wrong place is reported as exactly that. `Diagnostic.Kind` tells which:

| Kind | Reported at |
|---|---|
| `missing` | the parent |
| `too-many` | each surplus occurrence |
| `unexpected` | the child that is not allowed |
| `order` | the child that is out of place |

`Diagnostic.Particle` is the expanded name of the element declaration
(`{namespace}local`). Messages use the prefix the instance uses, for example
`element cac:Party is missing in Invoice`.

For a model with very large occurrence bounds the validator falls back to one
generic message for the parent. The validity verdict is never affected by this.

## What is supported

- simple types with all facets, including the built-in list types
- complex content models: sequence, choice and all; wildcards; substitution
  groups; extension and restriction; Unique Particle Attribution and
  particle restriction checks
- identity constraints: `xs:key`, `xs:keyref`, `xs:unique`
- schemas spread over several documents: `xs:import`, `xs:include`,
  `xs:redefine`, `xs:override`
- XSD 1.1: `xs:assert`, `xs:assertion`, conditional type assignment,
  `xs:openContent`, `explicitTimezone`, negated wildcards
- validation of the schema documents themselves against the schema for
  schemas

A construct the validator does not implement is reported as unsupported,
never answered with a guessed verdict.

## Inspecting a schema without an instance

To walk a schema's elements, types and content models, see
[Reading a schema](/guide/schema-model).

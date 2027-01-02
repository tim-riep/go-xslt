# XSLT 3.0

By default go-xslt is an XSLT 3.0 **basic processor**, and 99.9% of the
applicable W3C test cases pass. Beyond that, it implements streaming,
schema-awareness and XSLT 1.0 backwards-compatible processing, three of the
optional features of the specification.

## Instructions

**Templates and modes.** `xsl:template` (match and named), `xsl:mode`
including `on-no-match`, priorities and the built-in template rules,
`xsl:apply-templates`, `xsl:next-match`, `xsl:apply-imports`, tunnel
parameters, and import precedence through `xsl:import` and `xsl:include`.

**Building the result.** `xsl:value-of`, `xsl:text`, `xsl:element`,
`xsl:attribute`, `xsl:namespace`, `xsl:comment`,
`xsl:processing-instruction`, `xsl:copy` (with `select`), `xsl:copy-of`,
`xsl:sequence`, `xsl:document`, `xsl:number`, `xsl:where-populated`,
attribute sets with `use-attribute-sets`, attribute value templates and text
value templates (`expand-text="yes"`).

**Control flow.** `xsl:if`, `xsl:choose`, `xsl:for-each`,
`xsl:iterate` with `xsl:next-iteration`, `xsl:break` and `xsl:on-completion`,
`xsl:try` and `xsl:catch`, `xsl:call-template`, `xsl:variable`, `xsl:param`,
`xsl:with-param`.

**Sorting and grouping.** `xsl:sort`, `xsl:perform-sort`,
`xsl:for-each-group` with all four grouping methods, and `xsl:merge` with
several sources and typed merge keys.

**Functions and keys.** `xsl:function` with overloading by arity and
`new-each-time`/`cache`, `xsl:key` with composite and collation-aware keys,
`xsl:accumulator`, `xsl:analyze-string`, `xsl:evaluate`. For the source document
an accumulator is only applicable if the `xsl:mode` declaration of the initial
mode names it: `<xsl:mode use-accumulators="#all"/>`. Without it a call is the
error `XTDE3362`, as XSLT 3.0 §18.2.2 requires.

**Maps.** `xsl:map` and `xsl:map-entry`.

**Output.** `xsl:output` with the methods `xml`, `html`, `text`, `json` and
`adaptive` and the full set of serialization parameters, `xsl:character-map`,
`xsl:result-document` for any number of secondary outputs, each with its own
serialization.

**Diagnostics.** `xsl:message` and `xsl:assert`.

**Static compilation.** Static parameters (`xsl:param static="yes"`), shadow
attributes (`_name="{…}"`) and `use-when`.

**Packages.** `xsl:package`, `xsl:use-package`, `xsl:override`, `xsl:accept`,
`xsl:expose` and `xsl:original`, with visibility rules. A package is a valid
top-level stylesheet just like `xsl:stylesheet`. Every `xsl:use-package` has a
copy of the package of its own: its private components, its modes, keys and
output definitions do not mix with those of the same name elsewhere, and an
override counts where it was written.

## Optional features

XSLT 3.0 (section 26) makes several capabilities optional. Each is turned on
per stylesheet with `Features` on the request; the zero value is a basic XSLT
3.0 processor. Stylesheets compiled with different `Features` can run at the
same time.

```go
res := engine.Transform(engine.Request{
	Stylesheet: src,
	Source:     xml,
	Features: engine.Features{
		SchemaAware:         true,
		BackwardsCompatible: true,
		StrictStreaming:     true,
	},
})
```

With `engine.Compile` the features belong to the compiled `Stylesheet` and
apply to every run of it.

### Streaming

Guaranteed streaming runs in bounded memory and is always available; see
[Streaming](/guide/streaming). `StrictStreaming` decides what happens to a
construct declared streamable that the analysis cannot prove streamable:
with it, the compile fails with `XTSE3430`; without it, the construct runs
with the whole document in memory.

### Schema-awareness (`SchemaAware`)

`xsl:import-schema`, `validation` and `type` attributes that really validate,
typed input, and the sequence types `element(N, T)` and `schema-element(N)`.
This follows the definition of a schema-aware processor in XSLT 3.0 section
26.2: type errors are raised at run time. XPath's optional static typing
feature is not implemented. Without the feature, `xsl:import-schema` is a
compile error.

### Backwards-compatible processing (`BackwardsCompatible`)

When an `[xsl:]version` below 2.0 is in scope, the XSLT 1.0 rules apply to the
instructions in that scope, as section 3.9.1 describes: `xsl:value-of` takes
the first item of a sequence, and comparisons, arithmetic and conversions
follow XPath 1.0 (`'x' + 1` is `NaN`, not an error). Without the feature, a
`version="1.0"` stylesheet runs under XSLT 3.0 rules.

## EXSLT

Of [EXSLT](https://exslt.org), which many stylesheets for XSLT 1.0 rely on, the two
parts of the namespace `http://exslt.org/common` that XSLT 2.0 replaced are there:

- `exsl:node-set($x)` returns nodes as they are and makes a text node of any other
  value. In XSLT 3.0 a variable with a tree is a node without it.
- `exsl:document` writes a further result document, like `xsl:result-document`. Its
  namespace must be listed in `extension-element-prefixes`.

`function-available()` and `element-available()` say so.

XInclude in documents is there too, [if you allow it](/guide/security#xinclude).

## Not implemented

- EXSLT beyond the function `exsl:node-set` and the element `exsl:document`.
- XPath's optional static typing feature.

## System properties

`system-property('xsl:supports-streaming')`,
`system-property('xsl:is-schema-aware')` and
`system-property('xsl:supports-backwards-compatibility')` report the features
the stylesheet was compiled with. `xsl:supports-streaming` is always `yes`.

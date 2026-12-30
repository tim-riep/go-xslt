# Performance

go-xslt is compared here with `xsltproc` and `xmllint`, the command-line tools
of libxslt and libxml2, the C libraries most XML tooling is built on. Both
run the same XSLT 1.0 stylesheets on the same document, so they do the same
work; each run is timed as a whole process (start, parse, transform,
serialize).

Measured in December 2026: input 200,000 records, 37 MB; median of 7 runs.

go-xslt 0.5.1 on an Apple M4, macOS, libxslt 1.1.35 / libxml2 2.9.13:

| Workload | go-xslt | libxslt / libxml2 | ratio | peak memory go-xslt | peak memory libxml2 |
|---|---|---|---|---|---|
| copy the whole document | 0.29 s | 0.72 s | 0.41× | 1,106 MB | 1,067 MB |
| recursive apply-templates, rebuilding every node | 0.41 s | 1.27 s | 0.32× | 1,113 MB | 1,074 MB |
| sort all records by two keys, text output | 0.37 s | 19.00 s * | — | 653 MB | 586 MB |
| Muenchian grouping with `xsl:key` | 0.29 s | 0.94 s | 0.30× | 617 MB | 538 MB |
| predicates, string and number functions | 0.28 s | 0.86 s | 0.33× | 645 MB | 590 MB |
| XSD 1.0 validation | 0.25 s | 0.59 s | 0.42× | 595 MB | 539 MB |

\* Not a sorting measurement. Almost all of libxslt's time here goes into
building the 5.6 MB text output: the libxslt 1.1.35 that macOS ships appends
each piece to one text node and measures that node's whole length again
every time, which grows quadratically. Current libxslt releases avoid this, as
the second table shows.

go-xslt 0.5.2 on a 4-core x86-64 virtual machine (Intel Xeon), Ubuntu 24.04,
libxslt 1.1.39 / libxml2 2.9.14:

| Workload | go-xslt | libxslt / libxml2 | ratio | peak memory go-xslt | peak memory libxml2 |
|---|---|---|---|---|---|
| copy the whole document | 0.75 s | 1.52 s | 0.49× | 825 MB | 1,147 MB |
| recursive apply-templates, rebuilding every node | 0.88 s | 2.17 s | 0.41× | 827 MB | 1,150 MB |
| sort all records by two keys, text output | 0.90 s | 1.75 s | 0.51× | 494 MB | 617 MB |
| Muenchian grouping with `xsl:key` | 0.81 s | 1.85 s | 0.44× | 475 MB | 573 MB |
| predicates, string and number functions | 0.74 s | 1.74 s | 0.43× | 497 MB | 587 MB |
| XSD 1.0 validation | 0.61 s | 1.61 s | 0.37× | 472 MB | 568 MB |

The times are elapsed time. go-xslt collects garbage on other cores while it
works, which libxslt, a single thread, has no counterpart for. The processor
time over all cores is in the next section.

## What 0.6.0 changed

0.6.0 is about the rules and tests of a compiled Schematron. Rules told apart
by the value of a child element are looked up by that value, and name tests and
prefixes cost less. A synthetic Schematron with a hundred rules in one mode, 200
small invoices, one process, on the virtual machine of the second table, median
of 9 runs, both versions in turns:

| | 0.5.3 | 0.6.0 |
|---|---|---|
| time | 149 ms | 112 ms |
| processor time | 186 ms | 151 ms |

The other workloads execute between 12 % fewer and 0.2 % more instructions than
with 0.5.3; the 0.2 % is compiling the DocBook stylesheets.

## What 0.5.3 changed

0.5.3 is about many small documents and one compiled stylesheet. The index
that finds the template rules for a node is kept in the compiled stylesheet,
and constructed elements share one list of namespace declarations. 200 invoices
checked with rules compiled from Schematron, one process, on the virtual machine
of the second table, median of 9 runs, both versions in turns:

| | 0.5.2 | 0.5.3 |
|---|---|---|
| time | 317 ms | 196 ms |
| processor time | 413 ms | 274 ms |
| memory allocated | 87 MB | 67 MB |
| objects allocated | 965,316 | 756,363 |

The workloads of the first tables execute the same number of instructions as
with 0.5.2, within 0.4 %.

## What 0.5.2 changed

0.5.2 takes less memory for a document and leaves less garbage behind. The
command line program also puts its first garbage collection off until the
document is in memory, which accounts for part of the times below; a program
that uses the library decides that itself (see `GOGC` further down). The same
virtual machine, whole process, median of 5 runs, both versions in turns:

| Workload | time 0.5.1 | time 0.5.2 | processor time 0.5.1 | processor time 0.5.2 | peak memory 0.5.1 | peak memory 0.5.2 |
|---|---|---|---|---|---|---|
| copy the whole document | 1.12 s | 0.71 s | 2.16 s | 0.99 s | 1,103 MB | 825 MB |
| recursive apply-templates | 1.29 s | 0.86 s | 2.30 s | 1.11 s | 1,110 MB | 828 MB |
| sort by two keys | 1.22 s | 0.92 s | 1.71 s | 1.06 s | 650 MB | 494 MB |
| grouping with `xsl:key` | 1.07 s | 0.83 s | 1.59 s | 1.02 s | 614 MB | 474 MB |
| predicates, string and number functions | 1.04 s | 0.72 s | 1.58 s | 0.90 s | 644 MB | 500 MB |
| XSD 1.0 validation | 0.87 s | 0.58 s | 1.41 s | 0.80 s | 592 MB | 472 MB |
| XSD 1.1 validation with assertions | 2.55 s | 1.95 s | 3.08 s | 2.16 s | 916 MB | 602 MB |

## What 0.5.1 changed

The first tables hold workloads whose cost grows with the input, and 0.5.1
hardly moved them. It is about expressions whose cost grew with the *square* of
the input. On a virtual machine of the same kind, 4,000 items (and 4,000 references to them), whole
process:

| Shape | 0.5.0 | 0.5.1 |
|---|---|---|
| `//item[@id = $x/@to]` for each of 4,000 references, no key | 8.46 s | 0.02 s |
| `xs:assert` that every reference names an item (XSD 1.1) | 9.28 s | 0.03 s |
| `count(../item[number(@n) > number(current()/@n)])` for each item | 14.58 s | 0.20 s |
| running total, `sum(preceding-sibling::item/@q)` for each item | 0.86 s | 0.02 s |
| `xsl:number` for each item, visited in sorted order | 0.09 s | 0.01 s |
| 1,000 template rules `item[@id = '…']`, 4,000 items | more than 60 s | 0.05 s |

## Reading the numbers

- go-xslt is faster than the C libraries on every workload both can run,
  validation included. Since 0.5.2 it also needs 17 to 28 % less memory (0.5.1:
  between 4 % less and 15 % more).
- The comparison is limited to what both can do. go-xslt also implements
  XSLT 3.0, XPath 3.1 and XSD 1.1, which libxslt and libxml2 do not.
- For documents too large for memory, XSLT 3.0
  [streaming](/guide/streaming) processes them in a few megabytes, whatever
  their size.
- A program that runs the same stylesheet many times should
  [compile it once](/guide/compiled-stylesheets); the numbers above include
  compiling the stylesheet on every run.

## Where the time goes

Six rounds of profiling and measurement brought go-xslt from 1.5–4.5 times
libxslt's time to where it is now:

- reusing evaluation contexts (per predicate, key walk, template match and
  XPath evaluation) instead of allocating one per node, carving parsed
  nodes from blocks, and matching XSD content models without per-element
  maps;
- an own XML tokenizer in place of `encoding/xml` that hands out pieces of
  the document instead of copies — it accepts and rejects exactly what
  `encoding/xml` did, which differential fuzzing and the W3C XML
  Conformance Test Suite check — about 260 MB less per 37 MB document;
- skipping the DTD passes for documents without a DOCTYPE, fewer
  allocations per template call, and serializing without building strings;
- matching simple patterns such as `node()` and `@*` without a full
  evaluation context, keeping `defer` out of the hottest functions, and a
  faster sort where the result is provably the same;
- normalizing whitespace in attribute values only where an attribute value
  actually contains a tab or line break, writing parsed nodes straight into
  their blocks, numbering document order while parsing, and building
  copies from per-run blocks;
- for XSLT 3.0: `xsl:for-each-group group-by` files its groups by key
  instead of comparing every item with every group so far (5× faster with
  5,000 groups); maps are persistent hash tries, so `map:put` no longer
  copies the whole map, and `array:append` appends in place — collecting one
  entry per record in `xsl:iterate` was quadratic and is now linear (5,000
  keys over 20,000 records: 53 s before, 0.4 s now); a typed parameter is
  bound without parsing its `as` type again on every call, and built-in
  functions convert their arguments with fewer allocations (12 % less time
  for a transform made of function calls).

- a seventh round, with a committed A/B harness (`scripts/perfab`) that
  runs 29 workloads on two builds — timed, and counted in instructions
  under cachegrind where the machine is too noisy to time — and passes a
  change only if no workload gets slower, bigger or different: `xsl:number` builds one evaluation
  context per numbering instead of one per candidate node (numbering 2,000
  records with `count="order|item"`: 3.3 s and 3.5 GB allocated before,
  0.55 s and 8 MB now); an `array(xs:string)` parameter accumulated with
  `array:append` in `xsl:iterate` was re-checked member by member on every
  step — the shared array now remembers the verified prefix, so 20,000
  records take 0.2 s instead of 8.5 s; and matching a single item against a
  declared type no longer boxes it into a slice (one allocation less per
  typed parameter, variable or result binding).

- the eighth round, on the validator, the readers and the string functions,
  judged by instructions executed under cachegrind and by allocations, since
  the machine could not time the change (two runs of the same build differed
  by up to 15 %): an XSD 1.1 assertion is evaluated against a detached copy
  of its element, which is now carved from two slabs instead of one
  allocation per node, with one annotation lookup per element or attribute
  instead of two per node, and identity constraints no longer rebuild a
  content-model map for every node a selector picks (XSD 1.1 validation of
  the 200,000-order document: 20 % fewer allocations, 9 % fewer
  instructions); the streaming reader allocates an element together with
  its attributes (8 % fewer allocations in the streaming workload);
  `fn:string-join` joins nodes without atomizing them into a new sequence,
  `fn:normalize-space` returns an already-normalized string as it is,
  `fn:upper-case`/`lower-case` take an ASCII path, `fn:tokenize`/`replace`/
  `analyze-string` decide "matches the empty string" once per pattern and
  `format-date` reads its picture by byte (the function-call workload: 7 %
  fewer instructions and allocations; the string workload: 4 % fewer
  instructions, 6 % fewer allocations, 40 MB less allocated);
  `fn:json-to-xml` builds its tree from slabs with children slices made to
  size (6 % fewer allocations in the JSON round trip); and indentation is
  written from a constant instead of a string per element. No workload
  executes more instructions than before, and every output is byte-identical.

- a ninth round, on the evaluation context and the value model: the static
  base URI of an expression (the `xml:base` chain above its element in the
  stylesheet, which `doc()`, `document()`, `unparsed-text()`,
  `static-base-uri()` and a few others read) was walked before every
  evaluation of every expression in a stylesheet loaded from a file; it is
  now computed when one of those functions asks for it (HTML output
  workload: 4 % fewer instructions); and four places that turned a node
  set into a boxed sequence of items — `fn:subsequence`, matching a node
  set against a declared type, the string of a one-item `xsl:value-of` or
  attribute value template, and `current-group()` — now work on the node
  set itself (deep named-template recursion: 9 % fewer instructions, 5 %
  fewer allocations; 200 transforms in one process: 5 % fewer
  instructions, 9 % fewer allocations; the function-call workload: 3 %
  fewer allocations; the regular-expression workload: 4 % fewer). No
  workload executes more instructions than before, and every output is
  byte-identical.

- a tenth round, in two parallel halves. The validator's half: an XSD 1.1
  assertion is evaluated against a detached copy of its element, and that
  copy was carved from two fresh slabs per element, every typed node in it
  got a node extension of its own, and every assertion allocated an
  evaluation context, a variable resolver and an empty `$value`; the copy now
  comes from one arena the validation call keeps — reset for every element,
  its slabs grow to the largest tree and then serve every later one, with a
  third slab for the extensions, sized by the same walk that already counts
  the nodes and now also looks each one's type annotation up once — and one
  context and resolver are reused until a function item captures them.
  Identity constraints reuse one context the same way, take the evaluator's
  node set as it is instead of copying it, and build each key tuple field by
  field in one buffer (a string-typed field appended directly, since its cast
  hands the lexical back unchanged) instead of one string per field plus
  one for the join; and the per-element count of children that XSD 1.1's
  dynamic Element Declarations Consistent check needs is kept only where
  the content model has a lax or strict wildcard, the only case that ever
  reads it. XSD 1.1 validation of the 200,000-order document: a third
  fewer allocations, 60 % fewer bytes allocated, 9 % fewer instructions,
  11 % less peak memory. No workload executes more instructions than
  before, and every output is byte-identical. Tried and dropped: carving
  the streaming reader's nodes from shared slabs would have saved a fifth of
  that workload's allocations, but a slab is one object to the collector,
  so the dead records sharing a slab with a live one kept their own
  children — and, slab by slab, the whole document — reachable; the
  memory-bound tests caught it (1.2 GB peak for 82 MB of input where 0.1 MB
  is the norm). Also dropped: a non-recursive walk for the XSD 1.0
  schema-location-hint check, which saved 0.1 % of the instructions and
  cost an 8 MB stack of child pointers.

- a tenth round, part A, on the evaluator and the serializer, under the same
  harness and the same rule (no workload may allocate more, grow or execute
  more instructions): the html serializer parsed the usually empty
  html-version string for every element to decide prefix normalization,
  allocating a parse error each time — it is decided once per serialization
  (HTML output workload: 3 % fewer instructions, 7.5 % fewer allocations);
  an attribute value template is built in one allocation from parts
  collected on the stack, and a one-expression template is its part's own
  string (HTML: 8 % fewer allocations; 200 transforms in one process: 3.5 %
  fewer); the backwards-compatibility scope of an instruction (its
  ancestors' `[xsl:]version` attributes) is remembered per run instead of
  walked for every xsl:value-of, attribute value template, xsl:number and
  xsl:call-template under a version="1.0" stylesheet; xsl:value-of and
  xsl:sequence check a node-set result for map or function items without
  boxing it, and a literal result element's children are rebuilt only when
  there is an empty text node to drop (HTML: 7 % fewer allocations); an
  xsl:key index whose pattern can match elements only is built over the
  elements alone — the attributes and text nodes, most of the tree, were
  each handed to the matcher to be rejected by kind; a template or function
  call starts its callee with the caller's spare scope-stack capacity, the
  context a declared type is matched in is remembered per run, and the key
  of a stylesheet function is one concatenation; the simple map operator, a
  postfix path step and a predicate over non-node items reuse one evaluation
  context per loop, as predicates over nodes already did, replaced only once
  a function item captured it (grouping into a map with JSON output: 8 %
  fewer bytes allocated); and the apply-templates select `@*|node()` hands
  its node set back without boxing it into an interface, which was 94 % of
  the allocations of the template-dispatch workload. No workload executes
  more instructions than before, and every output is byte-identical.

- an eleventh round, part A, on the evaluator, the value model and the
  functions, under the same harness and rule: a node test (128 bytes) was
  copied three times for every candidate node of every axis step and
  pattern match, and xsl:number asked its count pattern for every candidate
  whether it needs a full context — numbering 2,000 records with
  position()/last(): 31 % fewer instructions, and 2–4 % fewer in every
  workload that walks axes; a `for` expression reuses one context per loop
  and a result's items are appended without boxing a single item first; a
  template or function frame keeps its bindings in a short slice instead of
  a map; format-date's plain digit pictures ([D01], [Y0001]) are formatted
  without parsing them into maps; a valid JSON text is tokenized in place
  rather than through json.Decoder.Token, which decoded every scalar through
  Decode and built a syntax error it discarded for each (JSON round trip:
  40 % fewer instructions, 45 % fewer allocations, 20 % less bytes
  allocated; a text the Decoder rejects still goes through it for its
  error); a value comparison and a built-in's string argument atomize a
  singleton without building a sequence, a small integer cast from a
  lexical reuses the cached Atomic, a plain decimal lexical becomes a Rat
  from an int64 mantissa (XSD 1.1 assertions over the 200,000-order
  document: 10 % fewer instructions, 28 % fewer allocations); concat and
  string-join build their result in one allocation; xsl:next-iteration no
  longer panics and recovers once per iteration to compare two errors; a
  map key's category sits beside its string instead of being prefixed to
  it (one concatenation less per map operation on a string key); and
  tokenize on a pattern of plain characters splits on the string. The
  function-call workload: 16 % fewer instructions, 29 % fewer allocations;
  deep recursion: 15 % fewer instructions; iterating over maps: 12 % fewer
  instructions; the string workload: 6 % fewer instructions, 18 % fewer
  allocations. No workload allocates more; the one workload that executes
  more instructions is the key lookup one, 0.6 % more against 2 % fewer
  allocations, from the one-allocation concat. Every output is
  byte-identical. Tried and dropped: handing key()'s result out as the
  index's own list (the receiver may reuse a node set as a buffer, and
  did), and a SERE0006 scan that read a result tree eight bytes at a time
  — ordinary output is full of newlines, each of which tripped the word
  test, so it executed more instructions than the byte loop it replaced.

- an eleventh round, part B, on the readers, the compiler and the validator
  (part A, in parallel, took the evaluator). The streaming reader read its
  tokens through `encoding/xml`, which allocated for every one of them — the
  boxed token, a copy of every name, attribute value and text run, the
  attribute list — half of a streamed transformation's allocations; it now
  runs the engine's own tokenizer over a window of the input (a token that
  reaches the window's end is scanned again once more input is read, so
  every token arrives whole), and a streamed record's strings are pieces of
  that window (streaming the 200,000-record document: 65 % fewer
  allocations, a fifth less allocated, 55 % fewer instructions, half the
  time; the memory bound is unchanged, and the reader is checked against the
  buffered parser at every window size from one byte). Compiling a
  stylesheet parsed every included or imported module twice — once to
  establish the static parameters across modules, once to compile it — and
  now hands the first tree to the second pass; the compiler also stops
  copying every element's attribute list and child list it does not change,
  and sizes an instruction list once (compiling the DocBook stylesheets: 30
  % fewer instructions, a fifth fewer allocations, 38 % less allocated). XSD
  1.1 validation recorded the typed-value annotation of every simple-typed
  node of the instance in one map for its assertions to read, 2.4 million
  entries for the 200,000-record document; the map is now emptied whenever
  no open element has assertions, so it stays the size of one record (6 %
  less allocated, 2 % less peak memory, 2 % fewer instructions). The parser
  resolves an unprefixed element name without a map lookup, and the
  serializer decides the output version once, keeps the default namespace in
  a field instead of a map entry, and checks whether a value needs escaping
  with a table instead of building a character set per call (copying the
  whole document: 11 % fewer instructions; rebuilding every node: 6 %; the
  HTML output workload: 4 %). No workload executes more instructions than
  before, and every output is byte-identical.

- a twelfth round, part A, on the evaluator and the XSLT instructions,
  under the same harness and rule: a path expression's node set was boxed
  into an interface value every time it was evaluated — one allocation per
  predicate, comparison operand, function argument, select, test, value-of
  and attribute value template, 16 % of all allocations of an XSD 1.1
  validation and 29 % of the XPath 1.0 predicate workload — and the
  consumers that only read the nodes now take the set itself (a predicate
  that is a path is an existence test; a comparison atomizes the set
  directly; a built-in's path argument is converted to the declared atomic
  type on the spot, exactly as the argument check would convert the boxed
  set, so the check then finds it matching; count, exists, empty, boolean
  and not are answered from the set; xsl:for-each runs over the set without
  copying it twice; a key index takes each node's key string from it); the
  arguments of the string, number, date-component, aggregate and node-name
  built-ins live on a per-evaluation stack instead of a slice allocated per
  call (the implementations were read one by one: none keeps its argument
  slice); five one-item argument helpers (string-length and friends,
  fn:string, the xs: constructors, a plain Go string argument, string-join
  over tokenize's strings) no longer build a sequence or an Atomic to read
  one value from it; a `for` expression reads its binding sequence in place
  and starts its result at the right size; a 1.0-compatible arithmetic
  operand and an xsl:sort key are atomized without a one-item sequence; and
  xsl:next-iteration hands its values on in a slice, not a map. What a call
  can do without boxing is decided once per call node, so a call that can
  do nothing of it costs one load — the first version decided it per call
  and added call frames on the hottest paths, which cachegrind showed as
  1.7 % more instructions on the string workload with no allocation saved;
  every such frame was removed before anything was kept. The function-call workload: 10 % fewer instructions, 31 % fewer allocations, 18 % fewer bytes allocated; the string workload: 6 % fewer instructions, 31 % fewer allocations; key lookups: 5 % fewer instructions, 23 % fewer allocations, 9 % less peak memory; XSD 1.1 assertions over the 200,000-order document: 4 % fewer instructions, 20 % fewer allocations; the XPath 1.0 predicate workload: 28 % fewer allocations; HTML output: 16 % fewer allocations. No workload allocates more or executes more instructions beyond the counter's spread, and every output is byte-identical.

- a twelfth round, part B, on the readers, the validator and the compiler
  (part A, in parallel, took the evaluator). The streaming reader allocated
  a child list for every element that had any children, most of them leaves
  holding one text node; a streamed element's allocation now carries the
  slot for its first child, which costs nothing — a node is 152 bytes, so an
  element with up to three attributes ended 8 bytes short of its allocation
  size class — and the reader keeps one frame per open element in place of
  three stacks (streaming the 200,000-record document: 17 % fewer
  allocations, 5 % fewer instructions). The parser looked every token's
  line and column up, scanned each element's attributes a second time for
  xml:space, and kept six parallel stacks of what it knows about the open
  elements; it now looks a position up only where a node or an error
  message keeps it, notes xml:space while it resolves the attributes, and
  keeps one frame per open element (copying the whole document: 5 % fewer
  instructions; every workload that parses the large document 2–5 %
  fewer). The validator found an element's xsi:type and xsi:nil, and the
  XSD 1.0 schema-location hints, with one pass over the attributes per
  name, and looked each child's declaration up by hashing its name; it now
  finds them in one pass, and a content model of up to eight declared names
  is searched as a list kept in the model itself (XSD 1.0 validation of the
  200,000-order document: 7 % fewer instructions in all, with the parser's
  share). The compiler asked, for every whitespace-only text node of a
  stylesheet, whether xml:space preserves it by walking its ancestors; it
  asks once per parent element (compiling the DocBook stylesheets: 3 %
  fewer instructions). No workload executes more instructions than
  before, and every output is byte-identical. Tried and dropped:
  lower-casing each attribute name once in the HTML serializer saved 1 %
  on the HTML workload but cost the xml output method a check per
  attribute (0.5 % more instructions on the identity workload).

- a thirteenth round, part A, on the value model, the functions and the
  XSLT instructions, under the same harness and rule: an xs:decimal was a
  big.Rat — three to five allocations to read one from a lexical, as many
  for every sum or product, a dozen to format one — and is now held
  compactly, as an int64 mantissa and a scale inside the same 64-byte
  Atomic, whenever its value fits (a repeating quotient or more than 18
  digits keeps the Rat), with addition, subtraction, multiplication,
  rounding, comparison, casting and formatting done in integers and checked
  against the Rat path to the bit over 435 lexicals pairwise (deep
  recursion summing decimals: 13 % fewer instructions, half the
  allocations; xsl:iterate with a decimal map: 13 % fewer
  instructions, 29 % fewer allocations; XSD 1.1 assertions: 3 %
  fewer instructions); format-number renders a compact decimal or an int64
  integer in integer arithmetic (number formatting: 27 % fewer
  instructions, 48 % fewer allocations; 200 transforms in one process:
  15 % fewer); an xsl:sort key that selects one unannotated node is
  classified from the node, without boxing the set or atomizing it (sort:
  5 % fewer instructions, 46 % fewer allocations, with the next item);
  a string parameter's one plain node is passed as the bare node instead of
  a set around it, in 1.0 compatibility mode too (the string workload: 11 %
  fewer allocations; the XPath 1.0 predicate workload 24 %, regular
  expressions 12 %); key() keeps its search values on the stack; a call
  chain's scope stack and a function call's frame are kept for the next
  call (the function-call workload: 5 % fewer allocations); and generate-id
  returns its id as the plain string (Muenchian grouping: 3 % less
  allocated). No workload allocates more or executes more instructions beyond the
  counter's spread. Every output is byte-identical.

- a thirteenth round, part B, on the readers, the validator and the
  serializer (part A, in parallel, took the evaluator). A streamed element's
  allocation already carried its attribute nodes and the slot for its first
  child; when the input shows character data right after the start tag, the
  shapes with up to two attributes now carry the node for that first text
  child too — a text node alone took a 160-byte allocation, and each shape
  with one more node ends in the class the two took together, so a leaf
  record costs one allocation less for the same bytes, and nothing lives
  longer, since the element and its text child keep each other alive anyway
  (streaming the 200,000-record document: 15 % fewer allocations, 2 % fewer
  instructions; the memory bound is unchanged). The validator's identity
  constraints evaluated every selector and field through the boxing
  evaluator, built a string for every key tuple to insert it and another to
  look it up, resolved a field's type twice and memoised the type of every
  leaf element; they now take a path's node set as it is, keep the tuples of
  a table in one byte arena and look a tuple up in place, resolve the type
  once, and memoise only the elements a later lookup can walk through — and
  the assertions' built-in calls push their arguments on a per-call stack
  instead of allocating a slice each (XSD 1.1 validation of the
  200,000-order document: 17 % fewer allocations, 7 % less allocated, 5 %
  fewer instructions). XSD 1.0's rule on late schema-location hints was
  enforced by a walk over the whole instance that recorded every namespace,
  for every validation; a hint on the document element itself can never
  break the rule, so the walk now runs only when a cheaper scan finds a hint
  below the root, and an attribute use is marked present by the position
  its lookup found instead of a second search (XSD 1.0 validation of the
  same document: 4 % fewer instructions). The html serializer looked an
  element's URI-valued attributes up for every attribute, lower-casing the
  names twice; it looks them up once per element, outside the xml method's
  path — the first
  version put one test per element on that path too, and cachegrind showed
  it as 0.4 % more instructions on the identity workload — and the content
  opener of an element is written without concatenating (HTML output: 4 %
  fewer instructions; copying the whole document: 1.5 %; rebuilding every
  node: 1 %). No workload executes more instructions than before beyond the
  counter's spread, none allocates more, and every output is byte-identical.

- a fourteenth round, part A, on the evaluator, the value model and the
  key index, under the same harness and rule: a path of one predicate-free
  child or attribute step ("@id", "customer") allocated its node set on
  every evaluation, although most readers of such a set drop it at once —
  a built-in's argument converted to its declared type, count and the other
  node-set tests, a predicate's existence test, a comparison's operand,
  xsl:value-of, an attribute value template, xsl:if, a key's use, a sort
  key — and these now build the set in one scratch array the evaluation
  owns (the step itself evaluates nothing, so nothing can run between
  building and reading it; the few readers that pass the set on detach a
  copy), which fused arguments have that shape being decided once with the
  call's plan (sort: 6 % fewer instructions, 60 % fewer allocations; the
  XPath 1.0 predicate workload 3 % and 49 %; regular expressions 3 % and
  30 %; the string workload 5 % and 18 %; HTML output 6 % and 16 %;
  streaming 3 % and 12 %; XSD 1.1 assertions 2 % and 10 %); an xs:integer
  was a big.Int — an allocation or two for every position(), count, sum and
  parsed lexical, three to format one — and is now held compactly as an
  int64 inside the Atomic whenever its value fits, with addition,
  subtraction, multiplication, idiv, mod, sum, comparison, casting,
  formatting and the map key done in integers, every overflow checked and
  sent to big.Int, and an integer div whose quotient terminates computed as
  the compact decimal directly, all checked against the big.Int path
  pairwise over the int64 boundaries (key lookups: 7 % fewer instructions
  and 31 % fewer allocations with the two items around it; number
  formatting 4 % and 13 %); a large key index takes each entry's first slot
  from a shared 512-byte chunk — a larger chunk carries Go's allocation
  header and lands in the next size class, which cost 380 KB over the keys
  workload before it was measured, and a field more on the engine struct,
  1,024 bytes, the end of its class, cost 128 bytes per run; string(customer)
  and xs:decimal(price) — fn:string or a constructor over a one-step path —
  pass the path's one node as the bare node, with the set and the argument
  slice on the scratch stack (xsl:iterate with a decimal map: 5 % fewer
  instructions, 15 % fewer allocations; group-by with JSON output 3 % and
  10 %; 200 transforms in one process 3.5 % and 13 %); a value converted to
  a declared atomic type atomizes a node item without a one-item sequence
  around it (deep recursion: 1 % fewer instructions, 10 % fewer
  allocations); and a JSON object being built grows two lists instead of
  three, the marks for pre-escaped keys existing only once one is marked
  (the JSON round trip: 3 % fewer instructions, 6 % fewer allocations). No
  workload allocates more or executes more instructions beyond the
  counter's spread, and every output is byte-identical.

- a fourteenth round, part B, on the readers, the serializer, the validator
  and the compiler (part A, in parallel, took the evaluator), under the same
  harness and rule. The serializer wrote a start tag as four calls to the
  output writer, its ">" as a fifth and an end tag as three more, each
  indentation line break and run of spaces another: an element cost eight to
  ten calls through the writer interface, 9 % of the instructions of a copy
  of a large document. Each tag now reaches the writer in one call, built in
  the scratch buffer the attributes already used (copying the whole
  document: 6.6 % fewer instructions; rebuilding every node: 3.3 %; HTML
  output: 2.3 %; streaming 1.1 %; 200 transforms in one process: 1 %). The
  tokenizer's read of one structural byte could not be inlined, so a start
  tag cost a call per byte between its names and values; the common case is
  inlined at those sites (copying the whole document: 2.7 % fewer
  instructions; XSD validation 2.4 %, the XPath 1.0 predicates 2.6 %,
  streaming 3 %, template dispatch 1.3 %, compiling the DocBook stylesheets
  1 %). The parser looked three DTD tables up for every element, attribute
  and text run of a document without a DOCTYPE, and found a token's line
  with one search call per line; the lookups now run only with a DOCTYPE,
  and a span of up to 16 bytes — the indentation between two tags — is
  read by a byte loop while a longer one keeps the library search (together
  1.2 % fewer instructions copying the document, 1 % validating it, 0.7 %
  compiling the stylesheets; a first version counted a span's line breaks
  with strings.Count and walked back to the last one, which cost the long
  lines of a stylesheet 0.4 % and was taken out again). Both readers shared
  the indentation runs through a map, one lookup per run; the run last seen
  of each length answers nearly every run with one comparison (0.3 %). The
  streaming reader looked the default namespace up for every unprefixed
  element, asked its nil DTD tables all the same, and checked every
  attribute value for a tab or line break with strings.ContainsAny, which
  tests a short value byte by byte against the three characters: it keeps
  the default namespace in its frame and scans with a byte loop (streaming
  the 200,000-record document: 8 % fewer instructions). Under the html
  method every text node and attribute value was decoded rune by rune for a
  C1 control and every attribute name lower-cased through a call; one byte
  search (0xC2, the lead byte of U+00A0 and of every C1 control) gates the
  nbsp mapping and the C1 scan, and a lower-case ASCII name is returned
  after one look (HTML output: 1.1 %). The validator made two maps
  for every element validated — the derivation-chain guard of the effective
  attributes and particle, and the identity-constraint scope table — and a
  new map, even one that never leaves the stack, draws a hash seed from the
  runtime's random source; an underived type answers at once, a derived
  chain is guarded by a list on the stack, and the scope table exists only
  for an element declared with constraints (XSD 1.0 validation of the
  200,000-order document: 3 % fewer instructions; XSD 1.1: 1.3 %). A simple
  type's primitive and whitespace handling, walked down the base chain
  several times for every value, are recorded once when the schema is
  compiled (1.5 % and 0.7 %). The use-when pruning walk of the compiler
  passes a text node without two calls (0.8 %). Over the whole round,
  against the version before it: copying the whole document executes 10 %
  fewer instructions, streaming 12 %, XSD 1.0 validation 8 %, template
  dispatch and HTML output 5 %, regular expressions 4 %, the XPath 1.0
  predicates, sorting and XSD 1.1 validation 3.4 to 3.7 %, compiling the
  DocBook stylesheets 2.5 %, and every other workload between 0.1 % and
  3.3 %. No workload executes more instructions than before beyond the
  counter's spread, none allocates more, and every output is byte-identical.
  Tried and dropped: a branch-free gathering of a text run's byte classes
  in the tokenizer (an OR per byte cost 0.3 to 0.5 % more than the
  predicted branch it replaced, on every workload that parses); noting a name's colon
  while the name is read, to spare the search for one (a stylesheet's names
  are mostly prefixed, so the per-byte test was added and the search still
  ran: 0.9 % more on the compile workload); a substring pre-check before
  the XSD 1.0 year-zero rule (two strings.Contains per value cost 3 % more
  than the short type walk they were to spare); and jumping from tag to tag
  with strings.IndexByte in the attribute-whitespace normalization (the
  text between a stylesheet's tags is a few bytes; the call cost more than
  the byte loop).

- a fifteenth round, part A, on the evaluator, the value model and the
  XSLT instructions, under the same harness and rule. A path of several
  steps built the node set of every step as its own, and a step over
  several context nodes a set per node copied into the step's; the sets of
  the steps another step follows are now built in two arrays the
  evaluation scratch lends in turns, a step's nodes are appended straight
  into the one being built, and the last step's set is built where its
  reader wants it — the scratch array the readers of a one-step path
  already use (a fused built-in argument, fn:string's and a constructor's
  bare argument, count and the set tests, a comparison's operand, a path
  predicate, xsl:value-of, attribute value templates, tests and keys) — or
  copied out once at its final size (typed functions over the record:
  11 % fewer allocations from the first, 10 % more from the second;
  string functions 23 %; the XPath 1.0 predicates 24 %; XSD 1.1
  assertions 6 % and 3 %; deep recursion 8 %; group-by 7 %; 200 transforms
  in one process 9 %). A decimal quotient went through big.Rat even where
  it terminates, and fn:sum over decimals added every operand as a Rat
  before compacting the result: div, idiv and mod divide the compact
  mantissas (a Rat only for a repeating quotient), sum keeps a running
  int64 while nothing overflows and avg divides it, every path falling
  back to the Rat and checked against it pairwise (group-by with JSON
  output: 40 % fewer allocations; number formatting 5 %). Muenchian
  grouping, generate-id(.) = generate-id(key('k', x)[1]), built two id
  strings per test only to compare them; the parser marks such a
  comparison and it is answered from the nodes — an id is the tree root,
  the document order and a namespace node's prefix, so two are equal
  exactly when those are, "" only to another empty argument — with every
  unusual case left to the functions (the Muenchian workload: 9 % fewer
  instructions, 27 % fewer allocations). xsl:for-each-group's group-by
  boxed, atomized and bucketed every item's key and scanned the bucket;
  under the codepoint collation every string in a bucket is the same key
  as every other, so a key that is one plain node finds its group by the
  node's string value in a map of the string class alone, building an
  atom only for a new group (group-by with JSON output: 58 % fewer
  allocations; 200 transforms in one process 12 %). A for or quantified
  expression made a binding per item and a context per loop; the argument
  stack now counts the captures of every context sharing it, so the loop
  rebinds one binding in place while no function item was made during the
  body, and the per-item loops lend their scratch contexts from a pool
  (typed functions: 4.5 % fewer allocations and 9 % fewer bytes; the JSON
  round trip 1.5 % and 6.5 %). A plain node cast to a numeric or date/time
  type, an xs:string argument given as a plain node or a plain string, an
  arithmetic operand that is an atomic value and a map call's key skip the
  intermediate atom (xsl:iterate with a decimal map: 15 % fewer
  allocations; string functions 15 %; group-by with JSON output 20 %;
  number formatting 12 %; deep recursion 9 %). An xsl:iterate iteration
  keeps its scope frame for the next one under the capture-generation rule
  a function call's frame already follows, and xsl:next-iteration travels
  as a pointer holding the values of up to two parameters itself (the
  decimal map: 7 % fewer allocations; the array: 24 %). And xsl:number's
  walk over the preceding siblings was quadratic over a long sibling list
  numbered node after node; the run remembers, per instruction and parent,
  the last sibling it numbered and counts on from there whenever the match
  is a function of the node alone (xsl:number with position()/last() over
  2,000 records: 0.37 s to 0.08 s of CPU, 80 % fewer instructions). A map
  called as a function, $m($k), allocated an argument slice, a table of
  argument holes and an item slice around the map to count it, and a
  literal predicate over a sequence, ($m($k), 0)[1], built a context per
  item: the one argument of a map call is the key, the hole table exists
  only for a partial application, the literal indexes the sequence, a
  sequence constructor starts with room for its parts, and xsl:iterate's
  loop reads the next-iteration sentinel by a type assertion where
  errors.As had allocated its target per iteration (the decimal map: 31 %
  fewer allocations; the array 16 %; typed functions 5 %). Over the whole
  round, against the version before it: xsl:number with position()/last()
  executes 80 % fewer instructions, group-by with JSON output 16 %,
  xsl:iterate with a decimal map 14 %, the Muenchian grouping 9.5 %, number
  formatting 7 %, typed functions 6.7 %, the string functions 5.7 %, 200
  transforms in one process 5.5 %, xsl:iterate with an array 4.4 %, deep
  recursion 1.5 %, regular expressions and the JSON round trip 1.1 %, and
  the rest between 0 and 0.6 %; allocations fall by half on group-by with
  JSON output, by 43 % on the decimal map, by a third on the string
  functions, by 27 to 30 % on typed functions, the array, 200 transforms
  in one process and Muenchian grouping, by a fifth on the XPath 1.0
  predicates, number formatting and regular expressions, and by 17 % on
  deep recursion. No workload executes more instructions than before beyond
  the counter's spread (0.3 % tonight between two runs of one binary), none
  allocates more, and every output is byte-identical. Tried and dropped:
  copying a path's last step
  set always (a 200,000-node set copied: 1.6 MB more on two workloads),
  copying a single-node non-direct step's set into the lent array (160 KB
  more on the JSON round trip), and keeping a last-step set beyond the
  pool's bound as the scratch (a reader passing a large set on copied it:
  0.9 MB more on the XPath 1.0 predicates).

- a fifteenth round, part B, on the validator, the readers, the serializer
  and the compiler (part A, in parallel, took the evaluator), under the same
  harness and rule. The validator asked, for every attribute use of every
  element, whether the use's own attribute was present by scanning every use
  for its name, twice; the use's position answers. Its linear content-model
  matcher compared a child's name with an element particle twice, once to
  see whether the particle could start and once to consume the child; one
  comparison does both. A simple type the compiled schema records knows
  whether its facets constrain anything, whether the XSD 1.0 year-zero rule
  has anything to look at for its primitive, and its whiteSpace mode as a
  constant, so the four facet checks, the rule and a switch on the mode's
  name are skipped where they decide nothing; the error location is stamped
  by a wrapper instead of a deferred call per element, the open-content
  chain is guarded by a list on the stack instead of a map per element, an
  element's child model is looked up once instead of three times, and its
  child elements and character data are found in one pass (XSD 1.0
  validation of the 200,000-order document: 12.3 % fewer instructions, then
  0.5 %; XSD 1.1: 4.3 %, then 0.5 % and 0.1 %). The parser scanned every
  attribute value of every start tag for a tab, LF or CR to decide whether
  its lazy whitespace pre-pass has to run, and the streaming reader scanned
  them again to normalize; the tokenizer's fast path classifies every byte
  of a value anyway, so a tab or line feed is now a byte the value needs a
  look for, and only the rare value that needed one is scanned. The
  tokenizer's white-space skip takes one table look per byte instead of a
  four-way comparison (and is inlined at the start-tag sites), both
  readers' open frames are filled in place instead of appended as a literal
  copied from the stack, and the parser's pending text run is flushed only
  when one is open (copying the whole document: 2.7 % fewer instructions;
  XSD 1.0 validation 2.6 %; compiling the DocBook stylesheets 1.7 %; keys
  1.5 %; template dispatch 1.4 %; streaming 1.2 %). Both readers read a
  token from the tokenizer's own fields instead of a copy made for every
  tag, and the streamed retry restores only its position (copying the whole
  document: 1.2 %; XSD 1.0 validation 1 %); the ID normalization of an
  ordinary attribute returns from an inlined test (0.6 % and 0.5 %); an
  element or attribute name is read without the call between nsname and
  readName (copying the whole document 0.9 %, XSD 1.0 validation 0.9 %,
  streaming 0.9 %); and a name's bytes are read with one table look each instead of two
  comparisons, the high bits gathered by an OR telling afterwards whether
  the name was all ASCII (0.4 % on every workload that parses the
  document). The streaming reader interned every element name
  through a map; a 64-slot cache in front of it, indexed by the name's
  length and first and last bytes, answers a recurring name with one
  comparison (streaming the 200,000-record document: 2.8 % fewer
  instructions), and its prefix-undeclaring check is made where the
  declarations are found (0.3 %). The html output method looked every
  attribute name up in the boolean-attribute map and, for an element with
  URI-valued attributes, in that element's map; both are string switches
  now (HTML output: 5.9 % fewer instructions), and the serializer decides
  the output method and the normalization form once instead of comparing
  their names for every element and value (copying the whole document:
  0.5 %). The compiler's attribute-set and call-template reference checks
  walk the stylesheet once instead of twice, with the error reported for
  any stylesheet unchanged, and white-space-only text is judged by a table
  (compiling the DocBook stylesheets: 0.8 % fewer instructions); the ASCII
  rows of the name-character predicates the XPath lexer asks for every
  character of a name are tables (1.1 %); an element's shadow attributes
  and use-when are found in one pass over its attributes (0.7 %); and a
  literal result element's ambient namespaces are gathered into a reused
  list, with exclude-result-prefixes parsed once per declaring element
  instead of once per literal result element (1.2 % fewer instructions,
  2.1 % fewer allocations). Over the whole round, against the version
  before it: XSD 1.0 validation executes 17 % fewer instructions, the HTML
  output, streaming, compiling a stylesheet and XSD 1.1 validation 6 to 7 %
  fewer, copying a document 5 % fewer and the key lookups 3 % fewer (the
  cumulative per-candidate counts; the whole-round table was measured on the
  tree combined with part A). No workload executes more instructions than before
  beyond the counter's spread, none allocates more, and every output is
  byte-identical. Tried and dropped: comparing an XSD name's local part
  before its namespace (0.25 % more on XSD 1.0 validation: an equal-length
  empty namespace costs no comparison call), and walking the parser's node
  slabs by an index instead of reslicing them (0.5 % more copying the
  document, confirmed against an A/A pair).

- a sixteenth round, part A, on the XPath parser, the value model, the
  functions and the XSLT instructions (part B, in parallel, took the
  readers, the validator and the compiler), under the same harness and
  rule. Every parse of an expression, pattern alternative or sequence type
  grew its token slice from one token — four allocations for the five
  tokens of an average DocBook expression, a sixth of all allocations of
  compiling that stylesheet; a parse keeps none of its tokens, so the slice
  now comes from a pool and goes back when the parse is done (compiling the
  DocBook stylesheets: 5.8 % fewer instructions, 21 % fewer allocations;
  200 transforms in one process compiling each time 0.4 %; number
  formatting 0.75 %). A typed binding of a node set — a parameter declared
  element(order)* — had every node taken through the general item-type
  test: the type's switch, the node assertion, the kind test's switch, the
  name's prefix resolution and default-namespace reading, for every node,
  every time; a kind test that reads nothing but a node's kind and name is
  now settled once per set and the nodes compared with it in place (deep
  recursion, whose 500-node parameter is checked at every level: 39 % fewer
  instructions). xsl:number evaluated and parsed its format string into
  prefix, tokens and separators on every execution, parsed an absent
  start-at through strings.Fields, and allocated its matcher, its number
  and, under level="multiple", the ancestor chain; a constant format or
  start-at is parsed once at compile time, the matcher and the numbers live
  on the stack, and the default token on an ordinary number is
  strconv.FormatInt (xsl:number with position()/last(): 3.5 % fewer
  instructions, 59 % fewer allocations). map:put on a frozen map copied
  every node on the key's path for the new version as two allocations, the
  node and its slot slice; the slots now live in an array behind the node,
  sized by their count, so a copy, a new leaf and a split are one
  allocation each (xsl:iterate with a decimal map: 2.5 % fewer
  instructions, 14 % fewer allocations, 1.0 % MORE bytes allocated — the
  array behind a node is rounded up to the allocator's size class where
  the separate slice was not, 923 to 933 MB over the run, against 18 %
  fewer allocations and 14 % less CPU time; the JSON round trip 0.9 % and
  2.7 %; group-by with JSON output 0.4 % and 4.4 %). fn:round of a decimal
  quotient that does not terminate (a price divided by three, an exact
  big.Rat) went through a big.Int power per call, a Rat product and
  quotient each normalized by a GCD and the search for the compact form;
  the same half-up rounding is four big.Int operations and a table of
  powers, and the compact decimal is built from the int64 result (number
  formatting: 6.2 % fewer instructions, 19.5 % fewer allocations). An
  aggregate over a node set — sum(key('k', $c)/price) over a group,
  sum(items/item/@qty) in every record — atomized every node to an untyped
  atom and cast that to a double atom, two allocations per node, to add
  two float64s; when every node is plain and every string is a double, the
  doubles are read from the strings and summed, averaged or compared as the
  general branch does, and anything else leaves the call to that branch
  with its errors (Muenchian grouping: 4 % fewer instructions, 22 % fewer
  allocations; the XPath 1.0 predicates 2.5 % and 86 %). parse-json built
  every object as two lists grown from nothing, eight allocations for five
  members and a fifth of the JSON round trip's; the members are one list
  whose first four live in the object itself (the JSON round trip: 10 %
  fewer instructions, 18 % fewer allocations; group-by with JSON output
  1.7 % and 8.5 %). key()'s common lookup copied the index's entry list on
  every call, a fifth of the allocations of the key and grouping
  workloads; it now hands out the list itself with its capacity cut, which
  round 11A had tried and seen corrupt the index — this time every index
  list was shadow-copied as it was built and compared, node by node, at the
  end of every case of the XSLT30 suite in both modes, 8,647 and 12,317
  cases with the usual fail lists and no list changed, so the lists are
  read-only and documented as such (key lookups: 1.1 % fewer instructions,
  8.7 % fewer allocations; Muenchian grouping 1.6 % and 12 %; 200
  transforms in one process 0.4 % and 2 %). And fn:tokenize on a literal
  pattern split the input
  into a string slice and copied it into an item slice; the tokens are
  written into the item slice directly (typed functions over the record:
  0.6 % fewer instructions, 2.5 % fewer allocations). Over the whole round,
  against the version before it: deep recursion executes 39 % fewer
  instructions, the JSON round trip 11 %, number formatting 6.7 %, Muenchian
  grouping 6 %, compiling the DocBook stylesheets 5.7 %, xsl:number with
  position()/last() 3.5 %, xsl:iterate with a decimal map 2.9 %, the XPath
  1.0 predicates 2.6 %, group-by with JSON output 2.3 %, key lookups 1.5 %,
  typed functions and xsl:iterate with an array 1.3 %, 200 transforms in
  one process 0.7 % and 0.5 %, and the rest between 0 and 0.4 %;
  allocations fall by 86 % on the XPath 1.0 predicates, 61 % on xsl:number,
  32 % on Muenchian grouping, by a fifth on number formatting, the JSON
  round trip and compiling, by 12 to 14 % on the map and array iterations
  and group-by with JSON output, and by 9 % on key lookups. No workload
  executes more instructions than
  before beyond the counter's spread (0.25 % tonight between two runs of
  one binary; the allocation count of the map workloads moves by up to
  1.4 % between identical binaries, with the random seed of the map hash),
  none allocates more, and every output is byte-identical. Tried and
  dropped: lexing into a token array on the parser's stack — the compiler
  moves the array to the heap, since the parser's methods store token text
  through a pointer and escape analysis is not field-sensitive — which is
  why the pool; and scanning the result tree for illegal XML 1.0
  characters a word at a time instead of a byte at a time (0.8 % MORE
  instructions copying the document, 0.3 % on template dispatch: the
  values are short, and the word loop's setup and tail cost more than it
  saves).
- a sixteenth round, part B, on the validator, the readers and the
  serializer (part A, in parallel, took the evaluator), under the same
  harness and rule. The identity-constraint evaluation resolved the type of
  every field of every target through a map with an entry per element of
  the document that has element children, probing it for the leaves too,
  which it never records: the two elements resolved last are kept in front
  of it (a field's owner is asked for by every field of a target, a target's
  parent by every target of a selector), a leaf is not looked for, and the
  parent type's declared children are read by the validator's own small-list
  scan instead of hashing the name; the assertion tree no longer looks text
  nodes up in the annotation map, since only elements and attributes are
  ever annotated (XSD 1.1 validation of the 200,000-order document: 1.9 %
  fewer instructions). A small content model's declared names are listed in
  the order the particle declares them and scanned from where the last child
  was found, so the children of a sequence are each found by the first
  comparison, with a separate hint for the identity-constraint evaluation,
  which asks for the same field name over and over (XSD 1.0 validation
  0.1 %, XSD 1.1 0.2 %). The serializer called four functions for every
  attribute value and text node — the character map, the normalization
  form, the encoding's repertoire and the XML version — each returning its
  argument in the usual case of none of them; that is decided once per
  serializer, and such a value is only escaped; and the start tag's record
  is filled in place instead of returned and copied for every element
  (copying the whole document: 3.3 % fewer instructions; HTML output 1.6 %;
  template dispatch 1.5 %; streaming and the 200 small transforms 0.7 %).
  The common case of carrying a node's type information over in a copy —
  neither node has an extension — returns from an inlined test (copying the
  whole document 0.8 %). The streaming reader built a start-element token
  from the tokenizer's fields for every tag; it starts the element from the
  name and the attributes themselves and reads the parent's frame once
  (streaming 0.8 %). The assertion tree's two walks were closures sharing a
  dozen captured variables and copied the whole 152-byte node before
  overwriting its links; they are methods of one struct now, and a clone
  copies only what identifies a node (XSD 1.1 validation 1 %). The typed
  annotations the assertion tree reads were a map with an entry per
  simple-typed node, written for every such node of the document and
  emptied whenever no asserting element was open; they are a slice indexed
  by the node's document order from the outermost asserting element, and
  nothing is recorded while none is open, since nothing recorded then is
  ever read (XSD 1.1 validation 2.4 %). Over the whole round, against the
  version before it: XSD 1.1 validation executes 5.3 % fewer instructions,
  copying the whole document 4.2 % fewer, the HTML output 1.6 %, template
  dispatch 1.6 %, streaming 1.4 %, the 200 small transforms compiled once
  0.6 % and XSD 1.0 validation 0.3 % fewer; no workload executes more
  instructions than before beyond the counter's spread, none allocates
  more, and every output is byte-identical. Tried and dropped: recording in the
  parser whether a document carries schema location hints, to spare the
  validator's walk for them (XSD 1.0 validation 1.2 % fewer instructions,
  but every parse 0.2 to 0.7 % more: a test in the attribute loop of the
  parser costs every document); two library searches of the instance text
  for the hints instead (3.7 % more on XSD 1.0 validation under
  cachegrind: a search for a frequent first byte over 3.6 MB costs more
  instructions than the walk); and counting a span's line breaks with the
  library's count and last-index for spans over eight bytes (0.4 to 0.9 %
  more on every parse: the calls cost more than the byte loop over the 10
  to 20 bytes between two tags).

- a seventeenth round, part A, on the XPath evaluator, the functions and
  the XSLT runtime (part B, in parallel, took the readers, the validator
  and the compiler), under the same harness and rule. An @as-typed
  xsl:template whose body was anything but one xsl:sequence — a recursive
  template with an xsl:choose — ran its body into a temporary document,
  wrote its decimal result as a text node holding the value's string, read
  the tree back as a sequence and atomized and cast the text to the
  declared type, per call; such a body is now evaluated as the value it
  returns when its shape allows (one xsl:sequence, one xsl:if or xsl:choose
  whose chosen branch is such a body, one xsl:call-template of a typed
  template, whose result is returned instead of written), counted as if
  executed, and the values an xsl:call-template supplies are filed by the
  parameter's position in an array on the stack instead of a map keyed by
  name (deep recursion: 14 % fewer instructions, 68 % fewer allocations).
  subsequence over a node set copied the kept nodes on every call, and a
  recursion that walks a list one node per call copied the rest of the list
  every time; a part that keeps at least half of the set is a cut of its
  argument's array now, the capacity cut so an append copies (deep
  recursion 1.9 % and 11 %). Every built-in call went through the prefix
  handling and a catalogue lookup to reach a signature the call node had
  cached when it was planned; a call with no prefix runs the check and the
  implementation directly (string functions 4.7 % fewer instructions, typed
  functions 2.8 %, number formatting 1.8 %, key lookups 1.3 %, the XPath
  1.0 predicates 1.2 %, XSD 1.1 with assertions 1 %, regular expressions
  1 %, 200 transforms in one process 0.7 %). The JSON serializer wrote
  every character of every string through a WriteRune after a switch over
  the escapes, and json-to-xml decoded every string character by character
  to find one that is not an XML character; a run of characters needing no
  escape is written in one piece and the scan checks bytes below 0x80 as
  bytes, each decision a table lookup (the JSON round trip 5.2 % fewer
  instructions, group-by with JSON output 1.2 %). substring decoded its
  string into runes and encoded the kept ones back, string-length decoded
  the whole string to count it, translate decoded both map strings and grew
  a builder rune by rune; when every character is one byte, substring is a
  substring, string-length a count and translate a byte search into a
  builder grown once (the XPath 1.0 predicates 2.7 % fewer instructions,
  string functions 2.7 % and 5.7 % fewer allocations). A child or attribute
  step handed every candidate node to the node-test matcher, which decided
  the axis's principal kind, the shape of the name test and its namespace
  again for every node; for a plain name test the decisions are made once
  per step and the candidates compared in place (string functions 3.5 %,
  sorting 3.3 %, Muenchian grouping 3 %, xsl:iterate with a map 2.1 %, XSD
  1.1 1.9 %, group-by with JSON output 1.8 %, HTML output 1.7 %, regular
  expressions 1.7 %, 200 transforms in one process 1.6 %, the XPath 1.0
  predicates 1.5 %, key lookups and typed functions 1.3 %). The emitter's
  and the scan's byte decisions became one table lookup each (the JSON
  round trip 0.6 %). Every evaluation compared its override record with
  the zero value through the generated equality function, two string
  comparisons included, twice; a written-out test of three booleans and
  two strings replaces it (sorting 1.1 %, 200 transforms in one process
  0.8 and 0.7 %, Muenchian grouping 0.6 %, key lookups 0.5 %). Building a
  key's index visits every element of the tree and matched each against
  the key's pattern — for match="order" five calls to compare one name;
  a pattern that is one plain element name is now recognized as such and
  the walk compares the kind and the expanded name itself (key lookups
  7.3 % fewer instructions, Muenchian grouping 5.7 %, 200 transforms in
  one process 1.9 and 2 %). And the loop that tests a node set against a
  kind-and-name type tested, for every node, whether the type was plain
  and whether the node carries an item, reading the node's extension
  record; the plain case is its own loop and a carrier is recognized by
  its kind first (deep recursion 3.9 %). Over the whole round, against
  the version before it: deep recursion executes 20 % fewer instructions,
  string functions 11 %, key lookups 10.5 %, Muenchian grouping 9.8 %, the
  JSON round trip 7.3 %, the XPath 1.0 predicates 6.2 %, 200 transforms in
  one process 5.1 and 4.9 %, sorting 5 %, typed functions 4.1 %, HTML
  output and group-by with JSON output 3.5 %, number formatting 3.3 %, XSD
  1.1 with assertions 2.8 %, regular expressions 2.5 %, xsl:iterate with a
  map 2.4 %, with an array 1.5 %, streaming 1.2 %, xsl:number 0.7 %, and
  the rest between 0 and 0.2 %; allocations fall by 71 % on deep recursion
  and 5.7 % on string functions and are otherwise unchanged. No workload
  executes more instructions than before beyond the counter's spread
  (0.62 % tonight between two runs of one binary, with the other rounds'
  suites loading the machine), none allocates more, and every output is
  byte-identical. One repeat was needed: typed functions read 0.37 % more
  under the word-at-a-time ASCII scan in its first run and 0.04 % less in
  a second, against an A/A pair of 0.02 %.
  A continuation of part A, on the same tree: the context an evaluation
  runs in was rebuilt whole per evaluation — a 37-field literal built on the
  stack and copied into the scratch, with the module's root, its home
  document, schema and decimal formats looked up each time, about half of
  what an evaluation cost outside the expression itself; it is now built in
  three parts, the run's constants once per scratch, the fields that depend
  on the stylesheet element the expression is written on once per element
  (the next evaluation on the same element reuses them), and per evaluation
  only the focus and a clearing of what an evaluation may leave behind
  (sorting 4.2 % fewer instructions, HTML output 4 %, key lookups 3.4 %,
  200 transforms in one process 3.3 % twice, streaming 2.5 %, group-by with
  JSON output 1.8 %, typed functions 1.6 %, Muenchian grouping 1.4 %,
  xsl:iterate with a map 1.1 %). A descendant step with a plain name test
  (//order) handed every node of the subtree to the node-test matcher,
  which decided the axis's kind, the test's shape and its namespace again
  for each; the decision made once per step for the other axes is shared
  now and the walk compares kind and name in place, not descending into a
  node without children (the XPath 1.0 predicates 7.2 %, 200 transforms
  1.1 and 1 %, the JSON round trip 0.6 %). A sort's comparator decided how
  to compare a column on each of the n log n comparisons — a string switch
  on the data type, a string comparison of the order, and the key
  comparison's own re-reading of both — and decides it once per column now
  (sorting 3.2 %). A template rule applied to a node went through three
  functions, each with a deferred restoration and two of them called with
  ten words of arguments; the usual case (no parameters supplied, no
  context item, not in a merge or a streamed construct) runs in one
  function with one (recursive apply-templates 3.6 %), and matching the
  templates against a node set up a deferred function and a scratch pair's
  return even when every pattern was context-free, as node(), @* and a name
  are — the context-free walk is the plain loop now, and the typed-mode
  check a mode asks for is decided once per apply-templates, not by a
  string switch per node (recursive apply-templates 1.8 %); every
  instruction was first tested against the registry's interface, an itab
  lookup, before its concrete type was switched on, and the order is
  reversed (recursive apply-templates 0.7 %, HTML output 0.5 %, copy-of
  0.2 %). A stylesheet function call had four deferred functions over seven
  returns, more than the compiler open-codes, so each went through the
  runtime's defer chain; one undoes all of it (typed functions 1.5 %, 200
  transforms 1.1 and 1 %). concat sent every argument through three type
  switches and a carrier check before taking its string; a string, a bare
  node, an atomic value or a one-node set takes it in one (string functions
  2 %, sorting 1.4 %, key lookups 1 %, number formatting 0.7 %, Muenchian
  grouping 0.6 %). key() resolved the key's name on every call — cut at the
  colon, prefix looked up, QName resolved and spelled in Clark form — to
  arrive at the name it was given; a name with no colon, no braces and no
  whitespace at its ends is taken as it is (Muenchian grouping 0.8 %, key
  lookups 0.6 %). And a call's placeholder arguments were counted on every
  evaluation; they are counted when it is parsed (string functions 0.7 %,
  xsl:iterate with an array 0.5 %, typed functions and number formatting
  0.4 %). One candidate was measured and dropped: reading the result tree's
  illegal-character scan eight bytes a word cost 0.6 % more on copy-of and
  0.3 % on templates, since the strings scanned are a few bytes each.
  Over the continuation, against the version before it (the end of part
  A): sorting executes 8.8 % fewer instructions, the XPath 1.0 predicates
  7.5 %, 200 transforms in one process 6 % and 6.1 %, recursive
  apply-templates 5.8 %, key lookups 5.7 %, HTML output 4.9 %, string
  functions 3.2 %, typed functions 3.2 %, Muenchian grouping 3 %,
  streaming 2.4 %, group-by with JSON output 2.1 %, xsl:iterate with an
  array 1.9 %, with a map 1.6 %, number formatting 1.2 %, the JSON round
  trip 1 %, deep recursion 0.7 %, regular expressions 0.6 %, xsl:number
  0.6 %, and the rest between -0.1 and +0.1 %; allocations are unchanged
  (a few mallocs fewer on several), and every output is byte-identical.
  Three rows needed a repeat: group-by with JSON output read 0.8 % more
  with 1.6 % more allocations under the sort change and the JSON round trip
  1 % more allocations under the descendant walk, both one-off outliers of
  the counting — the repeats and an A/A pair of the base agreed to within
  the usual spread — and typed functions never moved beyond it.
  A third part of A, on the same tree, took the template matcher and the
  typed node-set checks further. A template rule whose pattern reads
  nothing of a node but its kind — the identity rule's @*|node(), text(),
  * — was matched by the step matcher like any other: five calls per node
  to compare one kind; such a pattern is classified once when it is parsed
  (kind-only, with the set of kinds it matches) and the template matcher
  answers from the node's kind (recursive apply-templates 9.8 % fewer
  instructions); a first version tested the mask inside Match itself and
  cost every other pattern a call frame per match, 2.1 % more on
  xsl:number's sibling walk, so the test moved to the matcher. The loop
  that checks a node set against element(order)* tested every node for a
  carrier before its kind and compared its name through a call; a node of
  the test's kind is now compared by name in the loop and only another
  kind takes the general branch (deep recursion 2.1 %), and subsequence's
  own carrier test reads a node's kind before its extension record
  (1.5 %). A plain name test in no namespace — every step of a stylesheet
  over a document without namespaces — compared the empty namespace of
  each candidate with the test's through memequal, a call; the candidate's
  namespace is tested by its length (the XPath 1.0 predicates 1.3 %,
  sorting 1.1 %, string functions 1 %, Muenchian grouping 0.8 %, 200
  transforms 0.6 and 0.8 %, number formatting and HTML output 0.6 %, key
  lookups 0.5 %). A built-in's arguments were walked twice, evaluated and
  then checked against the signature; each is checked in a loop of its
  own after the evaluation and the signature check runs only for a call
  whose argument did not pass (string functions 1.7 %, typed functions
  and number formatting 0.7 %; a first version tested inside the
  evaluation loop and cost the calls that gain nothing 0.2 to 0.4 %).
  Building a key index stored every entry a second time after the walk,
  to normalize it, a hash and a probe per key for a list the walk had left
  in document order; an entry normalize leaves as it is is not stored
  again (key lookups 1.1 %), and the walk itself decided a child's kind in
  a call per node, text nodes and leaf elements included (Muenchian
  grouping 0.5 %, key lookups 0.4 %). xsl:copy of an element built a map of
  the namespaces in scope to find it empty, and hid the local scopes
  around an attribute-set expansion of no sets (recursive apply-templates
  4.6 %); and a template's mode test compared two unnamed modes through
  memequal (1.3 %). One candidate was measured and dropped: comparing two
  short names as words in Go, in place of the runtime's memequal, cost
  10 % MORE on deep recursion — a Go leaf with a frame and the index
  arithmetic of a slice is not shorter than the assembly's tail for five
  bytes. Over this third part, against the end of the second: recursive
  apply-templates executes 14.9 % fewer instructions, string functions
  2.9 %, deep recursion 3.9 %, key lookups 2.1 %, the XPath 1.0 predicates
  1.3 %, Muenchian grouping 1.3 %, 200 transforms in one process 1.1 and
  1.3 %, sorting 1.1 %, typed functions 1 %, number formatting 1 %, XSD
  1.1 with assertions 0.9 %, regular expressions 0.8 %, xsl:iterate with a
  map and with an array 0.6 %, HTML output 0.5 %, and the rest within
  0.2 % either way (copy-of read 0.22 % more and compiling 0.2 % more in
  the first table; a repeat read 0.05 % and 0.00 %, against an A/A pair of
  one binary at 0.11 % and 0.07 %); allocations unchanged; every output
  byte-identical. Over the whole of part A, its three parts together,
  against the version before the round: deep recursion executes 23.5 %
  fewer instructions, recursive apply-templates 20 %, key lookups 17.7 %,
  string functions 16.2 %, sorting 14.4 %, the XPath 1.0 predicates
  14.3 %, Muenchian grouping 13.4 %, 200 transforms in one process 12 and
  11.8 %, HTML output 8.6 %, typed functions 8.5 %, the JSON round trip
  7.8 %, group-by with JSON output 6.1 %, number formatting 5.8 %,
  xsl:iterate with a map 4.5 %, with an array 4 %, streaming 3.9 %,
  regular expressions 3.9 %, XSD 1.1 with assertions 3.5 %, xsl:number
  1.4 %, and copy-of, XSD 1.0 validation and compiling within 0.2 %;
  allocations fall by 71 % on deep recursion and 5.7 % on string
  functions and are otherwise unchanged.

- a seventeenth round, part B, on the readers, the validator and the
  serializer (part A, in parallel, took the evaluator), under the same
  harness and rule. The parser found every token's line and column by
  scanning the source from the previous token for line feeds: a second
  pass over every byte of the document, 3 % of a parse. The tokenizer
  touches every byte anyway, so it counts them as it scans — a line feed
  is a byte class of its own, the fast loop clears an ordinary byte with
  one test and tells the rare classes apart behind it, 7 instructions per
  byte where there were 10 — and the parser reads the count before each
  token (copying the whole document: 3.7 % fewer instructions; XSD 1.0
  validation 3.5 %; compiling the DocBook stylesheets 2.6 %; the string
  functions 2.1 %; key lookups 1.8 %; template dispatch 1.6 %; XSD 1.1
  validation 1.2 %; the 200 small transforms 0.9 %). scanText carries the
  state for every case of character data — references, CR normalization,
  CDATA, the character check, the buffer — and its frame cost more than a
  short run itself; two inlined fast paths read the common run of ordinary
  bytes up to the '<' or the closing quote as the substring it is, leaving
  anything else to scanText with nothing consumed (copying the whole
  document: 4.4 % fewer instructions; streaming 4.2 %; XSD 1.0 validation
  4.0 %; the string functions 2.4 %; key lookups 2.2 %; template dispatch
  1.8 %; XSD 1.1 validation 1.3 %; the 200 small transforms 1 %; HTML
  output and compiling the stylesheets 0.9 %). Every element and attribute
  name was searched for its colon with a library call, the prefixed ones
  twice; readName finds it with the table look it already makes per byte,
  and nsname splits the name from the recorded offset (copying the whole
  document: 2.9 % fewer instructions; XSD 1.0 validation 2.7 %; streaming
  2.7 %; the string functions 1.6 %; compiling the stylesheets 1.5 %; key
  lookups 1.3 %; template dispatch 1.2 %; the 200 small transforms
  compiled once 1 %; XSD 1.1 validation 0.9 %). Every start tag, end tag
  and text node was a call to the output writer, two or three per element
  through the interface and bufio's bookkeeping; the serializer builds the
  tags in place at the end of one 2 KB buffer it owns, appends text to it
  and hands it to the writer when it is full and at the end of the walk
  (copying the whole document: 3.2 % fewer instructions; template dispatch
  1.3 %; HTML output 0.9 %; the 200 small transforms 0.3 %; streaming 0.2
  %; and 200 fewer allocations on the 200 small transforms, whose tag
  buffer no longer grows per run). The serializer called nameIn for
  suppress-indentation and cdata-section-elements for every element and
  text node although both lists are empty for nearly every output, and
  filled every field of the start tag's record, three of them pointer
  stores through the write barrier that mostly stored nothing; the lists
  are tested for their length first and only what is set is stored
  (copying the whole document: 1.3 %; template dispatch 0.45 %; HTML
  output 0.4 %). The html method hashed its void-element table for every
  empty element and lower-cased every attribute name with three
  comparisons per byte; the table is a switch like the other HTML tables
  and the lower-casing a table look (HTML output: 0.7 %). In the
  validator, the three per-value checks that mostly decide nothing — the
  XSD 1.0 year-zero rule, the assertion-type annotation and the ID/IDREF
  recording — return from inlined tests, with whether a type's values can
  carry an ID recorded with the type's other cache flags (XSD 1.0
  validation: 1.1 % fewer instructions); an attribute use is looked up
  from the one found last instead of a backwards scan of every use for
  every attribute (0.4 %); and a child's fixed values are looked up only
  in a model that has any, since a lookup in an empty map is still a call
  (0.7 %). A second part continued on the same tree.
  The parser's frame kept an open element's name as written as the two
  parts the tokenizer split it into, and matched an end tag with two string
  comparisons; the tokenizer keeps the written name as the one substring it
  has in hand, the frame holds that (two words instead of four) and the
  end-tag check is one comparison, in both readers (copying the whole
  document: 1 % fewer instructions; XSD 1.0 validation 0.65 %; template
  dispatch 0.4 %; XSD 1.1 validation 0.3 %; compiling the stylesheets
  0.2 %). The streaming reader called two counting functions per tag and
  per text run that returned at once for a document without declared
  entities, copied every 48-byte attribute into its loop variable twice,
  and interned the empty prefix of every unprefixed element; the test is
  made at the call site, the attributes are read in place and the empty
  prefix is not looked up (streaming: 1.9 % fewer instructions). XSD 1.0's
  rule on late schema location hints had the validator walk the whole tree
  for an xsi:schemaLocation attribute below the document element on every
  validation, and every element was scanned for xsi:type and xsi:nil; an
  attribute is in the xsi namespace only where a declaration binds that
  namespace, which the parser sees, so a parsed document that binds it
  nowhere is flagged (a bit in the padding after Kind, so a node stays 152
  bytes) and the validator takes the flag as both answers (XSD 1.0
  validation: 1.3 % and 0.5 % fewer instructions; XSD 1.1 validation
  0.25 %). nsname judged an all-ASCII name by loading its first byte
  again and comparing it four times; readName classes the first byte in the
  table look it makes per byte anyway and records the verdict (copying the
  whole document 0.9 %; XSD 1.0 validation 1.1 %; streaming 1 %; template
  dispatch 0.6 %; HTML output 0.4 %; the 200 small transforms compiled once
  0.3 %; compiling the stylesheets and XSD 1.1 validation 0.3 %). After an
  attribute's name the tokenizer skipped white space, read a byte and
  checked it for '=', skipped white space again and read the quote: two
  space loops and two reads for the two bytes that follow nearly every
  attribute name directly, which it now takes in one look, leaving anything
  else to the general path (copying the whole document 1.1 %; streaming
  1 %; XSD 1.0 validation 0.8 %; template dispatch and compiling the
  stylesheets 0.4 %; XSD 1.1 validation 0.3 %). The '>' or '/>' that
  completes a start tag went through a call that appended it as a string,
  a memmove for one or two bytes per element; it is appended as bytes
  (copying the whole document 1 %; HTML output and template dispatch
  0.4 %; the 200 small transforms 0.25 %). Under the xml method with no character map, normalization form,
  encoding limit, XML 1.1 or cdata-section-elements, a text node is escaped
  or, under disable-output-escaping, written as it is, and an attribute
  value is escaped, and nothing else; the serializer decides that once and
  takes that path without the half-dozen tests per text node and per
  attribute that are all decided for such an output (copying the whole document 1.5 %; template dispatch 0.55 %; the 200
  small transforms and streaming 0.3 %; Muenchian grouping 0.1 %).
  Over the whole round, both parts, against the version before it:
  copying the whole document executes 19 % fewer instructions, XSD 1.0
  validation 15.6 %, regular expressions 12.5 %, the XPath 1.0 predicates
  11.1 %, streaming 11.1 %, sorting 11.1 %, xsl:iterate with an array
  10.4 %, group-by with JSON output 9.8 %, Muenchian grouping 9.6 %,
  xsl:iterate with a decimal map 8.6 %, template dispatch 8.4 %, the
  string functions 7.4 %, key lookups 6.2 %, compiling the DocBook
  stylesheets 5.6 %, typed functions 5.3 %, HTML output 5.2 %, XSD 1.1
  validation 4.9 %, number formatting 4.2 %, the 200 small transforms
  3.9 %, deep recursion 3.2 %, xsl:number with position()/last() 0.9 %,
  and the JSON round trip, which parses no XML of note, is unchanged
  (0.15 % more, within that workload's own spread). The second part
  alone: copying the whole document 5.1 % fewer, XSD 1.0 validation
  4.5 %, streaming 4.3 %, regular expressions 2.7 %, group-by with JSON
  output 2.4 %, sorting 2.2 %, the XPath 1.0 predicates 2.2 %, template
  dispatch 2.1 %, xsl:iterate with an array 2.1 %, the string functions
  1.8 %, Muenchian grouping 1.8 %, xsl:iterate with a decimal map 1.5 %,
  key lookups, typed functions, HTML output, number formatting and the
  200 small transforms compiled once about 1 %, XSD 1.1 validation 1 %,
  compiling the stylesheets 0.9 %, the 200 small transforms 0.7 %, deep
  recursion 0.6 %. No workload executes more instructions than before
  beyond the counter's spread, none allocates more (the 200 small
  transforms allocate 200 times fewer), and every output is
  byte-identical. Tried and dropped:
  the first version of the line count set the character-check flag under a
  branch inside the fast loop and loaded and stored the counters per call,
  so the compiler spilled the flag to the stack and the loop kept its 10
  instructions per byte: the streaming reader, which never used the
  positions, executed 1.4 % more; the first version of the gathered output
  grew its buffer by appending, a dozen allocations on the way to 16 KB,
  fifteen allocations more on every workload; walking NodeAlloc's slab by
  an index instead of reslicing it (copying the whole document 0.2 % more,
  the shape the fifteenth round had already dropped for the parser's
  slab); a table per escaper for the serializer's needs-escaping scan
  instead of one table of class bits and a mask (no measurable change: the
  AND was free next to the loads); and passing the streaming reader's end
  tag by pointer and dropping the start element's token copy (0.1 %,
  within the counter's spread); reading the parser's attributes in place
  through a pointer instead of the loop's copy (copying the whole document
  0.3 % more: the copy was registers, not stores, and every field was
  reloaded after the calls); keeping the parser's slabs, children stack,
  frames and pending text run in plain locals instead of under its closures
  (copying the whole document 4.5 % more, XSD 1.0 validation 4.1 %: some
  twenty live words across the token loop spill at every merge point,
  worse than the address-taken stack variables the closures make); a flag
  for the xsi namespace kept in a local live across that loop (0.4 % more
  on every parse, in spills: it lives on the document node); carving
  NodeAlloc's slab through a local (the same instructions, the bounds check
  and the capacity arithmetic stayed); and writing a tag's pieces into the
  output buffer by index after one capacity check instead of five appends
  (copying the whole document 2.4 % more, HTML output 1.9 %: a one-byte
  append is an inline store, and the helper added a call, a bounds check
  per store and a memmove per piece).

- an eighteenth round, part A, on the XPath evaluator, the JSON functions
  and the XSLT runtime (part B, in parallel, took the readers, the validator
  and the compiler), under the same harness and rule. The identity
  template's select, @*|node(), normalized its two operands and their union
  — three scans comparing adjacent nodes' document order — for a result
  whose order is fixed by construction (a node's attributes precede its
  children, each list in document order without duplicates), so the
  attribute|child union is built and left as it is (template dispatch 3.6 %
  fewer instructions). Every xsl:apply-templates built the default
  declaration of an undeclared mode to read the typed attribute it has none
  of, splitting and joining the empty value for a string switch; a mode
  with no declaration asks for no check (template dispatch 2.8 %). A
  template rule pushed a frame for xsl:next-match and xsl:apply-imports,
  the only readers of it, whether or not the stylesheet contains either;
  whether it compiled one is recorded under its principal root when the
  instruction is compiled, and a run of a stylesheet without one pushes no
  frame; and the rule's, the instruction's and the expression evaluator's
  restorations run on return instead of through deferred functions, since
  a panic ends the run at the facades' recover and the engine is never read
  again (template dispatch 2.9 %, string functions 1.4 %, typed functions
  1.2 %, 200 transforms in one process 1 % twice, deep recursion 0.6 %,
  sorting, the XPath 1.0 predicates and group-by with JSON output 0.5 %,
  HTML output and the JSON round trip 0.35 %). unparsed-text checked the
  characters of the retrieved text by decoding every one as a rune; a byte
  below 0x80 is answered from a table (the JSON round trip 0.7 %). The
  in-place JSON scanner handed every string through three calls and two
  scans — unquoting, decoding under the options, replacing non-XML
  characters — to find most of them unchanged; the scan to the closing
  quote now also learns whether a string is plain (no escape, every byte
  below 0x80), and such a string is handed out as written when the options
  neither escape nor call a fallback (the JSON round trip 3.4 %), and
  json-to-xml puts such a key without the replacement scan (0.5 %).
  parse-json kept a set of the keys seen beside every object's map, a Go
  map per object and a probe per key, to find duplicates the map itself
  holds (0.8 %). The JSON text was validated by encoding/json's state
  function per byte before the scanner took it; a scanner of the engine's
  own applies the same rules in one byte loop and accepts exactly the texts
  json.Valid accepts, checked over 110,739 texts — a corpus, every prefix of
  each text, random byte changes, random JSON-byte texts and the grammar's
  edge cases, the nesting depth at its limit among them (3.2 %). The
  predicate, simple-map and postfix-step loops rebuilt their scratch
  context from the parent for every item, a literal of some twenty stores
  and the zeroing of the rest; the literal is built for the first item and
  the next ones take only the focus and a clearing of what an evaluation
  may leave (the XPath 1.0 predicates 1.2 %, regular expressions 0.7 %,
  group-by with JSON output 0.6 %, the JSON round trip 0.4 %, Muenchian
  grouping 0.4 %, number formatting 0.3 %). xsl:number matched
  count="order|item" against every candidate through the pattern matcher,
  five calls per sibling to compare one name, for every preceding sibling
  under level="single" and the siblings of every ancestor under
  level="multiple"; a count whose alternatives are each one plain element
  name is compared by kind and expanded name in place (xsl:number with
  position()/last(): 58.4 % fewer instructions). Every string and number
  token of a valid JSON text was boxed into a json.Token on its way from
  the scanner to the decoders, an allocation per token; the decoders read
  the token as its kind and text (the JSON round trip 7.4 % fewer
  instructions, 16.5 % fewer allocations), and the key atoms of the last
  eight distinct object keys are reused across the records of an array
  (1.05 % and 5.2 % fewer allocations). The select of every
  xsl:apply-templates was tested for the two-plain-step union shape on every
  evaluation; the decision is kept on the parsed expression (template
  dispatch 1.8 %). And the plain name test of a child or attribute step —
  its kind, the namespace to compare, the default element namespace — was
  decided on every evaluation of the step; a step keeps the decision made
  for an unprefixed test under one default element namespace, published
  through an atomic state since a compiled expression is shared by
  concurrent runs (key lookups 1 %, sorting, string functions and
  xsl:iterate with a map 0.95 %, HTML output 0.9 %, Muenchian grouping
  0.75 %, group-by with JSON output and 200 transforms in one process
  0.7 %, typed functions, streaming, xsl:iterate with an array and number
  formatting 0.5 %, the XPath 1.0 predicates 0.5 %, regular expressions
  0.3 %). Both caches make a parsed node larger: compiling DocBook's stylesheet
  allocates 3.7 % MORE bytes (216 to 224 MB over the run, the same number
  of allocations; 0.8 % from the union's shape, 2.9 % from the step's
  test) while executing 0.5 % fewer instructions — kept, as the
  one-allocation map node of the sixteenth round was, for what the
  runtime saves on every workload.
  Over the whole of part A, against the version before the round:
  xsl:number with position()/last() executes 58.5 % fewer instructions,
  the JSON round trip 16.9 % (and allocates 20.9 % less often), template
  dispatch 10.7 %, the XPath 1.0 predicates 2.5 %, string functions 2.5 %,
  Muenchian grouping 1.9 %, key lookups 1.9 %, number formatting 1.7 %,
  sorting 1.7 %, typed functions 1.6 %, XSD 1.1 validation with assertions
  1.5 %, 200 transforms in one process 1.3 % and 0.9 %, xsl:iterate with a
  map 1.3 %, regular expressions 1.2 %, HTML output 1.2 %, group-by with
  JSON output 1.1 %, xsl:iterate with an array 0.85 %, deep recursion
  0.65 %, streaming 0.6 %, and copying the whole document, XSD 1.0
  validation and compiling the DocBook stylesheets within 0.05 % (the
  counter's spread tonight, with the other round's suites and tables
  running beside: an A/A pair of one binary read 0.32 % apart on the
  smallest workload and 0.08 % on the 200 transforms compiled once). No
  workload executes more instructions than before, none allocates more,
  and every output is byte-identical. Three single candidates read a
  workload they do not touch 0.24 to 0.38 % slower in their own table and
  the same workload 0.5 to 0.9 % faster in the round's; no candidate was
  dropped.

- an eighteenth round, part B, on the readers, the serializer and the
  validator (part A, in parallel, took the evaluator), under the same
  harness and rule. The serializer's start tag was one general routine
  for every element: a frame holding a string builder for namespace
  declarations, a list of the bindings to undo and a dozen locals, and
  twenty-odd tests that are all decided for the common element of an xml
  output — no namespace nodes of its own, a name and attributes that
  resolve without a declaration, no suppress-indentation list. Such an
  element is now written by a plain routine with a small frame that
  declines to the general one for anything else (a replayed walk checks
  the two write the same tag for every element it accepts), and the
  per-child record the indentation logic reads is stored only when
  indenting (copying the whole document: 3.6 % fewer instructions;
  template dispatch 1.8 %; the 200 small transforms 0.8 %, compiled once
  0.7 %; streaming 0.6 %). Every element and attribute name went through
  two calls, the name splitter and the scan it called, which reported its
  verdicts through three fields the splitter read back; the splitter has
  the scan written out with the verdicts as locals (copying the whole
  document 2 % fewer instructions; streaming 2.1 %; XSD 1.0 validation
  1.9 %; the string functions 1.3 %; key lookups 1.3 %; template dispatch
  1 %; the 200 small transforms 0.65 %, compiled once 0.6 %; XSD 1.1
  validation 0.65 %; compiling the DocBook stylesheets 0.6 %; HTML output
  0.4 %). Both readers made a pass over every tag's attributes looking for
  namespace declarations, copying each attribute into the loop's variable;
  the tokenizer notes whether a tag has one as it reads the names, and the
  pass runs only then, or where a DTD may have supplied one (copying the
  whole document 0.7 %; streaming 0.9 %; the string functions 0.4 %; XSD
  1.0 validation, the 200 small transforms 0.35 %; template dispatch,
  compiling the stylesheets 0.2 %). The serializer called the namespace
  unwinder for every element closed, nearly always with nothing to undo,
  tested the empty element's HTML cases under the xml method and asked
  every node for its carried item through an interface (copying the whole
  document 0.5 %; template dispatch 0.2 %; HTML output and Muenchian
  grouping 0.15 %). The streaming reader tested the two DTD tables for
  every element; the answer is decided when the DOCTYPE is read
  (streaming 0.3 %). In the validator, every integer of an instance was
  parsed by strconv after its lexical scan had already seen every digit;
  the scan keeps the value of a short one (at most 18 digits, always
  within int64) for the range check, and the longer ones are parsed as
  before. Every text node was handed to strings.TrimSpace to learn whether
  it is more than white space; an ASCII first byte that is not one of the
  six it trims answers at once, written out at the three callers because
  the inliner takes neither shape of the helper (XSD 1.0 validation 1.45 %
  fewer instructions; XSD 1.1 validation 0.4 %). Each child element was
  validated through a wrapper whose only work is stamping an error's
  location; the loop calls the body and stamps itself (XSD 1.0 validation
  0.45 %; XSD 1.1 validation 0.2 %). Over the whole part, against the version before it: copying the
  whole document executes 6.8 % fewer instructions, XSD 1.0 validation
  4.1 %, streaming 3.5 %, template dispatch 3.4 %, regular expressions
  2.4 %, the XPath 1.0 predicates 2.3 %, Muenchian grouping 2.25 %,
  sorting 2.2 %, group-by with JSON output 2.2 %, xsl:iterate with an
  array 2.1 %, the string functions 1.7 %, xsl:iterate with a decimal map
  1.6 %, key lookups 1.4 %, typed functions 1.3 %, XSD 1.1 validation
  1.3 %, the 200 small transforms 1.3 % (compiled once 1.1 %), deep
  recursion 1.2 %, HTML output 0.8 %, compiling the DocBook stylesheets
  0.8 %, number formatting 0.7 %, xsl:number with position()/last() 0.1 %,
  and the JSON round trip, which parses no XML of note, is unchanged
  (0.15 % more, within that workload's own spread). No workload executes
  more instructions than before beyond the counter's spread, none
  allocates more (the 200 small transforms compiled once counted one
  allocation more of 253,843, the compile's maps), and every output is
  byte-identical. Tried and
  dropped: using the streaming reader's name and attributes as they came
  instead of gathering them in an xml.StartElement first (streaming 0.3 %
  MORE: the copy was registers and the parameters were not); comparing
  the validator's expanded names with the local name first and two empty
  namespace names by their lengths, to spare the memequal call the ==
  operator makes for two empty strings, and writing the white-space test
  out at its callers (XSD 1.0 validation 0.1 % fewer, XSD 1.1 validation
  0.04 % more, both within the counter's spread: no gain). The
  stylesheet now records whether any module holds an xsl:next-match or
  xsl:apply-imports (Stylesheet.NoNextMatch), for the evaluator to skip
  keeping the current rule's remaining candidates when none does; the
  flag alone changes nothing.

- a nineteenth round, part A, on the XSLT runtime, the comparisons, the JSON
  functions and the value model (part B, in parallel, took the readers, the
  validator and the compiler), under the same harness and rule. A copy of an
  element rebuilt its attributes through the setter that scans the
  attributes copied so far for one of the same name; a source element's
  names are distinct (either reader rejects a duplicate, every builder
  replaces by name), so the copy appends (copying the whole document 1.5 %
  fewer instructions). A template typed element(order)* that walks a list by
  calling itself with subsequence($nodes, 2) tested every node of the
  shrinking list against the type on every call — 500 at the first level,
  499 at the next — for a value whose items are all items of a variable
  bound to that very type; the check is skipped when the with-param's select
  is a subset shape (the reference, under predicates, or under
  subsequence/head/tail/reverse/remove) over a variable that lexically
  resolves to a local variable with a select or a template's or function's
  parameter of the same plain node type under the same default element
  namespace, and the receiving parameter admits any number (deep recursion
  38.3 % fewer instructions). The predicate shape @key = 'items' atomized
  every node into an xs:untypedAtomic, cast each to xs:string, boxed the
  literal into an atom and a slice and compared the atoms pairwise; a
  general = or != between plain nodes and one string compares the strings
  under the default collation, exactly the general path's answer, checked
  against it over node kinds, strings and collations (the JSON round trip
  10.3 % fewer instructions, 19 % fewer allocations). parse-json put each
  member into a map grown from nothing — the insertion-order list allocated
  four times for five members, the root node's slots twice, the list's log
  once more; an object's members are read first, onto a stack on the
  tokenizer, and the map made with room for them, its log allocated with it
  (1.95 %, 6.8 % fewer allocations; map{…} is sized the same way).
  json-to-xml gave every scalar member a one-pointer child list and a
  one-pointer attribute list, two allocations of eight bytes; every node but
  the root is one entry of its parent's list, so all the lists are carved
  from one array of node count minus one pointers (4.3 %, 15.5 % fewer
  allocations). xml-to-json and the JSON serializer kept a Go map of the
  keys seen beside every object, a hash and a probe per member; an object of
  up to eight members is checked by scanning its entries, the set built only
  past that or at the first escaped key (4 %; the maps had never left the
  stack). Atomic.Lexical ran a switch over the thirteen integer types, the
  decimal and double tests and a switch over the ten string types before
  reaching a string, the value most often asked; a 256-entry table built
  from the same predicates gives the class in one lookup, and
  unparsed-text's check that a resource holds only XML characters reads
  eight bytes a word (the JSON round trip 2.55 %, regular expressions 0.25
  %, key lookups and XSD 1.1 validation 0.15 %). A date/time's parts went
  through strconv eight times for a date with a zone — Atoi for five parts,
  ParseFloat for the seconds' range test, the exact decimal split, the
  zone's two parts; the digit strings are read in one loop and the seconds
  tested from the whole seconds and the digits (XSD 1.1 validation with its
  date assertions 1.4 %, typed functions 0.7 %). The result tree's SERE0006
  scan called itself for every child node; a leaf's value is scanned in the
  parent's loop (copying the whole document 0.6 %, template dispatch and
  streaming 0.17 %). A prefixed call's prefix was resolved twice per call
  through the host, which walks the stylesheet element's ancestors for it,
  once to recognize the schema namespace under another prefix and once to
  canonicalize the standard function namespaces; it is resolved once
  (xsl:iterate with a map 0.85 %, typed functions 0.7 %, key lookups 0.35 %,
  sorting 0.3 %, HTML output 0.25 %), and the expression evaluator's depth
  and scratch are restored on return instead of through a deferred function,
  as the instruction's and the rule's were in the eighteenth round. A literal
  result element set each of its attributes through the setter that scans
  the attributes set so far for one of the same name and grows the list by
  doubling — for an element of eight attributes, 28 comparisons and four
  allocations of the list; a well-formed stylesheet element's attribute
  names are distinct and only a namespaced one is renamed by an
  xsl:namespace-alias (which can make it a no-namespace attribute of a
  literal's name — the suite's namespace-alias-1909 caught the first form
  of this change doing exactly that), so when every attribute written on
  the element is in no namespace and no attribute set has put one on the
  result, the nodes are appended into a list made to their number (HTML
  output 5.4 % fewer instructions and 14.4 % fewer allocations, the 200
  small transforms 2.2 % and 8.2 %, compiled once 2.2 % and 8.4 %,
  streaming 1.7 % and 6.7 %). A continuation of part A the same evening
  took the typed bindings and the static context. A typed parameter or
  result was bound by looking its declared type's text up in the shared
  cache of parsed types — a hash of the text and a hash-trie walk — once or
  twice per binding, and the matching context came from a second map; the
  run now remembers the parse and the context per declaring element, and
  the general path decides whenever a schema is in scope, the text does not
  parse or an element carries two texts (typed functions 2.6 % fewer
  instructions, xsl:iterate with a map 1.55 % and with an array 1.6 %, deep
  recursion 1.9 %, the 200 small transforms 1.8 % and 2 % compiled once,
  number formatting 0.4 %; four allocations more per run, one per typed
  declaration, where the old map allocated a context per node-typed one).
  A call of an XSLT-defined function (key(), current(), …) looked its name
  up in the signature catalogue twice, for the arity and for the
  conversion; once now (within the counter's spread at a tenth of the
  records, 4,000 key lookups). format-date removed a marker's whitespace
  with strings.Map and a closure per character, shortened a month name to
  its width through a rune slice and back (two allocations), and rebuilt
  every name in title case in a Builder though the tables hold the names in
  title case already; a marker of plain bytes is used as written, the name
  is cut at the character's end, and a name already in title case is handed
  back (typed functions 3.4 % fewer instructions and 5.2 % fewer
  allocations). A prefixed call's prefix (map:put, xs:decimal, array:append)
  was resolved by walking the stylesheet element's ancestors on every call;
  the evaluation scratch remembers the last two prefixes resolved on the
  element (xsl:iterate with a map 0.75 %, with an array 0.9 %, typed
  functions and group-by with JSON output 0.5 %, the 200 small transforms
  0.45 %). The static part of an expression's context — decimal formats,
  the home document, the default namespace, collation and base — was
  rebuilt for every evaluation written on another stylesheet element than
  the last, which a recursion whose call, test and with-params alternate
  elements does on every evaluation; when no module uses
  xpath-default-namespace or default-collation, 1.0 compatibility is not in
  force, there is one package and no schema was imported, the part is the
  same for every element of a module but for the base, which is already
  read off the element on demand, so a scratch whose module is the same
  keeps it (deep recursion 1.5 % fewer instructions, the 200 small transforms 0.7 % and 0.65 % compiled once, group-by with JSON output 0.45 %, Muenchian grouping and number formatting 0.35 %, regular expressions 0.2 %; a nested evaluation has a scratch of its own, so a function call gains nothing here). Tried and dropped: testing four nodes an
  iteration in subsequence's scan for a carrier node (deep recursion 0.96 %
  MORE: the compiler's plain loop is the cheaper). Over the
  whole of part A (both parts), against the version before the round: deep
  recursion executes 40.7 % fewer instructions, the JSON round trip 22 %
  (and allocates 37.9 % less often), typed functions 7.5 % (5.2 % fewer
  allocations), the 200 small transforms 5.4 % (compiled once 5.65 %; 8.2 %
  and 8.4 % fewer allocations), HTML output 5.5 % (14.4 % fewer
  allocations), xsl:iterate with a map 3.4 % and with an array 2.5 %,
  copying the whole document 2 %, group-by with JSON output and streaming
  1.9 % (streaming 6.7 % fewer allocations), XSD 1.0 and 1.1 validation
  1.6 %, number formatting 1.1 %, regular expressions 0.7 %, key lookups
  0.27 %, sorting 0.24 %, template dispatch 0.17 %, and the string
  functions, the XPath 1.0 predicates and compiling the DocBook stylesheets
  within 0.04 %; Muenchian grouping read 0.08 % more (its key index is a
  Go map, whose seed moves the count by 0.2 % between two runs of one
  binary) and xsl:number with position()/last() 0.1 % more, the counter's
  spread. No workload allocates more
  — deep recursion counts nine allocations more of 168,851 (the memo of the
  skipped check, and one parsed type per typed declaration), typed
  functions, number formatting and regular expressions three or four more
  of their hundreds of thousands — and every output is byte-identical. The map workloads'
  counts follow the hash seed of the process: the JSON round trip, group-by
  with JSON output, xsl:iterate with a map and the 200 small transforms
  (which compile twenty times in this mode) read up to 1 % apart between two
  runs of one binary, so their rows were judged by repeated runs. Tried and
  dropped: moving Lexical's string case to the front of its chain of tests,
  before the table (a numeric atom then paid two more compares: number
  formatting 0.12 % more); nothing else was dropped.
- a nineteenth round, part B, on the readers, the serializer and the
  validator (part A, in parallel, took the evaluator), under the same
  harness and rule. An empty element, <x/>, is one start tag, but the
  tokenizer yields its end tag as a token of its own and the parser
  pushed a frame for the element, went round its loop once more for that
  token, compared the names and popped the frame; the element is complete
  at its start tag, so the parser clears the tokenizer's flag and goes on
  (copying the whole document: 1.6 % fewer instructions; XSD 1.0
  validation 1.3 %; the string functions 1 %; key lookups and template
  dispatch 0.8 %; compiling the DocBook stylesheets 0.6 %; XSD 1.1
  validation and the 200 small transforms 0.5 %), and the streaming
  reader does the same, not pushing the element on its open chain and
  reading its exit event ahead (streaming 1.07 %). Every xs:date and
  xs:dateTime of an instance went through the general date/time parser —
  the grammar matched, every field through strconv, a time.Time built and
  thrown away; the plain shapes (a four-digit year, whole seconds, "Z" or
  no timezone) are decided from the bytes, with the general parser's
  verdict, and everything else still goes to it (XSD 1.0 validation:
  5.8 % fewer instructions; XSD 1.1 validation 1.75 %). The serializer
  cleared a start-tag record for every element and filled two fields of
  it through a pointer for the plain element, then tested the fields it
  never sets; the plain start tag returns its two values and the plain
  element keeps no record (copying the whole document 1.45 %; template
  dispatch 0.6 %; the 200 small transforms compiled once 0.3 %; streaming
  0.2 %). Every child of an element went through node's frame to reach
  element or the text case, and a plain element's '>' and '/>' through a
  call each; the plain path appends them in place, writes a text child in
  place and hands a child element to element directly (copying the whole
  document 0.83 %; template dispatch 0.4 %; the 200 small transforms
  compiled once 0.34 %; HTML output 0.26 %), and escapes attribute values
  and text with the scan in place, calling the replacer only for a value
  that needs it (copying the whole document 0.45 %; template dispatch
  0.23 %; the 200 small transforms compiled once 0.19 %). A multi-line
  attribute value — the rule in a stylesheet — made the parser normalize
  the rest of the source, copy it and scan the tag again, three passes
  over the file; the tokenizer now writes a literal tab, LF or CR inside a
  quoted attribute value as a space itself, byte for byte as the pre-pass
  had it, and keeps the values it builds in a chunked arena (compiling
  the DocBook stylesheets: 1.1 % fewer instructions, 95 fewer
  allocations and 1.8 % fewer bytes; the 200 small transforms compiled
  once 0.4 %; copying the whole document 0.1 %).
  The parser indexed the top of its open stack four times per start tag,
  a bounds check each; it takes the parent's frame once (XSD 1.0
  validation 0.3 %; the 200 small transforms 0.25 %, compiled once
  0.7 %). Over the whole part, against the version before it: XSD 1.0
  validation executes 7.5 % fewer instructions, copying the whole
  document 4.9 %, template dispatch 2.7 %, XSD 1.1 validation 2.3 %, the
  XPath 1.0 predicates 2.1 %, sorting 1.9 %, regular expressions 1.9 %,
  compiling the DocBook stylesheets 1.8 % (with 100 fewer allocations),
  group-by with JSON output 1.6 %, Muenchian grouping 1.4 %, xsl:iterate
  with a decimal map 1.3 %, streaming 1.3 %, xsl:iterate with an array
  1.3 %, the string functions 1.2 %, key lookups 1.1 %, typed functions
  1 %, deep recursion 0.7 %, the 200 small transforms compiled once
  0.6 %, number formatting 0.5 %, HTML output 0.5 %, the 200 small
  transforms 0.4 %, xsl:number with position()/last() 0.3 %, and the JSON
  round trip, which parses no XML of note, is unchanged (0.4 % more in
  the final table and 0.05 % more in a repeat, with equal allocations;
  an A/A pair of one binary read 0.23 % apart the same night). No
  workload executes more instructions
  than before beyond the counter's spread, none allocates more (the
  map-building workloads count a few allocations more or fewer from run
  to run), and every output is byte-identical.
  Tried and dropped: the escaper's scan unrolled by four, gathering four
  bytes' classes per test (copying the whole document 0.19 % MORE, key
  lookups 0.5 %: the values are short, as round 17 found for the result
  tree's scan); choosing the attribute value scans' class tables once per
  tag instead of per attribute (copying the whole document 0.24 % more,
  streaming 0.38 %: two pointers live across the attribute loop spill).
  A second part on the same area, with the same harness and rule, began
  where the first stopped. The tokenizer appended every attribute as a
  composite literal, building the 48-byte record and copying it into its
  slot, and the parser ranged over the attributes by value, copying each
  record again; the record's fields are stored in place when the reused
  slice has room, and both readers read them by pointer (Muenchian
  grouping 0.7 % fewer instructions; copying the whole document, the
  XPath 1.0 predicates, sorting and regular expressions 0.5 %; XSD 1.0
  validation, key lookups, streaming and group-by with JSON output
  0.35 %). Both readers know which end tag must come next — the open
  element's name as written, kept in their frames for the end-tag check
  — and now tell the tokenizer; for `</` followed by exactly those bytes
  and `>` it takes the tag by that one comparison instead of reading the
  name, skipping space and reading the `>`, and the reader's own compare
  of the same string answers by pointer (the XPath 1.0 predicates and
  copying the whole document 3.6 % fewer instructions; streaming, XSD
  1.0 validation, regular expressions and sorting 3.3 %; xsl:iterate
  with an array 2.8 %; Muenchian grouping and group-by with JSON output
  2.7 %; xsl:iterate with a decimal map 2.4 %; key lookups and the
  string functions 2.1 %; template dispatch 2 %; deep recursion 1.5 %;
  typed functions 1.35 %; compiling the DocBook stylesheets 1.3 %;
  number formatting 1.1 %; the 200 small transforms, XSD 1.1 validation
  0.9 %; HTML output 0.8 %; the 200 small transforms compiled once
  0.6 %; xsl:number with position()/last() 0.5 %). The streaming
  reader's Advance was a wrapper around the token loop that cannot be
  inlined, so every event paid a frame for it; the primed check is now
  the first statement of the one function (streaming 0.6 %). The
  validator looked every child's declaration up by name after the
  content-model matcher had just matched that very name against the same
  declarations; the counting matcher records, per child, the declaration
  it matched the child by, in a region of a per-call stack, and the
  children's loop reads the record when every particle of the model is
  the declaration of its name (XSD 1.0 validation 1.35 % fewer
  instructions, XSD 1.1 validation 0.45 %; one allocation more per
  validation call, the stack's). A simple-typed element's children were
  walked for character content before its text was read, to decide
  whether a default or fixed value applies — the walk is made only for a
  declaration with a value constraint — and an element with no
  attributes whose type has no attribute uses no longer builds the use
  index (XSD 1.0 validation 0.9 %, XSD 1.1 0.2 %). Four per-element
  tests were calls because each was just over the inliner's budget — the
  ID-value test (the table's presence moved into its slow path), the
  attribute-use scan (reshaped, the same comparisons in the same order),
  the effective attributes of an underived type (the type assertion
  moved out) and the first test of type-alternative selection (made at
  the call site) — and are inlined (XSD 1.0 validation 2.25 %, XSD 1.1
  0.75 %). The serializer's plain path appended a leaf's tag tail, text
  and end tag with a load, a store and a flush-size test each; a leaf
  holding one text node is completed in one local slice with one store
  and one test when nothing is indented (copying the whole document
  0.95 %; template dispatch 0.5 %; the 200 small transforms compiled
  once 0.4 %; Muenchian grouping 0.25 %; compiling the DocBook
  stylesheets, key lookups and group-by with JSON output 0.2 %). Over
  this part, against the version before it: XSD 1.0 validation executes
  7.9 % fewer instructions, copying the whole document 4.7 %, streaming
  4 %, the XPath 1.0 predicates 3.9 %, regular expressions 3.7 %,
  sorting 3.65 %, xsl:iterate with an array 3.5 %, group-by with JSON
  output 3 %, Muenchian grouping 2.8 %, template dispatch 2.75 %,
  xsl:iterate with a decimal map 2.5 %, the string functions 2.45 %, XSD
  1.1 validation 2.4 %, key lookups and deep recursion 1.7 %, typed
  functions 1.5 %, compiling the DocBook stylesheets 1.4 %, number
  formatting 1.1 %, the 200 small transforms 1 % (compiled once, 1 %
  too), HTML output 0.75 %, xsl:number with position()/last() 0.6 %, and
  the JSON round trip, which parses no XML of note, is unchanged (0.12 %
  less in one table, 0.04 % more in a repeat, equal allocations). No
  workload executes more instructions than before beyond the counter's
  spread (xsl:iterate with a decimal map read 0.4 % more in two tables
  of the serializer change, which never runs for its text output, 0.15 %
  and 0.03 % less in two more, and the two binaries' instruction
  profiles of it agree to 0.003 %: the map workloads' counts vary by up
  to half a percent from run to run), none allocates more but XSD
  validation's one allocation per call, and every output is
  byte-identical. Tried and dropped: locals for the streaming reader's
  element name and attributes across the interning and allocation calls
  (streaming 0.5 % MORE: as in rounds 17 to 19, values live across calls
  spill); a start-tag name predictor on the parser's side (a net of at
  most ten instructions per tag against a comparison that fails on every
  sibling of another name, not measured).
- a twentieth round, part A, on the XPath evaluator and the XSLT runtime
  (part B, in parallel, took the readers, the serializer, the validator and
  the compiler), under the same harness and rule. A built-in's arguments
  are tested against their parameters after every evaluation (the function
  conversion rules, checked once per call since the eighteenth round); a
  literal argument's value is the same on every call, so it is tested once,
  when the call's plan is decided, and a bit per literal argument records
  that it passed (the string functions 0.9 % fewer instructions, key
  lookups 0.3 %, the function catalog 0.15 %). A first form also recorded
  the verdict for a fused node-set argument, decided during the
  evaluation: a word written inside the argument loop and an extra return
  value cost sort 0.25 % more, and it was dropped. Template dispatch walked
  the mode's rules for every node matched, testing each pattern; a mode
  whose rules all match by a node's kind alone (match="*", "text()",
  "node()", "@*", no predicate, no parent step: most stylesheets' default
  mode) is answered from a list per kind, built by the same walk once per
  run over a bare node of each kind (template dispatch 4.9 % fewer
  instructions and, once the lookup was written out in the dispatcher
  itself instead of a call, another 1 %; eight allocations more per run;
  a mode with a rule of any other shape or a context-dependent pattern
  takes the walk as before, and a first form that tested the memo in
  front of that walk cost such a stylesheet 0.15 % and was reworked). A
  key index over one element name was built by a walk that matched every
  element against the key's pattern; the walk compares the name in place
  and the visit takes what it hands over as matched (key lookups 1.8 %,
  grouping 1.2 %, with the two defers of the next point). key() probed two
  maps for its index (the names being built, then the index by name and
  root) and walked the key declarations for the name's composite flag and
  collation on every call; the last two answers of each are kept and a
  call repeating one takes it (key lookups 1.8 %, grouping 1.8 %; one slot
  per memo missed every call of a stylesheet looking two keys up in turn,
  hence two). A deferred closure ran on every for-each iteration, template
  invocation, stylesheet function call and counted path evaluation to
  restore a count, a scope or the tunnel parameters — ten to twenty-five
  instructions each; every one restores in line after the call it wraps,
  the bodies with several returns moved to functions of their own, since
  a panic ends the run at the facade's recover and nothing is read after
  it (the function catalog 1.2 % fewer instructions, deep recursion 0.4
  %, HTML output 0.2 %, key lookups, the string functions and template
  dispatch 0.15 %). Over the whole round, against
  the base: template dispatch executes 6.0 % fewer instructions, key
  lookups and grouping 3.4 %, the 200 small transforms 1.5 % (compiled
  1.7 %), the function catalog 1.5 %, the string functions 1.1 %, the
  numbers workload 0.6 %, deep recursion 0.5 %, XSD 1.1 validation and
  regular expressions 0.4 %; every other workload is within the counter's
  spread (the xpath workload 1.0003; the JSON round trip 1.0039 and
  xsl:iterate with an array 1.0072 in the final table, against A/A pairs
  of 1.0018 and 1.0007 and repeats of 0.9802 to 1.0068 and 0.9956 to
  1.0072: their map hashing is seeded per run, and their allocation
  counts move with the seed on both sides). Eight allocations more per
  run for template dispatch (the kind memo) and one per run that calls
  key() for the key state (key lookups and grouping one, the 200 small
  transforms twenty), none anywhere else, and every output is
  byte-identical.
- a twentieth round, part B, on the serializer, the readers and the
  validator (part A, in parallel, took the XPath evaluator and the XSLT
  runtime), under the same harness and rule. The result tree's SERE0006
  scan — a walk of every text, comment, processing-instruction and
  attribute value for a C0 control XML 1.0 cannot carry, run before every
  serialization by the xml method — read the same bytes the serializer's
  escaper reads a moment later: 18.3 M instructions on the copy of the
  20,000-record document and on template dispatch, 3.9 M on streaming,
  where the incremental writer ran it node by node. The escaper's
  byte-class table now carries that class, the xml method's plain paths
  test it together with their escaper's class in the one lookup they
  already make (a value holding such a byte takes the slow branch, which
  records it and writes it as before), everything else the method writes
  is scanned where it is written, and the serializer reports whether it
  saw one — a superset of the walk's answer, so the walk runs only then,
  for the character to name. The report comes with the serialized string
  and with the writer path, and the incremental writer asks its check
  only for a node the serializer flagged (copying the whole document
  5.2 % fewer instructions, template dispatch 2.5 %,
  streaming 1.1 %, 200 transforms of the small document 0.5 % and
  0.2 % compiled once). A differential test builds 4,000 random trees
  with such bytes in every kind of value, under eight option sets, and
  checks that the walk's find implies the report on every path and that
  the output is unchanged. The one visible change: a result the xml method
  rejects with SERE0006 is written to the caller's writer before the error
  on the complete-tree path, where nothing was written before — a mid-run
  failure whose bytes are the caller's to discard, as TransformTo
  documents (the incremental sink and the CLI already behaved so). No
  workload executes more instructions than before beyond the counter's
  spread (html 1.0004 and 0.9992 in two jobs, the map workloads within their 0.5 % jitter, the rest within 0.1 %), none allocates more, and every output is byte-identical.
  Tried and dropped: an if around the readers' pass over a start tag's
  attributes for namespace declarations, whose loop header had read 20
  instructions a tag — the count was the token loop's spill code, not the
  gate (the parser 0.09 % less, the streaming reader 0.13 % MORE); three
  loads hoisted out of the validator's per-child loop — the version, the
  record check's switch, whether the model has fixed values (XSD 1.0
  validation 0.12 % MORE: values live across the loop's calls spill, as
  in the parser since round 17).
- a twenty-first round, part A, on the XSLT runtime and the XPath
  evaluator (part B, in parallel, took the readers, the serializer and
  the validator), under the same harness and rule. Three mechanisms.
  The identity test of an error an instruction propagated (`sameErr`,
  kept for the error's stylesheet position) looked up both dynamic types
  with reflect, asked whether the type is comparable and compared under a
  deferred recover — for every xsl:next-iteration, through every
  enclosing instruction of the xsl:iterate body; the control signals are
  now tested by type assertion and a pointer type compared directly
  (iterate-array 1.0 % fewer instructions, iterate-map 0.4 %). A
  stylesheet function's argument slice was allocated per call; the
  arguments of a prefixed call written with none of the conventional
  prefixes now live on the evaluation's argument stack when the prefix
  resolves to a namespace outside the standard ones (decided once per
  call site, resolved per call: the XSLT engine reads them during the
  call only), which is 5.5 % fewer allocations on the typed-functions
  workload (725,367 → 685,367; 0.3 % fewer instructions) and 4.4 % fewer
  on 200 transforms of the small document (238,418 → 227,896). The free
  scope frames are a list linked through the frames themselves instead of
  one spare slot, which kept a frame only across the unwinding of one
  call, so a recursion 500 deep allocated a frame per level on every
  descent; a template called with parameters recycles its frame like a
  function call. The recursion workload allocates 11.6 % less (168,860 →
  149,321; its instruction count, which varies 1 % between jobs of the
  same build, read 0.5–1.0 % less), the typed functions a further 2.9 %
  less (685,367 → 665,368; 0.6 % fewer instructions). No workload
  executes more instructions than before beyond the counter's spread, none
  allocates more, and every output is byte-identical. Tried and dropped:
  deciding the argument-stack question per call — a switch on the
  written prefix cost iterate-map's map: calls 0.8 %, a namespace lookup
  0.6 %, so the decision moved into the call plan; recycling the frame of
  every template rule and parameterless call — the generation read before
  the call and the test after it cost template dispatch 0.4 % for frames
  that mostly never exist.

- a twenty-first round, part B, on the validator (part A, in parallel,
  took the XPath evaluator and the XSLT runtime), under the same harness
  and rule. A simple type whose whole chain is an atomic string-family
  primitive — xs:string, xs:normalizedString, xs:token, anySimpleType —
  with no constraining facet and no assertion at any step can reject
  nothing: every string is in the primitive's lexical space and no facet
  looks at it. Such a type was still normalized for whiteSpace and walked
  up its chain for every value (the identity check against the absent and
  error types, the variety switch, the primitive lookup, the lexical
  switch, the facet and assertion tests, once per step), 40-odd
  instructions a value for the two string-typed elements and the
  string-typed attribute of every record. The compiled schema now records
  the fact once per type (`allValid`, with the other cached flags, the
  base's flag read first), and validation of such a value is one load and
  one return. The whiteSpace="collapse" scan over every other value
  decides a byte above the space with one comparison and looks only at
  the C0 range for the four whitespace bytes — the byte-class table it
  read had two classes to compare, and its other classes belong to the
  base64 scanner. XSD 1.0 validation of the 20,000-record document
  executes 2.3 % fewer instructions, XSD 1.1 validation 0.7 %, with the
  same allocations and the same verdicts; nothing else is on these paths
  (the other twenty-one workloads within the counter's spread, every
  output byte-identical). Two differential tests: one compiles schemas
  with facet-free, constrained, patterned, enumerated, list, union,
  asserted and NMTOKEN-, language-, anyURI- and decimal-based types in
  both XSD versions, checks which carry the flag and runs every flagged
  type's general path over odd values (empty, whitespace, control bytes,
  colons, long) expecting no rejection; the other compares the collapse
  scan with a plain implementation of the rule over every byte alone,
  doubled and between letters, and over leading, trailing and inner runs.

- a twenty-second round, part A, on the XPath lexer and parser (part B,
  in parallel, took the other areas), under the same harness and rule,
  aimed at the compile workload (the DocBook XHTML stylesheets compiled
  ten times), where the lexer and parser executed 33 M of 215 M
  instructions. The lexer's token dispatch was a switch of boolean cases,
  which the compiler emits as a chain of comparisons, so a name — the most
  common token — was recognised after some twenty-five tests; it is a
  switch on the byte now, the two-byte looks (a comment's `(:`, a braced
  `Q{` name) nested under their byte, and the name-start test is made on
  the byte itself when it is ASCII. The name scan decoded a rune per byte
  to ask the XML NameChar tables; an ASCII byte now reads a table of the
  tables' own answers, and only a non-ASCII byte is decoded (2.3 % fewer
  instructions on compile, 0.6 % on the 200 small transforms, which
  compile every time). In the parser, the four non-chaining levels
  between the set operators and the arrow — cast, castable, treat,
  instance of, each defined as the level below with one optional
  operator — are one function that makes the four tests in grammar order
  on the one operand, three call frames fewer per operand, and the
  keyword compares are skipped when the token is neither a name nor an
  operator; `parseExprSingle` restores its depth counter on each return
  instead of through a deferred closure and tests the for/let/some/
  every/if keywords after one look at the token's kind; the comparison
  level reads its operator token once and switches on the kind (1.0 %
  and 0.9 %). A match pattern without a `|` anywhere is its one trimmed
  alternative without the bracket-depth walk, and a pattern remembers,
  in its struct's padding, whether it calls any unprefixed function at
  all, since the compiler asks four times per pattern (current-group and
  its three relatives) and most patterns call none (0.5 %). Together the
  compile workload executes 4.4 % fewer instructions with the same
  allocations (the malloc counts differ by one to three, the hash seed's
  spread); the twenty-two other workloads parse nothing at run time and
  read within the counter's spread — templates 0.18 % above the base in
  the one full table, the largest, with the same allocations — every
  output byte-identical. The
  rounds' leads on frame recycling for parameterless template rules, a
  fused context-item argument and a per-type memo of the plain kind test
  were not attempted in this round's time. Five differential tests: the
  ASCII name table against the NameChar test for every byte; the
  dispatch's tokens and errors over every token start; the merged levels'
  shapes against the stacked grammar, the out-of-order operators staying
  syntax errors; the union split against the walk for patterns with and
  without bars at every depth; and the function memo against the walk
  for every pattern and name asked in both orders.
- a twenty-second round, part B, on the compiler's own passes (part A, in
  parallel, took the XPath lexer and parser), under the same harness and
  rule. The XSLT compiler asks `el.Name.Space == NS` of nearly every
  stylesheet element several times — the use-when pruning, the static
  reference checks, the body splitter, the instruction dispatch — and the
  string the parser gave the element was a substring of the source, so
  each test compared the namespace's 36 bytes (3.3 % of the compile
  workload's instructions went to that comparison routine). Both readers
  now bind a declaration of the XSLT namespace to the package constant
  itself (the same string data the compiler's constant names), and the
  runtime's string equality decides such a test by its pointer comparison;
  the value is the same, only the backing bytes differ. The features a
  stylesheet was compiled with (schema awareness, backwards compatibility,
  streaming) are filed in a registry under a weak pointer to the module
  root, and asking for them made such a pointer — a runtime call that
  takes a lock — on every call, twice per template at compile time; the
  entry found last now answers the next call for the same root by
  comparing its weak pointer's target with the root, without a strong
  reference to any tree. Compiling the DocBook XHTML stylesheets executes
  4.0 % fewer instructions (3.2 % and 0.8 %), the 200-transform workload
  0.3 % fewer, with the same allocations and byte-identical outputs;
  nothing else is on these paths (the other workloads within the
  counter's spread). Two tests pin the contracts: one checks that the
  compiler's constant and the readers' are one string and that both
  readers hand it out for every element, attribute and namespace node in
  that namespace; the other asks the feature cache for alternating
  modules, through child elements and after a re-registration, against
  the registry's own answer.
- a twenty-third round went looking for something else: not instructions on
  the paths the workloads take, but constructs no workload covers whose
  cost grows faster than their input. A probe runs some 230 small
  stylesheets, one per function, axis or instruction, on a document and on
  one four times as large, and lists every one that takes more than its
  share of the time or the memory. The axes came first.
  `following-sibling::*[1]` listed all following siblings before taking the
  first; so did `preceding-sibling::x[last()]`, `(//x)[1]` and
  `child::x[position() <= $n]` with their lists, and `exists(…)`, a path in
  a predicate or `not(…)` built the whole set to learn whether it was empty.
  A step whose test cannot fail is now walked only as far as the reader
  needs: to the position a predicate names (a literal, `last()`, a
  variable, `position()` compared with either), to the first node that
  satisfies `[@type = 'a']` for an existence test or `[@type = 'a'][1]`.
  `following::` and `preceding::` are walked from the context node instead
  of listing the document and filtering it, and a step applied to many
  context nodes leaves out the ones whose result another one's contains
  (the following siblings of a list are those of its first member).
  Template patterns with a predicate evaluated it with the node's position
  among its siblings, listed again for every node matched: a predicate that
  never asks for `position()` or `last()` no longer gets one, one that does
  has it counted on from the sibling matched before, and
  `match="$nodes"`, `match="key(…)"` and `match="a except b"` look a node
  up in a set they remember instead of building or reading it for each.
  `xsl:number level="any"` goes on from the node numbered last instead of
  from the start of the document, and the sibling counts of
  `level="multiple"` are no longer pushed out of their small cache by the
  many parents one level down. `fn:id`, `fn:element-with-id` and
  `fn:idref` walk a document once and index it the second time. Text
  written in many pieces (a CSV or any other `method="text"` output, a
  long value built by a loop) grew by copying all of it for each piece;
  long text now grows in a buffer. The result on the 23 existing workloads:
  `xsl:number` with positions executes 70 % fewer instructions, key lookups
  1.7 % fewer, the others stay within the counter's spread with the same
  allocations. A twenty-fourth workload, `siblings`, holds the shapes above
  over 2,000 records: 39.9 billion instructions before, 0.12 billion after.
  Every shortcut has a switch that turns it off, and tests compare both
  ways: 12 axes with 41 predicates from every node of random parsed,
  unnumbered and parentless trees, 33 patterns in document order, backwards
  and shuffled, the ID index against the walk, 14 forms of `xsl:number` in
  four orders, and the text buffer against plain concatenation with copies
  taken on the way;
- a twenty-fourth round continued with values that are asked for again and
  again. *Lookups without a key*: `//item[@id = $ref]`, `$items[@sku =
  current()/@sku]` or `preceding-sibling::x[@k = current()/@k]` evaluated in a
  loop files its candidates by the compared value the second time and picks
  from that index, as `xsl:key` does (4,000 lookups among 4,000 items: more
  than 8 s → 0.03 s); the index answers only where a hash lookup *is* the
  comparison, everything else is compared as before. *A comparison with a long
  sequence* (`@id = $ids`, also `!=`, `<`, `>`) keeps an index of the sequence
  for the run (6–8 s → 0.02 s), and *a path that depends on its start alone*
  (`//item/@ref`, `$config//rule`) is walked once. *What the siblings before a
  node have in common with those before the next one*: `sum(preceding-sibling::x/@amount)`,
  `count(preceding-sibling::x)` and `not(@k = preceding-sibling::x/@k)` read a
  part of one list with its running sums and first places. *Values built up in
  a loop* — `($seq, $x)`, `$s || $x`, `$nodes | $n`, `array:join`,
  `insert-before`, `tail`, `remove` — share the front they have in common
  instead of copying it. In XSLT, `xsl:merge` checked every key against every
  other (9 s → 0.03 s for 2 × 4,000 items), `xsl:for-each-group` with a
  composite, date or collated key and `distinct-values` scanned all groups,
  `key()` with a third argument filtered the whole entry list, a key with a
  collation set the collation up per value, and `xsl:evaluate` parsed the same
  text each time. On the workloads of the table nothing changed (0.994–1.005,
  `recursion` 0.91);
- a twenty-fifth round took what that probe still listed. A recursion or loop
  that goes through a long non-ASCII string by `substring` finds its
  characters through an index of every 64th; `x[$i]` for one `$i` after the
  other picks from a list of the parent's children; `fn:path` counts a
  parent's children once; `innermost`, `outermost` and the `ancestor` axis
  from many nodes are one pass; `xsl:number` over nodes in reverse or sorted
  order numbers the whole list at once; a long value handed on to a parameter
  with an `as` type is not tested again item by item; `map:remove` shares the
  rest of the map as `map:put` does (4,000 removals 5.2 s → 0.02 s); and
  `contains`, `substring-before` and their kin under a Unicode collation stop
  at the first character that cannot belong to a match (6.7 s → 0.01 s for 20
  kB of text);
- a twenty-sixth round looked at large stylesheets and at documents with many
  namespaces. *A mode with many template rules* finds the rules for a node
  under its name, and among rules that all ask for a value of one attribute
  (`*[@type = 'x']`, `*[contains(@class, ' topic/p ')]`, the DITA style) under
  that value, instead of trying each: 1,000 names 3.6 s → 0.03 s, 1,000
  attribute values 5.6 s → 0.13 s, and the new workload `rules` 1.97 s →
  0.50 s with a third of the memory. *A copied element* had a node of its own
  for every namespace in scope; it now shares them with its parent while the
  two are the same. An identity transformation of a document with 20
  namespaces takes 0.09 s instead of 0.45 s and 54 MB instead of 263 MB, one
  with 8 namespaces 0.12 s instead of 0.28 s. Its comparison test found two old
  errors, both corrected: an element whose default namespace was also given by
  an attribute could be written with two `xmlns` attributes, and `name()` of a
  node whose prefix is bound anew chose among the other prefixes at random;
- a twenty-seventh round did the same for schemas. An enumeration (a code
  list) is looked up instead of compared value by value (4,000 numbers: 6.5 s
  → 0.007 s); a long `xs:choice` finds its branch by name and is checked for
  unique particle attribution once rather than once per branch (7.1 s → 0.03
  s); a member of a substitution group is recognised from its own affiliation
  (2.2 s → 0.03 s); and an `xs:assert` over a large element uses the indexes
  of the rounds before, which now know typed values: `every $i in i satisfies
  count(i[@k = $i/@k]) = 1` over 4,000 items 12.7 s → 0.03 s, and the same for
  schema-aware stylesheets;
- a twenty-eighth round looked at predicates. *A predicate in a loop* is
  prepared once: what does not depend on the node is evaluated a single time,
  and for each node only the attribute, child or map entry is read. *An
  ordering or a prefix test* (`$rows[@price > $x]`, `$rows[number(@from) le $d
  and number(@to) ge $d]`, `//item[starts-with(@code, $p)]`) reads the values
  from columns written down once, instead of from the nodes: ranking 4,000
  rows by counting the smaller ones more than 8 s → 0.24 s, a tax table looked
  up by range the same. *A path that goes up first* (`../item[@id = $ref]`,
  `count(../i)`) is looked up or remembered from the parent, so a tree written
  by parent references takes 0.014 s instead of more than 8 s; *the maps of a
  JSON array* are looked up like nodes (`$json?*[?id = $ref]`: 4,000 joined
  with 4,000, more than 8 s → 0.03 s); and a range of positions (`[position()
  = (11 to 20)]`) goes straight to its part. Its tests found an old error,
  corrected: two `xs:decimal` values that differ only after the seventeenth
  digit compared as equal, and `xs:dayTimeDuration('PT0.3S') div
  xs:dayTimeDuration('PT0.1S')` was not exactly 3.

- a twenty-ninth round looked at what a loop computes again for every item.
  *A function of a whole sequence* (`@price div sum(//item/@price)`,
  `@n = max(../item/@n)`, `count(distinct-values(//item/@group))`,
  `index-of($all, @id)`) is computed once and remembered with the sequence it
  was made from, and so is a `for`, `some`, `every` or `!` over one that reads
  nothing else: 4,000 items took 0.8 to 9.3 s and take 0.02 to 0.05 s.
  *Conditional sums* in the manner of a spreadsheet's SUMIF
  (`sum(//item[@group = $g]/@price)`) are kept per group (1.3 s → 0.03 s).
  *Integer ranges* (`(1 to $n)[$i]`), parenthesized paths (`(a/b)[$i]`) and
  `map:keys($map)` are made once, `map:merge` with `combine` gathers its values
  before storing them, and a variable, parameter, function or template body
  that holds variables and one `xsl:sequence`, or adds an element to a long
  sequence, no longer goes through a temporary tree (5.2 s and 2.8 GB →
  0.07 s and 12 MB). That tree had also turned the atomic values of such a
  body under `as="item()*"` into text nodes; they keep their types now.

- a thirtieth round looked at joins and lookups written in other ways.
  *Joins with `some`* (`some $c in //customer satisfies $c/@id = $o/@ref`)
  are answered in the form of a comparison or a filter, by its index.
  *Lookups behind other predicates* (`//item[price][@id = $ref]`), *by the node
  itself* (`[. is $x]`, `[generate-id() = generate-id($x)]`,
  `[count(. | $x) = 1]`), *by a date, time or duration* and *by a token*
  (`[contains-token(@class, $c)]`) use an index too. *The text of a large
  element* asked for again and again (`contains(string(/), @word)`) is built
  once, *`$json?*?price`* is gathered once, *`map:merge`* of a large map and a
  small one shares the large one, and a relative path in a `for` over numbers
  (`for $i in 1 to 4000 return item[$i]`) is evaluated once: 4,000 items took
  0.4 to more than 8 s and take 0.02 to 0.3 s.

- a thirty-first round took rule sets for electronic invoices (Schematron
  compiled to XSLT, which were linear already) and flat lists of heads and
  their items, as an IDoc is one. *Everything up to the next head*
  (`following-sibling::*[. << $next]`, `//*[. >> $a and . << $b]`,
  `following-sibling::p[generate-id(preceding-sibling::h[1]) =
  generate-id(current())]`, `[ancestor::chapter is $c]`), *`intersect` and
  `except`* of sets in document order, a *path that turns round*
  (`following-sibling::x[1]/preceding-sibling::y`) and *pages*
  (`$rows[(position() - 1) idiv 10 = $page]`) are parts of a list found by
  halving: 4,000 items took 0.05 to 3.1 s and take 0.004 to 0.03 s.

- a thirty-second round looked for memory a long-running service keeps: a
  discarded stylesheet with an `xsl:accumulator`, or with a streamed
  `xsl:source-document`, was held for the life of the process, and is
  collected now. Two hundred compilations and runs of every workload leave
  the live heap where it was.

- a thirty-third round took what is computed over everything before (or
  after) each item: *high-water marks and running totals of an expression*
  (`max((0, preceding-sibling::x/@n))`, `sum(preceding-sibling::x/(@qty *
  @price))`), the *values seen so far*, *joined text*, `every $x in
  preceding-sibling::x satisfies $x/@k != @k`, `sort` with a key function,
  the *nearest* sibling with the same or another value, and *filters over
  the group of each item* (`key('g', @g)[@n > current()/@n]`). 8,000 items
  took 0.3 to more than 8 s and take 0.03 to 0.13 s. A test that writes
  random expressions and evaluates them with and without everything a run
  remembers now stands beside the aimed ones; it found an error of the rounds
  before (a lookup within a predicate of another one) that had not been
  released.

- a thirty-fourth round counted what a single small operation allocates,
  since what is thrown away has to be collected. *A function handed to
  `fold-left`, `for-each`, `filter`, `for-each-pair` or `sort`* no longer needs
  a frame and an argument list per call (a fold over 10 items: 64 → 25
  allocations), *comparisons with a literal or with `.`* (23 → 2 for a
  predicate over 10 nodes), `!`, `||` and short ranges take room on the stack,
  and an evaluation step takes a frame of 56 bytes instead of 1,632.

- a thirty-fifth round was about XSD validation. *Content models* are matched
  by one automaton in one pass, whatever they are made of: an element with
  more than 600 children under XSD 1.1 open content, an `xs:all` or a
  wildcard beside elements of its namespace had got no verdict at all, and
  100 children under open content took 1.4 s (now 0.05 ms). *Values* are
  compared as they are written where that is enough: a type with bounds
  allocates nothing per value and takes half the time, a union a third,
  *keys and references* a decimal or a date without a value being made
  (8 allocations per item → 0), and *assertions* 8 → 1. Two errors came to
  light and are corrected: a duration was compared with the bounds of its
  type by average months (`P30D` passed as "at most `P1M`", which the
  specification leaves undecided and so excludes), and the values of a key
  below an element whose type an `xs:alternative` selects were compared in the
  declared type.

- a thirty-sixth round was about garbage. *The command line program* puts its
  first garbage collection off until the heap has the size of the parsed
  document, which it estimates from the markup: the collections on the way
  there go through a tree that is entirely in use and free nothing. A large
  document takes 10 to 25 % less time and 20 to 50 % less processor time, in
  the same memory. *Small documents* are parsed into memory of their own size:
  a stylesheet compiled once and run on a document of a few elements
  takes 8 KB instead of 50 KB, and a sixth of the time. *fn:format-number*,
  *fn:round* and *fn:round-half-to-even* of a double do without big rational
  numbers: 38 allocations → 5, in a third of the time.

- a thirty-seventh round made *the node of a document* smaller, 152 bytes
  → 112: it points to its name, which all nodes of that name share, instead of
  holding prefix, local name and namespace itself. The parser knows the names it
  has read and usually takes the next one with a single comparison, since the
  same names follow each other from record to record. An identity
  transformation of 37 MB needs 830 MB instead of 1.1 GB at its peak and takes
  15 to 20 % less time, validation of the same document 460 MB instead of 595.
  *Dates, times and durations* are read and written without regular expressions
  and format strings (adding a duration to a date: 14 allocations → 10).

- a thirty-eighth round compared 100,000 generated expressions with a second
  processor and settled every difference by the text of the W3C
  specifications. It made results right rather than fast: *sorting of groups*
  compares by type (totals came out as text, 98.21 before 1562.78), the items
  made by `xsl:try`, `xsl:evaluate`, `xsl:perform-sort`, `xsl:where-populated`
  and `xsl:on-empty` keep their type and nodes their identity, `math:pow`
  and `math:log10` are exact where the result is, and several casts report
  the error the specification names. *A quotient without an end* (`1 div 3`)
  is worked out in 64-bit arithmetic, which takes a fifth of the allocations
  out of a workload of decimal divisions.
- a thirty-ninth round looked for *garbage*: `xsl:merge` makes 21 objects per
  item instead of 54, `xsl:try` 10 instead of 27, a group of `xsl:for-each-group`
  14 to 28 instead of 19 to 39. It also corrected the text of constructed
  elements: adjacent text nodes are one node and empty ones are gone wherever an
  element or a document is built, as XSLT 3.0 §5.7.1 asks.
- a fortieth round went on with it: functions given to `for-each`, `filter` and
  `fold-left` cost 14, 21 and 10 objects instead of 27, 30 and 25,
  `sum((a, b))` 5 instead of 12, `analyze-string` 12 instead of 39. A value of
  an XSD union, list or `xs:alternative` is validated without an object of its
  own, and an error in a content model costs 42 instead of 101. The nodes made
  by `analyze-string`, `xsl:map-entry`, an accumulator rule and `transform`
  now have identities of their own: `generate-id` gave all nodes of one tree the
  same id.
- a forty-first round made a *map of a few entries* one object with everything
  it holds. The rest of it was about results: random schemas and documents were
  validated by two processors in both versions of XSD, and each difference was
  settled by the text of the specification. The *content model of a
  restriction* is now decided in XSD 1.1 by what the two models match, as the
  specification defines it, and the error names children that the base type
  does not allow.
- a forty-second round did the same with schemas of several documents:
  `xs:include` into another namespace, `xs:redefine` and `xs:override`. It is
  about results alone.
- a forty-third round went through *serialization* parameter by parameter: the
  output encoding is a real one, the `html` method follows the rules of HTML 5
  and writes foreign elements as XML, and secondary results report the same
  errors as the principal one. Escaping goes straight into the output buffer in
  one pass, which takes 3 % of the instructions and 4 % of the allocations out of
  the `html` workload.
- a forty-fourth round went through *regular expressions*. A pattern facet of a
  schema that is used often becomes a table with one step per character: a
  match takes 8 to 60 ns instead of 70 to 500. Patterns with back-references
  no longer depend on the depth of the program's stack, repetitions have no upper
  limit, in schemas either, and case-insensitive matching, nested class
  subtraction and the anchors under the `m` flag follow the specification.
- a forty-fifth round was about *errors*: every one carries the code the
  specification gives it, more of them are found when the stylesheet is
  compiled, and a result document can take back a serialization parameter of
  `xsl:output`. No workload became slower.
- a forty-sixth round made *undeclared names* an error of the compilation, and
  paid for it there: a path of one step and a pattern of one alternative are one
  object with what they hold, short numbers are read without big integers, and
  what the tables say of an XSLT element is looked up once. DocBook compiles with
  1 % fewer instructions and 15 % fewer allocations than before the check, a
  stylesheet of 2,000 small templates with 10 % fewer instructions. JSON output
  of integers and decimals makes no object of its own.

- a forty-seventh round compared *identity constraints* (`xs:key`, `xs:keyref`,
  `xs:unique`) of random schemas with a second validator. It is about results
  alone; the validation workloads take the same time.
- a forty-eighth round took the *typed values* that XSD 1.1 assertions read
  apart. An attribute of type `xs:string` reaches a function without an object
  of its own, a bounded integer is checked without a `big.Int`, and
  `year-from-date` no longer writes the date out to read it again. Validating
  the 200,000 orders with assertions executes 10 % fewer instructions and
  allocates 130,000 objects instead of 393,000.
- a forty-ninth round compared arithmetic on dates, times and durations,
  strings, URIs, numbers and `fn:serialize` with another processor. It is about
  results alone.
- a fiftieth round read the conformance cases that were accepted as failures
  again, against the texts of the W3C, and corrected what turned out to be ours.
  It is about results alone.
- a fifty-first round gave every error in a schema the name of the rule it
  breaks and its place, with the document where a schema has several. It is
  about error messages alone.
- a fifty-second round replaced the six scanners that looked for declarations in
  a DTD by one reader that checks all of its grammar, and the way entities are
  put in. It is about results; documents without a DTD cost what they did.
- a fifty-third round compared random stylesheets with another processor: names of
  constructed elements and attributes have their namespace nodes, prefixes are
  kept where they can be, what `inherit-namespaces="no"` and
  `copy-namespaces="no"` keep out is what the specification says, and patterns
  with a self or descendant step and several predicates match what they should. It
  is about results alone.
- a fifty-fourth round did the same with the instructions: a local variable no
  longer hides one of the same name behind the end of the instruction it is
  declared in, `lang` of `xsl:sort` sorts as the language does, sort and merge keys
  without a value come first, and `xsl:on-empty` is evaluated only where it is
  used. It is about results; the names are settled when the stylesheet is
  compiled.
- a fifty-fifth round compared streamed runs with runs over the whole document,
  on 400,000 random stylesheets: a pattern of `group-starting-with` that counts
  (`rec[1]`), an accumulator that reads another one or whose rules look at the
  content of a node, and white space that `xsl:strip-space` removes gave other
  results when streamed. A streamable mode that has a name, and calls of
  stylesheet functions that are streamable, now run in bounded memory too.
- a fifty-sixth round added library packages to the public interface
  (`Request.Packages`, `--package`) and gave the components declared in an
  `xsl:override` the visibility they state.
- a fifty-seventh round compared 600 random package graphs with another
  processor and gave every `xsl:use-package` a copy of the package of its own: a
  package reached on two ways, overridden on one of them, and modes of one name
  in two packages were mixed up. Global variables, keys and accumulators no
  longer see anything of the code that asks for them first: a local variable of
  the caller could take the place of a global one.
- a fifty-eighth round read `xsl:evaluate` and `fn:transform` against the text of
  their specifications and compared 1,500 calls with another processor. The
  static errors of an expression are reported although the part in question is
  never evaluated, the variables and functions of the stylesheet that are not
  public stay hidden, `fn:transform` checks its options and takes packages, and an
  atomic context item is refused by every function that asks for a node.
- a fifty-ninth round asked what a service leaves behind that validates or
  transforms many small documents with something compiled once. The nodes of a
  document that nobody keeps now serve the next one, and so do the maps and stacks
  of a validation: 200 validations of a 50 KB document take 78 ms instead of
  247 ms and leave 1 MB of garbage instead of 118 MB; 200 transformations of it
  take 15 % less time and leave 138 MB instead of 245 MB. And `EvalXPath` got the
  indexes the stylesheets have had for long: `//a[@id = //a/@ref]` on 2,000
  elements took 1.6 seconds and now takes 4 ms.
- a sixtieth round went on with the garbage of a transformation. A literal result
  element is one allocation with its attributes, the serializer's buffers serve
  the next text, only the winning template rule is looked for where no
  `xsl:next-match` asks for the others, and a prefixed name is put together once.
  A validator of business rules leaves 35 % fewer objects and executes 7 % fewer
  instructions, an HTML page 42 % and 7 %.
- a sixty-first and a sixty-second round measured every kind of expression with
  1,000, 4,000 and 16,000 items and corrected what the W3C text asks of static
  declarations. A running total, `sum($x[position() <= $i])`, a count of
  `preceding::*` and `//a[$n]` in a loop took time that grew with the square of
  the number: 3, 17 and 10 seconds for 16,000 nodes, now 4 to 5 ms each.
- a sixty-third round took the next forms from the same list. What a loop looks
  up by order (`$rates[@from le $day][last()]`, `count(//a[@k lt $x])`, `max($i[. le
  $q])`) is found by halving where the values rise, or are sorted once: 8 ms in
  place of 3 s and more for 16,000 lookups among 16,000 items. The same holds for comparisons
  joined by `or`, for `$n | $x` with a long `$n`, for `position() = ($a, $b)`, for a
  list with a declared type that grows by one item per step, and for the test
  that no two results have one name. A filter stops at the item that `[1]`, `[n]`
  or `[last()]` behind it asks for.
- a sixty-fourth round makes calls in tail position in place: a function or a named
  template that calls itself as the last thing it does, and `xsl:apply-templates
  select="following-sibling::*[1]"` as the last instruction of a rule, no longer
  need a deeper stack with every step. They used to stop at 10,000 levels; now the
  step budget is the only limit, and such a loop takes 6 % fewer instructions.
  A schema with deeply nested groups or long chains of extensions compiles in time
  that grows with its size: 500 nested groups in 0.04 s in place of 6 s, a chain of
  250 extensions in 1.4 s in place of 37 s.
- a sixty-fifth round compared what is accepted and what it means: the XML reader
  with a second parser on mutated documents (line ends in attributes, comments and
  processing instructions, an empty CDATA section, names such as `p:-b`), mutated
  expressions and match patterns with another processor, and match patterns with
  the definition in the specification itself, on 180,000 random patterns:
  `(a | b)/c`, `/(a)[1]`, `$v/(a)`, `self::node()` and patterns with `except` now
  match exactly the nodes they should. Syntax errors in expressions say what was
  found and what was expected.
- a sixty-sixth round takes the garbage out of nested string functions
  (`concat(upper-case(substring($s, 1, 1)), …)`) and of calls of `key()`: half the
  objects and up to 7 % fewer instructions for stylesheets that work with strings,
  keys and groups. Accumulators are evaluated about five times as fast and keep
  their values in a list in place of a table of names; the values of one tree no
  longer replace those of another one with the same number of nodes. A sort by a
  language or collation compares one key per item: 20,000 items in half the time.
  JSON output, `xml-to-json` and the signatures of constructor functions and
  partial applications follow the specification more closely.
- a sixty-seventh round takes garbage out of what templates write: text nodes,
  attributes and computed elements of the final output come from shared blocks,
  the names that `xsl:element` and `xsl:attribute` compute are remembered, a
  template or function body that only makes text no longer builds a tree, and a
  comparison of attributes with a number reads the numbers directly. Stylesheets
  made of template rules allocate half to a quarter of the objects they did.
  `xsl:number` was compared with its definition on 30,000 random stylesheets.
- a sixty-eighth round compared schemas with type alternatives, open content,
  inherited attributes and combined wildcards with a second validator, on 20,000
  random schemas of XSD 1.1 and 1.0. The test of an `xs:alternative` no longer
  sees the parent of its element and does see inherited default values, an
  element with an abstract declaration is not taken by a wildcard beside it, and
  the XSD 1.0 rules for the union of attribute wildcards hold over several steps.
- a sixty-ninth round changed the schemas and documents of the W3C suite at
  random, 60,000 of them, and compared the verdicts with a second validator.
  Schema documents are now checked against the whole grammar the specification
  gives for them, a test may name only types and functions of the language, names
  in enumerations are compared with their namespaces, and an extension that adds
  nothing no longer makes optional content required.
- a seventieth round wrote the rules of XSD 1.0 for restricting a content model
  anew, by the table of the specification, and compared 100,000 random pairs of
  types with a second validator: three more cases of the W3C suite pass, two of
  39,401 are left.
- a seventy-first round changed the stylesheets of the W3C suite at random, some
  18,000 of them, and compared the results with another processor. Every module of
  a stylesheet is now checked against the whole grammar of the specification, the
  rules for version 1.0 (arguments, arithmetic, keys, comparisons) follow it to the
  letter, and errors in the values of an `xsl:key` are no longer passed over.
- a seventy-second round did the same with the expressions of the QT3 suite, made
  the math functions correctly rounded and equal on every platform, and lets the
  library run on 32-bit platforms. Compiling a stylesheet takes less than half the
  objects (DocBook: 128,000 to under 50,000), although every module is now checked;
  one with 2,000 templates takes 21 % fewer instructions.
- a seventy-third round compiles XSD schemas with a fraction of the garbage: the
  check that every child has one particle only, the consistency of declarations
  and the derivation of attributes work without tables per type, the components
  come from shared blocks, and the memory of the parsed schema documents serves
  the next ones. The schema of XHTML 1.0 takes 1,500 objects instead of 35,000 and
  half the time, one of 300 types a tenth of the objects and half the time. An
  attribute that a wildcard admits must now equal the fixed value of its global
  declaration.
- a seventy-fourth round writes and reads JSON without the values in between: a
  round trip from XML to JSON and back makes less than a third of the objects and
  takes a quarter fewer instructions. `string-join` takes its parts one after the
  other instead of gathering them first, and deep copies of a document make 4 % of
  the allocations. Streamed output whose records had just the size of a memory
  block kept the whole output in memory; now it does not. The key of an
  `xsl:merge-key` with content keeps its type, so numbers are merged as numbers.
- a seventy-fifth round uses the memory of a result again for the next one, as
  the memory of a source has been: small transformations with a compiled stylesheet
  allocate 13 to 43 % less. HTML output takes 7 % fewer instructions and less than half
  the objects, `snapshot()` a third of them; character maps, computed names of elements,
  `distinct-values`, `analyze-string`, dates and calls of stylesheet functions make
  less garbage as well. Within `!`, predicates and patterns an expression now has the
  whole context: `current-dateTime()` is the same instant for every item, and
  `function-lookup` finds the functions of the stylesheet. A stylesheet with a hundred
  template rules takes 6 % fewer instructions, one that also names a default collation
  or a default namespace for XPath 23 % fewer.
- a seventy-sixth round is about correctness more than speed: values of
  `xsl:with-param` are evaluated once, however many nodes `xsl:apply-templates`
  selects, and in the context of the instruction they are written in. In a mode with
  a few template rules those for other element names are left out before their
  patterns are looked at: 5 % fewer instructions for a stylesheet with several modes.
- a seventy-seventh round took stylesheets from the field. The Schematron rules for
  electronic invoices check an invoice with a third fewer instructions and half the
  objects (EN 16931: 1.8 ms on the machine below), those of XRechnung in a tenth of
  the time (0.6 ms instead of 7) and with 1 % of the memory, for their patterns that
  begin with a parenthesis are no longer evaluated for every node. DocBook to FO takes
  two thirds of the time and half the memory: the trees of the stylesheet's modules are
  no longer copied for every run. In a program that uses a compiled stylesheet more
  than once, the documents it reads with `doc()` and the stylesheets it calls with
  `fn:transform` are kept while their files do not change, which takes 40 % off a
  small document with DocBook xslTNG. `//name` is looked up in a list of the names once a
  stylesheet has asked for a dozen of them.
- a seventy-eighth round took stylesheets that say `version="1.0"`. Their comparisons
  compare in a way of their own, and the shortcuts for predicates did not know it; now
  they do. With variables that hold a text in one allocation, a large stylesheet for ISO
  documents takes half the time and a fifth of the objects, DocBook to HTML a fifth less
  time than after the round before. Loops over numbers and strings make a third to a
  half fewer objects, and long conditions over `1 to $n` take 13 % fewer instructions.
- a seventy-ninth round compiled Schematron rules with SchXslt. An `xsl:for-each`
  with an `xsl:sort` in the content of a typed variable gives its nodes as they are
  now, without building a tree, and a list sorted once is not sorted again where a
  recursion takes one item after the other from it: the rules for electronic
  invoices (EN 16931) compile in 5 seconds instead of 80. Reading numbers is a
  little faster, too.
- an eightieth round is about messages, not speed: all errors of a stylesheet, a
  schema or an instance are reported at once, with better places and hints. The
  others are looked for only after a first one was found, so nothing that is valid
  takes longer.
- an eighty-first round took everyday functions and compared them with Java: tables
  computed with `xsl:iterate` or `fold-left` make a hundredth of the objects, inline
  functions called for every item run twice as fast, groups of maps are read seven
  times faster, and elements that a recursive function returns are put into the
  result instead of being copied once for every level above, and arrows,
  replacements of a fixed text and arithmetic within arithmetic make half the
  objects or less.
- an eighty-second round ran the rules of the EU for procurement notices (eForms), which
  SchXslt turns into a stylesheet of 11 MB. One notice takes 40 % less time and a quarter
  of the objects: lists of texts such as `('a', 'b', 'c')` are one value for all runs,
  the content of an `xsl:map-entry` needs no tree, and copies of elements from the same
  place in a stylesheet share their namespaces. Making the stylesheet itself takes a third
  less time and 45 % less memory: what one template with a declared type hands to the
  next is no longer copied each time.
- an eighty-third round took sixteen small programs written in XSLT: searches in graphs,
  Huffman codes, parsers, a Markdown converter. A parser that keeps its tokens in a map runs
  over 30 times faster, for `$map?tokens` no longer copies the list; sorting a graph
  topologically takes a quarter of the objects, grouping numbers a tenth; loops, short
  arrays and calls of the `map:` and `array:` functions make fewer. `format-integer`,
  `tokenize` and grouping by a computed text make a third to a half of the objects.
- an eighty-fourth round looked at stylesheets that copy a document and change a few things
  in it. The identity template, or `on-no-match="shallow-copy"`, no longer visits what no
  other rule can match: such parts are copied at once. Where the result is only written out, they are not
  copied at all: the result refers to the nodes of the source. A plain identity
  transformation takes 54 % fewer instructions, `xsl:copy-of` of a whole document 17 %, and
  both need little more than half the memory; one with a hundred rules takes 7 % less.
- an eighty-fifth round went through the engine area by area. Starting takes half the
  instructions, for a run builds only the tables it needs. In the validator, an assertion
  copies what its test can read and nothing else, and a large WordprocessingML document
  is checked with a hundredth of the allocations. Streamed runs take 22 to 47 % fewer
  instructions, more stylesheets are streamed, and results written piece by piece need
  a tenth of the memory. Running totals, lookups in typed variables and lists that grow
  item by item are no longer quadratic; `castable`, sorting, named collations and
  simple regular expressions take half to a tenth of the work. Everyday stylesheets
  make a tenth to a third fewer objects.
- an eighty-sixth round looked for programs whose time grows with the square of their input.
  Joins written as loops (`some`/`every`, `for … return if`, `xsl:for-each` with an `xsl:if`)
  find their partners by an index, and `array:put` in a loop no longer copies the array: at
  16,000 items several seconds to more than a minute became 20 to 170 milliseconds. The
  same goes for `fn:filter` and for schemas with long chains of extensions or many wildcards.
  The workloads did not change by more than half a percent;
- an eighty-seventh round went on with that, now with the functions that are copied from
  stylesheet to stylesheet: the place of a node in a list (`index-of-node`; 8,000 calls for
  8,000 nodes in 0.07 seconds instead of 16), "is this node in that list", loops with
  several `xsl:if` or `xsl:when`, running totals over `../item[position() <= $n]` and
  `item[position() < $n and @k = $x]` (16,000 of them in 0.04 seconds instead of more than 14),
  conditions joined by `or` whose parts are themselves
  joined by `and`. A schema with an enumeration of 16,000 values compiles in 0.3 seconds
  instead of 15, and compiling any schema can be cancelled;
- the eighty-eighth round was about results, not speed, but for one thing: a function with
  `cache="yes"` now remembers the value its parameter declares and not the node it was
  called with, so 2,000 calls with 20 different texts do the work 20 times. Looking for one
  node in a long list (functx's `distinct-nodes`) takes a third of the time.

The sixth to eighty-eighth rounds were each measured on Linux (a 4-core x86-64
virtual machine) against the version before, not against libxslt. The
tables at the top name their version: 0.5.1 was made after the thirty-third
round, 0.5.2 after the forty-ninth.

An earlier version of this page put a third of the time into the operating
system's memory calls. That came from the CPU profiler on macOS, which books
kernel time to the wrong system call; measured directly, those calls take a
few milliseconds. The garbage collector is the largest real share now.
What remains is mostly the document and result trees themselves.

## Memory against speed

A transformation builds trees that stay alive until it ends. Go's garbage
collector looks at all of them each time the heap has doubled, which is a
large part of the processor time for a large document. How often it does so is
up to your program, so the library never changes it. The command-line tool
does: it waits with the first collection until the document is in memory.

If a service of yours transforms large documents, set `GOGC` for the process,
and `GOMEMLIMIT` with it, so that the heap cannot outgrow the machine:

```bash
GOGC=400 GOMEMLIMIT=3GiB ./your-service
```

Measured with single runs on Linux (4 cores), document of 37 MB unless noted:

| | `GOGC=100` (Go's default) | `GOGC=200` | `GOGC=400` |
|---|---|---|---|
| Identity copy: time | 617 ms | 496 ms | 458 ms |
| … processor time | 1,326 ms | 744 ms | 624 ms |
| … peak memory | 826 MB | 834 MB | 838 MB |
| Template rules: time | 759 ms | 650 ms | 613 ms |
| … processor time | 1,415 ms | 880 ms | 772 ms |
| … peak memory | 829 MB | 837 MB | 841 MB |
| 200 runs on 50 KB in one process: time | 452 ms | 336 ms | 329 ms |
| … processor time | 685 ms | 402 ms | 365 ms |
| … peak memory | 20 MB | 24 MB | 32 MB |

One run on a large document makes little more garbage than its trees take,
so it hardly needs more memory. A process that runs one after the other
collects less often, and its heap can then grow to three (`200`) or five
(`400`) times what is alive at one time; `GOMEMLIMIT` is what bounds it.
Validation without a transformation gains less (validating 37 MB: 473 to
432 ms).

## Same results

Both processors produce the same results. In two workloads the text differs
in the last digits of sums: XPath 1.0 writes a number with as many digits as
are needed to identify it exactly (`17251.089999999997`), libxslt rounds to 15
digits (`17251.09`). The benchmark compares numbers to 12 significant digits.

## Running the benchmark

```bash
go run scripts/bench/main.go            # -n runs, -records size of the input
```

It builds the command-line tool from the checkout, generates the input, and
prints this table for your machine. It needs `xsltproc` and `xmllint`, which
macOS ships and Linux distributions package as `xsltproc` and
`libxml2-utils`.

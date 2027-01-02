# go-xslt — notes for Claude

Pure-Go **XSLT 3.0 / XPath 3.1 engine** built **from scratch** (no
libxslt/CGo/JRE), shipped as an importable library **plus** an optional desktop
**XSLT 3.0 tester** (Wails v3 / React / CodeMirror GUI; macOS native + Windows
cross-compiled from a Mac).

## Two modules

The repo is a monorepo of two Go modules so the engine can be imported without
dragging in the GUI's Wails/CGo dependencies:

- **root** `github.com/tim-riep/go-xslt` — the **library**. Only dependency is
  `golang.org/x/text`. Contains `engine/`, `internal/…`, `test/conformance/`.
- **`desktop/`** `github.com/tim-riep/go-xslt/desktop` — the **Wails GUI app**.
  Requires wails/v3 + the library (via `replace … => ../`). Contains `main.go`,
  `xsltservice.go`, `internal/workspace`, `frontend/`, `build/`.

## Layout

- `engine/` — **public importable facade** (`package engine`, path
  `github.com/tim-riep/go-xslt/engine`). Re-exports `internal/engine` via type
  aliases: `Transform(Request) Result`, `TransformTo(io.Writer, Request) Result`
  (bounded-memory output), `Request`/`Result`/`Diagnostic`/…
  `Request.StylesheetURI` is where the stylesheet was read from: its static base
  URI only (imports, file access and result documents stay with `BaseDir`).
  `Request.SourceURI` is where the source was read from (a path or URI): it is
  the source document's document-uri and base-uri; `BaseDir` stays the
  stylesheet's (imports, static base, result-document hrefs). Empty: the source
  is parsed against `BaseDir` and has no document-uri.
- `xsd/` — **public read-only schema component model** (`Compile` →
  `*Schema`: global elements/types/attributes, substitution members, content
  particles with min/max, attribute uses, builtin bases through restriction
  chains). It is a thin alias layer over `internal/xsd/model.go`'s `*View`
  wrappers, so the compiler's own components stay private and free to change.
  `engine.Compile` → `*engine.Stylesheet` (immutable, concurrent-safe,
  `-race`-tested) is the precompiled-stylesheet API; a runtime error carries the
  stylesheet `Line`/`Col` of the innermost instruction it passed through
  (`engine.errSite`, set in `execInstr`, applied once at the top so error
  identity is untouched) and its W3C `Code`.
- `internal/engine` — **stable internal facade**. `Transform(Request) Result`.
  Panic-safe. An empty `Request.Stylesheet` means the source's embedded one
  (`<?xml-stylesheet href="#id"?>`, XSLT 3.0 §3.13 — `xslt.EmbeddedStylesheet`
  serializes that element out of the source with its inherited namespaces;
  `href="#id"` only; the harness maps `defines-stylesheet="true"` to it). The `engine/` re-export, GUI, and tests depend only on this;
  rewrite anything behind it freely.
- `internal/xmltree` — own XML node tree, document order, line/col. The
  parser (`parse.go`) runs on its own string tokenizer (`tokenizer.go`): a
  step-for-step reimplementation of `encoding/xml`'s `RawToken` (same tokens,
  offsets, accept/reject and error text — `FuzzTokenizer` and
  `TestTokenizerMatchesEncodingXMLOnSuites` diff it against encoding/xml,
  `TestXMLConf` records the W3C XML suite's verdicts) that hands out
  substrings of the source instead of copies. Change it only together with
  those gates; where encoding/xml is laxer than XML 1.0, it stays as lax, unless
  `strict` is set, as both readers do (wellformed.go).
  The tokenizer's name tables (`namechars.go`) are encoding/xml's, XML 1.0
  2nd/4th edition, BMP only. `names.go` is the engine's ONE definition of an
  XML name — the XML 1.0 5th edition NameStartChar/NameChar
  (`IsNameStartChar`/`IsNameChar`/`IsNCName`/`IsName`, table accessors for
  the regex builders): the XPath lexer, `xs:NCName`/`xs:Name` casts, XSD's
  `\i \c`, and the XSLT name checks (`isNCName`, `isLexicalQName`) all use
  it, so never write another letter test for a name (`unicode.IsLetter`
  admits U+00B5 and rejects emoji). `parseRepairing` bridges the two tables
  for EVERY document, 1.0 or 1.1, after an "invalid XML name" error
  (5th-edition-only name characters become ASCII tokens, are parsed, then
  restored; a bad position, e.g. U+0300 first, keeps the error); only the
  C0 character references are 1.1-and-`ParseLenient11`-only. The streaming
  reader has no such repair: a streamed source naming such a character fails
  with FODC0002 where the buffered path succeeds. Also a serializer for xml/html/text (`serialize.go`, plus an
  `io.Writer`-based `WriteTo`/`ChunkWriter` for bounded-memory output);
  `stream.go` is the incremental pull-reader behind XSLT streaming (builds
  ordinary `*Node`s one record at a time from the own tokenizer run over a
  WINDOW of the input, `stream_tok.go`: a token that reaches the window's
  end is scanned again after more input is read, a text run is always
  complete; a node's strings are substrings of the window they were read
  in, so anything the reader keeps for the whole document — interned names,
  shared whitespace runs, namespace frames — must be `strings.Clone`d first
  or it pins a window; `TestStreamReaderWindowBoundaries` runs every window
  size from one byte). A streamed element with up to three attributes is
  ONE allocation with its attribute nodes, their pointer list and the slot
  for its first child (`streamElementSlab`): at 112 bytes a node each shape
  ends on or close below a size class (128/240/384/480), which
  `TestNodeSizeStaysInItsAllocatorClass` pins — a field added to `Node`
  moves every node up a class (Round 37). When the window shows character data right
  after the start tag, the shapes with up to two attributes also hold the
  node for that first text child (`streamElem0T..2T`: 240/352/480;
  the shape with three has none): a node and a
  child that keep each other alive may share an allocation, two RECORDS
  never may. `CopyTypeInfo(dst, src)` must be used at every
  node-rebuild/copy site to carry `TypeAnno`/`SchemaType`/`Nilled`/
  `ListTyped`/etc. forward.
- `internal/xpath` — `lexer.go`, `parser.go`/`ast.go`, `eval.go` + `axes.go` +
  `compare.go` + `functions.go` (core fn library), `pattern.go` (XSLT match
  patterns + default priorities), `value.go` (XPath-1.0 value model), the F&O
  3.1 catalog split across `fn_*.go` family files (registered into
  `coreFuncs`/`mapFuncs`/`arrayFuncs`/`mathFuncs` via `init()` — API contract:
  `internal/xpath/FNAPI.md`; each built-in also needs its signature line in
  `fn_catalog.go`, see the first Conventions bullet; `fn_json_scan.go` is the
  in-place tokenizer `parse-json`/`json-to-xml` use for a text `json.Valid`
  accepts — it must yield exactly `json.Decoder.Token`'s tokens, which
  `TestJSONFastScannerMatchesDecoder` checks, and an invalid text still goes
  through the Decoder for its error), `streamability.go` (posture/sweep
  classification, XSLT 3.0 §19/Appendix J), `schema_names.go` (schema-aware
  name resolution for `element(N,T)`/`schema-element(N)`), `static_axes.go`
  (XPath 3.1's *optional* Static Typing Feature — narrow static-emptiness
  axis-step analysis only, gated behind `ParseStaticTyping`; ordinary `Parse`
  is untouched). Cross-package seams `internal/xpath` cannot resolve on its
  own (schema types, streamable functions, …) are always **injected hooks**
  on `Context` (`SchemaTypes`/`SchemaNameLookup`/`TransformFunc`/…), mirroring
  the pre-existing `ResolveNamedFunction` pattern — never a direct import,
  since `internal/xmltree ← internal/xpath ← internal/xsd`/`xslt` is a real
  cycle constraint.
- `internal/xslt` — `compile.go` (stylesheet → instruction tree; also accepts
  a top-level `xsl:package` as a module root), `avt.go` (attribute value
  templates), `transform.go` (the engine), `functions.go` (XSLT functions),
  `streamability.go` (the instruction-level half of guaranteed-streamability
  analysis), `stream_exec.go`/`stream_acc.go`/`stream_group.go`/
  `stream_fork.go` (the bounded-memory streaming dispatcher — reuses the
  ordinary buffered `exec*` evaluator unmodified once a streamed record is
  materialized), `transform_to.go` (output-side bounded-memory serialization),
  `schema_property.go` (`Features.SchemaAware`, per stylesheet, off by
  default), `decl_import_schema.go` (`xsl:import-schema` → one per-stylesheet
  `*xsd.Schema`, the reference implementation of the injected-hook pattern
  above), `schema_validation.go` (runtime `[xsl:]validation`/`[xsl:]type`
  dispatch into `internal/xsd`'s `ValidateNode` bridge), `packages.go`/
  `pkgcheck.go` (`xsl:use-package`/`xsl:override`/`xsl:accept`; a package is
  a valid top-level module root just like `xsl:stylesheet`), `link.go` (what a
  name means where several packages take part, Round 57), `fn_transform.go` (F&O `fn:transform`, real
  XSLT-engine-backed, reachable both in-stylesheet and as a standalone
  XPath function via `internal/xpath/fn_transform.go`'s injected
  `TransformFunc` hook), `backcompat_property.go`
  (`Features.BackwardsCompatible`, per stylesheet, off by
  default, gating real XSLT 1.0-compatible processing per `[xsl:]version`
  scope — see `xpath.Context.BC10`).
- `internal/xsd` — **from-scratch XSD 1.0/1.1 validator**, 99.99% conformant
  both versions. Public API `engine.Validate(ValidateRequest) ValidateResult`.
  `Compile(schemas, baseDir, version)` → `Schema`; `(*Schema).Validate(instance)`.
  Reuses `xpath.CastTo`/`CompileRegex`/`AtomTypeByName`, `xmltree`, and the
  XPath engine (1.1 assertions/identity constraints). `bridge.go` is the XSLT
  schema-awareness bridge: component lookup by QName (`TypeByName`/
  `ElementDeclared`/`AttributeDeclared`/`DerivesFrom`) and `ValidateNode`, a
  validate-**in-place** entry point for a tree that already exists (vs.
  `Validate`, which parses from text) — kept behaviorally identical to
  `Validate` via a standing differential test over the whole XSD conformance
  corpus. Content-model matching, linear for any model and any number of
  children: `bigmatch.go`'s counting matcher where a name says which particle
  takes a child, else (and for every "no") the automaton of `modelauto.go`
  (Round 35).
  Per-call scratch (`validateScratch`, a field of the per-call Schema copy):
  the assertion tree of every element is carved from ONE `xmltree.TreeAlloc`
  that `Reset` reuses (so no node of an assertion tree may be kept past
  `checkAsserts`), and the assertion/identity-constraint XPath contexts are
  reused until `Captured()` (or the resolver's `ContextCaptured`) says a
  function item holds them. An identity-constraint node set is the
  evaluator's own and read-only (`icFilter` copies on the first drop).
  A field that selects a nilled element has no key value (`tupleState`,
  identity.go; Part 1 §3.11.4): 1.1 drops the target from the qualified node
  set (key 4.2.1, keyref unchecked), 1.0 keeps it with a value that equals
  nothing (key 4.2.3, keyref 4.3 — an inference, no suite case covers it).
  A key's field on an element whose declaration is nillable, nilled or not, is
  4.2.3 (`fieldOnNillable`, silent where the declaration cannot be told).
  A field that selects an element with neither element nor character children
  (white space is content), not nilled, takes its declaration's default/fixed
  value (`defaultedContent`, §3.11.4). Key
  tables are built before the subtree is validated, so the declaration comes
  from `elementDeclOf`: by name in the parent's model like `elementTypeOf`
  (`declByName`), by position (`matchedDecls`, through `attributeDecls`) for a
  split name (declmatch.go). `ElementDecl.vcScope` holds the schema's namespaces for a
  QName value.
  `messages.go`: a failed `xs:assert`/`xs:assertion` reports the
  `msg:message` (namespace `…/xsd/messages`, in its `xs:appinfo`) matching
  `ValidateRequest.Language`, plus `Rule`/`Path`/`Line`/`Col` — wording only,
  never the verdict.
  **A compiled Schema is shared** (`engine.CompileSchema` → `*engine.Schema`,
  `Validate(InstanceRequest)`; issue 65, also behind `engine.Validate`): after
  `compile` returned, nothing reachable from it may be written, except
  atomically or under a lock (`particle.det`, `anonReg`); what one instance
  needs goes on the per-call copy in `ValidateOptsCtx`. Version, schemas,
  BaseDir and Security belong to the compile, Instance/Language/MaxErrors to
  the call. Schema files go through `compiler.readSchema`, which records every
  read in `Schema.loaded`; `withHints` (an instance's `xsi:schemaLocation`)
  never changes `s`: hints naming only documents of the set (`holdsDoc`)
  return `s`, any other gives a new Schema for that call, compiled from the
  record and behind the same file guard — never `Compile` without it. A
  hinted document carries its path (`sourceDoc`): its own relative locations
  resolve against its directory (Structures 1.1 §4.3.2), a supplied text's
  against BaseDir. So one text in two directories is one set of components
  but two sets of references: `followedKey` marks which were followed.
  `TestCompiledSchemaMatchesValidate` (engine) and `TestXSDCompiledSchema`
  (test/conformance, the whole suite) compare diagnostics with
  `engine.Validate`; run both with `-race` after touching validation state.
  A schema error's position is in `Line`/`Col` from CompileSchema and
  xsd.Compile (`SchemaDiagnostic`), in the message text from Validate.
  `collect.go`: `Validate` collects ALL errors (document order, `MaxErrors`)
  through a `collector` on the per-call Schema copy — nil on the `ValidateNode`
  path, which still stops at the first. Recording points are `soft()` calls
  (child errors, attributes, each assertion, content-model mismatch →
  `errModelMismatch`). After a first error an `ErrUnsupported`/panic ends
  the list instead of replacing the invalid verdict.
  `explain.go`: when the matcher says "no" and a collecting `Validate` is
  running, a small position automaton (unrolled occurrence bounds, shortest
  insertion path) replays the children and names each defect — `Kind`
  missing/too-many/unexpected/order, `Particle`, own `msg:message` (`on=`) from
  the element declaration or enclosing choice. Never decides validity. The members
  of an `xs:all` are counted (`explainAll`), what open content takes is passed over,
  a large maxOccurs is counted beside the automaton (`nfaLabel.counted`); only huge
  minOccurs and huge models fall back to the generic message. A child that would start one more iteration of
  a non-root group that has used up its occurrences (a choice's second
  alternative) is `too-many` of that GROUP (`exhaustedGroup`), with the group's
  messages. Missing required attributes take `on="missing"` messages from the
  `xs:attribute` (use, else declaration) and are all reported (`attributes.go`).
  **Gotcha**: `Compile` returns `ErrUnsupported` (not a verdict) for anything
  beyond what's implemented — keep that discipline so the pass rate stays honest.
  `Schema.assertAnnos` (the typed-value annotations `assertTree` copies onto
  an assertion's tree) is EMPTIED by `validateComplex` whenever no open
  element's type has assertions (`assertOpen`): a new reader of it must run
  while such an element is open, or it sees nothing.
  A nilled element takes `assessNilledComplex` instead: no content, but its
  attributes and (1.1) its assertions, `$value` empty, inside the same
  `openAsserts`/`clearAssertAnnos` bookkeeping.
  A compiled simple type never reaches itself: `visitST` rejects a named
  cycle through a restriction/list (and any cycle in 1.1), `compiler.open`
  catches an inline type naming the enclosing one, and `closeUnion` collapses
  the pure-union cycle XSD 1.0 tolerates (stE110) to the members that do not
  lead back — so walks over `members`/`base`/`item` need no visited set
  (issue #12 was a stack overflow in one of them).
  `schemavalid.go` checks every schema document against the schema for schemas
  before anything is compiled: the attributes each element admits, its allowed
  child set, annotation placement and (`checkContentGrammar`) the type
  containers' child arrangement — a complexType is simpleContent XOR
  complexContent XOR the implicit model, with nothing else beside the first
  two (issue #22: an `xs:assert` there was accepted and never evaluated), and
  simpleContent/complexContent hold exactly one restriction|extension. Child
  ORDER within the implicit model is not part of it (enforced where the type
  is built). Its errors are `*Error` with `Line`/`Col` of the offending
  element and, for the arrangement checks, code `s4s-elt-invalid-content.1`;
  `engine.Validate` puts the position into the message text ("schema line L,
  column C: …"), since `Diagnostic.Line/Col` mean a place in the instance.
- `desktop/main.go`, `desktop/xsltservice.go`, `desktop/projectservice.go` —
  Wails app + two bound services: `XsltService` (`RunTransform`/`RunValidate`/
  `RunXPath`, engine-only) and `ProjectService` (project registry/CRUD, file
  tree scan, file CRUD, manifest save, reveal-in-Finder). Both import the
  engine via the public `engine/` path.
- `desktop/updateservice.go` + `frontend/src/components/UpdateNotice.tsx` —
  the app's only network request: GitHub's latest-release API, at every start
  and every six hours, never cached across starts (a day-long cache hid a new
  release in its first hours), switchable (pref `go-xslt.checkUpdates`). A newer release opens a dialog
  with its notes once per start (`UpdateNotice.tsx`): GitHub's `body_html`
  (asked for with the html media type), cleaned once more by
  `sanitizeNotes`; links go to the browser; "Skip this version" is
  `go-xslt.skippedRelease`. The settings dialog (`SettingsView.tsx`, toolbar
  icon) holds the theme — `go-xslt.theme` = system|light|dark, resolved in
  `prefs.ts` to `data-theme` on <html>; `tokens.css` has a light palette under
  `:root[data-theme="light"]`, so colors belong in tokens, never literal —
  and the update-check switch, and the language (`go-xslt.language` =
  system|en|de|fr|it|id|cs|da|es|hu|nl|nb|pl|pt|ro|fi|sv|vi|tr|el|ru|uk|he|
  ar|hi|ja|zh-Hans|zh-Hant|ko — 28 languages, `LANGUAGES` in `i18n/index.ts`
  is the list and the settings dialog's order; "system" maps the OS's BCP 47
  tag by `languageForTag` in `prefs.ts`: exact code, then zh-TW/HK/MO and
  zh-Hant* → zh-Hant, other zh* → zh-Hans, no/nn → nb, then the base
  language, else en). `prefs.ts` sets `lang` and `dir` on <html> (`rtl` for
  ar and he; `editor.css` keeps CodeMirror, the XPath field and the output
  LTR), and the layout CSS uses logical properties (`padding-inline-start`,
  `border-inline-end`, `inset-inline-end`, `text-align: start`) with the
  carets mirrored under `[dir="rtl"]`. UI text: English is the reference,
  in `frontend/src/i18n/messages/<area>.ts` (settings, shell, runs, views,
  actions), each `defineMessages("<area>", {…})`, which also defines the
  area's keys; every other language is ONE file `i18n/locales/<code>.ts`
  exporting a `Locale` (one catalog per area, typed from the English ones,
  so tsc fails on a missing or an extra key). Only the language in effect
  is in memory: `i18n/index.ts` has a loader map of dynamic imports (Vite
  emits one chunk per language); `prefs.ts` awaits the chunk before the
  first render (`languageReady`, in `main.tsx`) and before switching
  (`setLanguageSetting` returns that promise), then `activateLocale`.
  Components use `useT(messages)`, non-React code
  `translate(messages, key, params)` — both read the active locale with
  English as fallback; placeholders are `{name}`, one key per whole
  sentence. A new visible string goes into the English messages file AND
  every locale file, never as a literal. Engine diagnostics stay English;
  Validate passes the language on for `msg:message`. The build's version comes from
  `desktop/version.go` (`appVersion`, "dev" by default), set by the gitignored
  `version_stamp.go` the Makefile writes before every build (`stamp-version`).
  A transform run's optional-feature switches are saved in the run
  (`project.Run.SchemaAware/BackwardsCompatible/StrictStreaming`).
- `desktop/schemamodel.go` + `frontend/src/components/SchemaStructureView.tsx` —
  read-only **XSD structure view** (a Code | Structure toggle on `.xsd` file
  tabs): `XsltService.SchemaStructure` compiles the schema set through the
  public `xsd` package (imports/includes resolved against the file's dir) and
  returns a flat model — types listed ONCE and referenced by id, so a type used
  thousands of times stays small and the view expands it lazily; recursion is
  cut by the id on the path. Every element/group/any shows its `min..max`.
- `desktop/internal/project` — the Postman-like project model: a **project**
  is a real directory (new ones seeded under `~/Documents/go-xslt`, or any
  existing folder opened in place) holding arbitrary files/folders plus a
  `goxslt.project.json` manifest of **saved runs** (reusable named
  transform/validate/xpath configs — validate's `Schemas []string` is an
  *ordered multi-file set*). The file tree is never stored — `tree.go`
  rescans on demand. `fileops.go` is the security boundary: every path a
  service method touches is resolved and symlink-checked against the project
  root before any I/O (`resolve`/`ErrEscapesRoot`). `registry.go` tracks known
  projects in `os.UserConfigDir()/go-xslt/projects.json`.
- `desktop/frontend/src` — `App.tsx` is just `AppStateProvider` + `AppShell`.
  `state/store.tsx` (projects/tree/tabs/dialogs via context+reducer),
  `state/buffers.ts` and `state/results.ts` (file text and run results live
  *outside* the reducer, via `useSyncExternalStore`, so a keystroke or a
  running-transform tick doesn't re-render the tree/tabs/other editors),
  `state/projectActions.ts` (the only place that calls the Go services and
  keeps buffers/results/tabs/manifest in sync). `components/{Sidebar,
  ProjectSwitcher,FileTree,RunList,TabStrip,AppShell}.tsx` (the shell) and
  `components/{Transform,Validate,Xpath}RunView.tsx` + `FileEditorView.tsx`
  (what a tab shows), whose panes are **dockable** (`DockLayout.tsx`, on `dockview-react`: drag a
  pane's tab to dock it left/right/above/below another or stack it as a tab, like
  VS Code; the arrangement is kept in localStorage under `go-xslt.dock.<view>`,
  "Reset layout" restores the default `arrange*` function; a stored layout is
  only used if it holds exactly the current pane ids; the panes are plain React
  elements handed to the dock through a context, so they keep closing over the
  view's state), sharing `ResultParts.tsx`, `FilePickerField.tsx`/
  `SchemaListEditor.tsx`, and the `Modal`/`ContextMenuHost`/`Toaster` overlay
  trio (`window.prompt`/`confirm` are no-ops in the Wails WKWebView, so every
  rename/delete goes through these). The transform output pane's Format toggle
  pretty-prints XML/HTML (`formatXml`) and JSON (`formatJson`, display only:
  parse + re-stringify, falls back to the raw text when it is not valid JSON);
  `ReadOnlyViewer`/`Editor` take a `language` (xml|json). `lib/api.ts`
  re-exports the **generated** bindings types directly instead of hand-mirroring
  the Go structs.

## Commands

Library (repo root):
- `make test` / `go test ./...` — engine unit tests + conformance harnesses
  (which skip if the W3C suites are absent).
- Import it elsewhere: `go get github.com/tim-riep/go-xslt` then
  `engine.Transform(engine.Request{Stylesheet: …, Source: …})`.

Desktop GUI (**run from `desktop/`**):
- `cd desktop && make dev` (`wails3 dev`) — live dev. `wails3` lives in
  `$(go env GOPATH)/bin`.
- `make build` (host-native) / `build-win` (x64+ARM64) / `build-mac`
  (Apple Silicon+Intel) / `build-linux` (x64, via Docker — `make setup-docker`
  once first) / `build-all` (all 5) — outputs to `desktop/build/bin/`,
  arch-suffixed. The windows/mac/linux targets delegate to `wails3 task
  <os>:build ARCH=…`, not raw `go build`, so icon/manifest generation stays
  correct.
- `make bindings` (`wails3 generate bindings -ts -i`) — **rerun after changing
  any bound Go service signature or `engine`/`project` struct**.
- Frontend build: `cd desktop/frontend && npm run build` (tsc + vite). It is
  embedded via `//go:embed all:frontend/dist`, so build the frontend before
  `go build`.
- **CodeQL** (`codeql.yml`, in place of GitHub's default setup, which must stay
  off) does not run for texts alone (`*.md`, `docs/`), only for JavaScript when
  the code of `website/` alone changed (`scripts/codeql-languages.sh`), and for
  all languages otherwise and once a week. A new kind of text goes into the
  workflow's `paths` AND the script.
- **CI/CD** (`.github/workflows/`): `ci.yml` runs library build/vet/test and
  `govulncheck` on push/PR to `main`. Both `go.mod` files keep `go 1.25.0`
  (the minimum for library users) plus a `toolchain` line, which is what
  CI and the release builds actually use: setup-go's `go-version-file`
  read only the `go` line before its version 6, and the caches need the version
  in their key, so each job first extracts the `toolchain`
  version with `sed` and passes it as `go-version` (otherwise 1.25.0 is
  installed, and tools built outside the module — the wails3 CLI,
  govulncheck — are compiled with it and warn "file requires newer Go
  version go1.26"; the wails3 cache key carries the Go version). Keep it on
  the latest patch release — the published binaries were built with a
  year-old go1.25.0 until v0.3.5. `release.yml` triggers on any `v*` tag push — builds all
  5 desktop binaries (macOS arm64+amd64 and Windows amd64+arm64 natively on
  one `macos-latest` runner; Linux amd64 natively on `ubuntu-latest` with
  GTK/WebKitGTK installed, avoiding the `wails-cross` Docker image) and
  attaches them to a **draft** GitHub release named after the tag. The macOS
  apps are signed and notarized in CI (Developer ID; notarytool logs in with an
  App Store Connect API key — secrets `APPLE_API_KEY_P8`/`_KEY_ID`/`_ISSUER`). The Windows .exe files
  are signed afterwards on the maintainer's Mac with `scripts/sign-windows.sh
  <tag>` (Certum Open Source Code Signing, SimplySign cloud, through ssign
  0.1.8 — reviewed: talks only to Certum's cloudsign/time servers; the 6-digit
  code is typed per run, the TOTP seed never leaves the phone), which
  verifies the signatures, replaces the draft's .exe files and publishes the
  release. Nothing is visible to users (or the update check) before that. The
  `wails3` CLI version is pinned there to match `desktop/go.mod`'s
  `wails/v3` require line exactly.

## Conventions / gotchas

- **Built-in function arguments are checked centrally** (XPath 3.1 §3.1.5.2,
  issue #9): `dispatchFunc` looks the function up in the signature catalogue
  (`internal/xpath/fn_catalog.go`, F&O 3.1's own `$name as type` lines, one per
  arity; XSLT's `current`/`key`/`document`/… in `xsltSigSrc`,
  `internal/xslt/functions.go`) and `fn_argcheck.go` atomizes, casts
  `xs:untypedAtomic`, accepts numeric/anyURI promotion and matches the declared
  type BEFORE the implementation runs — XPTY0004 on a type or cardinality
  mismatch, XPTY0117 untypedAtomic→QName, the cast's FORG0001, FOTY0013 for a
  map/function. Static calls, `name#N`, `fn:function-lookup`, partial
  application and dynamic calls all pass through it. A matching argument is
  passed on untouched (no allocation; keep `argSpec.fast` that way — measure
  with `BenchmarkBuiltinCall`). A new function without a catalogue line fails
  `TestBuiltinCatalogComplete`; do not add ad-hoc argument-type checks to an
  implementation. Function-typed parameters are checked as `function(*)`;
  under `Context.BC10` the rules of 1.0 compatibility mode come first
  (`sigForm.compat10`: the first item, fn:string, fn:number; §3.1.5.2).
- **`Stylesheet.NoNextMatch`** (compile.go) is set when no module of the
  stylesheet — used packages and overrides included, one compiler compiles
  them all — holds an `xsl:next-match` or `xsl:apply-imports` instruction
  (`compiler.nextMatchUsed`, recorded in `compileElement` before the
  registry call; set at both exits of the compile); it is false for a
  stylesheet built any other way. Nothing but those two instructions reads
  the current rule's remaining candidates (`eng.applyStack`), so a run of
  such a stylesheet may skip keeping them; a new reader of the applyStack
  must clear the flag for the construct it serves (`TestNoNextMatchFlag`).
- **A secondary stylesheet module is parsed once**: the static pass
  (`loadStaticModule`, staticdecl.go) keeps each document it parsed in
  `compiler.staticParsed` and `loadFile` takes it instead of parsing the file
  again (one use per entry; a module reached twice gets its own tree from
  the second parse). The static pass may therefore change a tree only the
  way `applyStatic` does again anyway (shadow attributes are idempotent).
  In the serializer, `defURI`/`defOK` mirror `prefixes[""]`: `declare` and
  `undeclare` are the only writers of `prefixes` and keep the mirror.
  The serializer's output is gathered in `s.out` and reaches the writer
  `s.b` only through `flush` (at `outFlushSize`, and at the end of
  `writeDoc`; the ChunkWriter flushes before its own `bufio` flush):
  `startTag` builds the whole start tag (indentation, `<`, name,
  declarations, attributes) in place at the END of `s.out`, its caller's
  `flushTag`/`flushTagClosed` completes it with the tail (`>`, `/>`, an
  end tag), `closeTag` appends the end tag, and text goes through
  `writeString`. Nothing may write to `s.b` directly once the walk has
  begun (a new direct write must `flush` first), and nothing may append
  to `s.out` between `startTag` and its flushTag, which completes the tag
  startTag left open. `startTag` fills the caller's `elemOpen` (a pointer;
  `closeTag` takes it by pointer too), and stores ONLY the fields it sets
  (qname, indent; meta, saves and suppress when non-zero): the record
  handed to it must be zero. `serializer.plain`, decided in `newSerializer` (no
  character map, no normalization form, an unrestricted encoding, not
  XML 1.1), lets an attribute value or text node be escaped and nothing
  else: a new per-value step must go into BOTH the plain and the general
  path (`mapChars` → `appendEscaped` → `xmlVersion11`) or clear
  `plain`; a serializer built as a bare literal has it false and takes
  the general path. `serializer.plainText` (plain, the xml method, no
  cdata-section-elements) is the rule for a text node — escaped by
  `escapeTextXML` or written as it is under disable-output-escaping,
  straight into `s.out` in `node` — and for `startTag`'s attribute loop,
  which then escapes with `escapeAttrXML` alone: a new per-value step
  goes there too or clears `plainText`. `startTagPlain` is `startTag` for
  the common element of a plainText serializer with no
  suppress-indentation list, at depth > 0, with no side struct (`extPtr`
  nil: no namespace nodes, no inherit-namespaces barrier) whose name
  resolves without a declaration (no namespace and no default to
  undeclare; unprefixed, and its namespace is the default in scope and
  the first prefix it was bound to; or its own prefix bound to it) and
  whose attributes are all in no namespace: it declines (`ok` false,
  `s.out` untouched) for anything else and `element` takes the general
  path, and `TestStartTagPlainMatchesGeneral` replays a walk writing
  every start tag both ways — a change to what `startTag` writes for such
  an element is made there too, or makes it decline. It returns the
  plain element's name and end-tag indentation as VALUES (the only two
  fields of `elemOpen` the general path sets for such an element; the test
  checks the others stay zero), and `element`'s plain path keeps no
  `elemOpen`: it appends the tag's `>`/`/>` itself, writes a text child
  without a side struct in place (node's plainText case: escaped, never
  raw) and hands a child element to `element` directly, so a change to
  `node`'s text case under `plainText`, to `flushTagOpen`/`flushTagEmpty`
  or to `closeTag` for a plain element is made in that path too. The
  attribute values and text there are escaped with `needsEscape` inlined
  (the `escapeAttrXML`/`escapeTextXML` calls written out); a scan
  unrolled by four was measured slower on the short values of a
  document (round 19B), like the word-at-a-time scans before it. `s.child` is stored
  only when `opts.Indent` is set (`element`, the document loop of `node`):
  startTag reads it only under that option. `closeTag` and the leaf path
  call `undeclare` only for a non-nil `saves`. A start tag's `>`/`/>` tail is
  appended as bytes (`flushTagOpen`/`flushTagEmpty`); keep the output
  pieces as plain appends — a one-byte append is an inline store, and a
  helper that makes room once and stores the pieces by index cost more
  (a call, a bounds check per store, a memmove per piece: 2.4 % more on a
  copy of the document). `CopyTypeInfo` is an inlined test (neither node has
  an extension) in front of `copyTypeInfoExt`; keep the test under the
  inlining budget, like `normalizeIDAttr`.
  In the validator, `Schema.typeMemo` (a VALUE field, so the per-call
  copy starts empty) holds the two elements `elementTypeOf` resolved last
  in front of `typeCache`, which records only elements WITH element
  children — a leaf is never probed. A small content model's
  `childModel.declList` is in particle order (`listDecls` mirrors
  `contentDecls`' walk: change them together) with two scan hints, `next`
  (`decl`, rotated by validateChildrenIn's children) and `last`
  (`declAgain`, the identity-constraint callers' repeated names) — hints
  only, never the answer. `assertTree`'s two walks must agree on which
  nodes get an `annos` entry: elements other than the root, and
  attributes, never text nodes; its clones are `Node.CopyIdentity` (kind,
  order, tree, position, name, value, the shared extension — never the
  links) onto the allocator's zero nodes. The annotations themselves live
  in `Schema.assertList`, indexed by a node's order less `assertBase` (the
  outermost open asserting element's order, in `assertBaseTree`), and in
  `assertAnnos` for a node the list cannot hold; `assertAnnoIndex` is the
  ONE decision both the writer (`setAssertAnno`) and the reader
  (`assertCopier.note`) take, and `annotateAssertType` records nothing
  while `assertOpen` is zero (nothing recorded then is ever read).
  `yearZeroOKSimple`, `annotateAssertType` and `noteIDValues` are
  inlined tests in front of `yearZeroOKSlow`/`annotateAssertTypeSlow`/
  `noteIDValuesSlow`, where new work goes; `SimpleType.idLike` (the type
  can carry an ID, IDREF or ENTITY, or is a list or union) is recorded by
  `cacheSimpleTypes` like the other cache flags and read only with
  `cacheOK`. `attrUseIndex.lookup` scans forward from the use found last:
  a type's uses have distinct names (ct-props-correct.4 as they are
  gathered, `mergeAttrs` overlaying by name), which it relies on.
  `nonWSText` is xmltree.TrimSpace(s) != "" decided from the first byte
  where that is no XML white space;
  `TestNonWSText` pins the rule (round 18B: comparing xnames with the
  local name first and empty namespaces by length, and writing nonWSText
  out at its callers, measured as no gain — within the counter's spread —
  and were dropped). `integerLex` is `isIntegerLex` plus
  the value of a short integer (at most 18 digits, always within int64),
  which `checkPrimitiveLexical` range-checks without `strconv.ParseInt`;
  a longer one is parsed as before (`TestIntegerLexMatchesParseInt`).
  `dateLexicalFast` (datelex.go) decides the plain xs:date and
  xs:dateTime shapes (four-digit year, whole seconds, "Z" or no
  timezone) in `checkPrimitiveLexical` before xpath's general parser;
  its verdict must stay `xpath.CheckDateTimeLexical`'s
  (`TestDateLexicalFastMatchesXPath` compares them over every month, day
  and time field value), so a change to xpath's `buildTime` rules
  (`daysInMonth`, hour 24, year 0000) is mirrored there or makes it
  decline. `validateChildrenIn` calls `validateElementAgainstIn` directly and
  stamps the location itself (the wrapper `validateElementAgainst` is for
  the other callers); the two must stay the same.
  In the tokenizer, `getcFast` is `mustgetc`'s inlined common case: a site
  that uses it falls back to `mustgetc` when it reports false, so every
  error and position stays encoding/xml's. The tokenizer keeps the
  document's line count as it scans: `nl` is the number of line feeds in
  `s[:pos]` and `ls` the offset after the last one, and the parser reads
  both BEFORE `next` for a token's line and column (there is no second
  pass over the source; an error's position is `lineColAt`, from
  scratch). Every path that consumes a byte keeps them: in scanText's
  byte classes a line feed is 4 (6 in a quoted value, where it also needs
  the character check; 2 = needs the check, 1 = stops the fast path), the
  fast loop clears an ordinary byte with one test and OR-gathers the rare
  classes into `seen` (`check` is read from it after the loop, never set
  under a branch inside it — that spilled it to the stack), `space()`
  counts what it skips, and a comment, PI or directive is counted whole
  (`countLines`). Whatever seeks the tokenizer back must restore them
  with the position (the lazy attribute-normalization restart in
  parseDecoded, the stream reader's retry; `fill` starts them afresh per
  window, `lineBase` carries the rest). `scanTextFast`/`scanQuotedFast`,
  inlined in `next`, take a run of class-0 bytes up to the `<` or the
  closing quote as the complete token (raw, no check, no line feed) and
  leave EVERYTHING else to `scanText` with nothing consumed; a new byte
  class or a new side effect of scanText must be mirrored there or stay
  out of class 0. `readName` classes a byte with `nameClass` (not a name
  byte, ordinary, colon, non-ASCII) and records the one colon's offset in
  `colon` (-1 none, -2 several) for `nsname`'s split; `nameASCII` comes
  from the same look, and the first byte's class says whether it may
  start a name (`nameBad`, nsname's verdict on an all-ASCII name:
  `nameOrdinary` and `nameNoStart` are numbered first so the loop clears
  both with `c > nameNoStart`). `nsname` stores every name it reads as
  the written substring in `rawName`, `next` keeps the element's across
  the attribute names, and the readers' frames hold THAT for the end-tag
  check (one comparison: equal written names are equal splits; the stream
  reader interns a prefixed one, an unprefixed one IS the interned local
  part). `nsname` has readName's scan written out with the verdicts as
  locals (`readName` itself serves `nameStr` and the DTD scanner): the
  two scans must stay the same, byte class for byte class. `tz.attrNS`
  says whether a start tag's attribute is named `xmlns` or `xmlns:p`
  (decided by `next` per attribute, and by `attlist.apply` for what a DTD
  supplies); both readers run their pass over the attributes for
  declarations only with it. After an attribute's name, `next` takes an adjacent `=` and
  quote in one look; anything else goes through `space`/`getcFast`/
  `mustgetc` as before, so every error and position stays encoding/xml's.
  `ownTokens` checks the line count against a from-scratch count, and
  `rawName` against the split name, after every token of the suites.
  `parseDecoded`'s state (slabs, children stack, frames, pending run)
  stays under its closures, address-taken stack variables: as SSA locals
  the twenty live words spilled at every merge of the token loop (4.5 %
  MORE on a parse, round 17B-2) — do not retry that shape; and one more
  value live across that loop costs spills too (the xsi flag lives on the
  document node, set first and cleared by a binding). `Node.flags` is the
  byte in the padding after `Kind` (a field of its own moves every node
  up a class): `nodeFlagNoXSI`, set only by the parser on a document node
  whose source binds nothing to `XSINS`, read by `BindsNoXSI()`; the
  validator takes it as the answer of `hintBelow` (`noXSIBelow`) and of
  the per-element xsi:type/xsi:nil scan (`Schema.noXSI`, set per call on
  Validate's path only; false says nothing). The streaming reader tests
  `tz.entity != nil` before `countAttrs`/`countText`. Both readers share
  whitespace-only text runs through a table plus the run last seen of each
  length (`wsIntern` in the parser, `wsRuns`/`wsByLen` in the stream
  reader); the per-length entry holds only a string the table holds (or,
  past the stream reader's bound, the run itself as before), never a
  window substring the table does not. The validator caches a simple type's
  primitive and effective whitespace (`cacheOK`/`primCache`/`wsCache`) in
  `cacheSimpleTypes`, the last step of `compile`, and nowhere else: the
  walks fall back for a type the pass did not reach, and a type built after
  compile (bridge.go's built-in references) is never cached. The same pass
  records `noFacets` (the facet set constrains nothing), `yearZero` (the
  primitive is one the XSD 1.0 year-zero / +INF rule looks at) and
  `wsKind` (the whiteSpace mode as a constant); every reader of these
  tests `cacheOK` first. In the tokenizer, a tab or line feed in an
  attribute value is a class-2 byte (dq/sqClass), so `scanText` reports
  `check` for a value holding one, and under `normAttr`, which both readers set, a literal tab, LF or CR in a
  quoted attribute value becomes one space (XML 1.0 §3.3.3; a character
  reference stays what it names; the LF is counted as a line break). The
  values built so live in `arena` (strings.Builder chunks grown once, never
  beyond, so the strings cut from them stay valid). `TestAttrNormMatchesReference`/`…OnSuites` compare it with the
  source normalized beforehand. The flag is off for every comparison with
  encoding/xml (which normalizes nothing). The class tables (`dqClassNorm`/`sqClassNorm`,
  tab and LF class 1) are chosen per attribute in `next`: chosen once
  per tag they were two pointers live across the attribute loop, and the
  spills cost more (round 19B). An empty element `<x/>` is complete at
  its start token: the parser clears `tz.needClose` and takes the end
  token itself (no frame pushed; the depth check is the push's), and the
  stream reader does not push it, priming its exit event instead
  (`primed` is a two-slot stack, since the constructor's first event may
  sit above an empty root's exit; `SkipSubtree` drops a primed empty
  element instead of reading to its end tag, and checks what it passes over like any other
  content) — the tokenizer's own token
  stream still has the end tag, which `FuzzTokenizer` and the suites
  compare with encoding/xml. Both readers read a token from the tokenizer's own
  fields (`tz.name`, `tz.attrs`), which hold until its next call; nothing
  may call `next` while a token is still being consumed. The
  strings the stream reader keeps (`nameIntern`) are copies, never window
  substrings. `normalizeIDAttr` is an inlinable test
  that hands the rare case to `normalizeIDValue`; keep its cost under the
  inlining budget (check `-gcflags=-m`).
- **Optional features are per stylesheet** (`internal/xslt/features.go`,
  `engine.Features{SchemaAware, BackwardsCompatible, StrictStreaming}` on
  `Request`): `xslt.CompileWith(…, CompileOptions{Features})` stores them on
  the `Stylesheet` (`ss.feat`) and the compiler (`c.feat`); code holding only
  a stylesheet node uses `featuresAt(el)`, which looks the module's root up in
  `featureRegistry`. Every module root is registered as it is parsed
  (compileModule, loader, staticdecl). Both that registry and `schemaRegistry`
  are keyed by weak pointers with a cleanup (`weakStore`), so discarded
  stylesheets are collected (`TestRegistriesReleaseStylesheets`). The old
  setters (`SetSchemaAware`/`SetBackwardsCompatible`/`SetEnforceStreamability`/
  `SetStreamingClaim`) are now only the DEFAULTS for a compile given no
  Features — that is how the harness claims them, so its numbers are
  unchanged by construction. Never read a feature from a global again.
- **Local file reads are confined, per request** (`internal/fsaccess`,
  `engine.Security{AllowedDirs, AllowAllFiles}`, also on `ValidateRequest`
  and `xsd.Request`): the public facades build a `*fsaccess.Guard` rooted at
  BaseDir (`engine.FileGuard`; no BaseDir = no file reads) and thread it
  through EVERY read — `xslt.CompileFromFS` → `compiler.files`/
  `Stylesheet.files` (import/include, import-schema, use-when, parameter
  documents, fn:transform), `Entry.Files` → `fileResolver.files`,
  `xmltree.Parse…FS` (external DTD subsets/entities), `xsd.CompileFS` →
  `Schema.files` (xs:include/import/redefine/override, xsi:schemaLocation).
  Symlinks are resolved before the check. A NIL guard means no check — that
  is what the internal packages get when called directly, so the conformance
  harnesses and package tests are unaffected by construction. New file reads
  must go through the guard (`files.ReadFile`, never bare `os.ReadFile`);
  host-supplied paths (`PackageSource`, `SchemaSource`, `Entry.SourceSchemas`)
  are trusted configuration and stay unguarded. Tests:
  `engine/filesecurity_test.go`, each with an allowed control.
- **A file system of the host's** (`Security.FileSystem`, an `fs.FS`; internal/fsaccess/virtual.go):
  the Guard reads from it instead of the disk, so a new read of a file goes through the Guard
  (`ReadFile`, `ReadText`, `Open`, `ReadDir`; `ReadHost` for a file the host named itself), and
  nothing else may ask the disk, not even os.Stat. Its root is "/"; paths are `fsaccess.Place`'s,
  which every facade applies to BaseDir and the URIs of its request before anything else
  (`VirtualDir`, `place`; a new field that holds a path does too), so that the rest of the engine
  sees absolute paths like those of the disk. Whatever is kept between runs by the stamps of files
  (nestedsheets.go, keptdocs.go, `pkgIdentity`, catalogs) is not kept when `Guard.Virtual()`. A
  Guard is copied as a whole (`n := *g`), never field by field. `engine/filesystem_test.go`.
- **fn:parse-xml reads no external DTD or entity** unless `Security.AllowParseXMLEntities`
  (`Guard.WithTextEntities`; `xpath.TextParser`, an optional extension of the resolver, called
  only for a text with a DOCTYPE): then relative to the static base URI, through the Guard.
  The QT3 harness allows it (parse-xml-010). `TestParseXMLEntities`.
- **XML catalogs** (`internal/catalog`, `Security.Catalogs`, `--catalog`): the Guard carries
  the catalogs (`WithCatalog`), so a place that turns a reference into a file or a network
  request asks `files.Locate(ref)` first (`LocateExternal` for a DTD or entity), before
  `IsRemote`/`IsNetworkURI` and `fileuri.Join`; it gives a file URI, or `ref` as it was. What the
  entries lead to joins the roots of the Guard; everything else is refused as before. Without
  a BaseDir only what a catalog names is read (`dtdReader.path`). `Load` keeps a set while its
  files are unchanged. Tests: internal/catalog, `TestCatalogs` (engine): every way in.
- **Network access is opt-in, per request** (`internal/netfetch`,
  `engine.Security{AllowNetwork, AllowedHosts}` on `Request`/
  `TransformRequest`/`XPathRequest`). Off, an http(s) URI is an unavailable
  resource and is never looked up on disk. On, the run's `Fetcher` caches
  every answer (F&O stability), checks redirects against the host list, caps
  size/time, refuses URL credentials, decodes text by the HTTP charset first
  (F&O "external encoding information"), and parses a remote document with
  an EMPTY base dir — every external DTD/entity read in `xmltree` is skipped
  then, so a remote DOCTYPE cannot read local files (tested with a positive
  control in `engine/network_test.go`). Modules, schema documents and hints of an
  instance are read through the file guard, which holds the Fetcher
  (`Guard.WithNetwork`, set by `engine.FileGuard`): `Guard.Resolve(dir, ref)` says what a
  reference denotes (a URI if the document is from the network, a file if a catalog has
  one), `ReadFile`/`ReadText` fetch it, and a path that may be a URI goes through
  `fileuri.Dir`/`Abs`/`Clean`, never those of filepath. What outlives a call (a compiled
  Stylesheet or Schema) keeps `Guard.Fresh()`, without the answers of the call. Reads at
  run time go through the guard of the RUN (`fileResolver.files`), not the compile's.
  `engine/network_modules_test.go`. The harnesses go online only with
  `XSLT30_NETWORK=1` / `QT3_NETWORK=1`; the floors are measured offline.
- **Third-party licenses have ONE source**: the dependency manifests
  (`go list -deps` per release target for both modules, the production tree of
  `desktop/frontend/package-lock.json`) plus the hand-kept
  `licenses/extra.json` for what no manifest knows (the project, the Go
  standard library, embedded data such as the Unicode UCD behind
  `regex_blocks_ucd.go`, the Sun notice on functions of Go's `math`
  package, the Inter font). `go run ./scripts/licenses` regenerates
  `licenses/{go,npm,project}`, `licenses_gen.go` (the Licenses view's
  list), `NOTICE`, `THIRD-PARTY-LICENSES.md` (a release attachment),
  `desktop/LICENSE` and the license beside the font; never edit those by hand.
  CI's `licenses` job (`-check`) fails on an undocumented dependency, an
  unrecognised or unlisted license, or stale outputs. After any dependency
  change run it and commit the result; a new data source or bundled asset
  goes into `extra.json` (README in `licenses/`).

- **EXSLT** (internal/xslt/exslt.go): `exsl:node-set` and `exsl:document` only, by the
  definitions of exslt.org. `hostExtension` is THE list of extension functions: static
  check, `function-available`, `f#1`, function-lookup and the call (after the functions of
  the stylesheet) ask it. `exsl:document` is compiled by `rdCompile`, only where its
  namespace is one of extension elements; what looks for xsl:result-document in the text of
  a stylesheet (`chunkableNever`) must know it. `TestExslt…`.
- **Other languages and calendars** (internal/cldr, internal/calendar; F&O 3.1 §9.8.4.8). The
  data are the CLDR's: `go run ./scripts/cldrdata DIR` makes `internal/cldr/data.txt.gz` from
  its npm packages (version in `licenses/extra.json`: change both), read at the first use
  only. `cldr.For(lang)` has names, `Spell` and `OrdinalMarks` the numbers, by an interpreter of
  the CLDR's rules for whole numbers (rbnf.go). Everything reaches it through `dtLocal`
  (fn_format_local.go), which is nil for English and AD, `SpellNumber` and `MarkOrdinal`.
  German, French and Italian words, and German names, are our own (`TestWordsMatchCLDR`). `usedLang` is set
  where English is WRITTEN for want of the language. A calendar is a `system` in calendar.go: the
  day on which a month begins; `TestDaysFollow` walks all of them. The collation parameter
  `reorder` (collreorder.go) compares the primary weights of x/text by the group they belong to,
  found out once per language.
- **XInclude** (internal/xmltree/xinclude.go, `Security.AllowXInclude`, `Guard.WithXInclude`;
  off by default): `Include` runs on a parsed tree, and a new place that parses a DOCUMENT
  calls it right after parsing, before white space is stripped or anything validated; not for
  stylesheets, schemas and texts of fn:parse-xml. Every inclusion is a parse of its own, for
  its nodes become part of the tree; `place` keeps base URI, language and namespaces
  (§4.5), `charge` bounds the size. What is fatal and what a resource error (fallback) is
  says §4; an existing xml:base is replaced (§4.5.5), against base-uri-052. `fileResolver`
  does not stream then, and `keptKey` has the switch. `TestXInclude…` (xmltree, engine).

- **Nothing may overflow the Go stack** (a fatal error no recover() catches —
  one crafted input would kill a whole service). Recursion is bounded at
  every level: `xmltree.MaxDepth` (10,000 element levels, both readers),
  `maxParseDepth` (5,000 nested ExprSingle in the XPath parser),
  `maxCallDepth` (10,000 inline-function calls; the counter travels with the
  function value, `Context.calls`), and the XSLT engine's per-run `budget`
  (`Limits` — MaxSteps 20 M, MaxDepth 10,000, the depth lower only), which nested
  `fn:transform` runs SHARE. All limit errors are XPDY0130 (not XTDE0040,
  which means "no such initial template"). `engine/limits_test.go`'s
  The regex backtracker keeps a stack of its own, bounded in steps and size.
  `TestNoStackOverflow` pins the crash inputs. A new recursive walk over
  input-controlled structure needs the same treatment.
  Entity expansion is bounded the same way: `expansionLimit` (8 × the
  input, at least 16 MiB) caps what the entities of a document give, parameter entities included, through
  ONE budget (`expansion.add`, dtd.go), and, in `StreamReader`, the text the
  decoder produces (`countText`). Every check runs BEFORE
  the string is built (a check after building let 699 bytes allocate 5 GB —
  GHSA-6xxr-4cc9-4m89); `StreamReader` leaves values over 24 bytes to the
  full parser, since encoding/xml builds a whole text run before it can
  count. `TestEntityExpansionIsBounded` pins billion-laughs shapes,
  `TestEntityExpansionAllocationIsBounded` the bytes allocated.
- **Cancellation**: `TransformContext`/`TransformToContext`/
  `Stylesheet.TransformContext`/`EvalXPathContext`/`ValidateContext`. The
  run's `budget` holds the ctx (whose end sets `budget.canceled`, by context.AfterFunc: an
  atomic flag looked at in every step; `release` ends that) and hands XPath an
  `Interrupt` hook (set on the main eval context in `transform.go`); XPath
  polls it in for/some/every/`!`/predicate loops, range building and inline
  calls (`Context.derive` hands it on). XSD polls per element
  (`validateAgainstType`) and leaves by `panic(canceled{…})`, so the
  collector never books a cancellation as a validation error.
  `Limits.MaxOutputBytes` is checked in the facade (`limitWriter` for
  TransformTo). Profiling (website/performance.md): on darwin, pprof books
  kernel time to whichever syscall a thread enters next, so its large
  `runtime.madvise` share (~35%) was mostly a misattribution — timed
  directly, madvise is ~13 ms a run. Profile with macOS `sample` (per-thread
  stacks) and decide by A/B wall/CPU time in alternating processes; GC
  (scanning pointer-heavy small objects) is now the largest real share.
- **Reused scratch contexts** (the per-item loops of `applyPredicateOrdered`,
  `applyPredicateToItems`, `evalSimpleMap`, `evalFor` and a postfix path
  step, the `xsl:key` walk, `matchingTemplates`' pool, `evalWith`'s
  `evalPool`) are overwritten per use. Any code that keeps a `*xpath.Context` beyond the
  evaluation (an inline function, function-lookup, a named function
  reference, partial application, function coercion) must call
  `ctx.capture()` — never set the flag directly: it also tells the host's
  VarResolver (`CaptureListener`, the XSLT `evalEnv`), since a context derived
  inside for/let/predicates still resolves through it. A reuser checks
  `Captured()`/`env.captured` and takes a fresh pair; `evalWith`'s scope
  snapshot is taken at that moment (`ContextCaptured`), not per evaluation.
  That snapshot is a COPY: `eng.scopes` is a stack whose backing array a
  callee shares (`callerScopes[len:]`), so nothing may keep a slice of it
  or read beyond its live length. Its frames (`*scopeFrame`, a short slice
  of bindings with a map index past eight) are shared by pointer between
  the live stack and that snapshot, so a frame is only ever appended to or
  rebound in place, never replaced by a copy. `evalFor` reuses its context
  copy but makes a fresh `localScope` per item: contexts derived inside the
  body share the scope by pointer, so a binding is never overwritten. The
  parser carves nodes from slabs and collects children on a shared stack
  (`parseRaw`), so nothing may read `Children` of an open element while
  parsing. The scope stack of a call chain (`calleeScopes`/`leaveScopes`)
  and a function call's frame (`recycleFrame`) are reused across calls:
  a frame is recycled only when `eng.captureGen` has not moved since the
  call began — `ContextCaptured`, the one place a snapshot of `eng.scopes`
  is taken, increments it — so any new code that keeps a `*scopeFrame` or a
  copy of `eng.scopes` beyond the call must go through `ContextCaptured`.
  An `xsl:iterate` iteration recycles its frame like a function call
  (`recycleFrame` under the same `captureGen` rule), and `itrNext` is a
  pointer (boxed without allocating; `isControlSignal` and `sameErr` see
  a comparable type) holding up to two values itself.
  `sortNodes` leaves a key's value nil when the key is one unannotated node
  (`xpath.NodeAtomizesUntyped`) or empty; `compareAtomicKey` reads values
  only for a column of date/time/duration keys, which such a key rules out.
- **A node set handed out may be reused as a buffer.** `execApplyTemplates`
  keeps its static-select result slices in `eng.selBufs` and refills them
  (`static[:0]`), and `normalize`/`dedupByIdentity` rewrite a set in place,
  so a node set the engine stores for later (an `xsl:key` index entry
  list) must never reach a writer. `key()`'s common lookup (one value, no
  scope) hands out the index's entry list ITSELF with its capacity cut
  (`xpath.NodeSet(lst[:n:n])`: an append copies), since round 16A: every
  index list was shadow-copied and compared at the end of every run of
  the XSLT30 suite, default and combined modes, and nothing wrote one
  (round 11A's corruption came from a writer since removed) — so a NEW
  in-place writer of a node set it did not build (a sort, an `ns[:0]`
  filter) is forbidden; copy first. The other lookups copy as before.
- **A path's node set travels unboxed where only its nodes are read.**
  `evalPathNodes` (eval.go) is the path evaluator; `evalPathCounted` adds
  evalExpr's nesting count, `evalNodes(e)` the type test, and
  `Parsed.EvalNodes`/`engine.evalNodes` the host side. The second result
  (`v Object`) is non-nil ONLY when the last step is a postfix step whose
  items are not all nodes — then `v` is the value evalExpr would return and
  the set is nil; every consumer checks `v == nil` before reading the set.
  The consumers (predicates, comparison operands, built-in arguments,
  xsl:for-each/apply-templates selects, xsl:if/when tests, value-of, AVTs,
  xsl:key use) take exactly the branch the boxed value took — a node set's
  EBV is `nodeSetEBV` (carrier nodes unwrapped as in `itemAt`), its
  atomization `atomizeNodes`/`atomizeOneNodes` — so a change to
  `EffectiveBoolErr`/`Atomize`/`atomizeOne`/`joinSeq` must be mirrored in
  its node-set twin. Those twins are deliberately written out, not shared
  through a helper: every extra call frame on these paths showed up in the
  instruction counts (snap1 of round 12A: +1.7 % on the string workload).
- **Built-in call plans are per `FuncCall` node** (`fnPlan`, functions.go):
  `plan` (atomic.Uint32), `sig` and `form` are decided once from the
  catalogue and the argument expressions, and cached only for a call with
  NO prefix — an `fn` prefix may be bound to the XML Schema namespace by
  the context, so such a call is planned afresh each time. A call that can
  do nothing of this costs one load (`plan == planDecided`). The fused
  argument conversion (`argSpec.convertNodes`) is `convert`'s one-item
  branch for a node set: keep the two in step, and keep it falling back
  (boxing the set) on anything it does not handle, so `convert` reports
  every error as before. `fusedSetFunc` answers count/exists/empty/boolean/
  not from the set with the implementations' own result values.
- **`Context.ArgStack` is LIFO and only for `argStackSafe` built-ins.** The
  XSLT evaluation scratch owns one (`evalScratch.args`); every derived
  context shares the pointer (`Context.derive`). A listed function's implementation must
  read its `a []Object` during the call only: never return `Sequence(a)`,
  wrap `a` in an array/map, keep a sub-slice, or close over it; add a name
  only after reading the implementation AND the helpers it hands `a` to
  (`convert` copies the slice before changing a value, so a converted
  argument is heap-allocated anyway). Every return path of `evalFunc` pops
  what it pushed; a context without a stack (XSD assertions, a bare
  `Context`) allocates as before.
- `itrNext` (xsl:next-iteration) carries `keys`/`vals` slices aligned to the
  instruction's with-params (`itrNext.value`), not a map; it is still an
  uncomparable error value (see `sameErr`).
- **White space is XML's four characters** (issue 62): space, tab, CR, LF —
  for whitespace text nodes and xsl:strip-space, fn:normalize-space, casts and
  the whiteSpace facet, element-only and empty content, and every list or name
  read from a stylesheet or schema. Use `xmltree.TrimSpace`/`Fields`/`IsSpace`
  (space.go), never `strings.TrimSpace`, `strings.Fields` or
  `unicode.IsSpace`, which also take a no-break space, NEL, the em space and
  the ideographic space: `xsl:strip-space` deleted such text.
  `TestOnlyXMLWhiteSpace` (internal/xsd, internal/xslt), `TestSpaceIsXMLs`.
- **White space is content where XSD speaks of "character children"**
  (`elementHasContent`, both versions; XSD 1.0 and 1.1 agree): a default or
  fixed value applies only to an element with no element and no character
  children (cvc-elt 5.1), so `<f> </f>` keeps its space; a nilled element and
  EMPTY content admit none either (the suite never asks 1.0 to tolerate it).
  Under `fixed`, simple content is compared by value, mixed content as
  written (5.2.2.2.1, no normalization), element-only content (by xsi:type)
  not at all. Whether an element-only model is the empty {content type} is
  said by how it is WRITTEN (`Schema.emptyContentType`, §3.4.2:
  `particle.ref` marks an `xs:group ref`, which never is), not by what it
  matches; `isEmptyParticle` is not that test.
  `TestValueConstraintWhiteSpace`, `TestEmptyContentWhiteSpace`.
- **A value constraint and the type that governs the element**: 5.1.1 (valid
  default) is asked only of a type given by xsi:type, not of a type
  alternative, and only when the constraint supplies the content
  (`validDefaultFor`; the value is tested as the declared type normalized it,
  `constraintText`); 5.2.2.1 (no element children under `fixed`) of every
  type. Under XSD 1.1 the supplied text is kept in `Schema.suppliedText`
  while an element with assertions is open: `$value` reads it, and
  `assertTree` makes it a text node (XDM §6.2.4) and moves the order of every
  node after it up by one (`assertCopier.shift`), since XPath relies on
  orders being distinct. Mixed content gets none: XDM leaves that open.
  `TestValueConstraintInstanceType`, `TestFixedElementChildren`,
  `TestAssertSuppliedContent`.
- **Results must not depend on the platform.** The nightly job runs on
  linux/amd64, the maintainer's Mac is darwin/arm64, and two classes of
  difference have bitten: converting a NaN/huge float64 to int is
  implementation-defined (0 on arm64, MinInt64 on amd64 — `fnSubstring`
  clamps as float first), and `math.Exp` is assembly on amd64 whose result
  depends on CPU FMA support, while arm64 fuses `a*b+c` (so the functions of
  math: are our own, `internal/xpath/mathfn.go`, with products wrapped in
  `float64()` against fusing: never call math.Sin, math.Log, math.Pow … for a
  result). An int has 32 bits on some platforms: CI builds for 386
  (`GOARCH=386 go vet ./...`), and the tests run there too, so a number that may
  be large is an int64 until it is known to fit (`farPosition`, `maxPageArith`).
  Check a numeric change with a `GOARCH=amd64` build too (runs under
  Rosetta, which lacks FMA — the worst case).
- `cmd/go-xslt` is the CLI (`transform|validate|xpath|version`) in the
  LIBRARY module; it may read the directories of the files on its command
  line, more only via `-allow-*` flags. Flags are uniform across commands:
  `-s/--stylesheet`, `-x/--schema`, the document is always the last argument.
  `transform` sets `SourceURI` to the absolute source path (not for stdin), so
  document-uri(/) is the source file while `BaseDir` is the stylesheet's
  directory.
  `.github/workflows/conformance.yml` runs `scripts/conformance.sh --strict`
  nightly (fails on any number differing from the published one). `scripts/bench/main.go` benchmarks it
  against xsltproc/xmllint (`go run scripts/bench/main.go`).
  `go run ./scripts/perfab -a origin/main -b .` is the global A/B check every
  performance change must pass: 29 workloads (`scripts/perfab/workloads/`,
  inputs from `scripts/internal/gendata`) on two builds, alternating, with a
  PASS only if no workload is slower, bigger or different (README there).
  On a noisy machine `-ir` judges instructions executed (cachegrind,
  deterministic to 0.1 %) instead of time; the allocation columns are
  deterministic in every mode.
- **Tests are deterministic — no verdict may depend on wall-clock time or on how
  busy the machine is.** No per-case timeouts in the harnesses (a case that
  cannot finish is stopped by the engine's counted budgets — instruction steps,
  recursion depth — and a true hang by `go test -timeout`, loudly); no heap
  sampling on a timer. The memory-bound tests read the LIVE heap (forced GC) at
  fixed points of the run via `stepProbe` (`internal/xslt/probe.go`: every N
  executed instructions), so a bounded run reads the same on a loaded CI runner
  and an idle laptop. Verified: three combined-conformance runs started at once
  under a load average of ~60 gave identical fail lists.

- The Windows build must be `CGO_ENABLED=0` with `-ldflags "-H=windowsgui"`
  (the Makefile does this). macOS build is native CGo (webkit).
- `react-resizable-panels` is pinned to **v2** (v4 renamed the API).
- XPath name tests with no prefix match the **no-namespace** (XPath 1.0 rule);
  prefixes resolve via the stylesheet element's in-scope namespaces.
- Template bodies must be compiled from `childNodesForBody(el)` (text + elements
  minus leading params), **not** `elementChildren` — text nodes matter.
- Value model (`xpath/value.go`): `Object` is an XDM value — `Sequence` of
  items (nodes, typed `*Atomic`, maps, arrays, functions); `NodeSet` is the
  node-only form. Plain Go `string`/`float64`/`bool` still occur as untyped
  results of fast paths and the 1.0 conversion functions — `Items()`
  normalizes everything, so new code should work on items. A bare
  `*xmltree.Node` is an Object too: `evalFunc` hands a string parameter
  (`argSpec.stringy`) its one plain node that way, so `ToString`/`ToBool`/
  `ToNumber`, `Items`, `Atomize` and the item helpers read it as a one-node
  set, and a built-in that tests its argument for a `NodeSet` must take the
  node as well (`fnStringJoin`, XSLT's `key()`).
- **A one-step path's node set may live in a scratch array.**
  `evalStepScratch` (eval.go) evaluates a predicate-free `child::`/
  `attribute::` step with nothing to resolve (`unionStep`'s shape) into an
  array the reader hands it — the ArgStack's `nodes` for the evaluator's
  own readers (a fused built-in argument, `FuncCall.scratch` decides which;
  fn:string's and an xs: constructor's one argument, passed as the bare
  node, `bareArgCall`; count/exists/empty/boolean/not; a path predicate's
  existence test; a comparison operand, the left one only when the right is
  a literal), and
  `engine.pathBuf` for the instructions (`Parsed.EvalNodesInto` behind
  `eng.evalNodesScratch`: xsl:value-of, AVTs, xsl:if/when tests, a key's
  use, a sort key). The step evaluates nothing, so nothing can run between
  building and reading the set; a reader that passes the set on or stores
  it (a sort key for `sortKeyValue`, an argument passed as a set) takes
  `NodeSet.Detach` first. A new reader must consume the set before its next
  evaluation; a result that may alias the array is never returned to a
  caller. An empty result is an empty non-nil set, where the path gives nil.
  The engine struct is 1,024 bytes, the end of its size class
  (`TestEngineSizeStaysInItsAllocatorClass`): a per-run scratch goes into
  an existing field's struct, not a new field (`eng.scratch`, a map of
  instruction state, holds xsl:number's sibling-index memo `numSibCache`).
  **A path of several steps builds its sets in lent arrays** (`evalPathInto`):
  the sets of the steps another step follows live in two arrays taken from
  `ArgStack.nodeBufs` in turns (`takeNodes`/`giveNodes`; a predicate or
  postfix step evaluated meanwhile takes others, so a set being read is
  never written over; an array over `maxNodeBuf` is never kept), a direct
  step's nodes (`directStep`: no predicates, a forward axis other than
  namespace, no pattern top) are appended straight into the one being built
  (`appendStep`), and the last step's set either goes to the reader's own
  array (`dst`, the one-step scratch's readers extended through
  `scratchPath`: the rule above applies unchanged, nothing evaluates while
  the last step is built) or leaves as one copy of its final size. A set
  that outgrew the pool's bound is returned as the path's own (`inBuf`
  false), never kept as the scratch. A single-node step evalStep builds a
  set of its own for is taken as it is, uncopied, as before.
  **A for or quantified loop rebinds one `localScope` in place** while
  `ArgStack.captures` — bumped by every `capture()` of a context sharing
  the stack — has not moved during the body: a function item made there
  holds a context whose chain of bindings has the scope. Every derived
  context carries the ArgStack pointer, which is what makes the count
  complete; the one literal without it (pattern.go's `PatternTop` context)
  is only ever made by the host for pattern matching, whose contexts chain
  no XPath bindings. The per-item loops lend their scratch contexts from
  `ArgStack.ctxs` (`scratchCtx`/`giveCtx`: given back cleared, a captured
  one left to the collector).
  **`generate-id(A) = generate-id(B)`** (also `!=`, `eq`, `ne`; unprefixed
  calls of at most one argument) is marked by the parser
  (`CompareExpr.genID`) and answered from the nodes (`generateIDComparison`):
  an id is the root, the order and a namespace node's prefix, so a change
  to `fnGenerateID`'s format must keep `sameGenerateID` its equal; anything
  unusual (a default collation, a non-node, several nodes outside BC10, no
  context node) falls through to the comparison as written, so errors stay
  the functions' own. `TestGenerateIDComparisonMatchesStrings` checks the
  two agree.
  **group-by files its groups in two maps by class** (`fegIndex.buckets`:
  numeric, string-family; `xpath.GroupingBucketClass`): under the codepoint
  collation every string-family value of one bucket is the same grouping
  key as every other, so a key that is one plain node (`evalNodesScratch`,
  `NodeAtomizesUntyped`) takes the first group of its string's bucket
  (`firstString`) without an atom; a group is filed under class and key of `dvBucketClass`.
  `plainStringArg` (string arguments), `castLexical` (a plain node cast to a
  numeric or date/time type: the lexical branches of CastTo, factored as
  `decimalFromLexical`/`integerFromLexical`/`doubleFromLexical`/
  `dateTimeFromLexical`), `arithOperand`'s `*Atomic` case and the map
  lookups' `*Atomic`/`string` keys skip the intermediate `toAtomic` atom:
  each must give exactly what the atom's path gives (a plain node atomizes
  to the xs:untypedAtomic of `StringValue()`; a plain string's map key is
  `mkey{'s', s}`). `map:put`'s key still goes through `Atomize`: the stored
  key item must be an `*Atomic`.
- **An xs:integer has two forms** (`xpath/integer.go`), like a decimal:
  compact — `i == nil`, the int64 in the bits of `f` — or exact, a
  `*big.Int` in `i`, built only for a value outside int64. Read an integer
  through `intFast()` on the hot paths and `bigInt()` elsewhere (a's own
  big.Int for the exact form, never to be changed; `intCopy()` for one of
  the caller's own), never `a.i` directly; every int64 operation checks its
  overflow and falls back to big.Int (`integerArithFast`, `addInt64`…), and
  `intDivFast` gives the compact decimal of a terminating quotient exactly
  as `NewDecimal` of the Rat would (`TestCompactIntegerMatchesBig` checks
  every operator pairwise over the int64 boundaries). Decimal `div`, `idiv`
  and `mod` (`decDiv`: `intDivRaw` scaled by the scales' difference;
  `decIdiv`/`decMod`: the aligned mantissas' truncated quotient and
  remainder), `sum` (`decAddRaw`, a running int64, normalized once) and
  `avg` stay compact the same way, every path falling back to the Rat;
  `TestCompactDecimalMatchesRat` checks them pairwise too.
- **An xs:decimal has two forms** (`xpath/decimal.go`): compact — `d == nil`,
  the int64 mantissa in the bits of `f`, the scale in `ds`, normalized — or
  exact, a `*big.Rat` in `d`. Read a decimal through `decFast()` on the hot
  paths and `rat()` everywhere else (it allocates a Rat for a compact value);
  never `a.d` directly, and never add a field to `Atomic` (64 bytes, pinned
  by `TestAtomicSize`). `NewDecimal` brings a Rat whose value fits back to
  the compact form, so any new fast path must give the same result as the
  Rat path to the bit (`TestCompactDecimalMatchesRat`); `Float()` of a
  compact value is one IEEE division, correctly rounded like `Rat.Float64`.
  `fn:round` of an exact decimal (a non-terminating quotient) rounds in
  big.Int (`ratRoundScaledDec`, `pow10big`) and builds the compact result
  directly; `TestRatRoundScaledDecMatchesRat` checks it against
  `ratRoundScaled` at every precision, and a refusal (`ok` false) always
  falls back to the Rat path, so a new shape handled there must keep the
  two equal.
- **Maps and arrays share structure** (`xpath/map.go`, `Array.Append` in
  `xpath/types.go`): a `*Map` is a persistent hash trie and `map:put` is
  `Map.With`, which freezes its source; `Map.Put` changes a map IN PLACE
  and is only for builders before the map is handed out (it edits only trie
  nodes that map made itself, so a frozen map's nodes never change). Keep
  that split — never `Put` into a map you did not just create. Arrays from
  `Append` share one backing array, so `Members()` is capped at its length
  and nothing may write into a member slice. Iterate with `Map.Range`
  (`Keys()` builds a new slice); iteration order is the insertion-order
  slot list, never the hash. A branch node and its slots are ONE
  allocation (`newHnode`: `hnode2`…`hnode32`, the slots in an array behind
  the node, sized by their count plus the insertion that usually follows);
  `editable`, a new leaf and a split all go through it, and a `kids` slice
  that outgrows its array moves to the heap as any slice would — never
  write a slot past `len(kids)` except through append/`slices.Insert`.
  A key's canonical form is `mkey{cat, s}`
  (`types.go`'s `mapKey`: category byte plus value string, hashed
  together), not a prefixed string — `KeyString` (xsl:key) is a separate,
  deliberately different canonical form. A parsed `SeqType` is shared too
  (`declaredType` caches @as parses for every goroutine; xslt's `coerceAs`
  skips the context for types that need none): never modify one after
  parsing.
- **The XPath lexer's token slice is pooled** (`tokPool`, lexer.go): `lex`
  returns a `*[]token` that the caller gives back with `releaseTokens`
  once its parse is done (a `defer` at every lex site; the pattern
  parser's per-alternative body is `parsePatternAlt` so that defer is
  open-coded, not one per loop iteration). Nothing may read a token after
  the release, and nothing the parser builds may point into the token
  slice — AST texts are substrings of the source. Lexing into an array on
  the parser's stack was tried and does not work: the parser's methods
  store token text through `p`, and escape analysis is not
  field-sensitive, so the array moved to the heap.
- **`matchesSeqType` tests a node set against a kind-and-name test by kind
  and expanded name alone** (`plainKind`/`plainKindTest`, seqtype.go:
  node(), element(N|*), attribute(N|*) with no type name, schema component
  or `TypedElem`, the prefix resolved and the default element namespace
  read once per set); its answer must stay `matchesItemType`'s for every
  node (`TestPlainKindMatchesGeneral`), so a `NodeTest` field that changes
  what those tests match must be added to `plainKind`'s conditions, or
  make it decline. `aggregate` (sum/avg/min/max) answers a set of plain
  nodes from their strings (`aggregatePlainNodes`, `doubleOfLexical`) and
  declines — the general `aggregateGeneral` then answers, errors included —
  for an empty set, any non-plain node or any string that is not a double;
  `TestAggregatePlainNodesMatchesGeneral` checks the two agree, result and
  error, so a change to the double branch of `aggregateGeneral` (order of
  addition, NaN, min/max ties) must be mirrored. A `jsObj` (fn_json.go)
  holds its members in `entries` whose first four live in the object's own
  array and is only ever used through its pointer (a copy by value would
  alias the array); readers walk `entries`, never a keys/values pair.
  xsl:number's `fmtStatic`/`startStatic` hold a constant
  `@format`/`@start-at` parsed at compile time (an AVT with an expression
  is parsed per execution as before), its matcher is a stack value
  (`num2matcher.init`) and `compute` appends into the caller's array.
- **An @as-typed template body may be evaluated as a value** (`bodyValue`,
  transform.go): a body that is one `xsl:sequence` with a select, one
  `xsl:if`/`xsl:choose` whose chosen branch is such a body, or one
  `xsl:call-template` of a typed template (`invokeTemplate` with `out`
  nil returns the callee's coerced result instead of writing it) never
  builds the temporary tree; anything else goes through `bodyValueTree`,
  the old frag + `fragAsSequence`. An instruction evaluated this way must
  be counted like an executed one — `eng.depth`, `enterInstr` (the step
  budget, the sink's quiescent point; execInstrRaw has the same checks
  written out, keep the two the same) and the error site — so a new shape
  added to `instrValue` does all three. `runTemplate`'s `supplied` is a
  slice aligned with `tmpl.params` (`def` nil = not supplied), in an
  array on `invokeTemplateSupplied`'s frame.
  `fn:subsequence` hands out a capacity-cut slice of its node-set argument
  when the part kept is at least half of it (the key() rule: a node set
  handed out is never written in place; a function's set argument is never
  a scratch array), so a built-in may return a cut of an argument it did
  not build, but never a cut that could be the ArgStack's scratch.
  A call with no prefix of a catalogued fn: function runs `checkSig` and
  `sig.fn` from `evalFunc` directly when `n.sig` is set (the `fnSig` the
  plan looked up); `dispatchFunc` stays the path for every prefixed,
  dynamic or host-resolved call, and the two must agree — a check added
  to `callBuiltin` for fn: functions belongs in `checkSig`.
  `appendMatches` compares a plain name test's candidates in its own loop
  (kind, namespace, local, decided once per step in `matchNameTestC`'s
  order); a `NodeTest` field that changes what a name test matches must be
  added to that loop's conditions or make it fall through to `matchTestC`.
  A carrier node (`SetRealItem`) is always a `KindText` node: the
  plain-kind loop of `matchesSeqType` tests only text nodes for one. The
  JSON emitter's `jsPlainByte`/`xmlPlainByte` tables and `jsEmitEscaped`
  must keep answering what the switch answers (`TestZZ`-style
  differential checks were run over every byte; `jsEmitStringOpts` writes
  runs). `asciiPrefix` (fn_casemap.go) is the one ASCII scan: eight bytes
  a word while that many are left, bytes after. `Pattern.ElementName`
  reports a one-child-step plain element name for a walker to compare
  itself (the key index build); its answer must stay `Match`'s.
  `evalOverride.none()` is the zero test, not `==` with the zero value.
- **An evaluation's context is built in three parts** (`evalScratch`,
  transform.go): `setConstants` stores what is the same for the whole run
  (resolvers, Now, Interrupt, ArgStack, the two flags) when a scratch is
  made; `setStaticContext` stores what depends on the stylesheet element the
  expression is written on (DecimalFormats, DefaultElemNS, BaseURI/BaseNode,
  HomeDoc, DefaultCollation, SchemaTypes, BC10) and records that element in
  `sc.el`, so an evaluation on the same element skips it (under an
  xsl:evaluate override nothing is recorded and the release rebuilds the
  constants); `evalWithNodes` itself stores only the focus and calls
  `xpath.Context.ClearEvaluationState`, which clears what an evaluation may
  leave on the context it was given (locals, calls, evalDepth,
  ViaFunctionItem, PatternTop). A new Context field goes into exactly one of
  the three: one xpath writes on a root context into ClearEvaluationState,
  one a function of the element into setStaticContext (never read anything
  but `el` and the run there), the rest into setConstants. The 37-field
  literal is never built whole again. `decidePlainName` (eval.go) is the ONE
  decision of a plain name test, shared by `appendMatches`' loop and
  `collectDescendantsPlain` (axes.go); a `NodeTest` field that changes what a
  name test matches is added there (`TestPlainNameMatchesGeneral`,
  `TestCollectDescendantsPlainMatchesGeneral` check both against
  `matchNameTestC`), and a prefix that does not resolve makes the descendant
  walk fall back to the general one, so the error is still reported where it
  was. `invokeRuleFast` is `invokeRule` + `invokeTemplate` +
  `invokeTemplateBody` for a template rule applied to a node without supplied
  parameters, context item, merge or streaming state: a change to any of the
  three is made there too, in the same order. `callUserFunc` undoes all
  `callUserFuncBody` changed after it returns (`userCallState`, `entered`
  says whether the scope and tunnel state was set), with no defer (round
  20A); a new piece of state joins that struct and that undo, never a
  defer of its own. `matchingTemplates` matches context-free patterns without a
  scratch pair or a defer and hands the walk to `matchingTemplatesCtx` at the
  first pattern that needs a context; `rankTemplates` orders the matches for
  both. `execInstrRaw` dispatches by concrete type first and tries the
  `execer` interface after the switch, which is equivalent only while no type
  the switch names implements execer (`TestSwitchedInstructionsAreNotExecers`
  lists them; a case added to the switch is added there). A `FuncCall` is
  built only through `newFuncCall`, which counts its placeholders
  (`Holes`) for evalFunc. `sortColumn`/`newSortColumn` decide a sort key
  column's comparison in `compareKey`'s order of tests (case order before
  collation); keep the two the same. `plainKeyName` names the key names that
  are their own expanded form (`TestPlainKeyNameIsItsExpandedName` checks
  it against `clarkName(resolveQName(...))`). `fnConcat`'s per-argument fast
  path (a string, a bare node, an atomic, a one-node set without a carrier)
  must give what the general branch gives for the same argument. The
  result tree's illegal-character scan stays byte by byte: a word-at-a-time
  version read 0.6 % MORE on copy-of and 0.3 % more on templates (the
  strings are short), round 17A-2, dropped.
- **Kind-only patterns, the plain loops and the direct call's argument
  test** (round 17A-3). `Pattern.KindMask` (pattern.go) reports a pattern
  that matches by a node's kind alone (one step per alternative, no
  predicate, no leading expression, a test of a kind or `*`/`@*`; decided
  by `classify` when the pattern is parsed and again after
  `TypedModeRewrite`); the template matcher answers from the mask, `Match`
  itself never tests it (the test cost every other pattern a frame per
  match, 2 % on xsl:number's sibling walk). A `Step`/`NodeTest` field that
  changes what a step matches is added to `classify` or makes it decline
  (`TestKindOnlyPatternsMatchLikeTheSteps` compares the mask with `Match`
  on every kind, with and without a parent). `matchesSeqType`'s plain loop
  compares a node of the test's kind by name in place and hands every
  other node (nil, a carrier, another kind) to the general branch; its
  answer is `plainKindTest.matches`'. A `plainNameTest` whose namespace to
  compare is the empty one is `noNS` (the candidate's namespace is tested
  by its length) and `cmpURI` is then false — the three loops
  (appendMatches, collectDescendantsPlain and the mirror condition in
  `plainname_test.go`) must stay the same expression. `evalFunc` tests the
  arguments of a direct fn: call with `argSpec.fast` in a loop of their own
  after the evaluation (`sigForm.argsPass`) and calls `checkSig` only when
  one did not pass (or the arity has no form), which is equivalent only
  while `convert` changes nothing for an argument `fast` accepts: a rule
  added to `convert` must be visible in `fast`/`skip`; a version that
  tested inside the evaluation loop cost the calls that gain nothing 0.2
  to 0.4 % (live variables). `matchesMode` compares two mode names by
  length first (two unnamed modes equal without memequal). The key index
  is a `keyIndex` (keyindex.go): the map gives a key's NUMBER, the lists stand in
  pages by that number and are normalized once, in `finish`; `value` hands out one
  boxed value per list, never written to. Comparing two short names as words in Go (`nameEq`, round
  17A-3) cost 10 % MORE on deep recursion than the runtime's
  memequal/memeqbody: a Go leaf with a frame and index arithmetic is not
  shorter than the assembly; dropped, do not retry; the empty-string case
  (`len == 0`) is the one worth testing inline.
- **Round 18A's shortcuts and their contracts.** `evalStepUnionInto` builds
  an attribute|child union (`@*|node()`) without normalizing: a node's
  attributes precede its children in document order and each list is in
  order without duplicates (assignOrder, the stream reader's stamp,
  docOrderBefore's structural fallback) — `TestAttributeChildUnionIsNormalized`;
  a change to how attributes or children are numbered must keep that. The
  shape of a static step union is kept on the `Parsed` (`unionState`,
  decided on first use, after every rewrite a host applies, like `prefVars`),
  and a child or attribute step keeps the plain name test decided for an
  UNPREFIXED test under one default element namespace (`Step.pnTests`,
  published by `pnState`, claimed by CAS: a compiled expression is shared by
  concurrent runs; another namespace decides afresh, a prefixed test is
  decided per evaluation) — `stepPlainName` is the one reader and writer, and
  a host rewrite of an expression tree happens before its first evaluation,
  never after. The template rule's frame on `eng.applyStack` is pushed by
  `invokeRuleFast` only when the stylesheet compiled an xsl:next-match or
  xsl:apply-imports (`applystack.go`: the instruction hooks call
  `noteApplyStackUse(c.principalRoot)`, a weak registry under the principal
  root; the engine decides once per run, `applyStackMode`, and pushes
  whenever it cannot tell); a new reader of the stack must be registered the
  same way or force the push. `invokeRuleFast`, `execInstr` and xpath's
  `evalExpr` restore their state on return, with no defer: a panic ends the
  run at the facades' recover and the engine is never read again, so NO
  `recover()` that resumes a run may be added inside internal/xslt or
  internal/xpath (sameErr's recover wraps one comparison, xsd's leaves the
  validator). The per-item loops of eval.go (predicates, the simple map, a
  postfix step) build their scratch context's literal for the first item and
  `reuseFrom` it after — a Context field an evaluation may write goes into
  `ClearEvaluationState` (as for XSLT's evalWithNodes) or reuseFrom. The
  typed-mode check of apply-templates is asked of a DECLARED mode only
  (`eng.sheet.modes[mode]`; modeTypedKind of the default is ""). In the JSON
  functions: `jsValid` must accept exactly the texts `json.Valid` accepts
  (`TestJSValidMatchesEncodingJSON`, 110,739 texts; its grammar is
  encoding/json's scanner's, nesting depth included) — the in-place scanner
  relies on every rule; `scan` is the tokenizer's unboxed token
  (`jsTokPlain`: a string of bytes below 0x80 without an escape, handed out
  as written ONLY under options that neither escape nor call a fallback,
  `jsTokenizer.plain`), `jsParseFast`/`jsDecodeOrderedFast` must build what
  the json.Token-reading decoders build (the scanner test compares them),
  the duplicate-key rule is `jsPutMember`, and the key atoms of the last
  eight distinct keys are shared between maps (`keyAtom`: an `*Atomic` is
  never changed once made — `withSchemaType` copies). `Pattern.ElementNames`
  (several alternatives, the default element namespace applied) must stay
  `Match`'s answer like `ElementName` (`TestElementNamesMatchLikeMatch`);
  xsl:number's `countNames` compares a plain count in place.
- **Round 19A's shortcuts and their contracts.** `deepCopyNodes` appends a
  copied element's attributes as they come (no scan for a
  duplicate name): a source element's attributes have distinct names —
  both readers reject a duplicate, every builder replaces by name through
  `SetAttr` — except a discrete-sequence collector's (`appendAttrItem`'s
  NoAtomicMerge branch), which keeps `SetAttrFrom`; a new way of putting
  several attributes of one name on an ELEMENT must set NoAtomicMerge on
  it or the copy loses attributes. A with-param's value is bound to a
  typed xsl:param WITHOUT the type check (`typedsubset.go`,
  `coerceSupplied`) only when the select is a subset shape over a variable
  reference (`xpath.Parsed.SubsetOfVar`: the reference itself, under
  predicates, or under subsequence/head/tail/reverse/remove — a function
  added there must hand out items of its first argument only), the
  reference lexically resolves to a local xsl:variable WITH a select or a
  template's/function's xsl:param (the only declarations whose value was
  checked when bound: a body-form value is not, `evalVarDef`), the two
  declared types are the same plain node type (`xpath.PlainNodeSeqType`)
  under the same default element namespace, no schema is imported, and the
  receiving occurrence is `*`; the walk declines through xsl:catch,
  xsl:fallback and xsl:on-completion. A new binder of an UNCHECKED value to
  a declaration with @as (or a construct whose scoping is not "preceding
  siblings and their ancestors'") must be declined in `lexicalLocalDecl`
  (`TestTypedSubsetDecision`). `plainStringGeneral` (compare.go) answers
  `=`/`!=` between a set of `Untyped()` nodes and one string from the
  strings under the default collation and must stay
  `generalComparisonItems`' answer (`TestPlainStringGeneralMatchesGeneral`);
  a change to how an untyped node atomizes or an untyped-vs-string pair
  compares is mirrored there. `NewMapSized(n)` makes a map whose root is an
  EMPTY hnode (bitmap 0, non-nil empty kids) with its order list and log
  (`mapWithLog`) allocated with it: `find`/`assoc` take such a root, so a
  new trie walk must too (never test `root == nil` for emptiness; use
  `len(order)`). parse-json buffers an object's members on
  `jsTokenizer.members` before making the map, which is valid only because
  the text was validated first (no error can come between) and the members
  are put in order; `duplicates="reject"` keeps the incremental path for
  its error order. json-to-xml's `jsTreeBuilder` carves every attribute and
  child list from one array of (`jsNodeCount` − 1) pointers: a node added
  to `build` is added to `jsNodeCount` (the array runs short otherwise and
  `list` falls back to make). An object's duplicate keys are found by
  scanning its entries up to `jsSeenLinear` members, by a set past the bound. `Atomic.Lexical` dispatches on
  `lexClass[uint8(a.T)]`, built from `lexClassOf`'s predicates
  (`TestLexClassTableMatchesPredicates`): a new atomic type is classed
  there, and a new `Lexical` branch gets a class. `allValidXMLChars` reads
  eight bytes a word (all in 0x20..0x7F → valid) and byte by byte
  otherwise, resuming words (`TestAllValidXMLCharsMatchesRunes`); it is for
  a whole resource, not the short strings the other scans see. `buildTime`
  reads its parts with `atoiDigits` (strconv's value for a digit string of
  at most eighteen digits with a sign, strconv's value-or-zero otherwise)
  and tests the seconds from the whole seconds and the digits, never
  through a float (`TestAtoiDigitsMatchesAtoi`). `firstIllegalXML10Char`
  scans a non-element child's value in the parent's loop and recurses for
  elements only. `evalWithNodes` restores `eng.depth` and releases its
  scratch on EVERY return, with no defer (round 18A's rule): a new return
  path does both. `dispatchFunc` resolves a prefixed call's prefix once and
  re-resolves "xs" only when the written prefix named the schema namespace,
  which is what the two separate lookups decided. `execLitElement` appends
  a literal result element's attribute nodes into a list of their number
  (no `SetAttr` scan) only when every attribute WRITTEN on the stylesheet
  element outside the XSLT namespace is in no namespace (`litAttrsNoNS`
  reads `n.el.Attrs`, not the compiled names: an xsl:namespace-alias
  renames a namespaced attribute and can make it a no-namespace one of a
  literal's name, namespace-alias-1909) and the element has no attribute
  yet (an attribute set's are set first and may share a name): the nodes,
  their order and values are `SetAttr`'s. A new source of attributes on
  such an element before that loop must leave `el.Attrs` non-empty or make
  the test decline. Round 19A-2: `eng.asDecls` (replaces asCtxs) remembers,
  per stylesheet element with a declared type, its parse
  (`xpath.ParseDeclaredType`: the no-schema parse `CoerceToDeclaredTypeCtx`
  under `asTypeCtx(el)` and `MatchesDeclaredTypeNoContext` make — the two
  are `CoerceToSeqTypeCtx`/`SeqType.MatchesNoContext` after the parse) and
  the matching context; `eng.coerceAs`/`coerceSupplied` take it only when
  the element's remembered text is the one asked (one element, one type: a
  second text, an unparsable one or a schema in scope leaves the decision
  to the general `coerceAs`; `TestEngineCoerceAsMatchesGeneral`).
  `SigCatalog.CheckCall` is `Has` + `Check` in one probe
  (`TestCheckCallMatchesHasAndCheck`), callFunc's one lookup. format-date:
  `stripMarkerSpace` uses a marker as written only when every byte is in
  0x21..0x7F (else strings.Map), `runePrefix` cuts at a character's end only
  for valid UTF-8 (else `[]rune`), and `titleCaseAlready` is
  `titleCaseWords`' walk testing instead of writing — a change to one is
  made in the other (`TestTitleCaseWordsMatchesBuilt`). `nsMemo` (six
  prefixes, taken in turns) is set on `evalEnv.ns` ONLY on eval's plain
  path (`sc.el == el`, the evalScratch's) and in `matchPattern`; every other
  builder of an evalEnv leaves it nil. It
  is kept per namespace scope (`nsScope`, the nearest element that declares
  anything), not per element, and relies on a stylesheet element's in-scope
  namespaces never changing in a run (`TestResolveNSMemoMatchesLookup`).
  `matchPattern` (modes.go) keeps one scratch for the rules of a node and
  sets only what depends on the rule's element for the next one, besides
  `ClearEvaluationState` and `env.focusNode` (`TestRulesMatchApart`). A name test compares the local name before the
  namespace URI, which is long and the same for most elements. `setStaticContext` keeps the
  static part for another element of the same root (`sc.root`) under
  `uniformStatic` (one package, no imported schema), storing only
  `BaseNode = el` when the stylesheet has a base, and what the `staticScope`
  says where it is another one (Round 75): a NEW element-dependent
  field of the static part goes into the `staticScope`, into
  `uniformStatic`'s conditions or into that skip path (`TestUniformStaticContextMatchesFull`
  compares a reused scratch with a fresh one for every element).
- **Round 20A's shortcuts and their contracts.** `FuncCall.pass` (bit i:
  argument i is a literal whose value `argSpec.fast` accepted, or whose
  parameter has nothing to check) is decided with the plan in `fnPlan` and
  read by `sigForm.argsPass(args, known)`, which skips those arguments; a
  rule added to `convert`/`fast` is seen by the plan too, since the bit is
  `fast`'s own answer on the literal's value
  (`TestLiteralPassBitsMatchFast`). `matchingTemplates` answers from
  `modeKinds.cands[kind]` (`eng.pat`, a `patState` that also holds the
  pattern-matching context, replacing `patCtx`) only when every template
  with a pattern matching the mode is `ctxFree` with a kind-only
  `KindMask` (`modeKinds.decide`); the lists are built by
  `matchingTemplatesWalk` over a bare node of each kind and are read-only
  (`applyFrame.cands` never writes), and a `Pattern`/`Template` field that
  changes what a kind-only pattern matches must be visible in `KindMask`
  or make `decide` decline (`TestModeKindsMatchWalk`). `walkElementsNamed`
  is `walkElements` + `Pattern.ElementName`'s comparison in one walk
  (`TestWalkElementsNamedMatchesWalkElements`). `eng.keys` (`keyState`,
  made on first use: the key index and building maps, which left the
  engine struct) holds two memos of two slots each — `last` (name, root →
  index) read by `keyIndexOn` only when no key is being built, the root is
  not being streamed and the depth is within its limit, written at both
  exits of `keyIndexBuild`; `decl` (name → declared/composite/collation)
  in key()'s branch of `callFunc` — valid because an index is never
  removed and the declarations never change in a run
  (`TestKeyMemoAnswersLikeTheIndex`); a new reason for `keyIndexBuild` to
  refuse a (name, root) it answered before must be tested in `keyIndexOn`
  before the memo is read. `matchingTemplates` has the memo lookup of
  `modeKinds` written out (`patState.namedKinds` is the named slot for
  both); keep the two the same. The per-call paths restore their state in
  line, never through a defer (`forEachIteration`, `invokeTemplate` →
  `invokeTemplateCounted`, `invokeTemplateBody`/`Supplied`, `callUserFunc`
  → `callUserFuncBody`, `evalFuncBody` → `evalFuncBodyRaw`,
  `evalKeyUseNodes`, `evalEnv.ResolveFunc`, xpath's `evalPathCounted`/
  `evalPathCountedInto`): a new return path of such a body restores what
  the wrapper expects, and a wrapper's undo runs after EVERY return of its
  body (a panic ends the run, so nothing is restored for it).
- **Round 19B-2's shortcuts and their contracts.** The tokenizer's
  `expectEnd` is the end tag the reader expects next, as written (the
  open element's `rawName`): both readers set it at every push and pop
  (the parser after its frame push and after the pop in `case tokEnd`,
  the stream reader at the end of `startElement` and of `pop`), and it is
  "" at the document level and for a tokenizer run on its own. In `next`,
  `</` followed by exactly those bytes and `>` is taken by that one
  comparison — the name's bytes are name bytes and `>` is not one, so
  the general path would have read exactly them, consumed nothing more
  and counted no line — and only when all of them are in the window; the
  split name (`tz.name`) is NOT set for a tag taken this way, so no reader
  may read it for an end tag. `TestEndTagHintMatchesPlain` drives the
  tokenizer with the hint as the readers set it and compares every token,
  position, line count and error with the plain run over the seeds and
  all suite files; a change to what `next` does for `</` is made on both
  paths or makes the hint decline. The tokenizer stores an attribute in
  place when `t.attrs` has room (`at.Name, at.Value = an, v`), and both
  readers range over the attributes by pointer; `Advance` holds the
  stream reader's whole token loop with the primed check first (a wrapper
  cannot be inlined into its caller). In the validator, the counting
  matcher (`bigRun.decls`) records per child the element particle's
  declaration when the child matched under its own name (not as a
  substitution-group member), into a region of `validateScratch.declStack`
  that `validateChildrenIn` takes for its children (`matchDecls`, handed
  to the run by `matchDeclsFor` only when its length is the children's)
  and gives back when the element is done; `validateChildrenRec` reads a
  record only while `childModel.uniqueDecls` holds (every element
  particle of the model is the declaration `decls` holds for its name, so
  the record IS `decl(nn)`'s answer) and falls back to `decl` for a child
  with none (the NFA decided, a member, a wildcard). `XSD_CHECK_DECLS=1`
  compares the two for every child (`TestRecordedDeclsMatchModel`; run
  the XSD suites with it after touching either). Four per-element tests
  are inlined into their callers and checked with `-gcflags=-m`:
  `noteIDValues` (the ID table's presence is tested in
  `noteIDValuesSlow` — with it in the inlined test the cost was 82),
  `attrUseIndex.lookup` (cost 80, reshaped, the same comparisons in the
  same order), `effectiveAttrs` (an underived type inline, the type
  assertion in `effAttrsDerived`) and `selectAlternativeType`'s first
  test, made at its call site. `effectiveSimpleText` walks the children
  only for a declaration with a value constraint, and `validateAttributes`
  returns at once for no attributes and no uses. The serializer's plain
  path completes a leaf with one text child and no side struct, when
  nothing is indented, in one local slice (tail, escaped text, end tag)
  with one store of `s.out` and one flush test: the bytes are the child
  loop's — a change to the loop's text case (`escTextXML`,
  `appendEscaped`) is made there too — and only the flush boundaries
  may differ.
- **Round 20B's shortcuts and their contracts.** The serializer's escaper
  table has an `escC0` class (0x01–0x1F bar tab, LF and CR; not NUL, like
  `firstIllegalXML10Char`): the xml method's plain paths test it together
  with their escaper's class (`escTextXML|escC0`, `escAttrXML|escC0`), so a
  value holding such a byte takes the slow branch, which calls `noteC0`
  (sets `serializer.c0`, never cleared by the walk) and writes the value as
  before; every other value the xml method writes or drops — raw text,
  CDATA, comments, PIs, a carrier's own value at the RealItem swap, the
  general text paths' values — goes through `noteC0` where it is written,
  and the general attribute loop of `startTag` is preceded by a pass of
  its own (`noteAttrsC0`, out of line) so the loop keeps the shape the html
  method runs. `serializer.c0Scan` (the xml method: not html, not xhtml)
  gates every scan: the text, html and xhtml methods test nothing per
  value and always report false. `SerializeChecking` and `WriteToChecking`
  return that record as a SUPERSET of the walk's answer (false: the walk
  finds nothing), `ChunkWriter.Validate` is called only for a node the
  serializer flagged, right after it was written (an element at commit
  with its start tag only), and `finishRun` skips
  `checkSerializationErrors`' walk (`scanC0` false) for the xml method
  without a sink and walks only on a report. A new place the serializer
  writes a value for the xml method must call `noteC0` or fold the class
  into its scan; `TestSerializeCheckingCoversIllegalScan` (internal/xslt)
  pins "the walk finds a character ⇒ the report" on all three paths over
  random trees and fails when any scan is dropped.
- **Round 21A's shortcuts and their contracts.** `sameErr` (transform.go)
  tests the control signals (`*itrNext`, `itrBreak`) by type assertion
  and compares a pointer type directly, before the reflect path with its
  deferred recovery; its answer must stay the general rule's (identity
  for one comparable dynamic type, false otherwise —
  `TestSameErrMatchesGeneral` compares every pair of a set of errors), so
  a new control signal that is not a pointer or a comparable struct gets
  its own case. **A stylesheet function's arguments live on the
  `ArgStack`** (`planHostArgs`, decided once per `FuncCall` in `fnPlan`
  for a prefixed call written with none of the conventional prefixes;
  `hostArgsOnStack` resolves the prefix per call and says yes for a
  namespace outside fn/math/map/array/xs): the slice reaches
  `dispatchFunc` → `Context.Funcs.ResolveFunc` → the XSLT `callFunc`,
  so everything that branch hands the slice to must read it during the
  call only — `callUserFunc` binds the VALUES and keys its memo by them,
  `schemaTypeConstructor` atomizes one argument; a host resolver that
  kept the slice (`Sequence(args)`, a closure over it) would see it
  overwritten, and a new one must copy first or make `hostArgsOnStack`
  decline (`TestUserFunctionArgsOnStack`). The XSD assertion contexts
  have a stack but no `Funcs`, so they never take this path. **The free
  scope frames are a list linked through the frames** (`scopeFrame.next`,
  head `engine.frameSpare`): `recycleFrame` pushes under the `captureGen`
  rule as before, `bindVar` pops; `next` is non-nil only on the list. A
  template called WITH parameters (`invokeTemplateSupplied`) recycles its
  frame like a function call; a rule and a parameterless call do so only
  where the compiler found something to bind (`Template.keeps`, Round 78). `TestRecycledFramesKeepCapturedBindings` holds closures over
  the parameters and locals of a 50-deep recursion and of recycled
  function frames and fails when the gen check is dropped.
- **Round 21B's shortcuts and their contracts.** `SimpleType.allValid`
  (components.go, recorded by `cacheSimpleTypes` after the base, valid
  with `cacheOK`) says `validateIn` may return nil without normalizing or
  checking the value: an atomic type whose primitive is one
  `stringFamilyPrim` names (the string-family case of
  `checkPrimitiveLexical`: the two must stay the same list), with
  `facets.none()`, no assertions, not `absentType` or `xsErrorType`, over
  a base that is `allValid` or built in. It is sound only while
  `checkIn`'s atomic branch rejects nothing else for such a type: a new
  constraining facet must be visible in `facetSet.none()`, and a new
  rejecting step in that branch (one that does not go through the
  facets, the assertions or the lexical check) must be declined in the
  flag's conditions. `TestAllValidMatchesCheck` compiles the shapes in
  both versions, checks which carry the flag and runs every flagged
  type's general path (the flag cleared on a copy) over odd values.
  `collapseWhiteSpace`'s fast loop clears a byte above the space with one
  comparison and switches on the C0 range: its verdict must stay the
  two-class table's (`TestCollapseWhiteSpaceMatchesReference`, every byte
  alone, doubled and between letters), so a change to what counts as
  XML whitespace there is made in both.
- **Round 22A's shortcuts and their contracts** (the XPath lexer and
  parser). `lexer.run` dispatches on the byte: a case added for a token
  start goes into the byte switch (the two-byte looks `(:` and `Q{` are
  nested under their byte's case, and `default` is a name start), and
  `TestLexerDispatchTokens` lists the tokens every case must produce.
  `nameByteASCII` is `isNameChar`'s answer per ASCII byte, built from the
  function (`TestNameByteASCIIMatchesIsNameChar`): `name()` reads it for a
  byte below `utf8.RuneSelf` after deciding the colon itself, and decodes
  only a non-ASCII byte, so a change to what the XML name tables say for
  an ASCII byte reaches it through the function. `parseInstanceof` is the
  four non-chaining levels cast, castable, treat and instance-of in one
  function, tested in grammar order on the one operand `parseArrow`
  returns (XPath 3.1 §3.13–§3.14: each level is the one below with ONE
  optional operator); a level added between them goes into that function
  at its grammar position, and `TestNonChainingLevelsParseLikeStacked`
  pins the shapes and the orders that stay syntax errors.
  `parseExprSingle` restores `p.depth` on every return, with no defer: a
  new return path does too. `splitTopLevelUnion` returns a pattern
  without a `|` as its one trimmed part (`TestSplitTopLevelUnionNoBar`
  compares it with the walk). `Pattern.funcCalls` (in the struct's
  padding — Pattern stays 72 bytes) remembers whether any alternative
  holds an unprefixed function call once `UsesFunction` has looked; only
  the constructor writes `alts`/`exprAlts`, so a NEW writer of them must
  clear the field (`TestUsesFunctionMemoMatchesWalk` compares every
  answer with `exprUsesFunc`'s).
- **Round 22B's shortcuts and their contracts.** Both readers bind a
  declaration of the XSLT namespace to `xmltree.XSLTNS` itself
  (`wellKnownURI` in the parser; the stream reader's clone is skipped for
  it), so a node's `Name.Space` in that namespace IS the constant's string
  data, which is also `xslt.NS` (identical literals are one symbol): the
  compiler's `el.Space() == NS` is the runtime's pointer test, never a
  byte comparison. `TestXSLTNamespaceIsTheConstant` pins the two constants
  as one string and both readers' handing it out; a new reader or a new
  place that binds a namespace URI hands a well-known one out the same way
  or the test says so. `featuresAt` answers from `lastFeatures`, the
  `*featEntry` (features plus their weak key) it found last, when the
  entry's weak pointer's `Value()` is the root asked for; the registry's
  values are those entries (never a bare `Features` again), and
  `registerFeatures` clears the cached entry of a root it registers again.
  The cache holds no strong reference to a tree (`TestRegistriesReleaseStylesheets`),
  and `TestFeaturesAtCacheMatchesRegistry` compares it with the registry's
  own answer across alternating modules and a re-registration.
- **Which `:` belongs to a name is the lexer's decision** (XPath 3.1 A.2,
  the longest match consistent with the EBNF; the Note at 3.11.1.1).
  `colonJoinsName`: one colon at most, and only when an NCName follows
  directly, or the `*` of `prefix:*` (not after `$`); never after a lookup's
  `?` or in the local part of `*:local`. Every other `:` is a `tColon`, the
  map entry separator (`map{$q:1}`, `map{a:b:c}` is key `a:b`). A name token
  that ends in `:` is therefore always followed by its `*`. The `:` of
  `*:local` is a token of its own, `tStarCol`, emitted by `emitStarOrName`
  only where a wildcard can stand and nothing separates the three parts
  (Wildcard is `ws: explicit`: `map{* :b}` is key `*`); a new keyword that an
  expression can follow and that lexes as a name goes into
  `wildcardMayStart`. `map{a:b}` and `map{$q:r}` stay syntax errors, as the
  Note says. `afterVarPrefix` (xslt/compile.go), the textual scan behind
  `localVar.unused`, must split `$p:q` like the lexer, or a referenced
  variable is skipped. `TestLexerColon`, `TestMapEntryColon`,
  `TestVariableBeforeMapColon`.
- **Round 23's shortcuts and their contracts** (`lazyaxis.go`,
  `patternpos.go`, `idindex.go` in internal/xpath; `disableLazy` turns all
  of them off for the differential tests, `disableNumMemo` those of
  xsl:number). `lazyStep` admits a step whose node test can raise no error
  and needs no candidate it does not reach (names, node(), text(),
  comment(); no `TypedElem`, no `PatternTop`): only such a step may stop
  early, and a new `NodeTest` field that changes a match makes it decline or
  goes into `stepMatcher.match` (which must stay `matchTestC`'s answer).
  `evalPathInto`'s `lim` says how much the reader reads (0 all, `pathExists`
  whether there is one, n the first n in document order): a reader that
  looks at more than that passes 0, and a carrier node ends the shortcut
  (its boolean value depends on being alone). `predShapeOf` classifies a
  predicate by what it reads of the focus; `selectRange`/`predRange`
  evaluate a positional one ONCE, so a shape is admitted only if its value
  is the same for every item. `Step.predUse` caches both `exprPosUse` (may
  the predicates call position()/last(), by any name: a function reference
  or an unknown expression kind counts as yes) and the first shape, decided
  on first use, after every rewrite. `filteredRange` stops at the wanted
  survivor, so an error a later node's predicate would raise is not raised
  (XPath 3.1 §2.3.4). `siblings` hands out the tree's own child list for
  following-sibling (read-only, like child). `essentialContexts` may drop a
  context node only where another one kept has a superset of its result, and
  checks the order itself: a path's start set is in no particular order.
  The pattern memos live on the run's pattern-matching ArgStack
  (`eng.patArgs()`, given to EVERY context a pattern is matched with):
  `sibMemo` (a position counted on), `keptMemo` and `anchorSet` (what a
  step's or an expression pattern's `focusOnly` predicates keep below one
  parent or anchor; `focusOnlyFuncs` lists functions of the arguments, the
  focus and the static context ONLY), `startMemo` (a set seen twice under
  the same array is searched, so the array must not be rewritten — the
  key() rule). They, the ID index and xsl:number's `num2AnyEntry` assume a
  finished tree: a `StreamReader`'s document (`Node.Streamed`) is never
  remembered by the ones that depend on more than a child list, and a host
  that reuses nodes for one tree after another calls
  `ArgStack.TreesReused` (the XSD assertion trees). The small caches evict
  the entry not used longest, not round-robin: `level="multiple"` pushed
  out its own ancestors' entries. `Node.AppendText`/`AppendSpaced` grow a
  long text value in a buffer (`rareExt.text`, owned by one node, checked by
  identity): strings handed out share its front, so its bytes below the
  length are never written; `nodeExt` stays at 128 bytes, its allocation
  class, and anything rare goes into `rareExt`.
- **Round 24's shortcuts and their contracts** (internal/xpath: `pathmemo.go`,
  `axisruns.go`, `lookup.go`, `compare_index.go`, `grow.go`, `valueclass.go`;
  `disableLazy`/`disableEqIndex` turn them off for the differential tests).
  All of them live on the run's `ArgStack` and rely on what round 23's do: a
  tree an expression can reach does not change (`unfinishedTree`,
  `TreesReused` and `PatternTop` decline), and a node set handed out is never
  written — what they return are capacity-cut parts of lists they keep.
  `PathExpr.memo.use` is decided once, on first use, from the expression and
  the prefixes in scope: `memoNever`, `memoAlways`/`memoLargeSets` (the value
  is a function of the start: `valueOnly` predicates), `memoRuns` (a part of
  an `axisRun`), `memoLookup` (`lookupPlan`), plus the bit `memoPrefix` when a
  name test has something to check (`checkStepNames`) — a new kind of step
  error to raise before evaluation sets that bit or is not raised. An
  expression evaluated under changing namespaces must not be shared
  (`xsl:evaluate` caches its parsed texts only without `@namespace-context`).
  `focusOnlyFuncs` lists what `valueOnly` may trust; `focusFree` (lookup.go)
  is its counterpart for an operand that does not read the focus at all.
  `yesNo` names the predicates that can never be numeric. An index answers
  ONLY where the hash lookup is the comparison: `valueIndex`/`eqIndex` take
  strings and untyped values under the codepoint collation and numbers that
  are exact as doubles (`exactDouble`, `maxExactInt` = 2^53−1), and decline a
  float, a date, a typed node, what 1.0 compatibility compares in another way
  (Round 78) and anything that could be an error, which the ordinary evaluation then raises. `growBufs` lengthens a
  value in place only when it is the very front (or back) of a buffer it
  made, up to the buffer's used end (`within` + the slot's length); a slice
  it handed out is capacity-cut. `dvBucketClass` must give two values
  `dvEqual` finds equal the same key, `OrderClass` must partition values
  as the operator lt does, and `CollatedIndex` needs a
  collation that is a total preorder (`TestValueClasses`,
  `TestCollatedIndexMatchesScan`): a new atomic type goes into the first two.
  `keyScope` searches an entry list for a subtree's part, which is contiguous
  only in document order (`xmltree.Ascending`). Tests: `TestPathMemoMatchesWalk`,
  `TestAxisRunsMatchWalk`, `TestLookupsMatchWalk`, `TestEqIndexMatchesGeneral`,
  `TestGrowingValuesMatchCopies`, `TestKeyScopeMatchesFilter`.
- **Round 25's shortcuts and their contracts.** All on the run's `ArgStack`,
  under round 24's rules (finished trees, sets never written, `disableLazy`
  off for the differential tests). `textIndex` (textindex.go) holds byte
  offsets of every 64th character of the last long string `substring`/
  `string-length` saw twice, and answers for any part of that string cut at
  character boundaries; an invalid UTF-8 string has none (each bad byte is a
  character there). `childTable`, `sibMemo.before`, `numSibEntry.upTo` and
  `num2AnyEntry.all` hold a whole parent's (tree's) positions once a loop has
  gone backwards or asked three times; the last is tied to the tree's
  numbering (`tree`). `commonAncestors` needs contexts for which
  `xmltree.Ascending` holds. `constPred` evaluates a predicate that reads no
  focus once for the whole list (`focusFree`: never list a function there
  whose result may differ between calls). `MatchMemo` (matchmemo.go; one per
  `asDecl`, so per declared type) relies on items never changing type once
  bound; it holds values of 64 items or more only. A comparison of two long
  sequences is indexed at once from `eqIndexNow` pairs. `Map.Without` freezes
  its source like `With`; removing the first key hands the room behind the
  order list to the new map by raising the shared log's count.
  `primaryKeys` must be additive where two ASCII characters meet: a language
  joins `plainLangs` only with `TestPrimaryKeysAdd` passing for it, and a
  collation comparing numbers or leaving characters out never does. Tests:
  `TestRememberedPartsMatchWalk`, `TestCollatedSubstringsMatchScan`,
  `TestMapWithoutMatchesList`, `TestMatchMemo`,
  `TestNumberMemoMatchesFromScratch`.
- **Round 26's shortcuts and their contracts.** `ruleIndex` (ruleindex.go, one
  per mode, made after `ruleIndexCalls` nodes) picks the rules worth trying
  for a node by kind and local name (`Pattern.LastNames`: every name the last
  step can match, or none claimed) and then by the value of one attribute or
  child element (`Pattern.ValueNeeds`: conditions a match IMPLIES, never ones
  it might not need; a child is looked up by its local name, and where there
  are several of that name, or one that holds more than a text, `childValue`
  says "not known" and every rule is tried); `matchingTemplatesWalk` still matches each one, so a rule too many is
  harmless and one missing is a bug — a new pattern shape declines in those
  two functions (`TestRuleIndexMatchesWalk`).
  *Shared namespaces* (xmltree/nscover.go): the copy that got a node for
  every namespace in scope is marked as a cover (`MarkNSCover`); a copy below
  it whose original has the same scope declares NONE and is marked "above"
  (`MarkNSAbove`). `AddNS` on an element marked above gives it its own scope
  first; whoever takes one out of its tree (`cloneTree`, a deep copy's
  outermost element) must materialize it (`OwnScope`), and whoever asks what a
  result element declares reads `ScopeDecls`, never `NSDecls`. Not shared under
  copy-namespaces/inherit-namespaces="no", with attribute sets, or for a
  source with an `NSBarrier`. `copiedNS` (in patState) remembers the scope of
  the last source parent. `disableNSShare`/`disableRuleIndex` turn them off
  for `TestSharedNamespacesMatchOwn` and the rule tests.
- **Round 27's shortcuts and their contracts** (internal/xsd). `facetSet.enum`
  (enumindex.go) and `modelGroup.byName` (`indexChoice`) are set by
  `cacheSimpleTypes`, the last step of compile, and are nil on anything built
  later, which is then scanned: a facet or a choice must not change after
  that. `enumIndex` answers only for the primitive it was made for;
  `GroupingBucketClass` must give values CompareAtomic finds equal the same
  key. `matchesElementName` walks from the element UP its `substGroups` to the
  head (1.1 allows several), the same relation as `substMembers`. In upa.go a
  follow set is a list of shared lists (`upaFollows`), and the members of an
  `xs:all` of three or more single elements share one including themselves.
  `collector.path` counts siblings from the error before; `elementPath` stays
  the plain walk. An assertion over `assertStackMin` nodes or more has an
  `ArgStack` of its own — made per element, since the tree's nodes are reused
  by the next one. In internal/xpath the value indexes (lookup.go,
  compare_index.go, axisruns.go) take typed nodes through `Atomize`
  (`typedSet`, `oneKey`): only strings and exact doubles are keys. Tests:
  schemaindex_test.go in internal/xsd, and the typed trees (`typedTree`) in the
  xpath differential tests.
- **One name, several declarations** (internal/xsd/declmatch.go). A content
  model may declare a name in several particles; they share their type, not
  {nillable}, the value constraint, block or identity constraints, and a child
  is governed by the declaration of the particle it matched. `childModel.split`
  holds the names for which that matters (`interchangeable`: a new property of
  `ElementDecl` that changes how a child is validated goes in there), nil for
  nearly every model, where the lookup by name stays the answer. For a split
  name the counting matcher's record is taken (cleared when its run failed), and
  `attributeDecls` asks the automaton of modelauto.go (`takers`) for
  the rest. `TestAttributionMatchesCounting` compares the two.
- **Round 28's shortcuts and their contracts** (internal/xpath). `loopTest`
  (looptest.go; `disableLoopTest`) is a predicate prepared for one loop: an
  operand that is `focusFree` is evaluated once per loop, at the first item
  that asks; anything it does not know is evaluated as written, and it must
  then set `dirty` (`t.value`), because the loops reset the scratch context
  only after an item that was evaluated with it. An operand of
  `eqIndexMin` values or more is left to the index of the comparison as
  written. A carrier node is always left
  to the ordinary evaluation. `predShapeOf`/`constShape` take the context,
  since a range's bounds may be any focus-free operand. An `upPath`
  (pathmemo.go) splits leading predicate-free `parent`/`ancestor` steps off;
  the rest has a memo of its own and is evaluated from the node gone up to
  (`pathMemo` makes the context for it). `lookupItems`/`wildMemo` do for the
  items of `$array?*` what `lookupFilter` does for nodes: arrays and maps never
  change once handed out, and what `?*` gave is capacity-cut. `scanPlan`
  (lookupscan.go) stops collecting comparisons at the first conjunct that is
  not one, so no error before it is passed over; a column holds one string or
  one exact double per candidate, or there is none. A positional predicate
  after a lookup is applied parent by parent for the child axis (`each`) and
  never inside an `and`. `compareExact` is the one comparison of two values of
  the decimal tower, for the operators and for min/max, sorting, index-of,
  distinct-values, grouping and facets alike (issue 63): never `Float()`, which
  is right only when an xs:float or xs:double takes part. A quotient without an
  end compares as the 18 digits it is written with (`asPrinted`), and buckets
  and map keys file it under them (`Atomic.written`). xsl:sort and
  xsl:merge-key order a column of decimals of which one is not exact as a
  double by value (`sortExactDataType`); with a double among the keys, or
  data-type="number", all are doubles (XSLT 3.0 §13.1.2). Every index declines
  a decimal that is not exact as a double (`exactAsDouble`). Tests: `TestLoopTestsMatchEvaluation`,
  `TestLookupsMatchWalk`, `TestItemLookupsMatchWalk`,
  `TestPathMemoMatchesWalk`, `TestDecimalsCompareExactly`,
  `TestQuotientsCompareAsWritten`, `TestDecimalFunctionsAgreeWithOperators`,
  `TestDecimalKeysCompareByValue`.
- **Round 29's shortcuts and their contracts.** `callmemo.go` (internal/xpath;
  `disableLazy`): a call of one of `memoCalls` — functions of ONE long value,
  every other argument a literal — keeps its result under the identity of that
  value (`valueID`: the array and the length; the memo holds the value, so no
  other can have it), at the second sight and only for finished trees
  (`unfinishedValue`); `index-of` keeps a `posIndex` instead, which answers
  only where searched value and items are of one class (`atomKey`). A function
  goes into `memoCalls` only if its result depends on the argument and the
  codepoint collation alone, and never one usually called for short strings
  (the test costs 0.4 % on such a workload). A loop is remembered when
  `depWalk.closed` finds it reads its own items, at most `maxLoopVars` free
  variables and functions of their arguments: a new expression kind is "not
  closed" until it is listed there. `valueCall` lists the prefixed functions
  that are functions of their arguments (math:*, some of map: and array:).
  `ArgStack.held`/`picked` name a set a lookup keeps (`pickSet`), for which
  results are kept per set and not only for the last one. `rangeOf` hands out
  capacity-cut parts of one array and lengthens it behind its used end only.
  `map:keys` of one map is one sequence (a map never changes once handed out).
  An `upPath` from a variable (`$i/../item`) has the use the path would have
  had without it in `other`, for a start that does not lead to one node.
  `bodyvalue.go` (internal/xslt; `disableValueBody`): a body `valueShaped`
  admits (variables, then at most one xsl:sequence with a select, perhaps in
  an xsl:if/xsl:choose branch) is evaluated by `bodyValue`; an instruction
  added there must write nothing to its output, which is nil. In a longer body
  the FIRST xsl:sequence giving `longValueMin` nodes, none of them a text
  node, stays out of the tree (`execValueBody`), and `joinValue` numbers the
  part after it so that new nodes keep the order they were made in. A function
  declared to return nodes takes the value as it is only without text nodes
  (`allTreeNodes`). Tests: `TestRememberedCallsMatchEvaluation`,
  `TestRememberedRanges`, `TestBodyValueMatchesTree`.
- **Round 30's shortcuts and their contracts** (internal/xpath; `disableLazy`,
  `disableEqIndex`). `QuantExpr.joinForm` (rewrite.go) finds a comparison or an
  `exists(S[test])` with the value of a `some` over one variable; an error in
  that form is never raised, the expression as written is evaluated instead. A
  test taken into a predicate must not read the outer focus (`focusOperand`),
  and a value comparison only goes into the filter form. `ArgStack.textOf` keeps
  the string of ONE large node, for parameters declared `xs:string` only: an
  `xs:anyAtomicType` one must see the untyped value. `memoFocus` paths are
  remembered only while `ArgStack.loopNode` is their start (set by for/some/
  every over `callMemoMin` items). `Map.share` freezes its source, and
  `Map.behind` puts a large map after a small one (`use-first`). In a
  `lookupPlan`, `lead` predicates before the comparison go into the candidates,
  so they must be `yesNo`, `valueOnly` and without position; `node` plans answer
  from the document order (`lookupEntry.order`), where `union`
  (`count(. | $x) = 1`) is true of every node for an empty `$x`; a
  `valueIndex` with `kinded` holds dates, times or durations of exactly one
  type under `otherBucketKey`, and columns (lookupscan.go) decline it. Tests:
  `TestAlternativeFormsMatchEvaluation`, `TestMapMergeSharesLargeMaps`,
  `TestLookupsMatchWalk`.
- **Round 31's shortcuts and their contracts** (internal/xpath; `disableLazy`).
  A `lookupPlan` with `before`/`after` answers `. << $x`/`. >> $x` with a cut
  of the candidates (`pickRange`, `xmltree.CountBefore`): never written to, so
  a reverse axis copies before it turns the set round; `unless` is the focus-free
  left side of an `or`. `ids` plans compare `generate-id` in place of `is` and
  need numbered trees: the nodes of an unnumbered one share an id. `mergeSets`
  needs `xmltree.Ascending` for both operands and returns a cut of the left one
  where it can. `splitPath` divides a path before a step that is an `axisRun`'s,
  used from ONE node only. `pageRange` (pagerange.go) takes integers of moderate
  size and operations that grow with the position (+, -, * and idiv by a positive
  one); anything else is evaluated per item. Tests: `TestLookupsMatchWalk`,
  `TestMergeSetsMatchesMap`, `TestPageRangeMatchesEvaluation`,
  `TestAlternativeFormsMatchEvaluation`.
- **Rounds 32 and 33: contracts.** Nothing keyed by a `*Stylesheet` or an
  instruction may live in a package-level map with strong keys: accumulators
  are `Stylesheet.accumulators`, a streaming plan is `sdSourceDocument.plan`
  (`TestDiscardedStylesheetsAreCollected`); a cache by file path compares
  `fileStamps` (`TestStampedCachesSeeChangedFiles`). In internal/xpath,
  `runvalues.go` keeps folds (`foldPart`: sum, min, max from a run's start or
  to its end), joined text and distinct values on the `axisRun`, so what a
  part gives must be what `aggregateGeneral` gives added up in that order:
  only values of ONE type, never xs:float, and no sum of doubles from the
  tail. `runValues` are a last step's values on a run's nodes, for a
  `valueOnly` expression without position. `lookupEntry.partOf` hands out a
  cut of a list kept per value (never written; a reverse axis copies it for
  further predicates), `firstOnly` stops at the first survivor when `[1]`
  follows, `sole` (`not(@k != $x)`) holds only for exactly one value on both
  sides, and `lookupRing` keeps up to 16 sets of candidates per filter.
  `withTest` must not touch a step that `Step.Fuse` holds a copy of. Tests:
  `TestRunValuesMatchEvaluation`, `TestLookupSetsInTurns`.
- **Round 34's shortcuts and their contracts** (single operations on short
  values). `evalExprNode` is a type switch whose larger cases are functions of
  their own (`evalNodeXxx`): a case with locals written into it grows the
  frame of EVERY evaluation. `LiteralExpr.atom` is shared by all runs and never
  changed. An inline function's frame (`inlineFrame`, two parameters) is used
  again for the next call only while `ArgStack.captures` has not moved, no
  error came and a stack is there; there is no defer. `Function.readArgs` says
  that a function item only reads its argument slice during the call: then
  `callArgs` (for-each, filter, folds, for-each-pair, sort) hands the same
  slice to every call; a new kind of function item leaves it false until its
  implementation has been read. "." as an operand or argument is read through
  `selfScratch`, which takes a node focus only. `simpleContentJoin` joins its
  parts once. `TestSingleOperationsMatchPlain` runs every operation over every
  pair of values; `SINGLE_DUMP=file` writes the results, to be compared with
  those of the version before.
- **Round 35's shortcuts and their contracts** (internal/xsd). `modelauto.go`
  decides every content model: a `cont` is what a model still wants after the
  children read so far, hash-consed per `modelAuto` (one per particle and
  validation, `Schema.autos`), and the set of conts after each child is all a
  match needs. `takers` answers what
  takes each child, an `*ElementDecl` or a `*wildcard` (open content's too); a
  new question about "the ways of matching" goes there, never into a match per
  child. `ErrUnsupported` remains
  for more than `autoWork` steps only. `modelref_test.go` keeps the matcher it
  replaced as the reference (`TestModelAutomatonMatchesReference`,
  `MODEL_GEN=60000 MODEL_SEED=n`). `lexcompare.go` works on lexical forms: what
  `lexicalCompare` decides must be `xpath.CompareAtomic`'s answer for the two
  casts, what `lexicallyOut` rules out `checkPrimitiveLexical` must refuse, and
  the short forms of `appendCanonLexical` are the general ones
  (`lexcompare_test.go` compares each); a new primitive type declines there.
  Bounds of durations use `xpath.CompareDurations` (four reference dates;
  incomparable is out of bounds, XSD 1.0 Part 2 §3.2.6.3), which is NOT the
  order of XPath's `CompareAtomic`. `elementTypeOf` applies `xs:alternative`.
  A field's nodes are in `validateScratch.field` until the next evaluation.
  `Schema.hasInheritable` must be set by whatever makes an attribute use
  inheritable.
- **Round 36's shortcuts and their contracts.** `cmd/go-xslt/gc.go`
  (`expectTree`) is the ONE place that touches the garbage collector's
  settings: the command line program puts its first collection off until the
  heap has the size of the parsed tree, estimated from the markup, and the
  finalizer of an object made then puts the usual rule back. The library must
  never do so (GOGC belongs to the process); `website/performance.md` tells a
  host program what it can choose. `roundFloatPlaces` holds f·10^p exactly as
  product and FMA error, so it must stay within its bounds (|x| < 2^52,
  places 0 to 22); it answers for fn:round (half up) and
  fn:round-half-to-even. `shortestDecimal` gives format-number the digits
  strconv prints, `renderPlain` writes them for a picture without explicit
  grouping positions, and `ArgStack.pics` keeps the last two pictures taken
  apart (never changed after `parsePicture`). The parser's FIRST slabs are
  sized by the markup of a source under 16·292 bytes; a variable for the size
  shared by its closures costs every parse 2 %. `fusedSelf` is
  `evalFusedArg` for ".": keep the ends of the two the same. Tests:
  `TestRoundFloatPlacesMatchesRat`, `TestFormatNumberPlainMatchesGeneral`,
  `TestExpectTreeRestoresGC`.
- **Round 37's shortcuts and their contracts.** A `Node` holds a POINTER to its
  name (`NameRef *Name`, nil for a text node, a comment, a document): 112 bytes
  instead of 152. The `Name` is shared — by the nodes of one name in a parsed
  document, by copies with their originals (`NewElementRef`, `SetAttrRef`,
  `NewAttributeIn`…), by compiled literal elements with every result — so it is
  NEVER changed in place, only replaced (`SetQName`). Read it with `Local()`,
  `Space()`, `Prefix()`, `QName()`; in a loop take `NameRef` once and test it for
  nil. Equal pointers mean equal names, different pointers say nothing. The
  parser's and the stream reader's names come from the tokenizer's `nameTable`
  (knownname.go): `expect` compares the input with the two names that came after
  the last one before (a hit needs a byte behind it that is no name byte, so a
  non-ASCII one goes the general way), `learn` files what `nsname` read; it
  changes no token, offset or error. `t.tagAttrs` are the known names of
  `t.attrs`, one for one, those of a DTD's defaults included. A resolved name is remembered with the number of its
  namespace scope: whoever clones a frame gives it a new number.
  `knownName.inXML` spares `normalizeIDAttr` and the xml:space test for every
  attribute that is not xml:…. Slabs of nodes or pointers leave room for the
  allocator's 8-byte header (73 nodes, 1023 pointers): a power of two wastes an
  eighth of the next class. `xsltElemSpecs` is taken apart on first use; a list
  changed later has no effect. `TestKnownNamesMatchDecoder`.
- **Round 38's rules** (corrections found by comparing 100,000 generated
  expressions with another processor, each settled by the W3C text).
  An instruction that must look at what its body made before passing it on
  (xsl:try, xsl:where-populated, the parts beside xsl:on-empty, the body of
  xsl:perform-sort) builds it in `newValueFrag()` and hands it over with
  `flushItems`: attributes and namespaces go to the element, atomics are joined
  as §5.7.2 says, nodes keep their identity in a value. Never move `frag.Children`
  by hand: the attributes were lost that way. In a collector every item that is
  not a node has its `RealItem`, atomics too (`appendAtomicItem`,
  `itemText`, the ONE maker of the text node that stands for an item), so a test for "a map, array or function" is not
  `RealItem() != nil`; `vacuous` is §8.4.1's rule for on-empty/where-populated.
  A sort key is compared by its type for groups as for items (`sortOrder`,
  §13.1.2); `<xsl:sort/>` is `select="."`. current-merge-key() is absent in a
  function CALLED from the merge-action (`funcDepth`, counted from the
  xsl:merge). `quotient.go` gives `NewDecimal`'s digits for a quotient without an
  end from 64-bit arithmetic, or declines (`TestQuotient…`). `pow` and `log10`
  (mathfn.go) are used for math:pow, math:exp10 and math:log10: never math.Pow
  there. Atomizing a function or map is FOTY0013. Tests: typed_items_test.go
  (internal/xslt), corrections_test.go (internal/xpath).
- **Round 39's rules** (constructed content, garbage in grouping and merging).
  `xmltree.FinishContent` (nodeext.go) is the ONE place that brings the content
  of a constructed element or document into its final form (XSLT 3.0 §5.7.1: no
  zero-length text node, no two adjacent ones, no trace of atomic values);
  whatever constructs one calls it, unless `Finished()` says there is nothing to
  do. A document put into other content goes through `appendContent`
  (transform.go): an EMPTY one leaves a zero-length text node behind, so that
  the atomic values on both sides of it are not joined by a space (step 3 comes
  before step 4; seqtor-017). `Node.Atomic` is a bit of `Node.flags`;
  `NewItemText`, `NewCarrier` and `NewItemCollector` make a node and its extension
  in one allocation. In instr_foreachgroup.go and instr_merge.go a group is a
  capacity-cut part of the population or of one shared list: never written.
  `patState.order` holds what `sortOrder` returned until its next call. An
  `mrgKeyVal` with `text` stands for an untyped or string key without an atom
  (`mrgCompare` must give what the atoms give). `tcCatch.uses` is a scan of the
  catch's TEXT for the names of the err: variables: a name too many is
  harmless, one missing is a bug. `applyValidation` and `topFrame` are small on
  purpose: the test is inlined, the work is behind it. Tests:
  `TestConstructedContentIsNormal`, `TestGroupsMatchReference`.
- **Round 40's shortcuts and their contracts** (less garbage; trees of their own).
  A tree a construct hands on as a value is NUMBERED before anything can see it
  (`xmltree.AssignOrder`; `constructedValue` in instr_accumulator.go does it for
  the frag of a body): an unnumbered one gives every node the same generate-id.
  An accumulator rule's body is a sequence like any other (§18.2.2), never a
  document around it. `emptySeq`/`xpath.EmptySequence` is the empty sequence
  already boxed: return it instead of `Sequence{}`. `actionArgs` (ast.go) lists
  the built-ins that only call their function argument and never hand it on: an
  inline function written there (`InlineFunc.isAction`) is made without
  `ctx.capture()`; a function goes into the list only after its implementation
  was read (`TestActionFunctionsCapture`). `evalSequence` reads the paths of a
  sequence in the scratch array and gathers their nodes as one node set; a set of
  `growMin` nodes is copied out (`evalPart`), for joinSequence remembers it.
  In internal/xsd, `accepts` asks a member of a union for a yes or no: what
  `lexicallyOut` rules out needs no error value. `idLike` of a list or union says
  whether any item or member can carry an ID. `validateScratch.nfas`, `effAttrs`,
  `ctaEl`/`ctaCtx` and `nsNames` belong to ONE call of Validate: a ComplexType is
  copied by value in loader.go, so it can hold no atomic field for a cache.
- **Round 41's rules** (maps in one allocation, places in constructed content,
  XSD rules compared with a second validator on random schemas).
  `newMapBlock` (map.go) makes a small map with its log, its trie node and the
  room for its entries in ONE allocation; `fill` puts entries in and only for
  the maker (`MapBuilder` for the host). An xsl:map-entry goes to the xsl:map
  whose content it is written in (`mpState`), never to one that is being built
  further out. In content being constructed, `afterChild` is the ONE test for
  XTDE0410/0420 (a zero-length text node is no child), `addNSItem` keeps the
  place of a namespace node in a sequence, `apart` keeps the items of a typed
  template from being joined. `Pattern.MatchKind`: no pattern of a node kind
  matches a carrier of an atomic value.
  In internal/xsd: *the validation-path* (Structures 1.1 §3.8.4.1). Where an
  element particle and a wildcard compete, the element takes the child whatever
  comes after, so `(any?, a)` does not take `a a`; open content takes only what
  the model has no path for. `modelAuto.anyPath` is the old "any way of matching"
  and exists for the reference test only. *Restriction of content*
  (modelsubset.go): in 1.1 `contentSubset` reads the automata of both models side
  by side and answers what §3.4.6.4 asks; `subsetUnknown` (too much work, or
  clause 2 not plain) leaves it to the particles, which 1.0 always compares.
  `subsetNames` must have a representative for every class of names that a term
  can tell apart: a new property of `wildcard` goes in there.
  `TestContentSubsetMatchesWords` checks both answers. particlesK006 is the one
  case where the suite contradicts the text (`contentRestricts`).
  A particle with maxOccurs="0" is no component: `parseModelGroup` drops it.
  `SimpleType.builtinRef` is THE test for "a reference to a built-in type"; a
  type a schema declares has `declared`, also an anonymous one without facets.
  `contextType`/`contextTypeOK` are 1.1's locally declared type (dynamic EDC,
  lax wildcards); `ElementDecl.undeclared` marks the declaration made up for an
  element that only xsi:type governs. Checks of a schema that need complete
  types run as post-passes (`checkElementValues`, `checkInlinedSimpleTypes`).
  Tests: schema_rules_test.go, `localtests/xsd/content`, `…/datatypes`.
- **Round 42's rules** (internal/xsd: schemas of several documents, compared
  with a second validator). `adoptNamespace` (imports.go) is THE place for a
  document without a target namespace: it rewrites every reference before the
  document is collected (Structures 1.1 §F.1), so nothing later asks where a
  name was written; a new attribute that names a component goes in there. Such
  a document is collected once per namespace it is included into
  (`contentKey`, `adopted`). A redefinition is applied right after its component
  is built (`redefined` in compile), so components derived from it, and
  literals checked against it, see the new one; the order in which types and
  attribute groups are built follows what the redefinitions refer to as well,
  and `simpleTypeDeps` the anonymous types inside. The original of a redefined
  complex type stays in `allCTs`: it must be correct too. Two attribute uses
  collide by name only if they are not the SAME `*attrUse` ({attribute uses} is
  a set). `closeAttrGroups` gives circular groups (1.1) the uses of all.
  `blockedMethod` is the one test for a derivation that is blocked.
  `c.alternated` lists every declaration with type alternatives, local ones
  too. Tests: multidoc_test.go, schema_rules_test.go.
- **Round 43's rules** (serialization, compared with another processor on random
  `xsl:output` definitions; Serialization 3.1 §5–§8). The serializer writes
  UTF-8 text; `internal/xmltree/outenc.go` is THE place for output encodings:
  what one can carry (`outEncoding.fits`), its name (an unknown one is UTF-8 for
  the xml methods, SESU0007 for html and text) and its octets
  (`NewOutputWriter`, used by TransformTo under `Request.EncodeOutput`, which the
  command line program sets, and by `EncodeText`). A character the encoding lacks
  and that is still in the finished text stands where no character reference can
  be written: SERE0008, tested on the output (`CheckOutputEncoding`, the writer),
  not in the serializer. `appendEscaped` is the ONE escaper: a class of `escapeClass` per method and
  place, written straight into `s.out` (DEL, C1, NEL and U+2028 are references
  for xml and xhtml, their first bytes in the classes); a new character goes into
  the table AND its switch. The html method: `alien` is the ONE test for an
  element that is written as XML (another namespace; the XHTML namespace too
  below version 5); `rawText` is on below script and style, attributes included;
  "<" and "&{" stay in attribute values; doctype-public or doctype-system gives
  the DOCTYPE; the requested HTML version is html-version, else version. A
  secondary result goes through `checkSerializationErrors` like the principal
  one. Not taken over: a DOCTYPE when no version is asked for, and an error for
  an XML version other than 1.0 and 1.1. Tests: `TestOutputSpecMarkup`,
  `TestOutputSpecEncoding`, `TestOutputWriterOctets`,
  `TestEscapersMatchDefinition`.
- **Round 44's rules** (regular expressions, compared with another processor on
  random patterns, flags and texts; F&O 3.1 §5.6, XSD 1.1 Part 2 appendix G).
  A `Regex` (regex_backtrack.go) is RE2 where RE2 gives the right answer, else
  the `backtracker`: back-references, repetitions RE2 does not count
  (`beyondRE2`), and under "m" a match that reaches the end of a string ending in
  a newline (`lineEnds`: neither "^" nor "$" matches behind that newline). Its
  machine has a stack of its own; beyond `maxBacktrackSteps`/`maxBacktrackStack`
  it is an ERROR (XPDY0130), never "no match", so every caller takes an error
  from `MatchString`, `FindAll`, `Split`. A program without counted loops and
  back-references is `plain` and remembers what it has tried, which makes it
  linear. `classSet` (regex_set.go) works a class expression out as a set of
  characters (subtractions nested to any depth, negation); "i" adds the case
  variants of characters and ranges as WRITTEN, never of an escape
  (`[\p{Lu}]` stays upper case), and a variant is what fn:lower-case and
  fn:upper-case say (`caseVariantExceptions` holds where unicode.SimpleFold
  differs). `FacetPattern` (regex_facet.go) is an XSD pattern facet: after
  `patternWarm` matches it becomes a table of states (`patternDFA`), which has no
  answer for patterns that need too many; its answer must stay RE2's
  (`TestFacetPatternTableMatchesRE2`). The typed value of an element with a
  complex type follows `SchemaTypeName.Content` (`schemaContent`, internal/xsd;
  XDM 3.1 §6.2.2: empty content is the empty sequence, element-only FOTY0012,
  mixed the string), never the children it happens to have: whoever makes a
  `SchemaTypeName` for a complex type fills it in. Tests:
  `TestBacktrackerMatchesRE2`, `TestClassSetMatchesReference`,
  `TestCaseVariantsMatchDefinition`, `TestTypedValueByContentType`,
  `localtests/xsd/datatypes/pattern.testSet`.
- **Round 45's rules** (error codes, output definitions; each code from the W3C
  text). A syntax error of an XPath expression carries XPST0003 (`syntaxError`,
  parser.go), of a pattern XTSE0340 (`parsePatternFor`), of an attribute value
  template XTSE0350/0370; inside xsl:evaluate every static error is XTDE3160.
  `errCode` (internal/engine/run.go) finds a code also inside a message. A new
  error without a code is a bug. A function's result that does not convert to its
  @as is always XTTE0780, like a variable's and a template's. *Output definitions*:
  `rdEffectiveOutput` gives an xsl:result-document its WHOLE definition (unnamed or
  @format, then the attributes, then @parameter-document, which wins over the
  attributes, §25.1/§26.1); the principal result takes it over as it is, so a "no"
  counts too. A parameter document that does not exist is ignored, one that cannot
  be read or is invalid is a serialization error
  (`xpath.CheckSerializationParameters`). A conflict between declarations of one
  import precedence goes into `compiler.conflicts` and is an error only if no
  declaration of higher precedence settles it (XTSE1560, XTSE0810).
  `sortAttrValue` is the ONE test of a computed value of an xsl:sort or
  xsl:merge-key attribute (XTDE0030). In internal/xsd, `xsd11OnlyElements` and
  `xsd11OnlyAttrs` (schemavalid.go) list what 1.0 refuses (not notNamespace and
  notQName, which the W3C suite uses in 1.0 schemas), `qnameAttrs` the attributes
  whose names need a bound prefix. Tests: `TestSpecFixedBugs`,
  `TestLoaderSpecModules`, `localtests/xsd/documents`.
  The suites' own error codes can be asked for strictly: `XSLT30_STRICTCODE=1`
  and `QT3_STRICTCODE=1` fail a case that gives another code than the expected
  one (what is left there are cases that name several rules, and XQuery
  modules). An unknown function is reported by `unknownFunction`; `checkAs`
  reports an @as that is no type when it is compiled; `constructorType` says
  which atomic types have a constructor function (not xs:NOTATION and
  xs:anyAtomicType). `focusNode` is THE way a function with an optional node
  argument reads the context item: XPTY0004 for one that is no node, XPDY0002
  for none. `abstractBody` stands for the body of an abstract component
  (XTDE3052). A failed xsl:assert is an error with the code, the namespace and
  `$err:value` of the assertion; an error in its test is a failure of it.
- **Round 46's rules** (names; internal/xpath/names.go, internal/xslt/staticnames.go).
  A variable, function, prefix or type that nothing declares is a static error,
  also in a branch that is never evaluated (XPath 3.1 §2.3.1: XPST0008, XPST0017,
  XPST0081, XPST0051). The parser notes what only the host can resolve in the
  `NameUses` it was given (`ParseNames`, `ParsePatternNames`); a new grammar form
  that names or BINDS something calls `useVar`/`useFunc`/`usePrefix`/`useType` or
  `bind`/`unbind`. In the compiler an expression, template or pattern of the
  stylesheet is parsed by the METHODS `c.parseXPathFor`, `c.parseAVTFor`,
  `c.parsePatternFor` (the functions of the same names check nothing: xsl:evaluate,
  use-when). `checkNames` decides what the element and its ancestors answer; the
  rest waits in `openNames` for `checkOpenNames`, after the last module. Not
  reported: under a version above 3.0 (forwards compatible), a function in a
  namespace of its own with 1.0 behavior (an error only when called), and where a
  schema may have the constructor. `nameMemo` holds answers and must never say
  more than the look around does: `seesLocal` may miss a variable
  (`declaredAround` then finds it before an error is reported), never invent one.
  A `PathExpr` and a `Pattern` come with the room for their one step or
  alternative; `vSpec` holds what the tables of validate.go say of an element,
  taken apart once, on first use. Tests: `TestUndeclaredNamesAreStaticErrors`,
  `TestSeesLocalMatchesWalk`, `TestStandaloneNamesAreChecked`.
- **Round 47's rules** (identity constraints, compared with a second validator
  on random schemas; Structures 1.1 §3.11.4 and §3.11.5). An absent attribute
  whose use has a default or fixed value is an attribute of its element for every
  field (keydefaults.go): for a keyref as for a key, in a union, under `@*` and
  at the end of a path, and it counts for "at most one node" (`fieldAttrs`; `one`
  marks the plain `@name`, the only form decided without looking for it when the
  instance has the attribute). An element's node table also holds what its
  children's tables hand up (keytables.go), so a keyref reaches a key declared
  further down; a key-sequence two children have is left out. Tables are recorded
  only while an element with a keyref is open (`icHost`) and read only when its
  own table has no answer. `appendFieldKey` is a value's key: of a union the key
  of the member that takes it, of a list the keys of its items (joined by U+0001,
  which no value contains), of a zero always "0". Tests: `localtests/xsd/identity`
  (key-tables, key-defaults, key-values).
- **Round 48's shortcuts and their contracts** (typed values in assertions).
  `castLexical` also answers for xs:string; `int64InRange` must agree with
  `integerRanges` (`TestInt64InRange`). `dtParseDT` takes a date/time value as it
  is stored where `asParsed` says that parsing its lexical form gives the same
  (`TestAsParsedMatchesLexical`). A parameter declared xs:string takes a
  `stringNode` (validated as xs:string, not as a built-in type derived from it,
  whose white space is collapsed) as the bare node, like a plain one: an
  implementation that asks for the KIND of its argument must know both
  (`qnStringy`; fn:QName refused every node until then).
  `TestStringNodeArguments` calls every function with nodes and with their typed
  values: a new function with an xs:string parameter goes into its list.
  `validateElementAgainstIn` keeps identity constraints in `openScope` and
  `closeScope`: nothing for them belongs into the path of every element.
- **Round 49's rules** (long durations; internal/xpath/durseconds.go). The
  seconds of a duration are a float64 that stands for the shortest decimal
  reading back as it. Whoever takes them apart uses `splitSecs`, whoever adds
  two uses `addSecs`, whoever scales them `normSecs`: never `secs * 1e9`, which
  is noise from 104 days on, and never one `time.Duration` for a whole duration,
  which ends at 292 years. A date/time result beyond nine digits of a year is
  FODT0001. `TestDurationSecondsAreDecimals`, `TestLongDurations`.
  fn:serialize (fn_json.go) makes text nodes of atomic values and separators
  (Serialization 3.1 §2) and leaves escaping, character maps, the DOCTYPE and
  normalization to the serializer; the declaration and the DOCTYPE stand once.
  `serCheckDocument` is SEPM0004. A new parameter goes into `serApply` AND into
  the options `fnJSSerialize` hands on. `pow` takes halves, quarters, eighths
  and sixteenths by way of square roots held to twice the precision.
- **Round 50's rules** (the documented exceptions read again against the W3C
  text). *White space per package* (internal/xslt/space.go; XSLT 3.0 §4.4): the
  strip and preserve rules are `Stylesheet.space` for the principal package and
  `spacePkg` for the others; whoever reads a document asks `eng.resolverAt(el)`
  with the element that reads it, never `eng.resolver`. A package with rules of
  its own gets a `withSpace` view of the resolver with its own document cache,
  so one file is two trees for two packages whose rules differ. *Attribute sets*
  are looked up with `attrSetAt(el, name)` (scope.go): the set of the package `el`
  is written in first, private or not. *Accumulators* (§18.2.2): for the
  documents of the initial match selection only those the initial mode's
  `xsl:mode/@use-accumulators` names are applicable, without it none
  (`restrictInitialAccumulators`, at both entry points); a copy that takes the
  accumulators along asks its original, every other tree has all of them. The
  mode in force when the function is called says nothing. *The content-type
  meta* is added by html and xhtml also where the method was chosen from the
  result (Serialization 3.1 §6.1, §7.4.13); the harness checks tree assertions
  against the result tree, not the serialized text. Strict validation looks for
  a declaration in the schemas of the host (`Entry.SourceSchemas`) after the
  imported ones (§3.15). *Streamability*: two `xsl:fork` branches that return
  streamed nodes, a group-by body in a fork that is not streamable, and an array
  of streamed nodes are definite (XTSE3430); one such branch alone runs, as the
  suite wants (si-fork-006); `xsl:call-template` of a template with
  `<xsl:context-item use="absent"/>` has no context operand (§19.8.4.9). Tests:
  space_test.go, `TestAccumulatorApplicability`.
- **Round 51's rules** (errors in a schema; internal/xsd). Every error names
  its rule: the constraint of Structures or Datatypes with its clause number IN
  THE VERSION (`Version.rule(v10, v11)`; the helpers in rulenames.go), or, for
  what the schema for schema documents refuses, one of the customary s4s-… names.
  `invalidf("", …)` is refused by `TestSchemaErrorsNameTheirRule`. Every error has
  a place: `invalidAt` for the element that is wrong, `defer locate(&err, node)`
  in the function that builds a component (the innermost one wins), and
  `compiler.madeBy` for what is only found once all components are complete: a
  new check there takes its position from it. `Error.Document`
  (`Diagnostic.Document`) says which document the place is in when it is not the
  first one: `placeError` follows the tree to its root (`docNames`), and across an
  `xs:override` (`moved`) back to the document an element was written in. A
  schema with several errors always reports the same one: go through `globals`,
  `allCTs` or `sortedNames`, never through a map. `runSchemaRule` checks code and
  place of every error in the rule tables. An attribute or namespace node at the
  top of a result is SENR0001 whatever the output method (XSLT 3.0 §2.3.6.1);
  attribute groups that share one attribute use through `defaultAttributes` do not
  collide. Tests: `TestSchemaErrorPlaces`, `localtests/xsd/composition`.
- **Round 52's rules** (DTDs and entities; internal/xmltree; XML 1.0 §2.8, §3.2 to
  §3.4, §4). `dtdReader` (dtd.go) is the ONE reader of declarations, for both
  readers: it checks the whole grammar, reads the external subset and external
  parameter entities (all their declarations count, not only entities), and what
  is wrong is an error with its place. `doctypeAt` says where a DOCTYPE stands,
  never a search of the text. What an attribute-list says is applied in one place,
  `attlist.apply`, by the element's name AS WRITTEN: defaults, `xmlns` and prefixed
  ones included, join `tz.attrs`/`tz.tagAttrs` before the declarations are read.
  An entity is worked out when it is first referred to (`dtd.resolve`, no
  recursion, each once): plain text keeps its reference and the tokenizer puts it
  in (`tz.entity`, `tz.entityAttr` for attributes, where its white space is
  spaces); one with markup is put into the source (`dtd.expand`), checked to be
  content by itself. Everything built is charged to `d.budget` before. A place
  behind text that was put in is taken back to the source by `places`: a node out
  of an entity has the place of the reference. `parseWith`'s `repair` puts the
  tokens of 5th-edition names into what is read from files too. The streaming
  reader leaves external entities, markup and long texts to the full parser.
  `TestXMLConf` counts cases for other editions, XML 1.1 and processors without
  namespaces apart (`xmlconfOther`); what is left are encodings declared other
  than used (a source is often text decoded already) and rmt-e3e-13, where an
  undeclared entity would be a validity error only. Tests: dtd_test.go.
- **Rules of the coverage round** (tests for what the W3C suites do not reach;
  spec_*_test.go in internal/xpath, ins_*_test.go in internal/xslt).
  *Arguments* are checked in ONE place, in 1.0 compatibility mode too
  (`sigForm.compat10`): there an argument of another type than expected is
  converted by `convert10` (first item; fn:string for xs:string, fn:number for
  xs:double and for xs:numeric, where XPath 1.0 had numbers), and what that gives
  goes through the usual rules like any argument (Round 76; before, an xs:date
  parameter took an xs:dateTime). An
  implementation therefore reads them with `stringParam`, `mapParam`,
  `arrayParam`, `hofFunc` and does not check again.
  The mode is for STATIC calls only: a function item, a partial application or a
  call made by fn:for-each has a context without it (`Context.forItem`), and
  whoever makes a new kind of function item takes that context too. The arguments
  of a stylesheet function never follow it (XSLT 3.0 §10.3.2). `sigForm.self10` (fn:concat) skips it, for an implementation that answers
  every argument exactly as compat10 would. `TestCompat10StaticCallsOnly`,
  `TestCompat10EmptyArguments`.
  *Patterns*: an error while matching means "no match" for every pattern of the
  stylesheet (§5.5.4), through `patternAnswer`, which lets a circular key and a
  limit of the engine pass. *Packages*: `hiddenFrom` says what a used package
  keeps to itself; a lookup in `usesPkg` must ask it. Global parameters given by
  the host are read through `suppliedValue`/`paramSelect`.
- **Round 53's rules** (namespace nodes of constructed trees; XSLT 3.0 §5.7.1,
  §5.7.3, §11.9; found by random stylesheets compared with another processor).
  `bindName(el, name)` (internal/xslt/transform.go) is THE namespace fixup: every
  name put on a constructed element goes through it, attributes after
  `attrFixupName`; what it declares is marked (`NewFixupNS`, `IsFixup`) and gives
  way to a real namespace node (`addNSItem`, the one place that adds one and
  reports XTDE0430 and XTDE0440). A name without a namespace has no prefix. The
  mark `NSBarrier` of an element keeps out the declarations of its PARENT only,
  those of the ancestors above it are in scope unless the parent has the prefix;
  `InScopeNamespaces` and `LookupPrefix` (node.go), `namespaceNodes` (xpath/axes.go)
  and the serializer's start tag at depth 0 walk alike and must stay so
  (`declsFor`). A copy of such an element declares all it has in scope
  (`copyBarrier`). `inherit-namespaces="no"` sets the mark, and so does
  `copy-namespaces="no"` for what a copied parent has for its own names alone
  (`pruneScopes`). An element in no namespace ends the default namespace for all
  below it, without a declaration. The outermost element of every copy into
  content has the whole scope of its original (`emitNode`), `xsl:sequence`
  included. The serializer renames a prefix only if the same start tag needs it
  for another namespace (`prefixNeeded`). In patterns, a step that does not go down
  exactly one level (`spansLevels`) makes the alternative an expression pattern.
  Differences to the other processor that the text settles: `xsl:number` without a
  node that matches `from` counts from the root; a namespace is not inherited past
  an element that has the prefix itself, even with the same URI. Tests:
  nsfixup_test.go, `TestSharedNamespacesMatchOwn`.
- **Round 54's rules** (random stylesheets of instructions compared with another
  processor; XSLT 3.0 §8.4, §9.8, §13.1). *Local variables* are bound by name in
  the frame of their template or function, and most sequence constructors push no
  frame of their own. So names are settled by the compiler (`nameMemo.keyOf`,
  staticnames.go): an xsl:variable whose declaration has another variable of the
  name is bound as `xpath.Hidden(name, n)`, and `checkNames` gives the references
  that mean it (`NameUse.Ref`) that name; one that means a global variable, where
  its declaration has a local one of the name, gets `xpath.GlobalPrefix`
  (`checkOpenNames`). An xsl:variable is therefore bound with `VarDef.key`
  (`bindLocal`), never by its name, and an expression parsed again from its text
  must decline a `Parsed.Renamed` one. `bindLocal` binds a name a second time (the
  branches of xsl:analyze-string) in a copy of the frame if a function item may
  hold it. *Sort and merge keys*: one with no value comes before every value,
  the zero-length string and NaN included, unless a data-type converts it
  (`noKeys`, a column of its own in front of the key's; `mrgOrder.typed`); @lang chooses the collation of the
  language unless @collation is there (`langCollator`), and "" or an unknown
  language is as if there were none. *Markers*: `condContent` evaluates
  xsl:on-empty and xsl:on-non-empty only where they are triggered; an element with
  any child is not deemed empty (`itemPopulated`). Differences to the other
  processor that the text settles: on-empty is triggered by zero-length strings,
  XTDE0410 cannot be caught by an xsl:try inside the element, an unused variable
  may be an error. Tests: varscope_test.go, sortempty_test.go, sortlang_test.go.
- **Round 55's rules** (streamed runs compared with whole ones). A streamed body
  must give what the same body gives with the whole tree;
  `TestStreamedRandomSheetsMatch` (stream_gen_test.go) writes random stylesheets
  and documents and compares the two. After a change to anything streaming run it
  with `STREAM_GEN=100000 STREAM_SEED=n` (a minute), also with `STREAM_SKIP=1`
  (what the executor alone admits), `STREAM_MUTATE=1` (documents that are not well-formed) and
  `STREAM_FALL=1` (also what is not streamed); a new form goes into the generator. A record
  has its ancestors, but no siblings, and an accumulator rule sees a node before
  its content is read: what may ask for more is not streamed. So the patterns of
  groups and of reachable template rules must be `Pattern.Unplaced`, stylesheet
  functions are looked into (`functionsGrounded`), accumulators must pass
  `strmCheckAccumulator` and come after those their rules read (`accsNeeded`).
  Text that xsl:strip-space removes fires no rule (`leafRules`). An error in an
  accumulator is its value from there on (`accFailure`), streamed or not, and is
  signalled where that value is asked for (XSLT 3.0 §18.2.5). A streamed body is
  classified with the modes and functions of its stylesheet, so a named streamable
  mode is streamed too. The branches of an xsl:fork are handed over with
  `flushItems`.
- **Round 56's rules** (library packages of the host). `Request.Packages`
  (`engine.Package`: file, name, version; `--package` of the command line
  program, which allows the file's directory) is what `xsl:use-package` and
  `fn:transform(package-name)` can find. A named file is read without the file
  guard, like every path the host gives; what it imports itself is guarded.
  A component declared in an `xsl:override` is the using package's own, with the
  visibility it states, else private (§3.5.3.3). Tests: `TestRequestPackages`,
  `TestCLIPackage`.
- **Round 57's rules** (packages; internal/xslt/link.go; XSLT 3.0 §3.5). Every
  xsl:use-package loads a copy of the package, so a package graph is a TREE of
  `pkgInst`. All copies are compiled into one `Stylesheet`, where a component is
  filed under `scopedName(pkgKey(el), name)`: templates, functions, attribute
  sets, globals (`VarDef.key`), modes (`modeKey`; "#all" means the modes of the
  template's package). The names of the principal package, and of every
  stylesheet without packages, are plain (`Stylesheet.pkgs` is nil then: test
  that first). What a reference means is asked with the ELEMENT it is written on,
  never by a name alone: `templateFor`, `funcFor`, `attrSetAt`, `refKey`,
  `pkgAt(el).vars`, `original` for xsl:original. `linkPackages` settles it once:
  down to the copy that declares the component, then up through the overrides of
  the packages using it, as long as they see it (§3.5.3.5); the references of a
  component reached through xsl:original are rebound like any other. A key shown
  to a person goes through `showName`. What the host names (initial template,
  function, mode) must be among the exports of the principal package (`shows`),
  and its parameters are those the principal package sees. Differences to the
  other processor that the text settles: a package used on two ways is two
  copies, homonyms accepted from two packages are XTSE3050.
  *Initial setting* (initialctx.go; §5.3.4): global variables, keys and
  accumulators are evaluated between `enterInitial` and `leaveInitial`, which hide
  the local variables, group, mode, tunnel parameters and captured substrings of
  whatever asks first: a new component of the dynamic context joins them. Tests:
  link_test.go.
- **Round 58's rules** (`xsl:evaluate`, XSLT 3.0 §10.4; `fn:transform`, F&O 3.1).
  The static context of a target expression is its own: `evCheckNames` tests every
  name when the text is parsed (`ParseWithheldSchema`; XTDE3160, also in a branch
  that is never evaluated): no variable of the stylesheet, only public functions,
  none of the functions XSLT defines (`evNotAvailable`). A public function it calls
  sees everything as usual; `engine.evalHome` says which package that is. The
  result goes out as that of xsl:sequence. In fn_transform.go `xfOptionTypes` is
  THE table of options (option parameter conventions: XPTY0004 for a wrong type, an
  unknown option is ignored); a new option goes in there. Assertions are off there
  unless `enable-assertions` is true. `checkGlobalContext` decides about the global
  context item before anything is resolved. *An atomic context item* is a text node
  marked `SynthCtx`: whoever makes a value the focus uses `itemText(it, true)`, and a
  function that defaults to the context node asks `focusNode` (`xpath.FocusNode` for
  the host's), never `c.Node`. Differences to the other processor that the text
  settles: `xsl:unnamed` names no mode (XTDE0045), secondary results are resolved
  against the base output URI, a relative one made absolute. Tests:
  `TestEvaluateStaticContext`, `TestAtomicContextItem`, ins_transform_test.go.
- **Round 59's rules** (memory that serves the next document). An
  `xmltree.ParseMemory` (parsemem.go) holds the first slabs of nodes, pointers and
  names, and the tokenizer's buffers. Whoever parses with one (`ParseIn`,
  `ParseLenient11In`) releases it when NO node, name or namespace node of the
  document can be reached any more, and only after a normal end (never in a defer:
  after an error or a panic it is garbage). Used where only texts leave the call:
  `Schema.Validate`, the facade's transformations without a result document
  (`Entry.SourceMemory`; a `RunResult.Root` shares names with the source) and
  `EvalXPath`. A cache that lives longer than a run must therefore never hold a
  source node, or a set by its array. `GO_XSLT_POISON=1` spoils the nodes instead
  of using them again; run the XSD suites with it after a change here, and the
  XSLT ones with `TransformEntry` made to use one. parseDecoded hands
  `&slab, &ptrSlab` to `slabs`: as results of the call they cost every parse 1 %.
  In internal/xsd `callMemory` (callmemory.go) keeps the copy of the Schema, its
  maps and stacks for the next call: what belongs to ONE instance must be emptied
  in `giveMemory`, what is known of the schema (child models, attribute uses)
  stays. The automata do not: their work counter would make a verdict depend on
  the calls before. `EvalXPath` and the QT3 harness evaluate with an `ArgStack`;
  `QT3_PLAIN=1` takes it away. `TestParseMemoryLeavesNothingBehind`.
- **Round 60's rules** (less garbage in results). `Serialize` writes into a pooled
  `textOut` (internal/xmltree/textout.go), which lends the serializer its buffer,
  its two maps and its `QNames` and takes them back EMPTIED: whatever is lent
  there must not keep a node or a name of the document (ParseMemory).
  `NewElementFor` makes a literal result element with its attributes and the slot
  for its first child in one allocation; attributes put in with `NewAttributeIn`
  need their parent set like any other. `modeRules.best`: without
  `xsl:next-match`/`xsl:apply-imports` (`NoNextMatch`) and without
  `on-multiple-match="fail"`, `matchingTemplates` gives the winning rule ALONE and
  does not even try one that could not win (an error in the pattern of such a rule
  is not raised): a new reader of the other candidates clears it. `Template.before`
  is THE order of rules (XSLT 3.0 §6.4). `QNames` keeps `prefix:local` strings by
  the name's pointer.
- **Round 61's rules** (static declarations and names; found by random
  stylesheets and by mutating the suites' files; XSLT 3.0 §3.5.3, §9.5, §9.7).
  *Duplicates* (XTSE0660, XTSE0770, XTSE0630, XTSE1580) wait in
  `declConflicts` until every module is read: `declared` says that a declaration
  of higher import precedence settles them; parameters count like variables. *Static
  variables*: of several with one name the one with the highest precedence in
  scope counts (`c.staticBy`, `staticModule.done`), and two that are visible must
  have `identicalValues`; a module whose xsl:include or xsl:import is excluded by
  use-when declares nothing. The names of a static expression are checked like all
  others (`staticEnv.checkNames`), and an error in one keeps its own code
  (`moduleErrCode`). *What the host's input can size* is bounded before it is
  allocated: `maxTypedArity` for `concat#N`. `xsl:apply-templates` without a
  select and without a context item is XTTE0510. Tests: static_rules_test.go,
  arity_test.go.
- **Round 62's shortcuts and their contracts** (quadratic shapes; internal/xpath,
  `disableLazy`). An `axisRun` may be `nested`: the nodes of `preceding::*` or
  `following::node()` lie in one another, so a part is the list up to a place less
  the `ancestors` of the focus node, which `axisRunSet` leaves out (a copy) and
  `countPreceding` subtracts; `axisRunPart` answers only where the part is a cut.
  `holderMemo` keeps the nodes that have children (or element children), the only
  ones `//a[$n]` has to look at. `cutMemo` (`noteCut`) and `nodeCut`
  (`noteNodeCut`) name the ONE sequence or node set that parts were cut from last:
  `sum($x[position() <= $i])` is a fold over it, `$n[position() <= $i]/@k` a part of
  what the steps select from all of it. Both rely on a held sequence never being
  written to; `averageOf` is the one division of fn:avg. Tests: cuts_test.go.
- **Round 63's shortcuts and their contracts** (internal/xpath, `disableLazy`; all
  under round 24's rules). A `column` (lookupscan.go) whose values rise from
  candidate to candidate answers `<`, `<=`, `>`, `>=` with a part of the candidates
  (`scanTest.narrow`), a sorted copy of it only their NUMBER: while
  `ArgStack.counting` names the plan, the set `pick` returns has the right length
  and nothing else, so only `fusedSetFunc` may set it, for the last step.
  `lookupPlan.any` holds the comparisons joined by `or`; every one must be a plain
  lookup. `wantedOf(preds, i, …)` tells the loop of predicate i which survivor the
  next one asks for (the k-th, the last): a caller that needs all passes 0, and an
  error of an item not looked at is not raised (XPath 3.1 §2.3.4). `$x[a][b]` is ONE
  `FilterExpr` with two predicates. `pagePlaces` works out `position() = $set` and
  `position() mod $k = $i` from integers only. `uniteSets` and
  `ArgStack.ascending` need sets in the document order of one tree.
  `MatchMemo.Added` tests only what a list grown in place got: it compares arrays,
  so a list handed out must never be written to. Tests: `TestCountsByOrder`,
  `TestPartsOfASequenceMatchEvaluation`, `TestGrowingTypedLists`.
- **Round 64's rules** (tail calls; internal/xslt/tailcall.go, internal/xpath/
  tailcall.go; `disableTailCalls`). `markTailCalls` marks the calls a function or
  template makes of itself as the last thing it does (through if, choose, `if` and
  `let`), and an `xsl:apply-templates` of ONE node (`…[1]`) at the end of an untyped
  rule. A marked call leaves its arguments in `patState.tail` and returns; the loop
  that entered the body (`evalTailBody`, `runTailTemplate`) starts it anew. It does
  so only at the instruction depth the compiler counted (`tail`), so an instruction
  added to `bodyValue` or `markTail` must add exactly one to `eng.depth`; where the
  answer is no, the call is an ordinary one. Parameters are evaluated BEFORE the old
  frame is given up, under the `captureGen` rule. Not for memoized functions, context
  item declarations, merge, streaming, declared modes, or where next-match exists. Every
  step counts (`enterInstr`), so an endless one ends with the budget. Tests:
  `TestTailCalls`, which compares both ways. In internal/xsd, `upaSets` keeps
  nullability and first/last sets per group for one check of a content model.
- **Round 65's rules** (what is accepted, and what patterns match). *The grammar of
  patterns* is `patternGrammar` (internal/xpath/patterngrammar.go, XSLT 3.0 §5.5.2):
  the XPath parser takes more, so `parsePatternAlt` asks it for everything that is not
  a plain path of axis steps; `appendTopLevelUnion` is THE splitter into rules (`|`
  and the operator `union`, §6.4). *The meaning of patterns* (§5.5.3) is checked
  against the definition, root(.)//(EE), by `TestPatternsMatchTheirDefinition`
  (`PATTERN_GEN=60000 PATTERN_SEED=n`, seconds): run it after any change to pattern.go,
  patternpos.go or `Context.PatternTop`. Only the first step of a relative path, inside
  parentheses too, is on child-or-top, attribute-or-top or namespace-or-top
  (`onOrTop`); the top node is a list of its own with position 1. The path matcher
  takes only what it can walk back one parent at a time (`hasInnerPostfixStep`,
  `spansLevels`, `relativeStart`); the rest is evaluated from the ancestors, or from
  the whole tree where `anchorsOf` says that another node may select it
  (`//b except b`, `a//($v)`). A written `descendant-or-self::node()` is no "//"
  (`isConnectorStep`). In a pattern "/" needs a document node (RootlessTree).
  A type in `element(*, T)` that nothing declares is XPST0008 (`UseNodeType`).
  An unprefixed attribute called "id" is an ID only by its type (`isIDAttr`). The 1.0
  comparison rules are `generalComparisonBC10Op` (XPath 3.1 §3.7.2). In syntax errors
  a token is named by `p.found()`. Both XML readers make no text node of an empty
  CDATA section and one space of a CR LF in an attribute value.
- **Round 66's rules** (strings without garbage, accumulators, collation keys, JSON).
  *Text slots* (internal/xpath/textslot.go): the result of a function of `strFuncs`
  that is written as the string argument of another one, or as the whole select of an
  xsl:value-of or an AVT, is put into an atom of the `ArgStack` that the next one uses
  again. Only a reader that has done with the string before the next evaluation may ask
  for it (`evalToSlot`, `Parsed.EvalNodesInto` with `text`); a function goes into
  `strFuncs` only if it returns one string through `strResult`. `evalKeyCall` puts the
  two arguments of `key()` on the stack: the host reads them during the call only.
  `TestTextSlotsMatchPlain`.
  *Accumulators* (internal/xslt/accvalues.go): the values belong to an accumulator and a
  TREE (`accKey`), never to an order alone; `accTree` lists them once and a node says by
  its order which it has, `byNode` serves streamed and unnumbered trees. The rules of a
  phase are tried last one first; `mayMatch` rules out by kind and name. What a rule
  binds lives in a frame used again under the `captureGen` rule.
  `TestAccumulatorsMatchTheirDefinition`.
  *Collations*: `ResolveCollatorKeys` gives keys only where one x/text collator decides
  and its keys tell all of it (not above the tertiary strength, not for `collLayered`);
  `sortOrder` then compares octets from `sortKeysMin` items on.
  `TestCollationKeysCompareLikeStrings`.
  *JSON*: an empty result is `null` (Serialization 3.1 §9), character maps apply to
  the strings of nodes too, `indent` is honored; `xml-to-json` refuses `key` and
  `escaped-key` on a member of an array (FOJS0006); `json-to-xml` makes no empty text
  nodes. A function item made of a constructor function, a partial application, a map or
  an array has its real signature (`fn_signatures_test.go`), and a cast to
  xs:anyAtomicType, xs:NOTATION or xs:anySimpleType is XPST0080.
  *A processing instruction with ">"* under the html method is found by the serializer
  (`c0`), and only then does `piContainsGT` look for its place.
- **Round 67's rules** (less garbage in what templates write).
  *Slabs*: nodes of the final output may share an allocation (`eng.nodes`,
  `eng.nodes.List`, `eng.textNode`, `deepCopyFrom`, `cloneTreeIn`), but only while
  `eng.tempOutputDepth == 0`: a part of a temporary tree that is kept would keep the
  whole block. `childrenOf` hands out a capacity-cut list, read only.
  *Names*: `patState.names` remembers what xsl:element and xsl:attribute computed
  (`madeName`, per instruction and text, `maxMadeNames`); a name that never changes is
  made when the stylesheet is compiled (`known`, `fixedName`).
  *Text bodies*: `textOnly` finds bodies that make nothing but text; `textOfBody` gives
  the string without a tree, `valueShaped(body, true)` lets a typed body do the same. An
  instruction added to `makesText` must give in `textOfInstr` exactly the string its
  nodes would have, and count its steps like an executed one.
  *Typed nodes*: `convertForParamCtx` casts one plain node by `castLexical`;
  `evalStepsInto` puts a sequence of plain steps into the reader's array;
  `plainNumberGeneral` compares plain nodes with a number and must stay the answer of
  `generalComparisonItems`. Tests: `TestComputedNames`, `TestTextBodiesMatchTree`,
  `TestPlainNumberGeneralMatchesGeneral`, `TestNumberMatchesItsDefinition`
  (`NUMBER_GEN=30000 NUMBER_SEED=n`; xsl:number against the expressions of §12.3).
- **Round 68's rules** (internal/xsd, compared with a second validator on random
  schemas; Structures 1.1). *Type alternatives* (§3.12.4): a test that may look beyond
  the attributes of its element (`looksAround`, decided from its text; a function not in
  `argumentsOnly` counts as one) is evaluated on a tree of its own (`aloneFor`: no parent,
  no document, no children), every other one on a copy that shares the attributes.
  `inheritedAttrs` holds defaulted attributes too, and those a wildcard admits whose
  declaration is inheritable (§3.3.5.6). *Abstract declarations*: `takesName` says
  whether a particle takes the elements of its name; in 1.1 it does, and the element is
  then invalid (cvc-elt.2), so no wildcard gets it (§3.9.4.3 clause 2.3). `substitutes`
  (schema-element()) leaves them out. *Attribute wildcards in 1.0*: `union10` gives a
  union of several steps as the one wildcard 1.0 has for it (§3.10.6); a wildcard is no
  restriction of a group, where a sequence of one member is that member (§3.9.6).
  Differences to the other validator that the text settles: count(@*) in a test counts
  inherited attributes, an extension unites the notQName of both wildcards. Tests:
  alternative_test.go, abstract_test.go, wildunion_test.go,
  `localtests/xsd/content/{abstract,alternative}.testSet`.
- **Round 69's rules** (internal/xsd; the W3C suite's schemas and instances changed at
  random and compared with a second validator). *Schema documents*: `contentorder.go`
  holds the content of every element as the XML representation summaries give it
  (`contentSummaries`), and `checkContentOrder` reports the first child in the wrong
  place or one too many: a new element or facet goes into that table.
  *Names in tests*: a type or function an xs:assert or xs:alternative names must be
  one of the language, never one of the schema, and its prefix must be bound
  (`checkXPathName`; Structures 1.1 §3.13.6.2). *QNames*: an enumeration compares names
  with their namespace, also where they are written alike. *Attributes any element may
  have* are the four of `isInstanceAttr`; xml:lang needs a use or a wildcard in 1.0 too.
  *Fields*: an element that nothing declares has no simple type
  (cvc-identity-constraint.3), one below a skip wildcard is left alone. Two anonymous
  types are never one, facets or not (`builtinRef`). An extension by a model group
  written empty (`emptyAsWritten`) keeps the content type of the base; a MIXED type
  without content has an empty sequence, so an xs:all cannot extend it
  (`checkAllLimited`, `saysMixed`). A restricted
  union that is a member of a union keeps its facets in 1.0 too, against the letter of
  1.0, which 1.1 (§G.1.8) calls an error of 1.0. In internal/xpath, `essentialContexts`
  must keep an attribute beside its element for descendant-or-self. Tests:
  contentorder_test.go, xpathnames_test.go, anyelement_test.go, attrcontext_test.go,
  `localtests/xsd/documents`.
- **Round 70's rules** (restriction of content in XSD 1.0). `restrict10.go` is the
  table of Structures 1.0 §3.9.6 by its letter, on particles from which `essential10`
  has taken the pointless groups (clause 2.2): a choice of one member IS that member,
  so a restriction to one sequence branch of a choice is not valid (particlesZ023/Z024,
  groupH021v), however harmless. The clause leaves the order of its parts open:
  `reading10` lists the readings, one that accepts is enough. `restriction.go` is for
  1.1 only, where `contentSubset` has no answer; `particleRestricts` picks.
  Deliberately more lenient than the letter: particlesZ001 (an element for a choice
  that repeats without bound). Compared with a second validator on 100,000 random
  pairs; `TestParticleRestriction10`, `TestParticleRestrictionIsSound`.
- **Round 71's rules** (what a stylesheet may contain; the W3C suite's stylesheets
  changed at random and compared with another processor). *Every module* is checked:
  `compiler.moduleRoots`, not only one without an xsl:include. *Content* of the XSLT
  elements is `contentSummaries` (internal/xslt/contentgrammar.go), written as the
  syntax boxes of the specification write it, checked in order by
  `checkContentOrder`, a later version included (§3.10 excuses unknown attributes,
  declarations and instructions only); fixed attribute values are `vTokenAttrs`: a new
  element or attribute goes into both. *Absent focus*: an initial template without a
  source has `noFocus` (XPDY0002). A map or function has no string value anywhere
  (`rejectFunctionItems`). What an xsl:try declares is not seen by its xsl:catch
  (`isCatch`); `$err:description` is the message WITHOUT the code. An error in a key's
  `use` is one of the lookup; in its `match` it is none. The type named in an `@as`
  test must exist (`checkAs`). *1.0 behavior*: an argument is converted only where it is
  not of the expected type, so `()` stays empty for an optional one; arithmetic
  converts only what `bc10Converted` lists (dates and durations stay), and an empty
  operand gives NaN (`noOperand`); a string is compared with anything as a string; keys
  one of whose declarations has it compare strings (`keyBC`, `keyStringsBC`, §20.2.2);
  a number that is none is "NaN" in its place of the format. *Namespaces*: those of
  extension elements are excluded from the result (`extensionURIsAt`); a prefix out of
  scope is undeclared under XML 1.1 (`undeclareOutOfScope`); an element without a prefix
  keeps none. A Content-Type meta that the serializer replaces is dropped
  (`isReplacedMeta`). `resolve-uri` with a base that is none is FORG0002 (one argument,
  no static base: FONS0005), a collation named "" is FOCH0002. Differences to the
  other processor that the text settles: `match="()"` is no pattern, a variable nobody
  reads may be an error, assertions are enabled. Tests: content_rules_test.go,
  serialize_names_test.go.
- **Round 72's rules** (expressions of the QT3 suite changed at random and compared
  with another processor; compile time; 32-bit platforms). *Validation of modules*
  (internal/xslt/validate.go) reads sets, not lists: an XSLT element has an `id`,
  `elemSet` is a set of them, an attribute a `bit` in the masks of its `vSpec`; the
  spec of an element is looked up once per name (`specCache`). The flags
  `shadowSeen`, `ambientSeen` and `exclSeen`, set in the static pass, say whether any
  module has a shadow attribute, one of the "ambient" ones or excluded prefixes: a new
  way of reading a module must set them (loader.go does for embedded ones).
  *Slabs* (internal/slab): instructions and expressions of a stylesheet live as long as
  it does, so the compiler takes them from `compileMemory` and gives the parser an
  `ExprMemory` through `NameUses.Memory`; no other caller of the parser may, since a
  block lives as long as one of its elements. *Namespace nodes* an element inherits are
  made anew whenever the axis asks (nsnodes.go), so there may be several `*Node` for
  one node: identity is `sameNode` and the set of nodes is `nodeSet`, never `==` or a
  `map[*xmltree.Node]` where a namespace node can come. *Math* (mathfn.go): the
  functions are rounded correctly from twice the precision and give the same on every
  platform; never the functions of package math, whose results differ. *XSD version*:
  1.1 unless the host says 1.0 (`Context.XSDVersion`; `xsl:xsd-version`). *Options* of
  the JSON functions, map:merge and fn:serialize are converted by the function
  conversion rules (F&O 3.1 §1.5): `stringOption`, `jsBoolOption`, `optionAtom`. *32
  bits*: `int` may have 32 bits, so a position is taken with `sqToInt`, `farPosition` or
  `positionalIndex`, which clamp, and dates and durations count in int64; CI vets for
  GOARCH=386. Tests: mathfn_test.go, hugenumbers_test.go, nsnodes_test.go, slab_test.go.
- **Round 73's rules** (compiling a schema with less garbage; internal/xsd, workload
  `compile-schema`). `upaCheck` (upa.go) is ONE per compile, its memory used again for
  every content model: `distinct` accepts at once a model whose names all differ and
  whose wildcards compete with nothing, the rest is numbered (`unfold`) and its
  follow sets walked; `upa_ref_test.go` keeps the version by sets as the reference
  (`TestSchemaChecksMatchScans`). `edcCheck` (`c.edc`) is the same for "Element
  Declarations Consistent"; `sameTypeRef` says whether two declarations have one type.
  `schemaMemory` (memory.go) makes particles, groups, declarations and uses in slabs: a
  component lives as long as its Schema anyway, whatever is made per CALL must not
  come from there. `schemaTrees` parses the schema documents in a ParseMemory each and
  releases them at the good end of `compile`: a compiled Schema must not refer to any
  node of its documents (`nsScope` makes the copy that carries the namespaces of a
  QName, one per declaring element, read only). After a change to what a component
  keeps run the XSD suite with `GO_XSLT_POISON=1`. `c.builtins` holds one SimpleType
  per reference to a built-in type: never changed. `textID` numbers the texts of
  documents, so that the keys of the visited set hold no copy. *Attributes admitted by
  a wildcard* are held against the fixed value of their global declaration
  (`fixedAttrEqual`; §3.2.4.1 clause 4), a standalone attribute node too. In 1.0
  `complexContent/@mixed` wins over the one of the complexType (§3.4.2).
  The readers hand out the XSD namespace as `xmltree.XSDNS`, like the XSLT one.
  `schemaElems` (schemavalid.go) is what `checkSchemaElement` looks up once per element,
  made in `init` from the tables: a new rule goes into those.
- **Round 74's rules** (JSON, string-join and lists of nodes without intermediate
  values). *string-join* (internal/xpath/joinargs.go): with a literal separator or none
  over a sequence, a `for`, a two-step `!`, an `if` or a path the parts are evaluated one
  after the other and only their strings kept, on `ArgStack.parts` (a stack: whoever
  adds takes off what it added). It must give what the plain call gives, errors
  included, except which of several is met first (XPath 3.1 §2.3.4;
  `TestJoinPartsMatchPlain`). `mapFocus`/`evalSimpleMapOver` and `ForExpr.evalOver` are
  the loops of `!` and `for` with the reader of each result as a parameter.
  *Conditions* are read by `evalBool`: a path stops at its first node and needs no set.
  *Filters* hand out their nodes unboxed (`evalFilterNodes`; `evalFilter` is that with
  the Object). *JSON* is written straight into one buffer (`jsWriteValue`; `jsWriteXML`
  for xml-to-json and json's nodes), and `json-to-xml` builds its tree while it reads
  (`jsTreeBuilder.read`); `build` from decoded values remains for duplicates="reject" and
  "use-first" and for a text the fast scanner declines, and both must make the same tree
  (`jsTreeText` in the scanner's test). *Lists*: `NodeAlloc.List(k)` carves the attribute
  and child lists of result nodes from blocks of 511 pointers. Blocks are linked by the
  nodes in them (Parent, Children), so ONE reachable node may keep every block: where
  output is written before the run ends, `ChunkWriter.Tick` says that something was
  written and `eng.nodes.Cut()` starts new blocks; without it, streamed output whose
  records filled a block exactly was never freed (`TestChunkedOutputOfSlabSizedRecords`).
  *Keys from sequence constructors* (`keyBody`; xsl:sort and xsl:merge-key): the sequence
  the constructor returns, typed, not its text; a typed variable without select and
  content is the empty sequence and must match its type (XTTE0570). Tests:
  joinargs_test.go, keybody_test.go.
- **Round 75's rules** (memory of result trees; copies; output). *Result nodes* come from
  `eng.nodes` (`NodeAlloc`): slabs that double from 18 nodes, literal result elements
  included (`NodeAlloc.Element`; `NewElementFor` serves temporary trees). With a
  `ParseMemory` (`NodeAlloc.In`) the slabs are kept for the next run and cleared by
  `Release`, under Round 59's rules; never with an output sink attached, whose nodes
  die while the run goes on (`In(nil)`). `List(0)` may be an empty list that is not nil:
  test `cap(…) == 0`. `DOCUMENTS=1` also runs every transformation twice with memory
  used before and compares the texts (`checkReusedMemory`; best with
  `GO_XSLT_POISON=1`). `New` and `List` must stay inlinable. *Child lists*: `roomFor` sizes
  them before a loop adds one node per item. *Computed names*: `madeName` evaluates the
  name's AVT itself, before the value. *Character maps*: `mapped`/`mappedHigh` say which
  characters have an entry, filled by `fileMapped`, which every serializer with a map
  must have called. *Arguments of stylesheet functions* (`evalHostCall`): a path's one
  plain node arrives as the bare `*xmltree.Node`; `bindArgs` and the memo key put it into a
  set, and anything else that reads such arguments must know both. *Declared xs:string*
  (`asString`): `textValue` gives the string where the text node would be converted to it;
  every other type still gets the node. `distinctPlainNodes` answers fn:distinct-values
  for plain nodes. *Contexts*: whoever evaluates something for an item, in a predicate
  or in a pattern makes its context with `Context.derive` or `copyOf`,
  never with a literal: a field left out was a field the inner expression did not have
  (`function-lookup` knew no stylesheet function there, `current-dateTime()` gave another
  instant for each item). `pin` ties the instant to the outermost context.
  *Patterns* have the static context of their element like any expression: every match
  goes through `takePattern`/`matchPattern`/`givePattern` (modes.go), never through a
  context of its own. *The static scope* (staticscope.go) of an element is what the
  standard attributes of its ancestors say (xpath-default-namespace, default-collation,
  version), filed per module on the Stylesheet at the first question: ask `scopeAt`
  during a run, never the walks (`xpathDefaultNSWalk`…), which are for the compiler and
  for trees still being built. A collation is made once per run (`defaultCollation`; a
  comparator is not safe for two runs), and the codepoint collation is nil, so that the
  shorter ways stay open. A function with an optional collation takes `ctxCollation`.
  *A test* (predicate, assertion, xs:alternative) is taken by `EffectiveBoolErr`, never
  by `ToBool`, which has an answer for everything: `b[(2, 3)]` matched every b.
  `evalMade` keeps the value of `xs:T('literal')` on the call. A date, duration, QName or
  binary atom is one allocation with its `atomExt`. Tests: `TestMapCharsMatchesDefinition`, `TestDistinctPlainNodes`,
  `TestNodeArgumentsOfFunctions`, `TestBodyValueMatchesTree`,
  `TestInnerContextsKnowTheOuterOne`, `TestMadeOfLiteral`,
  `TestPatternsHaveTheStaticContext`, `TestDefaultCollationEverywhere`,
  `TestPatternPredicatesHaveABooleanValue`, `TestTestsHaveABooleanValue`.
- **Round 76's rules** (functions and the dynamic context, XSLT 3.0 §5.3.4, compared construct by
  construct with another processor). *xsl:with-param* values are `withParams`: evaluated
  in the context of the instruction, before mode, template rule, merge group or scopes
  change for the callee (`supplyParams` in `invokeRule` and `invokeTemplate`), and once,
  however many nodes xsl:apply-templates selects (`many`); a nil one means no parameters,
  and the paths without any must stay free of it. Whoever invokes a template hands the
  VALUES on. *The current template rule* is absent (`eng.applyStack` nil, XTDE0560) in
  xsl:iterate, xsl:for-each-group, xsl:merge, xsl:source-document, xsl:analyze-string and
  the content of xsl:sort and xsl:merge-key (§6.7); the mode only in xsl:sort (§6.6);
  captured substrings are empty in xsl:non-matching-substring. *A function called
  dynamically*, an inline function included, has none of the host's part of the context
  (`xpath.Context.HostAbsent`, `absentInItems`): a new function of that part goes into
  that table. `eng.ambiguous` is on-multiple-match="fail", for xsl:next-match and
  xsl:apply-imports too. An argument of a stylesheet function that cannot be converted
  has the error of its atomization or cast (`DeclaredTypeError`). `NodeSet.first` is the
  first item, not the first in document order. *Prefixes*: math:, map:, array:, fn: and
  xs: mean what they are bound to, and only unbound the namespaces they usually stand
  for. Whoever checks the names of an expression (`NameUses`) calls `NameUse.Rebind`
  for a function, which writes the namespace into the expression, so that nothing
  asks during a run; a QName from a string takes `Context.prefixURI`. *Numbers*: `NumberInSequence`
  (numberseq.go) is THE place for further numbering sequences, of format-integer,
  format-date and xsl:number. `Template.lastName` keeps rules of another name from being
  matched where a mode has too few for an index (`rulesNamed`). *Items that are no nodes* (maps, arrays,
  functions) reach every place nodes do: simple content atomizes them (`sequenceFromBody`),
  xsl:copy and the built-in rules hand them to `emitSequenceValue`, which flattens arrays
  for a tree; a result with an item-separator (NoAtomicMerge without KeepDocItems) IS a
  tree. *Comparing values*: `CompareAtomic` answers for some pairs no operator
  compares (a date and a dateTime); what may be compared is `cmpTypeError`'s to say, by
  classes `OrderClass` (lt). xsl:sort and xsl:merge-key gather the types of a column in
  `sortColumnTypes` (XTDE1030, XTTE2230 for a pair lt has no answer for) and take a
  number from the value, never from its text (`sortNumber`). `KeyString` marks what is
  no string with a NUL, so that a collation leaves it alone (`KeyIsText`); the values of
  a composite key are folded one by one. *Lexical spaces*
  of names, languages and doubles are read by functions (`xmltree.IsNCName`, `IsName`,
  `IsNmtoken`, `xpath.IsLanguage`, `isDoubleLex`), never by a regular expression; their
  definitions as such stand in lexscan_test.go. Differences to the other
  processor that the text settles: current-merge-group#0 has no value, `current()` in an
  inline function is the item of the expression. Tests: itemkinds_test.go, norule_test.go,
  withparam_test.go, numberseq_test.go, valueorder_test.go, valuepairs_test.go.
- **Round 77's rules** (stylesheets from the field: DocBook, SchXslt, the rules for
  electronic invoices, compared with another processor). *Host values*: one that does
  not fit the type of its parameter is XTTE0590 (`givenParam`), an expression that does
  not evaluate an error. *Global variables*: one nobody refers to (`VarDef.unread`,
  `markUnread`; by any name in any module) is not evaluated; one that fails with an error
  about its value (`ofValue`) is an error for whoever reads it, and no xsl:try catches it (`ofGlobal`; `eng.globalErrs`, which
  also marks those being evaluated), and none in a pattern (§2.14, §5.5.4: `matchPattern`
  drops the pending error). `A or B`, `A and B` with such an error in A take B where it decides
  (`decidedByRight`; XPath §3.8), but not under 1.0 behavior. `ValueError` lists the codes:
  never limits, cancellation, fn:error. *generate-id*: `d<tree>n<order>`, trees numbered in
  the order met (`TreeIDs`, treeid.go, shared with nested fn:transform), never an address.
  *fn:serialize* has all parameters of its methods (`serParams`, `serNode`); sercheck.go
  holds the checks shared with the host.
  *Patterns*: `maySelect` asks the last step's node test before an expression pattern is
  evaluated, `LastNames` files such patterns by name too, and one `anchorsOf` calls
  `anchorsAll` is evaluated once, from the top. A new kind of expression says "may" and
  has no names. Contexts there are lent (`scratchCtx`/`giveCtx`). `posNumber`: a predicate
  that may be a number depends on the position.
  *Names*: `NameUse.Rebind` writes the namespace of a prefix into the name test when the
  stylesheet is compiled (`inStep`; `fuseSlashSlash` copies a step, so it notes the copy).
  `ArgStack.names` (nameindex.go) lists the elements and attributes of one document by
  name after twelve walks of `//name`; read only, for finished trees whose root is a
  document. *White space*: a stylesheet module's tree is not copied for a run any more
  (`Context.HomeDoc` is asked for by `ReadHomeDoc`); long strip lists are looked up
  (`spaceIndex`, which must keep the order of precedence of the scan). `NewBool` hands out
  shared atoms: never changed. `parseAVTWith` and `onlyCommentsBetween` walk once.
  *Files*: `fileuri.Join(dir, ref)` is THE way from a reference written in a document to a
  file (file: URIs in every form, absolute paths, `%20` in relative ones): never
  filepath.Join. `xml:base` counts for xsl:import and xsl:include (`embeddedBaseDir`, from
  the element up to the entity it is written in; another scheme than file is passed over).
  *Places*: a `CompileError` made with `errAt` knows its element, and `Module()` the file
  of an element outside the first module (`registerModule`: every reader of a module
  registers it with its path); it becomes `Diagnostic.Document`. An error out of a
  stylesheet that fn:transform ran goes through `inNested`. *Kept between the runs of one Stylesheet*: the stylesheets fn:transform compiled
  (`nested`, nestedsheets.go) and, from the second run that reads one on, the documents of
  doc() (`kept`, keptdocs.go; not under schema awareness, which writes types into them).
  Both hold only while every file that was read is unchanged (`settledStamps`: a file
  changed within the last seconds is not trusted), and for a run whose guard allows them
  all; `fsaccess.Log` says what a compile or a parse has read, so a new way to read a file
  goes through the guard. Nobody writes to a kept document.
  Tests: unreadglobal_test.go, logicerr_test.go, treeid_test.go,
  engine/filerefs_test.go, nestedsheets_test.go, keptdocs_test.go, serialize_params_test.go,
  nameindex_test.go, spaceindex_test.go, homedoc_test.go, textmerge_test.go.
- **Round 78's rules** (loops over values, 1.0 behavior, variables of text). *Nodes for
  atomic items* (loopnode.go): the text node that is the context item of a loop over
  atomic values is used again for the next item while `eng.captureGen` has not moved
  (`GO_XSLT_POISON=1` gives every item its own); whoever keeps a context node beyond an
  iteration goes through `ContextCaptured`, like a frame. So does the `itrNext` of an
  xsl:iterate (`patState.next`). `atomBlock` makes the integers of a long range in blocks.
  *The shorter ways under 1.0 behavior* (XPath 3.1 §3.7.2, `BC10`): `loopTest`, the
  `lookupPlan`s, `scanPlan` and `fastGeneralEq` answer there too. Three things differ and
  each has its place: an ordering compares fn:number of both sides (`loopNode.order`,
  `column.numbers10`), one single boolean makes the other side a boolean, also where that
  is empty (`bool1`), and a function takes the first of several items where 3.1 has an
  error (`lookupPlan.allowed` declines plans by generate-id). `remembers`, `pageRange` and
  the comparison with a range still decline. The tests of all four run every case both
  ways; the generator (gen_test.go) writes every third expression with 1.0 behavior.
  *Variables*: `VarDef.plainText` marks a content that makes nothing but text
  (`textOnly`, no disable-output-escaping, no @as): document and text node are one
  allocation (`xmltree.NewTempText`), without a step through a tree; `NewTempDocument` is
  the general one. Neither is numbered less than any other temporary tree. *Frames*:
  `Template.keeps` (parameters, a local variable compiled in its body, a tail call) sends
  a rule or a call through `runFramedTemplate`, which recycles the frame under the
  `captureGen` rule; an instruction that binds a variable without going through
  `compileVarDef` must count itself in `compiler.localVars`. xsl:for-each recycles its
  frame per item. *Sets*: a union hands on an operand's own set where the other is empty
  (a cut: read only), `filterCandidates` and `predsKeep` gather candidates in lent arrays,
  which must not leave the call. *xs:anyURI in XSD 1.0* (`validAnyURI10`): what XLink §5.4
  escapes is allowed, the space included (Datatypes 1.0 §3.2.17.1); a backslash is not,
  by the W3C suite. *xs:redefine*: only the reference of a redefined component to itself
  means what it was (`isRedefinition`, in 1.1 for a group not within an xs:element:
  `selfReferences`), every other one the component as it is now; a document included in one
  place and redefined in another gives the redefined components in either order; that a
  group is a restriction of what it was is asked once all groups are there
  (`checkRedefinedGroups`: in 1.1 by `contentSubset` with `sequences`), and a choice without
  members restricts every choice (`reading10.nothing`). 2,460 schemas from the field (OGC,
  DITA, invoices, tax documents) get the verdict of a second validator. Tests:
  multidoc_test.go, loopnode_test.go, textbody_test.go, looptest_test.go,
  lookup_test.go, compare_memo_test.go.
- **Round 79's rules** (SchXslt, stylesheets of the npm registry, notations of values).
  *Notations*: a string becomes a number only through `parseNumber` (xs:double, INF beyond the
  largest value) and `NewDecimalFromString`: never strconv.ParseFloat or big.Rat.SetString on a
  text of the user, which read 0x1F, 1_000, 1/2 and Infinity as well.
  `parseDurationValue` knows which components its type has (P0M is no xs:dayTimeDuration).
  `ietfScanner` is the grammar of fn:parse-ietf-date, production by production. Compared with
  another processor on tens of thousands of changed literals of every type and picture.
  *XSD 1.0's own lexical spaces* are asked for in `yearZeroOKSimple` (the year 0000, "+INF"),
  xs:anyURI too (`validAnyURI10`; before, only the values of an enumeration were).
  *Loops as values* (bodyvalue.go): an xsl:for-each whose body gives a value (Round 81:
  its `shape`); inside a typed body it fills a `valueList` instead of a tree, and
  with `itself` (`<xsl:sequence select="."/>`) the sorted list is the value. A `sortMemo`
  (sortmemo.go) keeps the last list sorted by keys that depend on the node alone
  (`Parsed.OfNode`, `fixedOrder`): the same list again, or a part of the result, is not
  sorted again. `orderAsPart` says that the columns compare alike in a part: a new way to
  compare a column that depends on the OTHER keys of the list must clear it.
  *What is not read says so*: an http(s) location where only files are read is
  `fileuri.ErrRemote`; `compiler.absentType(name)` is the type nothing declares (one per
  name; ask `st.absent()`), and its message names the schema document that was not used.
  *XHTML's entities* (xmltree/xhtmlents.go): a DTD named by one of XHTML's public
  identifiers and not read supplies its 248 characters (XML 1.0 §4.2.2); entities are looked
  up with `dtd.lookup`, never in the map. Tests: numberlex_test.go, sortmemo_test.go,
  anyuri_test.go, xhtmlents_test.go, `TestBodyValueMatchesTree`, engine/remoterefs_test.go.
- **Round 80's rules** (output, resources). *Prefix normalization* (html and xhtml with
  html-version 5): an element of the XHTML, SVG or MathML namespace is written without a
  prefix, so its own declaration of a default namespace must go (`bare`, serialize.go), or
  there are two `xmlns`. `TestSerializedNamesSurvive` parses what is written for random trees.
  *Arithmetic*: an empty operand gives the empty sequence, whatever text is beside it
  (`besideNothing`; XPath 3.1 §3.5). *Resources*: a resolver that has no answer says why
  (`xpath.ResourceErrors`, `WhyMissing`): whoever reports FODC0002 or FOUT1170 adds it; a new
  place in a resolver that gives up sets `why`, through `fsaccess.Reason` (no path of a file
  the guard refuses, the same words on every system). `Guard.Collection` is THE reader of
  "dir?select=…;recurse=…;on-error=…", for stylesheets and XPath alike; a file that is no
  document is an error unless on-error says otherwise, never left out in silence.
  `uri-collection` reads no document. In a standalone expression too, one URI is one node.
  *Whose error it is*: a source document that cannot be parsed goes through `xslt.SourceError`
  (phase "parse", `Diagnostic.Document` its URI or "Source"), never under the stylesheet's
  name. *What a message says beyond the defect* (`internal/xpath/messages.go`,
  `internal/xslt/suggest.go`, `internal/xsd/hints.go`: the value that did not fit, the place in
  the expression, "did you mean", the values allowed) is worked out only for an error that is
  reported: in internal/xsd it is `Error.more`, which `stampLoc` asks, for many an error of a
  union's member is never seen; no path that succeeds may pay for it. *All errors*: in the
  validator one defect does not hide another, so a check that fails goes through `soft` and
  the next one follows (attributes, keys and keyrefs, text beside children), unless what
  follows would only be a consequence of it. `TestEveryDefectIsReported`,
  `TestInstanceMessages`, `TestCLISourceErrors`, messages_test.go. *All static errors* of a
  stylesheet come from a SECOND compile, made only after one has failed
  (internal/xslt/allerrors.go; `CompileOptions.AllErrors`, which the facade sets):
  `compiler.found` is nil in the first one, which alone decides whether there is an error and
  which. A new check may return its error as ever; where going on makes sense it asks
  `c.found.add`. `TestAllStaticErrors`. A schema has the same (internal/xsd/schemaerrors.go,
  `MoreErrors`, called by the facades): a check of the schema as a whole that can go on after an
  error asks `c.goOn(err)`, which is false in the compile that counts; `startComponent` and
  `endComponent` keep quiet about components that refer to wrong ones. An error about a child is
  `invalidAt(ch, …)`, never the place of its parent. `TestAllSchemaErrors`.
  *User-defined data elements* (`isDataElement`; §3.7.3), EXSLT's func:function among them, are
  ignored with all they hold: a new walk over the modules leaves them out.
  `TestDataElementsAreIgnored`.
- **Round 81's rules** (functions, maps and numbers in everyday stylesheets). *Lists*
  (bodyvalue.go): `shapeOf` says of a typed body, once when it is compiled, whether its
  value can be gathered in a `valueList` (`listValues`; `listText` with text nodes among
  the parts): any number of variables, xsl:sequence, xsl:if, xsl:choose, xsl:for-each,
  xsl:iterate, xsl:next-iteration and xsl:break. An instruction added to `shapeOf` is
  added to `gatherInstr`, which counts its steps like an executed one
  (`TestBodyValueMatchesTree`); the old `forEach.valued` is `forEach.shape`. The
  parameters of xsl:iterate are a slice in the order declared (`itrIterate.run`).
  *Without @as* a function returns what its body makes: a single xsl:value-of is a text
  node, never a string (`TestUntypedFunctionValues`). *Moved, not copied* (graft.go): an
  element that a function or a typed template has just made, and that nobody else can have,
  is put into the content itself where a copy would be. `markNewNodes` marks the
  xsl:sequence whose select is made of calls only (`Parsed.OnlyCalls`) of functions whose
  bodies only construct (`makesNew`); for a typed template `patState.made` names the tree
  its value was built in, and `instrValue`'s caller and `gather` set it to nil for a value
  that comes from anything called. Whoever returns a value from `bodyValue` another way sets
  it to nil too. Declined with packages, disable-output-escaping and into a collector. `graft`
  must leave the state `emitNode`'s copy has; `TestGraftedElementsAreLikeCopies` compares
  the two (`disableGraft`). *Frames*: an `inlineFrame` that is `ready` takes only the
  arguments anew; a let expression uses `scratchCtx` and `takeScope`, and gives them back
  only while `ArgStack.captures` has not moved (`TestLetScopesUsedAgain`). *Numbers*:
  `smallRange` hands out a part of one array for ranges between -16 and 1023: like every
  sequence never written to (`TestSharedRangeStays`). `pickOfTwo` (`max(($a, $b))`),
  `aggregateNumbers`, `distinctIntegers` and `numericKey` must give what the general way
  gives (numberseqs_test.go). *current-group() of maps and atomic values* gives the items
  themselves, not the nodes that carry them through the grouping (`population`).
  *Nodes for integers* (loopnode.go): their digits share blocks of 256 bytes.
  `fragAsSequence` hands out the children of a collector as the set: nothing may be put
  into a collector after that.
  *Arithmetic within arithmetic* (numexpr.go): `evalNumber` gives an operand as a `number`
  (integer, decimal, double) without an atom; `BinaryExpr.lean` and `CompareExpr.numbers`,
  set by the parser, say where that pays. It must give what the general way gives, errors
  included: products of doubles are written `float64(a*b)`, an untyped node is a double
  within arithmetic only (in a comparison the types decide), and 1.0 behavior declines
  (`TestNumberExpressionsMatchSteps`). `callAt` is `$m(…)`/`$a(…)` with such a key. The
  arguments of a dynamic call of a function that is `readArgs` are on the ArgStack.
  *Arrows* are calls when parsed (`$a => f($b)` is the `FuncCall` f($a, $b)); an
  `ArrowExpr` is only left for chains longer than `maxArrowCalls`. *`($a, $b)[1]`* evaluates
  no more than it needs (`SequenceExpr.first`, `TestFirstOfSequence`). *Patterns of plain
  text* (`Regex.text`, set where a Regex is compiled) are looked for as text
  (`TestPlainTextPatterns`).
  *Local variables that fail* (failedvar.go): an error about its value (`ofValue`) waits in a
  `failedVar` for whoever reads the variable (§2.14), and an xsl:try that does not contain
  the declaration does not catch it (`patState.trys`, `ofOuter`). Whoever reads a scope frame
  directly takes the value through `localValue`. Of a variable nothing refers to, only a type
  error is raised (`TestFailingLocalVariables`).
- **Round 82's rules** (Schematron of the EU's procurement notices through SchXslt, parameters
  of the host). *Names of parameters*: `hostParam` (document.go) is THE lookup of what the
  host gave: `{uri}local`/`Q{uri}local`, else the local name alone, for a parameter in any
  namespace (before, a namespaced name was ignored without a word). A static parameter takes
  the host's value when the stylesheet is compiled (`CompileOptions.StaticParams`, from
  `Params` and `ParamExprs` of the Request): use-when, shadow attributes and the run see the
  same. fn:transform gives exact names (`{}local`). `TestParameterNames`. *Lists of
  literals* (`SequenceExpr.literals`): `('a', 'b')` is ONE sequence of atoms for all runs,
  read only like every sequence; `atomsOf` hands out such a sequence as its atoms, so only for
  one who reads them. `plainStringList` (`@code = ('a', 'b')`) and `indexOfString` must answer
  as the general way (`TestPlainStringGeneralMatchesGeneral`, `TestLiteralLists`). The pattern
  `root()` is decided without a call. An xsl:map-entry's content is a value like a function's
  body (`mpEntry.valued`/`shape`). `copiedNS.list`: elements that share an `NSList` with no
  declaration above them have one scope, worked out once. `ArgStack.takeItems`/`keepItems` lend
  the array a predicate gathers items in: a copy of the final size leaves it, never the array.
  *Graft*: a typed template's result that goes into the collector of another one becomes that
  one's own (`emitOn`), so it can still be moved further up; `patState.made` therefore also
  stands for the value of an xsl:call-template (`runTemplate` with `out` nil sets it), and
  whatever returns such a value from anything else sets it to nil. `varKey` remembers `clark` of
  the variables of a run. *Desktop*: `internal/runs` runs what a tab describes; references start at the file they are
  written in, and at the project directory only if something is missing there (projects written
  before). Tests: runs_test.go.
- **Round 83's rules** (sixteen everyday programs: breadth-first search, Huffman codes,
  parsers, spreadsheets, Markdown; compared with another processor). *A lookup of one key*
  (`lookupOne`: `$map?key`, `$array?1`) hands out the stored value itself, its capacity cut:
  read only, like every value handed out; a computed xs:double is no position. *Small
  arrays* come from `newArray` (members and array in one allocation), to be filled before
  anybody sees them. *Gathering items*: `ArgStack.takeItems` lends an array, `itemsValue` or
  `keepItems` gives a copy of the final size and takes it back; the lent one never leaves
  (`evalForOver`, `evalSequenceFrom`, predicates; one that keeps every item hands out its
  input). A loop's variable is bound in a scope of `takeScope`, given back by `giveBinding`
  while no context was captured. *Arguments on the ArgStack*: `argStackSafeOf` for map: and
  array:, all of math:; the rule of `argStackSafe` holds. A range between literals
  (`RangeExpr.fixed`), `fixedRange`, and one ASCII character (`asciiStrings`) are shared values.
  *Grouping keys* that are numbers are filed by `NumericGroupingKey`, never as text; it and
  `dvBucketClass` file by the same `numericKey`. The nodes that stand for a population of
  values come in blocks (`xmltree.ItemTexts`), since a population is used as one.
  *xsl:message and xsl:assert* are parts of a `listShape` without a value, and
  xsl:for-each-group is one (`fegInstr.shape`); simple content (`sequenceFromBody`: xsl:value-of,
  xsl:attribute) is gathered the same way where `shapeOf` knows the body. The signature of a
  function item made of an xsl:function is worked out once per declaration (`FuncDef.signature`).
  *Strings*: fn:tokenize gives atoms made in blocks (`stringAtoms`), `joinValue` takes strings and
  atoms as they are, one printable ASCII character is a shared atom (`strResult`): a function's
  string is a Go string or an xs:string atom, two forms of one value, which tests must not tell
  apart. *format-integer* reads an integer of 64 bits without big.Int and keeps its last picture
  (`digitPatternOf`). *Two equal global xsl:param* of one module are XTSE0630, settled by a
  declaration of higher import precedence; XTSE0580 is for the parameters of one component.
  *Merge keys* follow xsl:sort (§15.5): several values, counted after atomization, are
  XTTE1020, under 1.0 behavior the first one counts (`mrgValueKey`). *Messages*: an element whose
  type is xs:error, and a content model that needs one member of an empty xs:choice, say so.
  Tests: lookupone_test.go, group_numbers_test.go, formatinteger_test.go,
  static_rules_test.go, `TestBodyValueMatchesTree`.
- **Round 84's rules** (identity templates; copyahead.go in internal/xslt). *Copied ahead*: where
  a mode's rule for elements is the identity template, or `on-no-match="shallow-copy"`,
  `applyToNodes` looks ahead by name whether another rule can match anything below an
  element, and if not copies it in one step (`copyRules`, once per mode in `modeRules`;
  `copyAhead` in patState remembers the last search, so that a tree is not looked through
  once per level). The result must be that of the rules, to the byte
  (`TestCopyAheadMatchesRules`, `COPYAHEAD_GEN=20000 COPYAHEAD_SEED=n`); the steps are counted
  as if they had run (`copyWhole`). A new property of a rule, of xsl:copy or of
  xsl:apply-templates that changes what they do goes into `copyBody`; one of a pattern into
  `Pattern.MayKinds` and `LastNames`. Declined: schema awareness, packages, typed modes,
  streaming, parameters, a collector as the destination. `modeRules.typed` is what a mode
  asks of its nodes, so that `applyToNodes` looks a mode up once (`rulesOf`). *Borrowed*
  (borrow.go): where only texts leave a run (`Entry.SourceMemory` is set), an element of the
  source copied into a FINAL result (`tempOutputDepth == 0`, no list of items) is a node of
  its own with the lists of attributes and children of the original (`Node.Borrow`,
  xmltree/borrow.go). Nothing below it may be changed or asked for its parent's place: an
  instruction that changes a copy afterwards sets `patState.lent` to 0 while it copies
  (`execCopyOf` for copy-namespaces="no"), the ChunkWriter does not descend into one, and no
  expression may see one: content that is looked at although the output state is final
  (xsl:perform-sort, `$err:value` of a message) is built with `execOwn`. Checked by the same test, which compares
  every address in the source before and after, and by `DOCUMENTS=1` in the DEFAULT mode
  (XSLT30_FULL=1 claims schema awareness, which declines). *xsl:try*
  takes back what an xsl:result-document in it wrote to the principal result (`undoResults`;
  XSLT 3.0 §8.3.1): new state that one leaves behind goes into `resultsBefore`. A secondary
  result that was finished before the error stays (try-022). What a failed
  instruction leaves behind is seen by whatever follows its xsl:catch: a cache is filled
  only by what succeeded (an index of xsl:key with nodes missing was taken for a whole one;
  now `keyState.failed`), and `TestTryRestoresTheContext` runs every instruction that
  changes the dynamic context and compares what is seen after it. Tests:
  copyahead_test.go, tryresults_test.go, trystate_test.go.
- **Round 85's rules.** *A run that is over* (cancelled, or out of steps) has no result:
  `budget.over` remembers it, `patternAnswer`, xsl:try and the two entry points look at it,
  for a pattern takes an error for "no match". Every `xpath.Context` made for an expression
  of the user gets an `Interrupt`: static expressions (`compiler.interrupt`, silent once the
  compile has ended, since function items of static variables live on), ParamExprs, and the
  tests and identity constraints of a schema (`xpathInterrupt`, which leaves by a panic: an
  error would be a false test). `TestCancelledEverywhere` cancels runs that would not
  end by themselves. The messages of a
  run that fails are in `Result.Messages` (`Entry.Messages`). ParamExprs are evaluated once
  (`ParamResults`). A retrieval ends with the call it is made for (`netfetch.Fetcher.Until`, set by
  `guardUntil`; `Fresh` does not take the ctx along), and whoever takes "not retrieved" for an
  answer (doc-available, xs:include) relies on the ctx being asked once more at the end.
  *What small inputs can do*: nesting of expressions times recursion is one count per run
  (`ArgStack` depth, `maxNesting`), a chain of operators has `maxChain` links, walkers of nested
  arrays and maps carry their depth; every eighth call of a function that is one expression is
  a step (`enterCall`), attribute sets count theirs. A constant may be worked out when it is parsed
  only if it is short (`fixedRange`). In internal/xsd, whatever walks unions, substitution groups,
  type chains or groups visits each component once (`SimpleType.scan`, `anyBasic`; modelsize.go
  refuses more than 2^21 particles): a new walk does too (`TestSmallInputsStayBounded`,
  `TestSmallSchemasStayBounded`, `TestChainOfUnions`). `Guard.clean` gives the path that is judged
  AND read: never read the one that was asked for.
  *Static expressions* (§9.7): their functions are those of `staticEnv.HostFuncArity` and
  XPath's; the value of a static variable is worked out once and is the one the run sees
  (`settleStaticDecl`), unless a function item is in it: that holds the counters, the documents
  and the cancellation of the compile, so every run makes its own (`hasFunction`,
  `TestStaticValuesOfConcurrentRuns`, with -race); one current time for all of them
  (`compiler.now`).
  *Tables* that only some runs need (functions, schema for schemas, elements of XSLT, regular
  expressions: internal/lazyre) are made on first use, under a sync.Once: none goes back into `init`.
  *Assertions* (internal/xsd): `xpath.ReadsOf` says what a test can read below its element, and
  `assertTree` copies no more. A new kind of expression, step or function says "all" there until
  it is listed (`TestAssertionCopiesMatchWholeOnes`, `ASSERT_GEN=40000 ASSERT_SEED=n`).
  *Lax validation* goes on below an element that nothing declares (§25.4.1.1), but without any
  imported schema nothing is assessed and nothing annotated (stream-013).
  *Streaming*: what a skipped subtree holds is checked for well-formedness; a predicate is
  streamed only if it cannot be a number (`Parsed.YesNo`); a node copied out of a record carries
  its accumulator values (`Carried`); `nodeFlagIncomplete` marks what is not read or not finished
  yet, a collector being filled included (`FinishCollector`), and `changingTree` keeps every memo
  away from it.
  *Shorter ways in internal/xpath*: `GrowAs`/`Grown` (growas.go) lengthen a typed list in place
  for its next version, `sortkeys.go` compares columns of one type, regex_table.go and
  regex_row.go answer patterns that are a set, or a row of sets, of characters without RE2 (a row
  only where every repetition ends for certain: `runeSet.meets`), and all of them must give what
  the general way gives (round85_test.go, growas_test.go, regex_row_test.go). `setOf(n)` is a
  `NodeSet` of one node as an Object, in ONE allocation; its array is read only like every set
  handed out. `asObject` as destination of `evalPathInto` allows it.
  *Texts put together* from several xsl:value-of or literal texts in the final result live in a
  `TextArena` (xmltree): only the last value may grow, and a node's older value stays as it was.
  `nameResult` keeps the strings of fn:name by the name's pointer.
  *Memory* (internal/xmltree/maxstring.go, internal/xpath/maxstring.go): a process that runs out
  of it cannot be recovered, and a short expression doubles a value forty times over. Whatever
  puts strings together asks `xmltree.CheckString` BEFORE it makes the result, whatever puts
  sequences or arrays together `checkJoined`; both panic with a `LimitError`, which the
  facades (`panicDiag`) report as XPDY0130 and no xsl:try catches. A product of integers, and
  any arithmetic of decimals, beyond `maxNumberBits` is FOAR0002. `TestLongestString`,
  `TestLongestNumber`, `TestLongestStringDiagnostics`.
  *Packages* (XSLT 3.0 §3.5, §3.6): each has static variables of its own
  (`pkgStatics`, `staticsOf`); the types of an overriding component are compared by
  `SameSeqType`/`identicalTypes` (§3.5.3.3), never by their text; `overridesFunction` says
  where `xsl:original` may be called; an abstract component has parameters at most
  (`checkAbstract`; white space is no content); a function is visible to xsl:evaluate if its
  package `shows` it. `checkUseAccumulators` (XTSE3300) asks at the end that every accumulator
  named exists, never that it is streamable: the W3C suite names others.
  *Constructor functions* of the types a schema declares are looked for wherever functions are
  (`schemaConstructor`: function-available, function-lookup, `name#1`), and `Q{}t(…)` keeps its
  empty namespace. *Lax assessment* of an undeclared element checks its attributes too
  (`laxAssessSubtree` with `laxType`; laxassess_test.go).
  A terminating message is evaluated once (`msgFailed`). Tests: pkgrules_test.go.
- **Round 86's rules** (joins written as loops, arrays used as vectors). *Alternative forms*
  (rewrite.go): `some`, `every … satisfies (A or B)`, several bindings and
  `for … return if (T) then E else ()` (`quantForm`) are evaluated as predicates, which the
  indexes answer. The rule of Round 30 holds: an error in that form is never raised, the
  expression as written is evaluated instead. So nothing that may call a function of the
  stylesheet or a function item goes into such a form (`callsOut`): it would be called twice, at
  every level of a recursion, with its messages (`TestErrorsInRecursiveLoops`, `TestErrorsInRecursion`: a new shorter way that gives up goes in there); the body of a
  `for` is evaluated outside of it (`evalJoin`). A loop is run in the other form once it was long
  (`quantForm.long`, `forEach.long`). A test that reads the outer context item gets it
  through a variable no expression can name (`outerFocus`, bound by `withFocus`); `both` puts a
  comparison a lookup can answer first, and a value comparison goes into the filter form like a
  general one. `fn:filter` with an inline function is such a predicate too (`filterOver`), for a body that
  gives one boolean whatever it reads; `$y?key` becomes `?key`. `ownFocus` (a predicate's position, last, variables and current() are its own)
  is for `focusFree` ONLY: a memo by the start of a path (`valueOnly`, `stepsOnly`) must not
  use it, for the variables may change. `loopTest.keepLong` puts the value of a long operand
  into the comparison as a literal, so that its index is kept for the loop. *Loops with one
  test* (internal/xslt/loopjoin.go): an xsl:for-each whose body is one xsl:if, or one xsl:when
  without xsl:otherwise, and without xsl:sort, is the loop over `S[T]`; on an error the loop as written runs. What could
  tell the two apart declines there: position(), last(), current(), anything that hands the
  focus on. A new instruction or function that reads the position goes into `readsPosition`
  (`TestLoopJoinMatchesLoop`). *Arrays* (arrayput.go): from `arrayPutMin` members on array:put,
  array:remove at the end and array:subarray from 1 keep the old members and a radix tree of
  the changes; nothing in either is written once handed out. Read a member with `Get`,
  all of them with `Members()` (which makes the plain slice once), never through `a.members`
  alone. `MatchMemo` tests only what differs, in both directions (a removed change shows the old
  member again). `TestArrayVectorMatchesSlices`. *Chains of types* (internal/xsd): while the checks of compile
  run, `effMemo`/`effParts` keep what a type inherits; `noCollision` compares wildcards that list
  namespaces by namespace, not in pairs. *Positions in content*: whoever has to find
  what was added to an element takes `childMark(out).since(out)`, never the length alone: an
  attribute removes the zero-length text nodes before it (`TestCopyAfterZeroLengthText`; a run
  crashed on it).
- **Round 87's rules.** *Compiling a schema ends with its context* (`CompileContext`; `Schema.interrupt`
  during a compile, cleared at its end): `c.sch.poll()` stands at the start of every component and of
  every loop over all types, `pollSome` where one large component takes long; a new check of all types or
  of a content model asks too (`TestCompileStops`, whose context counts the questions). Enumerations are
  indexed before the literals of a restriction are checked against them (`indexEnums`). *Loops with
  several tests* (`joinedEither`, loopjoin.go): a body of several xsl:if, or an xsl:choose without
  xsl:otherwise, runs as it is, over the items for which one of the tests can hold
  (`xpath.WithEither`: the first comparison of each). In a predicate, a branch of `or` that is a
  conjunction gives its first comparison to the plan, which is then not `exact` (`eitherOf`). `placesOf`
  is functx's index-of-node, `. is $x` in a loop is a `loopIn` with `one`. `../i[position() <= $p]/@v`
  (`memoCut`, `cutPathOf`) is a part of what the steps select from all children: `childAt` hands out a cut
  of its list for a single predicate, read only. `lookupPlan.pos` (`rangeFirst`) is the range of
  `[position() < $n and @k = $x]`, in either order or as two predicates: it narrows the places the index
  is asked for, only among the children of ONE parent (`rangeOf`). *The nodes beside a group of siblings* are those beside its
  last or first one (`rememberedPath`; `TestAxisRunsOfSeveralNodes`). In XSD 1.1 a "}" that ends no
  quantifier is no regular expression (Datatypes 1.1 §G.3); 1.0 lists it as a normal character.
- **Round 88's rules** (stylesheets of the suite changed at random, compared with another
  processor). *A document node declares no namespace*: what a collector holds beside its
  children are items (a typed variable with an xsl:namespace), so every walk up for the scope
  of an element (`InScopeNamespaces`, `LookupPrefix`, `bindName`, `copyScope`) ends there; a
  new one does too (`TestNamespaceNodeBesideElements`). *A memoized function* (`cache="yes"`,
  `new-each-time="no"`) is looked up by its arguments AFTER their conversion to the types of
  the parameters (`convertArg`), which `bindArgs` then leaves alone. *xmlns=""* of a source
  element with a prefix is written (Serialization 3.1 §5; a QName in its content depends on
  it): `TestDefaultNamespaceUndeclared`, which also says where a copy inherits instead.
  A literal result element gets no undeclaration (`literalNamespaces`; spec bug 5857); the
  xhtml method undeclares prefixes under version 1.1 like the xml method.
  An attribute in the XSLT namespace is ignored under forwards compatible behavior like any
  other unknown one (§3.10); byte-order-mark applies to json and adaptive too.
  A whole predicate `. is $x` over a long list compares addresses after its first item
  (`loopTest.theOne`), never for a namespace node or past the carrier of a value.
  An error of a cast keeps the code it has (`castFailed`), so a message has ONE code
  (`TestErrorCodesStandOnce`); `bindArgs` writes `convertArg` out, for a call per argument shows.
- **A document is namespace-well-formed or refused** (internal/xmltree/nswf.go;
  Namespaces in XML §3, §5, §6.3, §7; XML 1.0 §3.1): undeclared prefixes, "a:"
  and ":a", two attributes of one name (as written or as expanded), misuse of
  xml and xmlns, a colon in a PI target. BOTH readers report it with line and
  column; the tokenizer itself stays as lax as encoding/xml and only notes a
  name written twice (`tokenizer.twice`, which sets `attrNS` so that the readers
  see it in their pass over the declarations). An undeclared prefix, and two
  prefixes for one namespace (`nameTable.twins`), are found where a name is
  resolved, once per name and scope, and put into `nameTable.bad`: whoever calls
  `element` or `attribute` looks at it. The known names are compared by pointer,
  so the table is never cleared within a tag. A scope is searched for a second
  prefix only if some scope of the document had two for one namespace
  (`noteDecl`, called wherever a declaration is read). A new check goes into these cold
  paths, never into the loop over tags. `restoreError` puts repaired 5th-edition
  names back into a message. `TestNamespaceWellFormed`,
  `TestAttributesUniqueMatchesDefinition`, `TestKnownNameSize`,
  `engine/namespacewf_test.go`.
- **What is not well-formed is refused** (internal/xmltree/wellformed.go; issues
  79 to 83): the XML declaration's grammar and place, a processing instruction
  called "xml", white space before attributes, references to and literal
  characters outside `Char`, what stands beside the ONE root element, the place
  of the DOCTYPE. The tokenizer reports it under `strict`, which the comparisons
  with encoding/xml leave off; a new check goes there, into a branch that is
  rare; `next` and `parseDecoded` react to the smallest change (up to 2 % of a
  parse by the registers alone: `sourceOf`, `pi`, `declaration`), so measure with
  perfab -ir. A serialized result tree may have several elements at the top:
  `xmltree.ParseResult`. `parseXMLDecl` is THE reader of an XML declaration (`xmlDeclOf` for a
  source); versions 1.x are read as 1.0 (§2.8). An external parsed entity with
  several elements is no document: wrap it, as `TestXMLConf` does. The DTD is dtd.go's (Round 52). Every rule has a case with a
  well-formed neighbour in `wellformed_test.go` (internal/xmltree, by both
  readers) and `engine/wellformed_test.go` (every way a document gets in),
  which run without the W3C suites; `TestXMLConf` counts the rest.
- **The rules of a mode are filed once per stylesheet** (`Stylesheet.modeRules`,
  modes.go, ruleindex.go): `modeRules` holds what `decide` and the rule index
  find out about a mode, made under its `once` and never changed afterwards,
  for concurrent runs read it. The first run files the rules after
  `ruleIndexCalls` nodes, every later one uses the index from its first node.
  What a run remembers of a node goes into its own `rulePicks`. It belongs to
  the Stylesheet, never to a global map. `TestSharedRuleIndex`.
- **Measured on the `schematron` workload and dropped**: an index of the
  elements by local name for `//name` (0.96 of the instructions, no time gained
  on a small document, 7 % on one of 2,000 lines for 18 % more memory: a path
  from the root is remembered per expression already, so each is walked once);
  compiling expressions to closures (the dispatch over the expression tree is
  2.4 % of the run); checking the step names once per path (1.4 %).
- **Elements share their list of namespace declarations** (`xmltree.NSList`,
  nscover.go): the results of a literal result element, the copies of one
  source scope and every deep copy of such an element point to ONE immutable
  extension (`nodeExt.shared`), also from concurrent runs of a stylesheet, whose
  `scopeNS` makes the list for the first element. `NSDecls` and `ScopeDecls`
  therefore give prefixes and URIs to READ: their nodes may have no parent and
  no order. Whoever hands one out as a node, writes to it or keeps it takes
  `OwnNSDecls` (the namespace axis does); `AddNS`, `SetNSDecls` and every setter
  of the extension (through `ext()`) copy first. A new direct access to `extPtr`
  that writes must test `shared`; whoever copies an extension clears it.
  `assignOrder` leaves the places of the shared nodes free, so that nodes made
  later sort as if they had always been there. `TestNSList`,
  `TestSharedNamespacesMatchOwn` (`disableNSList`).
- **A Document is shared by concurrent runs and never written to**
  (`engine.ParseDocument`; internal/xmltree/document.go, internal/xslt/document.go,
  `Schema.ValidateDocument`). Whoever has to change a source tree takes one of its
  own (`Document.Private`): `documentSource` is THE place that decides it (white
  space the stylesheet strips, a validation of the source); a new reason goes in
  there. Validation reads the text again when there is a DOCTYPE, whose external
  files it does not read. `NewDocument` copies a result tree into what parsing
  its serialization gives, or returns nil, and the result is serialized and
  parsed: anything the copy cannot say exactly makes it return nil
  (`treeCopier.bad`). `DOCUMENTS=1` runs the XSLT and XSD suites through
  documents: same verdicts, no node written (`fingerprint`), every result
  document compared with the parsed one. Run it after a change to anything that
  writes to a tree. `engine/document_test.go` (with -race).
  `engine.Node` (internal/engine/node.go) is the public way to read a Document:
  it wraps the internal node and must never hand it out, write to it or cache
  anything on it. `Entry.OutputAndDocument` (`finishBoth`) is `finishRun` plus
  `finishDocument` on one result tree: neither may write to that tree, the text
  is the one of a plain run (`checkBothForms`, DOCUMENTS=1), and it fails where
  one of the two would. `Limits.MaxOutputBytes` counts the larger form once.
  `engine/node_test.go`.
- **`TestRandomExpressionsMatchPlainEvaluation`** (internal/xpath/gen_test.go)
  writes random expressions and compares them, evaluated from one node after
  the other in one run, with the evaluation under `disableLazy`. After a change
  to anything an `ArgStack` remembers run it for a while
  (`EXPR_GEN=30000 EXPR_SEED=n`, two seconds per 400): it found what the
  suites and every aimed test had passed (`ArgStack.picked` is only the set
  just returned if it IS that set, by its array: a lookup within a predicate
  leaves its own). Each side parses its own tree, since the shorter way is
  decided once per expression; a new shortcut gets a form in the generator,
  and a mutation of it should be found. The longest comparison tests take every
  third case (`sampled`); `XPATH_ALL=1` takes all: the package must stay far
  below the ten minutes `go test` allows.
- **Never trust the locally embedded spec copy**
  (`test/conformance/xslt30-test/specs/xslt-lcwd30.xml` is a stale March-2015
  Working Draft, not the June-2017 REC) for a precise semantic question —
  fetch the live W3C REC text instead. This has mattered repeatedly.
- **Every failing conformance case is documented** in
  `docs/accepted-failures/{xslt30,qt3,xsd}.md` (status Accepted/Open plus
  the reason). `checkAcceptedFailures` (test/conformance/
  accepted_failures_test.go) fails a harness run on any failing case not
  named there in backticks — so a regression is loud, and a newly accepted
  failure needs a written reason. Remove an entry when its case passes.
- **Our own conformance cases** live in `test/conformance/localtests/`
  (`TestLocalXSD`, the W3C XSD catalog format, tracked in git): a rule of the
  specification that no W3C case covers gets a case there, with valid
  controls. They never skip, all must pass, and they are counted apart from
  the published numbers.
- **Regression discipline for any change touching conformance**: diff fail
  lists by **name**, never by count — a count-only diff can hide a real
  regression a fix elsewhere silently introduces. `XSLT30_FAILS=1` /
  `QT3_FAILDUMP=1` + `grep -o '^FAIL .*'` (unanchored — `t.Log` output always
  carries a `file:line:` prefix that `grep '^FAIL'` alone will miss). Always
  re-check the 4 floors after any change: default XSLT30, QT3, XSD 1.0, XSD 1.1.
- **Parallel-agent campaigns** (this project's standard shape for large
  conformance pushes): isolated git worktrees per workstream (symlink the W3C
  suite clones in, since worktrees don't carry gitignored files), each agent
  independently gated (build/vet/test + by-name floor diff) before merging,
  merged serially with real `git merge`/`git merge-file`. The one recurring,
  costly failure mode: a **zero-git-conflict merge can still be semantically
  broken** — two agents independently adding a same-named local/field/struct
  member in non-overlapping line ranges compiles fine as a duplicate
  declaration error, or (worse) doesn't even fail to compile and just
  silently drops one side's behavior. Always re-verify claimed fixes
  independently (don't trust an agent's own report), and after a clean merge,
  grep for the shared mechanism's call sites before trusting it.

## Status

- ✅ **Core engine**: full XPath 3.1 (typed atomic model, all operators, the
  F&O 3.1 catalog, maps/arrays/HOF) and the XSLT 3.0 basic processor
  (instruction registry, import/include loader, modes/tunnel-params, the full
  instruction set including packages/`xsl:use-package`/`xsl:override`).
  Add an XPath function: `internal/xpath/FNAPI.md`. Add an XSLT instruction:
  `internal/xslt/INSTRAPI.md`.
- 🟢 **XSLT 3.0 conformance** (`test/conformance/xslt30_test.go`, `TestXSLT30`;
  `XSLT30_BYVER=1` for a per-version breakdown; `XSLT30_FULL=1` additionally
  claims streaming + schema-awareness + backwards-compatibility together —
  see below):
  - **Default (basic processor): 99.9% (8,643/8,647)**. **Combined
    (`XSLT30_FULL=1`): 99.9% (12,304/12,317)**. (`date-018`
    expects 2026-12-23 to lie in the future: it fails since that day.)
  - `<test><package role="principal"></test>` catalog entries (347 cases)
    used to be hard-skipped unconditionally; the engine already accepted a
    top-level `xsl:package` as a module root and already fully implemented
    `xsl:use-package`/`xsl:override`/`xsl:accept` — only the harness's own
    recognition was missing. Per XSLT 3.0 §26's own Conformance clause,
    packages are **not** one of the six optional features (schema-awareness,
    serialization, backwards-compatibility, streaming, dynamic evaluation,
    XQuery invocation) — so unskipping them genuinely widens the **default**
    denominator too, not just the combined one.
  - `xsl:expose` is real (`internal/xslt/expose.go`): the §3.5.3.1 precedence
    (explicit name > declared `@visibility` > partial wildcard > `*` >
    private), XTSE0020/3010/3020/3022/3025, implicit modes, and it feeds
    `findExports`. Also in `expose.go`/`pkgcheck.go`/`link.go`: XTSE3050 (an
    accepted component redeclared outside `xsl:override`, or accepted twice),
    XTSE3060 for template rules in final/private modes, XTSE3008
    (`xsl:use-package` reached through `xsl:import`), XTSE3087/XTTE0590/
    XTSE3088 for `xsl:global-context-item`, XTSE3085 per package. An attribute
    set in an override REPLACES the set. Keys, decimal formats, accumulators,
    namespace aliases, named `xsl:output` formats and character maps are filed
    per package (`scope.go`), and only the principal package's UNNAMED
    `xsl:output` counts. A used package's globals have no context item. A
    namespace that is the result of an `xsl:namespace-alias` is not removed by
    `exclude-result-prefixes`. `fn:function-lookup` inside a used package
    sees that package's own functions (`pkgInst.lookup`), unlike a
    static `f#N` reference. XTSE3070 covers `as`, parameters (name/tunnel/
    required/type), context item and function `new-each-time`. Abstract components: a top-level package may
    contain none (XTSE3080 — declared abstract, or accepted as abstract and
    not overridden); an abstract component not accepted *as* abstract becomes
    hidden; evaluating an unoverridden abstract attribute set is XTDE3052; a
    used package's template is an entry point only if an `xsl:accept` said so.
    Accept precedence is explicit name > partial wildcard > `*`, last wins;
    `Q{}*` means no-namespace names. A global of a used package that fails to
    evaluate is only an error once read (lazy).
  - Genuine XSLT 1.0/pre-2.0 **backwards-compatible processing** (an
    `[xsl:]version` below 2.0 anywhere in scope — XSLT 3.0 §3.9.1) is real,
    not a flat XTDE0160 rejection: a claim switch
    (`Features.BackwardsCompatible`, `backcompat_property.go`,
    off by default, on under `XSLT30_FULL=1`) gates per-element-scoped 1.0
    comparison/arithmetic/conversion leniency (`xpath.Context.BC10`,
    threaded through every sub-context construction — a real, general bug
    this fix found and closed: it had been silently dropped in 4 places).
  - Reached through many iterative campaigns (parallel-agent worktree
    rounds, see the discipline above). Streaming, schema-awareness, and
    backwards-compatibility were all originally "rejected by design" (this
    file used to say so) — all three were built from scratch and are now
    real, load-bearing features (see their own entries below), not
    conformance-only paper capabilities.
  - **Unicode-version sets are run, with named exclusions**
    (`test/conformance/unicode_exclusions_test.go`): `regex-classes` (91 of
    120 run) and `unicode-90` (397 of 1,460 run) used to be skipped whole. Now
    only cases that cannot be judged are excluded, each with a reason:
    `unicode-version` (44 — the expected data is an old Unicode version's, and
    F&O 3.1 makes the version implementation-defined; the engine agrees with
    Unicode 15 code point for code point) and `suite-defect` (1,048 — the
    generated unicode-90 cases never pass their `charclass` parameter, so they
    test Ll; count cases with BMP-only totals; empty `<c>` comparisons;
    U+FFFE/FFFF as `c=""`). Running them found real gaps, all fixed: Unicode
    15 block names (`regex_blocks_ucd.go` from Blocks.txt 15.0; the XSD 1.0
    names stay as aliases), `{n,m}` above RE2's 1000 (falls back to the
    backtracking matcher), and three quadratic paths (regex recompiled per
    call — now cached; `x = $long` — hash index on the comparison node;
    `translate()` with a long map — indexed). unicode-90 is the slowest set
    (~4 min, ~3.7 GB: 50 MB data files); `XSLT30_U90=1` runs even the
    excluded cases. `test/conformance/unicode_categories_test.go` still checks
    every category escape against the suite's 9.0 data per code point. Other
    skips:
    `spec:XSLT20`-only cases, features not claimed in a given mode,
    `feat-not:*` cases that want a processor WITHOUT a feature we implement.
  - **Residual** (default 4 fails, combined 13; every one was checked against
    the REC in round 50, reasons in docs/accepted-failures/xslt30.md): network
    (`unparsed-text-2002/2003`, both pass with `XSLT30_NETWORK=1`), XInclude
    (`base-uri-052`, which contradicts it), a date gone by (`date-018`), and cases that contradict
    the REC: `accumulator-073`, `su-ascent-903`,
    `si-fork-953`, `streamable-100..102`, `sf-reverse-001`, `strip-space-009`,
    `validation-0201`. Streamability now
    also reports (definite, so XTSE3430): an instruction processed in 1.0
    compatibility mode (§3.9.1 — roaming/free-ranging), and an xsl:for-each
    whose select WRITES a descendant step (`//a/b`) over a consuming body;
    the union-of-striding-paths crawling case stays silent (sx-union). A
    streamable initial mode gives global VARIABLES (not params) no context
    item (XPDY0002, streamable-116).
- 🟢 **XSLT 3.0 guaranteed streaming** — real bounded-memory execution, not
  conformance-only. Streaming-only conformance **99.6% (10,398/10,442)**.
  - **Architecture** ("bound the tree, don't abstract the node" — the reason
    every prior attempt at this was rejected: `xmltree.Node` is a concrete
    struct referenced ~1,000+ times, no abstraction layer to swap in): a real
    incremental XML reader (`internal/xmltree/stream.go`) builds ordinary
    `*Node`s one record at a time, retaining only the ancestor spine (each
    node its OWN allocation: a shared slab is one GC object, so dead records
    in it would keep their children — and so the whole document — reachable;
    tried in round 10, caught by `TestStreamIsMemoryBounded`);
    `internal/xslt/stream_exec.go` (+ `stream_acc/group/fork.go`) dispatches
    the streamed case, handing each completed record to the **unmodified**
    ordinary buffered evaluator once materialized. A compile-time
    posture/sweep classifier (XSLT 3.0 §19/Appendix J,
    `internal/{xpath,xslt}/streamability.go`) decides whether a
    `streamable="yes"` construct is provably safe, raising `XTSE3430`-class
    diagnostics rather than ever silently mis-executing — deliberately
    fail-closed (over-conservative is merely incomplete; an unsound "yes" is
    the one unacceptable outcome).
  - **The memory guarantee is proven, not asserted**: input side flat ~2.0 MB
    peak heap across a 2–82 MB document range vs. ~630 MB buffered (313×);
    output side flat ~2.5 MB across 1.2–49 MB of output vs. ~355 MB
    string-returning (155×). `engine.TransformTo(io.Writer, Request)` is
    additive alongside `Transform`.
  - `system-property('xsl:supports-streaming')` reports a real, separate
    claim flag (`strmClaim`, default true) from the strict-enforcement flag
    (`strmEnforce`, only the conformance harness sets it) — a real caller
    gets genuine bounded-memory execution for a qualifying `streamable="yes"`
    construct regardless of whether strict enforcement is on.
- 🟢 **XSLT 3.0 schema-awareness** — schema-only conformance **99.8%
  (8,446/8,461)** under the `XSLT30_FULL=1` claim (not the default, which
  stays untouched by construction).
  - **Scope, resolved by the spec itself**: XSLT 3.0 §26.2 defines
    "schema-aware processor" as an exact, closed, three-item list
    (`xsl:import-schema`, real `[xsl:]validation`/`[xsl:]type` dispatch,
    handling real type-annotated input) — a **runtime-only** schema-aware
    processor (dynamic XTTE-class errors, no compile-time type provability)
    is spec-complete. §26.1 explicitly leaves XPath 3.0's *static* typing
    feature's interaction with XSLT unspecified and required by no
    conformance level — `static_typing`/`staticTyping` stay out of scope
    permanently, the one deliberate boundary of this whole effort.
  - **Architecture**: `xmltree.Node.SchemaType` is opaque data (a
    `{Namespace, Local, Complex}` triple `internal/xpath` compares but never
    resolves) because of the `xmltree ← xpath ← xsd` import-cycle
    constraint; every derivation/name-resolution question routes through the
    injected-hook seam (`xpath.SchemaTypeResolver`/`SchemaNameLookup`/…,
    implemented by `internal/xslt/decl_import_schema.go`'s `schemaAdapter`).
  - **The claim** (`Features.SchemaAware`, default false)
    exists because 31 currently-passing conformance cases explicitly require
    a **non**-schema-aware processor (`TestXSLT30SchemaUnawareCases` pins
    all 31 as a canary, checked in both claim states after any change here).
  - **Once open**: union-type
    atomization and casting-to-a-list-type both need the same
    compute-on-demand reframe list-type atomization already got (a
    documented once-thought architectural wall that turned out not to be
    one — the typed value doesn't need to be *stored*, only computed when
    asked for); a handful of `XTTE1545`/`1555`/AVT-schema-awareness edge cases.
- 🟢 **QT3/FOTS (XPath+XQuery) conformance** (`test/conformance/qt3_test.go`,
  `TestQT3`): **99.7% (22,420/22,478 applicable), 58 fails**.
  - **Harness philosophy**: this engine is a real XP31 processor (also
    embedding a real XT30 one), not an XQuery processor — the **only**
    category-level exclusion is a spec dependency this declared identity
    doesn't satisfy (`specApplies`: family+version+open-ended("+") match
    against the engine's actual identity, so an exact-older-version-only
    dependency whose tested behavior 3.0/3.1 changed correctly falls out of
    scope — e.g. `fn:tokenize`/`string-join`/`round` gaining new-arity
    overloads, `[true()]` becoming a legal array constructor). Every other
    dependency (schema, feature, xml/xsd-version, …) is genuinely attempted
    and scored honestly — this replaced an earlier, much broader
    pre-emptive-skip design that was quietly inflating the denominator;
    removing it exposed real capability that already worked (304 of 542
    newly-run cases already passed) alongside a real, now-visible residual.
  - **No harness-side skips left**: `assert-xml` (parsed-tree comparison,
    prefixes and whitespace significant, `@file`), `serialization-matches`,
    `assert-serialization-error` and `assert-permutation` are checked; a
    malformed environment source is left to the engine (FODC0002); an
    assertion the engine cannot evaluate is a fail; assertions run under the
    case's `xml-version`/`xsd-version`. Only `specApplies` and two
    unsatisfiable dependencies skip. Running them found and fixed:
    `fn:serialize` spaced adjacent nodes (SER 3.1 §2: only atomics); an
    element serialized out of its tree dropped inherited namespaces (§5);
    `analyze-string` nested groups by position, not by the pattern's
    parentheses (`asGroupParents`); `json-to-xml` lost `key=""`; a leading
    BOM in `parse-json`/`json-to-xml`; `xml:id` not ID-normalized at tree
    construction (XDM §6.3.3, also DTD ID/IDREF(S)); ranges clamped integers
    above int64 (`to` and its comparison fast path are now `big.Int`-exact;
    an over-long range is XPDY0130); the `xml` prefix unbound without a
    resolver.
  - `fn:transform` (F&O 3.1 §16.3.2) is real, standalone-callable, and
    XSLT-engine-backed (`internal/xpath/fn_transform.go`'s injected
    `TransformFunc` hook into `internal/xslt/fn_transform.go`), covering
    essentially the full option table (stylesheet-location/node/text,
    all four param kinds, initial-template/mode/function/match-selection,
    base-output-uri, delivery-format, serialization-params, the
    FOXT0001–FOXT0004 error family).
  - German month/weekday names for `format-date`/`format-time`/
    `format-dateTime` (`$language="de"`) are real, built from two small data
    tables — cheaper than expected since the existing width/case-modifier
    machinery needed no changes.
  - `fn:default-language()` honors a real host-configured default
    (`Context.DefaultLanguage`, threaded from the harness's own
    `dependency type="default-language"`) instead of hardcoding "en";
    `fn:local-name-from-QName`/`namespace-uri-from-QName` enforce the
    `xs:QName?` argument's singleton cardinality (XPTY0004 on a multi-node
    selection) like every other optional-singleton argument already does;
    regular expressions beyond RE2 (back-references, repetitions over 1000,
    the end of a string under the `m` flag) go to a backtracker of our own
    (Round 44).
  - Collation: `caseFirst=upper`, `caseLevel=yes`, `backwards=yes` (and
    fr-CA's default backwards) are real, layered over x/text's collators in
    `collLayered` (x/text cannot express them); `reorder=` is collreorder.go's; a `numeric=yes` substring match may not
    cut a digit run (`splitsNumber`). `format-*` `$place` honors Olson
    `Region/City` names via the embedded `time/tzdata` (DST and `[ZN]`
    abbreviations). `fn:analyze-string`'s result elements/`@nr` carry their
    schema type annotations. The QT3 harness honors an environment's
    `<collation default="true">`. German, French and Italian integer spellout
    (cardinal + ordinal, `format-integer` `Ww`/`o(...)` and the same tokens in
    `format-date*`) is native, in `internal/xpath/words_lang.go` (< 10^12);
    other languages come from `internal/cldr`.
  - **Permanent residual, do not re-attempt**: XQuery module loading
    (`fn-load-xquery-module-*`, no XQuery grammar exists at all);
    a live network fetch
    (`fn-unparsed-text-054a`: timeanddate.com now answers every client with
    403, so it fails even under `QT3_NETWORK=1`); `fn-transform-901/902/err-14` (each wants
    `fn:transform` to be *unavailable* — a genuine implementation
    necessarily contradicts them, the same shape as streaming-fallback
    above); ~20 cases that genuinely need XPath 3.0's full optional Static
    Typing Feature (static type inference over if/then/else branch unions,
    inline-function bodies, HOF signatures) — confirmed individually by
    reading each case's own `staticTyping` dependency, not assumed; a
    disproportionate feature for ~20 cases. The narrow, unconditional part
    of Static Typing this engine DOES implement (provably-empty axis steps,
    `ST-Axes*`) is gated behind an explicit `staticTyping` dependency via
    `xpath.ParseStaticTyping` — ordinary `Parse`/XSLT stay untouched, since
    the identical shape legitimately evaluates to an empty sequence outside
    that opt-in feature.
- 🟡 **XSD 1.0 / 1.1 validation** (`internal/xsd`, `test/conformance/xsd_test.go`
  `TestXSD` vs the W3C `xsdtests` suite). **1.0: 99.99% (39,399/39,401). 1.1:
  99.99% (41,550/41,553)** — `unsupported` is zero in both versions, so
  of-ran and of-applicable coincide; the 5 remaining fails across both
  versions are documented suite self-contradictions (disputed/`queried`
  status, TSTF-implementation-determined cases), not engine gaps.
  An EMPTY schema set compiles (built-ins only; `internal/xsd` `Compile(nil,
  …)` — the public model API `xsd.Compile` still refuses it): the instance is
  then governed by its own `xsi:schemaLocation` hints and `xsi:type`, which
  is how the 55 msMeta groups without a schema test run. XSD 1.0 only:
  `checkLateHints` (§4.3.2) — a NEW hint for a namespace already seen is an
  error; repeating an earlier (namespace, location) pair is not (addB163).
  Full feature set: facets, complex content models (groups/wildcards/
  substitution groups/extension/restriction), identity constraints,
  XSD 1.1 assertions + conditional type assignment, `xs:override`,
  `xs:redefine`, `xs:openContent`, multi-document import/include, a
  from-scratch XSD-regex grammar validator (also gates XPath's own regex
  compilation — see the QT3 entry), and the full "schema for schemas"
  structural self-validation. Run `XSD_PROGRESS=1 <bin> -test.run=TestXSD
  -test.v` (`XSD_ONLY`/`XSD_VERSION`/`XSD_SEQ` knobs) for live progress.
- **Local-only test material** (gitignored, never commit): any local-only,
  non-redistributable third-party test/corpus material a differential-testing
  gate needs lives as one unit under `local/` — see the README there, if one
  exists, for what's actually present and how to set it up; nothing under it
  is ever committed, so it's absent in a fresh clone. A differential-gate Go
  test file that depends on such material stays in whatever package it must
  live in to compile, but reads the material through `local/` and is itself
  gitignored too. Plus the W3C suite clones (`qt3tests/`, `xslt30-test/`,
  `xsdtests/`) under `test/conformance/`. All conformance tests skip cleanly
  when their material is absent — a fresh public clone always builds and
  tests green. The public repo carries no third-party licensed material.

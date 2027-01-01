# W3C conformance harnesses

This package runs our engine against the official **W3C test suites** and checks
our output against the suites' **own expected-output files** — no external
reference processor required. Both harnesses **skip cleanly** if their suite
clone is absent, so a fresh checkout builds and tests green.

- `qt3_test.go` (`TestQT3`) — the XPath/XQuery FOTS suite, run against our XPath
  3.1 engine directly.
- `xslt30_test.go` (`TestXSLT30`) — the XSLT 3.0 suite, run against our full
  stylesheet engine.

Compile a binary for live progress (plain `go test` buffers all output):

```
go test -c -o /tmp/conf.bin ./test/conformance/
```

## QT3 / FOTS XPath conformance (`qt3_test.go`)

`TestQT3` is the XPath/XQuery conformance harness. Clone the suite (the test
skips if absent):

```
git clone --depth 1 https://github.com/w3c/qt3tests.git test/conformance/qt3tests
go test ./test/conformance/ -run TestQT3 -v
```

It parses the FOTS catalog + test-sets and runs every case whose spec
dependency this engine's declared identity (a real XPath 3.1 processor,
`specApplies` in `qt3_test.go`) actually satisfies — that is the *only*
category-level exclusion; everything else (schema-awareness, features,
xml/xsd-version, …) is genuinely attempted rather than pre-emptively skipped,
so a real gap shows up as a fail, not a silently-inflated pass rate. Every
assertion kind is checked (`assert-xml` by comparing the parsed trees,
`serialization-matches`, `assert-permutation`, …), and an assertion the engine
cannot evaluate counts as a fail. Each case runs under a panic guard; a
pathologically large range stops at the engine's own limit (XPDY0130).
Test-sets run in parallel (per-worker doc cache).

`QT3_ONLY=<set-substring>` runs and dumps failures for one test-set (triage).
`QT3_PROGRESS=1` prints live per-set progress. `QT3_SEQ=1` forces sequential
(non-parallel) test-set execution. `QT3_FAILDUMP=1` (with
`grep -o 'FAIL .*'`, unanchored — the log line always carries a
`file:line:` prefix) dumps every fail name for a by-name regression diff.
`QT3_XMLDIFF=1` prints the expected and the serialized actual result of every
failing `assert-xml`.
`QT3_PLAIN=1` evaluates without the memory of a run, that is without the engine's
indexes and remembered values, which must not change a single result.
`QT3_NETWORK=1` lets a URI the environment does not map to a local file be
fetched for real (off by default, so a run never depends on the network).
Results are summarised in `tools/qt3_results.txt` and `tools/qt3_byset.csv`.

**Current: 99.7% pass** (22,419 of 22,478) of the applicable cases. Deliberately-unsupported
clusters (XQuery module loading, the optional Static Typing Feature, UCA
`reorder`) are documented in
`internal/xpath/UNSUPPORTED.md` and in the project root `CLAUDE.md`.

## XSLT 3.0 conformance (`xslt30_test.go`)

`TestXSLT30` runs whole stylesheets against source documents and checks the
serialized output against the suite's `<assert-xml>` / `<assert-serialization>` /
`serialization-matches` / `error` assertions. Clone the suite (the test skips if
absent):

```
git clone --depth 1 https://github.com/w3c/xslt30-test.git test/conformance/xslt30-test
go test ./test/conformance/ -run TestXSLT30 -v
```

It reuses the shared FOTS catalog model from `qt3_test.go` and adds XSLT-specific
parsing (`<stylesheet>`/`<package>`, `<initial-template>`, `<initial-mode>`,
`<initial-function>`, `<param>`, `<context-item>`, `<output>`). The default run
is the basic XSLT 3.0 processor; set `XSLT30_FULL=1` to additionally claim
streaming, schema-awareness, and XSLT 1.0 backwards-compatible processing
together (a real embedding caller does not pick one of these, it opts into all
of them at once — see the claim switches in `internal/xslt/*_property.go`).
`XSLT30_BYVER=1` gives a per-min-spec-version breakdown.

`XSLT30_ONLY=<set-substring>` triages one test-set; `XSLT30_SKIP=unicode-90,regex-classes` leaves out the sets whose names contain an entry (without the two Unicode sets the run takes seconds instead of minutes); `XSLT30_PROGRESS=1` prints
live progress; `XSLT30_SEQ=1` forces sequential (non-parallel) execution;
`XSLT30_FAILS=1` dumps every fail name (same unanchored-grep caveat as
`QT3_FAILDUMP` above) for a by-name regression diff; `XSLT30_ERRMSG=1`
appends the actual error message to an `errored` failure reason;
`XSLT30_DIFF=1` reports which branch of an `all-of`/`any-of` assertion
actually failed instead of just "all-of"/"any-of"; `XSLT30_PANICDUMP=1`
prints a stack trace for a case that panics; `XSLT30_STRICTCODE=1`
additionally requires an expected-error assertion's catalog `@code` to
match, not just that some error was raised. `DOCUMENTS=1` hands every
source and instance of the XSLT and XSD suites to the engine as a shared parsed
document, and checks that no run writes to one. `XSLT30_U90=1` also runs the
Unicode-version cases that are normally excluded with a reason (see
`unicode_exclusions_test.go`). `XSLT30_NETWORK=1` lets the
cases that read live web pages go online (off by default, so a run never
depends on the network). Results are summarised in
`tools/xslt30_results.txt` and `tools/xslt30_byset.csv`.

**Current: ~98.8% pass (default), ~98.9% (`XSLT30_FULL=1`)** of the applicable
cases. See the project root `CLAUDE.md` for the current permanent residual and
why each item is out of scope.

## Our own cases (`localtests/`)

Rules of a specification that no W3C case covers get a case of our own here.
`localtests/xsd` uses the catalog format of the W3C XSD suite (`suite.xml` →
`*.testSet` → schema and instance files, with `version="1.1"` for a case of one
version) and runs through the same code, as `TestLocalXSD`
(`local_xsd_test.go`). The cases are in the repository, so the test never
skips: it runs in every `go test ./...` and with
`scripts/conformance.sh --only xsd`, every case must pass, and they are
counted apart from the W3C numbers. Add a rule with a valid control next to
each invalid case, and quote the clause in the test set.

```
go test ./test/conformance/ -run TestLocalXSD -v
```

## Reproducing the published numbers (one command)

```
make conformance            # or: scripts/conformance.sh
```

The script clones the three suites into this directory (`xslt30-test`,
`qt3tests`, `xsdtests`) at the commits the root README's "Conformance
benchmarks" table was measured against, builds the test binary once, runs
`TestXSLT30` (default and `XSLT30_FULL=1`), `TestQT3` and `TestXSD` (1.0 and
1.1) with no per-case timeouts, and prints passed / ran next to the published
numbers, marked match or mismatch. Full logs and the fail-name lists go to
`conformance-results/` (gitignored). Options:

- `--only xslt,xslt-full,qt3,xsd` — run a subset
- `--latest` — use each suite's current `HEAD` instead of the pinned commit
  (numbers may then differ by a case or two)
- `--update` — move an existing clone to the pinned commit (an existing clone
  at another commit is otherwise left alone, and reported)
- `--out DIR` — results directory

With `make`, pass options as `make conformance ARGS="--only qt3"`. The exit
status is non-zero when a harness test fails, which includes a failing case
that is not documented in `docs/accepted-failures/`.

## Why differential/suite testing matters

Hand-written tests only cover what we think to test — e.g. all explicit XPath
axes (`ancestor::`, `parent::`) were once broken while 117 unit tests passed,
because none used them. Running the official suites exercises code paths we would
never enumerate by hand.

## Failing cases must be documented

Each harness compares its failing cases with
`docs/accepted-failures/<suite>.md` and fails with "undocumented failures"
when one is not named there. Fix the case, or add it to that file with its
reason (see `docs/accepted-failures/README.md`).

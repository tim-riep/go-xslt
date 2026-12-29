# XSD (`xsdtests`): failing cases

XSD 1.0: 39,399 of 39,401 pass, 2 fail. XSD 1.1: 41,550 of 41,553 pass,
3 fail. Nothing is reported as unsupported. The full investigation history
is in `tools/xsd_results.txt` (sections M28 and M30).

## XSD 1.0

### `particlesZ001.i`
**Status:** Accepted (suite contradiction).
The case expects the schema to be valid and its instance to be invalid, for
which no reason can be seen but that the restriction is not valid. By the letter
of RecurseAsIfGroup (Structures 1.0 §3.9.6) it is not: `<element minOccurs="0"
maxOccurs="unbounded"/>` for an element occurring once in a choice that repeats
without bound. go-xslt accepts the schema, as the suite says, and so the
instance is valid (`internal/xsd/restrict10.go`). Refusing it would lose the
schema case and win this one.

### `idB005`
**Status:** Accepted.
The only defect a processor can detect is a type reference with the wrong
letter case (`keyinfo` instead of `keyInfo`). The broader rule that would
reject it (schema-wide uniqueness of `@id`) is refuted by about 20 valid
cross-document tests.

## XSD 1.1

### `particlesZ033_g`
**Status:** Accepted.
Expected invalid, but no XSD 1.1 rule it violates can be found: XSD 1.1
allows the competition between an element and a wildcard that would make it
invalid in 1.0.

### `s3_4_2_4si03s`
**Status:** Accepted (the case contradicts the specification).
Two attribute groups refer to each other, one of them is the
`defaultAttributes` group, and a type refers to the other. The case expects an
invalid schema and names the circle as the reason. That was the rule of XSD
1.0; XSD 1.1 says "Circular reference is not disallowed" (Structures 1.1
§3.6.2.1), and both groups then have the same attribute use. {attribute uses}
is a union of sets (§3.4.2.4), so the type has it once and
`ct-props-correct.4`, which is about distinct uses, is met.

### `ste110.i`
**Status:** Accepted (deliberate price).
XSD 1.1 forbids every circular union (`cos-no-circular-unions`; the suite's
`simple017`, `simple020` and others). `ste110.i` expects one such cycle to
be accepted, and its valid twin is excluded as queried. See
`internal/xsd/loader.go`.

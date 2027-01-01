package xsd

import "testing"

func ruleFacet(name, value string) string { return `<` + name + ` value="` + value + `"/>` }
func ruleFixed(name, value string) string {
	return `<` + name + ` value="` + value + `" fixed="true"/>`
}

// A facet that is {fixed} keeps its value in every type derived from there
// (Datatypes §4.3, "Valid restriction" and {fixed} of each facet).
func TestFixedFacetRules(t *testing.T) {
	two := func(base, first, second string) string {
		return ruleST("A", ruleSTRestr(base, first)) + ruleST("B", ruleSTRestr("t:A", second))
	}
	var cases []schemaRule
	for _, f := range []struct{ facet, base, val, same, other string }{
		{"length", "xs:string", "3", "03", "4"},
		{"minLength", "xs:string", "3", "3", "4"},
		{"maxLength", "xs:string", "3", "3", "2"},
		{"totalDigits", "xs:decimal", "3", "+3", "2"},
		{"fractionDigits", "xs:decimal", "3", "3", "2"},
		{"minInclusive", "xs:decimal", "3", "3.0", "4"},
		{"maxInclusive", "xs:decimal", "3", "03", "2"},
		{"minExclusive", "xs:decimal", "3", "3.00", "4"},
		{"maxExclusive", "xs:decimal", "3", " 3 ", "2"},
		{"whiteSpace", "xs:string", "replace", "replace", "collapse"},
	} {
		cases = append(cases,
			schemaRule{f.facet + "-same", verBoth, two(f.base, ruleFixed(f.facet, f.val), ruleFacet(f.facet, f.same)), "", nil},
			schemaRule{f.facet + "-other", verBoth, two(f.base, ruleFixed(f.facet, f.val), ruleFacet(f.facet, f.other)), "!", nil},
			schemaRule{f.facet + "-free", verBoth, two(f.base, ruleFacet(f.facet, f.val), ruleFacet(f.facet, map[bool]string{true: f.val, false: f.other}[f.facet == "length"])), "", nil},
			schemaRule{f.facet + "-another", verBoth, two(f.base, ruleFixed(f.facet, f.val), `<pattern value=".*"/>`), "", nil})
	}
	cases = append(cases,
		schemaRule{"timezone-other", ver11, two("xs:time", ruleFixed("explicitTimezone", "optional"), ruleFacet("explicitTimezone", "required")), "!", nil},
		schemaRule{"timezone-same", ver11, two("xs:time", ruleFixed("explicitTimezone", "optional"), ruleFacet("explicitTimezone", "optional")), "", nil},
		schemaRule{"grandparent", verBoth, ruleST("A", ruleSTRestr("xs:string", ruleFixed("maxLength", "3"))) +
			ruleST("B", ruleSTRestr("t:A", "")) + ruleST("C", ruleSTRestr("t:B", ruleFacet("maxLength", "2"))), "!", nil})
	runSchemaRules(t, cases)
}

// The bounds of a restriction lie within those of its base (Datatypes
// §4.3.7.4, §4.3.8.4, §4.3.9.4, §4.3.10.4) and, for a built-in integer type,
// within its own.
func TestBoundFacetRules(t *testing.T) {
	var cases []schemaRule
	for _, b := range []struct{ typ, lo, hi, below, above string }{
		{"positiveInteger", "1", "", "0", ""},
		{"nonNegativeInteger", "0", "", "-1", ""},
		{"negativeInteger", "", "-1", "", "0"},
		{"nonPositiveInteger", "", "0", "", "1"},
		{"long", "-9223372036854775808", "9223372036854775807", "-9223372036854775809", "9223372036854775808"},
		{"int", "-2147483648", "2147483647", "-2147483649", "2147483648"},
		{"short", "-32768", "32767", "-32769", "32768"},
		{"byte", "-128", "127", "-129", "128"},
		{"unsignedLong", "0", "18446744073709551615", "-1", "18446744073709551616"},
		{"unsignedInt", "0", "4294967295", "-1", "4294967296"},
		{"unsignedShort", "0", "65535", "-1", "65536"},
		{"unsignedByte", "0", "255", "-1", "256"},
	} {
		add := func(name, facet, val, want string, docs ...string) {
			if val != "" {
				cases = append(cases, schemaRule{b.typ + "-" + name, verBoth,
					`<element name="r"><simpleType>` + ruleSTRestr("xs:"+b.typ, ruleFacet(facet, val)) + `</simpleType></element>`, want, docs})
			}
		}
		add("max-is-min", "maxInclusive", b.lo, "", `+<t:r>`+b.lo+`</t:r>`, `-<t:r>`+b.below+`</t:r>`)
		add("max-below-min", "maxInclusive", b.below, "!")
		add("max-exclusive-min", "maxExclusive", b.lo, "!")
		add("min-is-max", "minInclusive", b.hi, "", `+<t:r>`+b.hi+`</t:r>`, `-<t:r>`+b.above+`</t:r>`)
		add("min-above-max", "minInclusive", b.above, "!")
	}
	steps := func(base string, fs ...string) string {
		s := ruleST("T0", ruleSTRestr(base, fs[0]))
		return s + ruleST("T1", ruleSTRestr("t:T0", fs[1]))
	}
	d := "xs:decimal"
	cases = append(cases, []schemaRule{
		{"max-loosened", verBoth, steps(d, ruleFacet("maxInclusive", "5"), ruleFacet("maxInclusive", "6")), "!", nil},
		{"max-in-exclusive", verBoth, steps(d, ruleFacet("maxExclusive", "5"), ruleFacet("maxInclusive", "5")), "!", nil},
		{"max-exclusive-in", verBoth, steps(d, ruleFacet("maxInclusive", "5"), ruleFacet("maxExclusive", "5")), "", nil},
		{"min-loosened", verBoth, steps(d, ruleFacet("minInclusive", "5"), ruleFacet("minInclusive", "4")), "!", nil},
		{"min-in-exclusive", verBoth, steps(d, ruleFacet("minExclusive", "5"), ruleFacet("minInclusive", "5")), "!", nil},
		{"min-exclusive-in", verBoth, steps(d, ruleFacet("minInclusive", "5"), ruleFacet("minExclusive", "5")), "", nil},
		{"max-below-base-min", verBoth, steps(d, ruleFacet("minInclusive", "5"), ruleFacet("maxInclusive", "4")), "!", nil},
		{"max-at-base-min-exclusive", verBoth, steps(d, ruleFacet("minExclusive", "5"), ruleFacet("maxInclusive", "5")), "!", nil},
		{"max-at-base-min", verBoth, steps(d, ruleFacet("minInclusive", "5"), ruleFacet("maxInclusive", "5")), "", nil},
		{"min-above-base-max", verBoth, steps(d, ruleFacet("maxInclusive", "5"), ruleFacet("minInclusive", "6")), "!", nil},
		{"min-at-base-max-exclusive", verBoth, steps(d, ruleFacet("maxExclusive", "5"), ruleFacet("minInclusive", "5")), "!", nil},
		{"min-at-base-max", verBoth, steps(d, ruleFacet("maxInclusive", "5"), ruleFacet("minInclusive", "5")), "", nil},
		// 1.0 §4.3.9.4 has "greater than", 1.1 "greater than or equal to".
		{"min-exclusive-at-base-max", ver10, steps(d, ruleFacet("maxInclusive", "5"), ruleFacet("minExclusive", "5")), "", nil},
		{"min-exclusive-at-base-max", ver11, steps(d, ruleFacet("maxInclusive", "5"), ruleFacet("minExclusive", "5")), "!", nil},
		{"no-literal", verBoth, steps(d, "", ruleFacet("minInclusive", "x")), "minInclusive-valid-restriction", nil},
		{"digits-loosened", verBoth, steps(d, ruleFacet("totalDigits", "3"), ruleFacet("totalDigits", "4")), "!", nil},
		{"fraction-loosened", verBoth, steps(d, ruleFacet("fractionDigits", "3"), ruleFacet("fractionDigits", "4")), "!", nil},
	}...)
	runSchemaRules(t, cases)
}

// Datatypes §4.3.1.4 to §4.3.3.4.
func TestLengthFacetRules(t *testing.T) {
	steps := func(first, second string) string {
		return ruleST("T0", ruleSTRestr("xs:string", first)) + ruleST("T1", ruleSTRestr("t:T0", second))
	}
	one := func(fs string) string { return ruleST("T0", ruleSTRestr("xs:string", fs)) }
	runSchemaRules(t, []schemaRule{
		{"min-max", verBoth, one(ruleFacet("minLength", "2") + ruleFacet("maxLength", "2")), "", nil},
		{"min-above-max", verBoth, one(ruleFacet("minLength", "3") + ruleFacet("maxLength", "2")), "minLength-less-than-equal-to-maxLength", nil},
		{"min-above-base-max", verBoth, steps(ruleFacet("maxLength", "2"), ruleFacet("minLength", "3")), "minLength-less-than-equal-to-maxLength", nil},
		{"length-with-min", verBoth, one(ruleFacet("minLength", "2") + ruleFacet("length", "2")), "length-minLength-maxLength", nil},
		{"length-with-max", verBoth, one(ruleFacet("maxLength", "2") + ruleFacet("length", "2")), "length-minLength-maxLength", nil},
		{"length-within", verBoth, steps(ruleFacet("minLength", "1")+ruleFacet("maxLength", "3"), ruleFacet("length", "2")), "", nil},
		{"length-below", verBoth, steps(ruleFacet("minLength", "2"), ruleFacet("length", "1")), "length-minLength-maxLength", nil},
		{"length-above", verBoth, steps(ruleFacet("maxLength", "2"), ruleFacet("length", "3")), "length-minLength-maxLength", nil},
		{"length-again", verBoth, steps(ruleFacet("length", "2"), ruleFacet("length", "2")), "", nil},
		{"length-other", verBoth, steps(ruleFacet("length", "2"), ruleFacet("length", "3")), "length-valid-restriction", nil},
		{"max-loosened", verBoth, steps(ruleFacet("maxLength", "2"), ruleFacet("maxLength", "3")), "!", nil},
		{"min-loosened", verBoth, steps(ruleFacet("minLength", "2"), ruleFacet("minLength", "1")), "!", nil},
		{"max-below-base-min", verBoth, steps(ruleFacet("minLength", "2"), ruleFacet("maxLength", "1")), "!", nil},
		{"empty-value", verBoth, one(ruleFacet("length", "")), "!", nil},
		{"negative-value", verBoth, one(ruleFacet("length", "-1")), "!", nil},
		{"assertion", ver10, one(`<assertion test="true()"/>`), "!", nil},
		{"assertion", ver11, one(`<assertion test="true()"/>`), "", nil},
		{"assertion-no-xpath", ver11, one(`<assertion test="1 +"/>`), "!", nil},
		{"unknown", verBoth, one(`<precision value="1"/>`), "!", nil},
	})
}

// What a list and a union may be made of (Datatypes 1.0 §2.5.1, 1.1 §2.4.1,
// §4.1.2, §4.1.6; Structures §3.14.6, §3.16.6).
func TestListUnionRules(t *testing.T) {
	list := func(item string) string { return ruleST("L", `<list itemType="`+item+`"/>`) }
	listOf := func(body string) string {
		return ruleST("L", `<list><simpleType>`+body+`</simpleType></list>`)
	}
	union := func(members string) string { return ruleST("U", `<union memberTypes="`+members+`"/>`) }
	unionOf := func(body string) string {
		return ruleST("U", `<union><simpleType>`+body+`</simpleType></union>`)
	}
	complexC := ruleCT("C", ruleSeq(ruleA))
	bad := ruleSTRestr("xs:string", ruleFacet("length", "x"))
	notation := `<notation name="n" public="p"/>` + ruleST("N", ruleSTRestr("xs:NOTATION", `<enumeration value="t:n"/>`))
	mixedList := ruleST("M", `<union><simpleType><list itemType="xs:int"/></simpleType></union>`)
	root := `<element name="r" type="t:L"/>`
	runSchemaRules(t, []schemaRule{
		{"list", verBoth, list("xs:int") + root, "", []string{`+<t:r> 1 2 </t:r>`, `-<t:r>1 x</t:r>`}},
		{"list-inline", verBoth, listOf(ruleSTRestr("xs:int", ruleFacet("minInclusive", "2"))) + root, "", []string{`+<t:r>2 3</t:r>`, `-<t:r>1 2</t:r>`}},
		{"list-of-complex", verBoth, complexC + list("t:C"), "!", nil},
		{"list-of-list", verBoth, list("xs:NMTOKENS"), "cos-list-of-atomic|cos-st-restricts.2.1", nil},
		{"list-of-list-inline", verBoth, listOf(`<list itemType="xs:int"/>`), "cos-list-of-atomic|cos-st-restricts.2.1", nil},
		{"list-of-union-with-list", verBoth, mixedList + list("t:M"), "cos-list-of-atomic|cos-st-restricts.2.1", nil},
		{"list-of-ur-type", ver11, list("xs:anySimpleType"), "cos-st-restricts.2.1", nil},
		{"list-of-ur-type-inline", ver11, listOf(ruleSTRestr("xs:anyAtomicType", "")), "!", nil},
		{"list-inline-wrong", verBoth, listOf(bad), "!", nil},
		{"list-without-item", verBoth, ruleST("L", `<list/>`), "!", nil},
		{"list-of-notation", verBoth, list("xs:NOTATION"), "!", nil},
		{"list-of-notations", verBoth, notation + list("t:N"), "", nil},
		{"list-of-itself", verBoth, list("t:L"), "!", nil},
		{"list-inline-of-enclosing", verBoth, ruleST("L", `<list><simpleType>`+ruleSTRestr("t:L", "")+`</simpleType></list>`), "!", nil},
		{"list-unbound-prefix", verBoth, list("zz:x"), "!", nil},

		{"union", verBoth, union("xs:int xs:boolean") + `<element name="r" type="t:U"/>`, "", []string{`+<t:r>12</t:r>`, `+<t:r>true</t:r>`, `-<t:r>yes</t:r>`}},
		{"union-empty", ver10, ruleST("U", `<union/>`), "!", nil},
		{"union-inline-wrong", verBoth, unionOf(bad), "!", nil},
		{"union-of-complex", verBoth, complexC + union("t:C"), "!", nil},
		{"union-unbound-prefix", verBoth, union("zz:x"), "src-resolve", nil},
		{"union-unknown", verBoth, union("t:nowhere"), "!", nil},
		{"union-of-ur-type", ver11, union("xs:anySimpleType"), "!", nil},
		{"union-of-itself", ver11, union("xs:int t:U"), "!", nil},
		{"union-of-itself-by-restriction", verBoth, ruleST("U", `<union memberTypes="xs:int"><simpleType>`+ruleSTRestr("t:U", "")+`</simpleType></union>`), "!", nil},
		{"union-of-itself-by-list", verBoth, ruleST("U", `<union><simpleType><list itemType="t:U"/></simpleType></union>`), "!", nil},

		{"restriction-of-itself", verBoth, ruleST("A", ruleSTRestr("t:A", "")), "!", nil},
		{"restriction-circle", verBoth, ruleST("A", ruleSTRestr("t:B", "")) + ruleST("B", ruleSTRestr("t:A", "")), "!", nil},
		{"restriction-inline-of-enclosing", verBoth, ruleST("A", `<restriction><simpleType>`+ruleSTRestr("t:A", "")+`</simpleType></restriction>`), "!", nil},
		{"restriction-inline-wrong", verBoth, ruleST("A", `<restriction><simpleType>`+bad+`</simpleType></restriction>`), "!", nil},
		{"restriction-of-complex", verBoth, complexC + ruleST("A", ruleSTRestr("t:C", "")), "!", nil},
		{"restriction-without-base", verBoth, ruleST("A", `<restriction/>`), "!", nil},
		{"empty-type", verBoth, ruleST("A", ""), "!", nil},
	})
}

// A name of the XML Schema namespace that a version does not have, or that
// this document may not use (Structures §3.17.6.2 Schema Representation
// Constraint: QName resolution).
func TestTypeReferenceRules(t *testing.T) {
	el := func(typ string) string { return `<element name="r" type="` + typ + `"/>` }
	var cases []schemaRule
	for _, n := range []string{"dateTimeStamp", "dayTimeDuration", "yearMonthDuration", "error"} {
		cases = append(cases, schemaRule{n, ver10, el("xs:" + n), "src-resolve", nil}, schemaRule{n, ver11, el("xs:" + n), "", nil})
	}
	cases = append(cases, []schemaRule{
		{"not-provided", verBoth, `<element name="r" vc:typeUnavailable="xs:precisionDecimal"/>`, "", []string{`+<t:r/>`}},
		{"no-such-builtin", verBoth, el("xs:strong"), "!", nil},
		{"not-imported", verBoth, el("u:T"), "!", nil},
		{"duration", ver11, `<element name="r" type="xs:dayTimeDuration"/>`, "", []string{`+<t:r>P1DT2H</t:r>`, `-<t:r>P1M</t:r>`}},
		{"error-type", ver11, el("xs:error"), "", []string{`-<t:r/>`, `-<t:r>x</t:r>`}},
		{"missing-type-used", ver10, el("t:nowhere"), "", []string{`-<t:r/>`}},
		{"missing-type-unused", ver10, el("xs:int") + `<element name="s" type="t:nowhere"/>`, "", []string{`+<t:r>1</t:r>`}},
		{"missing-type", ver11, el("t:nowhere"), "!", nil},
	}...)
	runSchemaRules(t, cases)
}

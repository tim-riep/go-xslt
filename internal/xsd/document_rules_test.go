package xsd

import "testing"

type documentRule struct {
	name  string
	ver   int
	files []string // see ruleFiles
	want  string
	docs  []string
}

func runDocumentRules(t *testing.T, cases []documentRule) {
	t.Helper()
	for _, tc := range cases {
		dir, main := ruleFiles(t, tc.files)
		runSchemaRule(t, schemaRule{tc.name, tc.ver, "", tc.want, tc.docs}, main, dir)
	}
}

func ruleRedefine(body string) string {
	return `<redefine schemaLocation="b.xsd">` + body + `</redefine>`
}
func ruleOverride(body string) string {
	return `<override schemaLocation="b.xsd">` + body + `</override>`
}
func ruleGroup(name, body string) string { return `<group name="` + name + `">` + body + `</group>` }
func ruleAttrGroup(name, body string) string {
	return `<attributeGroup name="` + name + `">` + body + `</attributeGroup>`
}

// Schema Representation Constraint: Redefinition Constraints and Semantics
// (Structures 1.0 §4.2.2, 1.1 §4.2.4).
func TestRedefineRules(t *testing.T) {
	const include = `<include schemaLocation="b.xsd"/>`
	stS := ruleST("S", ruleSTRestr("xs:string", ""))
	narrow := func(n string) string { return ruleST("S", ruleSTRestr("t:S", ruleFacet("maxLength", n))) }
	ag := ruleAttrGroup("g", `<attribute name="p" type="xs:int" use="required"/><attribute name="q" type="xs:int"/><attribute name="f" type="xs:token" fixed=" a  b "/>`)
	open := ruleAttrGroup("g", `<attribute name="p"/><anyAttribute namespace="u" processContents="lax"/>`)
	rootG := ruleRoot(`<attributeGroup ref="t:g"/>`)
	agCase := func(name, orig, attrs, want string, docs ...string) documentRule {
		return documentRule{"attributes-" + name, verBoth, []string{"a.xsd", ruleRedefine(ruleAttrGroup("g", attrs)) + rootG, "b.xsd", orig}, want, docs}
	}
	p, f := `<attribute name="p" type="xs:int" use="required"/>`, `<attribute name="f" type="xs:token" fixed="a b"/>`
	runDocumentRules(t, []documentRule{
		{"type", verBoth, []string{"a.xsd", ruleRedefine(narrow("2")) + `<element name="r" type="t:S"/>`, "b.xsd", stS}, "",
			[]string{`+<t:r>ab</t:r>`, `-<t:r>abc</t:r>`}},
		{"type-twice", verBoth, []string{"a.xsd", ruleRedefine(narrow("2") + narrow("3")), "b.xsd", stS}, "sch-props-correct.2", nil},
		{"type-not-there", verBoth, []string{"a.xsd", ruleRedefine(narrow("2")), "b.xsd", ""}, "src-expredef", nil},
		{"type-of-another-base", verBoth, []string{"a.xsd", ruleRedefine(ruleST("S", ruleSTRestr("xs:string", ""))), "b.xsd", stS}, "src-redefine.5", nil},
		{"type-as-list", verBoth, []string{"a.xsd", ruleRedefine(ruleST("S", `<list itemType="t:S"/>`)), "b.xsd", stS}, "src-redefine.5", nil},
		{"type-wrong-facet", verBoth, []string{"a.xsd", ruleRedefine(narrow("x")), "b.xsd", stS}, "!", nil},
		{"type-without-base", verBoth, []string{"a.xsd", ruleRedefine(ruleST("S", `<restriction><simpleType>`+ruleSTRestr("t:S", "")+`</simpleType></restriction>`)), "b.xsd", stS}, "!", nil},
		{"simple-type-for-complex", verBoth, []string{"a.xsd", ruleRedefine(narrow("2")), "b.xsd", ruleCT("S", ruleSeq(ruleA))}, "!", nil},
		{"complex-type-for-simple", verBoth, []string{"a.xsd", ruleRedefine(ruleCT("S", ruleExt("t:S", ruleSeq(ruleA)))), "b.xsd", stS}, "!", nil},
		{"complex", verBoth, []string{"a.xsd", ruleRedefine(ruleCT("C", ruleExt("t:C", ruleSeq(ruleB)))) + `<element name="r" type="t:C"/>`, "b.xsd", ruleCT("C", ruleSeq(ruleA))}, "",
			[]string{`+<t:r><a/><b/></t:r>`, `-<t:r><a/></t:r>`}},
		{"complex-simple-content", verBoth, []string{"a.xsd", ruleRedefine(ruleCT("C", ruleSimpleExt("t:C", `<attribute name="p"/>`))) + `<element name="r" type="t:C"/>`, "b.xsd", ruleCT("C", ruleSimpleExt("xs:int", ""))}, "",
			[]string{`+<t:r p="1">1</t:r>`, `-<t:r p="1">x</t:r>`}},
		{"complex-without-derivation", verBoth, []string{"a.xsd", ruleRedefine(ruleCT("C", ruleSeq(ruleB))), "b.xsd", ruleCT("C", ruleSeq(ruleA))}, "src-redefine", nil},
		{"complex-of-another-base", verBoth, []string{"a.xsd", ruleRedefine(ruleCT("C", ruleExt("t:D", ruleSeq(ruleB)))), "b.xsd", ruleCT("C", ruleSeq(ruleA)) + ruleCT("D", ruleSeq(ruleA))}, "src-redefine", nil},
		{"complex-wrong-body", verBoth, []string{"a.xsd", ruleRedefine(ruleCT("C", ruleExt("t:C", ruleSeq(`<element ref="t:nowhere"/>`)))), "b.xsd", ruleCT("C", ruleSeq(ruleA))}, "!", nil},

		{"group-itself", verBoth, []string{"a.xsd", ruleRedefine(ruleGroup("g", ruleSeq(`<group ref="t:g"/>`+ruleB))) + ruleRoot(`<group ref="t:g"/>`), "b.xsd", ruleGroup("g", ruleSeq(ruleA))}, "",
			[]string{`+<t:r><a/><b/></t:r>`, `-<t:r><a/></t:r>`}},
		{"group-itself-twice", verBoth, []string{"a.xsd", ruleRedefine(ruleGroup("g", ruleSeq(`<group ref="t:g"/><group ref="t:g"/>`))), "b.xsd", ruleGroup("g", ruleSeq(ruleA))}, "src-redefine.6.1.1", nil},
		{"group-itself-optional", verBoth, []string{"a.xsd", ruleRedefine(ruleGroup("g", ruleSeq(`<group ref="t:g" minOccurs="0"/>`))), "b.xsd", ruleGroup("g", ruleSeq(ruleA))}, "src-redefine.6.1.2", nil},
		{"group-restricted", verBoth, []string{"a.xsd", ruleRedefine(ruleGroup("g", ruleSeq(ruleA))) + ruleRoot(`<group ref="t:g"/>`), "b.xsd", ruleGroup("g", ruleSeq(ruleA+ruleBOpt))}, "",
			[]string{`+<t:r><a/></t:r>`, `-<t:r><a/><b/></t:r>`}},
		{"group-not-restricted", verBoth, []string{"a.xsd", ruleRedefine(ruleGroup("g", ruleSeq(ruleA+ruleB))), "b.xsd", ruleGroup("g", ruleSeq(ruleA))}, "src-redefine.6.2.2", nil},
		{"group-wrong-body", verBoth, []string{"a.xsd", ruleRedefine(ruleGroup("g", ruleSeq(`<element ref="t:nowhere"/>`))), "b.xsd", ruleGroup("g", ruleSeq(ruleA))}, "!", nil},
		{"group-not-there", verBoth, []string{"a.xsd", ruleRedefine(ruleGroup("g", ruleSeq(ruleA))), "b.xsd", ""}, "src-redefine", nil},
		{"group-with-text-between", verBoth, []string{"a.xsd", ruleRedefine("\n<!-- c -->\n" + ruleGroup("g", "\n<!-- c -->"+ruleSeq("\n"+ruleA))), "b.xsd", ruleGroup("g", ruleSeq(ruleA))}, "", nil},

		agCase("itself", ag, `<attributeGroup ref="t:g"/><attribute name="n"/>`, "", `+<t:r p="1" n="1"/>`, `-<t:r n="1"/>`),
		agCase("itself-twice", ag, `<attributeGroup ref="t:g"/><attributeGroup ref="t:g"/>`, "!"),
		agCase("restricted", ag, p+f, "", `+<t:r p="1" f="a b"/>`, `-<t:r p="1" q="1"/>`),
		agCase("restricted-type", ag, `<attribute name="p" type="xs:byte" use="required"/>`+f, "", `+<t:r p="1"/>`, `-<t:r p="1000"/>`),
		agCase("required-dropped", ag, f, "src-redefine.7.2.2"),
		agCase("required-weakened", ag, `<attribute name="p" type="xs:int"/>`+f, "src-redefine.7.2.2"),
		agCase("type-changed", ag, `<attribute name="p" type="xs:string" use="required"/>`+f, "src-redefine.7.2.2"),
		agCase("fixed-changed", ag, p+`<attribute name="f" type="xs:token" fixed="b"/>`, "src-redefine.7.2.2"),
		agCase("fixed-dropped", ag, p+`<attribute name="f"/>`, "src-redefine.7.2.2"),
		agCase("fixed-to-default", ag, p+`<attribute name="f" default="a b"/>`, "src-redefine.7.2.2"),
		agCase("added", ag, p+`<attribute name="new"/>`, "src-redefine.7.2.2"),
		agCase("wrong-body", ag, p+`<attribute ref="t:nowhere"/>`, "!"),
		agCase("wildcard-kept", open, `<anyAttribute namespace="u" processContents="strict"/>`, "", `-<t:r u:a="1"/>`),
		agCase("wildcard-added", ag, p+f+`<anyAttribute/>`, "src-redefine.7.2.2"),
		agCase("wildcard-widened", open, `<anyAttribute processContents="lax"/>`, "src-redefine.7.2.2"),
		agCase("wildcard-weakened", open, `<anyAttribute namespace="u" processContents="skip"/>`, "src-redefine.7.2.2"),
		agCase("not-of-wildcard", open, `<attribute name="new"/>`, "src-redefine.7.2.2"),
		{"attributes-of-wildcard", verBoth, []string{"a.xsd", `<import namespace="u" schemaLocation="u.xsd"/>` + ruleRedefine(ruleAttrGroup("g", `<attribute ref="u:n"/>`)) + rootG, "b.xsd", open, "u:u.xsd", `<attribute name="n"/>`}, "",
			[]string{`+<t:r u:n="1"/>`, `-<t:r p="1"/>`}},

		{"itself", verBoth, []string{"a.xsd", include, "b.xsd", ruleRedefine(narrow("2")) + stS}, "src-redefine", nil},
		{"each-other", verBoth, []string{"a.xsd", include, "b.xsd", `<redefine schemaLocation="c.xsd">` + narrow("2") + `</redefine>`, "c.xsd", `<redefine schemaLocation="b.xsd">` + narrow("3") + `</redefine>`}, "src-redefine", nil},
		{"in-a-circle", verBoth, []string{"a.xsd", include, "b.xsd", `<redefine schemaLocation="c.xsd">` + narrow("2") + `</redefine>`, "c.xsd", `<redefine schemaLocation="d.xsd">` + narrow("3") + `</redefine>`,
			"d.xsd", `<redefine schemaLocation="b.xsd">` + narrow("4") + `</redefine>`}, "src-redefine", nil},
		{"in-a-chain", verBoth, []string{"a.xsd", include + `<element name="r" type="t:S"/>`, "b.xsd", `<redefine schemaLocation="c.xsd">` + narrow("2") + `</redefine>`, "c.xsd", `<redefine schemaLocation="d.xsd">` + narrow("3") + `</redefine>`, "d.xsd", stS}, "",
			[]string{`+<t:r>ab</t:r>`, `-<t:r>abc</t:r>`}},
	})
}

// Schema Representation Constraint: Override Constraints and Semantics
// (Structures 1.1 §4.2.5) and the transformation of §F.2.
func TestOverrideRules(t *testing.T) {
	const include = `<include schemaLocation="b.xsd"/>`
	st := func(name, base string) string { return ruleST(name, ruleSTRestr(base, "")) }
	root := `<element name="r"><complexType><attribute name="a" type="t:A"/><attribute name="b" type="t:B"/></complexType></element>`
	ov := func(loc, body string) string { return `<override schemaLocation="` + loc + `">` + body + `</override>` }
	doc := `<annotation><documentation>on <!-- the --> A</documentation></annotation>`
	ints := []string{`+<t:r a="1" b="1"/>`, `-<t:r a="x"/>`, `-<t:r b="x"/>`}
	runDocumentRules(t, []documentRule{
		{"replaced", ver11, []string{"a.xsd", ruleOverride(st("A", "xs:int")) + root, "b.xsd", st("A", "xs:string") + st("B", "xs:int")}, "", ints},
		{"not-replacing", ver11, []string{"a.xsd", ruleOverride(st("C", "xs:int")) + root, "b.xsd", st("A", "xs:int") + st("B", "xs:int")}, "", ints},
		{"not-there-used", ver11, []string{"a.xsd", ruleOverride(st("A", "xs:int")) + root, "b.xsd", st("B", "xs:int")}, "!", nil},
		{"twice-the-same", ver11, []string{"a.xsd", ruleOverride(st("A", "xs:int") + st("A", "xs:int")), "b.xsd", st("A", "xs:int")}, "src-override", nil},
		{"included-as-well", ver11, []string{"a.xsd", include + ruleOverride(st("A", "xs:int")), "b.xsd", st("A", "xs:string")}, "!", nil},
		{"two-overrides", ver11, []string{"a.xsd", ruleOverride(st("A", "xs:int")) + ruleOverride(st("A", "xs:byte")), "b.xsd", st("A", "xs:string") + st("B", "xs:int")}, "!", nil},
		{"same-override-twice", ver11, []string{"a.xsd", ruleOverride(ruleST("A", doc+ruleSTRestr("xs:int", ""))) + ruleOverride(ruleST("A", doc+ruleSTRestr("xs:int", ""))) + root, "b.xsd", st("A", "xs:string") + st("B", "xs:int")}, "", ints},
		{"in-an-included-document", ver11, []string{"a.xsd", ruleOverride(st("A", "xs:int")) + root, "b.xsd", `<include schemaLocation="c.xsd"/>` + st("B", "xs:int"), "c.xsd", st("A", "xs:string")}, "", ints},
		{"of-an-override", ver11, []string{"a.xsd", ruleOverride(st("A", "xs:int")+st("B", "xs:int")) + root, "b.xsd", ov("c.xsd", st("A", "xs:date")), "c.xsd", st("A", "xs:string") + st("B", "xs:string")}, "", ints},
		{"of-a-redefinition", ver11, []string{"a.xsd", ruleOverride(ruleST("A", ruleSTRestr("t:A", ruleFacet("maxLength", "1")))) + root, "b.xsd",
			`<redefine schemaLocation="c.xsd">` + ruleST("A", ruleSTRestr("t:A", ruleFacet("maxLength", "2"))) + `</redefine>`, "c.xsd", st("A", "xs:string") + st("B", "xs:string")}, "",
			[]string{`+<t:r a="1"/>`, `-<t:r a="12"/>`}},
		{"keeping-imports", ver11, []string{"a.xsd", ruleOverride(st("A", "xs:int")) + root, "b.xsd", `<import namespace="u" schemaLocation="u.xsd"/>` + st("A", "xs:string") + st("B", "u:I"), "u:u.xsd", st("I", "xs:int")}, "", ints},
		{"with-own-imports", ver11, []string{"a.xsd", `<import namespace="u" schemaLocation="u.xsd"/>` + ruleOverride(st("A", "u:I")) + root, "b.xsd", st("A", "xs:string") + st("B", "xs:int"), "u:u.xsd", st("I", "xs:int")}, "", ints},
		{"without-a-namespace", ver11, []string{"a.xsd", ruleOverride(st("A", "xs:int")) + root, "@b.xsd", st("A", "xs:string") + `<simpleType name="B"><restriction base="xs:int"/></simpleType>`}, "", ints},
		{"of-another-namespace", ver11, []string{"a.xsd", ruleOverride(st("A", "xs:int")), "u:b.xsd", st("A", "xs:string")}, "!", nil},
		{"location-not-there", ver11, []string{"a.xsd", ov("nowhere.xsd", st("A", "xs:int")) + ruleRoot("")}, "", []string{`+<t:r/>`}},
		{"not-well-formed", ver11, []string{"a.xsd", ruleOverride(st("A", "xs:int")), "=b.xsd", "<schema"}, "!", nil},
		{"not-a-schema", ver11, []string{"a.xsd", ruleOverride(st("A", "xs:int")), "=b.xsd", "<doc/>"}, "!", nil},
		{"wrong-inside", ver11, []string{"a.xsd", ruleOverride(st("A", "xs:int")), "b.xsd", `<import namespace="t"/>` + st("A", "xs:string")}, "src-import", nil},
		{"unknown-to-1.0", ver10, []string{"a.xsd", ruleOverride(st("A", "xs:int")), "b.xsd", st("A", "xs:string")}, "!", nil},
	})
}

// Inclusion, import (Structures §4.2.3, §4.2.6, 1.0 §4.2.1, §4.2.3).
func TestInclusionRules(t *testing.T) {
	const include = `<include schemaLocation="b.xsd"/>`
	imp := func(ns, loc string) string { return `<import namespace="` + ns + `" schemaLocation="` + loc + `"/>` }
	el := func(name, typ string) string { return `<element name="` + name + `" type="` + typ + `"/>` }
	aIncl := include + ruleRoot(ruleSeq(`<element ref="t:e"/>`))
	runDocumentRules(t, []documentRule{
		{"include", verBoth, []string{"a.xsd", aIncl, "b.xsd", el("e", "xs:int")}, "", []string{`+<t:r><t:e>1</t:e></t:r>`, `-<t:r><t:e>x</t:e></t:r>`}},
		{"include-twice", verBoth, []string{"a.xsd", include + aIncl, "b.xsd", el("e", "xs:int")}, "", nil},
		{"include-not-there", verBoth, []string{"a.xsd", include + ruleRoot("")}, "", []string{`+<t:r/>`}},
		{"include-not-there-twice", verBoth, []string{"a.xsd", include + include + ruleRoot("")}, "", []string{`+<t:r/>`}},
		{"include-not-well-formed", verBoth, []string{"a.xsd", include, "=b.xsd", "<schema"}, "!", nil},
		{"include-not-a-schema", verBoth, []string{"a.xsd", include, "=b.xsd", "<doc/>"}, "!", nil},
		{"include-another-namespace", verBoth, []string{"a.xsd", include, "u:b.xsd", ""}, "!", nil},
		{"include-imported", verBoth, []string{"a.xsd", imp("u", "b.xsd") + include, "u:b.xsd", ""}, "!", nil},
		{"include-without-location", verBoth, []string{"a.xsd", `<include/>`}, "!", nil},
		{"include-in-a-circle", verBoth, []string{"a.xsd", aIncl, "b.xsd", `<include schemaLocation="a.xsd"/>` + el("e", "xs:int")}, "", []string{`+<t:r><t:e>1</t:e></t:r>`}},
		{"import", verBoth, []string{"a.xsd", imp("u", "b.xsd") + ruleRoot(ruleSeq(`<element ref="u:e"/>`)), "u:b.xsd", el("e", "xs:int")}, "", []string{`+<t:r><u:e>1</u:e></t:r>`, `-<t:r><u:e>x</u:e></t:r>`}},
		{"import-without-namespace", verBoth, []string{"a.xsd", `<import schemaLocation="b.xsd"/>` + ruleRoot(""), "@b.xsd", el("e", "xs:int")}, "", []string{`+<t:r/>`, `+<e>1</e>`, `-<e>x</e>`}},
		{"import-without-both", verBoth, []string{"@a.xsd", `<import schemaLocation="b.xsd"/>`, "@b.xsd", ""}, "!", nil},
		{"import-empty-namespace", verBoth, []string{"a.xsd", imp("", "b.xsd"), "@b.xsd", ""}, "src-import.1", nil},
		{"import-own-namespace", verBoth, []string{"a.xsd", imp("t", "b.xsd"), "b.xsd", ""}, "src-import.1", nil},
		{"import-another-namespace", verBoth, []string{"a.xsd", imp("v", "b.xsd"), "u:b.xsd", ""}, "!", nil},
		{"import-of-a-name-not-imported", verBoth, []string{"a.xsd", include + el("r", "u:I"), "b.xsd", imp("u", "u.xsd"), "u:u.xsd", ruleST("I", ruleSTRestr("xs:int", ""))}, "src-resolve", nil},
		{"import-wrong-inside", verBoth, []string{"a.xsd", imp("u", "b.xsd"), "u:b.xsd", `<import namespace="u"/>`}, "src-import.1", nil},
		{"chameleon-prefixes-taken", verBoth, []string{"a.xsd", include + `<element name="r" type="t:B"/>`, "=b.xsd",
			`<schema xmlns="http://www.w3.org/2001/XMLSchema" xmlns:p="p" xmlns:p0="p" xmlns:p1="p"><xs:simpleType xmlns:xs="http://www.w3.org/2001/XMLSchema" name="A"><xs:restriction base="xs:int"/></xs:simpleType>` +
				`<xs:simpleType xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns="" name="B"><xs:restriction base="A"/></xs:simpleType></schema>`}, "", []string{`+<t:r>1</t:r>`, `-<t:r>x</t:r>`}},
		{"empty-target-namespace", verBoth, []string{"=a.xsd", `<schema xmlns="http://www.w3.org/2001/XMLSchema" targetNamespace=""/>`}, "!", nil},
	})
}

// Conditional inclusion (Structures 1.1 §4.2.2).
func TestConditionalInclusionRules(t *testing.T) {
	when := func(attrs string) string { return `<element name="r" ` + attrs + `/><element name="always"/>` }
	in, out := []string{`+<t:r/>`, `+<t:always/>`}, []string{`-<t:r/>`, `+<t:always/>`}
	var cases []schemaRule
	for _, tc := range []struct {
		attrs    string
		v10, v11 bool
	}{
		{`vc:minVersion="1.1"`, false, true},
		{`vc:maxVersion="1.1"`, true, false},
		{`vc:minVersion="1.0" vc:maxVersion="1.2"`, true, true},
		{`vc:minVersion="3.2"`, false, false},
		{`vc:facetAvailable="xs:length xs:pattern"`, true, true},
		{`vc:facetAvailable="xs:assertion"`, false, true},
		{`vc:facetAvailable="xs:length xs:nonesuch"`, false, false},
		{`vc:facetUnavailable="xs:length xs:nonesuch"`, true, true},
		{`vc:facetUnavailable="xs:length"`, false, false},
		{`vc:facetUnavailable="xs:explicitTimezone"`, true, false},
		{`vc:typeAvailable="xs:string xs:NMTOKENS xs:IDREFS xs:ENTITIES xs:anySimpleType xs:anyType"`, true, true},
		{`vc:typeAvailable="xs:dateTimeStamp"`, false, true},
		{`vc:typeAvailable="xs:nonesuch"`, false, false},
		{`vc:typeAvailable="u:string"`, false, false},
		{`vc:typeUnavailable="xs:string"`, false, false},
		{`vc:typeUnavailable="xs:string xs:nonesuch"`, true, true},
		{`vc:typeUnavailable="xs:dayTimeDuration"`, true, false},
	} {
		for ver, has := range map[int]bool{ver10: tc.v10, ver11: tc.v11} {
			docs := out
			if has {
				docs = in
			}
			cases = append(cases, schemaRule{tc.attrs, ver, when(tc.attrs), "", docs})
		}
	}
	for _, attrs := range []string{`vc:minVersion="x"`, `vc:maxVersion="1e0"`, `vc:typeAvailable="1x"`, `vc:facetAvailable="nope:length"`, `vc:facetUnavailable="a:b:c"`, `vc:typeUnavailable="nope:x"`} {
		cases = append(cases, schemaRule{attrs, ver11, when(attrs), "!", nil})
	}
	cases = append(cases, schemaRule{"document-excluded", verBoth, `[vc:minVersion="9.9"]<element name="r"/>`, "", []string{`-<t:r/>`}})
	runSchemaRules(t, cases)
}

// One name is one component of a kind (sch-props-correct.2), which a schema
// document must give correctly.
func TestGlobalComponentRules(t *testing.T) {
	twice := func(s string) string { return s + s }
	var cases []schemaRule
	for name, s := range map[string]string{
		"element":        `<element name="x"/>`,
		"attribute":      `<attribute name="x"/>`,
		"simpleType":     ruleST("x", ruleSTRestr("xs:int", "")),
		"complexType":    ruleCT("x", ""),
		"group":          ruleGroup("x", ruleSeq("")),
		"attributeGroup": ruleAttrGroup("x", ""),
		"notation":       `<notation name="x" public="p"/>`,
	} {
		cases = append(cases, schemaRule{name, verBoth, s, "", nil}, schemaRule{name + "-twice", verBoth, twice(s), "!", nil})
		for _, bad := range []string{"", "1x", "a:b"} {
			cases = append(cases, schemaRule{name + "-name-" + bad, verBoth, `<` + name + ` name="` + bad + `"` + s[len(name)+len(`< name="x"`):], "!", nil})
		}
	}
	cases = append(cases, []schemaRule{
		{"simple-and-complex", verBoth, ruleST("x", ruleSTRestr("xs:int", "")) + ruleCT("x", ""), "!", nil},
		{"element-and-type", verBoth, `<element name="x"/>` + ruleCT("x", ""), "", nil},
		{"notation-without-identifier", verBoth, `<notation name="x"/>`, "!", nil},
		{"foreign-element", verBoth, `<u:x/>`, "!", nil},
		{"unknown-element", verBoth, `<sequence/>`, "!", nil},
		{"default-attributes", ver11, `[defaultAttributes="t:g"]` + ruleAttrGroup("g", `<attribute name="p" use="required"/>`) + ruleRoot(""), "", []string{`+<t:r p="1"/>`, `-<t:r/>`}},
		{"default-attributes-unknown", ver11, `[defaultAttributes="t:nowhere"]`, "src-resolve", nil},
		{"attribute-of-complex-type", verBoth, ruleCT("C", "") + `<attribute name="x" type="t:C"/>`, "!", nil},
		{"attribute-wrong-inline-type", verBoth, `<attribute name="x"><simpleType>` + ruleSTRestr("xs:int", ruleFacet("minInclusive", "x")) + `</simpleType></attribute>`, "!", nil},
		{"attribute-of-notation", verBoth, `<attribute name="x" type="xs:NOTATION"/>`, "!", nil},
		{"group-of-unknown", verBoth, ruleGroup("g", ruleSeq(`<element ref="t:nowhere"/>`)), "!", nil},
		{"type-circle", verBoth, ruleCT("A", ruleExt("t:B", "")) + ruleCT("B", ruleExt("t:A", "")), "ct-props-correct.3", nil},
		{"substitution-head-type", verBoth, `<element name="r" substitutionGroup="t:m"/><element name="m" substitutionGroup="t:h"/><element name="h" type="xs:int"/>`, "",
			[]string{`+<t:r>1</t:r>`, `-<t:r>x</t:r>`}},
		{"substitution-circle", verBoth, `<element name="r" substitutionGroup="t:m"/><element name="m" substitutionGroup="t:r"/>`, "!", nil},
	}...)
	runSchemaRules(t, cases)
	runDocumentRules(t, []documentRule{
		{"default-attributes-not-imported", ver11, []string{"a.xsd", `<include schemaLocation="b.xsd"/><import namespace="u" schemaLocation="u.xsd"/>`, "=b.xsd",
			ruleHead("t", `defaultAttributes="u:g"`) + `</schema>`, "u:u.xsd", ruleAttrGroup("g", "")}, "src-resolve", nil},
		{"default-attributes-imported", ver11, []string{"a.xsd", `<include schemaLocation="b.xsd"/>`, "=b.xsd",
			ruleHead("t", `defaultAttributes="u:g"`) + `<import namespace="u" schemaLocation="u.xsd"/></schema>`, "u:u.xsd", ruleAttrGroup("g", "")}, "", nil},
	})
}

// What stands in xs:override is a component of a schema document like any
// other: declared by name, and nothing but one of the seven kinds (Structures
// 1.1 §4.2.5, XML Representation Summary, and the schema for schemas).
func TestOverrideContentRules(t *testing.T) {
	orig := `<simpleType name="x"><restriction base="xs:int"/></simpleType><element name="r" type="t:x"/>`
	doc := func(name, content, want string, docs ...string) documentRule {
		return documentRule{name, ver11, []string{"a.xsd", ruleOverride(content), "b.xsd", orig}, want, docs}
	}
	runDocumentRules(t, []documentRule{
		doc("named", `<simpleType name="x"><restriction base="xs:date"/></simpleType>`, "", `+<t:r>2001-01-01</t:r>`, `-<t:r>1</t:r>`),
		doc("annotated", `<annotation/><notation name="n" public="p"/><annotation/>`, "", `+<t:r>1</t:r>`),
		doc("unnamed-type", `<simpleType><restriction base="xs:date"/></simpleType>`, "!"),
		doc("unnamed-notation", `<notation public="p"/>`, "!"),
		doc("include", `<include schemaLocation="b.xsd"/>`, "!"),
		doc("open-content", `<defaultOpenContent><any/></defaultOpenContent>`, "!"),
		doc("particle", `<sequence/>`, "!"),
	})
}

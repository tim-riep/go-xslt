package xsd

import "testing"

// What the schema for schema documents says of a schema document itself: which
// children an element has, in which order and how often, and which attributes
// it needs or cannot have (the XML representation summaries of Structures and
// Datatypes).
func TestSchemaDocumentGrammar(t *testing.T) {
	const bad = errElementContent
	const attr, wild, assert = `<attribute name="a"/>`, `<anyAttribute/>`, `<assert test="true()"/>`
	const attr2, open, any = `<attribute name="b"/>`, `<openContent><any/></openContent>`, `<any/>`
	st := ruleSTRestr("xs:string", "")
	inline := `<simpleType>` + st + `</simpleType>`
	simple := func(body string) string {
		return ruleCT("T", `<simpleContent><restriction base="t:B">`+body+`</restriction></simpleContent>`) +
			ruleCT("B", `<simpleContent><extension base="xs:string">`+attr+attr2+`</extension></simpleContent>`)
	}
	ext := func(body string) string {
		return ruleCT("T", `<simpleContent><extension base="xs:string">`+body+`</extension></simpleContent>`)
	}
	derive := func(how, body string) string {
		return ruleCT("T", `<complexContent><`+how+` base="xs:anyType">`+body+`</`+how+`></complexContent>`)
	}
	alt := `<alternative type="xs:string"/>`
	key := `<key name="k"><selector xpath="x"/><field xpath="@y"/></key>`
	runSchemaRules(t, []schemaRule{
		{"type-in-order", ver11, ruleRoot(open + ruleSeq("") + attr + attr2 + wild + assert + assert), "", nil},
		{"type-assert-before-attribute", ver11, ruleRoot(assert + attr), bad, nil},
		{"type-open-content-after-model", ver11, ruleRoot(ruleSeq("") + open), bad, nil},
		{"open-content-any-twice", ver11, ruleRoot(`<openContent>` + any + any + `</openContent>` + ruleSeq("")), bad, nil},
		{"default-open-content-twice", ver11, `<defaultOpenContent><any/></defaultOpenContent><defaultOpenContent><any/></defaultOpenContent>` + ruleRoot(""), bad, nil},
		{"element-in-order", ver11, `<element name="e" type="xs:anyType">` + alt + key + `</element>`, "", nil},
		{"element-alternative-after-key", ver11, `<element name="e" type="xs:anyType">` + key + alt + `</element>`, bad, nil},
		{"simple-content-in-order", ver11, simple(inline + `<minLength value="1"/><maxLength value="2"/>` + attr + assert), "", nil},
		{"simple-content-type-twice", verBoth, simple(inline + inline), bad, nil},
		{"simple-content-type-after-facet", verBoth, simple(`<minLength value="1"/>` + inline), bad, nil},
		{"simple-content-facet-after-attribute", verBoth, simple(attr + `<minLength value="1"/>`), bad, nil},
		{"extension-assert-before-attribute", ver11, ext(assert + attr), bad, nil},
		{"extension-attribute-after-wildcard", verBoth, ext(wild + attr), bad, nil},
		{"extension-assert-1.0", ver10, ext(assert), bad, nil},
		{"complex-extension-assert-1.0", ver10, derive("extension", assert), bad, nil},
		{"complex-restriction-in-order", ver11, derive("restriction", open+ruleSeq("")+attr+wild+assert), "", nil},
		{"complex-restriction-assert-first", ver11, derive("restriction", assert+ruleSeq("")), bad, nil},
		{"simple-type-twice", verBoth, ruleST("S", st+st), bad, nil},
		{"list-of-two", verBoth, ruleST("S", `<list>`+inline+inline+`</list>`), bad, nil},
		{"union-of-two", verBoth, ruleST("S", `<union>`+inline+inline+`</union>`), "", nil},
		{"simple-type-restriction-type-last", verBoth, ruleST("S", `<restriction><length value="1"/>`+inline+`</restriction>`), bad, nil},
		{"group-of-two", verBoth, `<group name="g">` + ruleSeq("") + ruleSeq("") + `</group>`, bad, nil},
		{"alternative-of-two", ver11, `<element name="e" type="xs:anyType"><alternative>` + inline + inline + `</alternative></element>`, "!", nil},
		{"import-after-declaration", verBoth, ruleRoot("") + `<import namespace="u"/>`, bad, nil},
		{"import-after-annotation", verBoth, `<annotation/><import namespace="u"/><annotation/>` + ruleRoot(""), "", nil},
		{"import-after-open-content", ver11, `<defaultOpenContent><any/></defaultOpenContent><import namespace="u"/>` + ruleRoot(""), bad, nil},

		{"pattern-without-value", verBoth, ruleST("S", ruleSTRestr("xs:string", `<pattern/>`)), attMustAppear, nil},
		{"enumeration-without-value", verBoth, ruleST("S", ruleSTRestr("xs:string", `<enumeration/>`)), attMustAppear, nil},
		{"enumeration-of-nothing", verBoth, ruleST("S", ruleSTRestr("xs:string", ruleFacet("enumeration", ""))), "", nil},
		{"fixed-is-boolean", verBoth, ruleST("S", ruleSTRestr("xs:string", `<length value="1" fixed="yes"/>`)), attInvalid, nil},
		{"fixed-is-one", verBoth, ruleST("S", ruleSTRestr("xs:string", `<length value="1" fixed=" 1 "/>`)), "", nil},
		{"fixed-value-of-an-attribute", verBoth, ruleRoot(`<attribute name="a" fixed="yes"/>`), "", nil},
		{"applies-to-empty-is-boolean", ver11, `<defaultOpenContent appliesToEmpty="yes"><any/></defaultOpenContent>`, attInvalid, nil},
		{"default-attributes-apply-is-boolean", ver11, `<complexType name="T" defaultAttributesApply="no"/>`, attInvalid, nil},
		{"local-type-block", verBoth, `<element name="e"><complexType block=""/></element>`, attNotAllowed, nil},
		{"local-type-final", verBoth, `<element name="e"><complexType final="#all"/></element>`, attNotAllowed, nil},
		{"local-type-abstract", verBoth, `<element name="e"><complexType abstract="false"/></element>`, attNotAllowed, nil},
		{"global-type-all", verBoth, `<complexType name="T" block="#all" final="" abstract="true"/>`, "", nil},
		{"documentation-id", verBoth, `<annotation><documentation id="d"/></annotation>`, attNotAllowed, nil},
		{"appinfo-id", verBoth, `<annotation><appinfo id="d"/></annotation>`, attNotAllowed, nil},
		{"annotation-id", verBoth, `<annotation id="d"><documentation source="s"/></annotation>`, "", nil},
		{"head-in-the-schema-namespace", verBoth, `<element name="e" substitutionGroup="xs:nothing"/>`, "src-resolve", nil},
	})
}

// An extension whose model group has no children, or occurs zero times, has the
// content type of its base (Structures 1.1 §3.4.2.3.3 clauses 2.1 and 4.2.2; 1.0
// §3.4.2), whatever the occurrences written on it.
func TestExtensionByNothing(t *testing.T) {
	base := func(model string) string { return ruleCT("B", model) }
	ext := func(model string) string {
		return ruleCT("T", `<complexContent><extension base="t:B">`+model+`</extension></complexContent>`) + `<element name="r" type="t:T"/>`
	}
	all := `<all minOccurs="0">` + ruleA + `</all>`
	docs := []string{`+<t:r/>`, `+<t:r><a>1</a></t:r>`, `-<t:r><a>1</a><a>1</a></t:r>`}
	runSchemaRules(t, []schemaRule{
		{"all-by-empty-all", verBoth, base(all) + ext(`<all/>`), "", docs},
		{"all-by-empty-sequence", verBoth, base(all) + ext(`<sequence maxOccurs="3"/>`), "", docs},
		{"all-by-group-zero-times", ver11, `<group name="g">` + ruleSeq(ruleB) + `</group>` + base(all) + ext(`<group ref="t:g" minOccurs="0" maxOccurs="0"/>`), "", docs},
		{"empty-all-by-all", verBoth, base(`<all/>`) + ext(all), "", docs},
		{"empty-choice-is-a-content", ver11, base(`<sequence minOccurs="0">`+ruleA+`</sequence>`) + ext(`<choice/>`), "", []string{`-<t:r/>`, `-<t:r><a>1</a></t:r>`}},
	})
}

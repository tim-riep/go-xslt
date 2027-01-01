package xsd

import "testing"

// The names an assertion or type alternative may use are those of XPath and of
// the built-in datatypes (Structures 1.1 §3.13.6.2 clause 2.2): any other is a
// static error, so an error of the schema.
func TestXPathNamesInSchemas(t *testing.T) {
	const min = `<simpleType name="S"><restriction base="xs:int"/></simpleType>`
	assert := func(attrs, test string) string {
		return ruleRoot(`<attribute name="k"/><assert ` + attrs + ` test="` + test + `"/>`)
	}
	alt := func(attrs, test string) string {
		return min + `<element name="e"><alternative ` + attrs + ` test="` + test + `" type="xs:string"/></element>`
	}
	const fn = `xmlns:fn="http://www.w3.org/2005/xpath-functions"`
	const bad, badAlt = "as-props-correct.2", "tac-props-correct.2"
	runSchemaRules(t, []schemaRule{
		{"built-in-type", ver11, assert("", "@k castable as xs:int"), "", nil},
		{"type-by-default-namespace", ver11, assert(`xpathDefaultNamespace="http://www.w3.org/2001/XMLSchema"`, "@k castable as int"), "", nil},
		{"schema-type", ver11, min + assert("", "@k castable as t:S"), bad, nil},
		{"schema-type-instance", ver11, alt("", "@k instance of t:S"), badAlt, nil},
		{"schema-type-of-an-attribute", ver11, min + assert("", "@k instance of attribute(*, t:S)"), bad, nil},
		{"constructor", ver11, assert("", "xs:int(@k) gt 1"), "", nil},
		{"schema-constructor", ver11, min + assert("", "t:S(@k) gt 1"), bad, nil},
		{"function", ver11, assert("", "starts-with(@k, 'a')"), "", nil},
		{"function-with-prefix", ver11, assert(fn, "fn:starts-with(@k, 'a')"), "", nil},
		{"prefix-not-bound", ver11, assert("", "fn:starts-with(@k, 'a')"), bad, nil},
		{"prefix-not-bound-in-a-step", ver11, alt("", "@z:k"), badAlt, nil},
		{"no-such-function", ver11, assert("", "begins-with(@k, 'a')"), bad, nil},
		{"function-arguments", ver11, alt("", "not()"), badAlt, nil},
	})
}

// The values of xs:QName and xs:NOTATION are names with a namespace: a name
// without a prefix is in the default namespace of the place where it is written
// (Datatypes §3.2.18, §4.3.5).
func TestEnumeratedNamesHaveNamespaces(t *testing.T) {
	list := `<enumeration value="x"/>`
	many := list
	for _, c := range "abcdefghijklmnop" {
		many += `<enumeration value="n` + string(c) + `"/>`
	}
	// The schema's default namespace is that of XML Schema.
	docs := []string{`-<t:r>x</t:r>`, `+<t:r xmlns="http://www.w3.org/2001/XMLSchema">x</t:r>`, `+<t:r>xs:x</t:r>`, `-<t:r xmlns="u">x</t:r>`, `-<t:r>xs:y</t:r>`}
	el := `<element name="r" type="t:S"/><notation name="x" public="p"/>`
	runSchemaRules(t, []schemaRule{
		{"qname", verBoth, el + ruleST("S", ruleSTRestr("xs:QName", list)), "", docs},
		{"qname-of-many", verBoth, el + ruleST("S", ruleSTRestr("xs:QName", many)), "", docs},
		{"union", verBoth, el + ruleST("Q", ruleSTRestr("xs:QName", list)) + ruleST("S", `<union memberTypes="t:Q xs:int"/>`), "", append(docs, `+<t:r>1</t:r>`)},
		{"list-of", verBoth, el + ruleST("Q", ruleSTRestr("xs:QName", list)) + ruleST("S", `<list itemType="t:Q"/>`), "", append(docs, `+<t:r>xs:x xs:x</t:r>`)},
	})
}

package xsd

import (
	"strings"
	"testing"
)

// Two particles of one name with declarations that differ: a child is governed
// by that of the particle it matches (Structures §3.4.4).
func TestTwoDeclarationsOfOneNameRules(t *testing.T) {
	types := ruleCT("T", ruleSeq(ruleAOpt)) + ruleCT("E", ruleExt("t:T", ruleSeq(ruleBOpt))) + ruleCT("R", ruleRestr("t:T", ``))
	huge := `<sequence minOccurs="0">` + ruleRepeat(ruleRepeat(ruleRepeat(`<element name="p"/><element name="q"/>`, 50), 50), 50) + `</sequence>`
	keyed := func(first, second string) string {
		return `<element name="r"><complexType><sequence><element name="a" type="xs:int" ` + first + `/><element name="b"/><element name="a" type="xs:int" ` + second + `/></sequence></complexType>` +
			ruleKey("key", `name="k"`, "a", ".") + `</element>`
	}
	runSchemaRules(t, []schemaRule{
		{"block", verBoth, types + ruleRoot(ruleSeq(`<element name="x" type="t:T" block="extension"/><element name="y"/><element name="x" type="t:T" block="restriction"/>`)), "", []string{
			`+<t:r><x/><y/><x/></t:r>`, `+<t:r><x xsi:type="t:R"/><y/><x xsi:type="t:E"/></t:r>`,
			`-<t:r><x xsi:type="t:E"/><y/><x/></t:r>`, `-<t:r><x/><y/><x xsi:type="t:R"/></t:r>`}},
		{"same-block", verBoth, types + ruleRoot(ruleSeq(`<element name="x" type="t:T" block="extension"/><element name="y"/><element name="x" type="t:T" block="extension"/>`)), "", []string{
			`-<t:r><x xsi:type="t:E"/><y/><x/></t:r>`, `-<t:r><x/><y/><x xsi:type="t:E"/></t:r>`, `+<t:r><x/><y/><x xsi:type="t:R"/></t:r>`}},
		{"key", verBoth, keyed(``, ``), "", []string{"+<t:r>\n<a>1</a> <b/> <a>2</a>\n</t:r>", `-cvc-identity-constraint.4 <t:r><a>1</a><b/><a>1</a></t:r>`}},
		{"key-on-one-nillable", verBoth, keyed(``, `nillable="true"`), "", []string{"-cvc-identity-constraint.4.2.3 <t:r>\n<a>1</a> <b/> <a>2</a>\n</t:r>"}},
		// Open content is not counted: an automaton attributes the children, of a model as large too.
		{"large-model", ver11, `<element name="r"><complexType><openContent><any namespace="u" processContents="lax"/></openContent><sequence><choice><sequence><element name="x"/><element name="a" nillable="true" type="xs:int"/></sequence><sequence><element name="y"/><element name="a" type="xs:int"/></sequence></choice>` + huge + `</sequence></complexType></element>`, "", []string{
			`+<t:r><x/><u:o/><a xsi:nil="true"/></t:r>`, `+<t:r><y/><a>1</a></t:r>`, `-<t:r><y/><a>x</a></t:r>`, `-<t:r><y/><a xsi:nil="true"/></t:r>`}},
	})

	// Where the content is wrong, the particle of a child after the defect
	// cannot be told, and nothing is said of it that may be false.
	for _, tc := range []struct {
		schema string
		codes  []string
	}{
		{keyed(``, `nillable="true"`), []string{"cvc-complex-type.2.4"}},
		{keyed(`nillable="true"`, `nillable="true" default="1"`), []string{"cvc-complex-type.2.4", "cvc-identity-constraint.4.2.3"}},
	} {
		s, err := Compile([]string{ruleSchema("t", tc.schema)}, "", Version10)
		if err != nil {
			t.Fatal(err)
		}
		res, err := s.ValidateOpts(ruleInstance(`<t:r> <z/> <a>1</a> </t:r>`), "", 0)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, e := range res.Errors {
			got[e.Code] = true
		}
		if len(got) != len(tc.codes) {
			t.Errorf("%v, want %v", res.Errors, tc.codes)
		}
		for _, c := range tc.codes {
			if !got[c] {
				t.Errorf("%v, want %v", res.Errors, tc.codes)
			}
		}
	}
}

// Attributes with a default as fields, and attributes no declaration governs
// (§3.11.4).
func TestFieldAttributeRules(t *testing.T) {
	r := func(attrs, constraints string) string {
		return `[elementFormDefault='qualified']<attribute name="d" type="xs:int" default="1"/><element name="r"><complexType><sequence><element name="i" minOccurs="0" maxOccurs="unbounded"><complexType><sequence><element name="s" type="xs:int" minOccurs="0"/></sequence>` + attrs + `</complexType></element></sequence></complexType>` + constraints + `</element>`
	}
	unique := func(field string) string { return ruleKey("unique", `name="k"`, "t:i", field) }
	d := `<attribute ref="t:d"/>`
	runSchemaRules(t, []schemaRule{
		{"default", verBoth, r(d, unique("@t:d")), "", []string{`+<t:r><t:i/><t:i t:d="2"/></t:r>`, `-<t:r><t:i/><t:i t:d="1"/></t:r>`, `-<t:r><t:i/><t:i/></t:r>`}},
		{"default-by-namespace", verBoth, r(d+`<attribute name="e" default="1"/>`, unique("@t:*")), "", []string{`+<t:r><t:i/><t:i t:d="2"/></t:r>`, `-<t:r><t:i/><t:i t:d="01"/></t:r>`}},
		{"default-named-twice", verBoth, r(d, unique("@t:d|attribute::t:d")), "", []string{`+<t:r><t:i/><t:i t:d="2"/></t:r>`, `-<t:r><t:i/><t:i/></t:r>`}},
		{"default-of-descendants", verBoth, r(d, unique(".//@t:d")), "", []string{`+<t:r><t:i><t:s>1</t:s></t:i><t:i t:d="2"/></t:r>`, `-<t:r><t:i><t:s>1</t:s></t:i><t:i t:d="1"/></t:r>`}},
		{"default-of-the-node", verBoth, r(d, unique("./@t:d")), "", []string{`-<t:r><t:i/><t:i/></t:r>`}},
		{"xsi-type", verBoth, strings.Replace(ruleKeyed("xs:decimal", unique("@xsi:type")), "[", "[xmlns:xsi='http://www.w3.org/2001/XMLSchema-instance' ", 1), "", []string{
			`+<t:r><t:i xsi:type="xs:int">1</t:i><t:i xsi:type="xs:byte">1</t:i><t:i>1</t:i></t:r>`, `-<t:r><t:i xsi:type="xs:int">1</t:i><t:i xsi:type="xs:int">2</t:i></t:r>`}},
		{"xml-lang", verBoth, r(`<anyAttribute namespace="http://www.w3.org/XML/1998/namespace" processContents="lax"/>`, unique("@xml:lang")), "", []string{
			`+<t:r><t:i xml:lang="en"/><t:i xml:lang="de"/></t:r>`, `-<t:r><t:i xml:lang="en"/><t:i xml:lang="en"/></t:r>`}},
	})
}

// What a skip wildcard takes is not assessed: in 1.1 it is no part of a
// selector's nodes either (§3.11.4: element nodes that are assessed).
func TestSkippedNodesOfConstraintsRules(t *testing.T) {
	r := func(process string) string {
		return `[elementFormDefault='qualified']<element name="r"><complexType><choice minOccurs="0" maxOccurs="unbounded"><element name="i" type="xs:int"/><any namespace="u" processContents="` + process + `"/></choice></complexType>` + ruleKey("unique", `name="k"`, ".//t:i", ".") + `</element><element name="i" type="xs:int"/>`
	}
	doc := `<t:r><t:i>1</t:i><u:x><t:i>1</t:i></u:x><t:i>2</t:i><t:i>3</t:i></t:r>`
	runSchemaRules(t, []schemaRule{
		{"skip", ver11, r("skip"), "", []string{"+" + doc, `-<t:r><t:i>1</t:i><u:x><t:i>1</t:i></u:x><t:i>1</t:i></t:r>`}},
		{"lax", ver11, r("lax"), "", []string{"-" + doc}},
	})
}

// A nilled element of complex type inside one whose type has assertions.
func TestNilledInsideAssertedRules(t *testing.T) {
	schema := `<element name="r"><complexType><sequence><element name="n" nillable="true" maxOccurs="2"><complexType><sequence><element name="x"/></sequence><attribute name="a" type="xs:int"/></complexType></element></sequence><assert test="sum(n/@a) eq 3"/></complexType></element>`
	runSchemaRules(t, []schemaRule{
		{"nilled", ver11, schema, "", []string{
			`+<t:r><n xsi:nil="true" a="3"/></t:r>`, `+<t:r><n xsi:nil="true" a="1"/><n a="2"><x/></n></t:r>`,
			`-<t:r><n xsi:nil="true" a="2"/></t:r>`, `-<t:r><n xsi:nil="true" a="x"/></t:r>`, `-<t:r><n xsi:nil="true" a="3"><x/></n></t:r>`}},
	})
}

// Fixed values of dates with and without a timezone, and lengths of binary
// values written with spaces.
func TestMoreValueRules(t *testing.T) {
	date := func(fixed string) string { return `<element name="r" type="xs:date" fixed="` + fixed + `"/>` }
	runSchemaRules(t, []schemaRule{
		{"with-timezone", verBoth, date("2001-01-01Z"), "", []string{`+<t:r/>`, `+<t:r>2001-01-01-00:00</t:r>`, `-<t:r>2001-01-01</t:r>`, `-<t:r>2001-01-01-01:00</t:r>`}},
		{"without-timezone", verBoth, date("2001-01-01"), "", []string{`+<t:r> 2001-01-01 </t:r>`, `-<t:r>2001-01-01Z</t:r>`}},
		{"base64-length", verBoth, ruleST("S", ruleSTRestr("xs:base64Binary", ruleFacet("length", "3"))) + `<element name="r" type="t:S"/>`, "", []string{
			`+<t:r>YWJj</t:r>`, `+<t:r>YW Jj</t:r>`, `+<t:r>Y W J j</t:r>`, `-<t:r>YWI=</t:r>`, `-<t:r>YWJjZA==</t:r>`}},
		{"length-order", verBoth, ruleST("S", ruleSTRestr("xs:string", ruleFacet("minLength", "3")+ruleFacet("maxLength", "2"))), "!", nil},
		{"digits-order", verBoth, ruleST("S", ruleSTRestr("xs:decimal", ruleFacet("totalDigits", "3")+ruleFacet("fractionDigits", "4"))), "!", nil},
		{"no-pattern", verBoth, ruleST("S", ruleSTRestr("xs:string", ruleFacet("pattern", "("))), "!", nil},
	})
}

package xsd

import (
	"testing"
)

// ruleKeyed is an element r with items i of the type typ and constraints.
func ruleKeyed(typ, constraints string) string {
	return `[elementFormDefault='qualified']<element name="r"><complexType><sequence><element name="i" type="` + typ + `" minOccurs="0" maxOccurs="unbounded"/></sequence></complexType>` + constraints + `</element>`
}

func ruleKey(kind, attrs, selector string, fields ...string) string {
	s := `<` + kind + ` ` + attrs + `><selector xpath="` + selector + `"/>`
	for _, f := range fields {
		s += `<field xpath="` + f + `"/>`
	}
	return s + `</` + kind + `>`
}

// How identity constraints are written (Structures §3.11.2, §3.11.3, §3.11.6).
func TestIdentityDefinitionRules(t *testing.T) {
	str := func(c string) string { return ruleKeyed("xs:string", c) }
	key := ruleKey("key", `name="k"`, "t:i", ".")
	runSchemaRules(t, []schemaRule{
		{"key", verBoth, str(key), "", []string{`+<t:r><t:i>a</t:i><t:i>b</t:i></t:r>`, `-cvc-identity-constraint.4 <t:r><t:i>a</t:i><t:i>a</t:i></t:r>`}},
		{"no-name", verBoth, str(ruleKey("key", ``, "t:i", ".")), "!", nil},
		{"bad-name", verBoth, str(ruleKey("key", `name="1"`, "t:i", ".")), "!", nil},
		{"no-selector", verBoth, str(`<key name="k"><field xpath="."/></key>`), "!", nil},
		{"no-field", verBoth, str(`<key name="k"><selector xpath="t:i"/></key>`), "!", nil},
		{"same-name", verBoth, str(key + ruleKey("unique", `name="k"`, "t:i", ".")), "!", nil},
		{"keyref-to-keyref", verBoth, str(key + ruleKey("keyref", `name="a" refer="t:k"`, "t:i", ".") + ruleKey("keyref", `name="b" refer="t:a"`, "t:i", ".")), "!", nil},
		{"keyref-unresolved", verBoth, str(ruleKey("keyref", `name="a" refer="t:k"`, "t:i", ".")), "!", nil},
		{"keyref-not-imported", verBoth, str(key + ruleKey("keyref", `name="a" refer="u:k"`, "t:i", ".")), "src-resolve", nil},
		{"keyref-fields", verBoth, str(key + ruleKey("keyref", `name="a" refer="t:k"`, "t:i", ".", "@a")), "c-props-correct", nil},
		// @ref is new in 1.1 (§3.11.2).
		{"ref", ver10, str(key) + `<element name="s"><complexType/><key ref="t:k"/></element>`, "!", nil},
		{"ref", ver11, str(key) + `<element name="s"><complexType><sequence><element ref="t:i" maxOccurs="9"/></sequence></complexType><key ref="t:k"><annotation/></key></element><element name="i" type="xs:string"/>`, "", []string{
			`+<t:s><t:i>a</t:i><t:i>b</t:i></t:s>`, `-cvc-identity-constraint.4 <t:s><t:i>a</t:i><t:i>a</t:i></t:s>`}},
		{"ref-twice", ver11, str(key) + `<element name="s"><complexType/><key ref="t:k"/></element><element name="q"><complexType/><key ref="t:k"/></element>`, "", nil},
		{"ref-of-a-keyref", ver11, str(key+ruleKey("keyref", `name="a" refer="t:k"`, "t:i", ".")) + `<element name="s"><complexType><sequence><any processContents="lax" maxOccurs="9"/></sequence></complexType><keyref ref="t:a"/></element>`, "", []string{
			`-cvc-identity-constraint.4.3 <t:s><t:i xsi:type="xs:string">a</t:i></t:s>`, `-cvc-identity-constraint.3 <t:s><t:i>a</t:i></t:s>`, `+<t:s><t:r><t:i>a</t:i></t:r></t:s>`}},
		{"ref-and-name", ver11, str(key) + `<element name="s"><complexType/><key name="l" ref="t:k"/></element>`, "src-identity-constraint", nil},
		{"ref-and-refer", ver11, str(key) + `<element name="s"><complexType/><keyref ref="t:k" refer="t:k"/></element>`, "src-identity-constraint", nil},
		{"ref-and-content", ver11, str(key) + `<element name="s"><complexType/><key ref="t:k"><selector xpath="*"/></key></element>`, "!", nil},
		{"ref-unresolved", ver11, `<element name="s"><complexType/><key ref="t:k"/></element>`, "src-resolve", nil},
		{"ref-to-another-kind", ver11, str(key) + `<element name="s"><complexType/><unique ref="t:k"/></element>`, "!", nil},
	})
}

// The subset of XPath of a selector and a field (§3.11.6.2, §3.11.6.3).
func TestIdentityPathRules(t *testing.T) {
	for _, tc := range []struct {
		path            string
		selector, field bool
	}{
		{"t:i", true, true}, {" t:i ", true, true}, {".", true, true}, {"*", true, true}, {"t:*", true, true}, {"./t:i", true, true},
		{".//t:i", true, true}, {". // t:i", true, true}, {"t:i | *", true, true}, {"child::t:i", true, true}, {"child :: t:i / *", true, true},
		{"@a", false, true}, {"attribute::a", false, true}, {".//@a", false, true}, {"t:i/@t:*", false, true}, {"@*", false, true}, {"@ a|@b", false, true},
		{"", false, false}, {" ", false, false}, {"t:i |", false, false}, {"/t:i", false, false}, {"t:i/", false, false}, {"t:i//t:i", false, false}, {".//", false, false},
		{"t :i", false, false}, {"t: i", false, false}, {"zz:i", false, false}, {"1:i", false, false}, {":i", false, false}, {"t:1", false, false}, {"t:i t:i", false, false}, {"a b", false, false}, {"a or b", false, false}, {"t:i div t:i", false, false}, {". .", false, false},
		{"@a/t:i", false, false}, {"@", false, false}, {"@@a", false, false}, {"t:i[1]", false, false}, {"..", false, false}, {"parent::t:i", false, false}, {"self::t:i", false, false}, {"id('a')", false, false},
		{"text()", false, false}, {"$a", false, false}, {"'a'", false, false}, {"@zz:a", false, false}, {"@t:", false, false}, {"child::", false, false}, {"child::1", false, false},
	} {
		want := func(ok bool) string {
			if ok {
				return ""
			}
			return "!"
		}
		runSchemaRules(t, []schemaRule{
			{"selector " + tc.path, verBoth, ruleKeyed("xs:string", ruleKey("unique", `name="k"`, tc.path, "@a")), want(tc.selector), nil},
			{"field " + tc.path, verBoth, ruleKeyed("xs:string", ruleKey("unique", `name="k"`, "t:i", tc.path)), want(tc.field), nil},
		})
	}
}

// Values of fields are compared as values of their types (§3.11.4).
func TestFieldValueRules(t *testing.T) {
	uniq := ruleKey("unique", `name="k"`, "t:i", ".")
	doc := func(say, a, b string) string { return say + `<t:r><t:i>` + a + `</t:i><t:i>` + b + `</t:i></t:r>` }
	same := func(a, b string) string { return doc("-cvc-identity-constraint.4 ", a, b) }
	differ := func(a, b string) string { return doc("+", a, b) }
	runSchemaRules(t, []schemaRule{
		{"decimal", verBoth, ruleKeyed("xs:decimal", uniq), "", []string{same("1", " 01.0 "), differ("1", "1.1"), same("123456789012345678901234567890", "0123456789012345678901234567890")}},
		{"string", verBoth, ruleKeyed("xs:string", uniq), "", []string{differ("a", " a"), same("ab", "a<!-- c -->b"), differ("ab", "a<!-- c -->c"), same("ab", "<![CDATA[a]]><?p?>b")}},
		{"token", verBoth, ruleKeyed("xs:token", uniq), "", []string{same("a  b", " a b ")}},
		{"boolean", verBoth, ruleKeyed("xs:boolean", uniq), "", []string{same("true", "1"), differ("0", "1")}},
		{"time", verBoth, ruleKeyed("xs:time", uniq), "", []string{same("00:00:00", "24:00:00"), same("12:00:00Z", "13:00:00+01:00"), differ("12:00:00Z", "12:00:00"), differ("12:00:00", "12:00:00.1")}},
		{"dateTime", verBoth, ruleKeyed("xs:dateTime", uniq), "", []string{same("2020-01-01T24:00:00", "2020-01-02T00:00:00"), same("2020-01-01T00:00:00Z", "2020-01-01T01:00:00+01:00")}},
		{"dateTimeStamp", ver11, ruleKeyed("xs:dateTimeStamp", uniq), "", []string{same("2020-01-01T00:00:00Z", "2020-01-01T01:00:00+01:00"), differ("2020-01-01T00:00:00Z", "2020-01-01T00:00:01Z")}},
		{"list", verBoth, ruleKeyed("t:L", uniq) + ruleST("L", `<list itemType="xs:int"/>`), "", []string{same("1 2", "01  2"), differ("1 2", "12"), same("", " "), differ("", "1")}},
		{"qname", verBoth, ruleKeyed("xs:QName", uniq), "", []string{
			`-cvc-identity-constraint.4 <t:r><t:i>t:a</t:i><t:i xmlns:v="t">v:a</t:i></t:r>`, `+<t:r><t:i>t:a</t:i><t:i>u:a</t:i></t:r>`}},
		{"not-typed", verBoth, ruleKeyed("xs:anyType", uniq), "", nil},
	})
}

// What a field may select (§3.11.4 clause 3): one node at most, and with a
// simple type.
func TestFieldNodeRules(t *testing.T) {
	c := func(more string) string {
		return ruleCT("C", `<sequence><element name="v" type="xs:int" minOccurs="0" maxOccurs="2"/><element name="w" type="xs:int" minOccurs="0"/><element name="x" type="t:E" minOccurs="0"/></sequence><attribute name="a" type="xs:int"/><attribute name="b" type="xs:int"/>`+more) +
			ruleCT("E", ruleSeq(`<element name="y" type="xs:int" minOccurs="0"/>`)) + `<attribute name="g" type="xs:int"/>`
	}
	keyed := func(typeMore string, fields ...string) string {
		return ruleKeyed("t:C", ruleKey("unique", `name="k"`, "t:i", fields...)) + c(typeMore)
	}
	anyAttr := func(proc string) string { return `<anyAttribute namespace="##any" processContents="` + proc + `"/>` }
	runSchemaRules(t, []schemaRule{
		{"two-nodes", verBoth, keyed("", "t:v"), "", []string{`+<t:r><t:i><t:v>1</t:v></t:i><t:i><t:v>2</t:v></t:i></t:r>`, `-cvc-identity-constraint.3 <t:r><t:i><t:v>1</t:v><t:v>2</t:v></t:i></t:r>`}},
		{"two-nodes-after-a-missing-one", verBoth, keyed("", "@a", "t:v"), "", []string{`+<t:r><t:i><t:v>1</t:v></t:i></t:r>`, `-cvc-identity-constraint.3 <t:r><t:i><t:v>1</t:v><t:v>2</t:v></t:i></t:r>`}},
		{"two-attributes-after-a-missing-one", verBoth, keyed("", "t:v", "@a", "@a|@b"), "", []string{`+<t:r><t:i a="1"/></t:r>`, `-cvc-identity-constraint.3 <t:r><t:i a="1" b="1"/></t:r>`}},
		{"complex-content", verBoth, keyed("", "t:x"), "", []string{`+<t:r><t:i/></t:r>`, `-cvc-identity-constraint.3 <t:r><t:i><t:x/></t:i></t:r>`}},
		{"complex-content-after-a-missing-one", verBoth, keyed("", "@a", "t:x"), "", []string{`+<t:r><t:i/></t:r>`, `-cvc-identity-constraint.3 <t:r><t:i><t:x/></t:i></t:r>`}},
		{"wildcard-attribute", verBoth, keyed(anyAttr("strict"), "@t:g"), "", []string{`+<t:r><t:i t:g="1"/><t:i t:g="2"/></t:r>`, `-cvc-identity-constraint.4 <t:r><t:i t:g="1"/><t:i t:g="1"/></t:r>`,
			`-cvc-identity-constraint.4 <t:r><t:i t:g="1"/><t:i t:g="01"/></t:r>`}},
		{"wildcard-attribute-not-assessed", verBoth, keyed(anyAttr("skip"), "@t:g"), "", []string{`+<t:r><t:i t:g="x"/><t:i t:g="y"/></t:r>`}},
		{"xsi-attribute", verBoth, keyed("", "@xsi:type"), "!", nil}, // the prefix is not bound in the schema
		{"any-attribute-of-a-namespace", verBoth, keyed(anyAttr("lax"), "@t:*"), "", []string{`-cvc-identity-constraint.3 <t:r><t:i t:g="1" t:h="1"/></t:r>`}},
	})
}

// Names of identity constraints are unique in the whole schema (§3.17.6.1).
func TestIdentityNamesOfDocumentsRules(t *testing.T) {
	el := func(name, key string) string {
		return `<element name="` + name + `"><complexType/>` + ruleKey("key", `name="`+key+`"`, "*", "@a") + `</element>`
	}
	runDocumentRules(t, []documentRule{
		{"different", verBoth, []string{"a.xsd", `<include schemaLocation="b.xsd"/>` + el("r", "k"), "b.xsd", el("s", "l")}, "", nil},
		{"same", verBoth, []string{"a.xsd", `<include schemaLocation="b.xsd"/>` + el("r", "k"), "b.xsd", el("s", "k")}, "!", nil},
		{"other-namespace", verBoth, []string{"a.xsd", `<import namespace="u" schemaLocation="b.xsd"/>` + el("r", "k"), "u:b.xsd", el("s", "k")}, "", nil},
	})
}

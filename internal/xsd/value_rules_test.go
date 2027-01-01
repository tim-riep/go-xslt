package xsd

import (
	"strings"
	"testing"
)

// The members of a base's and an extension's xs:all form one group; the two
// must agree in minOccurs (1.1 §3.4.2.3.3 clause 4.2.3.2, §3.9.6.2 clause 3).
func TestAllExtensionRules(t *testing.T) {
	ext := func(base, derived string) string {
		return ruleCT("B", `<all minOccurs="`+base+`">`+ruleA+`</all>`) + ruleCT("E", ruleExt("t:B", `<all minOccurs="`+derived+`">`+ruleB+`</all>`)) + `<element name="r" type="t:E"/>`
	}
	runSchemaRules(t, []schemaRule{
		{"required", ver11, ext("1", "1"), "", []string{`+<t:r><b/><a/></t:r>`, `-<t:r/>`, `-<t:r><a/></t:r>`}},
		{"optional", ver11, ext("0", "0"), "", []string{`+<t:r><b/><a/></t:r>`, `+<t:r/>`, `-<t:r><a/></t:r>`}},
		{"base-optional", ver11, ext("0", "1"), "!", nil},
		{"extension-optional", ver11, ext("1", "0"), "!", nil},
		{"in-1.0", ver10, ext("1", "1"), "!", nil},
	})
}

// Values of enumerations (Datatypes §4.3.5): equality in the value space, of a
// union's members too, and of many values as of few.
func TestEnumerationValueRules(t *testing.T) {
	enum := func(base string, values ...string) string {
		var b strings.Builder
		for _, v := range values {
			b.WriteString(ruleFacet("enumeration", v))
		}
		return `<simpleType name="S">` + ruleSTRestr(base, b.String()) + `</simpleType><element name="r" type="t:S"/>`
	}
	many := func(first, format string) []string { // enough for the index
		out := []string{first}
		for i := 10; i < 60; i++ {
			out = append(out, strings.ReplaceAll(format, "#", string(rune('0'+i/10))+string(rune('0'+i%10))))
		}
		return out
	}
	el := func(v string) string { return `<t:r xmlns:p="u" xmlns:q="u">` + v + `</t:r>` }
	runSchemaRules(t, []schemaRule{
		{"decimal", verBoth, enum("xs:decimal", many("1.50", "#.0")...), "", []string{"+" + el("1.5"), "+" + el("010"), "-" + el("1.51"), "-" + el("x")}},
		{"double", verBoth, enum("xs:double", many("NaN", "#e0")...), "", []string{"+" + el("NaN"), "+" + el("10"), "-" + el("INF")}},
		{"duration", verBoth, enum("xs:duration", many("P1Y", "PT#H")...), "", []string{"+" + el("P12M"), "+" + el("PT600M"), "-" + el("P365D")}},
		{"date", verBoth, enum("xs:date", many("2001-01-01Z", "2000-01-#")[:20]...), "", []string{"+" + el("2001-01-01Z"), "+" + el("2001-01-01+00:00"), "-" + el("2001-01-01"), "-" + el("2000-01-10Z")}},
		{"hexBinary", verBoth, enum("xs:hexBinary", many("ab", "#")...), "", []string{"+" + el("AB"), "-" + el("AC")}},
		{"boolean", ver11, enum("xs:language", many("en", "x-#")...), "", []string{"+" + el("en"), "-" + el("de")}},
		{"QName", verBoth, enum("xs:QName", many("u:a", "t:n#")...), "", []string{"+" + el("p:a"), "+" + el("t:n10"), "-" + el("t:a"), "-" + el("a")}},
	})
	union := `<simpleType name="Even">` + ruleSTRestr("xs:integer", ruleFacet("pattern", ".*[02468]")) + `</simpleType>` +
		`<simpleType name="Odd">` + ruleSTRestr("xs:decimal", ruleFacet("pattern", ".*[13579]|3\\.0")) + `</simpleType>` +
		`<simpleType name="Q">` + ruleSTRestr("xs:QName", ruleFacet("pattern", "p:.*")) + `</simpleType>` +
		`<simpleType name="Ints"><list itemType="xs:int"/></simpleType>` +
		`<simpleType name="U"><union memberTypes="t:Even t:Odd t:Q xs:QName xs:date t:Ints"/></simpleType>`
	runSchemaRules(t, []schemaRule{
		{"union", verBoth, union + strings.ReplaceAll(enum("t:U", "2", "3.0", "u:a", "2001-01-01", "7 8"), "t:S\"/>", `t:S"/>`), "", []string{
			"+" + el("2"), "+" + el("02"), "-" + el("4"),
			"+" + el("3"), "+" + el("3.0"), "-" + el("5"), // of the integers "3.0" is none, of the decimals 3 is one
			"+" + el("p:a"), "+" + el("q:a"), "+" + el("u:a"), "-" + el("p:b"), // two types of the primitive xs:QName
			"+" + el("2001-01-01"), "-" + el("2001-01-02"),
			"+" + el("7 8"), "+" + el("07 8"), "-" + el("7 9"), "-" + el("7 8 9")}},
	})
}

// xs:anyURI in 1.0 is a URI reference of RFC 2396 after escaping (Datatypes
// 1.0 §3.2.17: a space is allowed, though discouraged); 1.1 takes any string (§3.3.17).
func TestAnyURIRules(t *testing.T) {
	enum := func(v string) string { return ruleST("S", ruleSTRestr("xs:anyURI", ruleFacet("enumeration", v))) }
	var cases []schemaRule
	for _, v := range []string{"", "a", "a/b?c#d", "http://e.org/a%20b", "x+1.y-z:rest", "a/b:c", "#f", "é", "a b", "The {id} of ^x | `y`", "http://e.org/a b"} {
		cases = append(cases, schemaRule{"good " + v, verBoth, enum(v), "", nil})
	}
	for _, v := range []string{"%", "%4", "%4x", ":a", "1a:b", "a_b:c", "a:", "a:#f", "a\\b"} {
		cases = append(cases, schemaRule{"bad " + v, ver10, enum(v), "!", nil}, schemaRule{"bad " + v, ver11, enum(v), "", nil})
	}
	runSchemaRules(t, cases)
}

// $value of an assertion on a simple type: the value of the type, for a union
// that of the member that takes it, for a list its items (1.1 §3.13.4.1).
func TestAssertionValueRules(t *testing.T) {
	typ := func(def, test string) string {
		return `<simpleType name="B">` + def + `</simpleType><simpleType name="S"><restriction base="t:B"><assertion test="` + test + `"/></restriction></simpleType><element name="r" type="t:S"/>` +
			`<element name="c"><complexType><simpleContent><extension base="t:B"><assert test="` + test + `"/></extension></simpleContent></complexType></element>`
	}
	both := func(sign, v string) []string {
		return []string{sign + `<t:r>` + v + `</t:r>`, sign + `<t:c>` + v + `</t:c>`}
	}
	docs := func(d ...string) (out []string) {
		for _, v := range d {
			out = append(out, both(v[:1], v[1:])...)
		}
		return out
	}
	union := `<union memberTypes="xs:integer xs:date xs:string"/>`
	runSchemaRules(t, []schemaRule{
		{"atomic", ver11, typ(ruleSTRestr("xs:integer", ""), "$value mod 2 eq 0"), "", docs("+2", "-3")},
		{"list", ver11, typ(`<list itemType="xs:integer"/>`, "sum($value) eq 6 and count($value) eq 3"), "", docs("+1 2 3", "-6", "-1 2 4", "-1 2")},
		{"union-integer", ver11, typ(union, "$value instance of xs:integer"), "", docs("+1", "-2001-01-01", "-x")},
		{"union-date", ver11, typ(union, "$value instance of xs:date"), "", docs("-1", "+2001-01-01", "-x")},
		{"union-string", ver11, typ(union, "$value instance of xs:string"), "", docs("-1", "-2001-01-01", "+x")},
		{"list-of-union", ver11, typ(`<list><simpleType>`+union+`</simpleType></list>`, "$value[1] instance of xs:integer and $value[2] instance of xs:date"), "", docs("+1 2001-01-01", "-2001-01-01 1")},
		{"union-with-a-list", ver11, typ(`<union><simpleType><list itemType="xs:integer"/></simpleType><simpleType>`+ruleSTRestr("xs:string", "")+`</simpleType></union>`, "count($value) eq 2"), "", docs("+1 2", "-1", "-x y")},
		{"union-with-a-qname", ver11, `<simpleType name="B"><union memberTypes="xs:QName xs:integer"/></simpleType>` +
			`<element name="c"><complexType><simpleContent><extension base="t:B"><assert test="not($value instance of xs:integer)"/></extension></simpleContent></complexType></element>`, "", []string{`+<t:c>t:a</t:c>`, `-<t:c>1</t:c>`}},
		{"function-item", ver11, typ(ruleSTRestr("xs:integer", ""), "for-each((1 to 3), function($x) { $x * $value })[3] eq 6"), "", docs("+2", "-3", "+2")},
		{"wrong-type", ver11, typ(ruleSTRestr("xs:string", ""), "$value + 1 eq 2"), "", docs("-1")},
		{"other-variable", ver11, typ(ruleSTRestr("xs:string", ""), "$other"), "!", nil},
	})
}

// Conditional type assignment with inherited attributes (1.1 §3.12.4).
func TestInheritedAttributeRules(t *testing.T) {
	schema := `<element name="r"><complexType><sequence><any processContents="lax" minOccurs="0" maxOccurs="unbounded"/></sequence><attribute name="k" type="xs:string" inheritable="true"/><attribute name="n" type="xs:string"/></complexType></element>` +
		`<element name="s" type="xs:anyType"/><element name="t" type="xs:anySimpleType"><alternative test="@k = 'int'" type="xs:int"/><alternative test="@n" type="xs:date"/><alternative test="(let $k := @k return function() { $k })() = 'fn'" type="xs:boolean"/></element>`
	runSchemaRules(t, []schemaRule{
		{"of-an-ancestor", ver11, schema, "", []string{
			`+<t:r k="int"><t:t>1</t:t></t:r>`, `-<t:r k="int"><t:t>x</t:t></t:r>`,
			`+<t:r k="int"><t:s><t:t>1</t:t></t:s></t:r>`, `-<t:r k="int"><t:s><t:t>x</t:t></t:s></t:r>`,
			`+<t:r k="int"><z><t:t>1</t:t></z></t:r>`, `-<t:r k="int"><z><t:t>x</t:t></z></t:r>`,
			`+<t:r k="int"><t:r k="x"><t:t>x</t:t></t:r></t:r>`, // the nearest
			`+<t:r n=""><t:t>x</t:t></t:r>`,                     // not inheritable
			`-<t:r k="fn"><t:t>x</t:t><t:t>true</t:t></t:r>`, `+<t:r k="fn"><t:t>true</t:t><t:t>0</t:t></t:r>`}},
		{"own-first", ver11, strings.Replace(schema, `<element name="t" type="xs:anySimpleType">`, `<element name="t"><complexType><simpleContent><extension base="xs:anySimpleType"><attribute name="k"/></extension></simpleContent></complexType>`, 1), "!", nil},
	})
}

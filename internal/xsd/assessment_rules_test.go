package xsd

import (
	"testing"
)

// xsi:type (cvc-elt.4, Structures §3.3.4.3) and what it may name.
func TestInstanceTypeRules(t *testing.T) {
	el := func(typ, attrs string) string { return `<element name="r" type="` + typ + `" ` + attrs + `/>` }
	base := ruleCT("B", ruleSeq(ruleAOpt)) + ruleCT("E", ruleExt("t:B", ruleSeq(ruleB))) + ruleCT("R", ruleRestr("t:B", "")) +
		ruleCT("X", ruleSeq(ruleA)) + ruleCT("XE", ruleExt("t:X", ""))
	simple := ruleST("I", ruleSTRestr("xs:int", "")) + ruleST("J", ruleSTRestr("t:I", ruleFacet("maxInclusive", "9"))) +
		ruleST("U", `<union memberTypes="xs:int t:N"/>`) + ruleST("N", ruleSTRestr("xs:NCName", ruleFacet("maxLength", "3"))) +
		ruleST("UR", ruleSTRestr("t:U", `<pattern value="[0-9a-z]"/>`)) + ruleCT("S", ruleSimpleExt("t:I", `<attribute name="p"/>`))
	runSchemaRules(t, []schemaRule{
		{"builtin", verBoth, el("xs:decimal", ""), "", []string{
			`+<t:r xsi:type="xs:int">1</t:r>`, `-<t:r xsi:type="xs:int">1.5</t:r>`, `+<t:r xsi:type=" xs:decimal ">1.5</t:r>`,
			`-cvc-elt.4 <t:r xsi:type="xs:string">1</t:r>`, `-cvc-elt.4 <t:r xsi:type="xs:nonesuch">1</t:r>`,
			`-cvc-elt.4 <t:r xsi:type="xs:untypedAtomic">1</t:r>`, `-cvc-elt.4 <t:r xsi:type="zz:int">1</t:r>`,
			`-cvc-elt.4 <t:r xsi:type="t:nowhere">1</t:r>`, `-cvc-elt.4 <t:r xsi:type="xs:NMTOKENS">1</t:r>`}},
		{"any-simple", verBoth, el("xs:anySimpleType", ""), "", []string{
			`+<t:r xsi:type="xs:NMTOKENS">a b</t:r>`, `-<t:r xsi:type="xs:NMTOKENS">a &amp;</t:r>`, `-<t:r xsi:type="xs:NMTOKENS"/>`,
			`-<t:r xsi:type="xs:anyType"/>`}},
		{"any", verBoth, base + simple + el("xs:anyType", ""), "", []string{
			`+<t:r><b/><a/></t:r>`, `+<t:r xsi:type="t:E"><b/></t:r>`, `-<t:r xsi:type="t:E"/>`, `+<t:r xsi:type="xs:anyType"><u:x/></t:r>`,
			`+<t:r xsi:type="t:U">abc</t:r>`, `-<t:r xsi:type="t:U">abcd</t:r>`}},
		{"new-in-1.1", ver10, el("xs:anySimpleType", ""), "", []string{
			`-cvc-elt.4 <t:r xsi:type="xs:dayTimeDuration">P1D</t:r>`, `-cvc-elt.4 <t:r xsi:type="xs:error"/>`}},
		{"new-in-1.1", ver11, el("xs:anySimpleType", ""), "", []string{
			`+<t:r xsi:type="xs:dayTimeDuration">P1D</t:r>`, `-<t:r xsi:type="xs:error"/>`,
			`+<t:r xsi:type="xs:dateTimeStamp">2020-01-01T00:00:00Z</t:r>`, `-<t:r xsi:type="xs:dateTimeStamp">2020-01-01T00:00:00</t:r>`}},
		{"simple", verBoth, simple + el("t:I", ""), "", []string{
			`+<t:r xsi:type="t:J">9</t:r>`, `-<t:r xsi:type="t:J">10</t:r>`, `+<t:r xsi:type="t:S" p="1">10</t:r>`,
			`-cvc-elt.4 <t:r xsi:type="xs:int">1</t:r>`, `-cvc-elt.4 <t:r xsi:type="xs:byte">1</t:r>`}},
		{"union-member", verBoth, simple + el("t:U", ""), "", []string{
			`+<t:r xsi:type="xs:int">1</t:r>`, `+<t:r xsi:type="xs:byte">1</t:r>`, `+<t:r xsi:type="t:N">abc</t:r>`, `+<t:r xsi:type="t:UR">1</t:r>`,
			`-cvc-elt.4 <t:r xsi:type="xs:NCName">abc</t:r>`}},
		{"member-of-restricted-union", verBoth, simple + el("t:UR", ""), "", []string{`+<t:r>1</t:r>`, `-cvc-elt.4 <t:r xsi:type="xs:int">1</t:r>`}},
		{"union-member-blocked", verBoth, simple + el("t:U", `block="restriction"`), "", []string{`+<t:r>1</t:r>`, `+<t:r xsi:type="t:U">1</t:r>`, `-cvc-elt.4 <t:r xsi:type="xs:int">1</t:r>`}},
		{"complex-not-derived", verBoth, base + el("t:B", ""), "", []string{`+<t:r xsi:type="t:E"><b/></t:r>`, `-cvc-elt.4 <t:r xsi:type="t:X"><a/></t:r>`, `-cvc-elt.4 <t:r xsi:type="xs:string"/>`}},
		{"extension-blocked", verBoth, base + el("t:B", `block="extension"`), "", []string{`+<t:r xsi:type="t:R"/>`, `-cvc-elt.4 <t:r xsi:type="t:E"><b/></t:r>`}},
		{"restriction-blocked", verBoth, base + simple + el("t:B", `block="restriction"`), "", []string{`+<t:r xsi:type="t:E"><b/></t:r>`, `-cvc-elt.4 <t:r xsi:type="t:R"/>`}},
		// A type without a derivation of its own is a restriction of anyType.
		{"any-restriction-blocked", verBoth, base + simple + el("xs:anyType", `block="restriction"`), "", []string{
			`+<t:r xsi:type="xs:anyType"/>`, `-cvc-elt.4 <t:r xsi:type="t:X"><a/></t:r>`, `-cvc-elt.4 <t:r xsi:type="t:XE"><a/></t:r>`,
			`-cvc-elt.4 <t:r xsi:type="t:I">1</t:r>`, `-cvc-elt.4 <t:r xsi:type="xs:int">1</t:r>`, `-cvc-elt.4 <t:r xsi:type="t:S">1</t:r>`}},
		{"any-extension-blocked", verBoth, base + simple + el("xs:anyType", `block="extension"`), "", []string{
			`+<t:r xsi:type="t:X"><a/></t:r>`, `-cvc-elt.4 <t:r xsi:type="t:XE"><a/></t:r>`, `+<t:r xsi:type="t:I">1</t:r>`, `-cvc-elt.4 <t:r xsi:type="t:S">1</t:r>`}},
		{"builtin-restriction-blocked", verBoth, simple + el("xs:integer", `block="restriction"`), "", []string{
			`+<t:r xsi:type="xs:integer">1</t:r>`, `-cvc-elt.4 <t:r xsi:type="t:J">1</t:r>`, `-cvc-elt.4 <t:r xsi:type="xs:int">1</t:r>`}},
		// An alternative without a type for a test that fails has no say.
		{"alternatives", ver11, base + `<element name="r" type="t:B"><alternative test="@k='x'" type="t:E"/></element>`, "", []string{
			`+<t:r/>`, `-<t:r k="y"/>`}},
	})
}

// xsi:nil (cvc-elt.3).
func TestNilRules(t *testing.T) {
	c := ruleCT("C", ruleSeq(ruleA)+`<attribute name="p" type="xs:int" use="required"/>`)
	runSchemaRules(t, []schemaRule{
		{"complex", verBoth, c + `<element name="r" type="t:C" nillable="true"/>`, "", []string{
			`+<t:r xsi:nil="true" p="1"/>`, `+<t:r xsi:nil=" 1 " p="1"/>`, `+<t:r xsi:nil="false" p="1"><a/></t:r>`,
			`-<t:r xsi:nil="false" p="1"/>`, `-<t:r xsi:nil="true"/>`, `-<t:r xsi:nil="true" p="x"/>`,
			`-cvc-elt.3.2.1 <t:r xsi:nil="true" p="1"><a/></t:r>`, `-cvc-elt.3.2.1 <t:r xsi:nil="true" p="1"> </t:r>`,
			`+<t:r xsi:nil="true" p="1"><!-- c --></t:r>`, `-cvc-datatype-valid <t:r xsi:nil="yes" p="1"><a/></t:r>`}},
		{"simple", verBoth, `<element name="r" type="xs:int" nillable="true"/>`, "", []string{
			`+<t:r xsi:nil="true"/>`, `-cvc-type.3.1.1 <t:r xsi:nil="true" p="1"/>`, `-<t:r/>`}},
		{"not-nillable", verBoth, `<element name="r" type="xs:int"/>`, "", []string{`-cvc-elt.3.1 <t:r xsi:nil="false">1</t:r>`}},
		{"fixed", verBoth, `<element name="r" type="xs:int" nillable="true" fixed="1"/>`, "", []string{`+<t:r/>`, `-cvc-elt.3.2.2 <t:r xsi:nil="true"/>`}},
		{"default", verBoth, `<element name="r" type="xs:int" nillable="true" default="1"/>`, "", []string{`+<t:r/>`, `+<t:r xsi:nil="true"/>`}},
		{"assertion", ver11, `<element name="r" nillable="true">` + `<complexType><attribute name="p"/><assert test="@p = 'x'"/></complexType></element>`, "", []string{
			`+<t:r xsi:nil="true" p="x"/>`, `-<t:r xsi:nil="true" p="y"/>`, `-<t:r xsi:nil="true" q="x"/>`}},
	})
}

// A simple type governs an element without children and attributes (cvc-type.3.1).
func TestSimpleTypedElementRules(t *testing.T) {
	runSchemaRules(t, []schemaRule{
		{"simple", verBoth, `<element name="r" type="xs:string"/>`, "", []string{
			`+<t:r xsi:type="xs:string">x</t:r>`, `-cvc-type.3.1.1 <t:r a="1">x</t:r>`, `-cvc-type.3.1.2 <t:r>x<a/></t:r>`}},
		{"default-of-another-type", ver10, `<element name="r" type="xs:string" default="abc"/>` + ruleST("L", `<list itemType="xs:string"/>`) + ruleST("I", ruleSTRestr("xs:string", ruleFacet("maxLength", "2"))), "", []string{
			`+<t:r/>`, `-<t:r xsi:type="t:I"/>`, `+<t:r xsi:type="t:I">a</t:r>`}},
		{"default-within-list", verBoth, `<element name="r" type="xs:anySimpleType" default="a b"/>` + ruleST("L", ruleSTRestr("xs:NMTOKENS", ruleFacet("length", "2"))), "", []string{
			`+<t:r xsi:type="t:L"/>`, `-<t:r xsi:type="t:L">a</t:r>`}},
	})
}

// cvc-id, and values of type ID, IDREF and ENTITY within lists and unions
// (Structures §3.3.4.5, Datatypes §3.3.8 to §3.3.12).
func TestIDRules(t *testing.T) {
	types := ruleST("Refs", `<list itemType="xs:IDREF"/>`) + ruleST("Num", `<union memberTypes="xs:int xs:IDREF"/>`) +
		ruleST("NumID", `<union memberTypes="xs:int xs:ID"/>`) + ruleST("Mixed", `<list itemType="t:Num"/>`) + ruleST("Ent", `<list itemType="xs:ENTITY"/>`)
	item := func(typ, attrs string) string {
		return types + ruleRoot(ruleSeq(`<element name="i" maxOccurs="9"><complexType><simpleContent><extension base="`+typ+`">`+attrs+`</extension></simpleContent></complexType></element>`))
	}
	id := `<attribute name="id" type="xs:ID"/>`
	dtd := `<!DOCTYPE t:r [<!NOTATION n PUBLIC "p"><!ENTITY pic SYSTEM "p.gif" NDATA n><!ENTITY txt "x">]>`
	runSchemaRules(t, []schemaRule{
		{"idref", verBoth, item("xs:IDREF", id), "", []string{`+<t:r><i id="a">b</i><i id="b">a</i></t:r>`, `-cvc-id.1 <t:r><i id="a">b</i></t:r>`, `-cvc-id.2 <t:r><i id="a">a</i><i id="a">a</i></t:r>`}},
		{"idrefs", verBoth, item("t:Refs", id), "", []string{`+<t:r><i id="a">b a</i><i id="b">a</i></t:r>`, `-cvc-id.1 <t:r><i id="a">a c</i></t:r>`}},
		{"idrefs-builtin", verBoth, item("xs:IDREFS", id), "", []string{`+<t:r><i id="a">a a</i></t:r>`, `-cvc-id.1 <t:r><i id="a">a c</i></t:r>`, `-<t:r><i id="a"/></t:r>`}},
		{"union", verBoth, item("t:Num", id), "", []string{`+<t:r><i id="a">12</i><i>a</i></t:r>`, `-cvc-id.1 <t:r><i id="a">b</i></t:r>`}},
		{"list-of-union", verBoth, item("t:Mixed", id), "", []string{`+<t:r><i id="a">12 a</i></t:r>`, `-cvc-id.1 <t:r><i id="a">12 b</i></t:r>`}},
		// Content of type ID is its parent's ID: one binding in 1.1 (§3.17.5.2).
		{"content-of-one-parent", ver11, item("t:NumID", id), "", []string{`+<t:r><i>x</i><i>x</i></t:r>`}},
		{"union-with-id", verBoth, item("t:NumID", id), "", []string{`+<t:r><i id="a">12</i><i>12</i></t:r>`, `-cvc-id.2 <t:r><i id="x">1</i><i>x</i></t:r>`}},
	})
	for _, tc := range []struct{ typ, val string }{{"xs:ENTITY", "pic"}, {"xs:ENTITIES", "pic pic"}, {"t:Ent", "pic"}} {
		for _, v := range []Version{Version10, Version11} { // String Valid, clause 2 (1.0 §3.14.4, 1.1 §3.16.4)
			s, err := Compile([]string{ruleSchema("t", item(tc.typ, ""))}, "", v)
			if err != nil {
				t.Fatal(err)
			}
			for val, valid := range map[string]bool{tc.val: true, "txt": false, "none": false} {
				res, err := s.Validate(dtd + `<t:r xmlns:t="t"><i>` + val + `</i></t:r>`)
				if err != nil || res.Valid != valid {
					t.Errorf("%s %q: %v %v", tc.typ, val, res, err)
				}
			}
		}
	}
}

// What 1.0 does not have among the values: the year 0000 (Datatypes 1.0
// §3.2.7.1) and +INF (§3.2.4.1, 1.1 §3.3.4.1).
func TestValuesNewIn11Rules(t *testing.T) {
	types := ruleST("Dates", `<list itemType="xs:date"/>`) + ruleST("DateOrToken", `<union memberTypes="xs:gYear xs:token"/>`) +
		ruleST("DateOrFloat", `<union memberTypes="xs:float xs:date"/>`) + ruleST("Many", `<list itemType="t:DateOrFloat"/>`)
	for _, tc := range []struct {
		typ, val string
		in10     bool
	}{
		{"xs:date", "0000-01-01", false}, {"xs:date", "-0000-01-01", false}, {"xs:date", "0001-01-01", true}, {"xs:gYear", "0000", false},
		{"xs:dateTime", "0000-01-01T00:00:00", false}, {"xs:gYearMonth", "0000-01", false},
		{"xs:double", "+INF", false}, {"xs:float", " +INF ", false}, {"xs:float", "INF", true},
		{"t:Dates", "2000-01-01 0000-01-01", false}, {"t:Dates", "2000-01-01 1000-01-01", true},
		{"t:DateOrToken", "0000", true}, {"t:DateOrFloat", "+INF", false}, {"t:DateOrFloat", "0000-01-01", false}, {"t:DateOrFloat", "0000", true},
		{"t:Many", "1 0000-01-01", false}, {"t:Many", "10000 1", true},
	} {
		say := "-"
		if tc.in10 {
			say = "+"
		}
		for _, name := range []string{"element", "content", "attribute"} {
			body, doc := `<element name="r" type="`+tc.typ+`"/>`, `<t:r>`+tc.val+`</t:r>`
			switch name {
			case "content":
				body = `<element name="r"><complexType>` + ruleSimpleExt(tc.typ, "") + `</complexType></element>`
			case "attribute":
				body, doc = ruleRoot(`<attribute name="v" type="`+tc.typ+`"/>`), `<t:r v="`+tc.val+`"/>`
			}
			runSchemaRules(t, []schemaRule{
				{tc.typ + "-" + tc.val + "-" + name, ver10, types + body, "", []string{say + doc}},
				{tc.typ + "-" + tc.val + "-" + name, ver11, types + body, "", []string{"+" + doc}}})
		}
	}
}

// Schema location hints within the instance. In 1.0 a hint may not come after
// something of the namespace it is for (§4.3.2).
func TestLateHintRules(t *testing.T) {
	any := ruleRoot(ruleSeq(`<any namespace="##any" processContents="lax" minOccurs="0" maxOccurs="unbounded"/>`) + `<anyAttribute processContents="lax"/>`)
	first, late := `xsi:schemaLocation="v nowhere.xsd"`, []string{
		`<t:r><v:a xmlns:v="v"/><v:b xmlns:v="v" xsi:schemaLocation="v nowhere.xsd"/></t:r>`,
		`<t:r><x xmlns:v="v" v:p="1"/><y xsi:schemaLocation="w other.xsd v nowhere.xsd"/></t:r>`,
		`<t:r><x/><y xsi:noNamespaceSchemaLocation=" nowhere.xsd "/></t:r>`,
		`<t:r><u:x><z/></u:x><u:y><u:z><z xsi:noNamespaceSchemaLocation="nowhere.xsd"/></u:z></u:y></t:r>`,
	}
	var in10, in11 []string
	for _, d := range late {
		in10, in11 = append(in10, "-"+d), append(in11, "+"+d)
	}
	early := []string{
		`+<t:r ` + first + `><v:a xmlns:v="v" ` + first + `/><v:b xmlns:v="v" ` + first + `/></t:r>`,
		`+<t:r><v:a xmlns:v="v" ` + first + `/></t:r>`,
		`+<t:r><u:x><y xsi:noNamespaceSchemaLocation="nowhere.xsd"/></u:x></t:r>`,
	}
	runSchemaRules(t, []schemaRule{
		{"late", ver10, any, "", append(in10, early...)},
		{"late", ver11, any, "", append(in11, early...)},
	})
}

// Children that a wildcard takes (cvc-assess-elt, Structures §3.10.4.3), and
// in 1.1 the type their parent declares for the name (§3.4.4.4, §3.4.4.5).
func TestWildcardAssessmentRules(t *testing.T) {
	any := func(proc string) string {
		return `<any namespace="##any" processContents="` + proc + `" minOccurs="0" maxOccurs="unbounded"/>`
	}
	global := `<element name="n" type="xs:int"/><element name="abs" type="xs:int" abstract="true"/>` + ruleST("I", ruleSTRestr("xs:int", ""))
	root := func(proc string) string { return global + ruleRoot(ruleSeq(any(proc))) }
	context := func(proc string) string {
		return ruleST("I", ruleSTRestr("xs:int", "")) + `<element name="n" type="xs:anySimpleType"/><element name="m" type="xs:int"/>` +
			ruleCT("B", ruleSeq(`<element name="n" type="xs:int" form="qualified" minOccurs="0"/><element name="m" type="xs:int" form="qualified" minOccurs="0"/>`+any(proc))) + ruleCT("D", ruleRestr("t:B", ruleSeq(any(proc)))) + `<element name="r" type="t:D"/>`
	}
	runSchemaRules(t, []schemaRule{
		{"strict", verBoth, root("strict"), "", []string{
			`+<t:r><t:n>1</t:n></t:r>`, `-<t:r><t:n>x</t:n></t:r>`, `-cvc-assess-elt <t:r><u:x/></t:r>`, `-<t:r><t:abs>1</t:abs></t:r>`,
			`+<t:r><u:x xsi:type="t:I">1</u:x></t:r>`, `-<t:r><u:x xsi:type="t:I">x</u:x></t:r>`, `-<t:r><u:x xsi:type="t:nowhere"/></t:r>`}},
		{"lax", verBoth, root("lax"), "", []string{
			`+<t:r><t:n>1</t:n><u:x><t:n>1</t:n></u:x></t:r>`, `-<t:r><u:x><t:n>x</t:n></u:x></t:r>`, `-<t:r><u:x>text<u:y><t:n>x</t:n></u:y></u:x></t:r>`,
			`-<t:r><u:x><t:abs>1</t:abs></u:x></t:r>`, `-<t:r><u:x><u:y xsi:type="t:I">x</u:y></u:x></t:r>`, `+<t:r><u:x xsi:type="t:nowhere">x</u:x></t:r>`,
			`-<t:r><u:x xsi:type="t:nowhere"><t:n>x</t:n></u:x></t:r>`}},
		{"skip", verBoth, root("skip"), "", []string{`+<t:r><t:n>x</t:n><t:abs/><u:x xsi:type="t:I">x</u:x></t:r>`}},
	})
	docs := func(good string) []string {
		return []string{`+<t:r><t:m>1</t:m></t:r>`, `-<t:r><t:m>x</t:m></t:r>`, `-cvc-assess-elt <t:r><t:n>2020-01-01</t:n></t:r>`,
			`-cvc-assess-elt <t:r><t:n xsi:type="xs:date">2020-01-01</t:n></t:r>`, `-cvc-elt.4 <t:r><t:n xsi:type="t:nowhere">1</t:n></t:r>`,
			`+<t:r><t:n xsi:type="t:I">1</t:n></t:r>`, good}
	}
	runSchemaRules(t, []schemaRule{
		{"context-type-strict", ver11, context("strict"), "", docs(`-<t:r><u:n/></t:r>`)},
		{"context-type-lax", ver11, context("lax"), "", docs(`+<t:r><u:n/></t:r>`)},
	})
}

func TestAssertedValueRules(t *testing.T) {
	types := ruleST("Tok", `<union memberTypes="xs:NCName t:Def"/>`) + ruleST("Def", ruleSTRestr("xs:token", `<enumeration value="#default"/>`)) +
		ruleST("Toks", `<list itemType="t:Tok"/>`) + ruleST("All", ruleSTRestr("xs:token", `<enumeration value="#all"/>`)) + ruleST("ToksOrAll", `<union memberTypes="t:All t:Toks"/>`) +
		ruleST("Ints", `<list itemType="xs:int"/>`) + ruleST("IntOrDate", `<union memberTypes="xs:int xs:date"/>`) + ruleST("Some", `<list itemType="t:IntOrDate"/>`) +
		ruleST("Bytes", `<union memberTypes="xs:byte xs:byte"/>`) + ruleST("BytesL", `<list itemType="t:Narrow"/>`) + ruleST("Narrow", ruleSTRestr("t:Bytes", `<pattern value="\d+"/>`)) +
		ruleST("Nested", `<list itemType="t:Outer"/>`) + ruleST("Outer", `<union memberTypes="t:Bytes xs:byte"/>`)
	asserted := func(typ, test string) string {
		return types + `<element name="r"><complexType><sequence><element name="v" type="` + typ + `"/></sequence><attribute name="a" type="` + typ + `"/><assert test="` + test + `"/></complexType></element>`
	}
	both := func(val string) string { return `<t:r a="` + val + `"><v>` + val + `</v></t:r>` }
	runSchemaRules(t, []schemaRule{
		{"list", ver11, asserted("t:Ints", "sum(data(@a)) = 6 and count(data(v)) = 3 and data(v)[2] + 1 = 3"), "", []string{"+" + both("1 2 3"), "-" + both("1 2 2 1"), "-" + both("2 1 3")}},
		{"list-of-strings", ver11, asserted("t:Toks", "data(@a) = 'b' and count(data(v)) = 2 and data(v)[1] = 'a'"), "", []string{"+" + both("a b"), "+" + both("a  b "), "-" + both("b a"), "-" + both("a #default")}},
		{"union-with-list", ver11, asserted("t:ToksOrAll", "count(data(@a)) = 2 or data(v) = '#all'"), "", []string{"+" + both("a b"), "+" + both("#all"), "-" + both("a"), "-" + both("a b c")}},
		{"list-of-equal-members", ver11, asserted("t:BytesL", "sum(data(@a)) = 3 and sum(data(v)) = 3"), "", []string{"+" + both("1 2"), "-" + both("1 1")}},
		{"list-of-nested-unions", ver11, asserted("t:Nested", "sum(data(@a)) = 3"), "", []string{"+" + both("1 2"), "-" + both("1 1")}},
		{"list-of-different-members", ver11, asserted("t:Some", "exists(@a)"), "", []string{"+" + both("1 2020-01-01")}},
		{"union-atomic", ver11, asserted("t:IntOrDate", "data(@a) instance of xs:int and data(v) instance of xs:int"), "", []string{"+" + both("1"), "-" + both("2020-01-01")}},
	})
}

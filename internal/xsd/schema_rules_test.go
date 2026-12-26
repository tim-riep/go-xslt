package xsd

import (
	"errors"
	"testing"
)

const rulesHead = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns="t" targetNamespace="t" xmlns:u="u">`

// TestSchemaRules has rules for schemas that no case of the W3C suite covers,
// each next to a schema that keeps it.
func TestSchemaRules(t *testing.T) {
	st := func(name, body string) string {
		return `<xs:simpleType name="` + name + `">` + body + `</xs:simpleType>`
	}
	rs := func(base, facets string) string {
		return `<xs:restriction base="` + base + `">` + facets + `</xs:restriction>`
	}
	el := func(name, typ, more string) string {
		return `<xs:element name="` + name + `" type="` + typ + `" ` + more + `/>`
	}
	ct := func(name, body string) string {
		return `<xs:complexType name="` + name + `">` + body + `</xs:complexType>`
	}
	cc := func(how, base, body string) string {
		return `<xs:complexContent><xs:` + how + ` base="` + base + `">` + body + `</xs:` + how + `></xs:complexContent>`
	}
	sc := func(how, base, body string) string {
		return `<xs:simpleContent><xs:` + how + ` base="` + base + `">` + body + `</xs:` + how + `></xs:simpleContent>`
	}
	seq := func(body string) string { return `<xs:sequence>` + body + `</xs:sequence>` }
	a, b := `<xs:element name="a" type="xs:string"/>`, `<xs:element name="b" type="xs:string"/>`
	aOpt := `<xs:element name="a" type="xs:string" minOccurs="0"/>`
	lang := ct("L", sc("extension", "xs:language", ""))
	inline := func(body string) string { return `<xs:simpleType>` + body + `</xs:simpleType>` }
	alt := func(name, typ, alternative, more string) string {
		return `<xs:element name="` + name + `" type="` + typ + `" ` + more + `><xs:alternative test="@x" type="` + alternative + `"/></xs:element>`
	}
	ag := func(name, body string) string {
		return `<xs:attributeGroup name="` + name + `">` + body + `</xs:attributeGroup>`
	}
	ref := func(name string) string { return `<xs:attributeGroup ref="` + name + `"/>` }
	at := func(name string) string { return `<xs:attribute name="` + name + `"/>` }
	cases := []struct {
		name  string
		ver   int
		body  string
		valid bool
	}{
		// Unique Particle Attribution where a group is repeated: what may follow
		// one round is also what begins the next.
		{"upa-twice", verBoth, ct("T", `<xs:sequence minOccurs="2" maxOccurs="2">`+a+aOpt+`</xs:sequence>`), false},
		{"upa-twice-control", verBoth, ct("T", `<xs:sequence minOccurs="2" maxOccurs="2">`+a+b+`</xs:sequence>`), true},

		// The values of facets are values of the base type, with its facets
		// (Datatypes §4.3.5 and §4.3.7 to §4.3.10).
		{"enumeration-outside-bounds", verBoth, st("A", rs("xs:int", `<xs:maxInclusive value="5"/>`)) + st("B", rs("A", `<xs:enumeration value="6"/>`)), false},
		{"enumeration-inside-bounds", verBoth, st("A", rs("xs:int", `<xs:maxInclusive value="5"/>`)) + st("B", rs("A", `<xs:enumeration value="5"/>`)), true},
		{"bound-against-pattern", verBoth, st("A", rs("xs:int", `<xs:pattern value="\d"/>`)) + st("B", rs("A", `<xs:maxInclusive value="10"/>`)), false},
		{"bound-against-digits", verBoth, st("A", rs("xs:decimal", `<xs:totalDigits value="2"/>`)) + st("B", rs("A", `<xs:maxInclusive value="100"/>`)), false},
		{"bound-within-digits", verBoth, st("A", rs("xs:decimal", `<xs:totalDigits value="2"/>`)) + st("B", rs("A", `<xs:maxInclusive value="99"/>`)), true},
		{"bound-without-timezone", ver11, st("A", rs("xs:date", `<xs:explicitTimezone value="required"/>`)) + st("B", rs("A", `<xs:maxInclusive value="2024-02-29"/>`)), false},
		{"bound-with-timezone", ver11, st("A", rs("xs:date", `<xs:explicitTimezone value="required"/>`)) + st("B", rs("A", `<xs:maxInclusive value="2024-02-29Z"/>`)), true},
		{"whiteSpace-on-union", verBoth, st("A", `<xs:union memberTypes="xs:int xs:string"/>`) + st("B", rs("A", `<xs:whiteSpace value="collapse"/>`)), false},
		{"minLength-below-builtin", verBoth, st("A", rs("xs:NMTOKENS", `<xs:minLength value="0"/>`)), false},
		{"minLength-as-builtin", verBoth, st("A", rs("xs:NMTOKENS", `<xs:minLength value="1"/>`)), true},

		// A list of lists, reached through a union.
		{"list-of-union-with-list", verBoth, st("L", `<xs:list itemType="xs:int"/>`) + st("U", `<xs:union memberTypes="L xs:date"/>`) + st("X", `<xs:list itemType="U"/>`), false},
		{"list-of-union", verBoth, st("U", `<xs:union memberTypes="xs:int xs:date"/>`) + st("X", `<xs:list itemType="U"/>`), true},

		// cos-valid-default.
		{"default-needs-children", verBoth, `<xs:element name="e" default="x"><xs:complexType mixed="true">` + seq(a) + `</xs:complexType></xs:element>`, false},
		{"default-children-optional", verBoth, `<xs:element name="e" default="x"><xs:complexType mixed="true">` + seq(aOpt) + `</xs:complexType></xs:element>`, true},

		// The restriction of simple content by a type of its own, which is
		// derived from the content type of the base (derivation-ok-restriction
		// 5.1.1; 1.1: 5.2.2.1).
		{"simple-content-other-type", verBoth, lang + ct("T", sc("restriction", "L", inline(rs("xs:time", "")))), false},
		{"simple-content-list", verBoth, lang + ct("T", sc("restriction", "L", inline(`<xs:list itemType="xs:language"/>`))), false},
		{"simple-content-same-type", verBoth, lang + ct("T", sc("restriction", "L", inline(rs("xs:language", `<xs:maxLength value="2"/>`)))), true},
		{"simple-content-declared-later", verBoth, ct("T", sc("restriction", "L", inline(rs("xs:time", "")))) + lang, false},

		// An empty content type restricts one that can be empty, however the
		// emptiness is written, and no component comes of maxOccurs="0".
		{"empty-sequence-restricts-optional", verBoth, ct("A", `<xs:choice maxOccurs="3">`+aOpt+`</xs:choice>`) + ct("B", cc("restriction", "A", `<xs:sequence maxOccurs="3"/>`)), true},
		{"empty-sequence-restricts-required", verBoth, ct("A", seq(a)) + ct("B", cc("restriction", "A", `<xs:sequence/>`)), false},
		{"choice-without-its-branch", verBoth, ct("A", `<xs:choice>`+a+b+`</xs:choice>`) + ct("B", cc("restriction", "A", `<xs:choice>`+a+`<xs:element name="b" minOccurs="0" maxOccurs="0"/></xs:choice>`)), true},

		// cos-ct-extends.
		{"extend-simple-by-choice", verBoth, lang + ct("T", cc("extension", "L", `<xs:choice/>`)), false},
		{"extend-mixed-unmixed", verBoth, `<xs:complexType name="A" mixed="true"/>` + ct("B", cc("extension", "A", seq(a))), false},
		{"extend-empty", verBoth, ct("A", "") + ct("B", cc("extension", "A", seq(a))), true},

		// 1.0 compares the particles, 1.1 what the models match (§3.4.6.4).
		{"choice-restricts-extension-1.0", ver10, ct("A", seq(aOpt)) + ct("B", cc("extension", "A", `<xs:choice maxOccurs="unbounded">`+b+`</xs:choice>`)) + ct("C", cc("restriction", "B", `<xs:choice maxOccurs="unbounded">`+b+`</xs:choice>`)), false},
		{"choice-restricts-extension-1.1", ver11, ct("A", seq(aOpt)) + ct("B", cc("extension", "A", `<xs:choice maxOccurs="unbounded">`+b+`</xs:choice>`)) + ct("C", cc("restriction", "B", `<xs:choice maxOccurs="unbounded">`+b+`</xs:choice>`)), true},
		{"choice-restricts-sequence-1.1", ver11, ct("A", `<xs:sequence minOccurs="0" maxOccurs="unbounded">`+aOpt+`</xs:sequence>`) + ct("B", cc("restriction", "A", `<xs:choice minOccurs="0" maxOccurs="unbounded">`+aOpt+`</xs:choice>`)), true},
		{"order-not-in-base-1.1", ver11, ct("A", seq(a+b)) + ct("B", cc("restriction", "A", seq(b+a))), false},
		{"element-without-type", verBoth, ct("A", seq(a)) + ct("B", cc("restriction", "A", seq(`<xs:element name="a"/>`))), false},

		// {final} and the substitution group: the same type is no derivation.
		{"final-same-type", ver11, el("h", "xs:dateTimeStamp", `final="#all"`) + el("m", "xs:dateTimeStamp", `substitutionGroup="h"`), true},
		{"final-restriction", verBoth, el("h", "xs:string", `final="#all"`) + el("m", "xs:token", `substitutionGroup="h"`), false},
		{"timestamp-restricts-itself", ver11, ct("A", seq(el("a", "xs:dateTimeStamp", ""))) + ct("B", cc("restriction", "A", seq(el("a", "xs:dateTimeStamp", "")))), true},

		// A member of a substitution group has a type derived from the head's
		// (e-props-correct.4).
		{"substitution-type", verBoth, el("h", "xs:int", "") + el("m", "xs:short", `substitutionGroup="h"`), true},
		{"substitution-type-other", verBoth, el("h", "xs:int", "") + el("m", "xs:long", `substitutionGroup="h"`), false},
		{"substitution-list-1.0", ver10, el("h", "xs:int", "") + el("g", "xs:int", "") + el("m", "xs:int", `substitutionGroup="h g"`), false},
		{"substitution-list-1.1", ver11, el("h", "xs:int", "") + el("g", "xs:int", "") + el("m", "xs:int", `substitutionGroup="h g"`), true},

		// So have the type alternatives, of a local element too, and not by a
		// method that the element blocks (e-props-correct.7).
		{"alternative-global", ver11, alt("r", "xs:int", "xs:date", ""), false},
		{"alternative-local", ver11, ct("A", seq(alt("r", "xs:int", "xs:date", ""))), false},
		{"alternative-derived", ver11, ct("A", seq(alt("r", "xs:int", "xs:short", ""))), true},
		{"alternative-error", ver11, ct("A", seq(alt("r", "xs:int", "xs:error", `block="#all"`))), true},
		{"alternative-blocked", ver11, ct("A", seq(alt("r", "xs:int", "xs:short", `block="restriction"`))), false},

		// {attribute uses} is a set: a group reached twice is no collision.
		{"group-twice", verBoth, ag("g", at("p")) + ct("A", ref("g")+ref("g")), true},
		{"group-by-two-ways", verBoth, ag("g", at("p")) + ag("h", ref("g")) + ct("A", ref("g")+ref("h")), true},
		{"groups-same-name", verBoth, ag("g", at("p")) + ag("h", at("p")) + ct("A", ref("g")+ref("h")), false},
		{"group-circle", ver10, ag("g", at("p")+ref("h")) + ag("h", at("q")+ref("g")), false},

		// The values of a NOTATION enumeration are expanded names.
		{"notation", verBoth, `<xs:notation name="n" public="n"/>` + st("N", rs("xs:NOTATION", `<xs:enumeration value="n"/>`)), true},
		{"notation-other-namespace", verBoth, `<xs:notation name="n" public="n"/>` + st("N", rs("xs:NOTATION", `<xs:enumeration value="u:n"/>`)), false},
	}
	for _, tc := range cases {
		for _, v := range versionsOf(tc.ver) {
			t.Run(tc.name+"/"+v.String(), func(t *testing.T) {
				_, err := Compile([]string{rulesHead + tc.body + `</xs:schema>`}, "", v)
				if errors.Is(err, ErrUnsupported) || (err == nil) != tc.valid {
					t.Errorf("want valid=%v, got %v", tc.valid, err)
				}
			})
		}
	}
}

// TestInstanceRules is the same for instances. The root element is r, its type
// or its content model is the body.
func TestInstanceRules(t *testing.T) {
	const xsi = `xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xs="http://www.w3.org/2001/XMLSchema"`
	model := func(m string) string {
		return `<xs:element name="r"><xs:complexType>` + m + `</xs:complexType></xs:element>`
	}
	el := func(name string) string { return `<xs:element name="` + name + `" type="xs:string"/>` }
	anyOpt := `<xs:any processContents="skip" minOccurs="0"/>`
	union := `<xs:element name="r" type="U"/><xs:simpleType name="U"><xs:union memberTypes="xs:negativeInteger"><xs:simpleType><xs:restriction base="xs:decimal"><xs:minExclusive value="3"/></xs:restriction></xs:simpleType></xs:union></xs:simpleType>`
	bounded := `<xs:element name="r"><xs:simpleType><xs:restriction base="xs:decimal"><xs:minExclusive value="3"/></xs:restriction></xs:simpleType></xs:element>`
	enum := func(base, values string) string {
		return `<xs:element name="r" type="E"/><xs:simpleType name="U"><xs:union memberTypes="xs:int xs:hexBinary xs:string"/></xs:simpleType><xs:simpleType name="E"><xs:restriction base="` + base + `">` + values + `</xs:restriction></xs:simpleType>`
	}
	qnames := `<xs:element name="r" type="E"/><xs:simpleType name="Q"><xs:union><xs:simpleType><xs:union memberTypes="xs:QName xs:gYear"/></xs:simpleType></xs:union></xs:simpleType><xs:simpleType name="E"><xs:restriction base="Q"><xs:enumeration value="u:a"/></xs:restriction></xs:simpleType>`
	qnameList := `<xs:element name="r" type="E"/><xs:simpleType name="Q"><xs:list itemType="xs:QName"/></xs:simpleType><xs:simpleType name="E"><xs:restriction base="Q"><xs:enumeration value="u:a u:b"/></xs:restriction></xs:simpleType>`
	lax := model(`<xs:sequence><xs:any processContents="lax"/></xs:sequence>`)
	strict := model(`<xs:sequence><xs:any processContents="strict"/></xs:sequence>`)
	nillable := `<xs:element name="r" type="xs:int" nillable="true"/>`
	group := func(name, attr, ref string) string {
		return `<xs:attributeGroup name="` + name + `"><xs:attribute name="` + attr + `"/><xs:attributeGroup ref="` + ref + `"/></xs:attributeGroup>`
	}
	circle := group("ga", "p", "gb") + group("gb", "q", "gc") + group("gc", "w", "ga") + model(`<xs:attributeGroup ref="gc"/>`)
	extends := func(name, base string) string {
		return `<xs:complexType name="` + name + `"><xs:complexContent><xs:extension base="` + base + `"/></xs:complexContent></xs:complexType>`
	}
	selected := `<xs:complexType name="A"><xs:attribute name="k"/></xs:complexType>` + extends("B", "A") + extends("B2", "B") + extends("C", "A") +
		`<xs:element name="r" type="A"><xs:alternative test="@k" type="B"/></xs:element>`
	cases := []struct {
		name, body, xml string
		ver             int
		valid           bool
	}{
		// The element particle takes a child that a wildcard could take too
		// (validation-path, Structures 1.1 §3.8.4.1).
		{"any-then-element", model(`<xs:sequence>` + anyOpt + el("a") + `</xs:sequence>`), `<t:r xmlns:t="t"><b/><a/></t:r>`, ver11, true},
		{"any-then-element-twice", model(`<xs:sequence>` + anyOpt + el("a") + `</xs:sequence>`), `<t:r xmlns:t="t"><a/><a/></t:r>`, ver11, false},
		{"all-any-element", model(`<xs:all>` + anyOpt + el("a") + `</xs:all>`), `<t:r xmlns:t="t"><a/><a/></t:r>`, ver11, true},
		{"open-interleave", model(`<xs:openContent><xs:any namespace="##local" processContents="skip"/></xs:openContent><xs:sequence>` + el("a") + el("b") + `</xs:sequence>`), `<t:r xmlns:t="t"><x/><a/><a/><b/></t:r>`, ver11, true},
		{"open-suffix-early", model(`<xs:openContent mode="suffix"><xs:any namespace="##local" processContents="skip"/></xs:openContent><xs:sequence>` + el("a") + el("b") + `</xs:sequence>`), `<t:r xmlns:t="t"><a/><x/><b/></t:r>`, ver11, false},
		{"open-suffix", model(`<xs:openContent mode="suffix"><xs:any namespace="##local" processContents="skip"/></xs:openContent><xs:sequence>` + el("a") + el("b") + `</xs:sequence>`), `<t:r xmlns:t="t"><a/><b/><a/></t:r>`, ver11, true},

		// xsi:type governs an element that no declaration governs.
		{"lax-xsi-type", lax, `<t:r xmlns:t="t" ` + xsi + `><x xsi:type="xs:int">1</x></t:r>`, verBoth, true},
		{"lax-xsi-type-bad", lax, `<t:r xmlns:t="t" ` + xsi + `><x xsi:type="xs:int">a</x></t:r>`, verBoth, false},
		{"strict-xsi-type", strict, `<t:r xmlns:t="t" ` + xsi + `><x xsi:type="xs:int">1</x></t:r>`, verBoth, true},
		{"strict-nothing", strict, `<t:r xmlns:t="t" ` + xsi + `><x>1</x></t:r>`, verBoth, false},

		// xsi:type against a union: derived from a member, with its facets.
		{"union-member", union, `<t:r xmlns:t="t" ` + xsi + ` xsi:type="xs:negativeInteger">-5</t:r>`, verBoth, true},
		{"union-not-member", union, `<t:r xmlns:t="t" ` + xsi + ` xsi:type="xs:int">-5</t:r>`, verBoth, false},
		{"anonymous-base", bounded, `<t:r xmlns:t="t" ` + xsi + ` xsi:type="xs:decimal">4</t:r>`, verBoth, false},

		// An enumeration compares values, those of a union too.
		{"enum-union-integer", enum("U", `<xs:enumeration value="1"/>`), `<t:r xmlns:t="t">01</t:r>`, verBoth, true},
		{"enum-union-string", enum("U", `<xs:enumeration value="x1"/>`), `<t:r xmlns:t="t">x01</t:r>`, verBoth, false},
		{"enum-hexBinary", enum("xs:hexBinary", `<xs:enumeration value="0a"/>`), `<t:r xmlns:t="t">0A</t:r>`, verBoth, true},
		{"enum-no-timezone", enum("xs:date", `<xs:enumeration value="2024-01-01"/>`), `<t:r xmlns:t="t">2024-01-01Z</t:r>`, verBoth, false},

		{"enum-union-qname", qnames, `<t:r xmlns:t="t" xmlns:p="u">p:a</t:r>`, verBoth, true},
		{"enum-union-qname-other", qnames, `<t:r xmlns:t="t" xmlns:u="v">u:a</t:r>`, verBoth, false},
		{"enum-list-qname", qnameList, `<t:r xmlns:t="t" xmlns:p="u">p:a p:b</t:r>`, verBoth, true},
		{"enum-list-qname-other", qnameList, `<t:r xmlns:t="t" xmlns:u="v">u:a u:b</t:r>`, verBoth, false},

		// xsi:nil has a boolean value, white space around it aside, and on an
		// element that is not nillable no place at all (cvc-elt.3).
		{"nil-space", nillable, `<t:r xmlns:t="t" ` + xsi + ` xsi:nil=" true "/>`, verBoth, true},
		{"nil-content", nillable, `<t:r xmlns:t="t" ` + xsi + ` xsi:nil=" 1 ">1</t:r>`, verBoth, false},
		{"nil-no-boolean", nillable, `<t:r xmlns:t="t" ` + xsi + ` xsi:nil="yes">1</t:r>`, verBoth, false},

		// Attribute groups in a circle have the attributes of all (1.1 §3.6.2.1).
		{"group-circle", circle, `<t:r xmlns:t="t" p="1" q="1" w="1"/>`, ver11, true},
		{"group-circle-other", circle, `<t:r xmlns:t="t" p="1" x="1"/>`, ver11, false},

		// An xsi:type is derived from the type that the alternatives select.
		{"alternative-xsi-type", selected, `<t:r xmlns:t="t" ` + xsi + ` k="1" xsi:type="t:B2"/>`, ver11, true},
		{"alternative-xsi-type-declared", selected, `<t:r xmlns:t="t" ` + xsi + ` xsi:type="t:C"/>`, ver11, true},
		{"alternative-xsi-type-other", selected, `<t:r xmlns:t="t" ` + xsi + ` k="1" xsi:type="t:C"/>`, ver11, false},

		// A choice whose only optional member has maxOccurs="0" is not optional.
		{"choice-branch-gone", model(`<xs:choice><xs:element name="b" minOccurs="0" maxOccurs="0"/>` + el("a") + `</xs:choice>`), `<t:r xmlns:t="t"/>`, verBoth, false},
		{"choice-branch-left", model(`<xs:choice><xs:element name="b" minOccurs="0" maxOccurs="0"/>` + el("a") + `</xs:choice>`), `<t:r xmlns:t="t"><a/></t:r>`, verBoth, true},
	}
	for _, tc := range cases {
		for _, v := range versionsOf(tc.ver) {
			t.Run(tc.name+"/"+v.String(), func(t *testing.T) {
				s, err := Compile([]string{rulesHead + tc.body + `</xs:schema>`}, "", v)
				if err != nil {
					t.Fatal(err)
				}
				if res, err := s.Validate(tc.xml); err != nil || res.Valid != tc.valid {
					t.Errorf("want valid=%v, got %v", tc.valid, err)
				}
			})
		}
	}
}

package xsd

import "testing"

// Identity constraints (Structures §3.11): the restricted XPath subset of
// selectors and fields (§3.11.6 c-selector-xpath / c-fields-xpaths), and
// cvc-identity-constraint (field tuples, value equality, key presence,
// keyref resolution).
func TestIdentityConstraintSemantics(t *testing.T) {
	// lib holds book children; ic is inserted into lib's declaration.
	lib := func(ic string) string {
		return `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">
		  <xs:element name="lib"><xs:complexType><xs:sequence>
		    <xs:element name="book" minOccurs="0" maxOccurs="unbounded"><xs:complexType><xs:sequence>
		      <xs:element name="title" type="xs:string" minOccurs="0"/>
		      <xs:element name="author" type="xs:string" minOccurs="0" maxOccurs="unbounded"/>
		      <xs:element name="meta" minOccurs="0"><xs:complexType><xs:sequence><xs:element name="m" minOccurs="0"/></xs:sequence></xs:complexType></xs:element>
		    </xs:sequence>
		    <xs:attribute name="isbn" type="xs:string"/><xs:attribute name="n" type="xs:decimal"/>
		    <xs:attribute name="s" type="xs:string"/><xs:attribute name="a" type="xs:string"/><xs:attribute name="b" type="xs:string"/>
		    </xs:complexType></xs:element>
		    <xs:element name="ref" minOccurs="0" maxOccurs="unbounded"><xs:complexType>
		      <xs:attribute name="to" type="xs:string"/><xs:attribute name="num" type="xs:decimal"/><xs:attribute name="int" type="xs:integer"/>
		    </xs:complexType></xs:element>
		  </xs:sequence></xs:complexType>` + ic + `</xs:element>
		</xs:schema>`
	}
	const keyISBN = `<xs:key name="k"><xs:selector xpath="book"/><xs:field xpath="@isbn"/></xs:key>`
	cases := []struct {
		name  string
		ic    string
		inst  string
		valid bool
	}{
		{"key-ok", keyISBN, `<lib><book isbn="1"/><book isbn="2"/></lib>`, true},
		{"key-duplicate", keyISBN, `<lib><book isbn="1"/><book isbn="1"/></lib>`, false},
		{"key-missing-field", keyISBN, `<lib><book isbn="1"/><book/></lib>`, false},
		{"unique-missing-field", `<xs:unique name="u"><xs:selector xpath="book"/><xs:field xpath="@isbn"/></xs:unique>`, `<lib><book isbn="1"/><book/><book/></lib>`, true},
		{"unique-duplicate", `<xs:unique name="u"><xs:selector xpath="book"/><xs:field xpath="@isbn"/></xs:unique>`, `<lib><book isbn="1"/><book isbn="1"/></lib>`, false},
		{"key-element-field", `<xs:key name="k"><xs:selector xpath="book"/><xs:field xpath="title"/></xs:key>`, `<lib><book><title>A</title></book><book><title>B</title></book></lib>`, true},
		{"key-element-field-dup", `<xs:key name="k"><xs:selector xpath="book"/><xs:field xpath="title"/></xs:key>`, `<lib><book><title>A</title></book><book><title>A</title></book></lib>`, false},
		// cvc-identity-constraint.3: a field selecting more than one node.
		{"field-multiple-nodes", `<xs:unique name="u"><xs:selector xpath="book"/><xs:field xpath="author"/></xs:unique>`, `<lib><book><author>x</author><author>y</author></book></lib>`, false},
		// A field must select an element of simple type / simple content.
		{"field-complex-element", `<xs:unique name="u"><xs:selector xpath="book"/><xs:field xpath="meta"/></xs:unique>`, `<lib><book><meta><m/></meta></book></lib>`, false},
		// Tuples: duplicates only when every field is equal.
		{"multi-field-distinct", `<xs:key name="k"><xs:selector xpath="book"/><xs:field xpath="@a"/><xs:field xpath="@b"/></xs:key>`, `<lib><book a="1" b="1"/><book a="1" b="2"/></lib>`, true},
		{"multi-field-dup", `<xs:key name="k"><xs:selector xpath="book"/><xs:field xpath="@a"/><xs:field xpath="@b"/></xs:key>`, `<lib><book a="1" b="2"/><book a="1" b="2"/></lib>`, false},
		// Value equality is in the value space of the field's type.
		{"decimal-value-equal", `<xs:unique name="u"><xs:selector xpath="book"/><xs:field xpath="@n"/></xs:unique>`, `<lib><book n="1.0"/><book n="01"/></lib>`, false},
		{"decimal-value-distinct", `<xs:unique name="u"><xs:selector xpath="book"/><xs:field xpath="@n"/></xs:unique>`, `<lib><book n="1.0"/><book n="1.5"/></lib>`, true},
		{"string-lexical-distinct", `<xs:unique name="u"><xs:selector xpath="book"/><xs:field xpath="@s"/></xs:unique>`, `<lib><book s="1.0"/><book s="1"/></lib>`, true},
		// Selector forms of the subset.
		{"selector-union", `<xs:unique name="u"><xs:selector xpath="book | ref"/><xs:field xpath="@isbn"/></xs:unique>`, `<lib><book isbn="1"/><book isbn="2"/></lib>`, true},
		{"selector-descendant", `<xs:unique name="u"><xs:selector xpath=".//author"/><xs:field xpath="."/></xs:unique>`, `<lib><book><author>x</author></book><book><author>x</author></book></lib>`, false},
		{"selector-child-axis", `<xs:unique name="u"><xs:selector xpath="child::book/child::title"/><xs:field xpath="."/></xs:unique>`, `<lib><book><title>x</title></book><book><title>x</title></book></lib>`, false},
		{"selector-wildcard", `<xs:unique name="u"><xs:selector xpath="*"/><xs:field xpath="@isbn"/></xs:unique>`, `<lib><book isbn="1"/><book isbn="1"/></lib>`, false},
		{"field-attribute-axis", `<xs:unique name="u"><xs:selector xpath="book"/><xs:field xpath="attribute::isbn"/></xs:unique>`, `<lib><book isbn="1"/><book isbn="1"/></lib>`, false},
		{"field-descendant", `<xs:unique name="u"><xs:selector xpath="book"/><xs:field xpath=".//m"/></xs:unique>`, `<lib><book><meta><m>1</m></meta></book><book><meta><m>1</m></meta></book></lib>`, false},
		// keyref (cvc-identity-constraint.4.3).
		{"keyref-ok", keyISBN + `<xs:keyref name="r" refer="k"><xs:selector xpath="ref"/><xs:field xpath="@to"/></xs:keyref>`, `<lib><book isbn="1"/><ref to="1"/><ref/></lib>`, true},
		{"keyref-dangling", keyISBN + `<xs:keyref name="r" refer="k"><xs:selector xpath="ref"/><xs:field xpath="@to"/></xs:keyref>`, `<lib><book isbn="1"/><ref to="2"/></lib>`, false},
		{"keyref-to-unique", `<xs:unique name="u"><xs:selector xpath="book"/><xs:field xpath="@isbn"/></xs:unique><xs:keyref name="r" refer="u"><xs:selector xpath="ref"/><xs:field xpath="@to"/></xs:keyref>`, `<lib><book isbn="1"/><ref to="1"/></lib>`, true},
		{"keyref-value-space", `<xs:key name="k"><xs:selector xpath="book"/><xs:field xpath="@n"/></xs:key><xs:keyref name="r" refer="k"><xs:selector xpath="ref"/><xs:field xpath="@num"/></xs:keyref>`, `<lib><book n="2"/><ref num="2.00"/></lib>`, true},
		// decimal and integer share the decimal value space.
		{"keyref-integer-vs-decimal", `<xs:key name="k"><xs:selector xpath="book"/><xs:field xpath="@n"/></xs:key><xs:keyref name="r" refer="k"><xs:selector xpath="ref"/><xs:field xpath="@int"/></xs:keyref>`, `<lib><book n="3.0"/><ref int="3"/></lib>`, true},
		// Values of unrelated primitive types are never equal.
		{"keyref-string-vs-decimal", `<xs:key name="k"><xs:selector xpath="book"/><xs:field xpath="@n"/></xs:key><xs:keyref name="r" refer="k"><xs:selector xpath="ref"/><xs:field xpath="@to"/></xs:keyref>`, `<lib><book n="3"/><ref to="3"/></lib>`, false},
	}
	for _, tc := range cases {
		for _, v := range []Version{Version10, Version11} {
			t.Run(tc.name+"/"+v.String(), func(t *testing.T) {
				if got := instanceVerdict(t, lib(tc.ic), tc.inst, v); got != tc.valid {
					t.Fatalf("valid=%v, want %v", got, tc.valid)
				}
			})
		}
	}
}

// cvc-identity-constraint.4.2.3: "No element member of the key-sequence of any
// member of the qualified node set was assessed as valid by reference to an
// element declaration whose {nillable} is true" — a key only, and whether or
// not the element is nilled.
func TestKeyFieldOnNillableElement(t *testing.T) {
	const nilRule = "cvc-identity-constraint.4.2.3"
	// ic returns a constraint of the given kind on element r.
	ic := func(kind, selector string, fields ...string) string {
		out := `<xs:` + kind + ` name="k"><xs:selector xpath="` + selector + `"/>`
		for _, f := range fields {
			out += `<xs:field xpath="` + f + `"/>`
		}
		return out + `</xs:` + kind + `>`
	}
	const (
		nillableI = `<xs:element name="i" type="xs:string" nillable="true" maxOccurs="9"/>`
		plainI    = `<xs:element name="i" type="xs:string" maxOccurs="9"/>`
		attrI     = `<xs:element name="i" nillable="true" maxOccurs="9"><xs:complexType><xs:simpleContent><xs:extension base="xs:string"><xs:attribute name="a" type="xs:string"/></xs:extension></xs:simpleContent></xs:complexType></xs:element>`
		globalI   = `<xs:element name="i" type="xs:string" nillable="true"/>`
		plainG    = `<xs:element name="i" type="xs:string"/>`
		row       = `<xs:element name="row" maxOccurs="9"><xs:complexType><xs:sequence><xs:element name="i" type="xs:string" nillable="true" minOccurs="0"/><xs:element name="j" type="xs:string" minOccurs="0"/></xs:sequence></xs:complexType></xs:element>`
		// alt: r's row has a type whose i is nillable, and in 1.1 an
		// alternative that restricts it to one whose i is not.
		altTypes = `<xs:complexType name="T"><xs:sequence><xs:element name="i" type="xs:string" nillable="true"/></xs:sequence><xs:attribute name="v"/></xs:complexType>
		  <xs:complexType name="U"><xs:complexContent><xs:restriction base="T"><xs:sequence><xs:element name="i" type="xs:string"/></xs:sequence></xs:restriction></xs:complexContent></xs:complexType>`
		altRow = `<xs:element name="row" type="T" maxOccurs="9"><xs:alternative test="@v = 'u'" type="U"/></xs:element>`
	)
	cases := []struct {
		name    string
		ver     int
		content string // r's sequence
		globals string // further top-level components
		ic      string
		inst    string
		rule    string // "" = valid
	}{
		{"key", verBoth, nillableI, "", ic("key", "i", "."), `<r><i>a</i></r>`, nilRule},
		{"key-nil-false", verBoth, nillableI, "", ic("key", "i", "."), `<r><i xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:nil="false">a</i></r>`, nilRule},
		{"key-nothing-selected", verBoth, nillableI, "", ic("key", "x", "."), `<r><i>a</i></r>`, ""},
		{"unique", verBoth, nillableI, "", ic("unique", "i", "."), `<r><i>a</i><i>b</i></r>`, ""},
		{"unique-duplicate", verBoth, nillableI, "", ic("unique", "i", "."), `<r><i>a</i><i>a</i></r>`, "cvc-identity-constraint.4.1"},
		{"key-not-nillable", verBoth, plainI, "", ic("key", "i", "."), `<r><i>a</i><i>b</i></r>`, ""},
		{"key-attribute-of-nillable", verBoth, attrI, "", ic("key", "i", "@a"), `<r><i a="1">x</i><i a="2">x</i></r>`, ""},
		{"key-simple-content", verBoth, attrI, "", ic("key", "i", "."), `<r><i a="1">x</i></r>`, nilRule},
		// A keyref's own fields are not covered by the clause.
		{"keyref", verBoth, plainI + `<xs:element name="n" type="xs:string" nillable="true"/>`, "",
			ic("key", "i", ".") + `<xs:keyref name="kr" refer="k"><xs:selector xpath="n"/><xs:field xpath="."/></xs:keyref>`, `<r><i>a</i><n>a</n></r>`, ""},
		// Any field counts; a target with a field missing is not in the
		// qualified node set, so it violates 4.2.1 instead.
		{"second-field", verBoth, row, "", ic("key", "row", "j", "i"), `<r><row><i>a</i><j>b</j></row></r>`, nilRule},
		{"other-field", verBoth, row, "", ic("key", "row", "j"), `<r><row><i>a</i><j>b</j></row></r>`, ""},
		{"field-missing", verBoth, row, "", ic("key", "row", "i", "j"), `<r><row><i>a</i></row></r>`, "cvc-identity-constraint.4.2.1"},
		// The declaration that governs is the global one for a reference, a
		// substitution-group member and a wildcard's child; none for a
		// skipped one.
		{"ref", verBoth, `<xs:element ref="i"/>`, globalI, ic("key", "i", "."), `<r><i>a</i></r>`, nilRule},
		{"subst-member", verBoth, `<xs:element ref="h"/>`, `<xs:element name="h" type="xs:string"/><xs:element name="i" substitutionGroup="h" nillable="true"/>`, ic("key", "i", "."), `<r><i>a</i></r>`, nilRule},
		{"subst-head-only", verBoth, `<xs:element ref="h"/>`, `<xs:element name="h" type="xs:string" nillable="true"/><xs:element name="i" substitutionGroup="h"/>`, ic("key", "i", "."), `<r><i>a</i></r>`, ""},
		{"lax-wildcard", verBoth, `<xs:any processContents="lax"/>`, globalI, ic("key", "i", "."), `<r><i>a</i></r>`, nilRule},
		{"lax-wildcard-not-nillable", verBoth, `<xs:any processContents="lax"/>`, plainG, ic("key", "i", "."), `<r><i>a</i></r>`, ""},
		{"skip-wildcard", verBoth, `<xs:any processContents="skip"/>`, globalI, ic("key", "i", "."), `<r><i>a</i></r>`, ""},
		// Two particles of one name may differ in {nillable}: the child's place
		// says which governs.
		{"same-name-mixed", verBoth, `<xs:element name="i" type="xs:string"/><xs:element name="b"/><xs:element name="i" type="xs:string" nillable="true" minOccurs="0"/>`, "",
			ic("key", "i", "."), `<r><i>a</i><b/></r>`, ""},
		{"same-name-second", verBoth, `<xs:element name="i" type="xs:string"/><xs:element name="b"/><xs:element name="i" type="xs:string" nillable="true" minOccurs="0"/>`, "",
			ic("key", "i", "."), `<r><i>a</i><b/><i>c</i></r>`, nilRule},
		{"same-name-nillable-first", verBoth, `<xs:element name="i" type="xs:string" nillable="true" minOccurs="0"/><xs:element name="b"/><xs:element name="i" type="xs:string"/>`, "",
			ic("key", "i", "."), `<r><b/><i>c</i></r>`, ""},
		// Also where the declaration's default is the value.
		{"defaulted", verBoth, `<xs:element name="i" type="xs:string" nillable="true" default="x"/>`, "", ic("key", "i", "."), `<r><i/></r>`, nilRule},
		{"same-name-both", verBoth, `<xs:element name="i" type="xs:string" nillable="true"/><xs:element name="b"/><xs:element name="i" type="xs:string" nillable="true" minOccurs="0"/>`, "",
			ic("key", "i", "."), `<r><i>a</i><b/></r>`, nilRule},
		// The child after b is the wildcard's, governed by the global i.
		{"wildcard-after-particle", verBoth, `<xs:element name="i" type="xs:string" nillable="true" minOccurs="0"/><xs:element name="b"/><xs:any processContents="lax"/>`, plainG,
			ic("key", "i", "."), `<r><b/><i>a</i></r>`, ""},
		{"alternative-not-nillable", ver11, altRow, altTypes, ic("key", "row", "i"), `<r><row v="u"><i>a</i></row></r>`, ""},
		{"alternative-not-selected", ver11, altRow, altTypes, ic("key", "row", "i"), `<r><row v="t"><i>a</i></row></r>`, nilRule},
	}
	for _, tc := range cases {
		schema := `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">` + tc.globals + `
		  <xs:element name="r"><xs:complexType><xs:sequence>` + tc.content + `</xs:sequence></xs:complexType>` + tc.ic + `</xs:element></xs:schema>`
		for _, v := range versionsOf(tc.ver) {
			t.Run(tc.name+"/"+v.String(), func(t *testing.T) {
				s, err := Compile([]string{schema}, "", v)
				if err != nil {
					t.Fatalf("schema does not compile: %v", err)
				}
				res, err := s.Validate(tc.inst)
				if err != nil {
					t.Fatalf("validate: %v", err)
				}
				rule := ""
				if len(res.Errors) > 0 {
					rule = res.Errors[0].Code
				}
				if res.Valid != (tc.rule == "") || rule != tc.rule {
					t.Fatalf("valid=%v rule=%q (%v), want rule %q", res.Valid, rule, res.Errors, tc.rule)
				}
			})
		}
	}
}

// Namespaced selectors and fields: prefixes resolve against the schema
// document's in-scope namespaces; 1.1 xpathDefaultNamespace sets the
// namespace of unprefixed names (§3.11.2, §3.11.6).
func TestIdentityConstraintNamespaces(t *testing.T) {
	schema := func(ic, schemaAttrs string) string {
		return `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:t" xmlns:t="urn:t" elementFormDefault="qualified" attributeFormDefault="qualified"` + schemaAttrs + `>
		  <xs:element name="root"><xs:complexType><xs:sequence>
		    <xs:element name="it" maxOccurs="unbounded"><xs:complexType><xs:attribute name="id" type="xs:string"/></xs:complexType></xs:element>
		  </xs:sequence></xs:complexType>` + ic + `</xs:element></xs:schema>`
	}
	dup := `<t:root xmlns:t="urn:t"><t:it t:id="1"/><t:it t:id="1"/></t:root>`
	cases := []struct {
		name        string
		ver         int
		ic          string
		schemaAttrs string
		valid       bool // verdict on dup
	}{
		{"prefixed", verBoth, `<xs:unique name="u"><xs:selector xpath="t:it"/><xs:field xpath="@t:id"/></xs:unique>`, "", false},
		// Unprefixed names are in no namespace: the selector selects
		// nothing, so no duplicates are found.
		{"unprefixed-no-namespace", verBoth, `<xs:unique name="u"><xs:selector xpath="it"/><xs:field xpath="@t:id"/></xs:unique>`, "", true},
		{"ns-wildcard", verBoth, `<xs:unique name="u"><xs:selector xpath="t:*"/><xs:field xpath="@t:id"/></xs:unique>`, "", false},
		{"xpath-default-ns-selector", ver11, `<xs:unique name="u"><xs:selector xpath="it" xpathDefaultNamespace="##targetNamespace"/><xs:field xpath="@t:id"/></xs:unique>`, "", false},
		{"xpath-default-ns-schema", ver11, `<xs:unique name="u"><xs:selector xpath="it"/><xs:field xpath="@t:id"/></xs:unique>`, ` xpathDefaultNamespace="urn:t"`, false},
		{"xpath-default-ns-local", ver11, `<xs:unique name="u"><xs:selector xpath="it"/><xs:field xpath="@t:id"/></xs:unique>`, ` xpathDefaultNamespace="##local"`, true},
	}
	for _, tc := range cases {
		for _, v := range versionsOf(tc.ver) {
			t.Run(tc.name+"/"+v.String(), func(t *testing.T) {
				if got := instanceVerdict(t, schema(tc.ic, tc.schemaAttrs), dup, v); got != tc.valid {
					t.Fatalf("valid=%v, want %v", got, tc.valid)
				}
			})
		}
	}
}

// The selector/field XPath subset (§3.11.6): forms outside it make the
// schema invalid.
func TestIdentityXPathSubset(t *testing.T) {
	schema := func(sel, field string) string {
		return `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:p="urn:p">
		  <xs:element name="r"><xs:complexType><xs:sequence><xs:any processContents="skip" maxOccurs="unbounded"/></xs:sequence></xs:complexType>
		  <xs:unique name="u"><xs:selector xpath="` + sel + `"/><xs:field xpath="` + field + `"/></xs:unique></xs:element></xs:schema>`
	}
	cases := []struct {
		sel, field string
		valid      bool
	}{
		{"a", ".", true},
		{"a/b", "@x", true},
		{".//a", "c/@x", true},
		{"a | .//b", "@x | c", true},
		{"p:a/p:*", "@p:x", true},
		{"child::a", "attribute::x", true},
		{" a ", " @x ", true},
		{"*", "@*", true},
		{"/a", ".", false},
		{"//a", ".", false},
		{"a[1]", ".", false},
		{"a/..", ".", false},
		{"@x", ".", false},
		{"a/@x", ".", false},
		{"a", "@x/b", false},
		{"a", "text()", false},
		{"a", "q:x", false},
		{"a", "", false},
		{"descendant::a", ".", false},
		{"a", "./@x/.", false},
		{"a|", ".", false},
	}
	for _, tc := range cases {
		for _, v := range []Version{Version10, Version11} {
			t.Run(tc.sel+" ; "+tc.field+"/"+v.String(), func(t *testing.T) {
				if got := schemaVerdict(t, schema(tc.sel, tc.field), v); got != tc.valid {
					t.Fatalf("schema valid=%v, want %v", got, tc.valid)
				}
			})
		}
	}
}

// Fields that select a nilled element (§3.11.4). It has no value in either
// version, so two of them are never equal. In 1.1 the key-sequence is shorter
// than {fields} and the target leaves the qualified node set: a key fails on
// clause 4.2.1, a keyref is not checked. In 1.0 the qualified node set asks only
// that each field selects one node of simple type: the target stays in it, a key
// fails on clause 4.2.3 and a keyref finds no equal entry (clause 4.3).
func TestIdentityConstraintNilledField(t *testing.T) {
	const (
		unique  = `<xs:unique name="u"><xs:selector xpath="i"/><xs:field xpath="."/></xs:unique>`
		key     = `<xs:key name="k"><xs:selector xpath="i"/><xs:field xpath="."/></xs:key>`
		keyN    = `<xs:key name="k"><xs:selector xpath="n"/><xs:field xpath="."/></xs:key>` // n is not nillable (4.2.3)
		refTo   = `<xs:keyref name="f" refer="`
		refRest = `"><xs:selector xpath="ref"/><xs:field xpath="."/></xs:keyref>`
		pair    = `<xs:unique name="p"><xs:selector xpath="p"/><xs:field xpath="a"/><xs:field xpath="b"/></xs:unique>`
		pairKey = `<xs:key name="pk"><xs:selector xpath="p"/><xs:field xpath="a"/><xs:field xpath="b"/></xs:key>`
		pairRef = pairKey + `<xs:keyref name="pf" refer="pk"><xs:selector xpath="q"/><xs:field xpath="a"/><xs:field xpath="b"/></xs:keyref>`
		wild    = `<xs:unique name="w"><xs:selector xpath="w/*"/><xs:field xpath="."/></xs:unique>`
		nil1    = ` xsi:nil="true"/>`
	)
	schema := func(ic string) string {
		return `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">
		  <xs:complexType name="ab"><xs:sequence>
		    <xs:element name="a" type="xs:string" nillable="true" minOccurs="0"/>
		    <xs:element name="b" type="xs:string" nillable="true" minOccurs="0"/>
		  </xs:sequence></xs:complexType>
		  <xs:complexType name="sc"><xs:simpleContent><xs:extension base="xs:string"><xs:attribute name="x"/></xs:extension></xs:simpleContent></xs:complexType>
		  <xs:element name="g" type="xs:string" nillable="true"/>
		  <xs:element name="r"><xs:complexType><xs:sequence>
		    <xs:element name="i" type="xs:string" nillable="true" minOccurs="0" maxOccurs="9"/>
		    <xs:element name="n" type="xs:string" minOccurs="0" maxOccurs="9"/>
		    <xs:element name="c" type="sc" nillable="true" minOccurs="0" maxOccurs="9"/>
		    <xs:element name="ref" type="xs:string" nillable="true" minOccurs="0" maxOccurs="9"/>
		    <xs:element name="p" type="ab" minOccurs="0" maxOccurs="9"/>
		    <xs:element name="q" type="ab" minOccurs="0" maxOccurs="9"/>
		    <xs:element name="w" minOccurs="0"><xs:complexType><xs:sequence><xs:any processContents="lax" maxOccurs="9"/></xs:sequence></xs:complexType></xs:element>
		  </xs:sequence></xs:complexType>` + ic + `</xs:element></xs:schema>`
	}
	const ok = ""
	cases := []struct {
		name, ic, body string
		code10, code11 string // "" = valid
	}{
		{"unique-two-nilled", unique, `<i` + nil1 + `<i` + nil1, ok, ok},
		{"unique-nil-1", unique, `<i xsi:nil="1"/><i xsi:nil="1"/>`, ok, ok},
		{"unique-nilled-and-empty", unique, `<i` + nil1 + `<i/>`, ok, ok},
		// xsi:nil="false" is not nilled: the value is the empty string.
		{"unique-two-empty", unique, `<i/><i xsi:nil="false"/>`, "4.1", "4.1"},
		{"unique-equal-beside-nilled", unique, `<i>x</i><i` + nil1 + `<i>x</i>`, "4.1", "4.1"},
		{"unique-simple-content", `<xs:unique name="u"><xs:selector xpath="c"/><xs:field xpath="."/></xs:unique>`, `<c` + nil1 + `<c` + nil1, ok, ok},
		// A nilled target whose field is an attribute has its value.
		{"unique-attribute-of-nilled", `<xs:unique name="u"><xs:selector xpath="c"/><xs:field xpath="@x"/></xs:unique>`, `<c x="1"` + nil1 + `<c x="1"` + nil1, "4.1", "4.1"},
		{"unique-pair-one-nilled", pair, `<p><a>1</a><b` + nil1 + `</p><p><a>1</a><b` + nil1 + `</p>`, ok, ok},
		{"unique-pair-equal", pair, `<p><a>1</a><b/></p><p><a>1</a><b/></p>`, "4.1", "4.1"},
		// Below a lax wildcard: g has a global nillable declaration, h has none
		// and so cannot be nilled.
		{"unique-wildcard-declared", wild, `<w><g` + nil1 + `<g` + nil1 + `</w>`, ok, ok},
		{"unique-wildcard-undeclared", wild, `<w><h xsi:type="xs:string"` + nil1 + `<h xsi:type="xs:string"` + nil1 + `</w>`, "4.1", "4.1"},
		{"key-nilled", key, `<i` + nil1, "4.2.3", "4.2.1"},
		{"key-pair-nilled", pairKey, `<p><a` + nil1 + `<b>1</b></p>`, "4.2.3", "4.2.1"},
		// The missing field takes the target out of 1.0's qualified node set too.
		{"key-pair-nilled-and-missing", pairKey, `<p><a` + nil1 + `</p>`, "4.2.1", "4.2.1"},
		{"keyref-nilled", keyN + refTo + "k" + refRest, `<n>x</n><ref>x</ref><ref` + nil1, "4.3", ok},
		{"keyref-ok", keyN + refTo + "k" + refRest, `<n>x</n><ref>x</ref>`, ok, ok},
		{"keyref-empty", keyN + refTo + "k" + refRest, `<n>x</n><ref/>`, "4.3", "4.3"},
		{"keyref-nilled-to-nilled", unique + refTo + "u" + refRest, `<i` + nil1 + `<ref` + nil1, "4.3", ok},
		// A nilled target is no entry an empty value could refer to.
		{"keyref-empty-to-nilled", unique + refTo + "u" + refRest, `<i` + nil1 + `<ref/>`, "4.3", "4.3"},
		{"keyref-pair-nilled-and-missing", pairRef, `<q><a` + nil1 + `</q>`, ok, ok},
	}
	for _, tc := range cases {
		for _, v := range []Version{Version10, Version11} {
			t.Run(tc.name+"/"+v.String(), func(t *testing.T) {
				s, err := Compile([]string{schema(tc.ic)}, "", v)
				if err != nil {
					t.Fatalf("schema does not compile: %v", err)
				}
				res, err := s.Validate(`<r xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xs="http://www.w3.org/2001/XMLSchema">` + tc.body + `</r>`)
				if err != nil {
					t.Fatalf("validate: %v", err)
				}
				want := tc.code10
				if v == Version11 {
					want = tc.code11
				}
				if want != ok {
					want = "cvc-identity-constraint." + want
				}
				got := ""
				for _, e := range res.Errors {
					got += e.Code
				}
				if got != want || res.Valid != (want == "") {
					t.Fatalf("valid=%v, errors %q, want %q (%v)", res.Valid, got, want, res.Errors)
				}
			})
		}
	}
}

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

// A field that selects an element without content takes the default or fixed
// value of the element's declaration into the key-sequence: XSD 1.1 Part 1
// §3.11.4 is defined by the [schema actual value], 1.0 by the [schema
// normalized value], both with the note that "default or fixed value
// constraints may play a part in key sequences". For keyref as well.
func TestIdentityConstraintElementDefaults(t *testing.T) {
	const (
		self = `<xs:selector xpath="i"/><xs:field xpath="."/>`
		uni  = `<xs:unique name="u">` + self + `</xs:unique>`
		key  = `<xs:key name="k">` + self + `</xs:key>`
		ref  = `<xs:keyref name="f" refer="k"><xs:selector xpath="j"/><xs:field xpath="."/></xs:keyref>`
	)
	// r's content is model; ic is inserted into r's declaration.
	r := func(model, ic, globals string) string {
		return `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:p="urn:p">
		  <xs:element name="r"><xs:complexType>` + model + `</xs:complexType>` + ic + `</xs:element>` + globals + `
		</xs:schema>`
	}
	seq := func(items string) string { return `<xs:sequence>` + items + `</xs:sequence>` }
	i := func(attrs string) string { return seq(`<xs:element name="i" maxOccurs="9" ` + attrs + `/>`) }
	str := i(`type="xs:string" default="x"`)
	ij := seq(`<xs:element name="i" type="xs:string" default="x" maxOccurs="9"/><xs:element name="j" type="xs:string" default="x" minOccurs="0" maxOccurs="9"/>`)
	ijy := seq(`<xs:element name="i" type="xs:string" maxOccurs="9"/><xs:element name="j" type="xs:string" fixed="y" minOccurs="0" maxOccurs="9"/>`)
	// Two particles of one name (and type) with different defaults.
	twice := seq(`<xs:element name="i" type="xs:string" default="x"/><xs:element name="b"/><xs:element name="i" type="xs:string" default="y" maxOccurs="9"/>`)
	const (
		xsi   = ` xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"`
		small = `<xs:simpleType name="small"><xs:restriction base="xs:decimal"><xs:maxInclusive value="9"/></xs:restriction></xs:simpleType>`
		sc    = `<xs:complexType name="sc"><xs:simpleContent><xs:extension base="xs:string"><xs:attribute name="a"/></xs:extension></xs:simpleContent></xs:complexType>`
		head  = `<xs:element name="h" type="xs:string"/><xs:element name="m" type="xs:string" substitutionGroup="h" default="x"/>`
	)
	cases := []struct {
		name, schema, inst string
		valid              bool
	}{
		{"default-dup", r(str, uni, ""), `<r><i/><i>x</i></r>`, false},
		{"default-dup-both-empty", r(str, uni, ""), `<r><i/><i></i></r>`, false},
		{"default-distinct", r(str, uni, ""), `<r><i/><i>y</i></r>`, true},
		{"no-default", r(i(`type="xs:string"`), uni, ""), `<r><i/><i>x</i></r>`, true},
		{"no-default-dup", r(i(`type="xs:string"`), uni, ""), `<r><i/><i/></r>`, false},
		{"comment-is-no-content", r(str, uni, ""), `<r><i><!--c--></i><i>x</i></r>`, false},
		{"white-space-is-content", r(str, uni, ""), `<r><i> </i><i>x</i></r>`, true},
		{"fixed-dup", r(i(`type="xs:string" fixed="x"`), uni, ""), `<r><i/><i>x</i></r>`, false},
		{"fixed-once", r(i(`type="xs:string" fixed="x"`), uni, ""), `<r><i/></r>`, true},
		{"key-dup", r(str, key, ""), `<r><i/><i>x</i></r>`, false},
		{"key-distinct", r(str, key, ""), `<r><i/><i>y</i></r>`, true},
		// The value space and the white space of the governing type.
		{"decimal-dup", r(i(`type="xs:decimal" default="1.0"`), uni, ""), `<r><i/><i>01</i></r>`, false},
		{"decimal-distinct", r(i(`type="xs:decimal" default="1.0"`), uni, ""), `<r><i/><i>10</i></r>`, true},
		{"token-dup", r(i(`type="xs:token" default=" x  y "`), uni, ""), `<r><i/><i>x y</i></r>`, false},
		{"list-dup", r(i(`type="xs:NMTOKENS" default="a  b"`), uni, ""), `<r><i/><i>a b</i></r>`, false},
		{"list-distinct", r(i(`type="xs:NMTOKENS" default="a  b"`), uni, ""), `<r><i/><i>ab</i></r>`, true},
		{"xsi-type-dup", r(i(`type="xs:decimal" default="1.0"`), uni, small), `<r` + xsi + `><i xsi:type="small"/><i>1</i></r>`, false},
		{"xsi-type-distinct", r(i(`type="xs:decimal" default="1.0"`), uni, small), `<r` + xsi + `><i xsi:type="small"/><i>2</i></r>`, true},
		// A QName default is read with the schema's prefixes.
		{"qname-dup", r(i(`type="xs:QName" default="p:n"`), uni, ""), `<r xmlns:p="urn:other"><i/><i xmlns:q="urn:p">q:n</i></r>`, false},
		{"qname-distinct", r(i(`type="xs:QName" default="p:n"`), uni, ""), `<r xmlns:p="urn:other"><i/><i>p:n</i></r>`, true},
		// Complex type with simple content; a nilled element has no value.
		{"simple-content-dup", r(i(`type="sc" default="x"`), uni, sc), `<r><i a="1"/><i a="2">x</i></r>`, false},
		{"simple-content-distinct", r(i(`type="sc" default="x"`), uni, sc), `<r><i a="1"/><i a="2">y</i></r>`, true},
		{"nilled", r(i(`type="xs:string" default="x" nillable="true"`), uni, ""), `<r` + xsi + `><i xsi:nil="true"/><i>x</i></r>`, true},
		{"nillable-not-nilled", r(i(`type="xs:string" default="x" nillable="true"`), uni, ""), `<r` + xsi + `><i xsi:nil="false"/><i>x</i></r>`, false},
		// The declaration: a child of the target, a substitution-group member,
		// one of several particles of the same name.
		{"child-field-dup", r(seq(`<xs:element name="t" maxOccurs="9"><xs:complexType>`+str+`</xs:complexType></xs:element>`), `<xs:unique name="u"><xs:selector xpath="t"/><xs:field xpath="i"/></xs:unique>`, ""), `<r><t><i/></t><t><i>x</i></t></r>`, false},
		{"child-field-absent", r(seq(`<xs:element name="t" maxOccurs="9"><xs:complexType>`+seq(`<xs:element name="i" type="xs:string" default="x" minOccurs="0"/>`)+`</xs:complexType></xs:element>`), `<xs:unique name="u"><xs:selector xpath="t"/><xs:field xpath="i"/></xs:unique>`, ""), `<r><t/><t/><t><i/></t></r>`, true},
		{"member-dup", r(seq(`<xs:element ref="h" maxOccurs="9"/>`), `<xs:unique name="u"><xs:selector xpath="*"/><xs:field xpath="."/></xs:unique>`, head), `<r><h>x</h><m/></r>`, false},
		{"member-distinct", r(seq(`<xs:element ref="h" maxOccurs="9"/>`), `<xs:unique name="u"><xs:selector xpath="*"/><xs:field xpath="."/></xs:unique>`, head), `<r><h/><m/></r>`, true},
		{"same-name-distinct", r(twice, uni, ""), `<r><i/><b/><i/></r>`, true},
		{"same-name-first", r(twice, uni, ""), `<r><i/><b/><i>x</i></r>`, false},
		{"same-name-first-distinct", r(twice, uni, ""), `<r><i/><b/><i>y</i></r>`, true},
		{"same-name-second", r(twice, uni, ""), `<r><i>y</i><b/><i/></r>`, false},
		// keyref: the default counts on both sides.
		{"keyref-both-default", r(ij, key+ref, ""), `<r><i/><j/></r>`, true},
		{"keyref-key-default", r(ij, key+ref, ""), `<r><i/><j>x</j></r>`, true},
		{"keyref-ref-default", r(ij, key+ref, ""), `<r><i>x</i><j/></r>`, true},
		{"keyref-ref-default-dangling", r(ij, key+ref, ""), `<r><i>z</i><j/></r>`, false},
		{"keyref-key-default-dangling", r(ij, key+ref, ""), `<r><i/><j>z</j></r>`, false},
		{"keyref-fixed", r(ijy, key+ref, ""), `<r><i>y</i><j/></r>`, true},
		{"keyref-fixed-not-empty-text", r(ijy, key+ref, ""), `<r><i/><j/></r>`, false},
	}
	for _, tc := range cases {
		for _, v := range []Version{Version10, Version11} {
			t.Run(tc.name+"/"+v.String(), func(t *testing.T) {
				if got := instanceVerdict(t, tc.schema, tc.inst, v); got != tc.valid {
					t.Fatalf("valid=%v, want %v", got, tc.valid)
				}
			})
		}
	}
}

package xsd

import "testing"

// Which attributes any element may have: the four of the instance namespace and
// no others (Structures §3.4.4 cvc-complex-type clause 3, cvc-elt clause 3.1.1).
func TestAttributesOfAnyElement(t *testing.T) {
	docs := []string{`+<t:r/>`, `+<t:r xsi:schemaLocation="z z.xsd"/>`, `+<t:r xsi:nil="false"/>`,
		`-<t:r xml:lang="en"/>`, `-<t:r xml:space="preserve"/>`, `-<t:r xsi:other="1"/>`}
	xml := []string{`+<t:r xml:lang="en"/>`, `-<t:r xsi:other="1"/>`, `-<t:r k="1"/>`}
	runSchemaRules(t, []schemaRule{
		{"empty", verBoth, `<element name="r" nillable="true"><complexType/></element>`, "", append(docs, `-<t:r xsi:nil="true" xml:lang="en"/>`)},
		{"simple", verBoth, `<element name="r" nillable="true" type="xs:string"/>`, "", append(docs, `-<t:r xsi:nil="true" xml:lang="en"/>`, `+<t:r xsi:nil="true"/>`)},
		{"simple-content", verBoth, `<element name="r" nillable="true"><complexType><simpleContent><extension base="xs:string"/></simpleContent></complexType></element>`, "", docs},
		{"wildcard-xml", verBoth, ruleRoot(`<anyAttribute namespace="http://www.w3.org/XML/1998/namespace" processContents="lax"/>`), "", xml},
		{"wildcard-other", verBoth, ruleRoot(`<anyAttribute namespace="u" processContents="lax"/>`), "", []string{`-<t:r xml:lang="en"/>`}},
	})
}

// A field selects nodes of simple type (cvc-identity-constraint clause 3): an
// element that nothing declares has none.
func TestFieldOfUndeclaredElement(t *testing.T) {
	root := func(process string) string {
		return `<element name="r"><complexType><sequence><any processContents="` + process + `" maxOccurs="9" namespace="##local"/></sequence></complexType>` + ruleKey("unique", `name="q"`, "e", "k") + `</element>`
	}
	runSchemaRules(t, []schemaRule{
		{"lax", verBoth, root("lax"), "", []string{`-cvc-identity-constraint.3 <t:r><e><k>1</k></e></t:r>`, `+<t:r><e><j>1</j></e></t:r>`,
			`+<t:r><e><k xsi:type="xs:int">1</k></e></t:r>`, `-cvc-identity-constraint.4.1 <t:r><e><k xsi:type="xs:int">1</k></e><e><k xsi:type="xs:int">01</k></e></t:r>`}},
		{"skip", verBoth, root("skip"), "", []string{`+<t:r><e><k>1</k></e></t:r>`}},
	})
}

// Two declarations of a name in one content model have one type
// (cos-element-consistent): two anonymous ones are two types, written alike or not.
func TestAnonymousTypesAreDistinct(t *testing.T) {
	el := func(facet string) string {
		return `<element name="k"><simpleType><restriction base="xs:short">` + facet + `</restriction></simpleType></element>`
	}
	seq := func(body string) string { return ruleRoot(`<sequence>` + body + `</sequence>`) }
	const max = `<maxInclusive value="3"/>`
	runSchemaRules(t, []schemaRule{
		{"without-facets", verBoth, seq(el("") + el("")), "cos-element-consistent", nil},
		{"with-facets", verBoth, seq(el(max) + el(max)), "cos-element-consistent", nil},
		{"anonymous-and-built-in", verBoth, seq(el("") + `<element name="k" type="xs:short"/>`), "cos-element-consistent", nil},
		{"built-in", verBoth, seq(`<element name="k" type="xs:short"/><element name="k" type="xs:short"/>`), "", []string{`+<t:r><k>1</k><k>2</k></t:r>`}},
	})
}

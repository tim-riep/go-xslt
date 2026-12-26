package xsd

import (
	"testing"
)

// Attributes: uses, references and what a restriction may do to them
// (Structures §3.2.6, §3.4.6, §3.5.6).
func TestAttributeUseRules(t *testing.T) {
	fixed := func(typ, a, b string) string {
		return ruleCT("B", `<attribute name="p" type="`+typ+`" fixed="`+a+`"/>`) + ruleCT("R", ruleRestr("t:B", `<attribute name="p" type="`+typ+`" fixed="`+b+`"/>`))
	}
	ref := func(typ, a, attrs string) string {
		return `<attribute name="g" type="` + typ + `" fixed="` + a + `"/>` + ruleRoot(`<attribute ref="t:g" `+attrs+`/>`)
	}
	group := func(name, body string) string {
		return `<attributeGroup name="` + name + `">` + body + `</attributeGroup>`
	}
	runSchemaRules(t, []schemaRule{
		{"restriction-keeps-fixed", verBoth, fixed("xs:int", "1", "1"), "", nil},
		{"restriction-changes-fixed", verBoth, fixed("xs:int", "1", "2"), "!", nil},
		{"restriction-same-value", verBoth, fixed("xs:int", "1", "01"), "", nil},
		{"restriction-other-string", verBoth, fixed("xs:string", "a", " a"), "!", nil},
		{"restriction-drops-fixed", verBoth, ruleCT("B", `<attribute name="p" fixed="1"/>`) + ruleCT("R", ruleRestr("t:B", `<attribute name="p"/>`)), "!", nil},
		{"ref-same-fixed", verBoth, ref("xs:int", "1", `fixed="01"`), "", []string{`+<t:r t:g="1"/>`, `+<t:r/>`, `-<t:r t:g="2"/>`}},
		{"ref-other-fixed", verBoth, ref("xs:int", "1", `fixed="2"`), "au-props-correct", nil},
		{"ref-other-string", verBoth, ref("xs:string", "a", `fixed=" a"`), "au-props-correct", nil},
		{"ref-default", verBoth, ref("xs:int", "1", `default="1"`), "au-props-correct", nil},
		{"ref-and-name", verBoth, ref("xs:int", "1", `name="x"`), "!", nil},
		{"ref-and-type", verBoth, ref("xs:int", "1", `type="xs:int"`), "!", nil},
		{"ref-not-imported", verBoth, ruleRoot(`<attribute ref="u:g"/>`), "!", nil},
		{"group-not-imported", verBoth, ruleRoot(`<attributeGroup ref="u:g"/>`), "!", nil},
		// The namespace xml needs an import, and has these attributes.
		{"xml", verBoth, `<import namespace="http://www.w3.org/XML/1998/namespace"/>` + ruleRoot(`<attribute ref="xml:id"/><attribute ref="xml:base"/><attribute ref="xml:lang"/><attribute ref="xml:space"/>`), "", []string{
			`+<t:r xml:id="a" xml:base="b" xml:lang="en" xml:space="preserve"/>`, `-<t:r xml:id="1"/>`}},
		{"xml-other", verBoth, `<import namespace="http://www.w3.org/XML/1998/namespace"/>` + ruleRoot(`<attribute ref="xml:other"/>`), "!", nil},
		// In 1.1 groups may refer to each other in a circle, with the uses of all.
		{"circle", ver10, group("A", `<attribute name="a"/><attributeGroup ref="t:B"/>`) + group("B", `<attribute name="b"/><attributeGroup ref="t:A"/>`), "!", nil},
		{"circle", ver11, group("A", `<attribute name="a"/><attributeGroup ref="t:B"/>`) + group("B", `<attribute name="b" use="required"/><attributeGroup ref="t:A"/>`) + ruleRoot(`<attributeGroup ref="t:A"/>`), "", []string{
			`+<t:r a="" b=""/>`, `-<t:r a=""/>`, `-<t:r b="" c=""/>`}},
		{"circle-with-one-name-twice", ver11, group("A", `<attribute name="a"/><attributeGroup ref="t:B"/>`) + group("B", `<attribute name="a"/><attributeGroup ref="t:A"/>`), "ct-props-correct.4", nil},
		{"default-attributes", ver11, `[defaultAttributes='t:A']` + group("A", `<attribute name="a" type="xs:int"/>`) + ruleRoot("") + `<element name="s"><complexType defaultAttributesApply="false"/></element>`, "", []string{
			`+<t:r a="1"/>`, `-<t:r a="x"/>`, `-<t:s a="1"/>`}},
		{"default-attributes-referred-to", ver11, `[defaultAttributes='t:A']` + group("A", `<attribute name="a" type="xs:int"/>`) + ruleRoot(`<attributeGroup ref="t:A"/>`), "", []string{`+<t:r a="1"/>`}},
		{"default-attributes-twice", ver11, `[defaultAttributes='t:A']` + group("A", `<attribute name="a" type="xs:int"/>`) + ruleRoot(`<attribute name="a"/>`), "ct-props-correct.4", nil},
		{"default-attributes-unresolved", ver11, `[defaultAttributes='t:A']` + ruleRoot(""), "src-resolve", nil},
		{"default-attributes-unresolved-in-no-namespace", ver11, `[defaultAttributes='A']` + ruleRoot(""), "src-resolve", nil},
		// The year 0000 and what a wildcard lets through.
		{"wildcard-year-zero", ver10, `<attribute name="d" type="xs:date"/>` + ruleRoot(`<anyAttribute/>`), "", []string{`+<t:r t:d="0001-01-01"/>`, `-<t:r t:d="0000-01-01"/>`}},
		{"wildcard-year-zero", ver11, `<attribute name="d" type="xs:date"/>` + ruleRoot(`<anyAttribute/>`), "", []string{`+<t:r t:d="0000-01-01"/>`}},
		// Two attributes of type ID (1.0 §3.4.4 clause 5.1), one through the wildcard.
		{"two-ids", ver10, `<attribute name="d" type="xs:ID"/><attribute name="e" type="xs:ID"/>` + ruleRoot(`<attribute name="i" type="xs:ID"/><anyAttribute/>`), "", []string{`+<t:r i="a"/>`, `-<t:r i="a" t:d="b"/>`, `-<t:r t:d="a" t:e="b"/>`}},
		{"two-ids", ver11, `<attribute name="d" type="xs:ID"/><attribute name="e" type="xs:ID"/>` + ruleRoot(`<attribute name="i" type="xs:ID"/><anyAttribute/>`), "", []string{`+<t:r i="a" t:d="b"/>`}},
	})
}

// @targetNamespace of a local declaration (1.1 §3.3.3 src-element.4, §3.2.3 src-attribute.6).
func TestLocalTargetNamespaceRules(t *testing.T) {
	decl := func(kind, attrs string) string {
		if kind == "element" {
			return ruleSeq(`<element name="a" type="xs:int" ` + attrs + `/>`)
		}
		return `<attribute name="a" type="xs:int" ` + attrs + `/>`
	}
	for _, kind := range []string{"element", "attribute"} {
		base := ruleCT("B", ruleSeq(`<any namespace="##any" minOccurs="0" processContents="lax"/>`)+`<anyAttribute processContents="lax"/>`)
		restr := func(attrs string) string {
			return base + `<element name="r"><complexType>` + ruleRestr("t:B", decl(kind, attrs)) + `</complexType></element>`
		}
		runSchemaRules(t, []schemaRule{
			{kind + "-own", ver10, ruleRoot(decl(kind, `targetNamespace="t"`)), "!", nil},
			{kind + "-own", ver11, ruleRoot(decl(kind, `targetNamespace="t"`)), "", nil},
			{kind + "-own-and-form", ver11, ruleRoot(decl(kind, `targetNamespace="t" form="qualified"`)), "!", nil},
			{kind + "-other-in-a-restriction", ver11, restr(`targetNamespace="u"`), "", nil},
			{kind + "-other-and-form", ver11, restr(`targetNamespace="u" form="qualified"`), "!", nil},
			{kind + "-other", ver11, ruleRoot(decl(kind, `targetNamespace="u"`)), "!", nil},
			{kind + "-other-in-an-extension", ver11, base + ruleCT("E", ruleExt("t:B", decl(kind, `targetNamespace="u"`))), "!", nil},
			{kind + "-other-in-anyType", ver11, ruleCT("E", ruleRestr("xs:anyType", decl(kind, `targetNamespace="u"`))), "!", nil},
			{kind + "-other-in-a-group", ver11, `<group name="G">` + ruleSeq(`<element name="a" targetNamespace="u"/>`) + `</group>`, "!", nil},
		})
	}
	runSchemaRules(t, []schemaRule{
		{"used", ver11, ruleCT("B", ruleSeq(`<any namespace="##any" processContents="lax"/>`)) + `<element name="r"><complexType>` + ruleRestr("t:B", decl("element", `targetNamespace="u"`)) + `</complexType></element>`, "", []string{
			`+<t:r><u:a>1</u:a></t:r>`, `-<t:r><u:a>x</u:a></t:r>`, `-<t:r><a>1</a></t:r>`, `-<t:r><t:a>1</t:a></t:r>`}},
	})
}

// How wildcards are written (§3.10.2, §3.10.3).
func TestWildcardDefinitionRules(t *testing.T) {
	el := func(attrs string) string { return ruleRoot(ruleSeq(`<any ` + attrs + ` processContents="skip"/>`)) }
	at := func(attrs string) string { return ruleRoot(`<anyAttribute ` + attrs + ` processContents="skip"/>`) }
	for _, kind := range []struct {
		name string
		make func(string) string
	}{{"any", el}, {"anyAttribute", at}} {
		runSchemaRules(t, []schemaRule{
			{kind.name + "-list", verBoth, kind.make(`namespace="u ##local ##targetNamespace"`), "", nil},
			{kind.name + "-any-in-list", verBoth, kind.make(`namespace="u ##any"`), "!", nil},
			{kind.name + "-process", verBoth, ruleRoot(ruleSeq(`<any processContents="never"/>`)), "!", nil},
			{kind.name + "-not-namespace", ver11, kind.make(`notNamespace="u ##local ##targetNamespace"`), "", nil},
			{kind.name + "-not-namespace-any", ver11, kind.make(`notNamespace="##any"`), "!", nil},
			{kind.name + "-not-namespace-empty", ver11, kind.make(`notNamespace=""`), "!", nil},
			{kind.name + "-both", ver11, kind.make(`namespace="u" notNamespace="t"`), "!", nil},
			{kind.name + "-not-qname", ver11, kind.make(`notQName="u:a t:b c"`), "", nil},
			{kind.name + "-not-qname-defined", ver11, kind.make(`notQName="##defined"`), "", nil},
			{kind.name + "-not-qname-keyword", ver11, kind.make(`notQName="##any"`), "!", nil},
			{kind.name + "-not-qname-prefix", ver11, kind.make(`notQName="zz:a"`), "!", nil},
			{kind.name + "-not-qname-lexical", ver11, kind.make(`notQName="1"`), "!", nil},
			{kind.name + "-not-qname-outside", ver11, kind.make(`namespace="u" notQName="t:a"`), "!", nil},
		})
	}
	runSchemaRules(t, []schemaRule{
		{"any-sibling", ver11, el(`notQName="##definedSibling"`), "", nil},
		{"anyAttribute-sibling", ver11, at(`notQName="##definedSibling"`), "!", nil},
	})
}

// Open content (1.1 §3.4.2.3.3, §3.4.6.2, §3.4.6.4).
func TestOpenContentDerivationRules(t *testing.T) {
	open := func(mode, any string) string { return `<openContent mode="` + mode + `">` + any + `</openContent>` }
	anyU, anyAll := `<any namespace="u" processContents="lax"/>`, `<any processContents="lax"/>`
	restr := func(base, derived string) string {
		return `<element name="g"/>` + ruleCT("B", base) + ruleCT("R", ruleRestr("t:B", derived)) + `<element name="r" type="t:R"/>`
	}
	a := ruleSeq(ruleAOpt)
	runSchemaRules(t, []schemaRule{
		{"no-wildcard", ver11, ruleRoot(open("interleave", "") + a), "!", nil},
		{"none", ver11, ruleRoot(open("none", "") + a), "", []string{`+<t:r><a/></t:r>`, `-<t:r><u:x/></t:r>`}},
		{"none-with-wildcard", ver11, ruleRoot(open("none", anyU) + a), "!", nil},
		{"narrowed", ver11, restr(open("interleave", anyAll)+a, open("suffix", anyU)+a), "", []string{`+<t:r><a/><u:x/></t:r>`, `-<t:r><u:x/><a/></t:r>`, `-<t:r><v/></t:r>`}},
		{"widened", ver11, restr(open("interleave", anyU)+a, open("interleave", anyAll)+a), "derivation-ok-restriction", nil},
		{"loosened", ver11, restr(open("suffix", anyU)+a, open("interleave", anyU)+a), "derivation-ok-restriction", nil},
		{"laxer", ver11, restr(open("interleave", `<any namespace="u"/>`)+a, open("interleave", anyU)+a), "derivation-ok-restriction", nil},
		{"removed", ver11, restr(open("interleave", anyU)+a, a), "", []string{`-<t:r><u:x/></t:r>`}},
		{"over-a-closed-base", ver11, restr(a, open("suffix", anyU)+a), "!", nil},
		{"over-a-wildcard-at-the-end", ver11, restr(ruleSeq(ruleAOpt+`<any namespace="u" processContents="lax" minOccurs="0" maxOccurs="unbounded"/>`), open("suffix", anyU)+a), "", []string{`+<t:r><a/><u:x/><u:y/></t:r>`}},
		{"over-wildcards-only", ver11, restr(ruleSeq(`<any processContents="lax" minOccurs="0" maxOccurs="unbounded"/>`), open("interleave", anyU)+a), "", []string{`+<t:r><u:z/><a/><u:x/><u:y/></t:r>`}},
		{"extension", ver11, ruleCT("B", open("suffix", anyU)+a) + ruleCT("R", ruleExt("t:B", open("interleave", `<any namespace="v" processContents="lax"/>`)+ruleSeq(ruleB))) + `<element name="r" type="t:R"/>`, "", []string{
			`+<t:r><a/><v:x xmlns:v="v"/><b/><u:x/></t:r>`, `-<t:r><b/><x/></t:r>`}},
		{"extension-narrows", ver11, ruleCT("B", open("interleave", anyU)+a) + ruleCT("R", ruleExt("t:B", open("suffix", anyU))), "cos-ct-extends", nil},
		{"with-anyType", ver11, ruleCT("R", ruleRestr("xs:anyType", open("interleave", anyU)+a)) + `<element name="r" type="t:R"/>`, "", []string{`+<t:r><u:x/><a/></t:r>`}},
	})
}

// Element Declarations Consistent (§3.8.6.3) reaches the members of a
// substitution group, at any remove.
func TestSubstitutionConsistencyRules(t *testing.T) {
	local := func(typ string) string { return `<element name="m2" form="qualified" type="` + typ + `"/>` }
	schema := func(typ string) string {
		return `<element name="h" type="xs:decimal"/><element name="m1" type="xs:integer" substitutionGroup="t:h"/><element name="m2" type="xs:int" substitutionGroup="t:m1"/>` +
			ruleRoot(ruleSeq(`<element ref="t:h"/>`+local(typ)))
	}
	runSchemaRules(t, []schemaRule{
		{"same", ver11, schema("xs:int"), "", nil},
		{"other", ver11, schema("xs:byte"), "cos-element-consistent", nil},
	})
}

// Substitution groups (§3.3.6).
func TestSubstitutionGroupRules(t *testing.T) {
	runSchemaRules(t, []schemaRule{
		{"derived", verBoth, `<element name="h" type="xs:decimal"/><element name="m" type="xs:int" substitutionGroup="t:h"/>`, "", nil},
		{"not-derived", verBoth, `<element name="h" type="xs:int"/><element name="m" type="xs:decimal" substitutionGroup="t:h"/>`, "e-props-correct.4", nil},
		{"final", verBoth, `<element name="h" type="xs:decimal" final="restriction"/><element name="m" type="xs:int" substitutionGroup="t:h"/>`, "!", nil},
		{"final-extension", verBoth, `<element name="h" type="xs:decimal" final="extension"/><element name="m" type="xs:int" substitutionGroup="t:h"/>`, "", nil},
		{"unresolved", ver11, `<element name="m" type="xs:decimal" substitutionGroup="t:h"/>`, "!", nil},
		{"circle", verBoth, `<element name="h" substitutionGroup="t:m"/><element name="m" substitutionGroup="t:h"/>`, "!", nil},
		{"block-by-the-type", verBoth, `<complexType name="H" block="extension"/>` + ruleCT("E", ruleExt("t:H", "")) + `<element name="h" type="t:H" block="restriction"/><element name="m" type="t:E" substitutionGroup="t:h"/>` + ruleRoot(ruleSeq(`<element ref="t:h"/>`)), "", []string{
			`+<t:r><t:h/></t:r>`, `-<t:r><t:m/></t:r>`}},
	})
}

// References that name no component (src-resolve): the element is not
// assessed, the schema is as good as without it.
func TestDefinitionStructureRules(t *testing.T) {
	runSchemaRules(t, []schemaRule{
		{"simpleType-two-annotations", verBoth, ruleST("S", `<annotation/><annotation/>`+ruleSTRestr("xs:int", "")), "!", nil},
		{"simpleType-annotation-last", verBoth, ruleST("S", ruleSTRestr("xs:int", "")+`<annotation/>`), "!", nil},
		{"simpleType-empty", verBoth, ruleST("S", ""), "!", nil},
		{"simpleType-two", verBoth, ruleST("S", ruleSTRestr("xs:int", "")+ruleSTRestr("xs:int", "")), "!", nil},
		{"simpleType-no-name", verBoth, `<simpleType>` + ruleSTRestr("xs:int", "") + `</simpleType>`, "!", nil},
		{"simpleType-named-inside", verBoth, `<element name="e">` + ruleST("S", ruleSTRestr("xs:int", "")) + `</element>`, "!", nil},
		{"simpleContent-empty", verBoth, ruleCT("C", `<simpleContent/>`), "!", nil},
		{"complexContent-empty", verBoth, ruleCT("C", `<complexContent/>`), "!", nil},
		{"group-empty", verBoth, `<group name="G"/>`, "!", nil},
		{"group-not-imported", verBoth, ruleRoot(`<group ref="u:g"/>`), "!", nil},
		{"element-ref-and-name", verBoth, `<element name="e"/>` + ruleRoot(ruleSeq(`<element ref="t:e" name="f"/>`)), "!", nil},
		{"element-ref-and-type", verBoth, `<element name="e"/>` + ruleRoot(ruleSeq(`<element ref="t:e" type="xs:int"/>`)), "!", nil},
		{"element-ref-and-inline-type", verBoth, `<element name="e"/>` + ruleRoot(ruleSeq(`<element ref="t:e"><complexType/></element>`)), "!", nil},
		{"element-without-a-name", verBoth, `<element type="xs:int"/>`, "!", nil},
		{"attribute-without-a-name", verBoth, `<attribute type="xs:int"/>`, "!", nil},
		{"top-level-ref", verBoth, `<element name="e"/><element ref="t:e"/>`, "!", nil},
		{"top-level-form", verBoth, `<element name="e" form="qualified"/>`, "!", nil},
		{"top-level-attribute-use", verBoth, `<attribute name="e" use="required"/>`, "!", nil},
		{"type-circle", verBoth, ruleCT("A", ruleExt("t:B", "")) + ruleCT("B", ruleExt("t:A", "")), "!", nil},
		{"group-circle", verBoth, `<group name="G">` + ruleSeq(`<group ref="t:H"/>`) + `</group><group name="H">` + ruleSeq(`<group ref="t:G"/>`) + `</group>`, "!", nil},
		{"all-inside", verBoth, ruleRoot(ruleSeq(ruleAll(ruleA))), "!", nil},
		{"all-twice", verBoth, ruleRoot(`<all maxOccurs="2">` + ruleA + `</all>`), "!", nil},
		{"all-min-2", verBoth, ruleRoot(`<all minOccurs="2" maxOccurs="2">` + ruleA + `</all>`), "!", nil},
	})
}

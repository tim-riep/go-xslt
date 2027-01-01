package xsd

import (
	"strings"
	"testing"
)

const (
	ruleA    = `<element name="a" type="xs:string"/>`
	ruleB    = `<element name="b" type="xs:string"/>`
	ruleAOpt = `<element name="a" type="xs:string" minOccurs="0"/>`
	ruleBOpt = `<element name="b" type="xs:string" minOccurs="0"/>`
)

// Parts of a schema document for the rule tables.
func ruleCT(name, body string) string {
	return `<complexType name="` + name + `">` + body + `</complexType>`
}
func ruleST(name, body string) string {
	return `<simpleType name="` + name + `">` + body + `</simpleType>`
}
func ruleSeq(body string) string    { return `<sequence>` + body + `</sequence>` }
func ruleChoice(body string) string { return `<choice>` + body + `</choice>` }
func ruleAll(body string) string    { return `<all>` + body + `</all>` }
func ruleRestr(base, body string) string { // of complex content
	return `<complexContent><restriction base="` + base + `">` + body + `</restriction></complexContent>`
}
func ruleExt(base, body string) string { // of complex content
	return `<complexContent><extension base="` + base + `">` + body + `</extension></complexContent>`
}
func ruleSimpleRestr(base, body string) string {
	return `<simpleContent><restriction base="` + base + `">` + body + `</restriction></simpleContent>`
}
func ruleSimpleExt(base, body string) string {
	return `<simpleContent><extension base="` + base + `">` + body + `</extension></simpleContent>`
}
func ruleSTRestr(base, body string) string {
	return `<restriction base="` + base + `">` + body + `</restriction>`
}

// ruleRoot declares the element r with a complex type.
func ruleRoot(body string) string {
	return `<element name="r"><complexType>` + body + `</complexType></element>`
}

// Schema Component Constraint: Element Declarations Consistent (§3.8.6.3).
func TestElementsConsistentRules(t *testing.T) {
	head := func(typ string) string {
		return `<element name="h" type="xs:string"/><element name="m" type="` + typ + `" substitutionGroup="t:h"/>`
	}
	model := func(body string) string { return ruleCT("T", body) }
	alt := func(test string) string {
		return `<element name="e" type="xs:anyType"><alternative test="` + test + `" type="xs:string"/></element>`
	}
	runSchemaRules(t, []schemaRule{
		{"same-type", verBoth, model(ruleSeq(ruleA + ruleB + ruleA)), "", nil},
		{"other-type", verBoth, model(ruleSeq(ruleA + ruleB + `<element name="a" type="xs:int"/>`)), "!", nil},
		{"other-type-nested", verBoth, model(ruleSeq(ruleA + ruleB + ruleChoice(ruleB+`<element name="a" type="xs:int"/>`))), "!", nil},
		{"group-twice", verBoth, `<group name="g">` + ruleSeq(ruleA+ruleB) + `</group>` + model(ruleSeq(`<group ref="t:g"/><group ref="t:g"/>`)), "", nil},
		{"group-and-local", verBoth, `<group name="g">` + ruleSeq(ruleA+ruleB) + `</group>` + model(ruleSeq(`<group ref="t:g"/><element name="b" type="xs:int"/>`)), "!", nil},

		// The members of a substitution group are contained in the model
		// implicitly (1.1, clause 3); in 1.0 as well, but only with a group's
		// members declared for the same name.
		{"member-in-model", ver11, `[elementFormDefault="qualified"]` + head("xs:token") + model(ruleSeq(`<element ref="t:h"/><element name="x"/><element name="m" type="xs:token"/>`)), "", nil},
		{"member-other-type", ver11, `[elementFormDefault="qualified"]` + head("xs:token") + model(ruleSeq(`<element ref="t:h"/><element name="x"/><element name="m" type="xs:string"/>`)), "cos-element-consistent", nil},
		{"member-of-member", ver11, `[elementFormDefault="qualified"]` + head("xs:token") + `<element name="n" type="xs:NCName" substitutionGroup="t:m"/>` + model(ruleSeq(`<element ref="t:h"/><element name="x"/><element name="n" type="xs:token"/>`)), "cos-element-consistent", nil},
		{"member-of-member-same", ver11, `[elementFormDefault="qualified"]` + head("xs:token") + `<element name="n" type="xs:NCName" substitutionGroup="t:m"/>` + model(ruleSeq(`<element ref="t:h"/><element name="x"/><element name="n" type="xs:NCName"/>`)), "", nil},
		{"local-before-head", ver11, `[elementFormDefault="qualified"]` + head("xs:token") + model(ruleSeq(`<element name="m" type="xs:string"/><element name="x"/><element ref="t:h"/>`)), "cos-element-consistent", nil},

		// The base's half and the extension's are one model.
		{"extension", verBoth, model(ruleSeq(ruleA)) + ruleCT("U", ruleExt("t:T", ruleSeq(ruleB+`<element name="a" type="xs:string"/>`))), "", nil},
		{"extension-other-type", verBoth, model(ruleSeq(ruleA)) + ruleCT("U", ruleExt("t:T", ruleSeq(ruleB+`<element name="a" type="xs:int"/>`))), "!", nil},

		// A wildcard that takes the name of a local declaration: the {type
		// table} of the global one must be equivalent (1.1).
		{"type-table-equal", ver11, `[elementFormDefault="qualified"]` + alt("@x") + model(ruleSeq(alt("@x")+`<any processContents="lax"/>`)), "", nil},
		{"type-table-other-test", ver11, `[elementFormDefault="qualified"]` + alt("@x") + model(ruleSeq(alt("@y")+`<any processContents="lax"/>`)), "cos-element-consistent", nil},
		{"type-table-missing", ver11, `[elementFormDefault="qualified"]` + alt("@x") + model(ruleSeq(`<element name="e" type="xs:anyType"/><any processContents="lax"/>`)), "cos-element-consistent", nil},
		{"type-table-skip", ver11, `[elementFormDefault="qualified"]` + alt("@x") + model(ruleSeq(`<element name="e" type="xs:anyType"/><any processContents="skip"/>`)), "", nil},
		{"type-table-other-namespace", ver11, `[elementFormDefault="qualified"]` + alt("@x") + model(ruleSeq(`<element name="e" type="xs:anyType"/><any namespace="u" processContents="lax"/>`)), "", nil},
	})
}

// The values of block and final (the schema for schemas, §A).
func TestBlockFinalRules(t *testing.T) {
	for attr, elems := range map[string]map[string]string{
		// element -> the keywords that its attribute takes
		"block": {"element": "extension restriction substitution", "complexType": "extension restriction"},
		"final": {"element": "extension restriction", "complexType": "extension restriction", "simpleType": "restriction list union"},
	} {
		for elem, allowed := range elems {
			for _, word := range []string{"extension", "restriction", "substitution", "list", "union", "#all", "all"} {
				body := map[string]string{"element": "", "complexType": "", "simpleType": `<restriction base="xs:int"/>`}[elem]
				want := "!"
				if word == "#all" {
					want = ""
				}
				for _, k := range xmlFields(allowed) {
					if k == word {
						want = ""
					}
				}
				sel := verBoth
				if elem == "simpleType" && word == "extension" {
					sel = ver10 // 1.1 has it: Datatypes §3.16.2 {final}
					runSchemaRules(t, []schemaRule{{elem + "-" + attr + "-" + word, ver11, `<` + elem + ` name="x" ` + attr + `="` + word + `">` + body + `</` + elem + `>`, "", nil}})
				}
				runSchemaRules(t, []schemaRule{{elem + "-" + attr + "-" + word, sel, `<` + elem + ` name="x" ` + attr + `="` + word + `">` + body + `</` + elem + `>`, want, nil}})
			}
		}
	}
	runSchemaRules(t, []schemaRule{
		{"blockDefault", verBoth, `[blockDefault="substitution extension"]<element name="x"/>`, "", nil},
		{"blockDefault-list", verBoth, `[blockDefault="list"]<element name="x"/>`, "!", nil},
		{"finalDefault", verBoth, `[finalDefault="list union"]<element name="x"/>`, "", nil},
		{"finalDefault-substitution", verBoth, `[finalDefault="substitution"]<element name="x"/>`, "!", nil},
		// finalDefault is the {final} of a simple type without one of its own.
		{"finalDefault-list", verBoth, `[finalDefault="list"]` + ruleST("A", ruleSTRestr("xs:int", "")) + ruleST("L", `<list itemType="t:A"/>`), "!", nil},
		{"finalDefault-list-own", verBoth, `[finalDefault="list"]<simpleType name="A" final="">` + ruleSTRestr("xs:int", "") + `</simpleType>` + ruleST("L", `<list itemType="t:A"/>`), "", nil},
		{"final-union", verBoth, `<simpleType name="A" final="union">` + ruleSTRestr("xs:int", "") + `</simpleType>` + ruleST("L", `<union memberTypes="t:A"/>`), "!", nil},
		{"final-restriction", verBoth, `<simpleType name="A" final="restriction">` + ruleSTRestr("xs:int", "") + `</simpleType>` + ruleST("L", ruleSTRestr("t:A", "")), "!", nil},
		{"final-extension", ver11, `<simpleType name="A" final="extension">` + ruleSTRestr("xs:int", "") + `</simpleType>` + ruleCT("T", ruleSimpleExt("t:A", "")), "!", nil},
		{"final-complex-extension", verBoth, `<complexType name="A" final="extension"/>` + ruleCT("T", ruleExt("t:A", ruleSeq(ruleA))), "!", nil},
		{"final-complex-restriction", verBoth, `<complexType name="A" final="extension"/>` + ruleCT("T", ruleRestr("t:A", "")), "", nil},
	})
}

// Attribute uses of a type and what a restriction or extension may do with
// them (ct-props-correct.4, derivation-ok-restriction.2 to .4).
func TestAttributeDerivationRules(t *testing.T) {
	base := func(attr string) string { return ruleCT("B", attr) }
	restr := func(attr string) string {
		return ruleCT("D", ruleRestr("t:B", attr)) + `<element name="r" type="t:D"/>`
	}
	ext := func(attr string) string { return ruleCT("D", ruleExt("t:B", attr)) }
	k := func(more string) string { return `<attribute name="k" ` + more + `/>` }
	group := func(name, body string) string {
		return `<attributeGroup name="` + name + `">` + body + `</attributeGroup>`
	}
	runSchemaRules(t, []schemaRule{
		{"extension-repeats", verBoth, base(k("")) + ext(k("")), "ct-props-correct.4", nil},
		{"extension-adds", verBoth, base(k("")) + ext(`<attribute name="l"/>`), "", nil},
		{"group-uses-collide", verBoth, group("g", k("")+`<attributeGroup ref="t:h"/>`) + group("h", k("")), "!", nil},
		{"group-uses-collide-circle", ver11, group("g", k("")+`<attributeGroup ref="t:h"/>`) + group("h", k(`type="xs:int"`)+`<attributeGroup ref="t:g"/>`), "ct-props-correct.4", nil},
		{"group-circle", ver10, group("g", k("")+`<attributeGroup ref="t:h"/>`) + group("h", `<attributeGroup ref="t:g"/>`), "!", nil},

		{"restriction-prohibits", verBoth, base(k(`type="xs:int"`)) + restr(k(`use="prohibited"`)), "", []string{`+<t:r/>`, `-cvc-complex-type.3.2 <t:r k="1"/>`}},
		{"restriction-prohibits-required", verBoth, base(k(`use="required"`)) + restr(k(`use="prohibited"`)), "!", nil},
		{"restriction-relaxes", verBoth, base(k(`use="required"`)) + restr(k("")), "!", nil},
		{"restriction-requires", verBoth, base(k("")) + restr(k(`use="required"`)), "", []string{`+<t:r k="1"/>`, `-cvc-complex-type.4 <t:r/>`}},
		{"restriction-other-type", verBoth, base(k(`type="xs:int"`)) + restr(k(`type="xs:string"`)), "derivation-ok-restriction", nil},
		{"restriction-narrower-type", verBoth, base(k(`type="xs:int"`)) + restr(k(`type="xs:short"`)), "", []string{`+<t:r k="1"/>`, `-<t:r k="70000"/>`}},
		{"restriction-loses-fixed", verBoth, base(k(`fixed="1"`)) + restr(k("")), "!", nil},
		{"restriction-keeps-fixed", verBoth, base(k(`fixed="1"`)) + restr(k(`fixed="1"`)), "", nil},
		{"restriction-new-attribute", verBoth, base(k("")) + restr(`<attribute name="l"/>`), "derivation-ok-restriction.2.2|derivation-ok-restriction.3", nil},
		{"restriction-new-by-wildcard", verBoth, base(`<anyAttribute namespace="##local"/>`) + restr(`<attribute name="l"/>`), "", []string{`+<t:r l="1"/>`, `-<t:r m="1"/>`}},
		{"restriction-new-not-by-wildcard", verBoth, base(`<anyAttribute namespace="##other"/>`) + restr(`<attribute name="l"/>`), "derivation-ok-restriction.2.2|derivation-ok-restriction.3", nil},

		// {inheritable} stays as it is (1.1, derivation-ok-restriction 3.2.3).
		{"restriction-inheritable", ver11, base(k(`inheritable="true"`)) + restr(k(`inheritable="false"`)), "derivation-ok-restriction", nil},
		{"restriction-inheritable-kept", ver11, base(k(`inheritable="true"`)) + restr(k(`inheritable="true"`)), "", nil},

		// The attribute wildcard may only be narrowed (clause 4).
		{"wildcard-added", verBoth, base("") + restr(`<anyAttribute/>`), "!", nil},
		{"wildcard-narrowed", verBoth, base(`<anyAttribute/>`) + restr(`<anyAttribute namespace="u"/>`), "", nil},
		{"wildcard-widened", verBoth, base(`<anyAttribute namespace="u"/>`) + restr(`<anyAttribute/>`), "!", nil},
		{"wildcard-laxer", verBoth, base(`<anyAttribute processContents="strict"/>`) + restr(`<anyAttribute processContents="lax"/>`), "!", nil},
		{"wildcard-stricter", verBoth, base(`<anyAttribute processContents="skip"/>`) + restr(`<anyAttribute processContents="lax"/>`), "", nil},
		{"wildcard-readmits-name", ver11, base(`<anyAttribute notQName="k"/>`) + restr(`<anyAttribute/>`), "!", nil},
		{"wildcard-keeps-name-out", ver11, base(`<anyAttribute notQName="k"/>`) + restr(`<anyAttribute notQName="k l"/>`), "", nil},
		{"wildcard-readmits-defined", ver11, base(`<anyAttribute notQName="##defined"/>`) + restr(`<anyAttribute notQName="k"/>`), "!", nil},

		// XSD 1.0 cannot express every union of wildcards (§3.10.6, clause 5.3
		// of Attribute Wildcard Union with erratum E1-10); 1.1 can.
		{"union-inexpressible", ver10, base(`<anyAttribute namespace="##other"/>`) + ext(`<anyAttribute namespace="##local"/>`), "cos-aw-union", nil},
		{"union-expressible", ver11, base(`<anyAttribute namespace="##other"/>`) + ext(`<anyAttribute namespace="##local"/>`), "", nil},
		{"union-with-target", verBoth, base(`<anyAttribute namespace="##other"/>`) + ext(`<anyAttribute namespace="##targetNamespace ##local"/>`), "", nil},
	})
}

// The attributes that belong to every type of a document: defaultAttributes
// (Structures 1.1 §3.4.2.4).
func TestDefaultAttributesRules(t *testing.T) {
	group := func(body string) string { return `<attributeGroup name="g">` + body + `</attributeGroup>` }
	k := `<attribute name="k" type="xs:int"/>`
	runSchemaRules(t, []schemaRule{
		{"applied", ver11, `[defaultAttributes="t:g"]` + group(k) + ruleRoot(""), "", []string{`+<t:r k="1"/>`, `-<t:r k="x"/>`, `-<t:r l="1"/>`}},
		{"declined", ver11, `[defaultAttributes="t:g"]` + group(k) + `<element name="r"><complexType defaultAttributesApply="false"/></element>`, "", []string{`+<t:r/>`, `-<t:r k="1"/>`}},
		{"unknown", ver11, `[defaultAttributes="t:nope"]` + ruleRoot(""), "src-resolve", nil},
		{"not-imported", ver11, `[defaultAttributes="u:g"]` + ruleRoot(""), "src-resolve", nil},
		{"twice", ver11, `[defaultAttributes="t:g"]` + group(k) + ruleRoot(`<attribute name="k"/>`), "ct-props-correct.4", nil},
		{"wildcard", ver11, `[defaultAttributes="t:g"]` + group(`<anyAttribute namespace="u" processContents="skip"/>`) + ruleRoot(""), "", []string{`+<t:r u:k="1"/>`, `-<t:r k="1"/>`}},
		// Two wildcards of one type: their intersection.
		{"wildcards", ver11, `[defaultAttributes="t:g"]` + group(`<anyAttribute namespace="u v" processContents="skip"/>`) + ruleRoot(`<anyAttribute namespace="u ##local" processContents="skip"/>`), "", []string{`+<t:r u:k="1"/>`, `-<t:r k="1"/>`, `-<t:r xmlns:v="v" v:k="1"/>`}},
	})
}

// What simpleContent and complexContent may take as a base (src-ct,
// cos-ct-extends, derivation-ok-restriction).
func TestContentBaseRules(t *testing.T) {
	inline := `<simpleType>` + ruleSTRestr("xs:int", "") + `</simpleType>`
	simple := ruleCT("S", ruleSimpleExt("xs:string", ""))
	mixed := func(body string) string { return `<complexType name="M" mixed="true">` + body + `</complexType>` }
	mixedD := func(body string) string { return `<complexType name="D" mixed="true">` + body + `</complexType>` }
	group := `<group name="g">` + ruleChoice(ruleA+ruleBOpt) + `</group><group name="h">` + ruleChoice(ruleA+ruleB) + `</group>`
	root := `<element name="r" type="t:D"/>`
	runSchemaRules(t, []schemaRule{
		{"complex-of-simple-type", verBoth, ruleCT("D", ruleExt("xs:int", "")), "src-ct.1|cos-ct-extends.2.1", nil},
		{"complex-restricts-simple-content", verBoth, simple + ruleCT("D", ruleRestr("t:S", "")), "derivation-ok-restriction", nil},
		{"complex-extends-simple-content", verBoth, simple + ruleCT("D", ruleExt("t:S", ruleSeq(ruleA))), "cos-ct-extends", nil},
		{"simple-restricts-simple-type", verBoth, ruleCT("D", ruleSimpleRestr("xs:int", "")), "src-ct.2|ct-props-correct.2", nil},
		{"simple-of-element-only", verBoth, ruleCT("E", ruleSeq(ruleA)) + ruleCT("D", ruleSimpleExt("t:E", "")), "src-ct.2|cos-ct-extends.1.4.1", nil},
		{"simple-of-unknown", verBoth, ruleCT("D", ruleSimpleExt("t:Nope", "")), "!", nil},
		{"complex-of-unknown", verBoth, ruleCT("D", ruleExt("t:Nope", "")), "!", nil},

		// A mixed type whose particle is emptiable can become simple content.
		{"simple-of-mixed", verBoth, mixed(ruleSeq(ruleAOpt)) + ruleCT("D", ruleSimpleRestr("t:M", inline)) + root, "", []string{`+<t:r>1</t:r>`, `-<t:r>x</t:r>`}},
		{"simple-of-mixed-choice", verBoth, mixed(ruleChoice(ruleA+ruleBOpt)) + ruleCT("D", ruleSimpleRestr("t:M", inline)), "", nil},
		{"simple-of-mixed-group", verBoth, group + mixed(`<group ref="t:g"/>`) + ruleCT("D", ruleSimpleRestr("t:M", inline)), "", nil},
		{"simple-of-mixed-optional", verBoth, mixed(`<sequence minOccurs="0">`+ruleA+`</sequence>`) + ruleCT("D", ruleSimpleRestr("t:M", inline)), "", nil},
		{"simple-of-mixed-empty", verBoth, mixed(ruleSeq("")) + ruleCT("D", ruleSimpleRestr("t:M", inline)), "", nil},
		{"simple-of-mixed-required", verBoth, mixed(ruleSeq(ruleA)) + ruleCT("D", ruleSimpleRestr("t:M", inline)), "src-ct.2|derivation-ok-restriction.2.2.2", nil},
		{"simple-of-mixed-required-choice", verBoth, group + mixed(`<group ref="t:h"/>`) + ruleCT("D", ruleSimpleRestr("t:M", inline)), "src-ct.2|derivation-ok-restriction.2.2.2", nil},

		// xs:anySimpleType has no value space to restrict.
		{"simple-of-anySimpleType", verBoth, ruleCT("S", ruleSimpleExt("xs:anySimpleType", "")) + ruleCT("D", ruleSimpleRestr("t:S", `<maxLength value="3"/>`)), "src-ct.2|cos-st-restricts.1.1", nil},
		{"simple-of-anySimpleType-inline", verBoth, ruleCT("S", ruleSimpleExt("xs:anySimpleType", "")) + ruleCT("D", ruleSimpleRestr("t:S", inline)) + root, "", []string{`+<t:r>1</t:r>`, `-<t:r>x</t:r>`}},
		{"simple-inline-incorrect", verBoth, simple + ruleCT("D", ruleSimpleRestr("t:S", `<simpleType>`+ruleSTRestr("xs:int", `<length value="1"/>`)+`</simpleType>`)), "!", nil},
		{"simple-facet-incorrect", verBoth, simple + ruleCT("D", ruleSimpleRestr("t:S", `<totalDigits value="1"/>`)), "!", nil},
		{"simple-attribute-incorrect", verBoth, simple + ruleCT("D", ruleSimpleRestr("t:S", `<attribute ref="t:nope"/>`)), "!", nil},
		{"simple-assert-incorrect", ver11, simple + ruleCT("D", ruleSimpleRestr("t:S", `<assert test="("/>`)), "!", nil},
		{"simple-facet-after-attribute", verBoth, simple + ruleCT("D", ruleSimpleRestr("t:S", `<attribute name="k"/><maxLength value="3"/>`)), "!", nil},
		{"simple-neither", verBoth, ruleCT("D", `<simpleContent/>`), "!", nil},
		{"complex-neither", verBoth, ruleCT("D", `<complexContent/>`), "!", nil},
		{"complex-model-incorrect", verBoth, ruleCT("D", ruleExt("xs:anyType", ruleSeq(`<element ref="t:nope"/>`))), "!", nil},
		{"complex-model-inconsistent", verBoth, ruleCT("D", ruleRestr("xs:anyType", ruleSeq(ruleA+ruleB+`<element name="a" type="xs:int"/>`))), "!", nil},
		{"complex-attribute-incorrect", verBoth, ruleCT("D", ruleExt("xs:anyType", `<attribute ref="t:nope"/>`)), "!", nil},
		{"complex-assert-incorrect", ver11, ruleCT("D", ruleExt("xs:anyType", `<assert test="("/>`)), "!", nil},

		// Mixed and element-only content do not change into each other
		// (cos-ct-extends 1.4.3.2.2.1, derivation-ok-restriction 5.4.1.2).
		{"extension-mixed-of-element-only", verBoth, ruleCT("E", ruleSeq(ruleA)) + mixedD(ruleExt("t:E", ruleSeq(ruleB))), "cos-ct-extends", nil},
		{"extension-mixed-empty-of-element-only", verBoth, ruleCT("E", ruleSeq(ruleA)) + mixedD(ruleExt("t:E", "")), "cos-ct-extends", nil},
		{"extension-element-only-of-mixed", verBoth, mixed(ruleSeq(ruleA)) + ruleCT("D", ruleExt("t:M", ruleSeq(ruleB))), "cos-ct-extends", nil},
		{"extension-attribute-of-mixed", verBoth, mixed(ruleSeq(ruleA)) + ruleCT("D", ruleExt("t:M", `<attribute name="k"/>`)) + root, "", []string{`+<t:r k="1">x<a/>y</t:r>`}},
		{"restriction-mixed-of-element-only", verBoth, ruleCT("E", ruleSeq(ruleA)) + mixedD(ruleRestr("t:E", ruleSeq(ruleA))), "derivation-ok-restriction", nil},
		{"restriction-element-only-of-mixed", verBoth, mixed(ruleSeq(ruleA)) + ruleCT("D", ruleRestr("t:M", ruleSeq(ruleA))) + root, "", []string{`+<t:r><a/></t:r>`, `-<t:r>x<a/></t:r>`}},
		{"mixed-conflict", ver11, `<complexType name="D" mixed="true"><complexContent mixed="false"><extension base="xs:anyType"/></complexContent></complexType>`, "src-ct.5", nil},
	})
}

// Schema Component Constraint: All Group Limited (§3.8.6.2).
func TestAllLimitedRules(t *testing.T) {
	g := func(name, body string) string { return `<group name="` + name + `">` + body + `</group>` }
	base := ruleCT("B", ruleAll(ruleA))
	optional := ruleCT("B", `<all minOccurs="0">`+ruleA+`</all>`)
	mixedAll := `<complexType name="B" mixed="true">` + ruleAll(ruleA) + `</complexType>`
	mixedExt := func(body string) string {
		return strings.Replace(ruleExt("t:B", body), "<complexContent", `<complexContent mixed="true"`, 1)
	}
	root := `<element name="r" type="t:D"/>`
	runSchemaRules(t, []schemaRule{
		{"group-whole", verBoth, g("g", ruleAll(ruleA+ruleB)) + ruleRoot(`<group ref="t:g"/>`), "", []string{`+<t:r><b/><a/></t:r>`, `-<t:r><b/></t:r>`}},
		{"group-optional", verBoth, g("g", ruleAll(ruleA+ruleB)) + ruleRoot(`<group ref="t:g" minOccurs="0"/>`), "", []string{`+<t:r/>`, `-<t:r><b/></t:r>`}},
		{"group-repeated", verBoth, g("g", ruleAll(ruleA+ruleB)) + ruleRoot(`<group ref="t:g" maxOccurs="2"/>`), "cos-all-limited", nil},
		{"group-min-two", ver10, g("g", ruleAll(ruleA+ruleB)) + ruleRoot(`<group ref="t:g" minOccurs="2" maxOccurs="2"/>`), "cos-all-limited", nil},
		{"in-sequence", verBoth, g("g", ruleAll(ruleA+ruleB)) + ruleRoot(ruleSeq(`<group ref="t:g"/>`)), "cos-all-limited", nil},
		{"in-all", ver11, g("g", ruleAll(ruleA)) + ruleRoot(ruleAll(ruleB+`<group ref="t:g"/>`)), "", []string{`+<t:r><b/><a/></t:r>`, `+<t:r><a/><b/></t:r>`, `-<t:r><a/></t:r>`}},
		{"in-all-optional", ver11, g("g", ruleAll(ruleA)) + ruleRoot(ruleAll(ruleB+`<group ref="t:g" minOccurs="0"/>`)), "!", nil},
		{"sequence-in-all", ver11, g("g", ruleSeq(ruleA)) + ruleRoot(ruleAll(ruleB+`<group ref="t:g"/>`)), "cos-all-limited", nil},
		{"group-in-all-in-1.0", ver10, g("g", ruleAll(ruleA)) + ruleRoot(ruleAll(ruleB+`<group ref="t:g"/>`)), "!", nil},

		{"extends-all", ver10, base + ruleCT("D", ruleExt("t:B", ruleAll(ruleB))), "cos-all-limited", nil},
		{"extends-all-by-all", ver11, base + ruleCT("D", ruleExt("t:B", ruleAll(ruleB))) + root, "", []string{`+<t:r><b/><a/></t:r>`, `+<t:r><a/><b/></t:r>`, `-<t:r><a/></t:r>`}},
		{"extends-optional-all-by-all", ver11, optional + ruleCT("D", ruleExt("t:B", ruleAll(ruleB))), "cos-all-limited", nil},
		{"extends-optional-all-by-optional", ver11, optional + ruleCT("D", ruleExt("t:B", `<all minOccurs="0">`+ruleB+`</all>`)) + root, "", []string{`+<t:r/>`, `+<t:r><b/><a/></t:r>`, `-<t:r><a/></t:r>`}},
		{"extends-mixed-empty-by-all", verBoth, `<complexType name="B" mixed="true"/><complexType name="D">` + mixedExt(ruleAll(ruleB)) + `</complexType>`, "cos-all-limited", nil},
		{"extends-all-by-mixed-nothing", ver10, mixedAll + `<complexType name="D">` + mixedExt("") + `</complexType>`, "cos-all-limited", nil},
		{"extends-all-by-mixed-nothing-11", ver11, mixedAll + `<complexType name="D">` + mixedExt("") + `</complexType>`, "", nil},
		{"extends-mixed-all-by-nothing", verBoth, mixedAll + ruleCT("D", ruleExt("t:B", `<attribute name="k"/>`)), "", nil},
		{"extends-all-by-sequence", verBoth, base + ruleCT("D", ruleExt("t:B", ruleSeq(ruleB))), "cos-all-limited", nil},
		{"extends-sequence-by-all", verBoth, ruleCT("B", ruleSeq(ruleA)) + ruleCT("D", ruleExt("t:B", ruleAll(ruleB))), "cos-all-limited", nil},
		{"extends-all-by-attribute", verBoth, base + ruleCT("D", ruleExt("t:B", `<attribute name="k"/>`)) + root, "", []string{`+<t:r k="1"><a/></t:r>`}},
	})
}

// xs:openContent and xs:defaultOpenContent (Structures 1.1 §3.4.2.3.3,
// §3.4.6.2 and §3.4.6.3).
func TestOpenContentRules(t *testing.T) {
	open := func(mode, any string) string {
		return `<openContent mode="` + mode + `">` + any + `</openContent>`
	}
	inter, suffix := open("interleave", `<any processContents="lax"/>`), open("suffix", `<any processContents="lax"/>`)
	base := func(oc string) string { return ruleCT("B", oc+ruleSeq(ruleA)) }
	restr := func(body string) string {
		return ruleCT("D", ruleRestr("t:B", body)) + `<element name="r" type="t:D"/>`
	}
	ext := func(body string) string { return ruleCT("D", ruleExt("t:B", body)) + `<element name="r" type="t:D"/>` }
	runSchemaRules(t, []schemaRule{
		{"interleave", ver11, ruleRoot(inter + ruleSeq(ruleA+ruleB)), "", []string{`+<t:r><x/><a/><y/><b/><z/></t:r>`, `-<t:r><x/><a/></t:r>`}},
		{"suffix", ver11, ruleRoot(suffix + ruleSeq(ruleA+ruleB)), "", []string{`+<t:r><a/><b/><z/></t:r>`, `-<t:r><a/><z/><b/></t:r>`}},
		{"mode-default", ver11, ruleRoot(`<openContent><any/></openContent>` + ruleSeq(ruleA)), "", []string{`-cvc-assess-elt <t:r><x/><a/></t:r>`}},
		{"mode-without-any", ver11, ruleRoot(`<openContent mode="suffix"/>` + ruleSeq(ruleA)), "!", nil},
		{"mode-none", ver11, `<defaultOpenContent><any processContents="lax"/></defaultOpenContent>` + ruleRoot(`<openContent mode="none"/>`+ruleSeq(ruleA)), "", []string{`+<t:r><a/></t:r>`, `-<t:r><a/><x/></t:r>`}},
		{"mode-none-with-any", ver11, ruleRoot(open("none", `<any/>`) + ruleSeq(ruleA)), "!", nil},
		{"mode-unknown", ver11, ruleRoot(open("prefix", `<any/>`) + ruleSeq(ruleA)), "!", nil},
		{"any-incorrect", ver11, ruleRoot(open("suffix", `<any notQName="t:a u:"/>`) + ruleSeq(ruleA)), "!", nil},
		{"any-with-occurs", ver11, ruleRoot(open("suffix", `<any minOccurs="0"/>`) + ruleSeq(ruleA)), "!", nil},
		{"any-with-maxOccurs", ver11, ruleRoot(open("suffix", `<any maxOccurs="2"/>`) + ruleSeq(ruleA)), "!", nil},
		{"default", ver11, `<defaultOpenContent mode="suffix"><any processContents="lax"/></defaultOpenContent>` + ruleRoot(ruleSeq(ruleA)), "", []string{`+<t:r><a/><x/></t:r>`, `-<t:r><x/><a/></t:r>`}},
		{"default-incorrect", ver11, `<defaultOpenContent><any notQName="u:"/></defaultOpenContent>` + ruleRoot(ruleSeq(ruleA)), "!", nil},
		{"default-none", ver11, `<defaultOpenContent mode="none"/>` + ruleRoot(ruleSeq(ruleA)), "!", nil},
		{"default-late", ver11, ruleRoot(ruleSeq(ruleA)) + `<defaultOpenContent><any/></defaultOpenContent>`, "!", nil},
		// An empty content type takes the default only with appliesToEmpty.
		{"default-empty", ver11, `<defaultOpenContent><any processContents="lax"/></defaultOpenContent>` + ruleRoot(""), "", []string{`+<t:r/>`, `-<t:r><x/></t:r>`}},
		{"default-applies-to-empty", ver11, `<defaultOpenContent appliesToEmpty="true"><any processContents="lax"/></defaultOpenContent>` + ruleRoot(""), "", []string{`+<t:r/>`, `+<t:r><x/></t:r>`, `-<t:r>text</t:r>`}},

		{"restriction-drops", ver11, base(inter) + restr(ruleSeq(ruleA)), "", []string{`+<t:r><a/></t:r>`, `-<t:r><a/><x/></t:r>`}},
		{"restriction-adds", ver11, base("") + restr(suffix+ruleSeq(ruleA)), "!", nil},
		{"restriction-loosens", ver11, base(suffix) + restr(inter+ruleSeq(ruleA)), "!", nil},
		{"restriction-tightens", ver11, base(inter) + restr(suffix+ruleSeq(ruleA)), "", []string{`+<t:r><a/><x/></t:r>`, `-<t:r><x/><a/></t:r>`}},
		{"restriction-laxer", ver11, base(open("suffix", `<any processContents="strict"/>`)) + restr(suffix+ruleSeq(ruleA)), "!", nil},
		{"restriction-wider", ver11, base(open("suffix", `<any namespace="u" processContents="lax"/>`)) + restr(suffix+ruleSeq(ruleA)), "!", nil},
		{"restriction-narrower", ver11, base(suffix) + restr(open("suffix", `<any namespace="u" processContents="lax"/>`)+ruleSeq(ruleA)), "", []string{`+<t:r><a/><u:x/></t:r>`, `-<t:r><a/><x/></t:r>`}},
		{"restriction-of-anyType", ver11, ruleCT("D", ruleRestr("xs:anyType", suffix+ruleSeq(ruleA))) + `<element name="r" type="t:D"/>`, "", []string{`+<t:r><a/><x/></t:r>`}},
		{"restriction-empty", ver11, base(suffix) + restr(suffix+ruleSeq("")), "!", nil},
		// What the base's own wildcard admits may become open content.
		{"restriction-by-wildcard", ver11, ruleCT("B", ruleSeq(ruleA+`<any processContents="lax" minOccurs="0" maxOccurs="unbounded"/>`)) + restr(suffix+ruleSeq(ruleA)), "", []string{`+<t:r><a/><x/></t:r>`}},

		{"extension-inherits", ver11, base(suffix) + ext(ruleSeq(ruleB)), "", []string{`+<t:r><a/><b/><x/></t:r>`, `-<t:r><a/><x/><b/></t:r>`}},
		{"extension-adds", ver11, base("") + ext(suffix+ruleSeq(ruleB)), "", []string{`+<t:r><a/><b/><x/></t:r>`}},
		{"extension-narrows", ver11, base(inter) + ext(suffix+ruleSeq(ruleB)), "cos-ct-extends", nil},
		// The wildcards of base and extension are united.
		{"extension-unites", ver11, base(open("suffix", `<any namespace="u" processContents="lax"/>`)) + ext(open("suffix", `<any namespace="##local" processContents="lax"/>`)+ruleSeq(ruleB)), "", []string{`+<t:r><a/><b/><x/><u:x/></t:r>`, `-<t:r><a/><b/><t:x/></t:r>`}},
	})
}

// TestParticleRestriction10 covers Particle Valid (Restriction) of XSD 1.0
// (Structures 1.0 §3.9.6): what groups the clause calls pointless, and the table
// of the two kinds of particles.
func TestParticleRestriction10(t *testing.T) {
	ch := func(body string) string { return "<choice>" + body + "</choice>" }
	occ := func(o, group string) string { return strings.Replace(group, ">", " "+o+">", 1) }
	opt := func(name string) string { return `<element name="` + name + `" minOccurs="0"/>` }
	wild := `<any namespace="##other" processContents="lax"/>`
	subst := `<element name="h"/><element name="m" substitutionGroup="t:h"/><element name="n" substitutionGroup="t:h"/>`
	h, m, n := `<element ref="t:h"/>`, `<element ref="t:m"/>`, `<element ref="t:n"/>`
	many := `minOccurs="0" maxOccurs="unbounded"`
	ruleC := `<element name="c"/>`
	const no = "derivation-ok-restriction"
	var rules []schemaRule
	for _, r := range []struct {
		name, base, own string
		ok              bool
	}{
		{"same", ruleSeq(ruleA + ruleB), ruleSeq(ruleA + ruleB), true},
		{"optional-left-out", ruleSeq(ruleA + opt("b")), ruleSeq(ruleA), true},
		{"required-left-out", ruleSeq(ruleA + ruleB), ruleSeq(ruleA), false},
		{"other-order", ruleSeq(opt("a") + opt("b")), ruleSeq(opt("b") + opt("a")), false},
		{"wider-occurrence", ruleSeq(ruleA), ruleSeq(opt("a")), false},
		// Choices: branches may go, their order may not change.
		{"branch-left-out", ch(ruleA + ruleB + ruleC), ch(ruleA + ruleC), true},
		{"branches-turned", ch(ruleA + ruleB), ch(ruleB + ruleA), false},
		{"two-for-one-branch", ch(ruleA + ruleB), ch(ruleA + ruleA), false},
		// A choice of one member is that member.
		{"one-element-branch", ch(ruleA + ruleB), ch(ruleA), true},
		{"one-sequence-branch", ch(ruleSeq(opt("a")+opt("b")) + ruleSeq(opt("c")+opt("d"))), ch(ruleSeq(opt("a") + opt("b"))), false},
		{"one-sequence-branch-of-required", ch(ruleSeq(ruleA+ruleB) + ruleSeq(ruleC)), ch(ruleSeq(ruleA + ruleB)), false},
		{"one-repeated-branch", ch(occ(many, ruleSeq(ruleA+ruleB)) + ruleC), ch(occ(many, ruleSeq(ruleA+ruleB))), false},
		{"sequence-in-a-choice-that-is-not-once", ch(ruleSeq(ruleA+ruleB) + ruleC), occ(`maxOccurs="1" minOccurs="1"`, ch(ruleSeq(ruleA+ruleB)+ruleC)), true},
		{"choice-around", ruleSeq(ruleA + ruleSeq(ruleB+ruleC)), ruleSeq(ruleA + ch(ruleSeq(ruleB+ruleC))), true},
		{"choice-for-sequence", ruleSeq(opt("a") + opt("b")), ch(opt("a") + opt("b")), false},
		{"choice-left-alone", ruleSeq(ch(ruleA+ruleB) + opt("c")), ruleSeq(ch(ruleA + ruleB)), false},
		// Groups among their like, and empty ones.
		{"flat", ruleSeq(ruleSeq(ruleA+ruleB) + ruleC), ruleSeq(ruleA + ruleB + ruleC), true},
		{"nested", ruleSeq(ruleA + ruleB + ruleC), ruleSeq(ruleA + ruleSeq(ruleB+ruleC)), true},
		{"flat-choice", ch(ch(ruleA+ruleB) + ruleC), ch(ruleB + ruleC), true},
		{"empty-group", ruleSeq(ruleA), ruleSeq("<sequence/>" + ruleA), true},
		{"nothing", ruleSeq(opt("a")), ruleSeq(""), true},
		{"nothing-for-a-choice-with-an-empty-branch", ch("<sequence/>" + ruleA), ruleSeq(""), true},
		{"choice-with-an-empty-branch-left-out", ruleSeq(ch("<sequence/>"+ruleA) + ruleB), ruleSeq(ruleB), true},
		{"empty-branch-added", ruleSeq(ruleA + ruleB), ruleSeq(ch("<sequence/>"+ruleA) + ruleB), false},
		// A sequence for a choice: every member for a branch, their number within
		// the occurrence of the choice.
		{"unfolded", occ(`maxOccurs="3"`, ch(ruleA+ruleB)), ruleSeq(ruleB + ruleA), true},
		{"unfolded-too-often", ch(ruleA + ruleB), ruleSeq(ruleB + ruleA), false},
		{"unfolded-other", occ(many, ch(ruleA+ruleB)), ruleSeq(ruleA + ruleC), false},
		// An element for a group.
		{"element-for-sequence", ruleSeq(ruleA + opt("b")), ch(ruleA), true},
		{"element-for-repeated-choice", occ(many, ch(ruleA+ruleB)), ruleSeq(strings.Replace(ruleA, " ", " "+many+" ", 1)), true},
		{"element-for-choice-too-often", ch(ruleA + ruleB), ruleSeq(strings.Replace(ruleA, " ", ` maxOccurs="2" `, 1)), false},
		// All: the order stays, for a sequence it is free.
		{"all-left-out", ruleAll(ruleA + opt("b")), ruleAll(ruleA), true},
		{"all-turned", ruleAll(ruleA + ruleB), ruleAll(ruleB + ruleA), false},
		{"sequence-for-all", ruleAll(ruleA + ruleB + opt("c")), ruleSeq(ruleB + ruleA), true},
		{"sequence-for-all-twice", ruleAll(ruleA + ruleB), ruleSeq(ruleA + ruleA), false},
		{"choice-for-all", ruleAll(opt("a") + opt("b")), ch(ruleA + ruleB), false},
		// Wildcards.
		{"wildcard-for-element", ruleSeq(ruleA), ruleSeq(wild), false},
		{"element-of-its-own-namespace-for-other", ruleSeq(wild), ruleSeq(h), false},
		// A head stands for the choice of its group.
		{"member-for-head", ruleSeq(h), ruleSeq(m), true},
		{"members-for-head", ruleSeq(h), ch(m + n), true},
		{"head-for-member", ruleSeq(m), ruleSeq(h), false},
		{"members-in-a-choice-with-head", ch(ruleA + h), ch(m + n), true},
		{"members-beside-a-choice-with-head", occ(many, ch(h)), occ(many, ch(ch(m+n))), true},
	} {
		code := ""
		if !r.ok {
			code = no
		}
		s := subst + ruleCT("B", r.base) + ruleCT("R", `<complexContent><restriction base="t:B">`+r.own+`</restriction></complexContent>`)
		rules = append(rules, schemaRule{r.name, ver10, s, code, nil})
	}
	runSchemaRules(t, rules)
}

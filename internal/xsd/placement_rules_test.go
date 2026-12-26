package xsd

import (
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

func ruleCompile(t *testing.T, body string, v Version) *Schema {
	t.Helper()
	s, err := Compile([]string{ruleSchema("t", body)}, "", v)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func ruleTree(t *testing.T, doc string) *xmltree.Node {
	t.Helper()
	n, err := xmltree.ParseLenient11(ruleInstance(doc))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Validation of one attribute (XSLT 3.0 §25.4.1.2): strict wants a declaration,
// lax takes what there is.
func TestAttributeNodeRules(t *testing.T) {
	for _, v := range []Version{Version10, Version11} {
		s := ruleCompile(t, `<attribute name="a" type="xs:int"/><attribute name="d" type="xs:date"/><attribute name="n"/>`+ruleCT("C", "")+ruleST("S", ruleSTRestr("xs:int", ruleFacet("maxInclusive", "5"))), v)
		for _, tc := range []struct {
			attr        string
			typ         string
			strict, lax string // the code of the error
		}{
			{`t:a="1"`, "", "", ""}, {`t:a="x"`, "", "cvc-datatype-valid", "cvc-datatype-valid"}, {`t:n="x"`, "", "", ""},
			{`t:b="1"`, "", "cvc-assess-attr", ""}, {`b="1"`, "", "cvc-assess-attr", ""},
			{`b="5"`, "S", "", ""}, {`b="6"`, "S", "cvc-maxInclusive-valid", "cvc-maxInclusive-valid"}, {`b="5"`, "C", "cvc-attribute.2", "cvc-attribute.2"},
		} {
			for _, strict := range []bool{true, false} {
				a := xmltree.RootElement(ruleTree(t, `<e `+tc.attr+`/>`)).Attrs[0]
				opts, want := NodeValidateOptions{Strict: strict}, tc.lax
				if strict {
					want = tc.strict
				}
				if tc.typ != "" {
					opts.Type = &xmltree.SchemaTypeName{Namespace: "t", Local: tc.typ}
				}
				err := s.ValidateNode(a, opts)
				if (err == nil) != (want == "") || err != nil && errCode(err) != want {
					t.Errorf("%v %s as %q strict=%v: %v (%s), want %q", v, tc.attr, tc.typ, strict, err, errCode(err), want)
				}
			}
		}
		err := s.ValidateNode(xmltree.RootElement(ruleTree(t, `<e t:d="0000-01-01"/>`)).Attrs[0], NodeValidateOptions{Strict: true})
		if (err == nil) != (v == Version11) { // the year 0000 is new in 1.1
			t.Errorf("%v: %v", v, err)
		}
	}
}

// A constructed tree has the entities of its document, and its hints come where
// 1.0 wants them.
func TestElementNodeRules(t *testing.T) {
	s := ruleCompile(t, `<element name="e" type="xs:ENTITY"/><element name="any" type="xs:anyType"/>`, Version11)
	for name, valid := range map[string]bool{"pic": true, "none": false} {
		doc, err := xmltree.ParseLenient11(`<!DOCTYPE t:e [<!NOTATION n PUBLIC "p"><!ENTITY pic SYSTEM "p.gif" NDATA n>]><t:e xmlns:t="t">` + name + `</t:e>`)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ValidateNode(doc, NodeValidateOptions{Strict: true}); (err == nil) != valid {
			t.Errorf("entity %s: %v", name, err)
		}
	}
	late := `<t:any><u:a/><u:b xsi:schemaLocation="u nowhere.xsd"/></t:any>`
	for v, valid := range map[Version]bool{Version10: false, Version11: true} {
		if err := ruleCompile(t, `<element name="any" type="xs:anyType"/>`, v).ValidateNode(ruleTree(t, late), NodeValidateOptions{Strict: true}); (err == nil) != valid {
			t.Errorf("%v late hint: %v", v, err)
		}
	}
	// No declaration, but an xsi:type (cvc-assess-elt.1.2).
	for doc, code := range map[string]string{`<x xsi:type="xs:int">1</x>`: "", `<x xsi:type="xs:int">a</x>`: "cvc-datatype-valid", `<x xsi:type="t:nowhere"/>`: "cvc-elt.4.2"} {
		err := s.ValidateNode(ruleTree(t, doc), NodeValidateOptions{Strict: true})
		if (err == nil) != (code == "") || err != nil && errCode(err) != code {
			t.Errorf("%s: %v (%s)", doc, err, errCode(err))
		}
	}
}

// Absent attributes with a default or fixed value are added to the tree, typed
// (Structures §3.4.5.1), and with a prefix for their namespace.
func TestAddedAttributeRules(t *testing.T) {
	s := ruleCompile(t, `[attributeFormDefault='qualified']<element name="e"><complexType><attribute name="q" type="xs:int" default="1"/><attribute name="i" type="xs:IDREFS" fixed="x" form="unqualified"/>`+
		`<attribute name="l" type="t:L" default="1 2" form="unqualified"/><attribute name="u" type="t:U" default="2020-01-01" form="unqualified"/><attribute name="v" type="t:U" default="z" form="unqualified"/><attribute name="x" type="xs:ID" form="unqualified"/></complexType></element>`+
		ruleST("L", `<list itemType="xs:int"/>`)+ruleST("U", `<union memberTypes="xs:date"><simpleType><restriction base="xs:token"><enumeration value="z"/></restriction></simpleType></union>`), Version11)
	for _, tc := range []struct{ doc, prefix, ns string }{
		{`<t:e x="x"/>`, "t", "t"},
		{`<b:e xmlns:c="t" xmlns:a="t" xmlns:b="t" x="x"/>`, "a", "t"}, // the first in order, whatever the map says
		{`<e xmlns="t" x="x"/>`, "ns1", "t"},
		{`<e xmlns="t" xmlns:ns1="v" x="x"/>`, "ns2", "t"},
	} {
		for range 8 {
			doc, err := xmltree.ParseLenient11(tc.doc)
			if tc.prefix == "t" {
				doc, err = ruleTree(t, tc.doc), nil
			}
			if err != nil {
				t.Fatal(err)
			}
			e := xmltree.RootElement(doc)
			if err := s.ValidateNode(doc, NodeValidateOptions{Strict: true, Document: true}); err != nil {
				t.Fatalf("%s: %v", tc.doc, err)
			}
			got := map[string]*xmltree.Node{}
			for _, a := range e.Attrs {
				got[a.Local()] = a
			}
			if q := got["q"]; q == nil || q.Value != "1" || q.Space() != "t" || q.Prefix() != tc.prefix || e.InScopeNamespaces()[tc.prefix] != tc.ns {
				t.Fatalf("%s: q is %+v", tc.doc, q)
			}
			if xpath.AtomType(got["q"].TypeAnno()) != xpath.XSint || got["i"].IDKind() != xmltree.IDKindIDREFS || !got["l"].ListTyped() || xpath.AtomType(got["u"].TypeAnno()) != xpath.XSdate || xpath.AtomType(got["v"].TypeAnno()) != xpath.XStoken {
				t.Fatalf("%s: types %v %v %v %v %v", tc.doc, got["q"].TypeAnno(), got["i"].IDKind(), got["l"].ListTyped(), got["u"].TypeAnno(), got["v"].TypeAnno())
			}
		}
	}
}

// derives-from of XPath 3.1 §2.5.6: a union only where it is pure.
func TestTypeDerivationRules(t *testing.T) {
	union := func(name, members string) string { return ruleST(name, `<union memberTypes="`+members+`"/>`) }
	s := ruleCompile(t, union("U", "xs:int xs:date")+union("UU", "t:U xs:boolean")+ruleST("L", `<list itemType="xs:int"/>`)+union("UL", "t:L xs:date")+union("UUL", "t:UL xs:boolean")+
		ruleST("UR", ruleSTRestr("t:U", `<pattern value="\d"/>`))+ruleST("URR", ruleSTRestr("t:UR", ""))+union("UUR", "t:UR xs:boolean")+ruleST("I", ruleSTRestr("xs:int", ""))+
		ruleCT("C", ruleSimpleExt("t:I", ""))+`<element name="h"/><element name="m" substitutionGroup="t:h"/>`, Version11)
	for _, tc := range []struct {
		got, want string
		yes       bool
	}{
		{"xs int", "t U", true}, {"xs byte", "t U", true}, {"t I", "t U", true}, {"xs string", "t U", false}, {"xs int", "t UU", true}, {"xs boolean", "t UU", true}, {"t U", "t UU", true},
		{"t L", "t UL", false}, {"xs date", "t UL", false}, {"xs boolean", "t UUL", false}, {"xs int", "t UR", false}, {"xs int", "t URR", false}, {"xs boolean", "t UUR", false}, {"t UR", "t U", true},
		{"t C", "xs int", true}, {"t C", "t I", true}, {"t C", "xs anySimpleType", true}, {"t C", "xs anyType", true}, {"xs int", "xs decimal", true}, {"xs decimal", "xs int", false},
		{"t m", "t h", true}, {"t h", "t m", false}, {"t none", "t h", false}, {"t I", "t none", false}, {"xs NMTOKENS", "xs anySimpleType", true}, {"xs error", "xs int", false}, {"xs none", "xs int", false},
	} {
		name := func(q string) xmltree.SchemaTypeName {
			if q[:2] == "xs" {
				return xmltree.SchemaTypeName{Namespace: xsNS, Local: q[3:]}
			}
			return xmltree.SchemaTypeName{Namespace: "t", Local: q[2:]}
		}
		if got := s.DerivesFrom(name(tc.got), name(tc.want)); got != tc.yes {
			t.Errorf("%s from %s: %v", tc.got, tc.want, got)
		}
	}
}

// Casting to the types of a schema (XPath 3.1 §3.14.2, §3.14.3).
func TestSchemaCastRules(t *testing.T) {
	s := ruleCompile(t, ruleST("U", `<union memberTypes="t:I"><simpleType><restriction base="xs:token"><enumeration value="z"/></restriction></simpleType></union>`)+ruleST("I", ruleSTRestr("xs:int", ""))+
		ruleST("Any", `<union memberTypes="xs:int xs:anySimpleType"/>`)+ruleST("L", `<list itemType="t:U"/>`), Version10)
	n := func(l string) xmltree.SchemaTypeName { return xmltree.SchemaTypeName{Namespace: "t", Local: l} }
	if m, builtin, ok := s.UnionCastMember(n("U"), "1", nil); !ok || builtin || m != n("I") {
		t.Error("the member I", m, builtin, ok)
	}
	for _, v := range [][2]string{{"U", "z"}, {"None", "1"}} { // a member without a name, no type
		if m, _, ok := s.UnionCastMember(n(v[0]), v[1], nil); ok {
			t.Error(v, m)
		}
	}
	if prim, err := s.CastToSchemaType(n("Any"), "a b"); err != nil || prim != xpath.XSstring {
		t.Error("the member anySimpleType", prim, err)
	}
	if _, _, isList, err := s.CastToSchemaListType(n("None"), "1", nil); isList || err != nil {
		t.Error("no type", isList, err)
	}
	if _, _, isList, err := s.CastToSchemaListType(n("L"), "1 y", nil); !isList || err == nil {
		t.Error("an item that is not of the type", isList, err)
	}
}

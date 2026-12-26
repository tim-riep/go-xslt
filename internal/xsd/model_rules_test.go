package xsd

import (
	"encoding/xml"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// The component model describes the components of Structures §2.2 and §3.

func typeText(t TypeDefinitionView) string {
	switch t := t.(type) {
	case nil:
		return "none"
	case *SimpleTypeView:
		if t == nil {
			return "none"
		}
	}
	return strings.TrimPrefix(t.Name().Space, "http://www.w3.org/2001/") + ":" + t.Name().Local
}

func pointed[T any](p *T) string {
	if p == nil {
		return "-"
	}
	return fmt.Sprint(*p)
}

func facetText(f Facets) string {
	return fmt.Sprint("len ", pointed(f.Length), pointed(f.MinLength), pointed(f.MaxLength), " [", pointed(f.MinInclusive), pointed(f.MaxInclusive), "] (",
		pointed(f.MinExclusive), pointed(f.MaxExclusive), ") digits ", pointed(f.TotalDigits), pointed(f.FractionDigits), " ws ", f.WhiteSpace, " tz ", f.ExplicitTimezone)
}

// particleText writes a content model: "(" for a sequence, "|" for a choice,
// "&" for xs:all.
func particleText(p *ParticleView) string {
	if p == nil {
		return "none"
	}
	s := ""
	switch t := p.Term.(type) {
	case *ElementView:
		s = t.Name().Local
	case *WildcardView:
		s = "<" + t.Mode + strings.Join(t.Namespaces, ",") + " " + t.ProcessContents + ">"
	case *ModelGroupView:
		s = map[Compositor]string{CompositorSequence: "(", CompositorChoice: "|(", CompositorAll: "&("}[t.Compositor]
		for _, c := range t.Particles {
			s += " " + particleText(c)
		}
		s += " )"
	}
	if p.MinOccurs != 1 || p.MaxOccurs != 1 {
		s += fmt.Sprintf("{%d,%d}", p.MinOccurs, p.MaxOccurs)
	}
	return s
}

func ruleView(t *testing.T, body string, v Version) *SchemaView {
	t.Helper()
	s, err := Compile([]string{ruleSchema("t", body)}, "", v)
	if err != nil {
		t.Fatal(err)
	}
	return s.View()
}

func TestSimpleTypeViewRules(t *testing.T) {
	xs := func(l string) xml.Name { return xml.Name{Space: xsNS, Local: l} }
	v := ruleView(t, ruleST("Code", ruleSTRestr("xs:token", ruleFacet("length", "3")+ruleFacet("enumeration", "abc")+ruleFacet("enumeration", "abd")))+
		ruleST("One", ruleSTRestr("t:Code", ruleFacet("pattern", "abc")))+
		ruleST("Range", ruleSTRestr("xs:int", ruleFacet("minInclusive", "1")+ruleFacet("maxInclusive", "9")+ruleFacet("totalDigits", "3")))+
		ruleST("Open", ruleSTRestr("xs:decimal", ruleFacet("minExclusive", "1")+ruleFacet("maxExclusive", "9")+ruleFacet("fractionDigits", "2")))+
		ruleST("Len", ruleSTRestr("xs:string", ruleFacet("minLength", "1")+ruleFacet("maxLength", "9")+ruleFacet("whiteSpace", "replace")))+
		ruleST("L", `<list itemType="t:Range"/>`)+ruleST("U", `<union memberTypes="t:L xs:date"/>`)+
		ruleST("UR", ruleSTRestr("t:U", ruleFacet("enumeration", "1 2")))+ruleST("Tz", ruleSTRestr("xs:dateTime", `<explicitTimezone value="required"/>`)), Version11)
	for _, tc := range []struct {
		name, base, item, members string
		variety                   Variety
		builtin, facets, enum     string
	}{
		{"t Code", "none", "none", "[]", VarietyAtomic, "token", "len 3-- [--] (--) digits -- ws collapse tz ", "[abc abd]"},
		{"t One", "t:Code", "none", "[]", VarietyAtomic, "token", "len 3-- [--] (--) digits -- ws collapse tz ", "[abc abd]"},
		{"t Range", "none", "none", "[]", VarietyAtomic, "int", "len --- [19] (--) digits 3- ws collapse tz ", "[]"},
		{"t Open", "none", "none", "[]", VarietyAtomic, "decimal", "len --- [--] (19) digits -2 ws collapse tz ", "[]"},
		{"t Len", "none", "none", "[]", VarietyAtomic, "string", "len -19 [--] (--) digits -- ws replace tz ", "[]"},
		{"t L", "none", "t:Range", "[]", VarietyList, "int", "len --- [--] (--) digits -- ws collapse tz ", "[]"},
		{"t U", "none", "none", "[t:L XMLSchema:date]", VarietyUnion, "anySimpleType", "len --- [--] (--) digits -- ws  tz ", "[]"},
		{"t UR", "t:U", "none", "[t:L XMLSchema:date]", VarietyUnion, "anySimpleType", "len --- [--] (--) digits -- ws  tz ", "[1 2]"},
		{"t Tz", "none", "none", "[]", VarietyAtomic, "dateTime", "len --- [--] (--) digits -- ws collapse tz required", "[]"},
		{xsNS + " int", "none", "none", "[]", VarietyAtomic, "int", "len --- [--] (--) digits -- ws collapse tz ", "[]"},
		{xsNS + " anySimpleType", "none", "none", "[]", VarietyAtomic, "anySimpleType", "len --- [--] (--) digits -- ws preserve tz ", "[]"},
		{xsNS + " NMTOKENS", "none", "XMLSchema:NMTOKEN", "[]", VarietyList, "NMTOKEN", "len -1- [--] (--) digits -- ws collapse tz ", "[]"},
	} {
		ns, local, _ := strings.Cut(tc.name, " ")
		st, ok := v.Type(xml.Name{Space: ns, Local: local}).(*SimpleTypeView)
		if !ok {
			t.Errorf("%s: no simple type", tc.name)
			continue
		}
		var members []string
		for _, m := range st.MemberTypes() {
			members = append(members, typeText(m))
		}
		facets := st.Facets()
		if st.Variety() == VarietyUnion {
			facets.WhiteSpace = "" // the members' own (Datatypes §4.3.6)
		}
		got := []string{typeText(st.Base()), typeText(st.ItemType()), fmt.Sprint(members), string(st.Variety()), facetText(facets), fmt.Sprint(st.Enumeration())}
		want := []string{tc.base, tc.item, tc.members, string(tc.variety), tc.facets, tc.enum}
		if !reflect.DeepEqual(got, want) || st.BuiltinBase() != xs(tc.builtin) || !st.IsSimple() || st.Name() != (xml.Name{Space: ns, Local: local}) {
			t.Errorf("%s:\n got %q, on %v\nwant %q, on %s", tc.name, got, st.BuiltinBase(), want, tc.builtin)
		}
	}
	for _, n := range []xml.Name{xs("nonesuch"), {Space: "t", Local: "nonesuch"}, {Local: "int"}, xs("untypedAtomic")} {
		if got := v.Type(n); got != nil {
			t.Errorf("%v: %v", n, got)
		}
	}
	// What only 1.1 has is no type of 1.0.
	for name, in10 := range map[string]bool{"dateTimeStamp": false, "dayTimeDuration": false, "error": false, "duration": true, "IDREFS": true} {
		if got := ruleView(t, "", Version10).Type(xs(name)); (got != nil) != in10 {
			t.Errorf("1.0 %s: %v", name, got)
		}
		if got := v.Type(xs(name)); got == nil {
			t.Errorf("1.1 %s: none", name)
		}
	}
}

func TestComplexTypeViewRules(t *testing.T) {
	v := ruleView(t, ruleCT("Empty", "")+ruleCT("Base", ruleSeq(ruleA)+`<attribute name="p" type="xs:int" default="1"/><attribute name="q" use="required"/><attribute ref="t:g"/><anyAttribute namespace="##other" processContents="lax"/>`)+
		`<complexType name="Ext" abstract="true">`+ruleExt("t:Base", ruleChoice(ruleB+`<any namespace="##targetNamespace u" processContents="skip" minOccurs="0" maxOccurs="unbounded"/>`)+"")+`</complexType>`+
		ruleCT("Restr", ruleRestr("t:Base", ruleSeq(ruleA)+`<attribute name="p" use="prohibited"/><attribute name="q" fixed="x" use="required"/>`))+
		`<complexType name="Mixed" mixed="true"><all><element name="a"/><element name="b" minOccurs="0"/></all></complexType>`+
		ruleCT("Many", `<sequence minOccurs="0" maxOccurs="2">`+ruleA+`</sequence>`)+
		ruleCT("Simple", ruleSimpleExt("xs:int", `<attribute name="u"/>`))+ruleCT("SimpleR", ruleSimpleRestr("t:Simple", ruleFacet("maxInclusive", "9")))+ruleCT("SimpleE", ruleSimpleExt("t:SimpleR", ""))+
		`<attribute name="g" type="xs:date" fixed="2020-01-01"/><attribute name="h" default="x"/><element name="e"/>`, Version10)
	for _, tc := range []struct {
		name, base, derivation string
		kind                   ContentKind
		builtin, model         string
		outer                  int
		attrs, wild            string
	}{
		{"Empty", "none", "", ContentEmpty, "anyType", "none", 0, "", "none"},
		{"Base", "none", "", ContentElementOnly, "anyType", "( a )", 1, "p optional int default=1; q required anySimpleType; g optional date fixed=2020-01-01; ", "other lax"},
		{"Ext", "t:Base", "extension", ContentElementOnly, "anyType", "( ( a ) |( b <listt,u skip>{0,-1} ) )", 2, "p optional int default=1; q required anySimpleType; g optional date fixed=2020-01-01; ", "other lax"},
		{"Restr", "t:Base", "restriction", ContentElementOnly, "anyType", "( a )", 1, "g optional date fixed=2020-01-01; q required anySimpleType fixed=x; ", "none"},
		{"Mixed", "none", "", ContentMixed, "anyType", "&( a b{0,1} )", 2, "", "none"},
		{"Many", "none", "", ContentElementOnly, "anyType", "( a ){0,2}", 1, "", "none"},
		{"Simple", "XMLSchema:int", "extension", ContentSimple, "int", "none", 0, "u optional anySimpleType; ", "none"},
		{"SimpleR", "t:Simple", "restriction", ContentSimple, "int", "none", 0, "u optional anySimpleType; ", "none"},
		{"SimpleE", "t:SimpleR", "extension", ContentSimple, "int", "none", 0, "u optional anySimpleType; ", "none"},
	} {
		ct, ok := v.Type(xml.Name{Space: "t", Local: tc.name}).(*ComplexTypeView)
		if !ok {
			t.Errorf("%s: no complex type", tc.name)
			continue
		}
		attrs, wild := "", "none"
		for _, a := range ct.Attributes() {
			if a.Use == UseProhibited {
				continue
			}
			attrs += a.Name.Local + " " + string(a.Use) + " " + a.Type.BuiltinBase().Local
			if a.HasDefault {
				attrs += " default=" + a.Default
			}
			if a.HasFixed {
				attrs += " fixed=" + a.Fixed
			}
			attrs += "; "
		}
		if w := ct.AttributeWildcard(); w != nil {
			wild = w.Mode + " " + w.ProcessContents
		}
		got := []string{typeText(ct.Base()), ct.Derivation(), string(ct.ContentKind()), ct.BuiltinBase().Local, particleText(ct.ContentModel()), fmt.Sprint(len(ct.ContentParticles())), attrs, wild}
		want := []string{tc.base, tc.derivation, string(tc.kind), tc.builtin, tc.model, fmt.Sprint(tc.outer), tc.attrs, tc.wild}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, want)
		}
		if ct.IsSimple() || ct.Abstract() != (tc.name == "Ext") || ct.Mixed() != (tc.name == "Mixed") {
			t.Errorf("%s: simple %v abstract %v mixed %v", tc.name, ct.IsSimple(), ct.Abstract(), ct.Mixed())
		}
	}
	// xs:anyType (§3.4.7) is what an element without a type has.
	e := v.Element(xml.Name{Space: "t", Local: "e"})
	any := e.Type().(*ComplexTypeView)
	if named := ruleView(t, ruleCT("R", ruleRestr("xs:anyType", "")), Version10); named.Type(xml.Name{Space: "t", Local: "R"}).(*ComplexTypeView).Base() != named.Type(xml.Name{Space: xsNS, Local: "anyType"}) {
		t.Error("two views of anyType")
	}
	if any != v.Type(xml.Name{Space: xsNS, Local: "anyType"}) || any.ContentKind() != ContentMixed || particleText(any.ContentModel()) != "( <any lax>{0,-1} )" ||
		any.AttributeWildcard() == nil || any.Base() != nil || any.Name().Local != "anyType" {
		t.Errorf("anyType: %+v %s", any, particleText(any.ContentModel()))
	}
	if v.Element(xml.Name{Local: "e"}) != nil {
		t.Error("an element in no namespace")
	}
	var globals []string
	for _, a := range v.GlobalAttributes() {
		if a.Name().Space == xsiNS {
			continue // in every schema (§3.2.7)
		}
		d, hasD := a.Default()
		f, hasF := a.Fixed()
		globals = append(globals, fmt.Sprint(a.Name().Local, " ", a.Type().Name().Local, " ", d, hasD, " ", f, hasF))
	}
	if want := []string{"g date false 2020-01-01true", "h anySimpleType xtrue false"}; !reflect.DeepEqual(globals, want) {
		t.Errorf("attributes %q", globals)
	}
}

func TestElementViewRules(t *testing.T) {
	v := ruleView(t, `<element name="h" abstract="true" type="xs:string"/><element name="m2" substitutionGroup="t:h t:o" default="d"/><element name="m1" substitutionGroup="t:m2" fixed="f" nillable="false"/>`+
		`<element name="o" type="xs:string" nillable="true"/><element name="m3" substitutionGroup="t:m1 t:h"/>`, Version11)
	at := func(l string) xml.Name { return xml.Name{Space: "t", Local: l} }
	members := func(l string) (out []string) {
		for _, m := range v.SubstitutionMembers(at(l)) {
			out = append(out, m.Name().Local)
		}
		return
	}
	for head, want := range map[string][]string{"h": {"m1", "m2", "m3"}, "o": {"m1", "m2", "m3"}, "m1": {"m3"}, "m3": nil} {
		if got := members(head); !reflect.DeepEqual(got, want) {
			t.Errorf("members of %s: %v", head, got)
		}
	}
	h, m2, m1, o := v.Element(at("h")), v.Element(at("m2")), v.Element(at("m1")), v.Element(at("o"))
	if !h.Abstract() || m1.Abstract() || !o.Nillable() || h.Nillable() || !reflect.DeepEqual(m2.SubstitutionGroups(), []xml.Name{at("h"), at("o")}) || typeText(m1.Type()) != "XMLSchema:string" {
		t.Error("properties", h.Abstract(), o.Nillable(), m2.SubstitutionGroups(), typeText(m1.Type()))
	}
	if d, ok := m2.Default(); d != "d" || !ok {
		t.Error("default", d, ok)
	}
	if f, ok := m1.Fixed(); f != "f" || !ok {
		t.Error("fixed", f, ok)
	}
	if _, ok := m1.Default(); ok {
		t.Error("a default")
	}
}

// Terms of the exported interface are the three kinds of §2.2.3.
var _ = []TermView{&ElementView{}, &ModelGroupView{}, &WildcardView{}}

package xsd

import (
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// At most one attribute of type ID in XSD 1.0, whichever of them a wildcard
// admits (Structures 1.0 §3.4.4, Complex Type Definition Validation Rules 5.1).
func TestSeveralIDAttributesRules(t *testing.T) {
	schema := `<attribute name="g" type="xs:ID"/><attribute name="h" type="xs:ID"/><element name="r"><complexType><attribute name="i" type="xs:ID"/><anyAttribute namespace="##targetNamespace"/></complexType></element>`
	runSchemaRules(t, []schemaRule{
		{"one", ver10, schema, "", []string{`+<t:r i="a"/>`, `+<t:r t:g="a"/>`, `-<t:r t:g="a" i="b"/>`, `-<t:r i="b" t:g="a"/>`, `-<t:r t:h="b" t:g="a"/>`}},
		{"several", ver11, schema, "", []string{`+<t:r t:g="a" i="b" t:h="c"/>`, `+<t:r t:g="a" i="a"/>`}},
	})
}

// A choice none of whose branches starts with the next child is passed over
// when a branch can be empty, and only then (§3.8.4).
func TestEmptyBranchRules(t *testing.T) {
	c := `<element name="c"/>`
	docs := []string{`+<t:r><a/><c/></t:r>`, `+<t:r><b/><c/></t:r>`, `-<t:r><a/><b/><c/></t:r>`, `-<t:r/>`}
	runSchemaRules(t, []schemaRule{
		{"optional-member", verBoth, ruleRoot(ruleSeq(ruleChoice(ruleAOpt+ruleB) + c)), "", append(docs, `+<t:r><c/></t:r>`)},
		{"nullable-group", verBoth, ruleRoot(ruleSeq(ruleChoice(ruleB+ruleSeq(ruleAOpt)) + c)), "", append(docs, `+<t:r><c/></t:r>`)},
		{"none", verBoth, ruleRoot(ruleSeq(ruleChoice(ruleA+ruleB) + c)), "", append(docs, `-<t:r><c/></t:r>`)},
		{"nullable-repeated", verBoth, ruleRoot(ruleSeq(`<sequence minOccurs="3" maxOccurs="4">` + ruleAOpt + `</sequence>` + c)), "", []string{`+<t:r><c/></t:r>`, `+<t:r><a/><a/><a/><a/><c/></t:r>`, `-<t:r><a/><a/><a/><a/><a/><c/></t:r>`}},
	})
}

// Enumerations long enough to be indexed find a value by value, whatever its
// type (Datatypes §4.3.5).
func TestLongEnumerationRules(t *testing.T) {
	enum := func(typ string, values ...string) string {
		s := strings.Repeat(ruleFacet("enumeration", values[0]), enumIndexMin)
		for _, v := range values {
			s += ruleFacet("enumeration", v)
		}
		return ruleST("S", ruleSTRestr(typ, s)) + `<element name="r" type="t:S"/>`
	}
	var rules []schemaRule
	for _, tc := range []struct {
		typ    string
		values []string
		in     []string
		out    []string
	}{
		{"xs:double", []string{"9", "NaN", "INF", "1e2"}, []string{"9.0", "NaN", "INF", "100"}, []string{"-INF", "101"}},
		{"xs:float", []string{"9", "NaN", "0.1"}, []string{"9e0", "NaN", "0.10"}, []string{"0.2"}},
		{"xs:duration", []string{"P9Y", "P1M"}, []string{"P108M", "P0Y1M"}, []string{"P30D", "P2M"}},
		{"xs:hexBinary", []string{"99", "ab"}, []string{"AB", "99"}, []string{"AC"}},
		{"xs:base64Binary", []string{"YWI=", "YWJj"}, []string{"YW Jj"}, []string{"YWJk"}},
		{"xs:gYear", []string{"2009", "2010Z"}, []string{"2010+00:00", "2009"}, []string{"2010", "2009Z"}},
	} {
		var docs []string
		for _, v := range tc.in {
			docs = append(docs, "+<t:r>"+v+"</t:r>")
		}
		for _, v := range tc.out {
			docs = append(docs, "-<t:r>"+v+"</t:r>")
		}
		rules = append(rules, schemaRule{tc.typ[3:], verBoth, enum(tc.typ, tc.values...), "", docs})
	}
	runSchemaRules(t, rules)
}

// The types a processor has are those of its version (Structures 1.1 §4.2.2);
// a declaration names no type that is not there, wherever it does.
func TestMoreDefinitionRules(t *testing.T) {
	avail := func(attr, name string) string {
		return `[xmlns:vc='http://www.w3.org/2007/XMLSchema-versioning']<element name="r"/><element name="r" vc:` + attr + `="` + name + `"/>`
	}
	runSchemaRules(t, []schemaRule{
		{"error-available", ver11, avail("typeAvailable", "xs:error"), "!", nil},
		{"error-unavailable", ver11, avail("typeUnavailable", "xs:error"), "", []string{`+<t:r/>`}},
		{"alternative-type", ver11, `<element name="r" type="xs:int"><alternative test="@a" type="t:none"/></element>`, "!", nil},
		{"alternative-names-element", ver11, `<element name="r"><alternative test="@a" type="t:r"/></element>`, "!", nil},
	})
}

// A set of schema documents fails as a whole if one of them does, and hints of
// an instance name documents of the set without adding to it (§4.3.2).
func TestDocumentSetRules(t *testing.T) {
	good := ruleSchema("t", `<element name="r"/>`)
	bad := ruleSchema("u", `<include schemaLocation="b.xsd"/>`)
	dir := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("b.xsd", ruleSchema("v", `<element name="x"/>`))
	if _, err := Compile([]string{good, bad}, dir, Version10); err == nil || errors.Is(err, ErrUnsupported) {
		t.Errorf("the second document includes another namespace: %v", err)
	}

	// The same text under another name declares nothing twice.
	write("i.xsd", ruleSchema("t", `<element name="i" type="xs:int"/>`))
	write("copy.xsd", ruleSchema("t", `<element name="i" type="xs:int"/>`))
	s, err := Compile([]string{ruleSchema("t", `<include schemaLocation="i.xsd"/><element name="r"><complexType><sequence><element ref="t:i"/></sequence></complexType></element>`)}, dir, Version11)
	if err != nil {
		t.Fatal(err)
	}
	for text, valid := range map[string]bool{"1": true, "x": false} {
		for _, hint := range []string{"i.xsd", "copy.xsd"} {
			res, err := s.Validate(`<t:r xmlns:t="t" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:schemaLocation="t ` + hint + `"><t:i>` + text + `</t:i></t:r>`)
			if err != nil || res.Valid != valid {
				t.Errorf("%s with a hint to %s: %+v %v", text, hint, res, err)
			}
		}
	}
}

// The members of a substitution group are listed by namespace, then name.
func TestMembersOfTwoNamespacesRules(t *testing.T) {
	dir, main := ruleFiles(t, []string{"a.xsd", `<import namespace="u" schemaLocation="u.xsd"/><element name="h"/><element name="z" substitutionGroup="t:h"/>`,
		"u:u.xsd", `<import namespace="t" schemaLocation="a.xsd"/><element name="b" xmlns:t="t" substitutionGroup="t:h"/><element name="a" xmlns:t="t" substitutionGroup="t:h"/>`})
	s, err := Compile([]string{main}, dir, Version10)
	if err != nil {
		t.Fatal(err)
	}
	var got []xml.Name
	for _, m := range s.View().SubstitutionMembers(xml.Name{Space: "t", Local: "h"}) {
		got = append(got, m.Name())
	}
	if want := []xml.Name{{Space: "t", Local: "z"}, {Space: "u", Local: "a"}, {Space: "u", Local: "b"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

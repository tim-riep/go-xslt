package xsd

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// One defect does not hide another one: Validate reports each at its place.
func TestEveryDefectIsReported(t *testing.T) {
	const schema = `<element name="r"><complexType><sequence>
<element name="i" minOccurs="0" maxOccurs="unbounded"><complexType><sequence><element name="n" type="xs:int" minOccurs="0"/></sequence><attribute name="k"/><attribute name="to"/><attribute name="q" type="xs:int"/><attribute name="f" fixed="1"/></complexType></element>
<element name="s" type="xs:int" minOccurs="0" maxOccurs="9"/>
</sequence></complexType>
<key name="key"><selector xpath="i"/><field xpath="@k"/></key>
<unique name="n"><selector xpath="i"/><field xpath="n"/></unique>
<keyref name="ref" refer="t:key"><selector xpath="i"/><field xpath="@to"/></keyref></element>`
	for _, c := range []struct {
		name, instance string
		want           []string // line and code
	}{
		{"valid", "<t:r><i k='a' to='b'/><i k='b'/></t:r>", nil},
		{"identity constraints, and the content", "<t:r>\n<i k='a'/>\n<i k='a'/>\n<i/>\n<i k='a' to='z'/>\n<i k='b' to='y'><n>x</n></i>\n</t:r>", []string{
			"3 cvc-identity-constraint.4.1", "4 cvc-identity-constraint.4.2.1", "5 cvc-identity-constraint.4.1",
			"5 cvc-identity-constraint.4.3", "6 cvc-datatype-valid", "6 cvc-identity-constraint.4.3"}},
		{"text where none may be, and the children", "<t:r>text\n<i k='a' to='z'><n>x</n></i>\n</t:r>", []string{
			"1 cvc-complex-type.2.3", "2 cvc-datatype-valid", "2 cvc-identity-constraint.4.3"}},
		{"an attribute on a simple type, and its value", "<t:r>\n<s a='1' b='2'>x</s></t:r>", []string{
			"2 cvc-type.3.1.1", "2 cvc-type.3.1.1", "2 cvc-datatype-valid"}},
		{"attributes", "<t:r><i k='a' x='1' q='x' f='2' y='1'/></t:r>", []string{
			"1 cvc-complex-type.3.2.2", "1 cvc-complex-type.3.2.2", "1 cvc-datatype-valid", "1 cvc-attribute.4"}},
		{"unique", "<t:r><i k='a'><n>1</n></i>\n<i k='b'><n>01</n></i>\n<i k='c'><n>1</n></i></t:r>", []string{
			"2 cvc-identity-constraint.4.1", "3 cvc-identity-constraint.4.1"}},
	} {
		for _, v := range []Version{Version10, Version11} {
			s, err := Compile([]string{ruleSchema("t", schema)}, "", v)
			if err != nil {
				t.Fatal(err)
			}
			res, err := s.ValidateOpts(ruleInstance(c.instance), "", 0)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, e := range res.Errors {
				got = append(got, fmt.Sprint(e.Line, " ", e.Code))
			}
			slices.Sort(got)
			want := slices.Sorted(slices.Values(c.want))
			if !slices.Equal(got, want) {
				t.Errorf("%s: %q, want %q", c.name, got, want)
			}
		}
	}
	// What a wildcard takes is assessed although the content is wrong elsewhere.
	w, err := Compile([]string{ruleSchema("t", ruleRoot(ruleSeq(`<element name="a"/><any processContents="lax"/>`))+`<element name="n" type="xs:int"/>`)}, "", Version10)
	if err != nil {
		t.Fatal(err)
	}
	if res, _ := w.ValidateOpts(ruleInstance("<t:r><t:n>x</t:n></t:r>"), "", 0); len(res.Errors) != 2 || res.Errors[1].Code != "cvc-datatype-valid" {
		t.Errorf("%v", res.Errors)
	}
	// The message has the values.
	s, err := Compile([]string{ruleSchema("t", schema)}, "", Version10)
	if err != nil {
		t.Fatal(err)
	}
	res, _ := s.ValidateOpts(ruleInstance("<t:r><i k='a'/><i k='a' to='x&amp;y'/></t:r>"), "", 0)
	if len(res.Errors) != 2 || !strings.HasSuffix(res.Errors[0].Message, `: "a"`) || !strings.HasSuffix(res.Errors[1].Message, `: "x&y"`) {
		t.Errorf("%v", res.Errors)
	}
}

// A message has what is needed to put the document right.
func TestInstanceMessages(t *testing.T) {
	const schema = `<element name="r"><complexType><sequence>
<element name="colour" minOccurs="0" maxOccurs="9"><simpleType><restriction base="xs:string"><enumeration value="red"/><enumeration value="green"/></restriction></simpleType></element>
<element name="code" minOccurs="0"><simpleType><restriction base="xs:string"><pattern value="[A-Z]{2}$"/><pattern value="\d\\"/></restriction></simpleType></element>
<element name="id" minOccurs="0"><simpleType><restriction base="xs:string"><minLength value="3"/></restriction></simpleType></element>
<element ref="t:other" minOccurs="0"/>
<element name="day" minOccurs="0"><simpleType><restriction base="xs:string"><enumeration value="Monday"/><enumeration value="Tuesday"/><enumeration value="Wednesday"/><enumeration value="Thursday"/><enumeration value="Friday"/><enumeration value="Saturday"/><enumeration value="Sunday"/><enumeration value="Weekday"/><enumeration value="Holiday"/></restriction></simpleType></element>
</sequence><attribute name="amount" type="xs:decimal"/><attribute name="lang"/></complexType></element><element name="other"/>`
	for _, v := range []Version{Version10, Version11} {
		s, err := Compile([]string{ruleSchema("t", schema)}, "", v)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range [][2]string{
			{`<t:r><colour>blue</colour></t:r>`, `value "blue" is not in the enumeration ("red", "green")`},
			{`<t:r><day>Wensday</day></t:r>`, `value "Wensday" is not in the enumeration (did you mean "Wednesday"?)`},
			{`<t:r><day>x</day></t:r>`, `value "x" is not in the enumeration`},
			{`<t:r><code>ab</code></t:r>`, `value "ab" does not match the required pattern [A-Z]{2}$ or \d\\`},
			{`<t:r><id>ab</id></t:r>`, `length 2 < 3: "ab"`},
			{`<t:r><color>red</color></t:r>`, `element color is not allowed in t:r (did you mean "colour"?)`},
			{`<t:r><t:colour>red</t:colour></t:r>`, `element t:colour is not allowed in t:r (the schema has it in no namespace)`},
			{`<t:r><other/></t:r>`, `element other is not allowed in t:r (the schema has it in the namespace "t")`},
			{`<t:r amount="1,5"/>`, `attribute amount: "1,5" is not a valid xs:decimal`},
			{`<t:r ammount="1"/>`, `attribute ammount is not allowed (did you mean "amount"?)`},
			{`<t:r xml:lang="de"/>`, `attribute {http://www.w3.org/XML/1998/namespace}lang is not allowed (the schema has it in no namespace)`},
			{`<t:r t:zz="1"/>`, `attribute {t}zz is not allowed`},
			{`<r/>`, `element r is not declared (the schema has it in the namespace "t")`},
			{`<t:othr/>`, `element {t}othr is not declared (did you mean "other"?)`},
		} {
			res, err := s.ValidateOpts(ruleInstance(c[0]), "", 0)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Errors) != 1 || res.Errors[0].Message != c[1] {
				t.Errorf("%s: %q, want %q", c[0], res.Errors, c[1])
			}
		}
	}
}

// An element whose type alternative is xs:error is reported as that, whatever
// attributes and content it has.
func TestErrorTypeMessage(t *testing.T) {
	s, err := Compile([]string{ruleSchema("t", `<element name="r"><complexType><sequence><element name="i" maxOccurs="9"><complexType><attribute name="bad"/></complexType><alternative test="@bad" type="xs:error"/></element></sequence></complexType></element>`)}, "", Version11)
	if err != nil {
		t.Fatal(err)
	}
	for _, doc := range []string{`<t:r><i/><i bad="1"/></t:r>`, `<t:r><i/><i bad="1">x<y/></i></t:r>`} {
		res, err := s.ValidateOpts(ruleInstance(doc), "", 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Errors) != 1 || !strings.Contains(res.Errors[0].Message, "element i must not occur like this: its type is xs:error") {
			t.Errorf("%s: %v", doc, res.Errors)
		}
	}
}

func TestEmptyChoiceMessage(t *testing.T) {
	for _, v := range []Version{Version10, Version11} {
		s, err := Compile([]string{ruleSchema("t", `<element name="r"><complexType><choice/></complexType></element><element name="q"><complexType><choice minOccurs="0"/></complexType></element><element name="w"><complexType><sequence><any processContents="lax"/></sequence></complexType></element>`)}, "", v)
		if err != nil {
			t.Fatal(err)
		}
		res, err := s.ValidateOpts(ruleInstance(`<t:r/>`), "", 0)
		if err != nil || len(res.Errors) != 1 || !strings.Contains(res.Errors[0].Message, "an xs:choice that has none") {
			t.Errorf("%v: %v %v", v, res, err)
		}
		if res, err = s.ValidateOpts(ruleInstance(`<t:q/>`), "", 0); err != nil || !res.Valid {
			t.Errorf("%v, optional: %v %v", v, res, err)
		}
		if res, err = s.ValidateOpts(ruleInstance(`<t:w/>`), "", 0); err != nil || res.Valid || strings.Contains(res.Errors[0].Message, "never") {
			t.Errorf("%v, any element: %v %v", v, res, err)
		}
	}
}

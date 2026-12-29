package xsd

import (
	"fmt"
	"testing"
)

// TestTestsHaveABooleanValue: the test of an assertion or of a type alternative is
// taken by its effective boolean value, and one that has none (XPath 3.1 §2.4.3:
// several atomic values, a date) is an error, which is as good as false (Structures
// 1.1 §3.13.4.1, §3.12.4; Datatypes 1.1 §4.3.13.3).
func TestTestsHaveABooleanValue(t *testing.T) {
	const schema = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="r"><xs:complexType><xs:choice>
<xs:element name="c"><xs:complexType><xs:assert test="%[1]s"/></xs:complexType></xs:element>
<xs:element name="s"><xs:simpleType><xs:restriction base="xs:string"><xs:assertion test="%[1]s"/></xs:restriction></xs:simpleType></xs:element>
<xs:element name="a"><xs:alternative test="%[1]s" type="xs:string"/><xs:alternative type="xs:error"/></xs:element></xs:choice></xs:complexType></xs:element></xs:schema>`
	for test, want := range map[string]bool{
		"true()":                    true,
		"false()":                   false,
		"(true(), true())":          false,
		"('a', 'b')":                false,
		"(1, 2)":                    false,
		"xs:date('2001-01-01')":     false,
		"xs:QName('xs:string')":     false,
		"xs:dayTimeDuration('P1D')": false,
		"'a'":                       true,
		"''":                        false,
		"7":                         true,
		"0":                         false,
		"xs:double('NaN')":          false,
		"()":                        false,
	} {
		s, err := Compile([]string{fmt.Sprintf(schema, test)}, "", Version11)
		if err != nil {
			t.Fatalf("%s: %v", test, err)
		}
		for _, el := range []string{"c", "s", "a"} {
			res, err := s.Validate("<r><" + el + "/></r>")
			if err != nil {
				t.Fatal(err)
			}
			if res.Valid != want {
				t.Errorf("%s in <%s>: %v, want valid %v", test, el, res.Errors, want)
			}
		}
	}
}

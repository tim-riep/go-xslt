package xsd

import (
	"fmt"
	"testing"
)

// TestAlternativeSeesOnlyItsElement: what the test of an xs:alternative is
// evaluated on is a copy of the element with its attributes and those it
// inherits, "the [parent] property … modified to have no value", without
// children (Structures 1.1 §3.12.4 clause 1).
func TestAlternativeSeesOnlyItsElement(t *testing.T) {
	const schema = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:t="t" targetNamespace="t">
<xs:attribute name="g" inheritable="true"/><xs:attribute name="n"/>
<xs:element name="root"><xs:complexType><xs:sequence>
<xs:element name="e" maxOccurs="9"><xs:alternative test="%s" type="xs:error"/></xs:element></xs:sequence>
<xs:attribute name="k" %s inheritable="true"/><xs:anyAttribute processContents="%s"/></xs:complexType></xs:element></xs:schema>`
	for _, c := range []struct {
		test, use, process, root string
		selected                 bool
	}{
		{"..", "", "lax", "", false},
		{"parent::*", "", "lax", "", false},
		{"/", "", "lax", "", false}, // no document node: XPDY0050, taken for false
		{"exists(root(.)/self::e)", "", "lax", "", true},
		{"count(ancestor-or-self::node()) = 1", "", "lax", "", true},
		{"following-sibling::e or preceding-sibling::e", "", "lax", "", false},
		{"e or *", "", "lax", "", false},
		{"local-name() = 'e'", "", "lax", "", true},
		{"in-scope-prefixes(.) = 'q'", "", "lax", `xmlns:q="q"`, true},
		{"in-scope-prefixes(.) = 'r'", "", "lax", `xmlns:q="q"`, false},
		{"@k/.. is .", "", "lax", `k="2"`, true}, // copied "as if they … had E as their [owner element]"
		{"@k = '2'", "", "lax", `k="2"`, true},
		{"@k = '1'", `default="1"`, "lax", "", true}, // "explicitly specified … or defaulted" (§3.3.5.6)
		{"@k = '1'", `fixed="1"`, "lax", "", true},
		{"@k = '1'", `default="1"`, "lax", `k="2"`, false},
		{"@k", "", "lax", "", false},
		{"@t:g = '1'", "", "lax", `t:g="1"`, true}, // no use, but an inheritable declaration
		{"@t:g = '1'", "", "strict", `t:g="1"`, true},
		{"@t:g = '1'", "", "skip", `t:g="1"`, false},
		{"@t:n = '1'", "", "lax", `t:n="1"`, false},
	} {
		sch, err := Compile([]string{fmt.Sprintf(schema, c.test, c.use, c.process)}, "", Version11)
		if err != nil {
			t.Fatalf("%s: %v", c.test, err)
		}
		res, err := sch.Validate(fmt.Sprintf(`<t:root xmlns:t="t" %s><e><e/>x</e></t:root>`, c.root))
		if err != nil {
			t.Fatal(err)
		}
		if got := !res.Valid; got != c.selected {
			t.Errorf("test %q, use %q, %s, root %q: selected = %v, want %v (%v)", c.test, c.use, c.process, c.root, got, c.selected, res.Errors)
		}
	}
}

func TestLooksAround(t *testing.T) {
	for test, want := range map[string]bool{
		"@a = 'x'": false, "@a='1' or (@b = 2)": false, "@a = '../x::y'": false, "not(@a) and starts-with(@b, 'c')": false,
		"xs:date(@d) lt xs:date('2024-01-01')": false, "fn:not (@a)": false, "if (@a) then 1 else ()": false, "@a = (1.5, 2)": false,
		"..": true, "parent::e": true, "/": true, "@a/..": true, "root()": true, "in-scope-prefixes(.)": true, "base-uri (.)": true, "'a' = local-name()": true,
	} {
		if got := looksAround(test); got != want {
			t.Errorf("looksAround(%q) = %v", test, got)
		}
	}
}

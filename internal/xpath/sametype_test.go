package xpath

import "testing"

// XPath 3.1 §2.5.6: two types are identical if each is a subtype of the other, however
// they are written.
func TestSameSeqType(t *testing.T) {
	x := TypeScope{NS: plainNS{"xs": nsXS, "x": nsXS, "a": "urn:a", "b": "urn:a", "c": "urn:c"}}
	d := TypeScope{NS: plainNS{"xs": nsXS}, DefaultElemNS: "urn:a"}
	for _, c := range []struct {
		a, b        string
		in          TypeScope
		same, known bool
	}{
		{"element()", "element(*)", x, true, true},
		{"attribute()?", "attribute( * ) ?", x, true, true},
		{"element(*)", "element(*, xs:anyType?)", x, true, true},
		{"element(*)", "element(*, xs:anyType)", x, false, true},
		{"document-node()", "document-node(element())", x, false, true},
		{"document-node(element())", "document-node(element(*))", x, true, true},
		{"xs:string", "Q{http://www.w3.org/2001/XMLSchema}string", x, true, true},
		{"xs:string", "x:string", x, true, true},
		{"xs:string", "(xs:string)", x, true, true},
		{"xs:string", "xs:token", x, false, true},
		{"xs:string", "xs:string?", x, false, true},
		{"element(a:a)", "element(b:a)", x, true, true},
		{"element(a:a)", "element(c:a)", x, false, true},
		{"element(a)", "element(Q{}a)", x, true, true},
		{"element(Q{urn:a}a)", "element(a)", d, true, true},
		{"attribute(a)", "attribute(a)", d, true, true},
		{"element(a)", "element(a)", d, false, true},
		{"element(a)", "element(b)", x, false, true},
		{"element(a, xs:integer)", "element(a, x:integer)", x, true, true},
		{"element(a, xs:integer)", "element(a, xs:integer?)", x, false, true},
		{"processing-instruction(a)", "processing-instruction('a')", x, true, true},
		{"map(*)", "map(xs:anyAtomicType, item()*)", x, true, true},
		{"map(*)", "map(xs:string, item()*)", x, false, true},
		{"map(xs:string, element())", "map(xs:string, element(*))", x, true, true},
		{"array(*)", "array(item()*)", x, true, true},
		{"function(xs:string) as element()", "function( xs:string )  as  element(*)", x, true, true},
		{"function(item()) as item()", "function(node()) as item()", x, false, true},
		{"function(*)", "function(item()*) as item()*", x, false, true},
		{"item()*", "node()*", x, false, true},
		{"empty-sequence()", "item()*", x, false, true},
		// What only a schema can say.
		{"a:t", "b:t", x, false, false},
		{"element(*, a:t)", "element(*, b:t)", x, true, true},
		{"element(*, a:t)", "element(*, c:t)", x, false, false},
		{"schema-element(a)", "schema-element(a)", x, false, false},
		{"xs:string", "no type", x, false, false},
		{"q:string", "xs:string", x, false, false},
	} {
		if same, known := SameSeqType(c.a, x, c.b, c.in); same != c.same || known != c.known {
			t.Errorf("%s and %s: %v, %v", c.a, c.b, same, known)
		}
	}
}

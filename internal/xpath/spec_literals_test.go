package xpath

import "testing"

// TestLiteralsAndNameTests is the lexical side of XPath 3.1 §A.1: a DoubleLiteral has digits in
// its exponent, a URIQualifiedName or Q{uri}* no gap after its brace, a
// NamedFunctionRef an IntegerLiteral, and the type of an ElementTest is one of
// the in-scope schema types (§2.5.5.3).
func TestLiteralsAndNameTests(t *testing.T) {
	specCheck(t, false, []specCase{
		{"1e", "!XPST0003"},
		{"1e+", "!XPST0003"},
		{"1E-", "!XPST0003"},
		{"1e1", "xs:double 10|"},
		{"1.5E-1", "xs:double 0.15|"},
		{"1e+1", "xs:double 10|"},
		{"map{1e0:2}(1)", "xs:integer 2|"},
		{"Q{urn:x}", "!XPST0003"},
		{"Q{urn:x} a", "!XPST0003"},
		{"Q{urn:x}*", ""},
		{"Q{urn:x}1", "!XPST0003"},
		{"Q{}a", "node 1 a x|node 1 a y|"},
		{"Q{}*", "node 1 a x|node 1 a y|"},
		{"abs#1.5", "!XPST0003"},
		{"abs#1e0", "!XPST0003"},
		{"abs#340282366920938463463374607431768211456", "!FOAR0002"},
		{"element(a,)", "!XPST0003"},
		{"element(a,?)", "!XPST0003"},
		{"attribute(k,)", "!XPST0003"},
		{"element(a, xs:nope)", "!XPST0008"},
		{"attribute(k, Q{http://www.w3.org/2001/XMLSchema}nope)", "!XPST0008"},
		{"element(a, Q{http://www.w3.org/2001/XMLSchema}untyped)", "node 1 a x|node 1 a y|"},
		{"element(a, xs:anyType)", "node 1 a x|node 1 a y|"},
		{"element(a, xs:anySimpleType)", ""},
		{"element(a, xs:NMTOKENS)", ""},
		{"element(a, xs:NMTOKENS?)", ""},
		{"a/attribute(k, xs:anySimpleType)", "node 2 k 1|node 2 k 2|"},
		{"a/attribute(k, xs:anyAtomicType)", "node 2 k 1|node 2 k 2|"},
		{"a/attribute(k, xs:untypedAtomic)", "node 2 k 1|node 2 k 2|"},
		{"a/attribute(k, xs:string)", ""},
	})
}
